package repository

import (
	"context"
	"database/sql"
	"errors"
	"remnawave-fusion/internal/mediaguard"
	"time"
)

// WithMediaGC holds one shared lease through nested metadata transactions and
// physical storage deletion. All consumer SQL must use the bound repository,
// so even a one-connection pool cannot deadlock on its own checked-out slot.
func (r *Repository) WithMediaGC(ctx context.Context, use func(context.Context, *Repository) error) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	consume := func(ctx context.Context, conn *sql.Conn) error { return use(ctx, newRepository(r.conn, conn)) }
	if conn, ok := r.db.(*sql.Conn); ok {
		return mediaguard.WithExistingConnection(ctx, conn, false, consume)
	}
	if _, ok := r.db.(*sql.Tx); ok {
		return errors.New("media GC lease must precede transaction")
	}
	return mediaguard.WithConnection(ctx, r.conn, false, consume)
}
