package web

import (
	"context"
	"database/sql"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
)

type statusUserRepo struct {
	repository.UserRepository
	id uuid.UUID
}

func (u *statusUserRepo) GetByID(context.Context, uuid.UUID) (*repository.User, error) {
	return &repository.User{ID: u.id}, nil
}
func TestPaymentStatusOwnerAndStates(t *testing.T) {
	for _, status := range []string{"pending", "paid", "provisioning", "fulfilled", "failed", "other-owner", "not-found", "db-error", "unauthenticated"} {
		t.Run(status, func(t *testing.T) {
			db, m, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			repo := repository.New(db)
			id := uuid.New()
			repo.User = &statusUserRepo{id: id}
			h := &Handler{repo: repo}
			req := httptest.NewRequest("GET", "/api/user/payments/order", nil)
			req.SetPathValue("id", "order")
			if status != "unauthenticated" {
				req = req.WithContext(context.WithValue(req.Context(), middleware.UserClaimsContextKey, &auth.UserClaims{UserID: id}))
			}
			want := 200
			if status != "unauthenticated" {
				q := m.ExpectQuery(regexp.QuoteMeta("SELECT transaction_id, user_id, amount, status, target_tariff, created_at, order_snapshot FROM payments WHERE transaction_id = $1")).WithArgs("order")
				switch status {
				case "not-found":
					q.WillReturnError(sql.ErrNoRows)
					want = 404
				case "db-error":
					q.WillReturnError(context.DeadlineExceeded)
					want = 503
				default:
					owner := id
					if status == "other-owner" {
						owner = uuid.New()
						want = 404
					}
					q.WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).AddRow("order", owner, 10, status, "bypass:pack", time.Now(), nil))
				}
			} else {
				want = 401
			}
			rec := httptest.NewRecorder()
			h.HandlePaymentStatus(rec, req)
			require.Equal(t, want, rec.Code)
			require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			if want == 200 {
				require.Contains(t, rec.Body.String(), status)
				require.Contains(t, rec.Body.String(), "\"kind\":\"bypass\"")
			}
			if want == 404 {
				require.NotContains(t, rec.Body.String(), "\"amount\"")
			}
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}
func TestOpenApplicationWithoutReimport(t *testing.T) {
	h, m := setupRedirectTestEnv(t)
	m.ExpectQuery(regexp.QuoteMeta("SELECT key, value FROM settings")).WillReturnRows(sqlmock.NewRows([]string{"key", "value"}))
	rec := httptest.NewRecorder()
	h.HandleAppRedirect(rec, httptest.NewRequest("GET", "/api/redirect?app=incy&open=1", nil))
	require.Equal(t, 200, rec.Code)
	require.Contains(t, rec.Body.String(), "incy://")
	require.NotContains(t, rec.Body.String(), "incy://add/")
	require.NoError(t, m.ExpectationsWereMet())
}
