package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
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

func userAccessLab(t *testing.T) (*sql.DB, *Handler, context.Context, uuid.UUID, string, time.Time) {
	t.Helper()
	db, h, ctx := ownerOperationsLab(t)
	id := uuid.New()
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	_, err := db.Exec(`INSERT INTO users(id,expire_at,devices_count,is_active,email) VALUES($1,$2,3,TRUE,'private-fixture@example.test')`, id, now)
	require.NoError(t, err)
	u, err := h.repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	token, err := h.repo.OwnerUserAccessRevision(ctx, u)
	require.NoError(t, err)
	return db, h, ctx, id, token, now
}
func TestOwnerMutationSQLUserAccessAuditAndCompensation(t *testing.T) {
	for _, kind := range []string{"days", "devices"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx, id, version, now := userAccessLab(t)
			_, err := db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_user_audit CHECK(resource<>'user_access') NOT VALID`)
			require.NoError(t, err)
			_, err = h.repo.ApplyOwnerUserAccess(ctx, id, version, kind, 1, now)
			require.Error(t, err)
			u, err := h.repo.User.GetByID(ctx, id)
			require.NoError(t, err)
			current, err := h.repo.OwnerUserAccessRevision(ctx, u)
			require.NoError(t, err)
			require.Equal(t, version, current)
			_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_user_audit`)
			require.NoError(t, err)
			receipt, err := h.repo.ApplyOwnerUserAccess(ctx, id, version, kind, 1, now)
			require.NoError(t, err)
			require.NotEqual(t, version, receipt.Revision)
			if kind == "days" {
				require.Equal(t, time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC), receipt.AfterExpiry.Time.UTC())
			} else {
				require.Equal(t, 1, receipt.AfterDevices)
			}
			_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_comp_audit CHECK(reason_code<>'owner_compensate') NOT VALID`)
			require.NoError(t, err)
			changed, err := h.repo.CompensateOwnerUserAccess(ctx, id, receipt)
			require.Error(t, err)
			require.False(t, changed)
			u, err = h.repo.User.GetByID(ctx, id)
			require.NoError(t, err)
			current, err = h.repo.OwnerUserAccessRevision(ctx, u)
			require.NoError(t, err)
			require.Equal(t, receipt.Revision, current)
			_, err = db.Exec(`ALTER TABLE owner_domain_audit DROP CONSTRAINT synthetic_comp_audit`)
			require.NoError(t, err)
			changed, err = h.repo.CompensateOwnerUserAccess(ctx, id, receipt)
			require.NoError(t, err)
			require.True(t, changed)
			changed, err = h.repo.CompensateOwnerUserAccess(ctx, id, receipt)
			require.NoError(t, err)
			require.False(t, changed)
			u, err = h.repo.User.GetByID(ctx, id)
			require.NoError(t, err)
			require.True(t, now.Equal(u.ExpireAt.Time))
			require.Equal(t, 3, u.DevicesCount)
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE operation_id=$1`, receipt.OperationID).Scan(&n))
			require.Equal(t, 2, n)
			var audit string
			require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a WHERE resource='user_access'`).Scan(&audit))
			require.NotContains(t, audit, "private-fixture@example.test")
			require.Contains(t, audit, "owner_compensate")
		})
	}
}
func TestOwnerMutationSQLUserAccessABAAndNewerPurchase(t *testing.T) {
	for _, kind := range []string{"days", "devices"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx, id, old, now := userAccessLab(t)
			query := `UPDATE users SET expire_at=$2 WHERE id=$1`
			a, b := any(now), any(now.Add(24*time.Hour))
			if kind == "devices" {
				query = `UPDATE users SET devices_count=$2 WHERE id=$1`
				a, b = 3, 4
			}
			_, err := db.Exec(query, id, b)
			require.NoError(t, err)
			_, err = db.Exec(query, id, a)
			require.NoError(t, err)
			_, err = h.repo.ApplyOwnerUserAccess(ctx, id, old, kind, 1, now)
			require.ErrorIs(t, err, repository.ErrOwnerOperationConflict)
			u, err := h.repo.User.GetByID(ctx, id)
			require.NoError(t, err)
			current, err := h.repo.OwnerUserAccessRevision(ctx, u)
			require.NoError(t, err)
			receipt, err := h.repo.ApplyOwnerUserAccess(ctx, id, current, kind, 1, now)
			require.NoError(t, err)
			// A newer writer changes rights and returns values to the exact forward value.
			target := any(receipt.AfterExpiry.Time)
			other := any(receipt.AfterExpiry.Time.Add(24 * time.Hour))
			if kind == "devices" {
				target = receipt.AfterDevices
				other = receipt.AfterDevices + 1
			}
			_, err = db.Exec(query, id, other)
			require.NoError(t, err)
			_, err = db.Exec(query, id, target)
			require.NoError(t, err)
			changed, err := h.repo.CompensateOwnerUserAccess(ctx, id, receipt)
			require.NoError(t, err)
			require.False(t, changed, "ABA/newer writer prevents stale compensation")
			// Caller-supplied stamps cannot reset sequence history.
			_, err = db.Exec(`UPDATE users SET owner_revision=1 WHERE id=$1`, id)
			require.NoError(t, err)
			u, err = h.repo.User.GetByID(ctx, id)
			require.NoError(t, err)
			current, err = h.repo.OwnerUserAccessRevision(ctx, u)
			require.NoError(t, err)
			require.NotEqual(t, old, current)
			require.NotEqual(t, receipt.Revision, current)
		})
	}
}
func TestOwnerMutationSQLUserAccessConcurrentAndRevocation(t *testing.T) {
	for _, kind := range []string{"concurrent", "role", "token"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx, id, version, now := userAccessLab(t)
			blocker, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			defer blocker.Rollback()
			_, err = blocker.Exec(`SELECT id FROM users WHERE id=$1 FOR UPDATE`, id)
			require.NoError(t, err)
			token := "synthetic-owner-user-token"
			wall := time.Now().UTC()
			p := actor.FromContext(ctx).WithStaffSession(repository.SessionTokenDigest(token), wall.Add(-time.Minute), wall.Add(time.Hour))
			bound := actor.WithContext(ctx, p)
			count := 1
			if kind == "concurrent" {
				count = 2
			}
			results := make(chan error, count)
			var wg sync.WaitGroup
			for i := 0; i < count; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, err := h.repo.ApplyOwnerUserAccess(bound, id, version, "days", 1, now)
					results <- err
				}()
			}
			require.Eventually(t, func() bool {
				var n int
				e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT id FROM users WHERE id=%FOR UPDATE'`).Scan(&n)
				return e == nil && n == count
			}, 3*time.Second, 10*time.Millisecond)
			if kind == "role" {
				_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, p.ID)
				require.NoError(t, err)
			}
			if kind == "token" {
				require.NoError(t, h.repo.RevokeSession(ctx, token, wall.Add(time.Hour)))
			}
			require.NoError(t, blocker.Commit())
			wg.Wait()
			close(results)
			success := 0
			conflict := 0
			for err := range results {
				if kind == "concurrent" {
					if err == nil {
						success++
					} else {
						require.ErrorIs(t, err, repository.ErrOwnerOperationConflict)
						conflict++
					}
				} else {
					require.ErrorIs(t, err, actor.ErrForbidden)
				}
			}
			if kind == "concurrent" {
				require.Equal(t, 1, success)
				require.Equal(t, 1, conflict)
			}
			var n int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='user_access'`).Scan(&n))
			require.Equal(t, success, n)
		})
	}
}
func TestOwnerMutationSQLUserAccessTimeAndListSnapshot(t *testing.T) {
	for _, days := range []int{-1, 1} {
		for _, empty := range []bool{false, true} {
			t.Run(strconv.Itoa(days)+strconv.FormatBool(empty), func(t *testing.T) {
				db, h, ctx, id, _, now := userAccessLab(t)
				if empty {
					_, err := db.Exec(`UPDATE users SET expire_at=NULL,devices_count=0 WHERE id=$1`, id)
					require.NoError(t, err)
				}
				rows, _, err := h.repo.User.GetAdminUsers(ctx, "", 20, 0, "all")
				require.NoError(t, err)
				require.Len(t, rows, 1)
				selected, err := repository.OwnerUserListRevision(rows[0])
				require.NoError(t, err)
				u, err := h.repo.User.GetByID(ctx, id)
				require.NoError(t, err)
				version, err := h.repo.OwnerUserAccessRevision(ctx, u)
				require.NoError(t, err)
				require.Equal(t, selected, version)
				// PII metadata and same-value VPN upsert must not invalidate rights snapshots.
				_, err = db.Exec(`UPDATE users SET email='other-private@example.test' WHERE id=$1`, id)
				require.NoError(t, err)
				if !empty {
					require.NoError(t, h.repo.User.UpsertVPNUser(ctx, id, "synthetic-vpn", "https://example.test/synthetic", now))
				}
				receipt, err := h.repo.ApplyOwnerUserAccess(ctx, id, version, "days", days, now)
				require.NoError(t, err)
				require.True(t, now.AddDate(0, 0, days).Equal(receipt.AfterExpiry.Time))
			})
		}
	}
}
func TestOwnerMutationSQLUserAccessHTTPPreconditionsAndCompensation(t *testing.T) {
	db, h, ctx, id, version, _ := userAccessLab(t)
	h.services.VPN = service.NewVPNService(h.cfg, h.repo, nil)
	token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, mustOwnerID(t, ctx), "fixture", "admin")
	require.NoError(t, err)
	for _, kind := range []string{"days", "devices"} {
		send := func(expected string) *httptest.ResponseRecorder {
			body := map[string]any{"user_id": id.String(), "reason": "private reason never domain audit", "expected_revision": expected}
			fn := h.HandleWebAdminAddDays
			if kind == "days" {
				body["days"] = 1
			} else {
				body["devices"] = 4
				fn = h.HandleWebAdminSetDevices
			}
			raw, _ := json.Marshal(body)
			r := httptest.NewRequest("POST", "/api/admin/fixture", strings.NewReader(string(raw)))
			r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
			w := httptest.NewRecorder()
			middleware.RequireAdmin(h.cfg.JWTAdminSecret, fn, h.repo.AdminUser)(w, r)
			return w
		}
		require.Equal(t, 428, send("").Code)
		u, err := h.repo.User.GetByID(ctx, id)
		require.NoError(t, err)
		version, err = h.repo.OwnerUserAccessRevision(ctx, u)
		require.NoError(t, err)
		require.Equal(t, 500, send(version).Code, "unconfigured Panel is transport failure, never success")
		u, err = h.repo.User.GetByID(ctx, id)
		require.NoError(t, err)
		require.Equal(t, 3, u.DevicesCount)
		require.Equal(t, 409, send(version).Code, "compensation must not resurrect an old revision")
	}
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='user_access'`).Scan(&n))
	require.Equal(t, 4, n)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT string_agg(row_to_json(a)::text,'') FROM owner_domain_audit a WHERE resource='user_access'`).Scan(&audit))
	require.NotContains(t, audit, "private reason")
}

func TestOwnerMutationSQLUserAccessDatePolicies(t *testing.T) {
	db, h, ctx, _, _, now := userAccessLab(t)
	cases := []struct{ offset, days, expected int }{{2, 1, 3}, {-2, 1, 1}, {2, -1, 1}, {-2, -1, -3}, {0, 1, 1}, {0, -1, -1}}
	for _, c := range cases {
		id := uuid.New()
		_, err := db.Exec(`INSERT INTO users(id,expire_at,devices_count,is_active) VALUES($1,$2,3,TRUE)`, id, now.AddDate(0, 0, c.offset))
		require.NoError(t, err)
		u, err := h.repo.User.GetByID(ctx, id)
		require.NoError(t, err)
		version, err := h.repo.OwnerUserAccessRevision(ctx, u)
		require.NoError(t, err)
		result, err := h.repo.ApplyOwnerUserAccess(ctx, id, version, "days", c.days, now)
		require.NoError(t, err)
		require.True(t, now.AddDate(0, 0, c.expected).Equal(result.AfterExpiry.Time))
	}
}
