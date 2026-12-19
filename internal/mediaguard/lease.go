// Package mediaguard coordinates immutable media copying with physical GC.
package mediaguard

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"
)

// One key in the one-bigint advisory-lock namespace, shared by all media backends.
const Key int64 = 746249623

// WithConnection holds a session lease on the same connection used by the
// consumer. An exclusive lease must precede BEGIN/snapshot creation: acquiring
// it inside REPEATABLE READ could leave a pre-GC snapshot after waiting for GC.
// The explicit deadline bounds waiting and work; cancellation discards a session
// whose unlock cannot be confirmed rather than returning its lock to the pool.
func WithConnection(ctx context.Context, db *sql.DB, exclusive bool, use func(context.Context, *sql.Conn) error) error {
	if ctx == nil || db == nil || use == nil {
		return errors.New("media lease requires context, database and consumer")
	}
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("media lease requires an explicit deadline")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return WithExistingConnection(ctx, conn, exclusive, use)
}

// WithExistingConnection reuses a caller's session (for example a serialized
// support command), without checking out or closing another pool connection.
func WithExistingConnection(ctx context.Context, conn *sql.Conn, exclusive bool, use func(context.Context, *sql.Conn) error) error {
	if ctx == nil || conn == nil || use == nil {
		return errors.New("media lease requires context, connection and consumer")
	}
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("media lease requires an explicit deadline")
	}
	var err error
	discard := func() { _ = conn.Raw(func(any) error { return driver.ErrBadConn }) }
	lock, unlock := `SELECT pg_advisory_lock_shared($1)`, `SELECT pg_advisory_unlock_shared($1)`
	if exclusive {
		lock, unlock = `SELECT pg_advisory_lock($1)`, `SELECT pg_advisory_unlock($1)`
	}
	if _, err = conn.ExecContext(ctx, lock, Key); err != nil {
		discard()
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var released bool
		if e := conn.QueryRowContext(cleanup, unlock, Key).Scan(&released); e != nil || !released {
			discard()
		}
	}()
	if err = use(ctx, conn); err != nil {
		return err
	}
	return ctx.Err()
}
