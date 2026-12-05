package sqlstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgreSQL struct{ Pool *pgxpool.Pool }

func WrapPostgreSQL(pool *pgxpool.Pool) Pool { return PostgreSQL{Pool: pool} }

func WrapPostgreSQLConn(conn *pgxpool.Conn) Conn {
	if conn == nil {
		return nil
	}
	return &postgresConn{conn: conn}
}

func IsUniqueViolation(err error) bool {
	if errors.Is(err, ErrUniqueViolation) {
		return true
	}
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (p PostgreSQL) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	if p.Pool == nil {
		return nil, errors.New("nil PostgreSQL pool")
	}
	tag, err := p.Pool.Exec(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return postgresTag{tag}, nil
}

func (p PostgreSQL) QueryRow(ctx context.Context, query string, args ...any) Row {
	return p.Pool.QueryRow(ctx, query, args...)
}

func (p PostgreSQL) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := p.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return postgresRows{rows}, nil
}

func (p PostgreSQL) Begin(ctx context.Context) (Tx, error) {
	if p.Pool == nil {
		return nil, errors.New("nil PostgreSQL pool")
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return postgresTx{tx}, nil
}

func (p PostgreSQL) Acquire(ctx context.Context) (Conn, error) {
	if p.Pool == nil {
		return nil, errors.New("nil PostgreSQL pool")
	}
	conn, err := p.Pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	return &postgresConn{conn: conn}, nil
}

func (p PostgreSQL) Close() error {
	if p.Pool != nil {
		p.Pool.Close()
	}
	return nil
}

type postgresTag struct{ pgconn.CommandTag }

func (t postgresTag) RowsAffected() int64 { return t.CommandTag.RowsAffected() }

type postgresRows struct{ pgx.Rows }

func (r postgresRows) Close() error { r.Rows.Close(); return nil }

type postgresTx struct{ pgx.Tx }

func (t postgresTx) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	tag, err := t.Tx.Exec(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return postgresTag{tag}, nil
}
func (t postgresTx) QueryRow(ctx context.Context, query string, args ...any) Row {
	return t.Tx.QueryRow(ctx, query, args...)
}
func (t postgresTx) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := t.Tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return postgresRows{rows}, nil
}
func (t postgresTx) NextEngineDataRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := t.Tx.QueryRow(ctx, `SELECT nextval('engine_data.revision_seq')`).Scan(&revision)
	return revision, err
}
func (t postgresTx) Commit(ctx context.Context) error   { return t.Tx.Commit(ctx) }
func (t postgresTx) Rollback(ctx context.Context) error { return t.Tx.Rollback(ctx) }

type postgresConn struct{ conn *pgxpool.Conn }

func (c *postgresConn) Exec(ctx context.Context, query string, args ...any) (CommandTag, error) {
	tag, err := c.conn.Exec(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return postgresTag{tag}, nil
}
func (c *postgresConn) QueryRow(ctx context.Context, query string, args ...any) Row {
	return c.conn.QueryRow(ctx, query, args...)
}
func (c *postgresConn) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := c.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return postgresRows{rows}, nil
}
func (c *postgresConn) Begin(ctx context.Context) (Tx, error) {
	tx, err := c.conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return postgresTx{tx}, nil
}
func (c *postgresConn) Release() {
	if c.conn != nil {
		c.conn.Release()
		c.conn = nil
	}
}
func (c *postgresConn) Discard() {
	if c.conn == nil {
		return
	}
	ctx := context.Background()
	_ = c.conn.Hijack().Close(ctx)
	c.conn = nil
}

var _ Pool = PostgreSQL{}
