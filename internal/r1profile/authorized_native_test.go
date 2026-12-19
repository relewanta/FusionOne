package r1profile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"remnawave-fusion/internal/payment"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/nativepanel"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

// An override is limited to the internally isolated, owner-created vendor lab.
func authorizedPanelBase() string {
	if value := os.Getenv("FUSION_OWNED_TEST_PANEL_ORIGIN"); value != "" {
		return value
	}
	return "https://dash.kalitka.stream"
}

type ownedNativeScope struct{ Name, Marker string }

// quotaDropAudit observes only the request shape needed to diagnose a real
// quota-triggered Panel/Node drop. It never retains account IDs, tokens or URLs.
type quotaDropAudit struct {
	base                                    http.RoundTripper
	mu                                      sync.Mutex
	expectedUser                            int
	expectedNode                            string
	calls, exactUsers, exactNodes, accepted int
}

func (a *quotaDropAudit) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != http.MethodPost || request.URL.Path != "/api/connections/drop" {
		return a.base.RoundTrip(request)
	}
	var raw []byte
	var readErr error
	if request.Body != nil {
		raw, readErr = io.ReadAll(io.LimitReader(request.Body, 64*1024))
		_ = request.Body.Close()
	}
	request.Body = io.NopCloser(bytes.NewReader(raw))
	var body struct {
		DropBy struct {
			By      string `json:"by"`
			UserIDs []int  `json:"userIds"`
		} `json:"dropBy"`
		TargetNodes struct {
			Target    string   `json:"target"`
			NodeUUIDs []string `json:"nodeUuids"`
		} `json:"targetNodes"`
	}
	parsed := readErr == nil && json.Unmarshal(raw, &body) == nil
	response, err := a.base.RoundTrip(request)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	if parsed && body.DropBy.By == "userIds" && len(body.DropBy.UserIDs) == 1 && body.DropBy.UserIDs[0] == a.expectedUser {
		a.exactUsers++
	}
	if parsed && body.TargetNodes.Target == "specificNodes" && len(body.TargetNodes.NodeUUIDs) > 0 {
		for _, node := range body.TargetNodes.NodeUUIDs {
			if node == a.expectedNode {
				a.exactNodes++
				break
			}
		}
	}
	if err == nil && response != nil && response.StatusCode == http.StatusAccepted {
		a.accepted++
	}
	return response, err
}

func (a *quotaDropAudit) expect(userID int, node string) {
	a.mu.Lock()
	a.expectedUser, a.expectedNode = userID, node
	a.mu.Unlock()
}

func (a *quotaDropAudit) result() (calls int, exactUser, exactNode, accepted bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls, a.calls > 0 && a.exactUsers == a.calls, a.calls > 0 && a.exactNodes == a.calls, a.calls > 0 && a.accepted == a.calls
}

func TestAuthorizedCanonicalNativeFlow(t *testing.T) {
	if os.Getenv("FUSION_AUTHORIZED_TEST_PANEL") != "1" {
		t.Skip("explicit owned native controller only")
	}
	if origin := os.Getenv("FUSION_OWNED_TEST_PANEL_ORIGIN"); origin != "" {
		require.Equal(t, "https://panel:3443", origin)
	}
	var in struct{ Token, DirectSquad, BypassSquad, BypassNodeUUID string }
	require.NoError(t, json.NewDecoder(io.LimitReader(os.Stdin, 16384)).Decode(&in))
	require.GreaterOrEqual(t, len(in.Token), 16)
	_, err := uuid.Parse(in.DirectSquad)
	require.NoError(t, err)
	_, err = uuid.Parse(in.BypassSquad)
	require.NoError(t, err)
	duration := 130 * time.Second
	refundCheck := os.Getenv("FUSION_AUTHORIZED_TEST_REFUND_COMPENSATION") == "1"
	cutoverCheck := os.Getenv("FUSION_T042_CUTOVER") == "1"
	if cutoverCheck {
		require.Equal(t, "https://panel:3443", authorizedPanelBase(), "credential cutover must use the isolated vendor lab")
		duration = 5 * time.Minute
	}
	exhaustionCheck := os.Getenv("FUSION_AUTHORIZED_TEST_QUOTA_EXHAUSTION") == "1" || refundCheck
	quotaCheck := os.Getenv("FUSION_AUTHORIZED_TEST_QUOTA") == "1" || exhaustionCheck
	fixtureAt := time.Now().UTC().Truncate(time.Millisecond)
	if quotaCheck {
		require.Equal(t, "https://panel:3443", authorizedPanelBase())
		duration = 10 * time.Minute
		if exhaustionCheck {
			duration = 25 * time.Minute
		} else {
			fixtureAt = fixtureAt.Add(-24*time.Hour + 100*time.Second)
		}
	}
	if os.Getenv("FUSION_T095_MOBILE") == "1" || os.Getenv("FUSION_T095_AUTOMATED") == "1" || os.Getenv("FUSION_AUTHORIZED_TEST_STREAM_STOP") == "1" || os.Getenv("FUSION_AUTHORIZED_TEST_STREAM_DROP") == "1" || os.Getenv("FUSION_AUTHORIZED_TEST_DRIFT") == "1" {
		duration = time.Hour
	}
	ctx, cancel := context.WithTimeout(t.Context(), duration)
	defer cancel()
	f := testutil.R1UnregisteredPaidAt(t, func(ctx context.Context, db *sql.DB) error {
		if err := v1candidate.InstallFresh(ctx, db); err != nil {
			return err
		}
		s, err := v1candidate.NewSalesStore(db, time.Now, nil)
		if err != nil {
			return err
		}
		_, err = s.BeginRestore(ctx)
		return err
	}, fixtureAt, in.DirectSquad, 3)
	c := canonicalRuntimeConfig(t, f)
	var epoch string
	require.NoError(t, f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	var scopes []ownedNativeScope
	command := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:initial:"+f.Owner+":"+epoch+":command")).String()
	for _, mode := range []string{"ordinary", "bypass"} {
		id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("r1:initial:"+f.Owner+":"+epoch+":"+mode)).String()
		s := v1candidate.CredentialProvisionScope{CommandID: command, OwnerID: f.Owner, RestoreEpoch: epoch, IdentityID: id, Mode: mode, Epoch: 1}
		raw, _ := json.Marshal(s)
		h := sha256.Sum256(raw)
		scopes = append(scopes, ownedNativeScope{Name: "rf_" + strings.ReplaceAll(id, "-", ""), Marker: "fusion-reissue-v1:" + hex.EncodeToString(h[:])})
	}
	checkpoint := os.Getenv("FUSION_NATIVE_E2E_CHECKPOINT")
	require.True(t, strings.HasPrefix(checkpoint, "/work/"))
	raw, _ := json.Marshal(scopes)
	require.NoError(t, os.WriteFile(checkpoint, raw, 0600))
	// The host controller also consumes this checkpoint if the process aborts.
	t.Cleanup(func() {
		if os.Getenv("FUSION_AUTHORIZED_TEST_KEEP_NATIVE_USERS") == "1" {
			return // owned controller performs core readback before destroying the isolated lab
		}
		for _, s := range scopes {
			if err := cleanupOwnedNative(in.Token, s); err != nil {
				t.Error("owned native cleanup requires attention")
			}
		}
	})
	bypassJSON, _ := json.Marshal([]uuid.UUID{uuid.MustParse(in.BypassSquad)})
	bypassSum := sha256.Sum256(bypassJSON)
	bypassHash := hex.EncodeToString(bypassSum[:])
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 second'`)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO inbound_guard_state VALUES(true,$1,clock_timestamp(),1)`, bypassHash)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO inbound_policy_checks VALUES($1,$2,'clear','owned-fixture-source','owned-flow',clock_timestamp(),clock_timestamp()+interval '10 minutes',1)`, f.PolicyHash, bypassHash)
	require.NoError(t, err)
	sm := state.New("redis:6379")
	defer sm.Client().Close()
	keys, err := auth.NewMFAKeyring("k1", map[string]string{"k1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	require.NoError(t, err)
	skew := time.Second
	c.Auth = &CanonicalAuthConfig{SnapshotRestore: true, Config: &config.Config{MFAKeys: keys, JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40), UserDomain: "https://my.example.test", AdminDomain: "https://admin.example.test"}, State: sm, VerifiedSkew: &skew, Now: time.Now}
	c.Business = businessFixturePolicy()
	c.Business.StockCredentialReissue = cutoverCheck
	if os.Getenv("FUSION_T095_MOBILE") == "1" || os.Getenv("FUSION_T095_AUTOMATED") == "1" {
		simulator, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
		require.NoError(t, err)
		psp := httptest.NewServer(simulator.Handler())
		defer psp.Close()
		c.Business.Checkout = localCheckoutFixture(psp.URL)
	}

	// Local verified paid source only; no provider transaction is performed.
	quotaBytes := int64(10_000_000_000)
	if exhaustionCheck {
		switch os.Getenv("FUSION_OWNED_TEST_QUOTA_BYTES") {
		case "", "500000000":
			quotaBytes = 500_000_000
		case "5000000":
			quotaBytes = 5_000_000
		case "50000000":
			quotaBytes = 50_000_000
		case "1000000000":
			quotaBytes = 1_000_000_000
		case "10000000000":
			quotaBytes = 10_000_000_000
		default:
			t.Fatal("owned quota fixture must be500MB,1GB or explicit10GB")
		}
	}
	pack := uuid.NewString()
	_, err = f.DB.Exec(`INSERT INTO bypass_packages(id,revision,bytes,price_minor,currency,rounding_policy,psp_minimum_minor,squad_uuids,sale_state) VALUES($1,1,$3,1000,'RUB','half_up',100,$2,'available')`, pack, string(bypassJSON), quotaBytes)
	require.NoError(t, err)
	drafts, err := v1candidate.NewDraftStore(ctx, f.DB, v1candidate.DraftPolicy{TTL: time.Minute, Limits: launchLimits(c.Business.Limits), DataPolicyRef: c.Business.DataPolicyRef}, time.Now)
	require.NoError(t, err)
	quote, err := drafts.BypassQuote(ctx, pack)
	require.NoError(t, err)
	draft, err := drafts.CreateBypass(ctx, v1candidate.BypassDraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, PackageID: pack, SelectionHash: quote.Hash(), Channel: "web"})
	require.NoError(t, err)
	seedCanonicalPaidJob(t, &canonicalAuthFixture{f: f, now: time.Now()}, orderdto.ReadView{Quote: orderdto.Quote{ID: draft.ID, AmountMinor: quote.Snapshot().AmountMinor}}, f.Owner)
	ledgerAllocator, err := v1candidate.NewPeriodAllocator(ctx, f.DB, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, nil, nil)
	require.NoError(t, err)
	ledger, err := v1candidate.NewQuotaStore(ctx, ledgerAllocator)
	require.NoError(t, err)
	_, err = ledger.GrantPaid(ctx, draft.ID, f.Owner)
	require.NoError(t, err)
	var dropAudit *quotaDropAudit
	var dropTransport http.RoundTripper
	if exhaustionCheck {
		dropAudit = &quotaDropAudit{base: nativepanel.MillisecondTransport{}}
		dropTransport = dropAudit
	}
	c.Native = &StockNativeConfig{BypassSquads: []uuid.UUID{uuid.MustParse(in.BypassSquad)}, PanelURL: authorizedPanelBase(), Token: in.Token, AcceptedRisk: v1candidate.StockObservationKind, FeedBaseURL: authorizedPanelBase() + "/api/sub", panelTransport: dropTransport}
	started, err := NewStartup(ctx, c)
	require.NoError(t, err)
	defer started.close()
	if os.Getenv("FUSION_AUTHORIZED_TEST_ADDON") == "1" {
		require.Equal(t, "https://panel:3443", authorizedPanelBase(), "addon check must use isolated vendor lab")
		for range 4 {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
		}
		var revision, anchor, base int64
		require.NoError(t, f.DB.QueryRow(`SELECT revision,anchor_version,base_devices+paid_devices FROM access_periods WHERE id=$1`, f.Period).Scan(&revision, &anchor, &base))
		addon, err := drafts.CreateAddon(ctx, v1candidate.AddonDraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, PeriodID: f.Period, Channel: "web", Quantity: 1, ExpectedPeriodRevision: revision, ExpectedAnchorVersion: anchor, ExpectedBaseLimit: base})
		require.NoError(t, err)
		seedCanonicalPaidJob(t, &canonicalAuthFixture{f: f, now: time.Now()}, orderdto.ReadView{Quote: orderdto.Quote{ID: addon.ID, AmountMinor: addon.Quote.Snapshot().AmountMinor}}, f.Owner)
		for range 2 {
			_, err = started.auth.allocator.ApplyAddon(ctx, addon.ID, f.Owner)
			require.NoError(t, err)
		}
		for range 4 {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
		}
		var applied int
		require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1 AND p.desired_generation=p.applied_generation AND (p.desired->'native'->>'devices')::bigint=4`, f.Owner).Scan(&applied))
		require.Equal(t, 2, applied, "both real stock targets must observe full cap4")
		var count int
		require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM device_extensions WHERE source_order=$1`, addon.ID).Scan(&count))
		require.Equal(t, 1, count)
		t.Log("isolated actual Panel: one addon and replay, two complete cap4 stock observations; no terminal/fencing or data-plane claim")
		return
	}
	p, err := started.auth.reader.ReadSessionPolicy(ctx)
	require.NoError(t, err)
	jwt, err := p.IssueUser(c.Auth.Config.JWTUserSecret, uuid.MustParse(f.Owner), "", time.Now(), 10*time.Minute)
	require.NoError(t, err)
	request := func(path, hwid string, cookie bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://my.example.test"+path, nil).WithContext(ctx)
		if cookie {
			r.AddCookie(&http.Cookie{Name: "user_token", Value: jwt})
		}
		if hwid != "" {
			r.Header.Set("X-Hwid", hwid)
			r.Header.Set("User-Agent", "v2rayNG/1.10.11")
		}
		w := httptest.NewRecorder()
		started.handler().ServeHTTP(w, r)
		return w
	}
	var link string
	for attempt := 0; attempt < 3; attempt++ {
		_ = started.scheduler.RunR1Once(ctx)
		w := request("/api/user/me", "", true)
		require.Equal(t, 200, w.Code)
		var body struct {
			User struct {
				URL string `json:"subscription_url"`
			}
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		link = body.User.URL
		if link != "" {
			break
		}
	}
	require.NotEmpty(t, link, "application must publish its own subscription after applied direct target")
	t.Log("actual application initial pair -> stock direct observation -> authenticated cabinet URL: PASS")
	u, err := url.Parse(link)
	require.NoError(t, err)
	code := 0
	for attempt := 0; attempt < 3; attempt++ {
		w := request(u.Path, "fusion-r1-device-0001", false)
		code = w.Code
		if code == 200 {
			require.NotEmpty(t, w.Body.Bytes())
			break
		}
		_ = started.scheduler.RunR1Once(ctx)
	}
	require.Equal(t, 200, code, "actual combined feed must be available, body/credentials omitted")
	t.Log("actual canonical token/HWID -> both stock subscription sources -> combined feed: PASS")
	var quotaReady bool
	for attempt := 0; attempt < 3; attempt++ {
		_ = started.scheduler.RunR1Once(ctx)
		require.NoError(t, f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id JOIN bypass_accounts a ON a.remote_identity=r.id WHERE r.user_id=$1 AND r.mode='bypass' AND p.desired_generation=p.applied_generation AND p.desired->'native'->>'enabled'='true' AND a.quota_generation=1 AND NOT a.generation_closed)`, f.Owner).Scan(&quotaReady))
		if quotaReady {
			break
		}
	}
	require.True(t, quotaReady, "actual stock counter baseline must open and apply the owned 10GB quota")
	t.Logf("actual stock NO_RESET baseline -> owned quota=%d bytes applied with shared cap: PASS (zero traffic, not consumption proof)", quotaBytes)
	if dropAudit != nil {
		var identity, remoteRef string
		var epoch int64
		require.NoError(t, f.DB.QueryRow(`SELECT id,epoch,remote_ref FROM remote_identities WHERE user_id=$1 AND mode='bypass' AND state='current'`, f.Owner).Scan(&identity, &epoch, &remoteRef))
		binding, bindingErr := nativepanel.ProvisionedBinding(entitlement.FeedIdentity{ID: identity, Mode: "bypass", Epoch: epoch, RemoteRef: remoteRef})
		require.NoError(t, bindingErr)
		dropAudit.expect(binding.ID, in.BypassNodeUUID)
	}
	if cutoverCheck {
		verifyOwnedCredentialCutover(t, ctx, f.DB, f.Owner, started, in.Token)
		return
	}

	if quotaCheck {
		if refundCheck {
			verifyOwnedRefundCompensation(t, ctx, f, started, drafts, pack, draft.ID, in.Token, scopes)
		} else if exhaustionCheck {
			verifyOwnedQuotaExhaustion(t, ctx, f, started, drafts, pack, in.Token, scopes, quotaBytes)
			calls, exactUser, exactNode, accepted := dropAudit.result()
			t.Logf("quota DropConnections audit: calls=%d exact_panel_user=%t target_node=%t accepted=%t", calls, exactUser, exactNode, accepted)
		} else if os.Getenv("FUSION_AUTHORIZED_TEST_QUOTA_RESET") == "1" {
			verifyOwnedQuotaReset(t, ctx, f, started, in.Token, scopes)
		} else {
			verifyOwnedQuotaCarry(t, ctx, f, started, drafts, ledger, draft.ID, in.Token, scopes)
		}
		return
	}

	if os.Getenv("FUSION_T095_MOBILE") == "1" || os.Getenv("FUSION_T095_AUTOMATED") == "1" {
		password := uuid.NewString()
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		require.NoError(t, err)
		_, err = f.DB.Exec(`INSERT INTO admin_users(login,password_hash,role) VALUES('t095-mobile-owner',$1,'admin')`, string(hash))
		require.NoError(t, err)
		ownerRequest := func(path string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", "https://admin.example.test"+path, bytes.NewReader(body)).WithContext(ctx)
			r.Header.Set("Content-Type", "application/json")
			if cookie != nil {
				r.AddCookie(cookie)
			}
			w := httptest.NewRecorder()
			started.handler().ServeHTTP(w, r)
			return w
		}
		loginBody, _ := json.Marshal(map[string]string{"login": "t095-mobile-owner", "password": password})
		login := ownerRequest("/api/admin/login", loginBody, nil)
		require.Equal(t, 200, login.Code)
		cookie := login.Result().Cookies()[0]
		setMode := func(scope, mode string) {
			var rev int64
			require.NoError(t, f.DB.QueryRow(`SELECT revision FROM sales_policy WHERE scope=$1`, scope).Scan(&rev))
			body, _ := json.Marshal(v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: "sales_change", Scope: scope, Mode: mode, Reason: "owner_T095_phone_test", Revision: rev})
			w := ownerRequest("/api/admin/operations", body, cookie)
			require.Equal(t, 200, w.Code, w.Body.String())
			var actual string
			require.NoError(t, f.DB.QueryRow(`SELECT mode FROM sales_policy WHERE scope=$1`, scope).Scan(&actual))
			require.Equal(t, mode, actual)
		}
		scopesToRestore := []string{"all", "ordinary_period", "device_extension", "bypass_pack"}
		for _, scope := range scopesToRestore {
			setMode(scope, "open")
		}
		defer func() {
			for _, scope := range scopesToRestore {
				setMode(scope, "paused")
			}
		}()
		if os.Getenv("FUSION_T095_AUTOMATED") == "1" {
			setMode("all", "paused")
			for _, path := range []string{"/api/user/me", "/api/user/orders", "/api/user/conditions", "/api/user/order-options", "/api/user/support/state"} {
				w := request(path, "", true)
				require.Equal(t, 200, w.Code, w.Body.String())
				if path == "/api/user/order-options" {
					var result struct {
						Available bool `json:"payments_available"`
					}
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
					require.False(t, result.Available)
				}
			}
			require.NoError(t, started.scheduler.RunR1Once(ctx))
			require.Equal(t, 200, request(u.Path, "fusion-r1-device-0001", false).Code, "canonical feed must continue after pause")
			t.Log("canonical owner OPEN->PAUSE; disabled purchase availability, history/status/support/feed and native rights retained: PASS")
			return
		}
		listener, err := net.Listen("tcp", "0.0.0.0:8086")
		require.NoError(t, err)
		server := &http.Server{Handler: started.handler(), ReadHeaderTimeout: 5 * time.Second}
		go server.Serve(listener)
		defer server.Close()
		ready, _ := json.Marshal(map[string]any{"owner": f.Owner, "cookie": cookie.Value, "scopes": scopes, "user_token": jwt, "subscription_path": u.Path, "sales": "open"})
		require.NoError(t, os.WriteFile("/work/t095-ready.json", ready, 0600))
		t.Log("canonical API and all test sales scopes verified OPEN; awaiting owner phone test")
		for {
			if _, err := os.Stat("/work/t095-finish"); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("phone test window expired")
			case <-time.After(2 * time.Second):
				if err := started.scheduler.RunR1Once(ctx); err != nil {
					t.Log("bounded scheduler iteration deferred; runtime remains fail-closed")
				}
			}
		}
		return
	}
	if os.Getenv("FUSION_AUTHORIZED_TEST_TRAFFIC") == "1" {
		feed := request(u.Path, "fusion-r1-device-0001", false)
		require.Equal(t, 200, feed.Code)
		var bypassUsageBefore int64
		require.NoError(t, f.DB.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&bypassUsageBefore))
		for i, scope := range scopes {
			role := []string{"direct", "bypass"}[i]
			config := ownedTrafficLink(t, ctx, in.Token, role, scope, scopes[1-i], feed.Body.Bytes())
			require.True(t, runOwnedTraffic(t, ctx, config), role+" actual tunnel must fetch bounded HTTPS content")
			t.Log(role + " actual Fusion feed -> pinned Xray -> VPN -> bounded HTTPS response: PASS")
			if role == "direct" {
				// Let the normal reconciliation loop observe the real ordinary
				// transfer, then prove it did not debit the separate bypass wallet.
				require.NoError(t, started.scheduler.RunR1Once(ctx))
				var afterDirect int64
				require.NoError(t, f.DB.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&afterDirect))
				require.Equal(t, bypassUsageBefore, afterDirect, "ordinary native traffic must not consume bypass bytes")
				t.Log("direct VLESS transfer leaves bypass byte balance unchanged: PASS")
			}
		}
		var billed int64
		for i := 0; i < 7; i++ {
			_ = started.scheduler.RunR1Once(ctx)
			require.NoError(t, f.DB.QueryRow(`SELECT billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&billed))
			if billed > 0 {
				break
			}
			time.Sleep(5 * time.Second)
		}
		require.Greater(t, billed, bypassUsageBefore, "real bypass Node bytes must increment canonical billed usage")
		require.Less(t, billed, int64(1_000_000), "bounded traffic budget exceeded")
		t.Log("real bypass counter increment -> canonical billed usage and reduced remainder: PASS")
	}

	// Three competing claims for two remaining slots must share one registry.
	var wg sync.WaitGroup
	for _, hwid := range []string{"fusion-r1-device-0002", "fusion-r1-device-0003", "fusion-r1-device-0004"} {
		wg.Add(1)
		go func(h string) { defer wg.Done(); request(u.Path, h, false) }(hwid)
	}
	wg.Wait()
	var used int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.Owner).Scan(&used))
	require.GreaterOrEqual(t, used, 2)
	require.LessOrEqual(t, used, 3, "concurrent stale registry revisions may close a claim but must not oversell")
	// A losing CAS claim retries against the current registry on a later fetch.
	for attempt := 0; used < 3 && attempt < 3; attempt++ {
		_ = started.scheduler.RunR1Once(ctx)
		_ = request(u.Path, "fusion-r1-device-0002", false)
		_ = request(u.Path, "fusion-r1-device-0003", false)
		require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.Owner).Scan(&used))
	}
	require.Equal(t, 3, used)
	require.NotEqual(t, 200, request(u.Path, "fusion-r1-device-over-cap", false).Code)
	_ = request(u.Path, "fusion-r1-device-0001", false)
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.Owner).Scan(&used))
	require.Equal(t, 3, used, "repeated HWID must not consume another slot")
	t.Log("actual feed concurrent HWID claims -> shared cap 3; excess rejected; repeat idempotent: PASS")
	if os.Getenv("FUSION_AUTHORIZED_TEST_DEVICE_OWNER") == "1" {
		require.Equal(t, "https://panel:3443", authorizedPanelBase(), "device test only in isolated vendor lab")
		for range 3 {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
		}
		keptHWIDs := []string{}
		for _, hwid := range []string{"fusion-r1-device-0001", "fusion-r1-device-0002", "fusion-r1-device-0003", "fusion-r1-device-0004"} {
			sum := sha256.Sum256([]byte(hwid))
			var registered bool
			require.NoError(t, f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM registered_devices WHERE user_id=$1 AND hwid_hash=$2 AND state='registered')`, f.Owner, hex.EncodeToString(sum[:])).Scan(&registered))
			if !registered {
				continue
			}
			require.Equal(t, 200, request(u.Path, hwid, false).Code, "seed both native registries for every admitted HWID before testing retention")
			if hwid != "fusion-r1-device-0001" {
				keptHWIDs = append(keptHWIDs, hwid)
			}
		}
		require.Len(t, keptHWIDs, 2)
		client, err := remapi.NewClient(authorizedPanelBase(), remapi.StaticToken{Token: in.Token})
		require.NoError(t, err)
		reader, err := nativepanel.NewReader(remapi.NewClientExt(client))
		require.NoError(t, err)
		identities := map[string]entitlement.FeedIdentity{}
		for _, mode := range []string{"ordinary", "bypass"} {
			i := entitlement.FeedIdentity{Mode: mode}
			require.NoError(t, f.DB.QueryRow(`SELECT id,epoch,remote_ref FROM remote_identities WHERE user_id=$1 AND mode=$2 AND state='current'`, f.Owner, mode).Scan(&i.ID, &i.Epoch, &i.RemoteRef))
			identities[mode] = i
			binding, e := nativepanel.ProvisionedBinding(i)
			require.NoError(t, e)
			hardware, e := reader.ReadHardware(ctx, binding)
			require.NoError(t, e)
			require.True(t, hardware.Contains(binding, "fusion-r1-device-0001"), "old HWID must exist on each real identity before unbind")
		}
		sum := sha256.Sum256([]byte("fusion-r1-device-0001"))
		var deviceID string
		var revision int64
		require.NoError(t, f.DB.QueryRow(`SELECT id,revision FROM registered_devices WHERE user_id=$1 AND hwid_hash=$2`, f.Owner, hex.EncodeToString(sum[:])).Scan(&deviceID, &revision))
		body, _ := json.Marshal(map[string]any{"command_id": uuid.NewString(), "expected_revision": revision})
		unbind := func() int {
			r := httptest.NewRequest("POST", "https://my.example.test/api/user/devices/"+deviceID+"/unbind", bytes.NewReader(body)).WithContext(ctx)
			r.Header.Set("Content-Type", "application/json")
			r.AddCookie(&http.Cookie{Name: "user_token", Value: jwt})
			w := httptest.NewRecorder()
			started.handler().ServeHTTP(w, r)
			return w.Code
		}
		require.Equal(t, 200, unbind())
		require.Equal(t, 200, unbind(), "same command replays one unbind")
		// A failure before the second dispatch leaves durable work, without
		// inventing terminal proof or retrying an ambiguous native operation.
		_, err = f.DB.Exec(`UPDATE vpn_projection SET oldest_due_at=clock_timestamp()-interval '1 hour' WHERE identity_id=$1`, identities["ordinary"].ID)
		require.NoError(t, err)
		_, err = f.DB.Exec(`CREATE FUNCTION owned_second_queue_fault() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.identity_id='` + identities["bypass"].ID + `'::uuid THEN RAISE EXCEPTION 'owned-pre-dispatch-failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER owned_second_queue_fault BEFORE INSERT ON vpn_write_attempts FOR EACH ROW EXECUTE FUNCTION owned_second_queue_fault()`)
		require.NoError(t, err)
		require.Error(t, started.scheduler.RunR1Once(ctx))
		var ordinaryApplied, bypassPending bool
		require.NoError(t, f.DB.QueryRow(`SELECT desired_generation=applied_generation FROM vpn_projection WHERE identity_id=$1`, identities["ordinary"].ID).Scan(&ordinaryApplied))
		require.NoError(t, f.DB.QueryRow(`SELECT desired_generation>applied_generation FROM vpn_projection WHERE identity_id=$1`, identities["bypass"].ID).Scan(&bypassPending))
		require.True(t, ordinaryApplied)
		require.True(t, bypassPending)
		_, err = f.DB.Exec(`DROP TRIGGER owned_second_queue_fault ON vpn_write_attempts; DROP FUNCTION owned_second_queue_fault()`)
		require.NoError(t, err)
		// Reassemble the complete application, including device and quota
		// authorities; a bare queue allocator would intentionally close access.
		resumed, err := NewStartup(ctx, c)
		require.NoError(t, err)
		defer resumed.close()
		started = resumed
		for range 3 {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
		}
		for _, i := range identities {
			binding, e := nativepanel.ProvisionedBinding(i)
			require.NoError(t, e)
			hardware, e := reader.ReadHardware(ctx, binding)
			require.NoError(t, e)
			require.False(t, hardware.Contains(binding, "fusion-r1-device-0001"), "revoked HWID must be removed from both actual Panel registries")
			for _, hwid := range keptHWIDs {
				require.True(t, hardware.Contains(binding, hwid), "unrelated retained HWID remains on both identities")
			}
		}
		require.NotEqual(t, 200, request(u.Path, "fusion-r1-device-0001", false).Code)
		var replacement *httptest.ResponseRecorder
		for range 4 {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
			replacement = request(u.Path, "fusion-r1-device-replacement", false)
			if replacement.Code == 200 {
				break
			}
		}
		require.Equal(t, 200, replacement.Code)
		t.Log("owned HTTP unbind+replay; both real HWID registries pruned; second pre-dispatch failure persisted/recovered by new queue; revoked feed closed and replacement admitted: PASS (no terminal or open-stream claim)")
	}
	if os.Getenv("FUSION_AUTHORIZED_TEST_COMMON_CAP") == "1" {
		var activeHWIDs []string
		for _, h := range []string{"fusion-r1-device-0001", "fusion-r1-device-0002", "fusion-r1-device-0003", "fusion-r1-device-0004"} {
			sum := sha256.Sum256([]byte(h))
			var active bool
			require.NoError(t, f.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM registered_devices WHERE user_id=$1 AND hwid_hash=$2 AND state='registered')`, f.Owner, hex.EncodeToString(sum[:])).Scan(&active))
			if active {
				activeHWIDs = append(activeHWIDs, h)
			}
		}
		require.Len(t, activeHWIDs, 3)
		for _, h := range activeHWIDs {
			var feed *httptest.ResponseRecorder
			for attempt := 0; attempt < 3; attempt++ {
				_ = started.scheduler.RunR1Once(ctx)
				feed = request(u.Path, h, false)
				if feed.Code == 200 {
					break
				}
			}
			require.Equal(t, 200, feed.Code, "each admitted HWID must receive both current profiles")
			for i, scope := range scopes {
				require.True(t, runOwnedTraffic(t, ctx, ownedTrafficLink(t, ctx, in.Token, []string{"direct", "bypass"}[i], scope, scopes[1-i], feed.Body.Bytes())), []string{"direct", "bypass"}[i]+" must work for each of three admitted HWIDs")
			}
		}
		require.NotEqual(t, 200, request(u.Path, "fusion-r1-device-over-cap", false).Code)
		t.Log("three HWID clients each use direct+bypass; fourth refused at common cap3: PASS")
		var periodRevision, anchor, base int64
		require.NoError(t, f.DB.QueryRow(`SELECT revision,anchor_version,base_devices+paid_devices FROM access_periods WHERE id=$1`, f.Period).Scan(&periodRevision, &anchor, &base))
		addon, err := drafts.CreateAddon(ctx, v1candidate.AddonDraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, PeriodID: f.Period, Channel: "web", Quantity: 1, ExpectedPeriodRevision: periodRevision, ExpectedAnchorVersion: anchor, ExpectedBaseLimit: base})
		require.NoError(t, err)
		seedCanonicalPaidJob(t, &canonicalAuthFixture{f: f, now: time.Now()}, orderdto.ReadView{Quote: orderdto.Quote{ID: addon.ID, AmountMinor: addon.Quote.Snapshot().AmountMinor}}, f.Owner)
		_, err = started.auth.allocator.ApplyAddon(ctx, addon.ID, f.Owner)
		require.NoError(t, err)
		_, err = started.auth.allocator.ApplyAddon(ctx, addon.ID, f.Owner)
		require.NoError(t, err)
		var fourth *httptest.ResponseRecorder
		for attempt := 0; attempt < 4; attempt++ {
			_ = started.scheduler.RunR1Once(ctx)
			fourth = request(u.Path, "fusion-r1-device-over-cap", false)
			if fourth.Code == 200 {
				break
			}
		}
		require.Equal(t, 200, fourth.Code, "paid fourth place must issue both profiles")
		for i, scope := range scopes {
			require.True(t, runOwnedTraffic(t, ctx, ownedTrafficLink(t, ctx, in.Token, []string{"direct", "bypass"}[i], scope, scopes[1-i], fourth.Body.Bytes())), []string{"direct", "bypass"}[i]+" fourth client must connect after one paid place")
		}
		require.NotEqual(t, 200, request(u.Path, "fusion-r1-device-unpaid-five", false).Code)
		t.Log("one verified paid addon -> whole cap4 -> fourth works in both modes; fifth refused; repeat does not add another place: PASS")
		require.NotEqual(t, 200, request(u.Path, "", false).Code, "missing HWID cannot issue a profile")
		for _, scope := range scopes {
			require.True(t, ownedPanelFeedRefused(t, ctx, in.Token, scope, "fusion-r1-device-unpaid-five"), "full native cap must refuse an extra HWID on each direct Panel URL")
		}
		sum := sha256.Sum256([]byte("fusion-r1-device-0001"))
		var deviceID string
		var revision int64
		require.NoError(t, f.DB.QueryRow(`SELECT id,revision FROM registered_devices WHERE user_id=$1 AND hwid_hash=$2`, f.Owner, hex.EncodeToString(sum[:])).Scan(&deviceID, &revision))
		body, _ := json.Marshal(map[string]any{"command_id": uuid.NewString(), "expected_revision": revision})
		r := httptest.NewRequest("POST", "https://my.example.test/api/user/devices/"+deviceID+"/unbind", strings.NewReader(string(body))).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: "user_token", Value: jwt})
		unbound := httptest.NewRecorder()
		started.handler().ServeHTTP(unbound, r)
		require.Equal(t, 200, unbound.Code, "authenticated own-device unbind must succeed")
		require.NotEqual(t, 200, request(u.Path, "fusion-r1-device-0001", false).Code, "revoked HWID must not obtain a new profile")
		var replacement *httptest.ResponseRecorder
		for attempt := 0; attempt < 4; attempt++ {
			_ = started.scheduler.RunR1Once(ctx)
			replacement = request(u.Path, "fusion-r1-device-replacement", false)
			if replacement.Code == 200 {
				break
			}
		}
		require.Equal(t, 200, replacement.Code, "unbind must free the paid place for a replacement in both modes")
		for i, scope := range scopes {
			require.True(t, runOwnedTraffic(t, ctx, ownedTrafficLink(t, ctx, in.Token, []string{"direct", "bypass"}[i], scope, scopes[1-i], replacement.Body.Bytes())), []string{"direct", "bypass"}[i]+" replacement must connect")
		}
		t.Log("missing HWID denied; direct Panel URLs refuse excess; own-device unbind rejects old HWID and admits replacement in both modes: PASS")

	}

	if os.Getenv("FUSION_AUTHORIZED_TEST_DRIFT") == "1" {
		runOwnedInboundDrift(t, ctx, started, f.DB, f.Owner, in.Token, in.DirectSquad, in.BypassSquad, scopes[0])
		return
	}
	var observeStream func(time.Time) time.Time
	var dropStream ownedStreamMeasurement
	streamDropCheck := os.Getenv("FUSION_AUTHORIZED_TEST_STREAM_DROP") == "1"
	if os.Getenv("FUSION_AUTHORIZED_TEST_STREAM_STOP") == "1" || streamDropCheck {
		for range 3 {
			require.NoError(t, started.scheduler.RunR1Once(ctx))
		}
		if streamDropCheck {
			dropStream = measureOwnedStream(t, ctx, in.Token, scopes[1], "/owned-stream", 8443)
		} else {
			observeStream = startOwnedStreamProbe(t, ctx, in.Token, scopes[1])
		}
	}
	dropEOF := false
	if streamDropCheck {
		require.NotEmpty(t, in.BypassNodeUUID, "specific isolated Node is required for connection drop")
		require.Positive(t, dropStream.PanelUserID, "fresh isolated Panel user ID is required for connection drop")
		dropRequestedAt := time.Now()
		dropCtx, dropCancel := context.WithTimeout(ctx, 12*time.Second)
		status, dropErr := dropOwnedPanelNodeConnections(dropCtx, in.Token, dropStream.PanelUserID, in.BypassNodeUUID)
		dropCancel()
		require.NoError(t, dropErr, "stock Panel scoped connection-drop request must reach the API")
		require.Equal(t, http.StatusAccepted, status, "stock Panel must accept scoped connection drop")
		t.Log("stock Panel accepted connection drop for an active isolated user on the isolated Node; awaiting actual VLESS EOF")
		select {
		case endedAt := <-dropStream.End:
			dropEOF = true
			t.Logf("stock Panel scoped connection drop caused actual existing VLESS stream EOF: trigger_to_eof_ms=%d received_bytes=%d", endedAt.Sub(dropRequestedAt).Milliseconds(), dropStream.Bytes())
		case <-time.After(45 * time.Second):
			t.Errorf("stock Panel accepted connection drop but active owned VLESS stream remained open; bytes=%d", dropStream.Bytes())
		}
	}
	sourceDisabledAt := time.Now()
	// Change only the isolated fixture's authoritative source, then let the real
	// worker apply its normal disabled target to our own Panel identities.
	_, err = f.DB.Exec(`UPDATE users SET access_state='disabled',disabled_reason='owned acceptance fixture' WHERE id=$1`, f.Owner)
	require.NoError(t, err)
	require.NotEqual(t, 200, request(u.Path, "fusion-r1-device-0001", false).Code)
	for attempt := 0; attempt < 3; attempt++ {
		_ = started.scheduler.RunR1Once(ctx)
	}
	for _, scope := range scopes {
		require.True(t, ownedNativeDisabled(ctx, in.Token, scope), "owned Panel account must be observed disabled")
	}
	if observeStream != nil {
		observeStream(sourceDisabledAt)
	}
	var quotaClosed bool
	require.NoError(t, f.DB.QueryRow(`SELECT generation_closed FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&quotaClosed))
	require.True(t, quotaClosed, "stock observed disable must close only our current quota scope")
	if streamDropCheck {
		if dropEOF {
			t.Log("active owned VLESS stream -> stock scoped Panel drop -> actual stream EOF: PASS")
		} else {
			t.Log("active owned VLESS stream -> stock Panel accepted drop but did not terminate TCP stream: BLOCKED")
		}
		t.Log("subsequent isolated authoritative disable -> feed closed -> both owned Panel identities observed disabled: PASS")
	} else {
		t.Log("isolated authoritative disable -> feed closed -> both owned Panel identities observed disabled: PASS (not Node/terminal proof)")
	}
}

func cleanupOwnedNative(token string, s ownedNativeScope) error {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	call := func(method, path string) (int, []byte, error) {
		r, e := http.NewRequestWithContext(ctx, method, authorizedPanelBase()+path, nil)
		if e != nil {
			return 0, nil, errors.New("owned_cleanup_request")
		}
		r.Header.Set("Authorization", "Bearer "+token)
		resp, e := client.Do(r)
		if e != nil {
			return 0, nil, errors.New("owned_cleanup_transport")
		}
		defer resp.Body.Close()
		b, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, b, e
	}
	status, body, err := call("GET", "/api/users/by-username/"+s.Name)
	if err != nil {
		return err
	}
	if status == 404 {
		return nil
	}
	var envelope struct {
		Response struct {
			ID                         int
			Username, Description, Tag string
		}
	}
	if status != 200 || json.Unmarshal(body, &envelope) != nil || envelope.Response.ID <= 0 || envelope.Response.Username != s.Name || envelope.Response.Description != s.Marker || envelope.Response.Tag != "FUSION_R1_TEST" {
		return errors.New("owned_cleanup_scope")
	}
	status, _, err = call("DELETE", "/api/users/"+strconv.Itoa(envelope.Response.ID))
	if err != nil || (status != 200 && status != 204) {
		return errors.New("owned_cleanup_delete")
	}
	status, _, err = call("GET", "/api/users/by-username/"+s.Name)
	if err != nil || status != 404 {
		return errors.New("owned_cleanup_absence")
	}
	return nil
}

func ownedNativeDisabled(ctx context.Context, token string, scope ownedNativeScope) bool {
	r, err := http.NewRequestWithContext(ctx, "GET", authorizedPanelBase()+"/api/users/by-username/"+scope.Name, nil)
	if err != nil {
		return false
	}
	r.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var body struct {
		Response struct {
			Username, Description, Tag, Status string
			ActiveInternalSquads               []json.RawMessage
		}
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil {
		return false
	}
	u := body.Response
	return u.Username == scope.Name && u.Description == scope.Marker && u.Tag == "FUSION_R1_TEST" && u.Status == "DISABLED"
}
