package admin

import (
	"context"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func campaignHTTP(t *testing.T, h *Handler, ctx context.Context, kind, method, path, revision string, data any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	r := httptest.NewRequest(method, path, strings.NewReader(string(raw))).WithContext(ctx)
	r.Header.Set("If-Match", revision)
	w := httptest.NewRecorder()
	switch kind {
	case "promo":
		h.HandleWebAdminPromos(w, r)
	case "template":
		h.HandleWebAdminSupportTemplates(w, r)
	case "notifications":
		h.HandleNotificationScenarios(w, r)
	}
	return w
}
func promoToken(t *testing.T, h *Handler, ctx context.Context, code string) string {
	t.Helper()
	p, err := h.repo.Promocode.GetForUpdate(ctx, code)
	require.NoError(t, err)
	token, err := h.repo.OwnerPromoRevision(ctx, p)
	require.NoError(t, err)
	return token
}
func templateToken(t *testing.T, h *Handler, ctx context.Context, id int) string {
	t.Helper()
	list, err := h.repo.Ticket.ListTemplates(ctx)
	require.NoError(t, err)
	for _, p := range list {
		if p.ID == id {
			token, err := h.repo.OwnerTemplateRevision(ctx, p)
			require.NoError(t, err)
			return token
		}
	}
	t.Fatal("fixture template missing")
	return ""
}
func notificationSnapshot(t *testing.T, h *Handler, ctx context.Context) ([]repository.NotificationScenario, string) {
	t.Helper()
	list, err := h.repo.NotificationScenarios(ctx)
	require.NoError(t, err)
	token, err := h.repo.OwnerNotificationsRevision(ctx, list)
	require.NoError(t, err)
	return list, token
}
func TestOwnerMutationSQLPromoAuditAndABA(t *testing.T) {
	db, h, ctx := ownerLab(t)
	const code = "PRIVATE_COUPON_17"
	create := map[string]any{"code": code, "type": "discount", "val": 10, "uses": 100, "exp_days": 30, "all_tariffs": true}
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'promo') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, campaignHTTP(t, h, ctx, "promo", "POST", "/api/admin/promocodes", "", create).Code)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM promocodes WHERE code=$1`, code).Scan(&n))
	require.Zero(t, n)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, campaignHTTP(t, h, ctx, "promo", "POST", "/api/admin/promocodes", "", create).Code)
	p, err := h.repo.Promocode.GetForUpdate(ctx, code)
	require.NoError(t, err)
	checkoutRevision := p.ScopeRevision()
	a := promoToken(t, h, ctx, code)
	// Actual GET must expose the same token used under a write lock.
	get := campaignHTTP(t, h, ctx, "promo", "GET", "/api/admin/promocodes?status=all", "", nil)
	require.Equal(t, 200, get.Code)
	var records []map[string]any
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &records))
	require.Len(t, records, 1)
	require.Equal(t, a, records[0]["revision"])
	scope := func(token string, ids []string) *httptest.ResponseRecorder {
		return campaignHTTP(t, h, ctx, "promo", "PUT", "/api/admin/promocodes", "", map[string]any{"code": code, "all_tariffs": len(ids) == 0, "tariff_ids": ids, "expected_revision": token})
	}
	require.Equal(t, 428, scope("", nil).Code)
	require.Equal(t, 428, campaignHTTP(t, h, ctx, "promo", "DELETE", "/api/admin/promocodes?code="+code, "", nil).Code)
	require.Equal(t, 200, scope(a, []string{"00000000-0000-0000-0000-000000000001"}).Code)
	b := promoToken(t, h, ctx, code)
	require.Equal(t, 200, scope(b, nil).Code)
	a2 := promoToken(t, h, ctx, code)
	require.NotEqual(t, a, a2)
	p, err = h.repo.Promocode.GetForUpdate(ctx, code)
	require.NoError(t, err)
	require.Equal(t, checkoutRevision, p.ScopeRevision(), "checkout's immutable content contract was not redefined")
	require.Equal(t, 409, scope(a, nil).Code)
	user := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id,active_discount,active_promo_code,active_discount_id,discount_granted_at) VALUES($1,10,$2,gen_random_uuid(),TIMESTAMPTZ '2026-01-01T00:00:00Z')`, user, code)
	require.NoError(t, err)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'promo') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, scope(a2, []string{"00000000-0000-0000-0000-000000000001"}).Code)
	var ids []string
	require.NoError(t, db.QueryRow(`SELECT discount_tariff_ids FROM users WHERE id=$1`, user).Scan(pq.Array(&ids)))
	require.Empty(t, ids)
	require.Equal(t, a2, promoToken(t, h, ctx, code))
	require.Equal(t, 500, campaignHTTP(t, h, ctx, "promo", "DELETE", "/api/admin/promocodes?code="+code, a2, nil).Code)
	p2, err := h.repo.Promocode.GetForUpdate(ctx, code)
	require.NoError(t, err)
	require.Equal(t, p.ExpiresAt, p2.ExpiresAt)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, campaignHTTP(t, h, ctx, "promo", "DELETE", "/api/admin/promocodes?code="+code, a2, nil).Code)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&audit))
	require.NotContains(t, audit, code)
	require.NotContains(t, audit, checkoutRevision)
}
func TestOwnerMutationSQLTemplateAuditABAAndRecreation(t *testing.T) {
	db, h, ctx := ownerLab(t)
	const title = "PRIVATE_TITLE_MARKER"
	const text = "PRIVATE_SUPPORT_TEMPLATE_BODY"
	create := map[string]string{"title": title, "text": text}
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'support_template') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, campaignHTTP(t, h, ctx, "template", "POST", "/api/admin/support/templates", "", create).Code)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM support_templates WHERE title=$1`, title).Scan(&n))
	require.Zero(t, n)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, campaignHTTP(t, h, ctx, "template", "POST", "/api/admin/support/templates", "", create).Code)
	var p repository.SupportTemplate
	require.NoError(t, db.QueryRow(`SELECT id,title,text,created_at FROM support_templates WHERE title=$1`, title).Scan(&p.ID, &p.Title, &p.Text, &p.CreatedAt))
	path := "/api/admin/support/templates?id=" + strconv.Itoa(p.ID)
	a := templateToken(t, h, ctx, p.ID)
	get := campaignHTTP(t, h, ctx, "template", "GET", "/api/admin/support/templates", "", nil)
	require.Equal(t, 200, get.Code)
	require.Contains(t, get.Body.String(), a)
	require.Equal(t, 428, campaignHTTP(t, h, ctx, "template", "DELETE", path, "", nil).Code)
	_, err = db.Exec(`UPDATE support_templates SET text='B' WHERE id=$1`, p.ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE support_templates SET text=$2 WHERE id=$1`, p.ID, text)
	require.NoError(t, err)
	a2 := templateToken(t, h, ctx, p.ID)
	require.NotEqual(t, a, a2)
	require.Equal(t, 409, campaignHTTP(t, h, ctx, "template", "DELETE", path, a, nil).Code)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'support_template') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, campaignHTTP(t, h, ctx, "template", "DELETE", path, a2, nil).Code)
	require.Equal(t, a2, templateToken(t, h, ctx, p.ID))
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, campaignHTTP(t, h, ctx, "template", "DELETE", path, a2, nil).Code)
	_, err = db.Exec(`INSERT INTO support_templates(id,title,text,created_at) VALUES($1,$2,$3,$4)`, p.ID, p.Title, p.Text, p.CreatedAt)
	require.NoError(t, err)
	a3 := templateToken(t, h, ctx, p.ID)
	require.NotEqual(t, a2, a3)
	require.Equal(t, 409, campaignHTTP(t, h, ctx, "template", "DELETE", path, a2, nil).Code)
	require.Equal(t, 200, campaignHTTP(t, h, ctx, "template", "DELETE", path, a3, nil).Code)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&audit))
	require.NotContains(t, audit, title)
	require.NotContains(t, audit, text)
}
func TestOwnerMutationSQLNotificationAuditAndABA(t *testing.T) {
	db, h, ctx := ownerLab(t)
	original, a := notificationSnapshot(t, h, ctx)
	save := func(list []repository.NotificationScenario, token string) *httptest.ResponseRecorder {
		return campaignHTTP(t, h, ctx, "notifications", "PUT", "/api/admin/notifications/scenarios", "", map[string]any{"scenarios": list, "expected_revision": token})
	}
	changed := append([]repository.NotificationScenario{}, original...)
	changed[0].Body = "PRIVATE_NOTIFICATION_BODY"
	require.Equal(t, 428, save(changed, "").Code)
	_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'notification_settings') NOT VALID`)
	require.NoError(t, err)
	require.Equal(t, 500, save(changed, a).Code)
	actual, after := notificationSnapshot(t, h, ctx)
	require.Equal(t, original, actual)
	require.Equal(t, a, after)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
	require.NoError(t, err)
	require.Equal(t, 200, save(changed, a).Code)
	// Restore every row, including the legacy row counters, to exactly A via SQL.
	// The aggregate persistent stamp must still remember the intervening writes.
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	for _, s := range original {
		_, err = tx.Exec(`UPDATE notification_scenarios SET body=$2,revision=$3 WHERE id=$1`, s.ID, s.Body, s.Revision)
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit())
	actual, a2 := notificationSnapshot(t, h, ctx)
	require.Equal(t, original, actual)
	require.NotEqual(t, a, a2)
	require.Equal(t, 409, save(changed, a).Code)
	require.Equal(t, 200, save(changed, a2).Code)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&audit))
	require.NotContains(t, audit, "PRIVATE_NOTIFICATION_BODY")
	_, err = db.Exec(`DELETE FROM owner_config_revisions WHERE kind='notifications'`)
	require.NoError(t, err)
	require.Error(t, h.repo.SaveNotificationScenario(ctx, actual[0]))
	get := httptest.NewRecorder()
	h.HandleNotifications(get, httptest.NewRequest("GET", "/api/admin/notifications", nil).WithContext(ctx))
	require.Equal(t, 503, get.Code)
}
func TestOwnerMutationSQLCampaignConcurrencyAndRevocation(t *testing.T) {
	for _, kind := range []string{"promo", "template", "notifications"} {
		for _, revoke := range []bool{false, true} {
			t.Run(kind+strconv.FormatBool(revoke), func(t *testing.T) {
				db, h, ctx := ownerLab(t)
				var query string
				var args []any
				var waitPattern string
				var mutate func(int) int
				switch kind {
				case "promo":
					p := &repository.Promocode{Code: "PRIVATE_CONCURRENT_17", PromoType: "discount", RewardValue: 10, MaxUses: 100}
					require.NoError(t, h.repo.CreateOwnerPromo(ctx, p))
					token := promoToken(t, h, ctx, p.Code)
					query = `SELECT owner_revision FROM promocodes WHERE code=$1 FOR UPDATE`
					args = []any{p.Code}
					waitPattern = "SELECT expires_at%FOR UPDATE"
					mutate = func(i int) int {
						ids := []string{}
						if i == 1 {
							ids = []string{"00000000-0000-0000-0000-000000000001"}
						}
						return campaignHTTP(t, h, ctx, "promo", "PUT", "/api/admin/promocodes", "", map[string]any{"code": p.Code, "all_tariffs": len(ids) == 0, "tariff_ids": ids, "expected_revision": token}).Code
					}
				case "template":
					id, err := h.repo.CreateOwnerTemplate(ctx, "synthetic", "PRIVATE_BODY")
					require.NoError(t, err)
					token := templateToken(t, h, ctx, id)
					query = `SELECT owner_revision FROM support_templates WHERE id=$1 FOR UPDATE`
					args = []any{id}
					waitPattern = "SELECT id,title,text%FOR UPDATE"
					mutate = func(i int) int {
						return campaignHTTP(t, h, ctx, "template", "DELETE", "/api/admin/support/templates?id="+strconv.Itoa(id), token, nil).Code
					}
				case "notifications":
					original, token := notificationSnapshot(t, h, ctx)
					query = `SELECT revision FROM owner_config_revisions WHERE kind='notifications' FOR UPDATE`
					waitPattern = "SELECT revision FROM owner_config_revisions WHERE kind='notifications'%FOR UPDATE"
					mutate = func(i int) int {
						list := append([]repository.NotificationScenario{}, original...)
						list[0].Body = "PRIVATE_BODY_" + strconv.Itoa(i)
						return campaignHTTP(t, h, ctx, "notifications", "PUT", "/api/admin/notifications/scenarios", "", map[string]any{"scenarios": list, "expected_revision": token}).Code
					}
				}
				var before int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&before))
				tx, err := db.BeginTx(ctx, nil)
				require.NoError(t, err)
				defer tx.Rollback()
				var lock int64
				require.NoError(t, tx.QueryRow(query, args...).Scan(&lock))
				result := make(chan int, 2)
				var wg sync.WaitGroup
				for i := 0; i < 2; i++ {
					wg.Add(1)
					go func(i int) { defer wg.Done(); result <- mutate(i) }(i)
				}
				require.Eventually(t, func() bool {
					var n int
					e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE $1`, waitPattern).Scan(&n)
					return e == nil && n >= 2
				}, 3*time.Second, 10*time.Millisecond)
				if revoke {
					_, err = db.Exec(`UPDATE admin_users SET role='moderator'`)
					require.NoError(t, err)
				}
				require.NoError(t, tx.Commit())
				wg.Wait()
				close(result)
				statuses := []int{}
				for code := range result {
					statuses = append(statuses, code)
				}
				var after int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&after))
				if revoke {
					require.ElementsMatch(t, []int{403, 403}, statuses)
					require.Equal(t, before, after)
				} else {
					want := 409
					if kind == "template" {
						want = 404
					}
					require.ElementsMatch(t, []int{200, want}, statuses)
					require.Equal(t, before+1, after)
				}
			})
		}
	}
}

func TestOwnerMutationSQLPromoRecreation(t *testing.T) {
	db, h, ctx := ownerLab(t)
	p := &repository.Promocode{Code: "PRIVATE_RECREATED_17", PromoType: "discount", RewardValue: 10, MaxUses: 100}
	require.NoError(t, h.repo.CreateOwnerPromo(ctx, p))
	before := promoToken(t, h, ctx, p.Code)
	var oldID string
	require.NoError(t, db.QueryRow(`SELECT owner_audit_id FROM promocodes WHERE code=$1`, p.Code).Scan(&oldID))
	_, err := db.Exec(`DELETE FROM promocodes WHERE code=$1`, p.Code)
	require.NoError(t, err)
	require.NoError(t, h.repo.CreateOwnerPromo(ctx, p))
	after := promoToken(t, h, ctx, p.Code)
	require.NotEqual(t, before, after)
	var newID string
	require.NoError(t, db.QueryRow(`SELECT owner_audit_id FROM promocodes WHERE code=$1`, p.Code).Scan(&newID))
	require.NotEqual(t, oldID, newID)
	require.Equal(t, 409, campaignHTTP(t, h, ctx, "promo", "DELETE", "/api/admin/promocodes?code="+p.Code, before, nil).Code)
	require.Equal(t, 200, campaignHTTP(t, h, ctx, "promo", "DELETE", "/api/admin/promocodes?code="+p.Code, after, nil).Code)
}
