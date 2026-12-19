package r1profile

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
)

type cutoverRoute struct {
	IP   string
	Port int
}

type cutoverCredential struct {
	Remote, Key, Status, Expiry string
	Devices                     int
}

func readCutoverCredential(t *testing.T, ctx context.Context, db *sql.DB, owner, mode, token string) cutoverCredential {
	t.Helper()
	var c cutoverCredential
	require.NoError(t, db.QueryRowContext(ctx, `SELECT remote_ref FROM remote_identities
		WHERE user_id=$1 AND mode=$2 AND state='current'`, owner, mode).Scan(&c.Remote))
	id, err := strconv.ParseInt(c.Remote, 10, 64)
	require.NoError(t, err)
	require.Positive(t, id)
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://panel:3443/api/users/"+strconv.FormatInt(id, 10), nil)
	require.NoError(t, err)
	r.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, 200, resp.StatusCode)
	var data struct {
		Response struct {
			ID                          int64
			VlessUUID, Status, ExpireAt string
			HwidDeviceLimit             int
		}
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data))
	require.Equal(t, id, data.Response.ID)
	_, err = uuid.Parse(data.Response.VlessUUID)
	require.NoError(t, err, "owned Panel account must expose a valid VLESS credential")
	c.Key, c.Status, c.Expiry, c.Devices = data.Response.VlessUUID, data.Response.Status, data.Response.ExpireAt, data.Response.HwidDeviceLimit
	return c
}

func probeCutoverVLESS(t *testing.T, ctx context.Context, route cutoverRoute, key string) bool {
	t.Helper()
	ip, sink := net.ParseIP(route.IP), net.ParseIP(os.Getenv("FUSION_T042_SINK_IP"))
	require.True(t, ip != nil && ip.IsPrivate() && sink != nil && sink.IsPrivate() && !ip.Equal(sink))
	require.Contains(t, []int{10001, 10002}, route.Port)
	local, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := local.Addr().(*net.TCPAddr).Port
	require.NoError(t, local.Close())
	type fields = map[string]any
	reality := fields{"serverName": os.Getenv("FUSION_T042_SNI"), "fingerprint": "firefox", "publicKey": os.Getenv("FUSION_T042_PBK"), "shortId": os.Getenv("FUSION_T042_SID")}
	server := fields{"address": route.IP, "port": route.Port, "users": []fields{{"id": key, "encryption": "none", "flow": "xtls-rprx-vision"}}}
	cfg := fields{"log": fields{"loglevel": "none"},
		"inbounds":  []fields{{"listen": "127.0.0.1", "port": port, "protocol": "socks"}},
		"outbounds": []fields{{"protocol": "vless", "settings": fields{"vnext": []fields{server}}, "streamSettings": fields{"network": "raw", "security": "reality", "realitySettings": reality}}},
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, "/work/xray", "run", "-c", "stdin:")
	cmd.Stdin = bytes.NewReader(raw)
	require.NoError(t, cmd.Start())
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 3*time.Second, 50*time.Millisecond, "local Xray client did not start")
	tr := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "socks5h", Host: addr}), DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(sink.String(), "18081")+"/owned-t042-sink", nil)
	require.NoError(t, err)
	resp, err := (&http.Client{Timeout: 3 * time.Second, Transport: tr}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	return err == nil && resp.StatusCode == 200 && string(body) == strings.Repeat("x", 65536)
}

func verifyOwnedCredentialCutover(t *testing.T, ctx context.Context, db *sql.DB, owner string, started *Startup, token string) {
	t.Helper()
	var routes map[string]cutoverRoute
	require.NoError(t, json.Unmarshal([]byte(os.Getenv("FUSION_T042_ROUTES")), &routes))
	require.Len(t, routes, 2)
	modes := []string{"ordinary", "bypass"}
	old := map[string]cutoverCredential{}
	for _, mode := range modes {
		old[mode] = readCutoverCredential(t, ctx, db, owner, mode, token)
		require.Equal(t, "ACTIVE", old[mode].Status)
		require.True(t, probeCutoverVLESS(t, ctx, routes[mode], old[mode].Key), "cached %s credential must work before revoke", mode)
	}
	type quotaBalance struct{ Credited, Used int64 }
	readBalance := func() quotaBalance {
		var q quotaBalance
		require.NoError(t, db.QueryRowContext(ctx, `SELECT credited_bytes,billable_used_bytes FROM bypass_accounts WHERE user_id=$1`, owner).Scan(&q.Credited, &q.Used))
		return q
	}
	require.Eventually(t, func() bool {
		_ = started.scheduler.RunR1Once(ctx)
		return readBalance().Used > 0
	}, 45*time.Second, time.Second, "actual bypass bytes must reach the ledger before revoke")
	before := readBalance()
	require.Greater(t, before.Credited, before.Used)

	adminRequest := func(path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		r := httptest.NewRequest(http.MethodPost, "https://admin.example.test"+path, bytes.NewReader(raw)).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		started.handler().ServeHTTP(w, r)
		return w
	}
	login := func(name, role string) *http.Cookie {
		password := uuid.NewString()
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `INSERT INTO admin_users(login,password_hash,role) VALUES($1,$2,$3)`, name, string(hash), role)
		require.NoError(t, err)
		w := adminRequest("/api/admin/login", map[string]string{"login": name, "password": password}, nil)
		require.Equal(t, 200, w.Code)
		require.NotEmpty(t, w.Result().Cookies())
		return w.Result().Cookies()[0]
	}
	admin := login("t042-owner", "admin")
	moderator := login("t042-moderator", "moderator")
	var revision int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT revision FROM users WHERE id=$1`, owner).Scan(&revision))
	revokeID := uuid.NewString()
	request := v1candidate.OwnerOperationCommand{ID: revokeID, Action: "revoke_request", OwnerID: owner, Reason: "owned_cutover", Revision: revision}
	require.Equal(t, 403, adminRequest("/api/admin/operations", request, moderator).Code)
	require.Equal(t, 200, adminRequest("/api/admin/operations", request, admin).Code)
	command := func(action string) v1candidate.OwnerOperationCommand {
		c := v1candidate.OwnerOperationCommand{ID: uuid.NewString(), Action: action, OwnerID: owner, RevokeID: revokeID, Reason: "owned_cutover"}
		if action == "revoke_counter" {
			c.Reference = "owned_stock_counter"
		}
		return c
	}
	retire := command("revoke_retire")
	require.NotEqual(t, 200, adminRequest("/api/admin/operations", retire, admin).Code, "request alone is not a completed native disable")
	waitOperation := func(c v1candidate.OwnerOperationCommand) {
		for deadline := time.Now().Add(45 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
			_ = started.scheduler.RunR1Once(ctx)
			if adminRequest("/api/admin/operations", c, admin).Code == 200 {
				return
			}
		}
		t.Fatalf("owned %s command did not converge", c.Action)
	}
	waitOperation(retire)
	for _, mode := range modes {
		require.False(t, probeCutoverVLESS(t, ctx, routes[mode], old[mode].Key), "old %s credential must be rejected", mode)
	}
	settled := readBalance()
	require.Equal(t, before.Credited, settled.Credited)
	require.GreaterOrEqual(t, settled.Used, before.Used)
	reissue := command("revoke_reissue")
	waitOperation(reissue)
	counter := command("revoke_counter")
	waitOperation(counter)
	require.Equal(t, 200, adminRequest("/api/admin/operations", counter, admin).Code, "counter replay")
	require.Equal(t, 200, adminRequest("/api/admin/operations", reissue, admin).Code, "reissue replay")
	require.Equal(t, settled, readBalance(), "new credentials must not discard existing accounted bytes")

	require.Eventually(t, func() bool {
		_ = started.scheduler.RunR1Once(ctx)
		w := adminRequest("/api/admin/operations", command("revoke_case"), admin)
		var state v1candidate.OwnerOperationResult
		return w.Code == 200 && json.Unmarshal(w.Body.Bytes(), &state) == nil && state.Case != nil && state.Case.State == "applied"
	}, 45*time.Second, time.Second, "admin case must reflect both applied projections and reopened counter")
	for _, mode := range modes {
		fresh := readCutoverCredential(t, ctx, db, owner, mode, token)
		require.Equal(t, "ACTIVE", fresh.Status)
		require.True(t, fresh.Remote != old[mode].Remote && fresh.Key != old[mode].Key, "replacement %s must have new credentials", mode)
		require.Equal(t, old[mode].Expiry, fresh.Expiry)
		require.Equal(t, old[mode].Devices, fresh.Devices)
		require.True(t, probeCutoverVLESS(t, ctx, routes[mode], fresh.Key), "new %s credential must work", mode)
		require.False(t, probeCutoverVLESS(t, ctx, routes[mode], old[mode].Key), "old %s credential must remain denied on the working route", mode)
	}
	t.Log("owned admin revoke/reissue: ordinary and bypass pass; old credentials denied, limit and expiry unchanged, accounted traffic preserved")
}
