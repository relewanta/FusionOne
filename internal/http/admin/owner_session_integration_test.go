package admin

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestOwnerMutationSQLSessionRevocationAfterWait(t *testing.T) {
	for _, kind := range []string{"token", "account", "password"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx := ownerOperationsLab(t)
			p := tariffFixture()
			require.NoError(t, h.repo.Tariff.Create(ctx, &p))
			original := nativeOwnerRevision(t, h, ctx, "tariff", p.ID.String(), tariffRecord(p).Revision)
			principal := actor.FromContext(ctx)
			id, err := strconv.Atoi(principal.ID)
			require.NoError(t, err)
			result := make(chan int, 1)
			// In token/account cases the SAME revocation transaction starts before JWT
			// issuance, holds the tariff lock, writes revocation, then commits. A BEGIN
			// timestamp barrier would miss this valid in-flight token.
			require.NoError(t, h.repo.WithTx(ctx, func(blocker *repository.Repository) error {
				_, err := blocker.Tariff.GetByIDForUpdate(ctx, p.ID)
				require.NoError(t, err)
				token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, id, "owner-fixture", "admin")
				require.NoError(t, err)
				claims, err := auth.ValidateJWT(token, h.cfg.JWTAdminSecret)
				require.NoError(t, err)
				updated := p
				updated.Price = 333
				raw, err := json.Marshal(adminTariffInput{Tariff: updated, ExpectedRevision: original})
				require.NoError(t, err)
				go func() {
					r := httptest.NewRequest("PUT", "/api/admin/tariffs/"+p.ID.String(), strings.NewReader(string(raw)))
					r.SetPathValue("id", p.ID.String())
					r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
					w := httptest.NewRecorder()
					middleware.RequireAdmin(h.cfg.JWTAdminSecret, h.HandleWebAdminTariffItem, h.repo.AdminUser)(w, r)
					result <- w.Code
				}()
				require.Eventually(t, func() bool {
					var n int
					e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT id, name, description%FOR UPDATE'`).Scan(&n)
					return e == nil && n == 1
				}, 3*time.Second, 10*time.Millisecond)
				switch kind {
				case "token":
					return blocker.RevokeSession(ctx, token, claims.ExpiresAt.Time)
				case "account":
					return blocker.RevokeAllSessions(ctx, "admin", principal.ID)
				case "password":
					return h.repo.ChangeAdminPasswordAndRevoke(ctx, id, "synthetic-changed-hash")
				}
				return nil
			}))
			require.Equal(t, 403, <-result)
			stored, err := h.repo.Tariff.GetByID(ctx, p.ID)
			require.NoError(t, err)
			require.Equal(t, p.Price, stored.Price)
			var count int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&count))
			require.Zero(t, count)
		})
	}
}
func TestOwnerMutationSQLSessionBarrierClockAndMonotonicity(t *testing.T) {
	db, h, ctx := ownerOperationsLab(t)
	id := actor.FromContext(ctx).ID
	var issued time.Time
	require.NoError(t, h.repo.WithTx(ctx, func(tx *repository.Repository) error {
		issued = time.Now().UTC()
		time.Sleep(2 * time.Millisecond)
		return tx.RevokeAllSessions(ctx, "admin", id)
	}))
	var barrier time.Time
	require.NoError(t, db.QueryRow(`SELECT not_before FROM session_barriers WHERE kind='admin' AND subject=$1`, id).Scan(&barrier))
	require.False(t, barrier.Before(issued), "a token issued after BEGIN but before revoke is included")
	var future time.Time
	require.NoError(t, db.QueryRow(`UPDATE session_barriers SET not_before=clock_timestamp()+INTERVAL '1 hour' WHERE kind='admin' AND subject=$1 RETURNING not_before`, id).Scan(&future))
	require.NoError(t, h.repo.RevokeAllSessions(ctx, "admin", id))
	require.NoError(t, db.QueryRow(`SELECT not_before FROM session_barriers WHERE kind='admin' AND subject=$1`, id).Scan(&barrier))
	require.Equal(t, future, barrier, "barrier never regresses on a backward clock/reordered revoke")
}
func TestOwnerMutationSQLLateSessionProofRejectsExpiredAndMalformed(t *testing.T) {
	_, h, ctx := ownerOperationsLab(t)
	p := tariffFixture()
	require.NoError(t, h.repo.Tariff.Create(ctx, &p))
	revision := nativeOwnerRevision(t, h, ctx, "tariff", p.ID.String(), tariffRecord(p).Revision)
	for _, digest := range []string{strings.Repeat("a", 64), "malformed"} {
		// Controlled historical proof: actual JWT adapter is covered above; this
		// direct repository-bound request checks the late expiry/shape boundary.
		principal := actor.FromContext(ctx).WithStaffSession(digest, time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC))
		bound := actor.WithContext(context.Background(), principal)
		require.Equal(t, 403, ownerRequest(t, h, bound, "tariff", "PUT", p.ID.String(), "", adminTariffInput{Tariff: p, ExpectedRevision: revision}).Code)
	}
}

func TestOwnerMutationSQLSessionCommitFence(t *testing.T) {
	for _, kind := range []string{"token", "account"} {
		t.Run(kind, func(t *testing.T) {
			db, h, ctx := ownerOperationsLab(t)
			plan := tariffFixture()
			require.NoError(t, h.repo.Tariff.Create(ctx, &plan))
			id, err := strconv.Atoi(actor.FromContext(ctx).ID)
			require.NoError(t, err)
			token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, id, "owner-fixture", "admin")
			require.NoError(t, err)
			claims, err := auth.ValidateJWT(token, h.cfg.JWTAdminSecret)
			require.NoError(t, err)
			ready, release := make(chan struct{}), make(chan struct{})
			released := false
			defer func() {
				if !released {
					close(release)
				}
			}()
			completed := make(chan int, 1)
			go func() {
				r := httptest.NewRequest("POST", "/api/admin/fenced-fixture", nil)
				r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
				w := httptest.NewRecorder()
				middleware.RequireAdmin(h.cfg.JWTAdminSecret, func(w http.ResponseWriter, r *http.Request) {
					err := h.repo.WithTx(r.Context(), func(tx *repository.Repository) error {
						current, err := tx.Tariff.GetByIDForUpdate(r.Context(), plan.ID)
						if err != nil {
							return err
						}
						before, err := tx.OwnerRecordRevision(r.Context(), "tariff", plan.ID.String(), tariffRecord(*current).Revision)
						if err != nil {
							return err
						}
						current.Price = 333
						if err = tx.Tariff.Update(r.Context(), current); err != nil {
							return err
						}
						after, err := tx.OwnerRecordRevision(r.Context(), "tariff", plan.ID.String(), tariffRecord(*current).Revision)
						if err != nil {
							return err
						}
						if err = tx.WriteOwnerAudit(r.Context(), repository.OwnerAudit{Resource: "tariff", SubjectID: plan.ID.String(), Action: "update", BeforeRevision: before, AfterRevision: after, ChangedFields: []string{"price"}}); err != nil {
							return err
						}
						close(ready)
						<-release
						return nil
					})
					if err != nil {
						w.WriteHeader(500)
					} else {
						w.WriteHeader(200)
					}
				}, h.repo.AdminUser)(w, r)
				completed <- w.Code
			}()
			select {
			case <-ready:
			case code := <-completed:
				t.Fatalf("mutation failed before commit fence: %d", code)
			case <-time.After(3 * time.Second):
				t.Fatal("commit fence not reached")
			}
			revokeDone := make(chan error, 1)
			pattern := "SELECT pg_advisory_xact_lock(hashtextextended%"
			if kind == "token" {
				go func() { revokeDone <- h.repo.RevokeSession(ctx, token, claims.ExpiresAt.Time) }()
			} else {
				pattern = "SELECT id FROM admin_users WHERE id=%FOR UPDATE"
				go func() { revokeDone <- h.repo.RevokeAllSessions(ctx, "admin", strconv.Itoa(id)) }()
			}
			require.Eventually(t, func() bool {
				var n int
				e := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE $1`, pattern).Scan(&n)
				return e == nil && n == 1
			}, 3*time.Second, 10*time.Millisecond, "revocation really waits for the checked mutation to commit")
			close(release)
			released = true
			require.Equal(t, 200, <-completed)
			require.NoError(t, <-revokeDone)
			stored, err := h.repo.Tariff.GetByID(ctx, plan.ID)
			require.NoError(t, err)
			require.Equal(t, 333.0, stored.Price)
			var count int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit`).Scan(&count))
			require.Equal(t, 1, count)
		})
	}
}
