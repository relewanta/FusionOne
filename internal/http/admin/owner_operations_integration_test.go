package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func ownerOperationsLab(t *testing.T) (*sql.DB, *Handler, context.Context) {
	t.Helper()
	db, h, ctx := ownerLab(t)
	h.cfg = &config.Config{JWTAdminSecret: strings.Repeat("o", 40)}
	h.services = &service.Services{Admin: service.NewAdminService(h.repo), Bypass: service.NewBypassService(h.repo, nil)}
	return db, h, ctx
}
func operationHTTP(t *testing.T, h *Handler, ctx context.Context, kind, method, path, revision string, data any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	r := httptest.NewRequest(method, path, bytes.NewReader(raw)).WithContext(ctx)
	r.Header.Set("If-Match", revision)
	// Actual owner middleware establishes claims/principal from the signed cookie
	// and current SQL membership, including for sensitive team operations.
	p := actor.FromContext(ctx)
	id, err := strconv.Atoi(p.ID)
	require.NoError(t, err)
	token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, id, "owner-fixture", "admin")
	require.NoError(t, err)
	r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
	var fn http.HandlerFunc
	switch kind {
	case "logo":
		fn = h.HandleWebAdminSetLogo
	case "bypass":
		fn = h.HandleBypassConfig
	case "team":
		fn = h.HandleWebAdminTeam
	}
	w := httptest.NewRecorder()
	middleware.RequireAdmin(h.cfg.JWTAdminSecret, fn, h.repo.AdminUser)(w, r)
	return w
}
func settingsSnapshotToken(t *testing.T, h *Handler, ctx context.Context) string {
	t.Helper()
	s, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	return nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(s).Revision)
}
func syntheticLogo(t *testing.T, r uint8) string {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	im.Set(0, 0, color.NRGBA{R: r, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, im))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}
func teamToken(t *testing.T, h *Handler, ctx context.Context, id int) string {
	t.Helper()
	u, err := h.repo.AdminUser.GetByID(ctx, id)
	require.NoError(t, err)
	token, err := h.repo.OwnerTeamRevision(ctx, *u)
	require.NoError(t, err)
	return token
}
func bypassToken(t *testing.T, h *Handler, ctx context.Context) string {
	t.Helper()
	c, err := h.repo.Bypass.Config(ctx)
	require.NoError(t, err)
	token, err := h.repo.OwnerBypassRevision(ctx, c)
	require.NoError(t, err)
	return token
}
func TestOwnerMutationSQLLogoAtomicityAndABA(t *testing.T) {
	db, h, ctx := ownerOperationsLab(t)
	a := settingsSnapshotToken(t, h, ctx)
	logoA, logoB := syntheticLogo(t, 20), syntheticLogo(t, 80)
	save := func(image, revision string) *httptest.ResponseRecorder {
		return operationHTTP(t, h, ctx, "logo", "POST", "/api/admin/logo", "", map[string]string{"logo_base64": image, "expected_revision": revision})
	}
	require.Equal(t, 428, save(logoA, "").Code)
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'settings') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, save(logoA, a).Code)
	_, err = h.repo.Settings.Get(ctx, "app_logo")
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.Equal(t, a, settingsSnapshotToken(t, h, ctx))
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	a1 := responseRevision(t, save(logoA, a))
	b := responseRevision(t, save(logoB, a1))
	a2 := responseRevision(t, save(logoA, b))
	require.NotEqual(t, a1, a2)
	require.Equal(t, 409, save(logoB, a1).Code)
	require.Equal(t, a2, settingsSnapshotToken(t, h, ctx))
	stored, err := h.repo.Settings.Get(ctx, "app_logo")
	require.NoError(t, err)
	require.Equal(t, logoA, stored)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&audit))
	require.NotContains(t, audit, logoA)
	require.NotContains(t, audit, logoB)
}
func TestOwnerMutationSQLBypassConfigAuditAndDirtyRollback(t *testing.T) {
	db, h, ctx := ownerOperationsLab(t)
	initial := repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}
	require.NoError(t, h.repo.Bypass.SaveConfig(ctx, initial))
	user := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id) VALUES($1)`, user)
	require.NoError(t, err)
	require.NoError(t, h.repo.Bypass.EnsureAccount(ctx, user, "synthetic-short"))
	_, err = db.Exec(`UPDATE bypass_accounts SET dirty=FALSE`)
	require.NoError(t, err)
	a := bypassToken(t, h, ctx)
	save := func(revision string, enabled bool) *httptest.ResponseRecorder {
		return operationHTTP(t, h, ctx, "bypass", "POST", "/api/admin/bypass", "", map[string]any{"enabled": enabled, "squad_ids": []string{}, "expected_revision": revision})
	}
	require.Equal(t, 428, save("", false).Code)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'bypass_config') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, save(a, false).Code)
	current, err := h.repo.Bypass.Config(ctx)
	require.NoError(t, err)
	require.Equal(t, initial, current)
	require.Equal(t, a, bypassToken(t, h, ctx))
	var dirty bool
	require.NoError(t, db.QueryRow(`SELECT dirty FROM bypass_accounts WHERE user_id=$1`, user).Scan(&dirty))
	require.False(t, dirty)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	w := save(a, false)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NoError(t, db.QueryRow(`SELECT dirty FROM bypass_accounts WHERE user_id=$1`, user).Scan(&dirty))
	require.True(t, dirty)
	disabled, err := h.repo.Bypass.Config(ctx)
	require.NoError(t, err)
	a1 := bypassToken(t, h, ctx)
	require.NoError(t, h.repo.Bypass.SaveConfig(ctx, initial))
	require.NoError(t, h.repo.Bypass.SaveConfig(ctx, disabled))
	a2 := bypassToken(t, h, ctx)
	require.NotEqual(t, a1, a2)
	require.Equal(t, 409, save(a1, false).Code)
	// No configured Panel means enabling must fail closed without any SQL change.
	require.Equal(t, 503, save(a2, true).Code)
	require.Equal(t, a2, bypassToken(t, h, ctx))
	get := operationHTTP(t, h, ctx, "bypass", "GET", "/api/admin/bypass", "", nil)
	require.Equal(t, 200, get.Code)
	require.Contains(t, get.Body.String(), a2)
}
func TestOwnerMutationSQLTeamAuditCredentialsAndABA(t *testing.T) {
	db, h, ctx := ownerOperationsLab(t)
	const login = "private_member_17"
	const password = "  SYNTHETIC_PRIVATE_PASSWORD  "
	const name = "PRIVATE_STAFF_NAME"
	create := map[string]any{"login": login, "password": password, "role": "admin", "name": name, "telegram_id": int64(1234567890123)}
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'team') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, operationHTTP(t, h, ctx, "team", "POST", "/api/admin/team", "", create).Code)
	_, err = h.repo.AdminUser.GetByLogin(ctx, login)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, operationHTTP(t, h, ctx, "team", "POST", "/api/admin/team", "", create).Code)
	u, err := h.repo.AdminUser.GetByLogin(ctx, login)
	require.NoError(t, err)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)))
	path := "/api/admin/team?id=" + strconv.Itoa(u.ID)
	a := teamToken(t, h, ctx, u.ID)
	require.Equal(t, 428, operationHTTP(t, h, ctx, "team", "DELETE", path, "", nil).Code)
	// Password changes are tracked without making their hashes revision material.
	_, err = db.Exec(`UPDATE admin_users SET password_hash='temporary-synthetic' WHERE id=$1`, u.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE admin_users SET password_hash=$2 WHERE id=$1`, u.ID, u.PasswordHash)
	require.NoError(t, err)
	a2 := teamToken(t, h, ctx, u.ID)
	require.NotEqual(t, a, a2)
	require.Equal(t, strings.Split(a, ":")[2], strings.Split(a2, ":")[2])
	require.Equal(t, 409, operationHTTP(t, h, ctx, "team", "DELETE", path, a, nil).Code)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'team') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, operationHTTP(t, h, ctx, "team", "DELETE", path, a2, nil).Code)
	require.Equal(t, a2, teamToken(t, h, ctx, u.ID))
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, operationHTTP(t, h, ctx, "team", "DELETE", path, a2, nil).Code)
	root := actor.FromContext(ctx).ID
	rootID, err := strconv.Atoi(root)
	require.NoError(t, err)
	rootToken := teamToken(t, h, ctx, rootID)
	require.Equal(t, 409, operationHTTP(t, h, ctx, "team", "DELETE", "/api/admin/team?id="+root, rootToken, nil).Code)
	get := operationHTTP(t, h, ctx, "team", "GET", "/api/admin/team", "", nil)
	require.Equal(t, 200, get.Code)
	require.NotContains(t, get.Body.String(), "password_hash")
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&audit))
	for _, private := range []string{login, password, name, u.PasswordHash, "1234567890123"} {
		require.NotContains(t, audit, private)
	}
}
func TestOwnerMutationSQLOperationConcurrencyAndRevocation(t *testing.T) {
	for _, kind := range []string{"logo", "bypass", "team"} {
		for _, revoke := range []bool{false, true} {
			t.Run(kind+strconv.FormatBool(revoke), func(t *testing.T) {
				db, h, ctx := ownerOperationsLab(t)
				var query, pattern string
				var args []any
				var mutate func(int) int
				switch kind {
				case "logo":
					token := settingsSnapshotToken(t, h, ctx)
					logos := []string{syntheticLogo(t, 10), syntheticLogo(t, 90)}
					query = `SELECT revision FROM owner_config_revisions WHERE kind='settings' FOR UPDATE`
					pattern = "SELECT revision FROM owner_config_revisions WHERE kind='settings'%FOR UPDATE"
					mutate = func(i int) int {
						return operationHTTP(t, h, ctx, "logo", "POST", "/api/admin/logo", "", map[string]string{"logo_base64": logos[i], "expected_revision": token}).Code
					}
				case "bypass":
					token := bypassToken(t, h, ctx)
					query = `SELECT owner_revision FROM bypass_config WHERE id=TRUE FOR UPDATE`
					pattern = "SELECT enabled,squad_ids FROM bypass_config%FOR UPDATE"
					mutate = func(i int) int {
						return operationHTTP(t, h, ctx, "bypass", "POST", "/api/admin/bypass", "", map[string]any{"enabled": false, "squad_ids": []string{}, "expected_revision": token}).Code
					}
				case "team":
					u := &repository.AdminUser{Login: "synthetic-member", PasswordHash: "unused", Role: "moderator", Name: "Synthetic"}
					require.NoError(t, h.repo.AdminUser.Create(ctx, u))
					token := teamToken(t, h, ctx, u.ID)
					query = `SELECT owner_revision FROM admin_users WHERE id=$1 FOR UPDATE`
					args = []any{actor.FromContext(ctx).ID}
					pattern = "SELECT id FROM admin_users WHERE role='admin'%FOR UPDATE"
					mutate = func(i int) int {
						return operationHTTP(t, h, ctx, "team", "DELETE", "/api/admin/team?id="+strconv.Itoa(u.ID), token, nil).Code
					}
				}
				var before int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&before))
				blocker, err := db.BeginTx(ctx, nil)
				require.NoError(t, err)
				defer blocker.Rollback()
				var stamp int64
				require.NoError(t, blocker.QueryRow(query, args...).Scan(&stamp))
				results := make(chan int, 2)
				var wg sync.WaitGroup
				for i := 0; i < 2; i++ {
					wg.Add(1)
					go func(i int) { defer wg.Done(); results <- mutate(i) }(i)
				}
				require.Eventually(t, func() bool {
					var n int
					e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND (query LIKE $1 OR ($2 AND query LIKE 'SELECT pg_advisory_xact_lock%'))`, pattern, kind == "logo").Scan(&n)
					return e == nil && n >= 2
				}, 3*time.Second, 10*time.Millisecond)
				if revoke {
					_, err = blocker.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, actor.FromContext(ctx).ID)
					require.NoError(t, err)
				}
				require.NoError(t, blocker.Commit())
				wg.Wait()
				close(results)
				codes := []int{}
				for code := range results {
					codes = append(codes, code)
				}
				var after int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&after))
				if revoke {
					require.ElementsMatch(t, []int{403, 403}, codes)
					require.Equal(t, before, after)
				} else {
					other := 409
					if kind == "team" {
						other = 404
					}
					require.ElementsMatch(t, []int{200, other}, codes)
					require.Equal(t, before+1, after)
				}
			})
		}
	}
}
