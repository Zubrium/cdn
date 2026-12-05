package objectstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	appstorage "github.com/Zubrium/cdn/core/application/storage"
	"github.com/google/uuid"
)

// FS is a local byte store. Its directory must be private to the application.
// Process ownership and recovery are enforced by the runtime that opens it.
type FS struct{ root *os.Root }

func NewFS(dir string) (*FS, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == string(filepath.Separator) {
		return nil, errors.New("object directory must be a clean absolute non-root path")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 || info.Mode().Perm()&0700 != 0700 {
		return nil, errors.New("object directory must be private, usable, and not a symlink")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &FS{root: root}, nil
}

func (s *FS) Close() error { return s.root.Close() }

func (s *FS) RequirePrivate(ctx context.Context) error {
	if ctx == nil || s == nil || s.root == nil {
		return errors.New("object store is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := s.root.Stat(".")
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Mode().Perm()&0700 != 0700 {
		return errors.New("object directory must remain private")
	}
	return nil
}

// Recover removes only temporary regular files created by interrupted Put calls.
// Callers must hold the process lock for this directory before recovery starts.
func (s *FS) Recover(ctx context.Context) error {
	if ctx == nil || s == nil || s.root == nil {
		return errors.New("object store is unavailable")
	}
	entries, err := fs.ReadDir(s.root.FS(), ".")
	if err != nil {
		return err
	}
	removed := false
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		const prefix = ".upload-"
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		id, err := uuid.Parse(strings.TrimPrefix(name, prefix))
		if err != nil || id.String() != strings.TrimPrefix(name, prefix) {
			continue
		}
		info, err := s.root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("interrupted object upload %q is not a regular file", name)
		}
		if err := s.root.Remove(name); err != nil {
			return err
		}
		removed = true
	}
	if removed {
		return s.syncDirectory()
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func (s *FS) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	if ctx == nil || s == nil || s.root == nil || !appstorage.ValidUUID(key) || body == nil || size < 0 || size > MaxPutObjectBytes || !appstorage.ValidContentType(contentType) {
		return errors.New("invalid object")
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	name := ".upload-" + id.String()
	f, err := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = s.root.Remove(name) }()
	reader := contextReader{ctx: ctx, reader: body}
	n, copyErr := io.CopyN(f, reader, size)
	if copyErr == nil && n == size {
		var extra [1]byte
		var extraN int
		extraN, copyErr = reader.Read(extra[:])
		if extraN != 0 {
			copyErr = errors.New("object body longer than declared")
		} else if copyErr == io.EOF {
			copyErr = nil
		} else if copyErr == nil {
			copyErr = errors.New("object body did not terminate")
		}
	}
	if copyErr == nil {
		copyErr = f.Sync()
	}
	closeErr := f.Close()
	if copyErr != nil {
		return fmt.Errorf("store object: %w", copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.root.Link(name, key); err != nil {
		return fmt.Errorf("publish object: %w", err)
	}
	return s.syncDirectory()
}

func (s *FS) open(key string) (*os.File, error) {
	if !appstorage.ValidUUID(key) {
		return nil, errors.New("invalid object key")
	}
	info, err := s.root.Lstat(key)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("object is not a regular file")
	}
	f, err := s.root.Open(key)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		_ = f.Close()
		return nil, errors.New("object changed while opening")
	}
	return f, nil
}

func (s *FS) Read(ctx context.Context, key string) (io.ReadCloser, error) {
	if ctx == nil || s == nil || s.root == nil {
		return nil, errors.New("object store is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := s.open(key)
	if err != nil {
		return nil, err
	}
	return &fsReader{Reader: contextReader{ctx: ctx, reader: f}, file: f}, nil
}

type fsReader struct {
	io.Reader
	file *os.File
}

func (r *fsReader) Close() error { return r.file.Close() }

func (s *FS) ReadRange(ctx context.Context, key string, start, end int64) (io.ReadCloser, error) {
	if ctx == nil || s == nil || s.root == nil || start < 0 || end < start || end == int64(^uint64(0)>>1) {
		return nil, errors.New("invalid object range")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := s.open(key)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || start >= info.Size() {
		_ = f.Close()
		return nil, errors.New("object range outside file")
	}
	return &fsReader{Reader: contextReader{ctx: ctx, reader: io.NewSectionReader(f, start, end-start+1)}, file: f}, nil
}

func (s *FS) Delete(ctx context.Context, key string) error {
	if ctx == nil || s == nil || s.root == nil || !appstorage.ValidUUID(key) {
		return errors.New("invalid object key")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err := s.root.Remove(key)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.syncDirectory()
}

func (s *FS) syncDirectory() error {
	f, err := s.root.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
