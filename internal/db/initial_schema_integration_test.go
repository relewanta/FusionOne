package db

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestInitialSchemaAndMigrationHistory(t *testing.T) {
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set")
	}
	database, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer database.Close()
	tx, err := database.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	schema := "initial_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = tx.Exec(`CREATE SCHEMA ` + schema + `;SET LOCAL search_path TO ` + schema + `,public`)
	require.NoError(t, err)
	raw, err := migrationFS.ReadFile("migrations/001_initial_schema.sql")
	require.NoError(t, err)
	_, err = tx.Exec(string(raw))
	require.NoError(t, err)
	var count int
	require.NoError(t, tx.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, tx.QueryRow(`SELECT COUNT(*) FROM tariffs WHERE price=199 AND duration_days=30 AND included_devices=3`).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, tx.QueryRow(`SELECT COUNT(*) FROM notification_scenarios`).Scan(&count))
	require.Greater(t, count, 10)
	require.NoError(t, tx.QueryRow(`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema=$1 AND table_name='users' AND column_name IN ('notification_step','trial_used','balance','auto_renew_tariff','last_tariff')`, schema).Scan(&count))
	require.Zero(t, count)
	var faq string
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='faq_text'`).Scan(&faq))
	require.Contains(t, faq, "Как подключить VPN?")
	_, err = tx.Exec(`UPDATE settings SET value='Моя инструкция' WHERE key='faq_text'`)
	require.NoError(t, err)
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='faq_text'`).Scan(&faq))
	require.Equal(t, "Моя инструкция", faq)
	// Upgrade from the preceding baseline keeps existing accounts, content and pending requests.
	existingID := uuid.New()
	_, err = tx.Exec(`INSERT INTO users(id,email,devices_count,expire_at)VALUES($1,'migration@example.test',5,NOW()+INTERVAL '30 days');`, existingID)
	require.NoError(t, err)
	_, err = tx.Exec(`INSERT INTO initial_benefit_pending(user_id,days)VALUES($1,2)`, existingID)
	require.NoError(t, err)
	upgrade, err := migrationFS.ReadFile("migrations/002_consent_and_trials.sql")
	require.NoError(t, err)
	_, err = tx.Exec(string(upgrade))
	require.NoError(t, err)
	var devices int
	require.NoError(t, tx.QueryRow(`SELECT devices_count FROM users WHERE id=$1 AND expire_at>NOW()`, existingID).Scan(&devices))
	require.Equal(t, 5, devices)
	require.NoError(t, tx.QueryRow(`SELECT devices FROM initial_benefit_pending WHERE user_id=$1`, existingID).Scan(&devices))
	require.Equal(t, 3, devices)
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='faq_text'`).Scan(&faq))
	require.Equal(t, "Моя инструкция", faq)
	for _, name := range []string{"003_explicit_trial_servers.sql", "004_trial_bypass.sql"} {
		raw, err := migrationFS.ReadFile("migrations/" + name)
		require.NoError(t, err)
		_, err = tx.Exec(string(raw))
		require.NoError(t, err)
	}
	var trialBytes int64
	require.NoError(t, tx.QueryRow(`SELECT bypass_bytes FROM initial_benefit_pending WHERE user_id=$1`, existingID).Scan(&trialBytes))
	require.Zero(t, trialBytes, "existing requests must not receive a new traffic allowance during upgrade")
	faqMigration, err := migrationFS.ReadFile("migrations/005_faq_without_introduction.sql")
	require.NoError(t, err)
	for _, row := range [][2]string{
		{"Старая шапка\n<b>Оплата?</b>\nОтвет\n\n<b>Устройства?</b>\nТри", "<b>Оплата?</b>\nОтвет\n\n<b>Устройства?</b>\nТри"},
		{"Только старое вступление", ""},
		{"Шапка\n<B>Вопрос?</B>\nОтвет &amp; текст", "<B>Вопрос?</B>\nОтвет &amp; текст"},
		{"", ""},
	} {
		_, err = tx.Exec(`UPDATE settings SET value=$1 WHERE key='faq_text'`, row[0])
		require.NoError(t, err)
		for attempt := 0; attempt < 2; attempt++ {
			_, err = tx.Exec(string(faqMigration))
			require.NoError(t, err)
			require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='faq_text'`).Scan(&faq))
			require.Equal(t, row[1], faq, "only the obsolete introduction should be removed")
		}
	}
	// Splitting the collection preserves both copies and removes the old key.
	_, err = tx.Exec(`UPDATE settings SET value='<b>Сохранённый вопрос?</b>Ответ' WHERE key='faq_text'`)
	require.NoError(t, err)
	split, err := migrationFS.ReadFile("migrations/006_separate_faq_surfaces.sql")
	require.NoError(t, err)
	_, err = tx.Exec(string(split))
	require.NoError(t, err)
	var landing, account, enabled string
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='landing_faq_text'`).Scan(&landing))
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='account_faq_text'`).Scan(&account))
	require.Equal(t, "<b>Сохранённый вопрос?</b>Ответ", landing)
	require.Equal(t, landing, account)
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='account_faq_enabled'`).Scan(&enabled))
	require.Equal(t, "true", enabled)
	require.NoError(t, tx.QueryRow(`SELECT COUNT(*) FROM settings WHERE key='faq_text'`).Scan(&count))
	require.Zero(t, count)
	_, err = tx.Exec(`UPDATE settings SET value=CASE key WHEN 'landing_faq_text' THEN '<b>Лендинг?</b>Один ответ' WHEN 'account_faq_text' THEN '<b>Кабинет?</b>Другой ответ' ELSE 'false' END WHERE key IN ('landing_faq_text','account_faq_text','account_faq_enabled')`)
	require.NoError(t, err)
	_, err = tx.Exec(string(split))
	require.NoError(t, err)
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='landing_faq_text'`).Scan(&landing))
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='account_faq_text'`).Scan(&account))
	require.NotEqual(t, landing, account, "repeat migration must not overwrite independent changes")
	require.NoError(t, tx.QueryRow(`SELECT value FROM settings WHERE key='account_faq_enabled'`).Scan(&enabled))
	require.Equal(t, "false", enabled, "a disabled block must stay disabled")
	_, err = tx.Exec(`CREATE TABLE schema_migrations(version TEXT PRIMARY KEY)`)
	require.NoError(t, err)
	known := map[string]bool{"001_initial_schema.sql": true}
	require.NoError(t, validateMigrationHistory(t.Context(), tx, known))
	_, err = tx.Exec(`INSERT INTO schema_migrations VALUES('001_initial_schema.sql')`)
	require.NoError(t, err)
	require.NoError(t, validateMigrationHistory(t.Context(), tx, known))
	_, err = tx.Exec(`INSERT INTO schema_migrations VALUES('028_scoped_single_use_promos.sql')`)
	require.NoError(t, err)
	require.ErrorContains(t, validateMigrationHistory(t.Context(), tx, known), "чистую базу")
}
