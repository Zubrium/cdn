package objectstore

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFSObjectLifecycle(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	const key = "0c59d18c-74c5-4765-a786-f2e4daf86681"
	if err := store.Put(ctx, key, strings.NewReader("abcdef"), 6, "text/plain"); err != nil {
		t.Fatal(err)
	}
	reader, err := store.ReadRange(ctx, key, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if string(data) != "bcd" {
		t.Fatalf("range = %q", data)
	}
	if err := store.Put(ctx, key, strings.NewReader("new"), 3, "text/plain"); err == nil {
		t.Fatal("overwrite accepted")
	}
	reader, err = store.Read(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	data, err = io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	if string(data) != "abcdef" {
		t.Fatalf("original changed: %q", data)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(ctx, key); err == nil {
		t.Fatal("deleted object readable")
	}
}

func TestFSRejectsIncompleteWritesAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	const key = "73d7cff7-0c1a-4479-a6b1-383eaed3a95b"
	for _, data := range []string{"a", "abc"} {
		if err := store.Put(ctx, key, strings.NewReader(data), 2, "text/plain"); err == nil {
			t.Fatalf("accepted length %d", len(data))
		}
		if _, err := store.Read(ctx, key); err == nil {
			t.Fatal("partial object visible")
		}
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), filepath.Join(dir, key)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(ctx, key); err == nil {
		t.Fatal("symlink accepted")
	}
	if err := store.Put(ctx, "../escape", strings.NewReader("x"), 1, "text/plain"); err == nil {
		t.Fatal("invalid key accepted")
	}
}

func TestFSRejectsNonPrivateDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if store, err := NewFS(dir); err == nil {
		_ = store.Close()
		t.Fatal("accepted non-private directory")
	}
}

func TestFSCancellationLeavesNoObject(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const key = "73d7cff7-0c1a-4479-a6b1-383eaed3a95b"
	if err := store.Put(ctx, key, strings.NewReader("x"), 1, "text/plain"); err == nil {
		t.Fatal("cancelled write succeeded")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("cancelled write left %d objects", len(entries))
	}
}

func TestFSRecoverRemovesOnlyInterruptedUploadFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := NewFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	temporary := filepath.Join(dir, ".upload-63c12c09-10c5-4c0c-9297-28d912f9df84")
	ordinary := filepath.Join(dir, "operator-file")
	if err := os.WriteFile(temporary, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ordinary, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(temporary); !os.IsNotExist(err) {
		t.Fatalf("temporary file remains: %v", err)
	}
	if data, err := os.ReadFile(ordinary); err != nil || string(data) != "keep" {
		t.Fatalf("ordinary file changed: %q, %v", data, err)
	}
}
