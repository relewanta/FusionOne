package service

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

func bypassTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if dsn == "" {
		t.Skip("INTEGRATION_DATABASE_URL not set")
	}
	base, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	// Packages apply migrations concurrently. Keep the shared extension in public,
	// outside the temporary schemas that individual tests drop.
	func() {
		connection, err := base.Conn(context.Background())
		require.NoError(t, err)
		defer connection.Close()
		_, err = connection.ExecContext(context.Background(), "SELECT pg_advisory_lock(922022001)")
		require.NoError(t, err)
		defer connection.ExecContext(context.Background(), "SELECT pg_advisory_unlock(922022001)")
		_, err = connection.ExecContext(context.Background(), "CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA public")
		require.NoError(t, err)
	}()
	schema := "bypass_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = base.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = base.Exec("DROP SCHEMA " + schema + " CASCADE"); _ = base.Close() })
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	q := parsed.Query()
	q.Set("search_path", schema+",public")
	parsed.RawQuery = q.Encode()
	db, err := sql.Open("postgres", parsed.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(20)
	t.Cleanup(func() { _ = db.Close() })
	files, err := filepath.Glob("../db/migrations/*.sql")
	require.NoError(t, err)
	for _, file := range files {
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		_, err = db.Exec(string(data))
		require.NoError(t, err, file)
	}
	return db
}

type testBypassPanel struct {
	mu         sync.Mutex
	user       *BypassPanelUser
	state      BypassPanelState
	offline    bool
	creates    int
	updates    int
	failUpdate bool
	inbounds   map[uuid.UUID][]uuid.UUID
}

func (p *testBypassPanel) User(context.Context, string) (*BypassPanelUser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline {
		return nil, errors.New("simulated panel outage")
	}
	if p.user == nil {
		return nil, sql.ErrNoRows
	}
	u := *p.user
	return &u, nil
}
func (p *testBypassPanel) Create(_ context.Context, s BypassPanelState) (*BypassPanelUser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.creates++
	p.state = s
	p.user = &BypassPanelUser{ID: 42, ShortUUID: s.ShortUUID}
	p.applyState(s)
	u := *p.user
	return &u, nil
}
func (p *testBypassPanel) Update(_ context.Context, _ int, s BypassPanelState) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline || p.failUpdate {
		return errors.New("simulated panel outage")
	}
	p.state = s
	p.updates++
	p.applyState(s)
	return nil
}
func (p *testBypassPanel) applyState(s BypassPanelState) {
	p.user.Status = "DISABLED"
	if s.Active {
		p.user.Status = "ACTIVE"
	}
	p.user.LimitBytes = s.LimitBytes
	p.user.ExpireAt = s.ExpireAt
	p.user.Devices = s.Devices
	p.user.SquadIDs = append([]uuid.UUID{}, s.SquadIDs...)
	p.user.TrafficLimitStrategy = "NO_RESET"
}
func (p *testBypassPanel) SquadInbounds(_ context.Context, id uuid.UUID) ([]uuid.UUID, error) {
	return p.inbounds[id], nil
}

type bypassTestProvider struct {
	tx     string
	amount float64
}

func (p *bypassTestProvider) ID() string { return "test" }
func (p *bypassTestProvider) CreateInvoice(_ context.Context, r payment.InvoiceRequest) (payment.InvoiceResponse, error) {
	p.amount = r.Amount
	return payment.InvoiceResponse{TransactionID: p.tx, PayURL: "https://payments.example.test/invoice"}, nil
}
func (p *bypassTestProvider) CheckPayment(context.Context, string) (payment.Status, float64, error) {
	return payment.StatusPaid, p.amount, nil
}
func (p *bypassTestProvider) ValidateWebhook(*http.Request) bool { return true }

func TestPostgresBypassPurchaseRetryQuotaAndLifetimeAccounting(t *testing.T) {
	db := bypassTestDB(t)
	ctx := context.Background()
	repo := repository.New(db)
	direct, paid := uuid.New(), uuid.New()
	mainInbound, paidInbound := uuid.New(), uuid.New()
	panel := &testBypassPanel{inbounds: map[uuid.UUID][]uuid.UUID{direct: {mainInbound}, paid: {paidInbound}}}
	svc := NewBypassService(repo, panel)
	tariffID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	_, err := db.Exec("INSERT INTO tariff_squads(tariff_id,squad_id) VALUES($1,$2)", tariffID, direct)
	require.NoError(t, err)
	id := uuid.New()
	expiry := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	_, err = db.Exec("INSERT INTO users(id,expire_at,devices_count,tariff_id,is_active) VALUES($1,$2,3,$3,TRUE)", id, expiry, tariffID)
	require.NoError(t, err)
	provider := &bypassTestProvider{tx: uuid.NewString()}
	manager := payment.NewManager()
	manager.Register(provider)
	manager.SetDefault(provider.ID())
	packID := uuid.MustParse("10000000-0000-4000-8000-000000000010")
	_, err = svc.CreateInvoice(ctx, manager, id, packID)
	require.ErrorIs(t, err, ErrBypassUnavailable)
	panel.inbounds[paid] = []uuid.UUID{mainInbound}
	require.ErrorContains(t, svc.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{paid}}), "общий inbound")
	panel.inbounds[paid] = []uuid.UUID{paidInbound}
	require.NoError(t, svc.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{paid}}))
	result, err := svc.CreateInvoice(ctx, manager, id, packID)
	require.NoError(t, err)
	require.Equal(t, 10.0, result.FinalPrice)
	require.Error(t, svc.Fulfill(ctx, provider.tx, id)) // pending cannot grant traffic
	_, err = db.Exec("UPDATE bypass_packages SET traffic_bytes=50000000000,price=50 WHERE id=$1", packID)
	require.NoError(t, err)
	_, err = repo.Payment.MarkPaid(ctx, provider.tx)
	require.NoError(t, err)
	panel.offline = true
	require.Error(t, svc.Fulfill(ctx, provider.tx, id))
	a, err := repo.Bypass.Account(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, int64(10000000000), a.PurchasedBytes)
	invoice, err := repo.Payment.GetByTransactionID(ctx, provider.tx)
	require.NoError(t, err)
	require.Equal(t, "provisioning", invoice.Status)
	panel.offline = false
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- svc.Fulfill(ctx, provider.tx, id) }()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	require.Equal(t, 1, panel.creates)
	require.Equal(t, int64(10000000000), panel.state.LimitBytes)
	require.True(t, panel.state.Active)
	require.Equal(t, []uuid.UUID{paid}, panel.state.SquadIDs)
	require.Error(t, svc.Fulfill(ctx, provider.tx, uuid.New())) // ownership is checked even after fulfillment
	// Separate paid invoices must also add once, with the final absolute quota winning.
	errs = make(chan error, 2)
	for _, bytes := range []int64{50000000000, 100000000000} {
		tx := uuid.NewString()
		require.NoError(t, repo.Bypass.CreateInvoice(ctx, tx, id, repository.BypassPackage{ID: packID, Price: 50, TrafficBytes: bytes}, "test"))
		_, err = repo.Payment.MarkPaid(ctx, tx)
		require.NoError(t, err)
		wg.Add(1)
		go func(tx string) { defer wg.Done(); errs <- svc.Fulfill(ctx, tx, id) }(tx)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	require.Equal(t, int64(160000000000), panel.state.LimitBytes)
	panel.user.UsedBytes = 7000000000
	panel.user.LifetimeBytes = 7000000000
	require.NoError(t, svc.Sync(ctx, id))
	v, err := svc.View(ctx, id)
	require.NoError(t, err)
	require.Equal(t, int64(153000000000), v.RemainingBytes)
	panel.user.UsedBytes = 0
	require.NoError(t, svc.Sync(ctx, id))
	require.Equal(t, int64(153000000000), panel.state.LimitBytes) // period reset does not replenish balance
	panel.user.LifetimeBytes = 6000000000
	require.Error(t, svc.Sync(ctx, id))
	require.False(t, panel.state.Active) // lifetime rollback fails closed
	panel.user.UsedBytes = 153000000000
	panel.user.LifetimeBytes = 160000000000
	require.NoError(t, svc.Sync(ctx, id))
	require.False(t, panel.state.Active)
	v, err = svc.View(ctx, id)
	require.NoError(t, err)
	require.Zero(t, v.RemainingBytes)
	// Renewal/device changes use the base subscription's desired values.
	expiry = expiry.Add(30 * 24 * time.Hour)
	_, err = db.Exec("UPDATE users SET expire_at=$2,devices_count=5 WHERE id=$1", id, expiry)
	require.NoError(t, err)
	require.NoError(t, svc.Sync(ctx, id))
	require.Equal(t, 5, panel.state.Devices)
	require.True(t, expiry.Equal(panel.state.ExpireAt))
	panel.user = nil
	require.ErrorContains(t, svc.Sync(ctx, id), "удалён")
	require.Equal(t, 1, panel.creates)
	var grants int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM bypass_grants WHERE user_id=$1", id).Scan(&grants))
	require.Equal(t, 3, grants)
}

func TestPostgresCombinedSubscriptionPreservesBothKeysAndDeviceHeaders(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	keyDirect, keyBypass := uuid.NewString(), uuid.NewString()
	var mu sync.Mutex
	requests := map[string]string{}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path] = r.Header.Get("X-Hwid")
		mu.Unlock()
		key := keyDirect
		if r.URL.Path == "/sub/bypassshort" {
			key = keyBypass
		}
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte("vless://" + key + "@node.example.test:443?security=reality#server\n"))))
	}))
	defer upstream.Close()
	expiry := time.Now().Add(time.Hour)
	_, err := db.Exec("INSERT INTO users(id,expire_at,is_active,subscription_url) VALUES($1,$2,TRUE,$3)", id, expiry, upstream.URL+"/sub/directshort")
	require.NoError(t, err)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}))
	require.NoError(t, repo.Bypass.EnsureAccount(ctx, id, "bypassshort"))
	_, err = db.Exec("UPDATE bypass_accounts SET purchased_bytes=10000000000,provisioned=TRUE WHERE user_id=$1", id)
	require.NoError(t, err)
	cfg := &config.Config{UserDomain: "https://account.example.test", SubBaseURL: upstream.URL + "/sub"}
	s := NewUnifiedSubscriptionService(repo, cfg)
	s.client = upstream.Client()
	u, err := repo.User.GetByID(ctx, id)
	require.NoError(t, err)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: false}))
	unchanged, err := s.ProfileURL(ctx, u)
	require.NoError(t, err)
	require.Equal(t, u.SubscriptionURL, unchanged)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}))

	link, err := s.URL(ctx, id)
	require.NoError(t, err)
	again, err := s.URL(ctx, id)
	require.NoError(t, err)
	require.Equal(t, link, again)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: false}))
	stable, err := s.ProfileURL(ctx, u)
	require.NoError(t, err)
	require.Equal(t, link, stable)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true, SquadIDs: []uuid.UUID{uuid.New()}}))

	token := link[strings.LastIndex(link, "/")+1:]
	headers := http.Header{"X-Hwid": []string{"same-device"}}
	body, _, err := s.Content(ctx, token, headers)
	require.NoError(t, err)
	decoded, err := base64.StdEncoding.DecodeString(string(body))
	require.NoError(t, err)
	require.Contains(t, string(decoded), keyDirect)
	require.Contains(t, string(decoded), keyBypass)
	require.Equal(t, "same-device", requests["/sub/directshort"])
	require.Equal(t, "same-device", requests["/sub/bypassshort"])
	// Exhausting the bypass package retains the direct configuration at the same URL.
	_, err = db.Exec("UPDATE bypass_accounts SET used_bytes=purchased_bytes WHERE user_id=$1", id)
	require.NoError(t, err)
	body, _, err = s.Content(ctx, token, headers)
	require.NoError(t, err)
	decoded, err = base64.StdEncoding.DecodeString(string(body))
	require.NoError(t, err)
	require.Contains(t, string(decoded), keyDirect)
	require.NotContains(t, string(decoded), keyBypass)
	_, err = db.Exec("UPDATE users SET expire_at=NOW()-INTERVAL '1 hour' WHERE id=$1", id)
	require.NoError(t, err)
	_, _, err = s.Content(ctx, token, headers)
	require.ErrorIs(t, err, ErrSubscriptionNotFound)
	_, err = s.fetch(ctx, "https://untrusted.example.test/sub/key", headers)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
}

func TestPostgresCombinedSubscriptionNegotiatesJSONAndKeepsDirectAfterExhaustion(t *testing.T) {
	db := bypassTestDB(t)
	repo := repository.New(db)
	ctx := context.Background()
	id := uuid.New()
	directKey, bypassKey := uuid.NewString(), uuid.NewString()
	var mu sync.Mutex
	requests := map[string]http.Header{}
	mismatch, unavailable := false, false
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests[r.URL.Path] = r.Header.Clone()
		different, offline := mismatch, unavailable
		mu.Unlock()
		bypass := r.URL.Path == "/sub/bypassjson"
		key, name := directKey, "Обычный"
		if bypass {
			key, name = bypassKey, "Обход"
		}
		if bypass && offline {
			w.WriteHeader(503)
			_, _ = w.Write([]byte("private upstream details"))
			return
		}
		w.Header().Set("Profile-Title", "base64:example-title")
		w.Header().Set("Profile-Update-Interval", "1")
		w.Header().Set("Set-Cookie", "private=secret")
		w.Header().Set("Routing", "panel-routing")
		if r.Header.Get("Accept") == "application/json" && !(bypass && different) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(append([]byte("["), append(xraySubscriptionFixture(name, key), ']')...))
			return
		}
		link := "vless://" + key + "@node.example.test:443#" + name + "\n"
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(link))))
	}))
	defer upstream.Close()
	expiry := time.Now().Add(time.Hour)
	_, err := db.Exec("INSERT INTO users(id,expire_at,is_active,subscription_url) VALUES($1,$2,TRUE,$3)", id, expiry, upstream.URL+"/sub/mainjson")
	require.NoError(t, err)
	require.NoError(t, repo.Bypass.SaveConfig(ctx, repository.BypassConfig{Enabled: true}))
	require.NoError(t, repo.Bypass.EnsureAccount(ctx, id, "bypassjson"))
	_, err = db.Exec("UPDATE bypass_accounts SET purchased_bytes=10000000000,provisioned=TRUE WHERE user_id=$1", id)
	require.NoError(t, err)
	svc := NewUnifiedSubscriptionService(repo, &config.Config{UserDomain: "https://account.example.test", SubBaseURL: upstream.URL + "/sub"})
	svc.client = upstream.Client()
	link, err := svc.URL(ctx, id)
	require.NoError(t, err)
	token := link[strings.LastIndex(link, "/")+1:]
	for _, agent := range []string{"Happ/3.4.0", "Incy/1.2.0", "v2rayTun/2.0.0"} {
		response, err := svc.Response(ctx, token, http.Header{"User-Agent": {agent}, "Accept": {"application/json"}, "X-Hwid": {"same-device"}})
		require.NoError(t, err)
		require.Equal(t, "application/json; charset=utf-8", response.ContentType)
		var profiles []json.RawMessage
		require.NoError(t, json.Unmarshal(response.Body, &profiles))
		require.Len(t, profiles, 2)
		require.Contains(t, string(profiles[0]), directKey)
		require.Contains(t, string(profiles[1]), bypassKey)
		require.Equal(t, "panel-routing", response.Headers.Get("Routing"))
		require.Empty(t, response.Headers.Get("Set-Cookie"))
		mu.Lock()
		require.Equal(t, agent, requests["/sub/mainjson"].Get("User-Agent"))
		require.Equal(t, agent, requests["/sub/bypassjson"].Get("User-Agent"))
		require.Equal(t, "same-device", requests["/sub/bypassjson"].Get("X-Hwid"))
		mu.Unlock()
	}
	response, err := svc.Response(ctx, token, http.Header{"User-Agent": {"v2rayNG/1.9"}})
	require.NoError(t, err)
	decoded, err := base64.StdEncoding.DecodeString(string(response.Body))
	require.NoError(t, err)
	require.Contains(t, string(decoded), directKey)
	require.Contains(t, string(decoded), bypassKey)
	mu.Lock()
	mismatch = true
	mu.Unlock()
	_, err = svc.Response(ctx, token, http.Header{"User-Agent": {"Happ/3.4.0"}, "Accept": {"application/json"}})
	require.ErrorIs(t, err, ErrSubscriptionUnavailable, "a mismatched source must not silently degrade to share links")
	mu.Lock()
	mismatch = false
	unavailable = true
	mu.Unlock()
	_, err = svc.Response(ctx, token, http.Header{"User-Agent": {"Happ/3.4.0"}, "Accept": {"application/json"}})
	require.ErrorIs(t, err, ErrSubscriptionUnavailable, "an outage must not silently remove paid profiles")
	mu.Lock()
	unavailable = false
	mu.Unlock()
	_, err = db.Exec("UPDATE bypass_accounts SET used_bytes=purchased_bytes WHERE user_id=$1", id)
	require.NoError(t, err)
	response, err = svc.Response(ctx, token, http.Header{"User-Agent": {"Happ/3.4.0"}, "Accept": {"application/json"}})
	require.NoError(t, err)
	require.Equal(t, "application/json; charset=utf-8", response.ContentType)
	var profiles []json.RawMessage
	require.NoError(t, json.Unmarshal(response.Body, &profiles))
	require.Len(t, profiles, 1)
	require.Contains(t, string(profiles[0]), directKey)
	require.NotContains(t, string(response.Body), bypassKey)
}
