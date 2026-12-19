package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func ownerPayload(t *testing.T, data any, revision string) map[string]any {
	t.Helper()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	m["expected_revision"] = revision
	return m
}
func responseRevision(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	require.Equal(t, 200, w.Code, w.Body.String())
	var m map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m))
	s, ok := m["revision"].(string)
	require.True(t, ok)
	require.True(t, strings.HasPrefix(s, "v1:"))
	return s
}
func catalogABASetup(t *testing.T, db *sql.DB, h *Handler, ctx context.Context, resource string) (string, func() (any, string), func()) {
	t.Helper()
	switch resource {
	case "tariff":
		p := tariffFixture()
		seed := func() { require.NoError(t, h.repo.Tariff.Create(ctx, &p)) }
		seed()
		return p.ID.String(), func() (any, string) {
			v, e := h.repo.Tariff.GetByID(ctx, p.ID)
			require.NoError(t, e)
			return *v, tariffRecord(*v).Revision
		}, seed
	case "gb_package":
		p := bypassPackageFixture()
		seed := func() { require.NoError(t, h.repo.Bypass.SavePackage(ctx, p)) }
		seed()
		return p.ID.String(), func() (any, string) {
			v, e := h.repo.Bypass.PackageForUpdate(ctx, p.ID)
			require.NoError(t, e)
			return *v, bypassPackageRecord(*v).Revision
		}, seed
	case "automation":
		p := repository.AutomationRule{Name: "synthetic", ConditionType: "inactivity_days", ConditionValue: 5, ActionType: "add_days", ActionValue: 1, NotificationText: "PRIVATE_TEMPLATE_MARKER"}
		require.NoError(t, h.repo.Automation.Create(ctx, &p))
		return strconv.Itoa(p.ID), func() (any, string) {
				v, e := h.repo.AutomationForUpdate(ctx, p.ID)
				require.NoError(t, e)
				return *v, ruleRecord(*v).Revision
			}, func() {
				_, e := db.Exec(`INSERT INTO automation_rules(id,name,condition_type,condition_value,action_type,action_value,notification_text,is_active,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NOW())`, p.ID, p.Name, p.ConditionType, p.ConditionValue, p.ActionType, p.ActionValue, p.NotificationText, p.IsActive)
				require.NoError(t, e)
			}
	default:
		t.Fatal("unknown resource")
		return "", nil, nil
	}
}
func TestOwnerMutationSQLABAAndRecreation(t *testing.T) {
	for _, resource := range []string{"tariff", "gb_package", "automation"} {
		t.Run(resource, func(t *testing.T) {
			db, h, ctx := ownerLab(t)
			id, read, recreate := catalogABASetup(t, db, h, ctx, resource)
			original, digest := read()
			a := nativeOwnerRevision(t, h, ctx, resource, id, digest)
			bData := ownerPayload(t, original, a)
			bData["name"] = "Edited B"
			b := responseRevision(t, ownerRequest(t, h, ctx, resource, "PUT", id, "", bData))
			require.NotEqual(t, a, b)
			a2 := responseRevision(t, ownerRequest(t, h, ctx, resource, "PUT", id, "", ownerPayload(t, original, b)))
			_, digest2 := read()
			require.Equal(t, digest, digest2)
			require.NotEqual(t, a, a2, "A->B->A must advance stamp")
			require.Equal(t, 409, ownerRequest(t, h, ctx, resource, "PUT", id, "", ownerPayload(t, original, a)).Code)
			if resource != "gb_package" {
				require.Equal(t, 409, ownerRequest(t, h, ctx, resource, "DELETE", id, a, nil).Code)
			}
			table := map[string]string{"tariff": "tariffs", "gb_package": "bypass_packages", "automation": "automation_rules"}[resource]
			_, err := db.Exec("DELETE FROM "+table+" WHERE id=$1", id)
			require.NoError(t, err)
			recreate()
			_, digest3 := read()
			require.Equal(t, digest, digest3)
			a3 := nativeOwnerRevision(t, h, ctx, resource, id, digest3)
			require.NotEqual(t, a2, a3)
			require.Equal(t, 409, ownerRequest(t, h, ctx, resource, "PUT", id, "", ownerPayload(t, original, a2)).Code)
			require.Equal(t, 200, ownerRequest(t, h, ctx, resource, "PUT", id, "", ownerPayload(t, original, a3)).Code)
			var body string
			require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&body))
			require.NotContains(t, body, "PRIVATE_TEMPLATE_MARKER")
			require.NotContains(t, body, digest)
		})
	}
}
func TestOwnerMutationSQLSplitSnapshotAndChildStamp(t *testing.T) {
	db, h, ctx := ownerLab(t)
	p := tariffFixture()
	require.NoError(t, h.repo.Tariff.Create(ctx, &p))
	id := p.ID.String()
	original := tariffRecord(p).Revision
	stamp := nativeOwnerRevision(t, h, ctx, "tariff", id, original)
	// A mixed GET (old values, newer stamp) must fail, never overwrite current B.
	_, err := db.Exec(`UPDATE tariffs SET price=price+1,owner_revision=1 WHERE id=$1`, id)
	require.NoError(t, err)
	mixed := nativeOwnerRevision(t, h, ctx, "tariff", id, original)
	require.NotEqual(t, stamp, mixed)
	require.Equal(t, 409, ownerRequest(t, h, ctx, "tariff", "PUT", id, "", ownerPayload(t, p, mixed)).Code)
	_, err = db.Exec(`UPDATE tariffs SET price=$1 WHERE id=$2`, p.Price, id)
	require.NoError(t, err)
	restored := nativeOwnerRevision(t, h, ctx, "tariff", id, original)
	require.NotEqual(t, stamp, restored)
	// A child-only edit and restoration also advances the parent's stamp.
	_, err = db.Exec(`DELETE FROM tariff_squads WHERE tariff_id=$1`, id)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO tariff_squads(tariff_id,squad_id) VALUES($1,$2)`, id, p.SquadUUIDs[0])
	require.NoError(t, err)
	afterChild := nativeOwnerRevision(t, h, ctx, "tariff", id, original)
	require.NotEqual(t, restored, afterChild)
	require.Equal(t, 409, ownerRequest(t, h, ctx, "tariff", "PUT", id, "", ownerPayload(t, p, restored)).Code)
	// Failed transactions leave the committed record revision unchanged, even
	// though sequence values are consumed and must never be reused.
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	var attempted int64
	require.NoError(t, tx.QueryRow(`UPDATE tariffs SET name='rolled back' WHERE id=$1 RETURNING owner_revision`, id).Scan(&attempted))
	require.NoError(t, tx.Rollback())
	require.Equal(t, afterChild, nativeOwnerRevision(t, h, ctx, "tariff", id, original))
	var committed int64
	require.NoError(t, db.QueryRow(`UPDATE tariffs SET name=name WHERE id=$1 RETURNING owner_revision`, id).Scan(&committed))
	require.Greater(t, committed, attempted)
}
func TestOwnerMutationSQLSettingsAuditAndABA(t *testing.T) {
	db, h, ctx := ownerLab(t)
	h.cfg = &config.Config{}
	current, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	current.TrialEnabled = false
	// Normalize via a first successful owner save before checking exact A->B->A.
	loaded, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	token := nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(loaded).Revision)
	require.Equal(t, 428, saveSettingsRequest(t, h, ctx, current, "").Code)
	a := responseRevision(t, saveSettingsRequest(t, h, ctx, current, token))
	original, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	current.AppName = "PRIVATE_SETTINGS_VALUE"
	current.AccountFAQText = "PRIVATE_FAQ_BODY"
	b := responseRevision(t, saveSettingsRequest(t, h, ctx, current, a))
	a2 := responseRevision(t, saveSettingsRequest(t, h, ctx, original, b))
	require.NotEqual(t, a, a2)
	require.Equal(t, 409, saveSettingsRequest(t, h, ctx, original, a).Code)
	var content string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&content))
	for _, private := range []string{"PRIVATE_SETTINGS_VALUE", "PRIVATE_FAQ_BODY", settingsRecord(original).Revision} {
		require.NotContains(t, content, private)
	}
	// Existing non-owner SetMultiple and key deletion also invalidate the token.
	require.NoError(t, h.repo.Settings.Set(ctx, "transient_counter_test", "value"))
	_, err = db.Exec(`DELETE FROM settings WHERE key='transient_counter_test'`)
	require.NoError(t, err)
	a3 := nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(original).Revision)
	require.NotEqual(t, a2, a3)
	require.Equal(t, 409, saveSettingsRequest(t, h, ctx, original, a2).Code)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'settings') NOT VALID`)
	require.NoError(t, err)
	changed := original
	changed.AppName = "MUST_ROLL_BACK"
	require.Equal(t, 500, saveSettingsRequest(t, h, ctx, changed, a3).Code)
	saved, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	require.Equal(t, original.AppName, saved.AppName)
	require.Equal(t, a3, nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(saved).Revision))
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, saveSettingsRequest(t, h, ctx, changed, a3).Code)
	// Missing persistent state must fail closed, including direct legacy writers.
	_, err = db.Exec(`DELETE FROM owner_config_revisions`)
	require.NoError(t, err)
	require.Error(t, h.repo.Settings.Set(ctx, "app_name", "forbidden"))
	get := httptest.NewRecorder()
	h.HandleWebAdminSettingsGet(get, httptest.NewRequest("GET", "/api/admin/settings", nil))
	require.Equal(t, 503, get.Code)
}
func TestOwnerMutationSQLSettingsRevocationWhileWaiting(t *testing.T) {
	db, h, ctx := ownerLab(t)
	h.cfg = &config.Config{}
	current, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	current.TrialEnabled = false
	token := nativeOwnerRevision(t, h, ctx, "settings", "singleton", settingsRecord(current).Revision)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	_, err = tx.Exec(`SELECT revision FROM owner_config_revisions WHERE kind='settings' FOR UPDATE`)
	require.NoError(t, err)
	var wg sync.WaitGroup
	wg.Add(1)
	result := make(chan int, 1)
	go func() { defer wg.Done(); result <- saveSettingsRequest(t, h, ctx, current, token).Code }()
	require.Eventually(t, func() bool {
		var n int
		e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT revision FROM owner_config_revisions%FOR UPDATE'`).Scan(&n)
		return e == nil && n > 0
	}, 3*time.Second, 10*time.Millisecond)
	_, err = db.Exec(`UPDATE admin_users SET role='viewer'`)
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
	wg.Wait()
	require.Equal(t, 403, <-result)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&n))
	require.Zero(t, n)
}
func TestOwnerMutationSQLRevisionExhaustionFailsClosed(t *testing.T) {
	db, h, ctx := ownerLab(t)
	p := tariffFixture()
	require.NoError(t, h.repo.Tariff.Create(ctx, &p))
	_, err := db.Exec(`SELECT setval('owner_revision_seq',9223372036854775807)`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE tariffs SET name='overflow' WHERE id=$1`, p.ID)
	require.Error(t, err)
	saved, err := h.repo.Tariff.GetByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, p.Name, saved.Name)
	var cycle bool
	require.NoError(t, db.QueryRow(`SELECT cycle FROM pg_sequences WHERE schemaname=current_schema() AND sequencename='owner_revision_seq'`).Scan(&cycle))
	require.False(t, cycle)
}
func TestOwnerMutationSQLOwnerRoutePreconditions(t *testing.T) {
	db, h, ctx := ownerLab(t)
	h.cfg = &config.Config{JWTAdminSecret: strings.Repeat("r", 40)}
	principal := actor.FromContext(ctx)
	id, err := strconv.Atoi(principal.ID)
	require.NoError(t, err)
	token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, id, "synthetic", "admin")
	require.NoError(t, err)
	current, err := repository.LoadSettings(ctx, h.repo.Settings, h.cfg)
	require.NoError(t, err)
	current.TrialEnabled = false
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/admin/settings_save", middleware.RequireAdmin(h.cfg.JWTAdminSecret, h.HandleWebAdminSettingsSave, h.repo.AdminUser))
	body, _ := json.Marshal(current)
	request := func(cookie string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://localhost/api/admin/settings_save", strings.NewReader(string(body)))
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "admin_token", Value: cookie})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, request("").Code)
	require.Equal(t, 428, request(token).Code)
	// Claimed role cannot replace current database membership.
	_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, 403, request(token).Code, fmt.Sprint(principal.Kind))
	_, err = db.Exec(`UPDATE admin_users SET role='viewer' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, 401, request(token).Code, "invalid role invalidates session")
}

func TestOwnerMutationSQLReadTokens(t *testing.T) {
	db, h, ctx := ownerLab(t)
	for _, resource := range []string{"tariff", "gb_package", "automation"} {
		id, read, _ := catalogABASetup(t, db, h, ctx, resource)
		_, digest := read()
		expected := nativeOwnerRevision(t, h, ctx, resource, id, digest)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/admin/fixture", nil).WithContext(ctx)
		var records []map[string]any
		switch resource {
		case "tariff":
			h.HandleWebAdminTariffs(w, r)
		case "automation":
			h.HandleWebAdminAutomations(w, r)
		case "gb_package":
			h.HandleBypassConfig(w, r)
		}
		require.Equal(t, 200, w.Code, w.Body.String())
		if resource == "gb_package" {
			var body struct {
				Packages []map[string]any `json:"packages"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			records = body.Packages
		} else {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &records))
		}
		matches := []map[string]any{}
		for _, record := range records {
			if fmt.Sprint(record["id"]) == id {
				matches = append(matches, record)
			}
		}
		require.Len(t, matches, 1)
		require.Equal(t, expected, matches[0]["revision"])
	}
}
func TestOwnerMutationSQLLegacySettingsWriterSerializes(t *testing.T) {
	db, h, ctx := ownerLab(t)
	before := nativeOwnerRevision(t, h, ctx, "settings", "singleton", strings.Repeat("a", 64))
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	var stamp int64
	require.NoError(t, tx.QueryRow(`SELECT revision FROM owner_config_revisions WHERE kind='settings' FOR UPDATE`).Scan(&stamp))
	result := make(chan error, 1)
	go func() { result <- h.repo.Settings.Set(ctx, "app_name", "serialized legacy value") }()
	require.Eventually(t, func() bool {
		var n int
		e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%INSERT INTO settings%'`).Scan(&n)
		return e == nil && n > 0
	}, 3*time.Second, 10*time.Millisecond)
	require.NoError(t, tx.Commit())
	require.NoError(t, <-result)
	after := nativeOwnerRevision(t, h, ctx, "settings", "singleton", strings.Repeat("a", 64))
	require.NotEqual(t, before, after)
}
