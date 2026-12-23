package r1profile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

type unavailableAttemptEvidence struct{}
type unavailableRefundEvidence struct{}

func TestClosedCanonicalOwnerSalesCapability(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	owner, id := supportStaffSecurityFixture(t, f, "admin")
	const path = "/api/admin/operations"
	w := f.request(http.MethodGet, path, "", owner)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var view v1candidate.OperationsView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.Equal(t, 1, view.SchemaVersion)
	require.Equal(t, []string{"sales_change"}, view.Actions)
	require.Len(t, view.Sales, 1)
	policy := view.Sales[0]
	require.Equal(t, "all", policy.Scope)

	send := func(mode string, cookie *http.Cookie) *httptest.ResponseRecorder {
		body, err := json.Marshal(v1candidate.OwnerOperationCommand{
			ID: uuid.NewString(), Action: "sales_change", Scope: "all",
			Mode: mode, Revision: policy.Revision, Reason: "fixture_owner_sales",
		})
		require.NoError(t, err)
		return f.request(http.MethodPost, path, string(body), cookie)
	}
	setupOnly, _ := staffSecurityFixture(t, f, "admin")
	require.Equal(t, http.StatusForbidden, f.request(http.MethodGet, path, "", setupOnly).Code)
	require.Equal(t, http.StatusForbidden, send("paused", setupOnly).Code)

	blocked := send("open", owner)
	require.Equal(t, http.StatusConflict, blocked.Code, blocked.Body.String())
	require.Contains(t, blocked.Body.String(), "sales_configuration_unavailable")
	paused := send("paused", owner)
	require.Equal(t, http.StatusOK, paused.Code, paused.Body.String())
	require.Contains(t, paused.Body.String(), "policy_committed")
	var mode string
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT mode,revision FROM sales_policy WHERE scope='all'`).Scan(&mode, &revision))
	require.Equal(t, "paused", mode)
	require.Equal(t, policy.Revision+1, revision)

	_, err := f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, f.request(http.MethodGet, path, "", owner).Code)
	require.Equal(t, http.StatusForbidden, send("paused", owner).Code)
}

func TestClosedCanonicalProfileDoesNotFallBackToLegacyOperations(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")
	w := f.request(http.MethodGet, "/api/admin/operations", "", cookie)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var view v1candidate.OperationsView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.Equal(t, 1, view.SchemaVersion)
	require.Equal(t, []string{"sales_change"}, view.Actions)
	require.Len(t, view.Sales, 1)
	for _, policy := range view.Sales {
		require.NotEqual(t, "open", policy.Mode)
	}
	require.NotContains(t, w.Body.String(), "Не удалось загрузить состояние операций", "closed R1 must never query the legacy operations schema")

	// Canonical catalog reads remain initialized without a commercial policy.
	tariffs := f.request(http.MethodGet, "/api/admin/tariffs", "", cookie)
	require.Equal(t, http.StatusOK, tariffs.Code, tariffs.Body.String())
	require.JSONEq(t, `[]`, tariffs.Body.String())
	bypass := f.request(http.MethodGet, "/api/admin/bypass", "", cookie)
	require.Equal(t, http.StatusOK, bypass.Code, bypass.Body.String())
	require.Contains(t, bypass.Body.String(), `"config"`)
	require.Contains(t, bypass.Body.String(), `"packages":[]`)

	seededOffer := seedCanonicalMonthly(t, f, f.now)
	var directSquad string
	require.NoError(t, f.f.DB.QueryRow(`SELECT ordinary_policy->'squad_uuids'->>0 FROM product_policy WHERE singleton`).Scan(&directSquad))
	_, err := f.f.DB.Exec(`DELETE FROM tariffs WHERE id=$1`, seededOffer)
	require.NoError(t, err)
	draftBody := `{"name":"Закрытый черновик","description":"Тест без бизнес-политики","price":199,"duration_days":30,"included_devices":3,"extra_device_price":50,"is_active":false,"sort_order":10,"squad_uuids":["` + directSquad + `"]}`
	created := f.request(http.MethodPost, "/api/admin/tariffs", draftBody, cookie)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	var draft canonicalAdminTariffDTO
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &draft))
	require.Equal(t, "draft", draft.SaleState)
	require.False(t, draft.IsActive)
	updatedBody := `{"name":"Закрытый черновик","description":"Изменённый черновик","price":199,"duration_days":30,"included_devices":4,"extra_device_price":50,"is_active":false,"sort_order":10,"squad_uuids":["` + directSquad + `"],"expected_revision":"1"}`
	updated := f.request(http.MethodPut, "/api/admin/tariffs/"+draft.ID, updatedBody, cookie)
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	require.Contains(t, updated.Body.String(), `"description":"Изменённый черновик"`)
	require.Contains(t, updated.Body.String(), `"revision":"2"`)
	active := strings.Replace(draftBody, `"is_active":false`, `"is_active":true`, 1)
	rejected := f.request(http.MethodPost, "/api/admin/tariffs", active, cookie)
	require.Equal(t, http.StatusConflict, rejected.Code, rejected.Body.String())
	list := f.request(http.MethodGet, "/api/admin/tariffs", "", cookie)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), `"Закрытый черновик"`)
	require.Contains(t, list.Body.String(), `"Изменённый черновик"`)

}

func (unavailableAttemptEvidence) ResolveAttemptEvidence(context.Context, v1candidate.AttemptRecord, string) (v1candidate.AttemptResolutionEvidence, error) {
	return v1candidate.AttemptResolutionEvidence{}, errors.New("fixture unavailable")
}

func (unavailableRefundEvidence) VerifyRefund(context.Context, v1candidate.AttemptRecord, string) (v1candidate.RefundFact, error) {
	return v1candidate.RefundFact{}, v1candidate.ErrRefundProof
}

func TestCanonicalOperationsSQLSnapshotResolverBinding(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	c := f.auth
	c.SnapshotRestore = true
	c.AttemptEvidence = unavailableAttemptEvidence{}
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, a, c)
	require.NoError(t, err)
	policy := businessFixturePolicy()
	require.Error(t, ingress.bindBusiness(t.Context(), policy), "evidence requires checkout journal")
	policy.Checkout = localCheckoutFixture("http://127.0.0.1:1")
	require.NoError(t, ingress.bindBusiness(t.Context(), policy))
	f.startup.ingress = ingress.Handler()
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-resolver-pass"), bcrypt.MinCost)
	require.NoError(t, err)
	var ownerID int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('resolver-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&ownerID))
	owner := supportExistingStaffSecurityFixture(t, f, ownerID, "resolver-owner", "fixture-resolver-pass")
	w := f.request("GET", "/api/admin/operations", "", owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"resolve_invoice"`)
	require.Contains(t, w.Body.String(), `"resolve_no_charge"`)
	require.Contains(t, w.Body.String(), `"refund_request"`)
	require.NotContains(t, w.Body.String(), `"refund_confirm"`)
	c.RefundEvidence = unavailableRefundEvidence{}
	a2, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress2, err := NewCanonicalIngress(t.Context(), f.startup.db, a2, c)
	require.NoError(t, err)
	require.NoError(t, ingress2.bindBusiness(t.Context(), policy))
	f.startup.ingress = ingress2.Handler()
	w = f.request("GET", "/api/admin/operations", "", owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"refund_confirm"`)
	// Explicit live read-only mode can bind the server-owned webhook+GET proof
	// source without enabling invoice creation or refund initiation.
	live := f.auth
	live.SnapshotRestore = true
	live.RefundEvidence = nil
	live.AttemptEvidence = nil
	configCopy := *live.Config
	configCopy.PlategaMID = payment.LocalSimulatorMerchant
	configCopy.PlategaSecret = strings.Repeat("s", 40)
	live.Config = &configCopy
	livePolicy := businessFixturePolicy()
	livePolicy.Checkout = localCheckoutFixture("https://api.payplatform.cc")
	livePolicy.Checkout.LiveReadOnly = true
	livePolicy.Checkout.RefundConfirmation = true
	livePolicy.Checkout.Capabilities.Scope = "live_read_only"
	aLive, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, live.Now, nil, nil)
	require.NoError(t, err)
	withRefund, err := NewCanonicalIngress(t.Context(), f.startup.db, aLive, live)
	require.NoError(t, err)
	require.NoError(t, withRefund.bindBusiness(t.Context(), livePolicy))
	f.startup.ingress = withRefund.Handler()
	w = f.request("GET", "/api/admin/operations", "", owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"refund_confirm"`)
	pay := f.request("POST", "/api/user/orders/"+uuid.NewString()+"/pay", "")
	require.NotEqual(t, 200, pay.Code)
	_, err = (canonicalRefundAuthority{}).VerifyRefund(t.Context(), v1candidate.AttemptRecord{}, "fixture")
	require.ErrorIs(t, err, v1candidate.ErrRefundProof)
	c.AttemptEvidence = nil
	c.RefundEvidence = nil
	policy.Checkout.ExportRecovery = true
	a3, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress3, err := NewCanonicalIngress(t.Context(), f.startup.db, a3, c)
	require.NoError(t, err)
	require.NoError(t, ingress3.bindBusiness(t.Context(), policy))
	f.startup.ingress = ingress3.Handler()
	w = f.request("GET", "/api/admin/operations", "", owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"resolve_invoice"`)
	require.NotContains(t, w.Body.String(), `"resolve_no_charge"`)
	c.AttemptEvidence = unavailableAttemptEvidence{}
	a4, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress4, err := NewCanonicalIngress(t.Context(), f.startup.db, a4, c)
	require.NoError(t, err)
	require.Error(t, ingress4.bindBusiness(t.Context(), policy), "two competing evidence sources must not be selected implicitly")
	c.AttemptEvidence = nil
	c.SnapshotRestore = false
	a5, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, c.Now, nil, nil)
	require.NoError(t, err)
	ingress5, err := NewCanonicalIngress(t.Context(), f.startup.db, a5, c)
	require.NoError(t, err)
	require.Error(t, ingress5.bindBusiness(t.Context(), policy), "export recovery requires a recovery model")
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='resolver-owner'`)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("GET", "/api/admin/operations", "", owner).Code)
}

func controlledBusinessFixture(t *testing.T) (*canonicalAuthFixture, *v1candidate.PeriodAllocator, *http.Cookie) {
	t.Helper()
	f := newCanonicalAuthFixture(t)
	a, err := v1candidate.NewPeriodAllocator(t.Context(), f.startup.db, f.auth.Now, nil, nil)
	require.NoError(t, err)
	ingress, err := NewCanonicalIngress(t.Context(), f.startup.db, a, f.auth)
	require.NoError(t, err)
	require.NoError(t, ingress.bindBusiness(t.Context(), businessFixturePolicy()))
	f.startup.ingress = ingress.Handler()
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	p := auth.RestoreSessionPolicy{Epoch: epoch, CompletedAt: f.now.Add(-time.Minute), ClockSkewKnown: true}
	token, err := p.IssueUser(f.auth.Config.JWTUserSecret, uuid.MustParse(f.f.Owner), "", f.now, time.Hour)
	require.NoError(t, err)
	return f, a, &http.Cookie{Name: "user_token", Value: token}
}
func TestCanonicalOperationsSQLDeviceRetentionOwnershipConcurrentUnbind(t *testing.T) {
	f, _, cookie := controlledBusinessFixture(t)
	w := f.request("GET", "/api/user/devices", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "fixture-hash/")
	var view struct {
		Limit           int64 `json:"limit"`
		IncludedDevices int64 `json:"included_devices"`
		Used            int   `json:"used"`
		Devices         []struct {
			RetentionRank *int64    `json:"retention_rank"`
			RegisteredAt  time.Time `json:"registered_at"`
		} `json:"devices"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.EqualValues(t, 10, view.Limit)
	require.EqualValues(t, 3, view.IncludedDevices)
	require.Equal(t, 4, view.Used)
	require.Len(t, view.Devices, 4)
	for _, device := range view.Devices {
		require.NotNil(t, device.RetentionRank)
		require.GreaterOrEqual(t, *device.RetentionRank, int64(0))
		require.False(t, device.RegisteredAt.IsZero())
	}
	w = f.request("GET", "/api/user/devices/cancel", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	var decrease v1candidate.DeviceDecreaseView
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &decrease))
	cmd := v1candidate.DeviceDecreaseCommand{CommandID: uuid.NewString(), PeriodID: decrease.PeriodID, PeriodRevision: decrease.PeriodRevision, AnchorVersion: decrease.AnchorVersion, TargetLimit: 3, KeepDevices: f.f.Devices[:3], RegistryHash: decrease.RegistryHash}
	offer := seedCanonicalMonthly(t, f, f.now)
	acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
	raw, _ := json.Marshal(cmd)
	w = f.request("POST", "/api/user/devices/cancel", string(raw), cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	var plan v1candidate.DeviceDecreasePlan
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &plan))
	require.True(t, plan.AppliesAt.Equal(f.f.Now.Add(24*time.Hour)))
	// Scheduling the next boundary never takes away already-paid places.
	w = f.request("GET", "/api/user/devices", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.EqualValues(t, 10, view.Limit)
	other, _ := f.mini(t, 67891)
	body := `{"command_id":"` + uuid.NewString() + `","expected_revision":1}`
	require.Equal(t, 409, f.request("POST", "/api/user/devices/"+f.f.Devices[3]+"/unbind", body, other).Code)
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- f.request("POST", "/api/user/devices/"+f.f.Devices[3]+"/unbind", body, cookie).Code
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='device_unbind'`).Scan(&count))
	require.Equal(t, 1, count)
	w = f.request("GET", "/api/user/devices", "", cookie)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
	require.Equal(t, 3, view.Used)
	// No HTTP-controlled native admission capability is introduced.
	require.ErrorIs(t, (canonicalDeviceOwner{}).VerifyDeviceEnforcement(t.Context(), v1candidate.DeviceEnforcementScope{}), v1candidate.ErrDeviceAdmission)
}
func TestCanonicalOperationsSQLFinanceCurrentOwnerAndSession(t *testing.T) {
	f, _, user := controlledBusinessFixture(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-finance-pass"), bcrypt.MinCost)
	require.NoError(t, err)
	var id int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('finance-owner',$1,'admin') RETURNING id`, string(hash)).Scan(&id))
	owner := supportExistingStaffSecurityFixture(t, f, id, "finance-owner", "fixture-finance-pass")
	path := "/api/admin/operations?view=finance&include_test=true&from=2028-02-29T00:00:00Z&to=2028-03-01T00:00:00Z"
	require.Equal(t, 401, f.request("GET", path, "", user).Code)
	w := f.request("GET", path, "", owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	var finance v1candidate.FinancialSummary
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &finance))
	require.Equal(t, "822", finance.GrossCollectedMinor)
	real := f.request("GET", "/api/admin/operations?view=finance&from=2028-02-29T00:00:00Z&to=2028-03-01T00:00:00Z", "", owner)
	require.Equal(t, 200, real.Code, real.Body.String())
	var realFinance v1candidate.FinancialSummary
	require.NoError(t, json.Unmarshal(real.Body.Bytes(), &realFinance))
	require.Equal(t, "0", realFinance.GrossCollectedMinor)
	require.Zero(t, realFinance.RealPayingAccounts)
	require.Nil(t, finance.FeesMinor)
	require.Equal(t, "UNRECONCILED", finance.StatementReconciliation)
	settingsPath := "/api/admin/operations?view=finance_settings"
	require.Equal(t, 401, f.request("GET", settingsPath, "", user).Code)
	settingsRead := f.request("GET", settingsPath, "", owner)
	require.Equal(t, 200, settingsRead.Code, settingsRead.Body.String())
	var settings v1candidate.FinanceSettings
	require.NoError(t, json.Unmarshal(settingsRead.Body.Bytes(), &settings))
	require.Zero(t, settings.Revision)
	saveBody := `{"revision":"0","platega_fee_bps":700,"expenses":[{"id":"00000000-0000-4000-8000-000000000101","label":"Сервер 1","amount_minor":"36000","cadence":"monthly","enabled":true}]}`
	saved := f.request("POST", settingsPath, saveBody, owner)
	require.Equal(t, 200, saved.Code, saved.Body.String())
	replay := f.request("POST", settingsPath, saveBody, owner)
	require.Equal(t, 200, replay.Code, replay.Body.String())
	require.JSONEq(t, saved.Body.String(), replay.Body.String())
	require.Equal(t, 400, f.request("POST", settingsPath, `{"revision":"0","revision":"1"}`, owner).Code)
	require.Equal(t, 400, f.request("POST", settingsPath, `{"unknown":true}`, owner).Code)
	// Exact half-open cash window excludes a payment at its upper bound.
	w = f.request("GET", "/api/admin/operations?view=finance&from=2028-02-28T00:00:00Z&to=2028-02-29T00:00:00Z", "", owner)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"gross_collected_minor":"0"`)
	require.Equal(t, 400, f.request("GET", path+"&from=2028-01-01T00:00:00Z", "", owner).Code)
	operations := f.request("GET", "/api/admin/operations", "", owner)
	require.Equal(t, 200, operations.Code, operations.Body.String())
	require.NotContains(t, operations.Body.String(), "fixture-hash/")
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, id)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("GET", path, "", owner).Code)
	require.Equal(t, 403, f.request("POST", settingsPath, saveBody, owner).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='admin' WHERE id=$1`, id)
	require.NoError(t, err)
	require.NoError(t, repository.New(f.f.DB).RevokeSession(t.Context(), owner.Value, f.now.Add(time.Hour)))
	require.Equal(t, 401, f.request("GET", path, "", owner).Code)
	require.Equal(t, 401, f.request("POST", settingsPath, saveBody, owner).Code)
	// Even a trusted domain principal cannot omit authenticated session evidence.
	tx, err := f.f.DB.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: strconv.Itoa(id), Role: "admin"})
	require.ErrorIs(t, repository.AuthorizeOwnerTransaction(ctx, tx), actor.ErrForbidden)
}

func TestCanonicalActivationSQLNormalOwnerVerifiedSignupPrivacyAndRetries(t *testing.T) {
	f, _, user := controlledBusinessFixture(t)
	password, err := bcrypt.GenerateFromPassword([]byte("fixture-activation-password"), bcrypt.MinCost)
	require.NoError(t, err)
	var staff int
	require.NoError(t, f.f.DB.QueryRow(`INSERT INTO admin_users(login,password_hash,role) VALUES('activation-owner',$1,'admin') RETURNING id`, string(password)).Scan(&staff))
	owner := supportExistingStaffSecurityFixture(t, f, staff, "activation-owner", "fixture-activation-password")
	path := "/api/admin/operations?view=activation&from=2020-01-01T00:00:00Z&to=2030-01-01T00:00:00Z"
	require.Equal(t, 401, f.request("GET", path, "", user).Code)
	before := f.request("GET", path, "", owner)
	require.Equal(t, 200, before.Code, before.Body.String())
	var baseline v1candidate.ActivationSummary
	require.NoError(t, json.Unmarshal(before.Body.Bytes(), &baseline))
	require.NotEqual(t, "0", baseline.PaidOrders)
	mini, body := f.mini(t, 7834567)
	for range 3 {
		require.Equal(t, 200, f.request("POST", "/api/auth/telegram/miniapp", body, mini).Code)
	}
	require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", `{"initData":"unverified"}`).Code)
	after := f.request("GET", path, "", owner)
	require.Equal(t, 200, after.Code, after.Body.String())
	require.Equal(t, "no-store", after.Header().Get("Cache-Control"))
	var view v1candidate.ActivationSummary
	require.NoError(t, json.Unmarshal(after.Body.Bytes(), &view))
	beforeCount, err := strconv.Atoi(baseline.SignupAccounts)
	require.NoError(t, err)
	require.Equal(t, strconv.Itoa(beforeCount+1), view.SignupAccounts)
	sources := map[string]string{}
	for _, row := range view.SignupSources {
		sources[row.Source] = row.Accounts
	}
	require.Equal(t, "1", sources["telegram_assertion"])
	require.Equal(t, "0", sources["email_otp"])
	require.Equal(t, baseline.SignupAccounts, sources["unknown"])
	require.Equal(t, baseline.PaidOrders, view.PaidOrders)
	require.Equal(t, baseline.CheckoutOrders, view.CheckoutOrders)
	require.Equal(t, baseline.FirstProvisionedPeriods, view.FirstProvisionedPeriods)
	require.Nil(t, view.WorkingTunnelAccounts)
	require.Equal(t, "UNVERIFIED", view.WorkingTunnelEvidence)
	require.Equal(t, "UNAVAILABLE", view.SourceAttribution)
	for _, secret := range []string{f.f.Owner, f.f.Order, owner.Value, mini.Value, "7834567", "@", "http://", "https://", "payment_url", "vless"} {
		require.NotContains(t, after.Body.String(), secret)
	}
	again := f.request("GET", path, "", owner)
	require.Equal(t, 200, again.Code)
	require.JSONEq(t, after.Body.String(), again.Body.String())
	require.Equal(t, 400, f.request("GET", path+"&source=https://private.invalid/path", "", owner).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, staff)
	require.NoError(t, err)
	require.Equal(t, 403, f.request("GET", path, "", owner).Code)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='admin' WHERE id=$1`, staff)
	require.NoError(t, err)
	require.NoError(t, repository.New(f.f.DB).RevokeSession(t.Context(), owner.Value, f.now.Add(time.Hour)))
	require.Equal(t, 401, f.request("GET", path, "", owner).Code)
}
