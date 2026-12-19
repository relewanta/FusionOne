package db

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
)

func TestPoolBudgetBoundaries(t *testing.T) {
	for _, row := range []struct {
		name                               string
		open, idle, reserve, max, reserved int
		valid                              bool
	}{
		{"exact", 5, 5, 2, 10, 3, true},
		{"over", 6, 4, 2, 10, 3, false},
		{"minimum", 2, 0, 1, 3, 0, true},
		{"unlimited", 0, 0, 1, 10, 3, false},
		{"migration_needs_two", 1, 0, 1, 10, 3, false},
		{"negative_idle", 2, -1, 1, 10, 3, false},
		{"idle_over_open", 2, 3, 1, 10, 3, false},
		{"no_reserve", 2, 0, 0, 10, 3, false},
		{"all_reserved", 2, 0, 1, 10, 10, false},
		{"negative_reserved", 2, 0, 1, 10, -1, false},
		{"missing_capacity", 2, 0, 1, 0, 0, false},
		{"open_overflow", math.MaxInt, 0, 2, 10, 3, false},
		{"reserve_overflow", 2, 0, math.MaxInt, 10, 3, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			err := validatePoolBudget(&config.Config{DBMaxOpenConns: row.open, DBMaxIdleConns: row.idle,
				DBOperationalReserve: row.reserve}, row.max, row.reserved)
			require.Equal(t, row.valid, err == nil)
		})
	}
}

func TestPoolOperationalReserveSQL(t *testing.T) {
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires explicit owned scratch PostgreSQL")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	// Controller supplies a fresh PG10/3-reserved server; never run on existing DBs.
	var max, reserved int
	require.NoError(t, admin.QueryRow(`SELECT current_setting('max_connections')::int,
current_setting('superuser_reserved_connections')::int`).Scan(&max, &reserved))
	require.Equal(t, 10, max)
	require.Equal(t, 3, reserved)
	_, err = admin.Exec(`CREATE ROLE pool_p077 LOGIN PASSWORD 'pool-p077-local-only' NOSUPERUSER`)
	require.NoError(t, err)
	defer admin.Exec(`DROP ROLE pool_p077`)
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	parsed.User = url.UserPassword("pool_p077", "pool-p077-local-only")
	app, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	defer app.Close()
	cfg := &config.Config{DBMaxOpenConns: 2, DBMaxIdleConns: 0, DBOperationalReserve: 2}
	require.NoError(t, configurePool(t.Context(), app, cfg))
	require.Equal(t, 2, app.Stats().MaxOpenConnections)
	for i := 0; i < 2; i++ {
		conn, err := app.Conn(t.Context())
		require.NoError(t, err)
		defer conn.Close()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	extra, err := app.Conn(ctx)
	if extra != nil {
		extra.Close()
	}
	require.True(t, errors.Is(err, context.DeadlineExceeded), "saturated app pool must wait")
	operator, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	defer operator.Close()
	ctx, cancelOperator := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancelOperator()
	require.NoError(t, operator.PingContext(ctx), "ordinary operator connection must remain available")
	// Validate an independent pool against actual server limits, before pool mutation.
	cfg.DBMaxOpenConns = 6
	require.Error(t, configurePool(t.Context(), operator, cfg))
	require.Zero(t, operator.Stats().MaxOpenConnections)
	cfg.DBMaxOpenConns = 5
	require.NoError(t, configurePool(t.Context(), operator, cfg))
	require.Equal(t, 5, operator.Stats().MaxOpenConnections)
	cancelled, cancelNow := context.WithCancel(t.Context())
	cancelNow()
	require.Error(t, configurePool(cancelled, operator, cfg), "unverifiable server capacity closes startup")
}
