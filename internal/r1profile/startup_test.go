package r1profile

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/testutil"
)

func TestCanonicalStartupConfigurationAndClosedIngress(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("PORT", "8080")
	_, err := LoadStartupConfig()
	require.ErrorIs(t, err, ErrStartup)
	t.Setenv("DATABASE_URL", "fixture-selector")
	for _, port := range []string{"-1", "0", "65536", "8080/secret"} {
		t.Setenv("PORT", port)
		_, err = LoadStartupConfig()
		require.ErrorIs(t, err, ErrStartup)
	}
	t.Setenv("PORT", "8081")
	c, err := LoadStartupConfig()
	require.NoError(t, err)
	require.Equal(t, "8081", c.Port)
	s := &Startup{}
	for _, path := range []string{"/readyz", "/api/auth/verify", "/api/auth/telegram", "/api/admin/login", "/api/webhook/platega", "/api/user/orders", "/api/files/private", "/api/bot/update"} {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"role":"admin","paid":true}`))
		req.Header.Set("Authorization", "Bearer untrusted")
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, req)
		if path == "/readyz" {
			require.Equal(t, 405, w.Code)
		} else {
			require.Equal(t, 503, w.Code, path)
			require.Contains(t, w.Body.String(), `"ready":false`)
		}
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/livez", nil))
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"runtime":"r1"`)
}

func canonicalStartupFixture(t *testing.T, devices ...int64) (testutil.R1DeviceFixture, StartupConfig) {
	t.Helper()
	f := testutil.R1PaidDevices(t, func(ctx context.Context, db *sql.DB) error {
		if err := v1candidate.InstallFresh(ctx, db); err != nil {
			return err
		}
		sales, err := v1candidate.NewSalesStore(db, time.Now, nil)
		if err != nil {
			return err
		}
		_, err = sales.BeginRestore(ctx)
		return err
	}, devices...)
	return f, canonicalRuntimeConfig(t, f)
}

func canonicalRuntimeConfig(t *testing.T, f testutil.R1DeviceFixture) StartupConfig {
	t.Helper()
	role := "p208_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err := f.DB.Exec(`CREATE ROLE ` + role + ` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'p208-local-only'`)
	require.NoError(t, err)
	_, err = f.DB.Exec(`GRANT USAGE ON SCHEMA public TO ` + role + `; GRANT SELECT,INSERT,UPDATE,DELETE ON ALL TABLES IN SCHEMA public TO ` + role + `; GRANT USAGE,SELECT ON ALL SEQUENCES IN SCHEMA public TO ` + role)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := f.DB.Exec(`DROP OWNED BY ` + role)
		require.NoError(t, e)
		_, e = f.DB.Exec(`DROP ROLE ` + role)
		require.NoError(t, e)
	})
	var name string
	require.NoError(t, f.DB.QueryRow(`SELECT current_database()`).Scan(&name))
	dsn := url.URL{Scheme: "postgres", User: url.UserPassword(role, "p208-local-only"), Host: "postgres:5432", Path: "/" + name, RawQuery: "sslmode=disable&connect_timeout=3"}
	return StartupConfig{DatabaseURL: dsn.String(), Port: "8081", ShutdownTimeout: time.Second}
}

func TestCanonicalStartupSQLRejectsPrivilegedDriftAndPreservesPaidSources(t *testing.T) {
	f, c := canonicalStartupFixture(t)
	s, err := NewStartup(t.Context(), c)
	require.NoError(t, err)
	defer s.db.Close()
	require.ErrorIs(t, s.scheduler.RunR1Once(t.Context()), ErrStartup, "held startup must not catch up sources")
	var epoch string
	var count, amount int64
	require.NoError(t, f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	require.NoError(t, f.DB.QueryRow(`SELECT count(*),SUM(amount_minor) FROM financial_events`).Scan(&count, &amount))
	privileged := c
	u, err := url.Parse(c.DatabaseURL)
	require.NoError(t, err)
	u.User = url.UserPassword("p014", "p014-local-only")
	privileged.DatabaseURL = u.String()
	_, err = NewStartup(t.Context(), privileged)
	require.ErrorIs(t, err, ErrStartup)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 second'`)
	require.NoError(t, err)
	require.NoError(t, s.scheduler.RunR1Once(t.Context()))
	var actual string
	var count2, amount2 int64
	require.NoError(t, f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&actual))
	require.Equal(t, epoch, actual)
	require.NoError(t, f.DB.QueryRow(`SELECT count(*),SUM(amount_minor) FROM financial_events`).Scan(&count2, &amount2))
	require.Equal(t, count, count2)
	require.Equal(t, amount, amount2)
	restarted, err := NewStartup(t.Context(), c)
	require.NoError(t, err)
	require.NoError(t, restarted.db.Close())
	_, err = f.DB.Exec(`CREATE TABLE unexpected_legacy_writer(id integer)`)
	require.NoError(t, err)
	_, err = NewStartup(t.Context(), c)
	require.ErrorIs(t, err, ErrStartup, "no schema drift or automatic legacy install")
}

func TestCanonicalStartupSQLRestoreFenceSurvivesCancellation(t *testing.T) {
	f, c := canonicalStartupFixture(t)
	s, err := NewStartup(t.Context(), c)
	require.NoError(t, err)
	defer s.db.Close()
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 second'`)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- withCanonicalSources(ctx, s.db, func(context.Context) error { close(entered); <-release; return ctx.Err() })
	}()
	<-entered
	cancel()
	sales, err := v1candidate.NewSalesStore(f.DB, time.Now, nil)
	require.NoError(t, err)
	blocked, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	_, err = sales.BeginRestore(blocked)
	stop()
	require.Error(t, err, "cancellation must not release a callback's recovery fence")
	close(release)
	require.ErrorIs(t, <-done, context.Canceled)
	_, err = sales.BeginRestore(t.Context())
	require.NoError(t, err)
	require.ErrorIs(t, s.scheduler.RunR1Once(t.Context()), ErrStartup)
}

func TestCanonicalRestoreSQLRuntimeRoleRotatesEveryCopyAndKeepsSalesHeld(t *testing.T) {
	f, c := canonicalStartupFixture(t)
	runtimeDB, err := sql.Open("postgres", c.DatabaseURL)
	require.NoError(t, err)
	defer runtimeDB.Close()
	var privileged bool
	require.NoError(t, runtimeDB.QueryRow(`SELECT rolsuper OR rolcreatedb OR rolcreaterole FROM pg_roles WHERE rolname=current_user`).Scan(&privileged))
	require.False(t, privileged)
	var previous string
	require.NoError(t, f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&previous))
	for range 2 {
		require.NoError(t, RestoreCanonical(t.Context(), c.DatabaseURL))
		var epoch string
		var held, incomplete bool
		require.NoError(t, f.DB.QueryRow(`SELECT restore_epoch,recovery_hold,restore_completed_at IS NULL FROM security_recovery_state WHERE singleton`).Scan(&epoch, &held, &incomplete))
		require.NotEqual(t, previous, epoch)
		require.True(t, held)
		require.True(t, incomplete)
		var closed int
		require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode='recovery_hold' AND reason='restore_closed'`).Scan(&closed))
		require.Equal(t, 4, closed)
		previous = epoch
	}
}
