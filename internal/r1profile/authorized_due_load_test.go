package r1profile

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
)

// Only the brand-new isolated vendor lab is allowed. Meter actual requests;
// neither the local noop benchmark nor a rate extrapolation is native proof.
type dueNativeMeter struct {
	base       http.RoundTripper
	mu         sync.Mutex
	started    time.Time
	methods    map[string]int
	buckets    map[int64]int
	errors     map[string]int
	statuses   map[int]int
	shortPatch int
}

func (m *dueNativeMeter) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.started = time.Now()
	m.methods = map[string]int{}
	m.buckets = map[int64]int{}
	m.errors = map[string]int{}
	m.statuses = map[int]int{}
	m.shortPatch = 0
}
func (m *dueNativeMeter) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "panel:3443" {
		return nil, errors.New("owned Panel origin required")
	}
	m.mu.Lock()
	m.methods[r.Method]++
	m.buckets[int64(time.Since(m.started)/time.Second)]++
	if deadline, ok := r.Context().Deadline(); ok && r.Method == "PATCH" && time.Until(deadline) < 200*time.Millisecond {
		m.shortPatch++
	}
	m.mu.Unlock()
	res, err := m.base.RoundTrip(r)
	if res != nil {
		m.mu.Lock()
		m.statuses[res.StatusCode]++
		m.mu.Unlock()
	}
	if err != nil {
		kind := "other"
		if errors.Is(err, context.DeadlineExceeded) {
			kind = "deadline"
		} else if errors.Is(err, context.Canceled) {
			kind = "canceled"
		}
		m.mu.Lock()
		m.errors[kind]++
		m.mu.Unlock()
	}
	return res, err
}
func (m *dueNativeMeter) snapshot() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	n, peak := 0, 0
	methods := map[string]int{}
	failures := map[string]int{}
	statuses := map[int]int{}
	for code, count := range m.statuses {
		statuses[code] = count
	}
	for kind, count := range m.errors {
		failures[kind] = count
	}
	for method, count := range m.methods {
		methods[method] = count
		n += count
	}
	for _, count := range m.buckets {
		peak = max(peak, count)
	}
	return map[string]any{"requests": n, "methods": methods, "elapsed_ms": time.Since(m.started).Milliseconds(), "requests_per_second": float64(n) / time.Since(m.started).Seconds(), "peak_fixed_1s_bucket": peak, "errors": failures, "http_statuses": statuses, "patches_without_200ms_observation_budget": m.shortPatch}
}

func TestAuthorizedThousandDueNativeCatchUp(t *testing.T) {
	if os.Getenv("FUSION_AUTHORIZED_TEST_PANEL") != "1" {
		t.Skip("explicit fresh owned native controller only")
	}
	require.Equal(t, "https://panel:3443", os.Getenv("FUSION_OWNED_TEST_PANEL_ORIGIN"))
	count := 1000
	kind := "ACTUAL_1000_DUE_NATIVE"
	if os.Getenv("FUSION_T094_NATIVE_PROBE") == "1" {
		count = 64
		kind = "DIAGNOSTIC_64_NOT_1000_ACCEPTANCE"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Minute)
	defer cancel()
	var in struct{ Token, DirectSquad, BypassSquad string }
	require.NoError(t, json.NewDecoder(io.LimitReader(os.Stdin, 16384)).Decode(&in))
	require.GreaterOrEqual(t, len(in.Token), 16)
	require.NotEqual(t, uuid.Nil, uuid.MustParse(in.DirectSquad))
	require.NotEqual(t, uuid.Nil, uuid.MustParse(in.BypassSquad))
	meter := &dueNativeMeter{base: http.DefaultTransport}
	meter.reset()
	http.DefaultTransport = meter
	t.Cleanup(func() { http.DefaultTransport = meter.base })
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
	}, time.Now().Add(-72*time.Hour), in.DirectSquad, 3)
	var raw []byte
	var hash string
	require.NoError(t, f.DB.QueryRow(`SELECT snapshot,snapshot_hash FROM orders WHERE id=$1`, f.Order).Scan(&raw, &hash))
	quote, err := orderdraft.Restore(raw, hash)
	require.NoError(t, err)
	policy, err := catalog.NewPolicy(quote.Snapshot().Terms.Policy)
	require.NoError(t, err)
	policyRaw, err := json.Marshal(policy.Snapshot())
	require.NoError(t, err)
	_, err = f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 minute'`)
	require.NoError(t, err)
	var due time.Time
	require.NoError(t, f.DB.QueryRow(`SELECT date_trunc('milliseconds',clock_timestamp())-interval '1 day'`).Scan(&due))
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	create := func(identity string) int {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"username": "rf_" + strings.ReplaceAll(identity, "-", ""), "status": "DISABLED", "expireAt": time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond), "trafficLimitBytes": 0, "trafficLimitStrategy": "NO_RESET", "hwidDeviceLimit": 3, "activeInternalSquads": []string{}, "tag": "FUSION_R1_TEST", "description": "Fresh isolated T094 disabled native catch-up fixture"})
		r, e := http.NewRequestWithContext(ctx, "POST", "https://panel:3443/api/users", strings.NewReader(string(body)))
		require.NoError(t, e)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+in.Token)
		res, e := client.Do(r)
		require.NoError(t, e)
		defer res.Body.Close()
		require.Equal(t, 201, res.StatusCode, "owned fixture creation")
		var v struct{ Response struct{ ID int } }
		require.NoError(t, json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&v))
		require.Positive(t, v.Response.ID)
		return v.Response.ID
	}
	for range count {
		owner, period := uuid.NewString(), uuid.NewString()
		_, err = f.DB.Exec(`INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, owner)
		require.NoError(t, err)
		_, err = f.DB.Exec(`INSERT INTO access_periods(id,user_id,source_kind,source_ref,actor,reason,duration_days,policy_snapshot,policy_hash,schema_version,base_devices,paid_devices,starts_at,ends_at,allocated_at,activation_confirmed_at,anchor_version,applied_anchor_version,revision,state) VALUES($1,$2::uuid,'operator','owned-t094-load:'||$2::uuid::text,'owned_fixture','native_catchup_only',1,$3,$4,1,3,0,$5::timestamptz-interval '1 day',$5,$5::timestamptz-interval '1 day',$5::timestamptz-interval '1 day',1,1,1,'active')`, period, owner, string(policyRaw), policy.Hash(), due)
		require.NoError(t, err)
		for _, mode := range []string{"ordinary", "bypass"} {
			identity := uuid.NewString()
			remote := create(identity)
			_, err = f.DB.Exec(`INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,$3,1,$4::integer::text,'current')`, identity, owner, mode, remote)
			require.NoError(t, err)
		}
		_, err = f.DB.Exec(`INSERT INTO account_entitlement_projection(user_id,next_transition_at,due_at,last_effective_hash,generation,expiry_at,devices) VALUES($1,$2,$2,repeat('0',64),1,$2,3)`, owner, due)
		require.NoError(t, err)
	}
	c := canonicalRuntimeConfig(t, f)
	keys, err := auth.NewMFAKeyring("k1", map[string]string{"k1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	require.NoError(t, err)
	sm := state.New("redis:1")
	t.Cleanup(func() { require.NoError(t, sm.Client().Close()) })
	ping, stop := context.WithTimeout(ctx, time.Second)
	require.Error(t, sm.Client().Ping(ping).Err(), "Redis really unavailable")
	stop()
	skew := time.Second
	c.Auth = &CanonicalAuthConfig{SnapshotRestore: true, Config: &config.Config{MFAKeys: keys, JWTAdminSecret: strings.Repeat("a", 40), JWTUserSecret: strings.Repeat("u", 40), UserDomain: "https://my.example.test", AdminDomain: "https://admin.example.test"}, State: sm, VerifiedSkew: &skew, Now: time.Now}
	c.Business = businessFixturePolicy()
	c.Native = &StockNativeConfig{PanelURL: "https://panel:3443", Token: in.Token, FeedBaseURL: "https://panel:3443/api/sub", AcceptedRisk: v1candidate.StockObservationKind, BypassSquads: []uuid.UUID{uuid.MustParse(in.BypassSquad)}}
	started, err := NewStartup(ctx, c)
	require.NoError(t, err)
	t.Cleanup(func() {
		drain, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		require.NoError(t, started.scheduler.Drain(drain))
		require.NoError(t, started.close())
	})
	meter.reset()
	begin := time.Now()
	require.NoError(t, started.scheduler.StartR1(ctx))
	status := "FAIL"
	applied, unknown, remaining := 0, 0, count
	writeProof := func(outcome string) {
		proof := map[string]any{"outcome": outcome, "kind": kind, "owners": count, "identities": 2 * count, "source_due": due, "applied": applied, "unknown": unknown, "remaining_due": remaining, "elapsed_ms": time.Since(begin).Milliseconds(), "api": meter.snapshot(), "scope": "Synthetic historical operator periods; real native disabled identities/API writes/stock observations; no tunnel/capacity/terminal ACK claim"}
		if path := os.Getenv("FUSION_NATIVE_E2E_CHECKPOINT"); path != "" {
			b, e := json.MarshalIndent(proof, "", "  ")
			require.NoError(t, e)
			require.NoError(t, os.WriteFile(path+".tmp", b, 0600))
			require.NoError(t, os.Rename(path+".tmp", path))
		}
	}
	defer func() { writeProof(status) }()
	lastCheckpoint := time.Time{}
	deadline := begin.Add(30 * time.Minute)
	if count == 64 {
		deadline = begin.Add(3 * time.Minute)
	}
	for time.Now().Before(deadline) {
		require.NoError(t, f.DB.QueryRow(`SELECT count(*) FILTER(WHERE p.phase='terminal' AND p.applied_generation=p.desired_generation AND p.applied_proof->>'kind'=$1),count(*) FILTER(WHERE p.phase='unknown') FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id JOIN access_periods a ON a.user_id=r.user_id WHERE a.source_ref LIKE 'owned-t094-load:%'`, v1candidate.StockObservationKind).Scan(&applied, &unknown))
		require.Zero(t, unknown, "normal worker must not manufacture unknown writes by exhausting its own batch deadline")
		require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM account_entitlement_projection p JOIN access_periods a ON a.user_id=p.user_id WHERE a.source_ref LIKE 'owned-t094-load:%' AND p.next_transition_at<=clock_timestamp()`).Scan(&remaining))
		if time.Since(lastCheckpoint) >= 5*time.Second {
			writeProof("RUNNING")
			lastCheckpoint = time.Now()
		}
		if applied == 2*count && remaining == 0 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("owned load deadline")
		case <-time.After(time.Second):
		}
	}
	require.Equal(t, 2*count, applied)
	require.Zero(t, remaining)
	require.LessOrEqual(t, time.Since(begin), 30*time.Minute)
	methods := meter.snapshot()["methods"].(map[string]int)
	require.GreaterOrEqual(t, methods["PATCH"], 2*count, "actual native updates, not a noop driver")
	var sources, enabled int
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE source_ref LIKE 'owned-t094-load:%'`).Scan(&sources))
	require.Equal(t, count, sources)
	require.NoError(t, f.DB.QueryRow(`SELECT count(*) FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id JOIN access_periods a ON a.user_id=r.user_id WHERE a.source_ref LIKE 'owned-t094-load:%' AND p.desired->'native'->>'enabled'='true'`).Scan(&enabled))
	require.Zero(t, enabled)
	status = "PASS"
	t.Logf("%s:owners=%d,identities=%d,elapsed_ms=%d; actual API/stock observations, Redis unavailable; no real money or traffic transfer", kind, count, 2*count, time.Since(begin).Milliseconds())
}
