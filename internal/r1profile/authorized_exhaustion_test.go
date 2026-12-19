package r1profile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/testutil"
)

// Explicit real-byte opt-in, default500MB. The controller supplies a byte-capped isolated
// receiver and restarts only its new Node. Financial source rows are synthetic.
func verifyOwnedQuotaExhaustion(t *testing.T, ctx context.Context, f testutil.R1DeviceFixture, s *Startup, drafts *v1candidate.DraftStore, pack, token string, scopes []ownedNativeScope, quota int64) {
	t.Helper()
	type balance struct {
		Credit, Used, Overrun, Raw, Epoch, Generation, Grants int64
		State                                                 string
	}
	read := func() balance {
		t.Helper()
		var b balance
		require.NoError(t, f.DB.QueryRow(`SELECT credited_bytes,billable_used_bytes,overrun_bytes,raw_highwater,counter_epoch,quota_generation,(SELECT count(*) FROM bypass_grants WHERE user_id=$1),applied_state FROM bypass_accounts WHERE user_id=$1`, f.Owner).Scan(&b.Credit, &b.Used, &b.Overrun, &b.Raw, &b.Epoch, &b.Generation, &b.Grants, &b.State))
		return b
	}
	step := func() {
		t.Helper()
		call, cancel := context.WithTimeout(ctx, 15*time.Second)
		err := s.scheduler.RunR1Once(call)
		cancel()
		if err != nil && !errors.Is(err, v1candidate.ErrQuotaBarrier) {
			b := read()
			t.Logf("owned quota stopped for resolution: state=%s used=%d raw=%d overrun=%d generation=%d", b.State, b.Used, b.Raw, b.Overrun, b.Generation)
			require.NoError(t, err)
		}
	}
	settle := func() {
		t.Helper()
		for range 7 {
			step()
			select {
			case <-ctx.Done():
				t.Fatal("owned quota deadline")
			case <-time.After(5 * time.Second):
			}
		}
	}
	prelude := measureOwnedStream(t, ctx, token, scopes[1], "/owned-prelude", 8443)
	select {
	case <-prelude.End:
	case <-time.After(30 * time.Second):
		t.Fatal("owned bounded prelude deadline")
	}
	require.EqualValues(t, 1_048_576, prelude.Bytes())
	settle()
	before := read()
	require.Positive(t, before.Used)
	require.EqualValues(t, quota, before.Credit)
	require.NoError(t, os.WriteFile("/work/quota-restart-request", []byte("owned-node-only"), 0600))
	require.Eventually(t, func() bool { _, err := os.Stat("/work/quota-restarted"); return err == nil }, 90*time.Second, 100*time.Millisecond, "owned controller must confirm its Node reconnect")
	settle()
	after := read()
	require.Equal(t, before, after, "actual Node restart cannot reset the purchased balance or lifetime accounting")
	t.Logf("actual Node restart: used=%d raw=%d epoch=%d preserved; beginning two real quota streams", after.Used, after.Raw, after.Epoch)
	first := measureOwnedStream(t, ctx, token, scopes[1], "/owned-stream", 8443)
	second := measureOwnedStream(t, ctx, token, scopes[1], "/owned-stream", 8443)
	firstEnd, secondEnd := first.End, second.End
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastReport := time.Now()
	lastPayload := first.Bytes() + second.Bytes()
	lastProgress := time.Now()
	plateauAfterExhaustion := false
	streamsEOF := false
streamLoop:
	for firstEnd != nil || secondEnd != nil {
		select {
		case <-ctx.Done():
			t.Fatal("actual quota deadline; no native exhaustion PASS")
		case <-firstEnd:
			firstEnd = nil
		case <-secondEnd:
			secondEnd = nil
		case <-ticker.C:
			step()
			payload := first.Bytes() + second.Bytes()
			if payload > lastPayload {
				lastPayload = payload
				lastProgress = time.Now()
			}
			if read().Used >= quota && time.Since(lastProgress) >= 180*time.Second {
				plateauAfterExhaustion = true
				break streamLoop
			}
			if time.Since(lastReport) >= 30*time.Second {
				t.Logf("actual owned transfer: received=%d canonical_used=%d", first.Bytes()+second.Bytes()+prelude.Bytes(), read().Used)
				lastReport = time.Now()
			}
		}
	}
	streamsEOF = firstEnd == nil && secondEnd == nil
	if !streamsEOF {
		require.True(t, plateauAfterExhaustion, "open streams must either end or have no post-exhaustion payload for 180 seconds")
		t.Logf("actual payload plateau: no post-exhaustion bytes for 180s; client bytes=%d; remote EOF=%t", first.Bytes()+second.Bytes()+prelude.Bytes(), streamsEOF)
	}
	received := first.Bytes() + second.Bytes() + prelude.Bytes()
	ip := net.ParseIP(os.Getenv("FUSION_OWNED_STREAM_SINK_IP"))
	require.True(t, ip != nil && ip.IsPrivate())
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+net.JoinHostPort(ip.String(), "8088")+"/owned-stats", nil)
	require.NoError(t, err)
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	var stats struct {
		Sent       int64 `json:"sent"`
		CapReached bool  `json:"cap_reached"`
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&stats))
	t.Logf("actual stream result: remote_eof=%t received=%d sink_sent=%d controlled_cap_reached=%t", streamsEOF, received, stats.Sent, stats.CapReached)
	require.False(t, stats.CapReached, "receiver safety cap ended traffic; cannot label this native exhaustion")
	require.GreaterOrEqual(t, received, quota-quota/100, "early close is not quota exhaustion")
	settle()
	exhausted := read()
	t.Logf("actual settled quota: credit=%d used=%d raw=%d overrun=%d state=%s", exhausted.Credit, exhausted.Used, exhausted.Raw, exhausted.Overrun, exhausted.State)
	require.EqualValues(t, quota, exhausted.Used)
	require.GreaterOrEqual(t, exhausted.Raw, quota)
	require.Equal(t, exhausted.Raw-quota, exhausted.Overrun, "technical overrun must remain exactly accounted for diagnostics")
	require.NotEqual(t, "unknown", exhausted.State, "ambiguous old tail cannot authorize the new topup")
	probeCtx, stopProbe := context.WithTimeout(ctx, 12*time.Second)
	denied := measureOwnedStreamMode(t, probeCtx, token, scopes[1], "/owned-prelude", true, 8443)
	if denied.ConnectError != "" {
		if denied.ConnectError == "connection_refused" || denied.ConnectError == "connection_reset" || denied.ConnectError == "connection_closed_before_http" {
			t.Log("fresh exhausted VLESS attempt rejected by transport: " + denied.ConnectError)
		} else {
			t.Errorf("fresh exhausted VLESS attempt is inconclusive: transport error class=%s", denied.ConnectError)
		}
	} else {
		select {
		case <-denied.End:
		case <-probeCtx.Done():
		}
		if denied.ResponseStatus == http.StatusOK {
			t.Errorf("fresh exhausted VLESS request reached sink (HTTP 200), payload_bytes=%d/1048576", denied.Bytes())
		} else if denied.ResponseStatus == 0 {
			t.Errorf("fresh exhausted VLESS attempt has no HTTP response; payload_bytes=%d", denied.Bytes())
		} else {
			t.Logf("fresh exhausted VLESS attempt returned HTTP %d before payload", denied.ResponseStatus)
		}
		_ = denied.Close()
	}
	stopProbe()
	if os.Getenv("FUSION_AUTHORIZED_TEST_DROP_AUDIT_ONLY") == "1" {
		// The quota worker has already received a 202 from its scoped drop call,
		// but the VLESS streams remained open. On this disposable isolated user,
		// issue one explicit scoped retry to distinguish a delayed Panel/Node
		// dispatch from a persistent downstream session-termination failure.
		// This diagnostic is not used by production code and never turns a 202
		// into proof of EOF or an acceptance PASS.
		bypassNodeUUID := os.Getenv("FUSION_OWNED_TEST_BYPASS_NODE_UUID")
		require.NotEmpty(t, bypassNodeUUID, "isolated bypass Node UUID required for scoped retry diagnostic")
		require.Equal(t, first.PanelUserID, second.PanelUserID, "both streams must belong to the same isolated Panel user")
		retryStarted := time.Now()
		retryCtx, cancelRetry := context.WithTimeout(ctx, 10*time.Second)
		retryStatus, retryErr := dropOwnedPanelNodeConnections(retryCtx, token, first.PanelUserID, bypassNodeUUID)
		cancelRetry()
		require.NoError(t, retryErr, "scoped diagnostic retry must reach stock Panel")
		retryEOF := 0
		for _, stream := range []ownedStreamMeasurement{first, second} {
			select {
			case <-stream.End:
				retryEOF++
			case <-time.After(5 * time.Second):
			}
		}
		t.Logf("quota DropConnections diagnostic retry: status=%d eof_streams=%d/2 elapsed_ms=%d", retryStatus, retryEOF, time.Since(retryStarted).Milliseconds())
		_ = first.Close()
		_ = second.Close()
		t.Errorf("DropConnections audit-only run is diagnostic, not T-074 acceptance")
		return
	}
	if !streamsEOF {
		_ = first.Close()
		_ = second.Close()
	}
	quote, err := drafts.BypassQuote(ctx, pack)
	require.NoError(t, err)
	topup, err := drafts.CreateBypass(ctx, v1candidate.BypassDraftCommand{ID: uuid.NewString(), OwnerID: f.Owner, PackageID: pack, SelectionHash: quote.Hash(), Channel: "web"})
	require.NoError(t, err)
	seedCanonicalPaidJob(t, &canonicalAuthFixture{f: f, now: time.Now().UTC().Truncate(time.Microsecond)}, orderdto.ReadView{Quote: orderdto.Quote{ID: topup.ID, AmountMinor: topup.Quote.Snapshot().AmountMinor}}, f.Owner)
	// Let the actual quota runtime request/close the old generation first.
	// Direct credit may not overtake its durable native/counter barrier.
	for attempt := 0; attempt < 4; attempt++ {
		step()
		_, err = s.auth.quota.GrantPaid(ctx, topup.ID, f.Owner)
		if !errors.Is(err, v1candidate.ErrQuotaBarrier) {
			break
		}
		time.Sleep(5 * time.Second)
	}
	require.NoError(t, err)
	_, err = s.auth.quota.GrantPaid(ctx, topup.ID, f.Owner)
	require.NoError(t, err)
	topped := read()
	require.EqualValues(t, quota, topped.Credit-topped.Used, "old overrun must not debit the full new package")
	require.EqualValues(t, 2, topped.Grants)
	settle()
	restored := measureOwnedStream(t, ctx, token, scopes[1], "/owned-prelude", 8443)
	select {
	case <-restored.End:
	case <-time.After(30 * time.Second):
		t.Fatal("actual topped-up VLESS prelude did not finish")
	}
	require.EqualValues(t, 1_048_576, restored.Bytes(), "top-up must restore a full fresh VLESS transfer")
	t.Log("actual native exhaustion/restart/full topup VLESS checks complete; measured technical overrun retained, no guaranteed byte ceiling or gate promotion")
	if !streamsEOF {
		t.Errorf("stock Node stopped payload but left the already-established TCP streams without remote EOF")
	}
}
