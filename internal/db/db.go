package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/i18n"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

const (
	// maxDBConnectAttempts — сколько раз пытаться подключиться к PostgreSQL
	// при старте, прежде чем сдаться. Покрывает случай, когда контейнер
	// приложения стартует раньше, чем PostgreSQL готов принимать соединения.
	maxDBConnectAttempts = 10
	// dbConnectRetryDelay — пауза между попытками подключения.
	dbConnectRetryDelay = 3 * time.Second
)

// Init инициализирует подключение к PostgreSQL: при необходимости создаёт
// целевую базу данных, дожидается готовности сервера, накатывает миграции
// и сидирует начальные данные.
func Init(cfg *config.Config) *sql.DB {
	migrationURL := cfg.MigrationDatabaseURL
	if migrationURL == "" {
		migrationURL = cfg.DatabaseURL
	}
	if err := ensureDatabaseExistsWithRetry(migrationURL); err != nil {
		slog.Error("Could not ensure target database exists", "error", err)
		os.Exit(1)
	}

	db, err := connectWithRetry(migrationURL)
	if err != nil {
		slog.Error("PostgreSQL connection failed", "error", err)
		os.Exit(1)
	}

	poolCtx, cancelPool := context.WithTimeout(context.Background(), 5*time.Second)
	poolErr := configurePool(poolCtx, db, cfg)
	cancelPool()
	if poolErr != nil {
		db.Close()
		panic(poolErr)
	}
	migrationConn, lockErr := db.Conn(context.Background())
	if lockErr != nil {
		panic(lockErr)
	}
	if _, lockErr = migrationConn.ExecContext(context.Background(), `SELECT pg_advisory_lock(756328019)`); lockErr != nil {
		migrationConn.Close()
		panic(lockErr)
	}
	defer func() {
		migrationConn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(756328019)`)
		migrationConn.Close()
	}()

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMP WITH TIME ZONE DEFAULT (NOW() AT TIME ZONE 'utc')
		)
	`)
	if err != nil {
		slog.Error("Failed to initialize schema_migrations table", "error", err)
		os.Exit(1)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		slog.Error("Failed to read embedded DB migrations", "error", err)
		os.Exit(1)
	}

	known := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			known[entry.Name()] = true
		}
	}
	if err := validateMigrationHistory(context.Background(), db, known); err != nil {
		slog.Error("Database schema does not match this release", "error", err)
		os.Exit(1)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		version := entry.Name()

		var applied bool
		err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)", version).Scan(&applied)
		if err != nil {
			slog.Error("Failed to check migration status", "file", version, "error", err)
			os.Exit(1)
		}

		if applied {
			continue
		}

		queryBytes, err := migrationFS.ReadFile("migrations/" + version)
		if err != nil {
			slog.Error("Failed to read migration file", "file", version, "error", err)
			os.Exit(1)
		}

		tx, err := db.Begin()
		if err != nil {
			slog.Error("Failed to begin transaction for migration", "file", version, "error", err)
			os.Exit(1)
		}

		if _, err := tx.Exec(string(queryBytes)); err != nil {
			_ = tx.Rollback()
			slog.Error("DB Migration failed", "file", version, "error", err)
			os.Exit(1)
		}

		if _, err := tx.Exec("INSERT INTO schema_migrations (version) VALUES ($1)", version); err != nil {
			_ = tx.Rollback()
			slog.Error("Failed to record migration version", "file", version, "error", err)
			os.Exit(1)
		}

		if err := tx.Commit(); err != nil {
			slog.Error("Failed to commit migration transaction", "file", version, "error", err)
			os.Exit(1)
		}

		slog.Info("Successfully applied migration", "file", version)
	}

	// Строгая проверка ошибок при ALTER TABLE
	if _, err := db.Exec("ALTER TABLE users ADD COLUMN IF NOT EXISTS agreements_accepted BOOLEAN DEFAULT FALSE"); err != nil {
		slog.Error("Failed to alter table users: agreements_accepted", "error", err)
		os.Exit(1)
	}
	if _, err := db.Exec("ALTER TABLE users ADD COLUMN IF NOT EXISTS web_token TEXT UNIQUE"); err != nil {
		slog.Error("Failed to alter table users: web_token", "error", err)
		os.Exit(1)
	}

	// Логирование ошибок сидирования настроек
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('info_text', $1) ON CONFLICT DO NOTHING`, i18n.Get("bot.other.info")); err != nil {
		slog.Error("Failed to seed settings: info_text", "error", err)
	}
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('terms_url', $1) ON CONFLICT DO NOTHING`, cfg.TermsURL); err != nil {
		slog.Error("Failed to seed settings: terms_url", "error", err)
	}
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('rules_url', $1) ON CONFLICT DO NOTHING`, cfg.RulesURL); err != nil {
		slog.Error("Failed to seed settings: rules_url", "error", err)
	}
	if _, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('privacy_url', $1) ON CONFLICT DO NOTHING`, cfg.PrivacyURL); err != nil {
		slog.Error("Failed to seed settings: privacy_url", "error", err)
	}

	if err := seedDefaultAdmin(db, cfg); err != nil {
		slog.Error("Administrator bootstrap failed; refusing ready")
		os.Exit(1)
	}

	slog.Info("PostgreSQL database initialized successfully", "max_open_conns", cfg.DBMaxOpenConns)
	if migrationURL != cfg.DatabaseURL {
		runtimeDB, err := connectWithRetry(cfg.DatabaseURL)
		if err != nil {
			panic(err)
		}
		poolCtx, cancelPool := context.WithTimeout(context.Background(), 5*time.Second)
		poolErr := configurePool(poolCtx, runtimeDB, cfg)
		cancelPool()
		if poolErr != nil {
			runtimeDB.Close()
			panic(poolErr)
		}
		// unlock before closing the dedicated migration pool (defer is idempotent).
		migrationConn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(756328019)`)
		migrationConn.Close()
		db.Close()
		return runtimeDB
	}
	return db
}

// connectWithRetry открывает соединение с целевой базой данных, повторяя
// попытки с задержкой, пока PostgreSQL не станет доступен или не будет
// исчерпан лимит попыток.
func connectWithRetry(dsn string) (*sql.DB, error) {
	var lastErr error

	for attempt := 1; attempt <= maxDBConnectAttempts; attempt++ {
		database, err := sql.Open("postgres", dsn)
		if err != nil {
			// Некорректный DSN — повторять попытки бессмысленно.
			return nil, fmt.Errorf("invalid DATABASE_URL: %w", err)
		}

		err = database.Ping()
		if err == nil {
			return database, nil
		}

		_ = database.Close()
		lastErr = describePgError(err)

		if !isRetryableError(err) {
			return nil, lastErr
		}

		slog.Warn("PostgreSQL is not reachable yet, retrying",
			"attempt", attempt,
			"max_attempts", maxDBConnectAttempts,
			"error", lastErr,
		)
		time.Sleep(dbConnectRetryDelay)
	}

	return nil, fmt.Errorf("giving up after %d attempts: %w", maxDBConnectAttempts, lastErr)
}

// ensureDatabaseExistsWithRetry дожидается доступности PostgreSQL и создаёт
// целевую базу данных, если она ещё не существует. Ошибки, связанные с
// сетью/недоступностью сервера, повторяются; ошибки аутентификации и прав
// доступа считаются постоянными и возвращаются немедленно, поскольку сами
// собой не исчезнут.
func ensureDatabaseExistsWithRetry(databaseURL string) error {
	var lastErr error

	for attempt := 1; attempt <= maxDBConnectAttempts; attempt++ {
		err := ensureDatabaseExists(databaseURL)
		if err == nil {
			return nil
		}

		lastErr = err

		if !isRetryableError(err) {
			return err
		}

		slog.Warn("PostgreSQL is not reachable yet while checking target database, retrying",
			"attempt", attempt,
			"max_attempts", maxDBConnectAttempts,
			"error", err,
		)
		time.Sleep(dbConnectRetryDelay)
	}

	return fmt.Errorf("giving up after %d attempts: %w", maxDBConnectAttempts, lastErr)
}

// ensureDatabaseExists проверяет, существует ли целевая база данных из
// DATABASE_URL, и создаёт её, если нет. Для проверки и создания используется
// служебная база "postgres" с теми же учётными данными и режимом SSL, что и
// в основном DSN.
func ensureDatabaseExists(databaseURL string) error {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		return fmt.Errorf("invalid DATABASE_URL: %w", err)
	}

	targetDB := strings.TrimPrefix(parsed.Path, "/")
	if targetDB == "" {
		return fmt.Errorf("DATABASE_URL has no database name in its path")
	}

	// Подключаемся к служебной базе "postgres" теми же кредами/хостом/SSL-режимом,
	// что и основной DSN — она есть в любой стандартной установке PostgreSQL.
	maintURL := *parsed
	maintURL.Path = "/postgres"

	maintDB, err := sql.Open("postgres", maintURL.String())
	if err != nil {
		return fmt.Errorf("failed to open maintenance connection: %w", err)
	}
	defer maintDB.Close()

	if err := maintDB.Ping(); err != nil {
		return describePgError(err)
	}

	var exists bool
	err = maintDB.QueryRow("SELECT EXISTS(SELECT 1 FROM pg_database WHERE datname = $1)", targetDB).Scan(&exists)
	if err != nil {
		return fmt.Errorf("failed to check database existence: %w", describePgError(err))
	}

	if exists {
		return nil
	}

	slog.Info("Target database does not exist, creating it", "database", targetDB)

	// CREATE DATABASE не поддерживает параметризацию имени — безопасно
	// экранируем его как идентификатор.
	_, err = maintDB.Exec(fmt.Sprintf("CREATE DATABASE %s", pq.QuoteIdentifier(targetDB)))
	if err != nil {
		if pqErr, ok := err.(*pq.Error); ok && pqErr.Code == "42P04" {
			// duplicate_database: другой процесс успел создать базу между
			// нашей проверкой и CREATE DATABASE (например, при параллельном
			// запуске нескольких реплик). Это не ошибка.
			slog.Info("Database was created concurrently by another process", "database", targetDB)
			return nil
		}
		return fmt.Errorf("failed to create database %q: %w", targetDB, describePgError(err))
	}

	slog.Info("Database created successfully", "database", targetDB)
	return nil
}

// isRetryableError сообщает, стоит ли повторять попытку после данной ошибки.
// Сетевые/temporal-ошибки (сервер ещё не поднялся, DNS ещё не готов) — стоит.
// Ошибки аутентификации и прав доступа — нет, они сами не исчезнут и должны
// быть исправлены в конфигурации.
func isRetryableError(err error) bool {
	if pqErr, ok := err.(*pq.Error); ok {
		switch pqErr.Code {
		case "28000", // invalid_authorization_specification (роль не существует)
			"28P01", // invalid_password
			"42501": // insufficient_privilege
			return false
		}
	}
	return true
}

// describePgError оборачивает ошибку PostgreSQL понятным человеку описанием
// для самых частых причин сбоя подключения при старте, не теряя исходную
// ошибку.
func describePgError(err error) error {
	if pqErr, ok := err.(*pq.Error); ok {
		switch pqErr.Code {
		case "28000":
			return fmt.Errorf("роль (пользователь) не существует — проверьте, что POSTGRES_USER совпадает с пользователем в DATABASE_URL: %w", err)
		case "28P01":
			return fmt.Errorf("неверный пароль — проверьте, что POSTGRES_PASSWORD совпадает с паролем в DATABASE_URL: %w", err)
		case "42501":
			return fmt.Errorf("недостаточно прав — пользователю нужны права CREATEDB, либо создайте целевую базу вручную: %w", err)
		case "3D000":
			return fmt.Errorf("база данных не существует: %w", err)
		}
	}
	return fmt.Errorf("%w", err)
}

func seedDefaultAdmin(db *sql.DB, cfg *config.Config) error {
	if cfg == nil {
		return fmt.Errorf("bootstrap configuration required")
	}
	if err := config.ValidateBootstrapPassword(cfg.AdminPassword); err != nil {
		return err
	}

	var adminExists bool
	err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM admin_users WHERE login = 'admin')").Scan(&adminExists)
	if err != nil {
		return fmt.Errorf("cannot check bootstrap administrator")
	}
	if adminExists {
		return nil
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(cfg.AdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("cannot hash bootstrap administrator password")
	}

	_, err = db.Exec(`
		INSERT INTO admin_users (login, password_hash, role, name, created_at)
		VALUES ('admin', $1, 'admin', 'Главный Администратор', NOW())
		ON CONFLICT (login) DO NOTHING
	`, string(hash))
	if err != nil {
		return fmt.Errorf("cannot persist bootstrap administrator")
	} else {
		slog.Info("Default root administrator initialized in database")
	}
	return nil
}

// Reject another schema baseline before executing any DDL. This release starts
// from a clean database; restoring a backup requires matching migration files.
func validateMigrationHistory(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, known map[string]bool) error {
	rows, err := db.QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return err
		}
		if !known[version] {
			return fmt.Errorf("миграция %s отсутствует в этом релизе: используйте чистую базу для новой установки или исходники, соответствующие бэкапу", version)
		}
	}
	return rows.Err()
}
