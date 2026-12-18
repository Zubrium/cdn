// Package sqlstore defines Core's infrastructure-only relational store port.
// It is not exposed to engines, workers, or Presentation modules.
package sqlstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

var ErrNoRows = pgx.ErrNoRows

var ErrUniqueViolation = errors.New("relational unique constraint violation")

// ErrBusy marks a transient database writer conflict.
var ErrBusy = errors.New("relational storage is busy")

type Row interface{ Scan(...any) error }

type Rows interface {
	Next() bool
	Scan(...any) error
	Err() error
	Close() error
}

type CommandTag interface{ RowsAffected() int64 }

type Tx interface {
	Exec(context.Context, string, ...any) (CommandTag, error)
	QueryRow(context.Context, string, ...any) Row
	Query(context.Context, string, ...any) (Rows, error)
	NextEngineDataRevision(context.Context) (int64, error)
	Commit(context.Context) error
	Rollback(context.Context) error
}

type Conn interface {
	Exec(context.Context, string, ...any) (CommandTag, error)
	QueryRow(context.Context, string, ...any) Row
	Query(context.Context, string, ...any) (Rows, error)
	Begin(context.Context) (Tx, error)
	Release()
	Discard()
}

type Pool interface {
	Exec(context.Context, string, ...any) (CommandTag, error)
	QueryRow(context.Context, string, ...any) Row
	Query(context.Context, string, ...any) (Rows, error)
	Begin(context.Context) (Tx, error)
	Acquire(context.Context) (Conn, error)
	Close() error
}
