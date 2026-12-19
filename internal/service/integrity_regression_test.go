package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/DATA-DOG/go-sqlmock"
	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/testutil"
	"testing"
	"time"
)

func auditUserRows(id, tariff uuid.UUID) *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "serial_id", "telegram_id", "email", "tg_username", "vpn_username", "subscription_url", "created_at", "expire_at", "active_discount", "is_active", "devices_count", "scheduled_device_limit", "tariff_id", "web_token", "agreements_accepted", "onboarding_completed"}).AddRow(id, 1, 1, "audit@example.test", "audit", "existing_vpn", "https://sub.example.test/key", time.Now(), time.Now().Add(time.Hour), 0, true, 3, 0, tariff, "", true, true)
}
func TestVPNPanelFailureCannotCompleteActivation(t *testing.T) {
	for _, status := range []int{404, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			db, m, e := sqlmock.New()
			require.NoError(t, e)
			defer db.Close()
			id, tariff := uuid.New(), uuid.New()
			m.ExpectQuery("INSERT INTO operation_leases").WithArgs("vpn:"+id.String(), sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"claimed"}).AddRow(1))
			m.ExpectQuery("SELECT id, serial_id").WithArgs(id).WillReturnRows(auditUserRows(id, tariff))
			m.ExpectQuery("SELECT entitled_squads").WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"entitled_squads"}).AddRow(nil))
			m.ExpectQuery("SELECT id, serial_id").WithArgs(id).WillReturnRows(auditUserRows(id, tariff))
			m.ExpectQuery("SELECT id, name, description").WithArgs(tariff).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).AddRow(tariff, "Tariff", "", 199, 30, 3, 50, true, 0))
			m.ExpectQuery("SELECT squad_id FROM tariff_squads").WithArgs(tariff).WillReturnRows(sqlmock.NewRows([]string{"squad_id"}).AddRow(uuid.NewString()))
			m.ExpectExec("DELETE FROM operation_leases").WithArgs("vpn:"+id.String(), sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				fmt.Fprintf(w, `{"message":"unavailable","statusCode":%d}`, status)
			}))
			defer server.Close()
			c, e := remapi.NewClient(server.URL, remapi.StaticToken{Token: "test-only"}, remapi.WithClient(server.Client()))
			require.NoError(t, e)
			s := NewVPNService(&config.Config{}, repository.New(db), remapi.NewClientExt(c))
			require.Error(t, s.SyncSubscription(context.Background(), id))
			require.Equal(t, 1, calls)
			require.NoError(t, m.ExpectationsWereMet())
		})
	}
}
func TestHiddenTariffCannotCreateInvoice(t *testing.T) {
	db, m, e := sqlmock.New()
	require.NoError(t, e)
	defer db.Close()
	id, tariff := uuid.New(), uuid.New()
	m.ExpectQuery("SELECT id, name, description").WithArgs(tariff).WillReturnRows(sqlmock.NewRows([]string{"id", "name", "description", "price", "duration_days", "included_devices", "extra_device_price", "is_active", "sort_order"}).AddRow(tariff, "Archived", "", 199, 30, 3, 50, false, 0))
	m.ExpectQuery("SELECT squad_id FROM tariff_squads").WithArgs(tariff).WillReturnRows(sqlmock.NewRows([]string{"squad_id"}))
	repo := repository.New(db)
	s := NewBillingService(repo, nil, NewPricingService(repo))
	manager := payment.NewManager()
	manager.Register(testutil.NewPendingProvider())
	manager.SetDefault("test")
	invoice, e := s.CreateSubscriptionInvoiceForDevices(context.Background(), manager, id, "audit", "testbot", tariff, 3)
	require.ErrorIs(t, e, ErrTariffNotFound)
	require.Nil(t, invoice)
	require.NoError(t, m.ExpectationsWereMet())
}
func TestWrongSubscriptionAmountCannotChangeOrder(t *testing.T) {
	db, m, e := sqlmock.New()
	require.NoError(t, e)
	defer db.Close()
	id := uuid.New()
	m.ExpectBegin()
	m.ExpectQuery("SELECT transaction_id.*FOR UPDATE").WithArgs("audit-tx").WillReturnRows(sqlmock.NewRows([]string{"transaction_id", "user_id", "amount", "status", "target_tariff", "created_at", "order_snapshot"}).AddRow("audit-tx", id, 199, "pending", uuid.NewString()+"|3", time.Now(), nil))
	m.ExpectRollback()
	p, e := ConfirmPayment(context.Background(), repository.New(db), "audit-tx", 1)
	require.Error(t, e)
	require.Nil(t, p)
	require.NoError(t, m.ExpectationsWereMet())
}
func TestTelegramMissingAuthDateRejected(t *testing.T) {
	token := "test-only-bot-token"
	user := `{"id":12345,"first_name":"Audit"}`
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte(token))
	mac := hmac.New(sha256.New, key.Sum(nil))
	mac.Write([]byte("user=" + user))
	values := url.Values{"user": {user}, "hash": {hex.EncodeToString(mac.Sum(nil))}}
	s := &AuthService{telegramExchangeTTL: 5 * time.Minute, telegramNow: func() time.Time { return time.Unix(1800000000, 0) }}
	u, e := s.ValidateTelegramWebAppData(values.Encode(), token)
	require.Error(t, e)
	require.Nil(t, u)
}
