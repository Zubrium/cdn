package objectstore

import (
	"context"
	"errors"
	"io"
)

type Type string

const (
	TypeS3 Type = "s3"
	TypeFS Type = "fs"
)

// Store is the byte-storage capability Core uses for immutable and staged files.
type Store interface {
	Put(context.Context, string, io.Reader, int64, string) error
	Read(context.Context, string) (io.ReadCloser, error)
	ReadRange(context.Context, string, int64, int64) (io.ReadCloser, error)
	Delete(context.Context, string) error
	RequirePrivate(context.Context) error
	Close() error
}

type Config struct {
	Type      Type
	S3        S3Config
	Directory string
}

func Open(ctx context.Context, cfg Config) (Store, error) {
	if ctx == nil {
		return nil, errors.New("object store context is required")
	}
	switch cfg.Type {
	case TypeS3:
		if cfg.Directory != "" {
			return nil, errors.New("filesystem directory is not valid for S3 object storage")
		}
		store, err := NewS3(ctx, cfg.S3)
		if err != nil {
			return nil, err
		}
		if err := store.RequirePrivate(ctx); err != nil {
			return nil, err
		}
		return store, nil
	case TypeFS:
		if cfg.S3.Endpoint != "" || cfg.S3.Region != "" || cfg.S3.Bucket != "" || cfg.S3.AccessKey != "" || cfg.S3.SecretKey != "" ||
			cfg.S3.PathStyle || cfg.S3.AllowInsecureHTTP || len(cfg.S3.InsecureAllowedHosts) != 0 || cfg.Directory == "" {
			return nil, errors.New("filesystem object storage requires only an explicit directory")
		}
		store, err := NewFS(cfg.Directory)
		if err != nil {
			return nil, err
		}
		if err := store.RequirePrivate(ctx); err != nil {
			_ = store.Close()
			return nil, err
		}
		return store, nil
	default:
		return nil, errors.New("explicit object store type must be s3 or fs")
	}
}
