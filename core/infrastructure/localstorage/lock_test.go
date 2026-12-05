package localstorage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockExcludesSecondProcessAndReleases(t *testing.T) {
	path := filepath.Join(t.TempDir(), "engine.lock")
	first, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Acquire(path); err == nil {
		_ = second.Close()
		t.Fatal("second lock acquisition succeeded")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	third, err := Acquire(path)
	if err != nil {
		t.Fatalf("lock was not released: %v", err)
	}
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLockRejectsSymlinkAndNormalizesDirectoryAlias(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	first, err := Acquire(filepath.Join(dir, "alias.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if second, err := Acquire(filepath.Join(link, "alias.lock")); err == nil {
		_ = second.Close()
		t.Fatal("directory alias bypassed local process lock")
	}
	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "unsafe.lock")); err != nil {
		t.Fatal(err)
	}
	if lock, err := Acquire(filepath.Join(dir, "unsafe.lock")); err == nil {
		_ = lock.Close()
		t.Fatal("lock symlink was followed")
	}
}
