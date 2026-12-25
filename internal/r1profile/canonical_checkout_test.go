package r1profile

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/contracts/integration"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
)

// In-memory contract fixture only; no runtime adapter or external proof.
type canonicalVaultFixture struct {
	mu      sync.Mutex
	objects map[string][]byte
	outage  bool
}

func (f *canonicalVaultFixture) Facts(context.Context) (recovery.StoreFacts, error) {
	return recovery.StoreFacts{Private: true, WriteOnce: true, OffNode: true, DataPolicyRef: "owned-lab-no-external-proof", EvidenceRef: "SIMULATED-NOT-PROOF"}, nil
}
func (f *canonicalVaultFixture) Head(ctx context.Context, b recovery.Binding) (recovery.Stored, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outage {
		return recovery.Stored{}, recovery.ErrUnconfirmed
	}
	raw, ok := f.objects[fmt.Sprint(b)]
	if !ok {
		return recovery.Stored{}, os.ErrNotExist
	}
	e, err := recovery.DecodeEnvelope(raw)
	if err != nil {
		return recovery.Stored{}, err
	}
	return recovery.Stored{Binding: b, KeyID: e.KeyID(), LogicalHash: e.LogicalHash(), CipherHash: e.CipherHash()}, nil
}
func (f *canonicalVaultFixture) PutIfAbsent(ctx context.Context, e recovery.Envelope) (recovery.Stored, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outage {
		return recovery.Stored{}, recovery.ErrUnconfirmed
	}
	key := fmt.Sprint(e.Binding())
	created := false
	if raw, ok := f.objects[key]; ok {
		old, err := recovery.DecodeEnvelope(raw)
		if err != nil || old.KeyID() != e.KeyID() || old.LogicalHash() != e.LogicalHash() {
			return recovery.Stored{}, recovery.ErrConflict
		}
		e = old
	} else {
		f.objects[key] = e.Bytes()
		created = true
	}
	return recovery.Stored{Binding: e.Binding(), KeyID: e.KeyID(), LogicalHash: e.LogicalHash(), CipherHash: e.CipherHash(), Created: created}, nil
}

type canonicalRecoveryFixture struct{ guardValue *recovery.Guard }

func (c *canonicalRecoveryFixture) guard(now func() time.Time) (*recovery.Guard, error) {
	if c == nil || c.guardValue == nil || now == nil {
		return nil, ErrStartup
	}
	return c.guardValue, nil
}
func newCanonicalVault(t *testing.T) (*canonicalRecoveryFixture, *canonicalVaultFixture, *rsa.PrivateKey) {
	t.Helper()
	fixture := &canonicalVaultFixture{objects: map[string][]byte{}}
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	require.NoError(t, err)
	sealer, err := recovery.NewSealer(&key.PublicKey, bytes.Repeat([]byte{17}, 32))
	require.NoError(t, err)
	guard, err := recovery.NewGuard(sealer, fixture, "owned-lab-no-external-proof")
	require.NoError(t, err)
	return &canonicalRecoveryFixture{guard}, fixture, key
}
func localCheckoutFixture(endpoint string) *LocalCheckoutConfig {
	return &LocalCheckoutConfig{Endpoint: endpoint, ReturnOrigin: "https://my.example.test", PayloadKeyID: "fixture", PayloadKeys: map[string][]byte{"fixture": bytes.Repeat([]byte{29}, 32)}, Secret: strings.Repeat("s", 40), Timeout: "1s", Capabilities: integration.MerchantCapabilities{Provider: "platega", Merchant: payment.LocalSimulatorMerchant, Currency: "RUB", MinimumMinor: integration.IntCapability{Known: true, Value: 1}, MaximumMinor: integration.IntCapability{Known: true, Value: 1000000}, ReferenceMaxBytes: integration.IntCapability{Known: true, Value: 2048}, RegistryRecovery: true, Scope: "synthetic"}}
}
func TestCanonicalCheckoutConfigurationRejectsLiveAndUnknownVault(t *testing.T) {
	c := localCheckoutFixture("https://api.payplatform.cc")
	_, err := c.provider()
	require.Error(t, err)
	c = localCheckoutFixture("http://127.0.0.1:1")
	c.Capabilities.Scope = "live"
	_, err = c.provider()
	require.Error(t, err)
	for _, raw := range []string{`null`, `{"endpoint":"http://127.0.0.1"}`, `{"endpoint":"https://127.0.0.1","secret":"not-allowed"}`} {
		var c canonicalRecoveryFixture
		e := decodeRuntimeJSON(raw, &c)
		if e == nil {
			_, e = c.guard(time.Now)
		}
		require.Error(t, e)
	}
}

func TestCanonicalCheckoutSyntheticReturnOriginMustBeValidHTTPSOrigin(t *testing.T) {
	c := localCheckoutFixture("http://127.0.0.1:1")
	c.ReturnOrigin = "https://my.kalitka.stream:8443"
	p, err := c.provider()
	require.NoError(t, err)
	require.NotNil(t, p)
	c.ReturnOrigin = "https://my.kalitka.stream:8444"
	_, err = c.provider()
	require.NoError(t, err, "provider config binds redirects to its own exact return origin")
	c.ReturnOrigin = "https://user@my.kalitka.stream:8443"
	_, err = c.provider()
	require.Error(t, err)
	for _, origin := range []string{"http://my.kalitka.stream:8443", "https://my.kalitka.stream/path", "https://my.kalitka.stream:0"} {
		c.ReturnOrigin = origin
		_, err = c.provider()
		require.Error(t, err, "invalid staging origin accepted: %s", origin)
	}
}

func TestCanonicalLiveReadOnlyConfigurationNeverCreates(t *testing.T) {
	c := localCheckoutFixture("https://api.payplatform.cc")
	c.LiveReadOnly = true
	c.Capabilities.Scope = "live_read_only"
	cfg := &config.Config{PlategaMID: payment.LocalSimulatorMerchant, PlategaSecret: strings.Repeat("s", 40)}
	p, err := c.readOnlyProvider(cfg)
	require.NoError(t, err)
	_, err = p.Create(t.Context(), payment.ExactContext{}, func(string, string, time.Time) error { t.Fatal("live read-only must not create"); return nil })
	require.ErrorIs(t, err, payment.ErrLiveFinancialDisabled)
	_, err = c.provider()
	require.Error(t, err)
	c.Capabilities.Merchant = "90000000-0000-4000-8000-000000000002"
	_, err = c.readOnlyProvider(cfg)
	require.Error(t, err)
	c.Capabilities.Merchant = cfg.PlategaMID
	c.Endpoint = "https://example.com"
	_, err = c.readOnlyProvider(cfg)
	require.Error(t, err)
}

// startCanonicalProcess starts the freshly built actual entrypoint, never a
// fixture replacement router. It remains inside the test runner's hard cgroup.
type canonicalRequest func(string, string, string, *http.Cookie) (int, []byte, []*http.Cookie)
type canonicalProcessFixture struct {
	Request           canonicalRequest
	Start, Stop, Kill func()
}

// Seed operator settings in the isolated database for process integration tests.
func seedBusinessProcessSettings(t *testing.T, f *canonicalAuthFixture, extra []string) []string {
	t.Helper()
	var result []string
	for _, entry := range extra {
		if !strings.HasPrefix(entry, "R1_BUSINESS_POLICY=") {
			result = append(result, entry)
			continue
		}
		c, err := parseBusinessConfig(strings.TrimPrefix(entry, "R1_BUSINESS_POLICY="))
		require.NoError(t, err)
		if c == nil {
			continue
		}
		if c.Checkout != nil {
			keys, err := json.Marshal(c.Checkout.PayloadKeys)
			require.NoError(t, err)
			result = append(result, "R1_PLATEGA_PAYLOAD_KEYS="+string(keys))
			c.Checkout.PayloadKeys = nil
		}
		business, err := json.Marshal(businessSettings{Publication: c.Publication, ApprovedLegal: c.ApprovedLegal, Checkout: c.Checkout, StockCredentialReissue: c.StockCredentialReissue})
		require.NoError(t, err)
		quotes, err := json.Marshal(quoteSettings{TTL: c.QuoteTTL, DataPolicyRef: c.DataPolicyRef, Limits: c.Limits})
		require.NoError(t, err)
		_, err = f.f.DB.Exec(`INSERT INTO settings (key,value) VALUES ($1,$2),($3,$4) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, businessSettingsKey, string(business), quoteSettingsKey, string(quotes))
		require.NoError(t, err)
	}
	return result
}

func startCanonicalProcess(t *testing.T, f *canonicalAuthFixture, extra []string) canonicalRequest {
	return startManagedCanonicalProcess(t, f, extra).Request
}
func startManagedCanonicalProcess(t *testing.T, f *canonicalAuthFixture, extra []string) *canonicalProcessFixture {
	t.Helper()
	keys, _ := json.Marshal(map[string]string{"k1": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("k"), 32))})
	env := []string{"PATH=/usr/bin:/bin", "TMPDIR=/tmp", "GOTMPDIR=/tmp", "GOMAXPROCS=1", "GOMEMLIMIT=96MiB", "DATABASE_URL=" + f.cfg.DatabaseURL, "PORT=8084", "R1_AUTH_REDIS_ADDR=redis:6379", "R1_VERIFIED_CLOCK_SKEW=0s", "JWT_ADMIN_SECRET=" + f.auth.Config.JWTAdminSecret, "JWT_USER_SECRET=" + f.auth.Config.JWTUserSecret, "MFA_ACTIVE_KEY_ID=k1", "MFA_ENCRYPTION_KEYS=" + string(keys), "BOT_TOKEN=" + f.auth.Config.BotToken, "TELEGRAM_EXCHANGE_TTL_SECONDS=120", "TELEGRAM_SESSION_TTL_SECONDS=600"}
	env = append(env, seedBusinessProcessSettings(t, f, extra)...)
	client := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{Proxy: nil}}
	t.Cleanup(client.CloseIdleConnections)
	var cmd *exec.Cmd
	var done chan error
	running := false
	terminate := func(signal os.Signal, graceful bool) {
		if !running {
			return
		}
		running = false
		require.NoError(t, cmd.Process.Signal(signal))
		select {
		case err := <-done:
			if graceful {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		case <-time.After(20 * time.Second):
			cmd.Process.Kill()
			<-done
			t.Error("main did not drain")
		}
	}
	proc := &canonicalProcessFixture{}
	proc.Stop = func() { terminate(syscall.SIGTERM, true) }
	proc.Kill = func() { terminate(syscall.SIGKILL, false) }
	t.Cleanup(proc.Stop)
	proc.Start = func() {
		require.False(t, running)
		cmd = exec.Command("/p219-main")
		cmd.Env = env
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		require.NoError(t, cmd.Start())
		running = true
		done = make(chan error, 1)
		go func(c *exec.Cmd, ch chan error) { ch <- c.Wait() }(cmd, done)
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			res, e := client.Get("http://127.0.0.1:8084/livez")
			if e == nil {
				res.Body.Close()
				if res.StatusCode == 200 {
					return
				}
			}
			select {
			case <-deadline.C:
				t.Fatal("main unavailable")
			case err := <-done:
				running = false
				t.Fatalf("main exited: %v", err)
			case <-tick.C:
			}
		}
	}
	proc.Request = func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		req, e := http.NewRequest(method, "http://127.0.0.1:8084"+path, strings.NewReader(body))
		require.NoError(t, e)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		if strings.HasSuffix(path, "/pay") {
			req.Header.Set("If-Match", body)
			req.Body = http.NoBody
			req.ContentLength = 0
		}
		res, e := client.Do(req)
		require.NoError(t, e)
		defer res.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(res.Body, 65536))
		require.NoError(t, e)
		return res.StatusCode, raw, res.Cookies()
	}
	proc.Start()
	return proc
}

// Snapshot runtime keeps local durable checkout/session state; no external custody.
func TestCanonicalCheckoutMainSQLSnapshotPayAndDurableLogout(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	var creates atomic.Int64
	handler := sim.Handler()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/transaction/process" {
			creates.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer provider.Close()
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture(provider.URL)
	keys, err := json.Marshal(business.Checkout.PayloadKeys)
	require.NoError(t, err)
	business.Checkout.PayloadKeys = nil
	operatorSettings, err := json.Marshal(businessSettings{Checkout: business.Checkout})
	require.NoError(t, err)
	quotes, err := json.Marshal(quoteSettings{TTL: business.QuoteTTL, DataPolicyRef: business.DataPolicyRef, Limits: business.Limits})
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO settings (key, value) VALUES ($1, $2), ($3, $4)`,
		businessSettingsKey, string(operatorSettings), quoteSettingsKey, string(quotes))
	require.NoError(t, err)
	process := startManagedCanonicalProcess(t, f, []string{
		"R1_PLATEGA_PAYLOAD_KEYS=" + string(keys),
		"R1_PLATEGA_SIMULATOR_SECRET=" + business.Checkout.Secret,
	})
	request := process.Request
	assertion := signedCanonicalAssertion(f.auth.Config.BotToken, 78901, time.Now().Add(-time.Second))
	login, _ := json.Marshal(map[string]string{"initData": assertion})
	status, raw, cookies := request("POST", "/api/auth/telegram/miniapp", string(login), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	var owner string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=78901`).Scan(&owner))
	acceptPurchaseLegal(t, f, offer, time.Now(), request, cookie)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	status, raw, _ = request("POST", "/api/user/orders/quote", string(selection), cookie)
	require.Equal(t, 201, status, string(raw))
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &quote))
	for range 2 {
		status, raw, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
		require.Equal(t, 200, status, string(raw))
	}
	process.Kill()
	process.Start()
	status, raw, _ = request("POST", "/api/user/orders/"+quote.ID+"/pay", quote.Purchased.SnapshotHash, cookie)
	require.Equal(t, 200, status, string(raw))
	require.EqualValues(t, 1, creates.Load(), "restart/replay never creates another charge")
	var attempts int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM payment_attempts WHERE order_id=$1`, quote.ID).Scan(&attempts))
	require.Equal(t, 1, attempts)
	status, raw, _ = request("POST", "/api/auth/logout", "{}", cookie)
	require.Equal(t, 200, status, string(raw))
	status, _, _ = request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 401, status)
	adminHash, err := bcrypt.GenerateFromPassword([]byte("fixture-snapshot-pass"), bcrypt.MinCost)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO admin_users(login,password_hash,role) VALUES('snapshot-owner',$1,'admin')`, string(adminHash))
	require.NoError(t, err)
	status, raw, adminCookies := request("POST", "/api/admin/login", `{"login":"snapshot-owner","password":"fixture-snapshot-pass"}`, nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, adminCookies, 1)
	status, raw, _ = request("POST", "/api/admin/logout", "{}", adminCookies[0])
	require.Equal(t, 200, status, string(raw))
	for _, token := range []*http.Cookie{cookie, adminCookies[0]} {
		var tombstone bool
		require.NoError(t, f.f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM revoked_sessions WHERE token_hash=$1)`, repository.SessionTokenDigest(token.Value)).Scan(&tombstone))
		require.True(t, tombstone)
	}
	process.Kill()
	process.Start()
	status, _, _ = request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 401, status, "revocation survives actual-main restart")
	status, _, _ = request("GET", "/api/admin/me", "", adminCookies[0])
	require.Equal(t, 401, status, "admin revocation survives actual-main restart")
	login, _ = json.Marshal(map[string]string{"initData": signedCanonicalAssertion(f.auth.Config.BotToken, 78902, time.Now().Add(-time.Second))})
	status, raw, cookies = request("POST", "/api/auth/telegram/miniapp", string(login), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	status, raw, _ = request("POST", "/api/auth/logout", "{}", cookies[0])
	require.Equal(t, 200, status, string(raw))
	var held bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.False(t, held, "ordinary local logout does not need an external journal")
}

func TestCanonicalLiveCheckoutRequiresMerchantBinding(t *testing.T) {
	c := localCheckoutFixture("https://api.payplatform.cc")
	c.Live = true
	c.Capabilities.Scope = "live_t004_t072"
	c.Capabilities.MinimumMinor.Value = 100
	c.Capabilities.MaximumMinor.Value = 100000000
	c.Capabilities.ManualReviewMissingID = true
	cfg := &config.Config{PlategaMID: c.Capabilities.Merchant, PlategaSecret: strings.Repeat("s", 40)}
	_, err := c.liveProvider(cfg, func(context.Context, string) (string, error) { return "buyer@example.test", nil })
	require.NoError(t, err)
	c.Capabilities.RegistryRecovery = false
	_, err = c.liveProvider(cfg, func(context.Context, string) (string, error) { return "buyer@example.test", nil })
	require.Error(t, err)
	c.Capabilities.RegistryRecovery = true
	cfg.PlategaMID = "90000000-0000-4000-8000-000000000002"
	_, err = c.liveProvider(cfg, func(context.Context, string) (string, error) { return "buyer@example.test", nil })
	require.Error(t, err)
}

func TestPlategaCustomerIdentitySupportsTelegramWithoutInventingEmail(t *testing.T) {
	email, err := plategaCustomerEmail(v1candidate.Identity{
		Email:      sql.NullString{String: "buyer@example.test", Valid: true},
		TelegramID: sql.NullInt64{Int64: 1765977414, Valid: true},
	})
	require.NoError(t, err)
	require.Equal(t, "buyer@example.test", email, "verified email is preferred")

	email, err = plategaCustomerEmail(v1candidate.Identity{
		TelegramID: sql.NullInt64{Int64: 1765977414, Valid: true},
	})
	require.NoError(t, err)
	require.Equal(t, "1765977414@telegram.org", email, "Platega's documented Telegram identity is stable")

	_, err = plategaCustomerEmail(v1candidate.Identity{})
	require.ErrorIs(t, err, payment.ErrCustomerEmailRequired)
}
