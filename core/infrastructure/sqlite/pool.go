package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zubrium/cdn/core/infrastructure/sqlstore"
	"github.com/google/uuid"
	modernsqlite "modernc.org/sqlite"
)

type sqlExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type sqlitePool struct{ database *Database }
type sqliteTx struct {
	database      *Database
	tx            *sql.Tx
	mu            sync.Mutex
	closed        bool
	notifications []string
}
type sqliteConn struct {
	database *Database
	conn     *sql.Conn
	mu       sync.Mutex
	locks    map[string]func()
	closed   bool
}
type sqliteRow struct{ scan func(...any) error }
type sqliteRows struct{ rows *sql.Rows }
type sqliteTag struct{ affected int64 }

func (d *Database) RelationalPool() sqlstore.Pool { return sqlitePool{database: d} }

func (p sqlitePool) Exec(ctx context.Context, query string, args ...any) (sqlstore.CommandTag, error) {
	if p.database == nil || p.database.SQL == nil {
		return nil, errors.New("nil SQLite database")
	}
	if payload, ok := notification(query, args); ok {
		p.database.publish([]string{payload})
		return sqliteTag{}, nil
	}
	if isTransactionAdvisoryLock(query) {
		return sqliteTag{}, nil
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return nil, err
	}
	result, err := p.database.SQL.ExecContext(ctx, rewritten, bound...)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return rowsAffected(result)
}

func (p sqlitePool) QueryRow(ctx context.Context, query string, args ...any) sqlstore.Row {
	if p.database == nil || p.database.SQL == nil {
		return errorSQLiteRow{errors.New("nil SQLite database")}
	}
	if _, ok := notification(query, args); ok {
		return valueSQLiteRow{values: []any{int64(1)}}
	}
	if isTransactionAdvisoryLock(query) {
		return valueSQLiteRow{values: []any{int64(1)}}
	}
	if key, kind, ok := advisoryCall(query, args); ok {
		return p.database.advisoryRow(ctx, nil, key, kind)
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return errorSQLiteRow{err}
	}
	return sqliteRow{scan: func(dest ...any) error {
		return normalizeScanError(p.database.SQL.QueryRowContext(ctx, rewritten, bound...).Scan, dest...)
	}}
}

func (p sqlitePool) Query(ctx context.Context, query string, args ...any) (sqlstore.Rows, error) {
	if p.database == nil || p.database.SQL == nil {
		return nil, errors.New("nil SQLite database")
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return nil, err
	}
	rows, err := p.database.SQL.QueryContext(ctx, rewritten, bound...)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return sqliteRows{rows: rows}, nil
}

func (p sqlitePool) Begin(ctx context.Context) (sqlstore.Tx, error) {
	if p.database == nil || p.database.SQL == nil {
		return nil, errors.New("nil SQLite database")
	}
	tx, err := p.database.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return &sqliteTx{database: p.database, tx: tx}, nil
}

func (p sqlitePool) Acquire(ctx context.Context) (sqlstore.Conn, error) {
	if p.database == nil || p.database.SQL == nil {
		return nil, errors.New("nil SQLite database")
	}
	conn, err := p.database.SQL.Conn(ctx)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return &sqliteConn{database: p.database, conn: conn, locks: make(map[string]func())}, nil
}

func (p sqlitePool) Close() error {
	if p.database == nil {
		return nil
	}
	return p.database.Close()
}

func (t *sqliteTx) Exec(ctx context.Context, query string, args ...any) (sqlstore.CommandTag, error) {
	if t == nil || t.tx == nil {
		return nil, errors.New("SQLite transaction is unavailable")
	}
	if payload, ok := notification(query, args); ok {
		t.mu.Lock()
		t.notifications = append(t.notifications, payload)
		t.mu.Unlock()
		return sqliteTag{}, nil
	}
	if isTransactionAdvisoryLock(query) {
		return sqliteTag{}, nil
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return nil, err
	}
	result, err := t.tx.ExecContext(ctx, rewritten, bound...)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return rowsAffected(result)
}

func (t *sqliteTx) QueryRow(ctx context.Context, query string, args ...any) sqlstore.Row {
	if t == nil || t.tx == nil {
		return errorSQLiteRow{errors.New("SQLite transaction is unavailable")}
	}
	if _, ok := notification(query, args); ok {
		return valueSQLiteRow{values: []any{int64(1)}}
	}
	if isTransactionAdvisoryLock(query) {
		return valueSQLiteRow{values: []any{int64(1)}}
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return errorSQLiteRow{err}
	}
	return sqliteRow{scan: func(dest ...any) error {
		return normalizeScanError(t.tx.QueryRowContext(ctx, rewritten, bound...).Scan, dest...)
	}}
}

func (t *sqliteTx) Query(ctx context.Context, query string, args ...any) (sqlstore.Rows, error) {
	if t == nil || t.tx == nil {
		return nil, errors.New("SQLite transaction is unavailable")
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return nil, err
	}
	rows, err := t.tx.QueryContext(ctx, rewritten, bound...)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return sqliteRows{rows: rows}, nil
}

func (t *sqliteTx) NextEngineDataRevision(ctx context.Context) (int64, error) {
	if t == nil || t.tx == nil {
		return 0, errors.New("SQLite transaction is unavailable")
	}
	var revision int64
	err := t.tx.QueryRowContext(ctx, `UPDATE engine_data_revision_seq SET value=value+1 WHERE singleton=1 RETURNING value`).Scan(&revision)
	if err != nil {
		return 0, fmt.Errorf("allocate SQLite engine data revision: %w", classifySQLiteError(err))
	}
	return revision, nil
}

func (t *sqliteTx) Commit(ctx context.Context) error {
	if t == nil || t.tx == nil {
		return errors.New("SQLite transaction is unavailable")
	}
	if err := ctx.Err(); err != nil {
		_ = t.Rollback(context.Background())
		return err
	}
	if err := t.tx.Commit(); err != nil {
		return classifySQLiteError(err)
	}
	t.mu.Lock()
	notifications := append([]string(nil), t.notifications...)
	t.closed = true
	t.mu.Unlock()
	t.database.publish(notifications)
	return nil
}

func (t *sqliteTx) Rollback(_ context.Context) error {
	if t == nil || t.tx == nil {
		return nil
	}
	err := t.tx.Rollback()
	t.mu.Lock()
	t.closed = true
	t.notifications = nil
	t.mu.Unlock()
	if errors.Is(err, sql.ErrTxDone) {
		return nil
	}
	return classifySQLiteError(err)
}

func (c *sqliteConn) Exec(ctx context.Context, query string, args ...any) (sqlstore.CommandTag, error) {
	if c == nil || c.conn == nil {
		return nil, errors.New("SQLite connection is unavailable")
	}
	if key, kind, ok := advisoryCall(query, args); ok {
		if kind == "lock" {
			if err := c.acquire(ctx, key); err != nil {
				return nil, err
			}
			return sqliteTag{}, nil
		}
		if kind == "unlock" {
			return sqliteTag{}, errors.New("advisory unlock requires QueryRow")
		}
	}
	if isTransactionAdvisoryLock(query) {
		return sqliteTag{}, nil
	}
	if payload, ok := notification(query, args); ok {
		c.database.publish([]string{payload})
		return sqliteTag{}, nil
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return nil, err
	}
	result, err := c.conn.ExecContext(ctx, rewritten, bound...)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return rowsAffected(result)
}

func (c *sqliteConn) QueryRow(ctx context.Context, query string, args ...any) sqlstore.Row {
	if c == nil || c.conn == nil {
		return errorSQLiteRow{errors.New("SQLite connection is unavailable")}
	}
	if key, kind, ok := advisoryCall(query, args); ok {
		return c.database.advisoryRow(ctx, c, key, kind)
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return errorSQLiteRow{err}
	}
	return sqliteRow{scan: func(dest ...any) error {
		return normalizeScanError(c.conn.QueryRowContext(ctx, rewritten, bound...).Scan, dest...)
	}}
}

func (c *sqliteConn) Query(ctx context.Context, query string, args ...any) (sqlstore.Rows, error) {
	if c == nil || c.conn == nil {
		return nil, errors.New("SQLite connection is unavailable")
	}
	rewritten, bound, err := rewriteSQL(query, args)
	if err != nil {
		return nil, err
	}
	rows, err := c.conn.QueryContext(ctx, rewritten, bound...)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return sqliteRows{rows: rows}, nil
}

func (c *sqliteConn) Begin(ctx context.Context) (sqlstore.Tx, error) {
	if c == nil || c.conn == nil {
		return nil, errors.New("SQLite connection is unavailable")
	}
	tx, err := c.conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, classifySQLiteError(err)
	}
	return &sqliteTx{database: c.database, tx: tx}, nil
}

func (c *sqliteConn) Release() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	for key, release := range c.locks {
		release()
		delete(c.locks, key)
	}
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (c *sqliteConn) Discard() { c.Release() }

func (c *sqliteConn) acquire(ctx context.Context, key string) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("SQLite connection is unavailable")
	}
	if _, exists := c.locks[key]; exists {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()
	release, err := c.database.advisory.acquire(ctx, key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		release()
		return errors.New("SQLite connection is unavailable")
	}
	if previous, exists := c.locks[key]; exists {
		c.mu.Unlock()
		release()
		_ = previous
		return nil
	}
	c.locks[key] = release
	c.mu.Unlock()
	return nil
}

func (c *sqliteConn) unlock(key string) bool {
	c.mu.Lock()
	release, exists := c.locks[key]
	delete(c.locks, key)
	c.mu.Unlock()
	if exists {
		release()
	}
	return exists
}

func notification(query string, args []any) (string, bool) {
	if !strings.Contains(strings.ToLower(query), "pg_notify(") {
		return "", false
	}
	if len(args) > 0 {
		return fmt.Sprint(args[len(args)-1]), true
	}
	if strings.Contains(query, "'core_cache_invalidation','*'") {
		return "*", true
	}
	return "*", true
}

func isTransactionAdvisoryLock(query string) bool {
	return strings.Contains(strings.ToLower(query), "pg_advisory_xact_lock(")
}

func advisoryCall(query string, args []any) (key, kind string, ok bool) {
	lower := strings.ToLower(query)
	switch {
	case strings.Contains(lower, "pg_try_advisory_lock("):
		kind = "try"
	case strings.Contains(lower, "pg_advisory_unlock("):
		kind = "unlock"
	case strings.Contains(lower, "pg_advisory_lock("):
		kind = "lock"
	default:
		return "", "", false
	}
	if len(args) == 0 {
		return "", "", false
	}
	return fmt.Sprint(args[0]), kind, true
}

func rowsAffected(result sql.Result) (sqliteTag, error) {
	count, err := result.RowsAffected()
	return sqliteTag{affected: count}, err
}

func (t sqliteTag) RowsAffected() int64 { return t.affected }

func (r sqliteRow) Scan(dest ...any) error { return normalizeScanError(r.scan, dest...) }

type errorSQLiteRow struct{ err error }

func (r errorSQLiteRow) Scan(...any) error { return r.err }

type valueSQLiteRow struct{ values []any }

func (r valueSQLiteRow) Scan(dest ...any) error {
	if len(dest) != len(r.values) {
		return fmt.Errorf("SQLite row has %d values, scan requested %d", len(r.values), len(dest))
	}
	for i, value := range r.values {
		if err := assignSQLiteValue(dest[i], value); err != nil {
			return err
		}
	}
	return nil
}

func (r sqliteRows) Next() bool             { return r.rows.Next() }
func (r sqliteRows) Scan(dest ...any) error { return normalizeScanError(r.rows.Scan, dest...) }
func (r sqliteRows) Err() error             { return classifySQLiteError(r.rows.Err()) }
func (r sqliteRows) Close() error           { return r.rows.Close() }

type scanFunc func(...any) error

func normalizeScanError(scan scanFunc, dest ...any) error {
	raw := make([]any, len(dest))
	post := make([]func() error, len(dest))
	for i, target := range dest {
		switch typed := target.(type) {
		case *sql.NullTime:
			value := new(sql.NullString)
			raw[i] = value
			post[i] = func() error {
				if !value.Valid {
					typed.Valid = false
					return nil
				}
				parsed, err := time.Parse(time.RFC3339Nano, value.String)
				if err != nil {
					return err
				}
				typed.Time, typed.Valid = parsed, true
				return nil
			}
		case *time.Time:
			value := new(sql.NullString)
			raw[i] = value
			post[i] = func() error {
				if !value.Valid {
					return errors.New("unexpected NULL timestamp")
				}
				parsed, err := time.Parse(time.RFC3339Nano, value.String)
				if err == nil {
					*typed = parsed
				}
				return err
			}
		case **time.Time:
			value := new(sql.NullString)
			raw[i] = value
			post[i] = func() error {
				if !value.Valid {
					*typed = nil
					return nil
				}
				parsed, err := time.Parse(time.RFC3339Nano, value.String)
				if err == nil {
					*typed = &parsed
				}
				return err
			}
		case *[]string:
			value := new(sql.NullString)
			raw[i] = value
			post[i] = func() error {
				if !value.Valid {
					*typed = nil
					return nil
				}
				var decoded []string
				if err := json.Unmarshal([]byte(value.String), &decoded); err != nil {
					return err
				}
				*typed = decoded
				return nil
			}
		case *[]uuid.UUID:
			value := new(sql.NullString)
			raw[i] = value
			post[i] = func() error {
				if !value.Valid {
					*typed = nil
					return nil
				}
				var decoded []uuid.UUID
				if err := json.Unmarshal([]byte(value.String), &decoded); err != nil {
					return fmt.Errorf("decode SQLite UUID array: %w", err)
				}
				*typed = decoded
				return nil
			}
		case *json.RawMessage:
			value := new(sql.NullString)
			raw[i] = value
			post[i] = func() error {
				if !value.Valid {
					*typed = nil
					return nil
				}
				*typed = append((*typed)[:0], value.String...)
				return nil
			}
		default:
			raw[i] = target
		}
	}
	if err := scan(raw...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sqlstore.ErrNoRows
		}
		return classifySQLiteError(err)
	}
	for _, convert := range post {
		if convert != nil {
			if err := convert(); err != nil {
				return err
			}
		}
	}
	return nil
}

func assignSQLiteValue(target, value any) error {
	switch typed := target.(type) {
	case *bool:
		switch v := value.(type) {
		case bool:
			*typed = v
		case int64:
			*typed = v != 0
		default:
			return fmt.Errorf("cannot scan SQLite %T into bool", value)
		}
		return nil
	case *string:
		*typed = fmt.Sprint(value)
		return nil
	default:
		return fmt.Errorf("unsupported SQLite immediate row target %T", target)
	}
}

func classifySQLiteError(err error) error {
	if err == nil {
		return nil
	}
	var sqliteErr *modernsqlite.Error
	if errors.As(err, &sqliteErr) {
		if sqliteErr.Code() == 2067 || sqliteErr.Code() == 1555 {
			return fmt.Errorf("%w: %w", sqlstore.ErrUniqueViolation, err)
		}
		if sqliteErr.Code()&0xff == 5 {
			return fmt.Errorf("%w: %w", sqlstore.ErrBusy, err)
		}
	}
	return err
}

type advisoryLocks struct {
	mu    sync.Mutex
	locks map[string]*advisoryLock
}
type advisoryLock struct {
	token      chan struct{}
	references int
}

func (m *advisoryLocks) acquire(ctx context.Context, key string) (func(), error) {
	if ctx == nil || key == "" {
		return nil, errors.New("invalid SQLite advisory lock")
	}
	m.mu.Lock()
	if m.locks == nil {
		m.locks = make(map[string]*advisoryLock)
	}
	lock := m.locks[key]
	if lock == nil {
		lock = &advisoryLock{token: make(chan struct{}, 1)}
		lock.token <- struct{}{}
		m.locks[key] = lock
	}
	lock.references++
	m.mu.Unlock()
	select {
	case <-ctx.Done():
		m.releaseReference(key, lock)
		return nil, ctx.Err()
	case <-lock.token:
		var once sync.Once
		return func() { once.Do(func() { lock.token <- struct{}{}; m.releaseReference(key, lock) }) }, nil
	}
}

func (m *advisoryLocks) tryAcquire(key string) (func(), bool) {
	m.mu.Lock()
	if m.locks == nil {
		m.locks = make(map[string]*advisoryLock)
	}
	lock := m.locks[key]
	if lock == nil {
		lock = &advisoryLock{token: make(chan struct{}, 1)}
		lock.token <- struct{}{}
		m.locks[key] = lock
	}
	lock.references++
	m.mu.Unlock()
	select {
	case <-lock.token:
		var once sync.Once
		return func() { once.Do(func() { lock.token <- struct{}{}; m.releaseReference(key, lock) }) }, true
	default:
		m.releaseReference(key, lock)
		return nil, false
	}
}

func (m *advisoryLocks) releaseReference(key string, lock *advisoryLock) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lock.references--
	if lock.references == 0 {
		delete(m.locks, key)
	}
}

func (d *Database) advisoryRow(ctx context.Context, conn *sqliteConn, key, kind string) sqlstore.Row {
	if key == "" {
		return errorSQLiteRow{errors.New("SQLite advisory lock key is missing")}
	}
	switch kind {
	case "unlock":
		if conn == nil {
			return valueSQLiteRow{values: []any{false}}
		}
		return valueSQLiteRow{values: []any{conn.unlock(key)}}
	case "try":
		release, ok := d.advisory.tryAcquire(key)
		if ok && conn != nil {
			conn.mu.Lock()
			conn.locks[key] = release
			conn.mu.Unlock()
		} else if ok {
			release()
		}
		return valueSQLiteRow{values: []any{ok}}
	case "lock":
		if conn == nil {
			return errorSQLiteRow{errors.New("SQLite advisory lock requires a connection")}
		}
		if err := conn.acquire(ctx, key); err != nil {
			return errorSQLiteRow{err}
		}
		return valueSQLiteRow{values: []any{true}}
	default:
		return errorSQLiteRow{errors.New("unsupported SQLite advisory lock operation")}
	}
}

var _ sqlstore.Pool = sqlitePool{}
var _ sqlstore.Tx = (*sqliteTx)(nil)
var _ sqlstore.Conn = (*sqliteConn)(nil)

var _ = (*modernsqlite.Error)(nil)
