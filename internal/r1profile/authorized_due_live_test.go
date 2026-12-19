package r1profile

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/nativepanel"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

// A real pinned Xray client, only to the newly created private Node and sink.
// Credentials remain in a private temporary config and never enter the proof.
func ownedDueVLESSClient(t *testing.T, ctx context.Context, node net.IP, credential string, target string) func() bool {
	t.Helper()
	require.True(t, node.IsPrivate() && node.To4() != nil)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	path := filepath.Join(t.TempDir(), "client.json")
	raw, err := json.Marshal(map[string]any{"log": map[string]any{"loglevel": "debug"}, "inbounds": []any{map[string]any{"listen": "127.0.0.1", "port": port, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": false}}}, "outbounds": []any{map[string]any{"protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": node.String(), "port": 10001, "users": []any{map[string]any{"id": credential, "encryption": "none"}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0600))
	diagnostic := &ownedStreamDiagnostic{}
	cmd := exec.CommandContext(ctx, "/checks/xray", "run", "-config", path)
	cmd.Stdout = diagnostic
	cmd.Stderr = diagnostic
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	ready := false
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		conn, e := net.DialTimeout("tcp4", address, 100*time.Millisecond)
		if e == nil {
			_ = conn.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.True(t, ready, "owned Xray client startup: %s", diagnostic.summary())
	proxy, _ := url.Parse("socks5h://" + address)
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), ResponseHeaderTimeout: 6 * time.Second, DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("owned VLESS diagnostic: %s", diagnostic.summary())
		}
	})
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func() bool {
		for _, endpoint := range []string{address, net.JoinHostPort(node.String(), "10001")} {
			conn, e := net.DialTimeout("tcp4", endpoint, 500*time.Millisecond)
			require.NoError(t, e, "owned client/Node must remain live during admission checks")
			_ = conn.Close()
		}
		r, e := client.Get(target)
		if e != nil {
			_, _ = diagnostic.Write([]byte("owned HTTP: " + e.Error() + "\n"))
			return false
		}
		defer r.Body.Close()
		b, e := io.ReadAll(io.LimitReader(r.Body, 8192))
		return e == nil && r.StatusCode == 200 && string(b) == "owned-t094-vless"
	}
}

func TestAuthorizedDueNativePeriodicAndRestart(t *testing.T) {
	if os.Getenv("FUSION_AUTHORIZED_TEST_PANEL") != "1" {
		t.Skip("explicit fresh owned native controller only")
	}
	require.Equal(t, "https://panel:3443", os.Getenv("FUSION_OWNED_TEST_PANEL_ORIGIN"))
	var in struct {
		Token, DirectSquad, BypassSquad string
		NodeLocalSinkVerified           bool
		NodeNetworkSinkVerified         bool
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(os.Stdin, 16384)).Decode(&in))
	require.GreaterOrEqual(t, len(in.Token), 16)
	require.True(t, in.NodeLocalSinkVerified, "isolated sink must be proven in the owned Node network namespace")
	require.True(t, in.NodeNetworkSinkVerified, "ordinary Node process must be proven able to reach the sink before a VLESS probe")
	node := net.ParseIP(os.Getenv("FUSION_T094_NODE_IP"))
	require.True(t, node != nil && node.IsPrivate())
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Minute)
	defer cancel()
	f := testutil.R1UnregisteredPaidAt(t, func(ctx context.Context, db *sql.DB) error {
		if e := v1candidate.InstallFresh(ctx, db); e != nil {
			return e
		}
		s, e := v1candidate.NewSalesStore(db, time.Now, nil)
		if e != nil {
			return e
		}
		_, e = s.BeginRestore(ctx)
		return e
	}, time.Now().Add(-24*time.Hour+180*time.Second), in.DirectSquad, 3)
	var raw []byte
	var hash string
	var firstEnd time.Time
	require.NoError(t, f.DB.QueryRow(`SELECT snapshot,snapshot_hash FROM orders WHERE id=$1`, f.Order).Scan(&raw, &hash))
	quote, err := orderdraft.Restore(raw, hash)
	require.NoError(t, err)
	policy, err := catalog.NewPolicy(quote.Snapshot().Terms.Policy)
	require.NoError(t, err)
	policyRaw, _ := json.Marshal(policy.Snapshot())
	require.NoError(t, f.DB.QueryRow(`SELECT ends_at FROM access_periods WHERE id=$1`, f.Period).Scan(&firstEnd))
	secondEnd := firstEnd.Add(360 * time.Second)
	_, err = f.DB.Exec(`INSERT INTO access_periods(id,user_id,source_kind,source_ref,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,allocated_at,activation_confirmed_at,anchor_version,applied_anchor_version,revision,state) VALUES($1,$2,'operator','owned-t094-live','owned_fixture','restart_only',1,$3,$4,1,3,0,$5::timestamptz-interval '1 day',$5,$5::timestamptz-interval '1 day',$5::timestamptz-interval '1 day',1,1,1,'active')`, uuid.NewString(), f.OtherOwner, string(policyRaw), policy.Hash(), secondEnd)
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 minute';INSERT INTO account_entitlement_projection(user_id,next_transition_at,due_at,last_effective_hash,generation,devices) SELECT id,clock_timestamp()-interval '1 day',clock_timestamp()-interval '1 day',repeat('0',64),0,0 FROM users`)
	require.NoError(t, err)
	c := canonicalRuntimeConfig(t, f)
	keys, err := auth.NewMFAKeyring("k1", map[string]string{"k1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	require.NoError(t, err)
	sm := state.New("redis:1")
	t.Cleanup(func() { require.NoError(t, sm.Client().Close()) })
	ping, stop := context.WithTimeout(ctx, time.Second)
	require.Error(t, sm.Client().Ping(ping).Err())
	stop()
	skew := time.Second
	c.Auth = &CanonicalAuthConfig{SnapshotRestore: true, Config: &config.Config{MFAKeys: keys, JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40), UserDomain: "https://my.example.test", AdminDomain: "https://admin.example.test"}, State: sm, VerifiedSkew: &skew, Now: time.Now}
	c.Business = businessFixturePolicy()
	var fixtureEmail string
	err = f.DB.QueryRow(`UPDATE users SET verified_email='fpr04-owner@example.test' WHERE id=$1 RETURNING verified_email`, f.Owner).Scan(&fixtureEmail)
	require.NoError(t, err)
	require.Equal(t, "fpr04-owner@example.test", fixtureEmail)
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	simServer := httptest.NewServer(sim.Handler())
	t.Cleanup(simServer.Close)
	c.Business.Checkout = localCheckoutFixture(simServer.URL)
	c.Business.Checkout.Workers = financeFixturePolicy()
	_, err = f.DB.Exec(`UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	snap := quote.Snapshot()
	terms := snap.Terms
	policyRaw, err = json.Marshal(map[string]any{"squad_uuids": terms.Policy.SquadUUIDs})
	require.NoError(t, err)
	rateRaw, err := json.Marshal(map[string]any{"rate_minor": terms.SeatRateMinor, "basis_seconds": terms.RateBasisSeconds, "psp_minimum_minor": terms.PSPMinimumMinor, "rounding_policy": terms.Rounding})
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO product_policy(id,singleton,revision,included_devices,ordinary_policy) VALUES($1,TRUE,$2,$3,$4) ON CONFLICT(singleton) DO NOTHING`, terms.Policy.ID, terms.Policy.Revision, terms.Policy.IncludedDevices, string(policyRaw))
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO tariffs(id,policy_id,duration_days,base_price_minor,included_devices,extra_seat_rate,currency,sale_state,revision) VALUES($1,$2,$3,$4,$5,$6,$7,'available',$8) ON CONFLICT(id) DO NOTHING`, terms.OfferID, terms.Policy.ID, terms.DurationDays, terms.BaseMinor, terms.Policy.IncludedDevices, string(rateRaw), terms.Currency, terms.OfferRevision)
	require.NoError(t, err)
	bypassRaw, err := json.Marshal([]uuid.UUID{uuid.MustParse(in.BypassSquad)})
	require.NoError(t, err)
	bypassDigest := sha256.Sum256(bypassRaw)
	bypassHash := hex.EncodeToString(bypassDigest[:])
	checkedAt := time.Now().UTC()
	_, err = f.DB.Exec(`INSERT INTO inbound_guard_state(singleton,bypass_hash,observed_at,revision) VALUES(TRUE,$1,$2,1) ON CONFLICT(singleton) DO UPDATE SET bypass_hash=EXCLUDED.bypass_hash,observed_at=EXCLUDED.observed_at,revision=inbound_guard_state.revision+1`, bypassHash, checkedAt)
	require.NoError(t, err)
	_, err = f.DB.Exec(`INSERT INTO inbound_policy_checks(policy_hash,bypass_hash,state,reason,observation_hash,checked_at,valid_until,revision) VALUES($1,$2,'clear','synthetic_owned_fpr04_fixture','synthetic_owned_fpr04_no_native_proof',$3,$4,1) ON CONFLICT(policy_hash) DO UPDATE SET bypass_hash=EXCLUDED.bypass_hash,state='clear',checked_at=EXCLUDED.checked_at,valid_until=EXCLUDED.valid_until,revision=inbound_policy_checks.revision+1`, policy.Hash(), bypassHash, checkedAt, checkedAt.Add(time.Hour))
	require.NoError(t, err)
	draftStore, err := v1candidate.NewDraftStore(ctx, f.DB, v1candidate.DraftPolicy{TTL: time.Minute, Limits: c.Business.Limits, DataPolicyRef: c.Business.DataPolicyRef}, time.Now)
	require.NoError(t, err)
	futureDraft, err := draftStore.CreateOrdinary(ctx, v1candidate.DraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, OfferID: snap.Terms.OfferID, SelectedTermsHash: snap.TermsHash, Channel: "web", Devices: snap.Devices, ExpectedAccountRevision: 1})
	require.NoError(t, err, "future paid period draft")
	provider, err := c.Business.Checkout.provider()
	require.NoError(t, err)
	providerName, merchant := provider.Scope()
	journal, err := v1candidate.NewAttemptJournal(draftStore)
	require.NoError(t, err)
	checkout, err := v1candidate.NewSnapshotCheckout(journal, provider)
	require.NoError(t, err)
	futureAttempt := v1candidate.AttemptCommand{ID: uuid.NewString(), OrderID: futureDraft.ID, OwnerID: f.Owner, Provider: providerName, Merchant: merchant, SnapshotHash: futureDraft.Quote.Hash()}
	invoice, err := checkout.Open(ctx, futureAttempt)
	require.NoError(t, err, "real local simulator invoice create")
	c.Native = &StockNativeConfig{PanelURL: "https://panel:3443", Token: in.Token, FeedBaseURL: "https://panel:3443/api/sub", AcceptedRisk: v1candidate.StockObservationKind, BypassSquads: []uuid.UUID{uuid.MustParse(in.BypassSquad)}}
	var running *Startup
	start := func() {
		s, e := NewStartup(ctx, c)
		require.NoError(t, e)
		running = s
		require.NoError(t, s.scheduler.StartR1(ctx))
	}
	shutdown := func() {
		if running != nil {
			drain, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			require.NoError(t, running.scheduler.Drain(drain))
			require.NoError(t, running.close())
			running = nil
		}
	}
	t.Cleanup(shutdown)
	start()
	// The owned Node-side sink is loopback-only. The isolated test profile has
	// a single TCP/18088 Freedom final-rule exception; all other private targets
	// retain Xray's built-in default block behavior.
	target := "http://127.0.0.1:18088/owned"
	proof := map[string]any{"outcome": "FAIL", "client": "pinned Xray26.7.28/plain VLESS/owned private Node+network-namespace sink", "redis": "UNAVAILABLE", "fresh_owners": 2, "node_local_sink_verified": in.NodeLocalSinkVerified}
	defer func() {
		if path := os.Getenv("FUSION_NATIVE_E2E_CHECKPOINT"); path != "" {
			b, e := json.MarshalIndent(proof, "", "  ")
			require.NoError(t, e)
			require.NoError(t, os.WriteFile(path, b, 0600))
		}
	}()
	api := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	clientFor := func(owner string, end time.Time) func() bool {
		t.Helper()
		var identity, reference string
		diagnosticWritten := false
		for until := firstEnd.Add(-10 * time.Second); ; {
			var n int
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1 AND r.mode='ordinary' AND p.phase='terminal' AND p.applied_generation=p.desired_generation AND p.desired->'native'->>'enabled'='true'`, owner).Scan(&n))
			if n == 1 {
				break
			}
			if !diagnosticWritten && time.Until(firstEnd) < 45*time.Second {
				var activePeriods, identities, planned, attempted, published, projections int
				require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1 AND state IN ('active','pending_activation') AND starts_at<=clock_timestamp() AND ends_at>clock_timestamp()`, owner).Scan(&activePeriods))
				require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM remote_identities WHERE user_id=$1`, owner).Scan(&identities))
				require.NoError(t, f.DB.QueryRow(`SELECT count(*) FILTER(WHERE action='credential_initial_planned'),count(*) FILTER(WHERE action='credential_initial_attempted'),count(*) FILTER(WHERE action='credential_initial_published') FROM admin_audit WHERE safe_diff->>'owner_id'=$1 OR safe_diff::text LIKE '%'||$1||'%'`, owner).Scan(&planned, &attempted, &published))
				require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1`, owner).Scan(&projections))
				t.Logf("phase diagnostic: active_periods=%d identities=%d planned=%d attempted=%d published=%d projections=%d", activePeriods, identities, planned, attempted, published, projections)
				diagnosticWritten = true
			}
			require.True(t, time.Now().Before(until), "native initial enable before expiry")
			time.Sleep(200 * time.Millisecond)
		}
		require.NoError(t, f.DB.QueryRow(`SELECT id,remote_ref FROM remote_identities WHERE user_id=$1 AND mode='ordinary' AND state='current'`, owner).Scan(&identity, &reference))
		binding, e := nativepanel.ProvisionedBinding(entitlement.FeedIdentity{ID: identity, Mode: "ordinary", Epoch: 1, RemoteRef: reference})
		require.NoError(t, e)
		r, e := http.NewRequestWithContext(ctx, "GET", "https://panel:3443/api/users/by-username/"+binding.Username, nil)
		require.NoError(t, e)
		r.Header.Set("Authorization", "Bearer "+in.Token)
		res, e := api.Do(r)
		require.NoError(t, e)
		defer res.Body.Close()
		require.Equal(t, 200, res.StatusCode)
		var user struct {
			Response struct {
				Status               string
				ActiveInternalSquads []json.RawMessage
				ID                   int
				Username, VlessUuid  string
				ExpireAt             time.Time
			}
		}
		require.NoError(t, json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&user))
		credentialHash := sha256.Sum256([]byte(user.Response.VlessUuid))
		proof["panel_user_id"] = user.Response.ID
		proof["vless_credential_sha256"] = hex.EncodeToString(credentialHash[:])
		t.Logf("owned native status=%s squad_count=%d", user.Response.Status, len(user.Response.ActiveInternalSquads))
		require.Equal(t, binding.ID, user.Response.ID)
		require.Equal(t, binding.Username, user.Response.Username)
		require.NotEmpty(t, user.Response.VlessUuid, "owned Panel user must expose the assigned VLESS credential")
		var activeSquads []struct {
			UUID string `json:"uuid"`
		}
		squadsRaw, marshalErr := json.Marshal(user.Response.ActiveInternalSquads)
		require.NoError(t, marshalErr)
		require.NoError(t, json.Unmarshal(squadsRaw, &activeSquads))
		require.Equal(t, []struct {
			UUID string `json:"uuid"`
		}{{UUID: in.DirectSquad}}, activeSquads, "native identity must be attached to the selected ordinary Node squad")
		require.False(t, user.Response.ExpireAt.After(end), "actual native expiry clips the restrictive boundary")
		probe := ownedDueVLESSClient(t, ctx, node, user.Response.VlessUuid, target)
		ok := false
		// Stock Node profile convergence is asynchronous. Keep the bounded retry
		// within the 65-second initial period, but do not mistake normal config
		// propagation latency for an admission failure.
		for until := time.Now().Add(30 * time.Second); time.Now().Before(until); {
			if probe() {
				ok = true
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if !ok {
			proof["pre_expiry_vless_admission"] = false
			t.Log("VLESS endpoint diagnostic: Xray client reached owned Node but request was not served by the node-local sink")
		}
		require.True(t, ok, "actual VLESS before expiry")
		return probe
	}
	first := clientFor(f.Owner, firstEnd)
	second := clientFor(f.OtherOwner, secondEnd)
	waitSource := func(owner string, deadline time.Time) time.Time {
		t.Helper()
		for {
			var now time.Time
			var devices int
			require.NoError(t, f.DB.QueryRow(`SELECT clock_timestamp(),devices FROM account_entitlement_projection WHERE user_id=$1`, owner).Scan(&now, &devices))
			if devices == 0 {
				return now
			}
			require.True(t, now.Before(deadline), "source commit deadline")
			select {
			case <-ctx.Done():
				t.Fatal("owned live deadline")
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	waitNative := func(owner string, deadline time.Time) time.Time {
		t.Helper()
		for {
			var n, unknown int
			var last sql.NullTime
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FILTER (WHERE p.phase='terminal' AND p.applied_generation=p.desired_generation AND p.applied_proof->>'kind'=$2),max(p.applied_at),count(*) FILTER (WHERE p.phase='unknown') FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1 AND p.desired->'native'->>'enabled'='false'`, owner, v1candidate.StockObservationKind).Scan(&n, &last, &unknown))
			if n == 2 && last.Valid {
				return last.Time
			}
			require.Zero(t, unknown, "unknown remote writes cannot be replayed; fail promptly for diagnosis")
			require.True(t, time.Now().Before(deadline), "native projection deadline")
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitNativeExpiry := func(owner string, expiry time.Time, deadline time.Time) time.Time {
		t.Helper()
		for {
			var n, unknown int
			var last sql.NullTime
			require.NoError(t, f.DB.QueryRow(`SELECT count(*) FILTER (WHERE p.phase='terminal' AND p.applied_generation=p.desired_generation AND p.applied_proof->>'kind'=$2 AND p.desired->'native'->>'enabled'='true' AND (p.desired->'native'->>'expiry')::timestamptz=$3),max(p.applied_at),count(*) FILTER (WHERE p.phase='unknown') FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1`, owner, v1candidate.StockObservationKind, expiry).Scan(&n, &last, &unknown))
			if n == 1 && last.Valid {
				return last.Time
			}
			require.Zero(t, unknown, "unknown native writes cannot be replayed")
			if time.Until(deadline) < time.Second {
				rows, queryErr := f.DB.Query(`SELECT p.phase,p.desired_generation,p.applied_generation,p.desired::text,COALESCE(p.applied_proof::text,''),COALESCE(p.last_safe_error,''),p.next_attempt_at FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1 ORDER BY r.mode,r.id`, owner)
				require.NoError(t, queryErr)
				for rows.Next() {
					var phase, desired, proof, safeErr string
					var dg, ag int64
					var next time.Time
					require.NoError(t, rows.Scan(&phase, &dg, &ag, &desired, &proof, &safeErr, &next))
					t.Logf("expiry diagnostic: phase=%s generation=%d/%d desired=%s proof=%s safe_error=%s next=%s", phase, dg, ag, desired, proof, safeErr, next)
				}
				require.NoError(t, rows.Err())
				rows.Close()
			}
			require.True(t, time.Now().Before(deadline), "native paid-boundary expiry deadline")
			time.Sleep(100 * time.Millisecond)
		}
	}
	if delay := time.Until(firstEnd.Add(-10 * time.Second)); delay > 0 {
		select {
		case <-ctx.Done():
			t.Fatal("owned payment/boundary deadline")
		case <-time.After(delay):
		}
	}
	confirm, err := http.NewRequestWithContext(ctx, http.MethodPost, simServer.URL+"/__sim/transactions/"+invoice.ExternalTx+"/CONFIRMED", nil)
	require.NoError(t, err)
	confirm.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
	confirm.Header.Set("X-Secret", c.Business.Checkout.Secret)
	confirmed, err := simServer.Client().Do(confirm)
	require.NoError(t, err)
	confirmed.Body.Close()
	require.Equal(t, http.StatusOK, confirmed.StatusCode, "simulator confirms the future payment just before the old native cap boundary")
	financeErr := running.auth.finance(ctx)
	require.NoError(t, financeErr)
	var committed time.Time
	var futureEnd time.Time
	deadline := time.Now().Add(10 * time.Second)
	for {
		var job, order string
		err = f.DB.QueryRow(`SELECT p.starts_at,p.ends_at,o.status,j.state FROM access_periods p JOIN orders o ON o.id=p.source_order JOIN fulfillment_jobs j ON j.order_id=o.id WHERE p.source_order=$1`, futureDraft.ID).Scan(&committed, &futureEnd, &order, &job)
		if err == nil {
			require.Equal(t, firstEnd, committed, "verified payment is scheduled exactly at the prior period boundary")
			require.Equal(t, "purchased_scheduled", order)
			require.Equal(t, "purchased_scheduled", job, "a future paid period must not enter a false provisioning backlog")
			break
		}
		require.ErrorIs(t, err, sql.ErrNoRows)
		require.True(t, time.Now().Before(deadline), "simulated paid source allocation deadline")
		time.Sleep(50 * time.Millisecond)
	}
	var dueCount, devices int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FILTER(WHERE next_transition_at<=clock_timestamp()),max(devices) FROM account_entitlement_projection WHERE user_id=$1`, f.Owner).Scan(&dueCount, &devices))
	require.Zero(t, dueCount, "future paid period must not create a due/provisioning backlog")
	require.Equal(t, 3, devices)
	if delay := time.Until(firstEnd); delay > 0 {
		select {
		case <-ctx.Done():
			t.Fatal("owned boundary deadline")
		case <-time.After(delay):
		}
	}
	// Race the PG due-boundary tick with the already-confirmed simulated payment.
	boundaryErr := running.scheduler.RunR1Once(ctx)
	require.NoError(t, boundaryErr)
	applied := waitNativeExpiry(f.Owner, futureEnd, firstEnd.Add(180*time.Second))
	require.LessOrEqual(t, applied.Sub(firstEnd), 180*time.Second)
	require.True(t, first(), "the future paid period must replace the expired old cap without interrupting native access")
	require.True(t, second(), "second identity remains usable before its own boundary")
	proof["periodic_commit_lag_ms"] = committed.Sub(firstEnd).Milliseconds()
	proof["periodic_native_lag_ms"] = applied.Sub(firstEnd).Milliseconds()
	proof["future_paid_order"] = futureDraft.ID
	proof["future_paid_period_end"] = futureEnd
	proof["payment_simulator"] = "CONFIRMED through isolated LocalPlategaSimulator; no real charge"
	require.True(t, time.Now().Before(secondEnd.Add(-5*time.Second)), "stop before second restrictive boundary")
	shutdown()
	for time.Now().Before(secondEnd.Add(time.Second)) {
		select {
		case <-ctx.Done():
			t.Fatal("owned stop deadline")
		case <-time.After(100 * time.Millisecond):
		}
	}
	denied := false
	consecutive := 0
	stoppedNodeProbeAttempts, stoppedNodeProbeSuccesses := 0, 0
	// The accepted native boundary budget is 180 seconds. Panel's stock
	// expiry reconciliation is asynchronous even while Fusion is stopped, so
	// a stricter 30-second harness-only timeout caused a false FAIL.
	for until := secondEnd.Add(180 * time.Second); time.Now().Before(until); {
		stoppedNodeProbeAttempts++
		if !second() {
			consecutive++
		} else {
			stoppedNodeProbeSuccesses++
			consecutive = 0
		}
		if consecutive == 3 {
			denied = true
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	proof["stopped_node_probe_attempts"] = stoppedNodeProbeAttempts
	proof["stopped_node_probe_successes"] = stoppedNodeProbeSuccesses
	require.True(t, denied, "stock Node expiry denies fresh VLESS while Fusion is stopped")
	require.True(t, first(), "the previously expired cap must not constrain the newer paid period while Fusion is stopped")
	proof["stopped_node_denial_lag_ms"] = time.Since(secondEnd).Milliseconds()
	restarted := time.Now()
	start()
	committed = waitSource(f.OtherOwner, restarted.Add(15*time.Second))
	proof["restart_commit_ms"] = committed.Sub(restarted).Milliseconds()
	require.LessOrEqual(t, committed.Sub(restarted), 15*time.Second)
	applied = waitNative(f.OtherOwner, restarted.Add(180*time.Second))
	require.LessOrEqual(t, applied.Sub(restarted), 180*time.Second)
	proof["restart_native_ms"] = applied.Sub(restarted).Milliseconds()
	require.False(t, second(), "expired VLESS remains denied after Fusion restart")
	var sources, money int
	require.NoError(t, f.DB.QueryRow(`SELECT (SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events)`).Scan(&sources, &money))
	require.Equal(t, 3, sources)
	require.Equal(t, 2, money)
	proof["outcome"] = "PASS"
	t.Log("actual periodic/startup PG+native deadlines and stopped-Fusion VLESS expiry admission: PASS; no public ports, real money or large traffic")
}
