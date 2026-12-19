package r1profile

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestInitializeCanonicalIsolated(t *testing.T) {
	raw := os.Getenv("R1_INIT_TEST_ADMIN_URL")
	if raw == "" {
		t.Skip("isolated PostgreSQL required")
	}
	// This test creates and drops databases and creates cluster roles. Require the
	// explicitly named disposable fixture, never accept a general application DSN.
	u, err := url.Parse(raw)
	require.NoError(t, err)
	require.Equal(t, "postgres", u.Hostname())
	require.Equal(t, "/fusion_stage4_fixture", u.Path)
	ctx := context.Background()
	base, err := sql.Open("postgres", raw)
	require.NoError(t, err)
	defer base.Close()
	name := "stage4_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	defer func() { _, e := base.Exec("DROP DATABASE " + name + " WITH (FORCE)"); require.NoError(t, e) }()
	u.Path = "/" + name
	admin := u.String()
	migration := *u
	migration.User = url.UserPassword("fusion_migration_login", "stage4-migration-test")
	runtimeURL := *u
	runtimeURL.User = url.UserPassword("fusion_runtime_login", "stage4-runtime-test")
	init := func(login, password string) error {
		return InitializeCanonical(ctx, admin, migration.String(), runtimeURL.String(), login, password)
	}
	require.NoError(t, init("owner", "stage4-initial-password"))
	db, err := sql.Open("postgres", admin)
	require.NoError(t, err)
	defer db.Close()
	var originalHash string
	require.NoError(t, db.QueryRow("SELECT password_hash FROM admin_users WHERE login='owner'").Scan(&originalHash))
	_, err = db.Exec("INSERT INTO admin_mfa(admin_id,secret,enabled,last_counter) SELECT id,'fixture-encrypted',true,42 FROM admin_users WHERE login='owner'")
	require.NoError(t, err)
	_, err = db.Exec("INSERT INTO settings(key,value) VALUES('app_name','existing-name')")
	require.NoError(t, err)
	require.NoError(t, init("", ""))
	var hash, setting, secret string
	var counter int64
	require.NoError(t, db.QueryRow("SELECT password_hash FROM admin_users WHERE login='owner'").Scan(&hash))
	require.Equal(t, originalHash, hash)
	require.NoError(t, db.QueryRow("SELECT value FROM settings WHERE key='app_name'").Scan(&setting))
	require.Equal(t, "existing-name", setting)
	require.NoError(t, db.QueryRow("SELECT secret,last_counter FROM admin_mfa").Scan(&secret, &counter))
	require.Equal(t, "fixture-encrypted", secret)
	require.EqualValues(t, 42, counter)
	runtimeDB, err := sql.Open("postgres", runtimeURL.String())
	require.NoError(t, err)
	defer runtimeDB.Close()
	for _, q := range []string{"CREATE TABLE forbidden(id integer)", "ALTER TABLE users ADD COLUMN forbidden integer", "UPDATE schema_fingerprint SET source_hash='forged'", "SET ROLE fusion_migration"} {
		_, err = runtimeDB.Exec(q)
		require.Error(t, err, q)
	}
	// Unknown catalog changes must block init and leave the existing data intact.
	_, err = db.Exec("ALTER TABLE settings ADD COLUMN unexpected integer")
	require.NoError(t, err)
	require.Error(t, init("", ""))
	require.NoError(t, db.QueryRow("SELECT value FROM settings WHERE key='app_name'").Scan(&setting))
	require.Equal(t, "existing-name", setting)
}
