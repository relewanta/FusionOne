package r1profile

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func TestCanonicalAdminStatsReadsCanonicalFinancialAndIdentityFacts(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.mini(t, 991122)
	_, err := f.f.DB.Exec(`UPDATE users SET tg_username='searchable_fixture_user' WHERE telegram_id=991122`)
	require.NoError(t, err)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	defer started.close()
	f.startup = started
	password := "fixture-statistics-owner"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerAdminID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role,name) VALUES('stats-owner',$1,'admin','Fixture') RETURNING id`, string(hash)).Scan(&ownerAdminID))
	require.Equal(t, http.StatusUnauthorized, f.request("GET", "/api/admin/stats", "").Code)
	cookie := supportExistingStaffSecurityFixture(t, f, ownerAdminID, "stats-owner", password)
	w := f.request("GET", "/api/admin/stats", "", cookie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var expectedUsers, expectedActive int64
	var expectedRevenue float64
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&expectedUsers))
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users u WHERE u.access_state='enabled' AND EXISTS (SELECT 1 FROM access_periods p WHERE p.user_id=u.id AND p.starts_at<=clock_timestamp() AND p.ends_at>clock_timestamp())`).Scan(&expectedActive))
	require.NoError(t, f.f.DB.QueryRow(`SELECT COALESCE(sum(amount_minor),0)::float8/100 FROM financial_events WHERE kind='paid'`).Scan(&expectedRevenue))
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.Equal(t, float64(expectedUsers), got["total_users"])
	require.Equal(t, float64(expectedActive), got["active_users"])
	require.Equal(t, expectedRevenue, got["total_revenue"])
	for _, period := range []string{"day", "month", "half_year", "year"} {
		current, ok := got[period].(map[string]any)
		require.True(t, ok, period)
		for _, key := range []string{"revenue", "revenue_diff", "users", "users_diff"} {
			require.Contains(t, current, key)
		}
	}
	users := f.request("GET", "/api/admin/users?status=all&limit=20&page=1", "", cookie)
	require.Equal(t, http.StatusOK, users.Code, users.Body.String())
	require.Contains(t, users.Body.String(), "991122")
	byUsername := f.request("GET", "/api/admin/users?q=searchable_fixture_user&status=all&limit=20&page=1", "", cookie)
	require.Equal(t, http.StatusOK, byUsername.Code, byUsername.Body.String())
	require.Contains(t, byUsername.Body.String(), `"username":"searchable_fixture_user"`)
	require.Contains(t, byUsername.Body.String(), `"telegram_id":991122`)
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=991122`).Scan(&owner))
	history := f.request("GET", "/api/admin/user_history?user_id="+owner, "", cookie)
	require.Equal(t, http.StatusOK, history.Code, history.Body.String())
	require.JSONEq(t, `[]`, history.Body.String())
	team := f.request("GET", "/api/admin/team", "", cookie)
	require.Equal(t, http.StatusOK, team.Code, team.Body.String())
	require.Contains(t, team.Body.String(), `"login":"stats-owner"`)
	created := f.request("POST", "/api/admin/team", `{"login":"stats-helper","password":"fixture-team-password","role":"moderator","name":"Helper","telegram_id":0}`, cookie)
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())
	team = f.request("GET", "/api/admin/team", "", cookie)
	require.Equal(t, http.StatusOK, team.Code, team.Body.String())
	require.Contains(t, team.Body.String(), `"login":"stats-helper"`)
	require.NotContains(t, team.Body.String(), "fixture-team-password")
	_, err = f.f.DB.Exec(`INSERT INTO admin_audit(id,actor,reason,action,safe_diff) VALUES(gen_random_uuid(),'admin:1','fixture_audit','fixture_change','{"field":"value"}')`)
	require.NoError(t, err)
	audit := f.request("GET", "/api/admin/audit", "", cookie)
	require.Equal(t, http.StatusOK, audit.Code, audit.Body.String())
	require.Contains(t, audit.Body.String(), `"action":"fixture_change"`)
	require.Contains(t, audit.Body.String(), `"safe_diff":{"field":"value"}`)
	_, err = f.f.DB.Exec(`INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at)
 SELECT gen_random_uuid(),'admin:1','fixture_page','fixture_change','{}',clock_timestamp()+n*interval '1 microsecond' FROM generate_series(1,51) n`)
	require.NoError(t, err)
	first := f.request("GET", "/api/admin/audit", "", cookie)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var page struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		NextBefore string `json:"next_before"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &page))
	require.Len(t, page.Data, 50)
	require.NotEmpty(t, page.NextBefore)
	var totalAudit int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM admin_audit`).Scan(&totalAudit))
	require.Greater(t, totalAudit, 50)
	seen := make(map[string]bool, len(page.Data))
	for _, event := range page.Data {
		seen[event.ID] = true
	}
	second := f.request("GET", "/api/admin/audit?before="+page.NextBefore, "", cookie)
	require.Equal(t, http.StatusOK, second.Code, second.Body.String())
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &page))
	require.Len(t, page.Data, totalAudit-50)
	require.Empty(t, page.NextBefore)
	for _, event := range page.Data {
		require.False(t, seen[event.ID], "cursor pagination repeated an audit event")
	}
	require.Equal(t, http.StatusBadRequest, f.request("GET", "/api/admin/audit?before=bad", "", cookie).Code)
}
