package r1profile

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
)

func TestCanonicalAdminAutomationUsesR1RulesAndRevisionFences(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")
	list := f.request("GET", "/api/admin/automations", "", cookie)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	require.JSONEq(t, `[]`, list.Body.String())
	created := f.request("POST", "/api/admin/automations", `{"name":"Winback","condition_type":"inactivity_days","condition_value":30,"action_type":"add_days","action_value":3,"daily_limit_days":0,"account_limit_days":0,"notification_text":"","is_active":false}`, cookie)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	var rule canonicalAutomationDTO
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &rule))
	require.Positive(t, rule.ID)
	require.EqualValues(t, 1, rule.Revision)
	require.False(t, rule.IsActive)
	updated := f.request("PUT", "/api/admin/automations/"+fmt.Sprint(rule.ID), `{"name":"Winback","condition_type":"inactivity_days","condition_value":30,"action_type":"add_days","action_value":3,"daily_limit_days":30,"account_limit_days":3,"notification_text":"","is_active":true,"expected_revision":1}`, cookie)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &rule))
	require.EqualValues(t, 2, rule.Revision)
	require.True(t, rule.IsActive)
	request := httptest.NewRequest(http.MethodDelete, "/api/admin/automations/"+fmt.Sprint(rule.ID), strings.NewReader(""))
	request.Host = "my.example.test"
	request.RemoteAddr = "fixture-203.0.113.8:1234"
	request.AddCookie(cookie)
	request.Header.Set("If-Match", "2")
	deleted := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(deleted, request)
	require.Equal(t, http.StatusNoContent, deleted.Code, deleted.Body.String())
	var revision int64
	var active bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT revision,active FROM benefit_rules WHERE id=$1`, rule.ID).Scan(&revision, &active))
	require.EqualValues(t, 3, revision)
	require.False(t, active)
}

func TestCanonicalAutomationBudgetIsAtomicAndBounded(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`INSERT INTO benefit_rules(id,revision,active,inactivity_days,days,notification,name,daily_limit_days,account_limit_days) VALUES(17,1,true,1,3,'','budget',3,3)`)
	require.NoError(t, err)
	authority := canonicalLegalAuthority{}
	grant := func(owner string, days int64) error {
		tx, e := f.f.DB.BeginTx(t.Context(), nil)
		if e != nil {
			return e
		}
		defer tx.Rollback()
		p := actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "canonical-benefit-runtime", AccountID: owner}
		e = authority.AuthorizeBenefitBudget(t.Context(), tx, p, v1candidate.BenefitRequest{OwnerID: owner, Kind: "automation", RuleID: "17"}, catalog.ServerPolicy{}, days, false)
		if e != nil {
			return e
		}
		return tx.Commit()
	}
	owner := uuid.NewString()
	// The owner must exist because the account budget is foreign-keyed.
	_, err = f.f.DB.Exec(`INSERT INTO users(id,telegram_id,access_state,revision,created_at) VALUES($1,771122,'enabled',1,$2)`, owner, f.now)
	require.NoError(t, err)
	require.NoError(t, grant(owner, 3))
	require.ErrorIs(t, grant(uuid.NewString(), 1), v1candidate.ErrBenefitBudget)
	var daily, account int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT granted_days FROM benefit_rule_daily_budget WHERE rule_id=17`).Scan(&daily))
	require.NoError(t, f.f.DB.QueryRow(`SELECT granted_days FROM benefit_rule_account_budget WHERE rule_id=17 AND user_id=$1`, owner).Scan(&account))
	require.EqualValues(t, 3, daily)
	require.EqualValues(t, 3, account)
}

func TestCanonicalAdminPromoCreationAndDisablePreserveDefinition(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	_, err := f.f.DB.Exec(`INSERT INTO product_policy(id,singleton,revision,included_devices,ordinary_policy) VALUES('10000000-0000-4000-8000-000000000301',true,1,3,'{"squad_uuids":["10000000-0000-4000-8000-000000000302"]}')`)
	require.NoError(t, err)
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")
	created := f.request("POST", "/api/admin/promocodes", `{"code":"HELLO_R1","type":"days","val":7,"uses":10,"exp_days":30,"only_new":true,"all_tariffs":false,"tariff_ids":[]}`, cookie)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	list := f.request("GET", "/api/admin/promocodes?status=all", "", cookie)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	var promos []canonicalPromoView
	require.NoError(t, json.Unmarshal(list.Body.Bytes(), &promos))
	require.Len(t, promos, 1)
	require.Equal(t, "HELLO_R1", promos[0].Code)
	require.True(t, promos[0].IsActive)
	request := httptest.NewRequest(http.MethodDelete, "/api/admin/promocodes?code=HELLO_R1", strings.NewReader(""))
	request.Host = "my.example.test"
	request.RemoteAddr = "fixture-203.0.113.9:1234"
	request.AddCookie(cookie)
	request.Header.Set("If-Match", "1")
	deleted := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(deleted, request)
	require.Equal(t, http.StatusNoContent, deleted.Code, deleted.Body.String())
	var disabled sql.NullTime
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT disabled_at,revision FROM promo_definitions WHERE code='HELLO_R1'`).Scan(&disabled, &revision))
	require.True(t, disabled.Valid)
	require.EqualValues(t, 2, revision)
}
