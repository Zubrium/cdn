package sqlite

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
)

func TestRewritePostgreSQLRepositorySQL(t *testing.T) {
	id := uuid.MustParse("032edb40-e380-457b-9323-d9481ec0fb6c")
	gotSQL, gotArgs, err := rewriteSQL(`SELECT u.id::text FROM access.users u WHERE u.id=$1 AND u.profile=$2::jsonb FOR SHARE`, []any{id, []byte(`{"ready":true}`)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `SELECT u.id FROM access_users u WHERE u.id=? AND u.profile=?`; gotSQL != want {
		t.Fatalf("SQL = %q, want %q", gotSQL, want)
	}
	if want := []any{id.String(), `{"ready":true}`}; !reflect.DeepEqual(gotArgs, want) {
		t.Fatalf("args = %#v, want %#v", gotArgs, want)
	}
}

func TestRewritePostgreSQLArraysAndLocks(t *testing.T) {
	one := uuid.MustParse("032edb40-e380-457b-9323-d9481ec0fb6c")
	two := uuid.MustParse("6c2a75fb-b695-4ced-8ad3-6dd81cdd7afe")
	gotSQL, gotArgs, err := rewriteSQL(`SELECT id FROM files.objects WHERE id=ANY($1::uuid[]) AND group_key<>ALL($2::text[]) FOR UPDATE SKIP LOCKED`, []any{[]uuid.UUID{one, two}, []string{"admin", "editor"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `SELECT id FROM files_objects WHERE id IN (?,?) AND group_key NOT IN (?,?)`; gotSQL != want {
		t.Fatalf("SQL = %q, want %q", gotSQL, want)
	}
	wantArgs := []any{one.String(), two.String(), "admin", "editor"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("args = %#v, want %#v", gotArgs, wantArgs)
	}
	emptySQL, emptyArgs, err := rewriteSQL(`SELECT id FROM files.objects WHERE id=ANY($1::uuid[])`, []any{[]uuid.UUID{}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `SELECT id FROM files_objects WHERE id IN (SELECT NULL WHERE 0)`; emptySQL != want || len(emptyArgs) != 0 {
		t.Fatalf("empty array = %q %#v", emptySQL, emptyArgs)
	}
}

func TestRewritePostgreSQLFunctionsAndQuotedText(t *testing.T) {
	gotSQL, gotArgs, err := rewriteSQL(`SELECT '$1::text access.users',clock_timestamp()+($1::bigint*interval '1 microsecond'),now()`, []any{int64(2500)})
	if err != nil {
		t.Fatal(err)
	}
	if want := `SELECT '$1::text access.users',core_add_duration(core_now(),?,'microseconds'),core_now()`; gotSQL != want {
		t.Fatalf("SQL = %q, want %q", gotSQL, want)
	}
	if want := []any{int64(2500)}; !reflect.DeepEqual(gotArgs, want) {
		t.Fatalf("args = %#v, want %#v", gotArgs, want)
	}
}
