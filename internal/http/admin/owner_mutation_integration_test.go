package admin

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"strconv"
	"sync"
	"testing"
	"time"
)

func ownerLab(t *testing.T) (*sql.DB, *Handler, context.Context) {
	if os.Getenv("INTEGRATION_DATABASE_URL") == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set; requires owned integration fixture")
	}
	t.Helper()
	require.Equal(t, "postgres://p013:p013-local-only@postgres:5432/fusion_p013?sslmode=disable&connect_timeout=3", os.Getenv("INTEGRATION_DATABASE_URL"))
	db, repo := adminTestDB(t)
	admin := &repository.AdminUser{Login: "owner-fixture", PasswordHash: "unused", Name: "Synthetic", Role: "admin"}
	require.NoError(t, repo.AdminUser.Create(context.Background(), admin))
	return db, &Handler{repo: repo}, actor.WithContext(context.Background(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(admin.ID), Role: admin.Role})
}
func ownerRequest(t *testing.T, h *Handler, ctx context.Context, resource, method, id, revision string, data any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	r := httptest.NewRequest(method, "/api/admin/fixture", bytes.NewReader(raw)).WithContext(ctx)
	r.SetPathValue("id", id)
	r.Header.Set("If-Match", revision)
	w := httptest.NewRecorder()
	switch resource {
	case "tariff":
		if method == "POST" {
			h.HandleWebAdminTariffs(w, r)
		} else {
			h.HandleWebAdminTariffItem(w, r)
		}
	case "gb_package":
		h.HandleBypassPackage(w, r)
	case "automation":
		if method == "POST" {
			h.HandleWebAdminAutomations(w, r)
		} else {
			h.HandleWebAdminAutomationItem(w, r)
		}
	}
	return w
}
func TestOwnerMutationSQLAtomicAuditAndPreconditions(t *testing.T) {
	for _, resource := range []string{"tariff", "gb_package", "automation"} {
		t.Run(resource, func(t *testing.T) {
			db, h, ctx := ownerLab(t)
			var id, revision string
			var current, next any
			switch resource {
			case "tariff":
				p := tariffFixture()
				require.NoError(t, h.repo.Tariff.Create(ctx, &p))
				id = p.ID.String()
				revision = nativeOwnerRevision(t, h, ctx, resource, id, tariffRecord(p).Revision)
				current = adminTariffInput{Tariff: p}
				p.Price = 333
				p.SortOrder = 20
				next = adminTariffInput{Tariff: p, ExpectedRevision: revision}
			case "gb_package":
				p := bypassPackageFixture()
				require.NoError(t, h.repo.Bypass.SavePackage(ctx, p))
				id = p.ID.String()
				revision = nativeOwnerRevision(t, h, ctx, resource, id, bypassPackageRecord(p).Revision)
				current = struct {
					repository.BypassPackage
					ExpectedRevision string `json:"expected_revision"`
				}{p, ""}
				p.Price = 33
				next = struct {
					repository.BypassPackage
					ExpectedRevision string `json:"expected_revision"`
				}{p, revision}
			case "automation":
				p := repository.AutomationRule{Name: "synthetic", ConditionType: "inactivity_days", ConditionValue: 5, ActionType: "add_days", ActionValue: 1, NotificationText: "DO_NOT_AUDIT_PRIVATE_BODY", IsActive: true}
				require.NoError(t, h.repo.Automation.Create(ctx, &p))
				id = strconv.Itoa(p.ID)
				revision = nativeOwnerRevision(t, h, ctx, resource, id, ruleRecord(p).Revision)
				current = p
				p.ConditionValue = 10
				next = struct {
					repository.AutomationRule
					ExpectedRevision string `json:"expected_revision"`
				}{p, revision}
			}
			require.Equal(t, 428, ownerRequest(t, h, ctx, resource, "PUT", id, "", current).Code)
			if resource != "gb_package" {
				require.Equal(t, 428, ownerRequest(t, h, ctx, resource, "DELETE", id, "", nil).Code)
			}
			// Failure of the domain audit rolls the entire sensitive change back.
			_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(false)`)
			require.NoError(t, err)
			w := ownerRequest(t, h, ctx, resource, "PUT", id, "", next)
			require.Equal(t, 500, w.Code, w.Body.String())
			_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
			require.NoError(t, err)
			// The SAME original revision still succeeds only if the failed write rolled back.
			w = ownerRequest(t, h, ctx, resource, "PUT", id, "", next)
			require.Equal(t, 200, w.Code, w.Body.String())
			if resource == "tariff" {
				saved, err := h.repo.Tariff.GetByID(ctx, uuid.MustParse(id))
				require.NoError(t, err)
				require.Equal(t, 20, saved.SortOrder)
			}
			require.Equal(t, 409, ownerRequest(t, h, ctx, resource, "PUT", id, "", next).Code)
			var n int
			var content string
			require.NoError(t, db.QueryRow(`SELECT count(*),string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&n, &content))
			require.Equal(t, 1, n)
			require.NotContains(t, content, "DO_NOT_AUDIT_PRIVATE_BODY")
			require.Contains(t, content, "owner_update")
			_, err = db.Exec(`UPDATE owner_domain_audit SET action='delete'`)
			require.Error(t, err, "audit is append only")
		})
	}
}
func TestOwnerMutationSQLConcurrentRevisionAndRevocation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(fmt.Sprint(revoke), func(t *testing.T) {
			db, h, ctx := ownerLab(t)
			p := tariffFixture()
			require.NoError(t, h.repo.Tariff.Create(ctx, &p))
			revision := nativeOwnerRevision(t, h, ctx, "tariff", p.ID.String(), tariffRecord(p).Revision)
			lock, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer lock.Rollback()
			var id uuid.UUID
			require.NoError(t, lock.QueryRow(`SELECT id FROM tariffs WHERE id=$1 FOR UPDATE`, p.ID).Scan(&id))
			var wg sync.WaitGroup
			results := make(chan int, 2)
			for _, price := range []float64{300, 400} {
				wg.Add(1)
				go func(price float64) {
					defer wg.Done()
					plan := p
					plan.Price = price
					w := ownerRequest(t, h, ctx, "tariff", "PUT", p.ID.String(), "", adminTariffInput{Tariff: plan, ExpectedRevision: revision})
					results <- w.Code
				}(price)
			}
			require.Eventually(t, func() bool {
				var n int
				err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT id, name, description%FOR UPDATE'`).Scan(&n)
				return err == nil && n >= 2
			}, 3*time.Second, 10*time.Millisecond, "observe both SQL lock waiters")
			if revoke {
				_, err = db.Exec(`UPDATE admin_users SET role='viewer'`)
				require.NoError(t, err)
			}
			require.NoError(t, lock.Commit())
			wg.Wait()
			close(results)
			counts := map[int]int{}
			for status := range results {
				counts[status]++
			}
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&n))
			if revoke {
				require.Equal(t, map[int]int{403: 2}, counts)
				require.Zero(t, n)
				saved, err := h.repo.Tariff.GetByID(ctx, p.ID)
				require.NoError(t, err)
				require.Equal(t, p.Price, saved.Price)
			} else {
				require.Equal(t, map[int]int{200: 1, 409: 1}, counts)
				require.Equal(t, 1, n)
			}
		})
	}
}

func TestOwnerMutationSQLCreateDeleteAuditRollback(t *testing.T) {
	for _, resource := range []string{"tariff", "gb_package", "automation"} {
		t.Run(resource, func(t *testing.T) {
			db, h, ctx := ownerLab(t)
			var table, id, method string
			var payload any
			switch resource {
			case "tariff":
				p := tariffFixture()
				table = "tariffs"
				id = p.ID.String()
				method = "POST"
				payload = p
			case "gb_package":
				p := bypassPackageFixture()
				table = "bypass_packages"
				id = p.ID.String()
				method = "PUT"
				payload = struct {
					repository.BypassPackage
					ExpectedRevision string `json:"expected_revision"`
				}{p, "new"}
			case "automation":
				table = "automation_rules"
				method = "POST"
				payload = repository.AutomationRule{Name: "synthetic rule", ConditionType: "inactivity_days", ConditionValue: 1, ActionType: "add_days", ActionValue: 1, NotificationText: "PRIVATE_TEMPLATE_MUST_NOT_BE_AUDITED"}
			}
			var before, after int
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&before)) // table is fixed server allowlist above.
			_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(false)`)
			require.NoError(t, err)
			w := ownerRequest(t, h, ctx, resource, method, id, "", payload)
			require.Equal(t, 500, w.Code, w.Body.String())
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&after))
			require.Equal(t, before, after, "failed creation audit must roll back the domain row")
			_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
			require.NoError(t, err)
			w = ownerRequest(t, h, ctx, resource, method, id, "", payload)
			require.Equal(t, 200, w.Code, w.Body.String())
			var record map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &record))
			revision := record["revision"].(string)
			if resource == "automation" {
				id = strconv.Itoa(int(record["id"].(float64)))
			}
			var audits int
			var body string
			require.NoError(t, db.QueryRow(`SELECT count(*),string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a`).Scan(&audits, &body))
			require.Equal(t, 1, audits)
			require.NotContains(t, body, "PRIVATE_TEMPLATE_MUST_NOT_BE_AUDITED")
			if resource == "gb_package" {
				require.Equal(t, 200, ownerRequest(t, h, ctx, resource, method, id, "", payload).Code)
				require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM owner_domain_audit`).Scan(&audits))
				require.Equal(t, 1, audits, "creation replay must not duplicate audit")
				return // no package DELETE route exists; no unsupported deletion is invented.
			}
			_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(action<>'delete')`)
			require.NoError(t, err)
			w = ownerRequest(t, h, ctx, resource, "DELETE", id, `"`+revision+`"`, nil)
			require.Equal(t, 500, w.Code, w.Body.String())
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&after))
			require.Equal(t, before+1, after, "delete audit failure must preserve the original row")
			_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_failure`)
			require.NoError(t, err)
			require.Equal(t, 200, ownerRequest(t, h, ctx, resource, "DELETE", id, `"`+revision+`"`, nil).Code)
			require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&after))
			require.Equal(t, before, after)
			require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM owner_domain_audit`).Scan(&audits))
			require.Equal(t, 2, audits)
		})
	}
}

func nativeOwnerRevision(t *testing.T, h *Handler, ctx context.Context, resource, id, digest string) string {
	t.Helper()
	revision, err := h.repo.OwnerRecordRevision(ctx, resource, id, digest)
	require.NoError(t, err)
	return revision
}
func nativeOwnerContext(t *testing.T, repo *repository.Repository) context.Context {
	t.Helper()
	a := &repository.AdminUser{Login: "settings-owner", PasswordHash: "unused", Name: "Synthetic", Role: "admin"}
	require.NoError(t, repo.AdminUser.Create(t.Context(), a))
	return actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(a.ID), Role: a.Role})
}
