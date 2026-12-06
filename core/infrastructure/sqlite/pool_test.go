package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func openTestPool(t *testing.T) (*Database, context.Context) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	database, err := Open(context.Background(), Config{Path: filepath.Join(dir, "core.db"), MaxConnections: 4, BusyTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	return database, context.Background()
}

func TestSQLiteRelationalPoolMapsIDsJSONTimesAndSchemaNames(t *testing.T) {
	db, ctx := openTestPool(t)
	pool := db.RelationalPool()
	id := uuid.MustParse("032edb40-e380-457b-9323-d9481ec0fb6c")
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO access.users(id,name,active,can_manage_administrators) VALUES($1,$2,true,false)`, id, "Operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO access.groups(group_key,active) VALUES($1,true)`, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO access.grants(user_id,group_key,access_level) VALUES($1,$2,$3)`, id, "admin", int16(2)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var gotID uuid.UUID
	var active bool
	var created time.Time
	var grants []string
	err = pool.QueryRow(ctx, `SELECT u.id,u.active,u.created_at,(SELECT json_group_array(g.group_key) FROM access.grants g WHERE g.user_id=u.id) FROM access.users u WHERE u.id=$1`, id).Scan(&gotID, &active, &created, &grants)
	if err != nil {
		t.Fatal(err)
	}
	if gotID != id || !active || created.IsZero() || len(grants) != 1 || grants[0] != "admin" {
		t.Fatalf("got id=%s active=%v created=%v grants=%v", gotID, active, created, grants)
	}

	var jsonObject []byte
	var expires *time.Time
	if err := pool.QueryRow(ctx, `SELECT payload,expires_at FROM engine_data.records WHERE record_key=$1`, "missing").Scan(&jsonObject, &expires); err == nil {
		t.Fatal("unexpected row")
	}
}

func TestSQLiteRelationalPoolScansJSONUUIDArrays(t *testing.T) {
	db, ctx := openTestPool(t)
	want := []uuid.UUID{
		uuid.MustParse("032edb40-e380-457b-9323-d9481ec0fb6c"),
		uuid.MustParse("65d1155b-b827-4b08-a64c-45ec4a057e54"),
	}
	var got []uuid.UUID
	err := db.RelationalPool().QueryRow(ctx, `SELECT json_array($1,$2)`, want[0].String(), want[1].String()).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("UUID array=%v, want %v", got, want)
	}
}

func TestSQLiteSubstringSearchPreservesColumnAndArgumentExpressions(t *testing.T) {
	db, ctx := openTestPool(t)
	if _, err := db.SQL.Exec(`CREATE TABLE substring_items(name TEXT NOT NULL); INSERT INTO substring_items(name) VALUES('Example Site')`); err != nil {
		t.Fatal(err)
	}
	rows, err := db.RelationalPool().Query(ctx,
		`SELECT name FROM substring_items WHERE strpos(lower(name),lower($1))>0`, "site")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatalf("substring query returned no result: %v", rows.Err())
	}
	var name string
	if err := rows.Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "Example Site" || rows.Next() {
		t.Fatalf("substring query results=%q, want one Example Site row", name)
	}
}

func TestSQLiteRelationalPoolFunctionsAndTransactionalInvalidations(t *testing.T) {
	db, ctx := openTestPool(t)
	pool := db.RelationalPool()
	var contains bool
	if err := pool.QueryRow(ctx, `SELECT core_jsonb_contains($1,$2)`, `{"a":{"b":2},"items":[1,2]}`, `{"a":{"b":2},"items":[2]}`).Scan(&contains); err != nil {
		t.Fatal(err)
	}
	if !contains {
		t.Fatal("JSONB containment did not recognize nested subset")
	}
	var timestamp string
	if err := pool.QueryRow(ctx, `SELECT clock_timestamp()+($1::bigint*interval '1 microsecond')`, int64(1250)).Scan(&timestamp); err != nil {
		t.Fatal(err)
	}
	parsed, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(parsed) > time.Second {
		t.Fatalf("translated database clock is stale: %s", timestamp)
	}

	channel, cancel, err := db.SubscribeInvalidations(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify('core_cache_invalidation',$1)`, "file-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-channel:
		t.Fatalf("notification delivered before commit: %q", payload)
	default:
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-channel:
		if payload != "file-1" {
			t.Fatalf("payload=%q", payload)
		}
	case <-time.After(time.Second):
		t.Fatal("committed invalidation not delivered")
	}
}

func TestSQLiteInvalidationsDropOnRollbackAndCoalesceOverflowToFullClear(t *testing.T) {
	db, ctx := openTestPool(t)
	channel, cancel, err := db.SubscribeInvalidations(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	pool := db.RelationalPool()
	rolledBack, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rolledBack.Exec(ctx, `SELECT pg_notify('core_cache_invalidation',$1)`, "rolled-back"); err != nil {
		t.Fatal(err)
	}
	if err := rolledBack.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-channel:
		t.Fatalf("rolled-back invalidation was published: %q", payload)
	case <-time.After(20 * time.Millisecond):
	}

	committed, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{"file-1", "file-2", "file-3"} {
		if _, err := committed.Exec(ctx, `SELECT pg_notify('core_cache_invalidation',$1)`, payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := committed.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-channel:
		if payload != "*" {
			t.Fatalf("overflow payload=%q, want full-clear marker", payload)
		}
	case <-time.After(time.Second):
		t.Fatal("committed invalidations did not publish")
	}
}

func TestSQLiteJSONContainmentPreservesExactNumbers(t *testing.T) {
	db, ctx := openTestPool(t)
	for _, test := range []struct {
		name      string
		container string
		candidate string
		want      bool
	}{
		{name: "adjacent integers beyond float precision", container: `{"n":9007199254740993}`, candidate: `{"n":9007199254740992}`, want: false},
		{name: "equivalent decimal and exponent", container: `{"n":1.0}`, candidate: `{"n":10e-1}`, want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var got bool
			if err := db.RelationalPool().QueryRow(ctx, `SELECT core_jsonb_contains($1,$2)`, test.container, test.candidate).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("containment=%v, want %v", got, test.want)
			}
		})
	}
}

func TestSQLiteTimestampDefaultsUseFixedNanosecondPrecision(t *testing.T) {
	db, ctx := openTestPool(t)
	if _, err := db.RelationalPool().Exec(ctx, `INSERT INTO access.users(id,name,active,can_manage_administrators) VALUES($1,$2,true,false)`, uuid.New(), "Timestamp precision"); err != nil {
		t.Fatal(err)
	}
	var created string
	if err := db.RelationalPool().QueryRow(ctx, `SELECT created_at FROM access.users WHERE name=$1`, "Timestamp precision").Scan(&created); err != nil {
		t.Fatal(err)
	}
	separator := strings.IndexByte(created, '.')
	if separator < 0 || !strings.HasSuffix(created, "Z") || len(created)-separator-2 != 9 {
		t.Fatalf("timestamp %q does not use a fixed nine-digit fractional component", created)
	}
}

func TestSQLiteAdvisoryLocksAreScopedToConnection(t *testing.T) {
	db, ctx := openTestPool(t)
	first, err := db.RelationalPool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	second, err := db.RelationalPool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Release()
	if _, err := first.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1,0))`, "upload:one"); err != nil {
		t.Fatal(err)
	}
	var locked bool
	if err := second.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, "upload:one").Scan(&locked); err != nil {
		t.Fatal(err)
	}
	if locked {
		t.Fatal("advisory lock did not exclude a concurrent Core operation")
	}
	if err := first.QueryRow(ctx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, "upload:one").Scan(&locked); err != nil {
		t.Fatal(err)
	}
	if !locked {
		t.Fatal("advisory lock was not released")
	}
	if err := second.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, "upload:one").Scan(&locked); err != nil {
		t.Fatal(err)
	}
	if !locked {
		t.Fatal("advisory lock was not reusable")
	}
}

func TestSQLiteRollbackReleasesTransactionAfterCallerDeadline(t *testing.T) {
	db, ctx := openTestPool(t)
	pool := db.RelationalPool()
	id := uuid.New()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO access.users(id,name,active,can_manage_administrators) VALUES($1,$2,true,false)`, id, "rolled back"); err != nil {
		t.Fatal(err)
	}
	expired, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel()
	if err := tx.Rollback(expired); err != nil {
		t.Fatalf("rollback with expired caller context: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM access.users WHERE id=$1`, id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expired transaction committed %d rows", count)
	}
}
