package r1profile

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
)

// Mutates only a freshly created squad on the isolated vendor lab. Neither the
// working source profile nor any existing Node/squad/user is changed.
func runOwnedInboundDrift(t *testing.T, ctx context.Context, started *Startup, db *sql.DB, owner, token, direct, bypass string, scope ownedNativeScope) {
	t.Helper()
	require.Equal(t, "https://panel:3443", authorizedPanelBase())
	call := func(method, path string, body any) map[string]any {
		t.Helper()
		var payload io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			payload = bytes.NewReader(raw)
		}
		requestCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(requestCtx, method, authorizedPanelBase()+path, payload)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		require.NoError(t, err)
		defer res.Body.Close()
		if res.StatusCode != 200 {
			raw, _ := io.ReadAll(io.LimitReader(res.Body, 512))
			t.Logf("owned squad API %s status=%d response=%s", method, res.StatusCode, string(raw))
		}
		require.Equal(t, 200, res.StatusCode)
		var out struct{ Response map[string]any }
		require.NoError(t, json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out))
		return out.Response
	}
	var sourceBefore string
	snapshot := func() string {
		t.Helper()
		var x string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(jsonb_build_object('starts_at',starts_at,'ends_at',ends_at,'policy',policy_snapshot) ORDER BY id),'[]')::text FROM access_periods WHERE user_id=$1`, owner).Scan(&x))
		return x
	}
	sourceBefore = snapshot()
	currentSquad := os.Getenv("FUSION_OWNED_DRIFT_CURRENT_SQUAD")
	require.NotEmpty(t, currentSquad)
	require.NotEqual(t, direct, currentSquad)
	policy, _ := json.Marshal(map[string]any{"squad_uuids": []string{currentSquad}})
	_, err := db.ExecContext(ctx, `UPDATE product_policy SET ordinary_policy=$1,revision=revision+1`, string(policy))
	require.NoError(t, err)
	require.NoError(t, started.scheduler.RunR1Once(ctx))
	d, b := call("GET", "/api/internal-squads/"+direct, nil), call("GET", "/api/internal-squads/"+bypass, nil)
	require.True(t, strings.HasPrefix(d["name"].(string), "t036_") || strings.HasPrefix(d["name"].(string), "owned_direct_"))
	require.True(t, strings.HasPrefix(b["name"].(string), "t036_") || strings.HasPrefix(b["name"].(string), "owned_bypass_"))
	ids := func(s map[string]any) []string {
		out := []string{}
		for _, v := range s["inbounds"].([]any) {
			out = append(out, v.(map[string]any)["uuid"].(string))
		}
		return out
	}
	ordinaryIDs, bypassIDs := ids(d), ids(b)
	require.Len(t, ordinaryIDs, 1)
	require.Len(t, bypassIDs, 1)
	require.NotEqual(t, ordinaryIDs[0], bypassIDs[0])
	original := append([]string(nil), ordinaryIDs...)
	restored := false
	t.Cleanup(func() {
		if !restored {
			call("PATCH", "/api/internal-squads", map[string]any{"uuid": direct, "inbounds": original})
		}
	})
	// Deliberately do not audit between the external drift and the baseline
	// connection: the test must begin with an actual already-open leaked path.
	driftAt := time.Now()
	call("PATCH", "/api/internal-squads", map[string]any{"uuid": direct, "inbounds": append(ordinaryIDs, bypassIDs...)})
	observe := startOwnedStreamProbe(t, ctx, token, scope)
	sourceAt := time.Now()
	require.NoError(t, started.scheduler.RunR1Once(ctx))
	var quarantined int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM inbound_policy_checks WHERE state<>'clear'`).Scan(&quarantined))
	disabled := ownedNativeDisabled(ctx, token, scope)
	if !disabled {
		rows, err := db.QueryContext(ctx, `SELECT r.mode,p.phase,(p.desired->>'policy_blocked')::boolean,(p.desired->'native'->>'enabled')::boolean,p.desired_generation,p.applied_generation,coalesce(p.last_safe_error,''),p.next_attempt_at<=clock_timestamp() FROM vpn_projection p JOIN remote_identities r ON r.id=p.identity_id WHERE r.user_id=$1 ORDER BY r.mode`, owner)
		require.NoError(t, err)
		for rows.Next() {
			var mode, phase, safeError string
			var blocked, enabled, due bool
			var desired, applied int64
			require.NoError(t, rows.Scan(&mode, &phase, &blocked, &enabled, &desired, &applied, &safeError, &due))
			t.Logf("owned drift queue: mode=%s phase=%s blocked=%t enabled=%t generation=%d/%d error=%s due=%t", mode, phase, blocked, enabled, desired, applied, safeError, due)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
	}
	// Use the existing worker's normal cadence and admission budget. This is
	// durable queue processing, never a direct replay of an unknown native RPC.
	for !disabled && time.Since(sourceAt) < 175*time.Second {
		time.Sleep(5 * time.Second)
		require.NoError(t, started.scheduler.RunR1Once(ctx))
		disabled = ownedNativeDisabled(ctx, token, scope)
	}
	require.True(t, disabled, "drift must disable the affected owned identity in actual Panel within the bounded worker window")
	endedAt := observe(sourceAt)
	require.False(t, endedAt.IsZero())
	var auditedAt time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*),min(checked_at) FROM inbound_policy_checks WHERE state='quarantined' AND reason='shared_inbound'`).Scan(&quarantined, &auditedAt))
	require.Positive(t, quarantined, "frozen policy outside current catalogue must be audited")
	require.False(t, endedAt.Before(auditedAt), "an unrelated disconnect before the audit is not containment proof")
	t.Logf("actual drift stop measurements: drift_to_eof_ms=%d audit_to_eof_ms=%d", endedAt.Sub(driftAt).Milliseconds(), endedAt.Sub(auditedAt).Milliseconds())
	require.Equal(t, sourceBefore, snapshot(), "drift cannot erase or shorten source periods")
	t.Log("actual external squad drift -> canonical audit -> owned direct UUID removed from bypass data plane; existing stream stop measured")
	call("PATCH", "/api/internal-squads", map[string]any{"uuid": direct, "inbounds": original})
	restored = true
	var blocked int
	active := false
	repairAt := time.Now()
	for time.Since(repairAt) < 120*time.Second {
		err := started.scheduler.RunR1Once(ctx)
		require.True(t, err == nil || errors.Is(err, v1candidate.ErrInboundUnsafe), "only the still-cached quarantine may defer repair: %v", err)
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM inbound_policy_checks WHERE state<>'clear'`).Scan(&blocked))
		u := call("GET", "/api/users/by-username/"+scope.Name, nil)
		require.Equal(t, scope.Name, u["username"])
		require.Equal(t, scope.Marker, u["description"])
		active = u["status"] == "ACTIVE"
		if blocked == 0 && active {
			break
		}
		time.Sleep(5 * time.Second)
	}
	require.Equal(t, sourceBefore, snapshot(), "repair cannot rewrite frozen source rights")
	require.Zero(t, blocked, "repair restores policy safety for sales")
	require.True(t, active, "repair must restore the actual owned native account")
	t.Log("owned squad restored; canonical audit/reconciliation completed without altering paid source durations")
}
