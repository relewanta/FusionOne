package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"remnawave-fusion/internal/config"
)

func validatePoolBudget(cfg *config.Config, serverMax, serverReserved int) error {
	if cfg.DBMaxOpenConns < 2 || cfg.DBMaxIdleConns < 0 || cfg.DBMaxIdleConns > cfg.DBMaxOpenConns ||
		cfg.DBOperationalReserve < 1 || serverMax < 1 || serverReserved < 0 || serverReserved >= serverMax ||
		cfg.DBOperationalReserve > serverMax-serverReserved ||
		cfg.DBMaxOpenConns > serverMax-serverReserved-cfg.DBOperationalReserve {
		return errors.New("database pool exceeds PostgreSQL connection budget or leaves no operational reserve")
	}
	return nil
}

// Verify the actual server, including PostgreSQL 16+ reserved-role connections.
// This is a per-process admission check, not coordination between deployments.
func configurePool(ctx context.Context, database *sql.DB, cfg *config.Config) error {
	var serverMax, superuserReserved, roleReserved int
	if err := database.QueryRowContext(ctx, `SELECT current_setting('max_connections')::int,
current_setting('superuser_reserved_connections')::int,
COALESCE(NULLIF(current_setting('reserved_connections', true), ''), '0')::int`).Scan(
		&serverMax, &superuserReserved, &roleReserved); err != nil {
		return errors.New("cannot verify PostgreSQL connection reserve")
	}
	if err := validatePoolBudget(cfg, serverMax, superuserReserved+roleReserved); err != nil {
		return err
	}
	database.SetMaxOpenConns(cfg.DBMaxOpenConns)
	database.SetMaxIdleConns(cfg.DBMaxIdleConns)
	database.SetConnMaxLifetime(15 * time.Minute)
	database.SetConnMaxIdleTime(5 * time.Minute)
	return nil
}
