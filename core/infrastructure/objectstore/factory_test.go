package objectstore

import (
	"context"
	"os"
	"testing"
)

func TestOpenRequiresExplicitBackend(t *testing.T) {
	if _, err := Open(context.Background(), Config{}); err == nil {
		t.Fatal("missing object store type accepted")
	}
	if _, err := Open(context.Background(), Config{Type: "unsupported"}); err == nil {
		t.Fatal("unknown object store type accepted")
	}
}

func TestOpenFilesystemRequiresPrivateExistingDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(context.Background(), Config{Type: TypeFS, Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RequirePrivate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}
