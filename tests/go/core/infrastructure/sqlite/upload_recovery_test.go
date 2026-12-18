package sqlite

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zubrium/cdn/core/domain/access"
	"github.com/Zubrium/cdn/core/domain/files"
	"github.com/Zubrium/cdn/core/infrastructure/objectstore"
	"github.com/Zubrium/cdn/core/infrastructure/postgres"
	"github.com/google/uuid"
)

type cancelAfterUpload struct {
	postgres.ObjectWriter
	cancel context.CancelFunc
}

func (s cancelAfterUpload) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	err := s.ObjectWriter.Put(ctx, key, body, size, contentType)
	if err == nil {
		s.cancel()
	}
	return err
}

func TestInterruptedUploadCanBeRetriedWithSameKey(t *testing.T) {
	db, ctx := openTestPool(t)
	pool := db.RelationalPool()
	user := uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO access.users(id,name,active,can_manage_administrators) VALUES($1,'Operator',true,false)`, []any{user}},
		{`INSERT INTO access.groups(group_key,active) VALUES('admin',true)`, nil},
		{`INSERT INTO access.grants(user_id,group_key,access_level) VALUES($1,'admin',2)`, []any{user}},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "objects")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := objectstore.NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	actor := access.Principal{ID: user.String(), Active: true}
	key := uuid.NewString()
	interrupted, cancel := context.WithCancel(ctx)
	_, err = postgres.UploadNew(interrupted, pool, cancelAfterUpload{store, cancel}, actor, key, []string{"admin"}, map[string]string{}, 65536, "video/mp4", 4, "", strings.NewReader("data"))
	cancel()
	if err == nil {
		t.Fatal("interrupted upload unexpectedly succeeded")
	}
	_, err = postgres.UploadNew(ctx, pool, store, actor, key, []string{"admin"}, map[string]string{}, 65536, "video/mp4", 5, "", strings.NewReader("other"))
	if !errors.Is(err, files.ErrRequestConflict) {
		t.Fatalf("changed request = %v, want conflict", err)
	}
	id, err := postgres.UploadNew(ctx, pool, store, actor, key, []string{"admin"}, map[string]string{}, 65536, "video/mp4", 4, "", strings.NewReader("data"))
	if err != nil {
		t.Fatalf("retry interrupted upload: %v", err)
	}
	again, err := postgres.UploadNew(ctx, pool, store, actor, key, []string{"admin"}, map[string]string{}, 65536, "video/mp4", 4, "", strings.NewReader("data"))
	if err != nil || again != id {
		t.Fatalf("replay id=%s original=%s err=%v", again, id, err)
	}
	_, err = postgres.UploadNew(ctx, pool, store, actor, key, []string{"admin"}, map[string]string{}, 65536, "video/mp4", 4, "", strings.NewReader("evil"))
	if !errors.Is(err, files.ErrRequestConflict) {
		t.Fatalf("changed completed body = %v, want conflict", err)
	}
	if err := postgres.RecoverPending(ctx, pool, store, time.Now().Add(time.Hour), 100); err != nil {
		t.Fatal(err)
	}
	var ready, abandoned int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM files.objects WHERE id=$1 AND state='ready'`, id).Scan(&ready); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM files.objects WHERE state IN ('pending','failed')`).Scan(&abandoned); err != nil {
		t.Fatal(err)
	}
	if ready != 1 || abandoned != 0 {
		t.Fatalf("after recovery: ready=%d abandoned=%d", ready, abandoned)
	}
}
