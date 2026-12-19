package r1profile

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type ownedStreamDiagnostic struct {
	mu    sync.Mutex
	flags map[string]bool
}

func (d *ownedStreamDiagnostic) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.flags == nil {
		d.flags = map[string]bool{}
	}
	text := strings.ToLower(string(p))
	for _, flag := range []string{"failed to dial", "connection refused", "timeout", "handshake", "invalid user", "invalid connection", "network is unreachable", "reality", "vision", "flow", "access denied", "eof"} {
		if strings.Contains(text, flag) {
			d.flags[flag] = true
		}
	}
	return len(p), nil
}
func (d *ownedStreamDiagnostic) summary() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	flags := make([]string, 0, len(d.flags))
	for flag := range d.flags {
		flags = append(flags, flag)
	}
	sort.Strings(flags)
	return strings.Join(flags, ",")
}

// Opt-in capability probe, restricted to the isolated vendor lab and the newly
// provisioned identity. No existing user's credentials or Node config changes.
type ownedStreamMeasurement struct {
	Bytes          func() int64
	End            <-chan time.Time
	Close          func() error
	Wait           func(time.Time) time.Time
	ResponseStatus int
	ConnectError   string
	PanelUserID    int
}

// dropOwnedPanelNodeConnections requests a stock Panel connection drop scoped
// to one freshly-created test user and one isolated Node. A 202 is only
// acceptance; callers must still observe EOF on the already-open VLESS stream.
func dropOwnedPanelNodeConnections(ctx context.Context, token string, userID int, nodeUUID string) (int, error) {
	parsed, err := uuid.Parse(nodeUUID)
	if err != nil || userID <= 0 {
		return 0, errors.New("owned_drop_scope")
	}
	body, err := json.Marshal(map[string]any{
		"dropBy":      map[string]any{"by": "userIds", "userIds": []int{userID}},
		"targetNodes": map[string]any{"target": "specificNodes", "nodeUuids": []string{parsed.String()}},
	})
	if err != nil {
		return 0, errors.New("owned_drop_body")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authorizedPanelBase()+"/api/connections/drop", strings.NewReader(string(body)))
	if err != nil {
		return 0, errors.New("owned_drop_request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return 0, errors.New("owned_drop_transport")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

func startOwnedStreamProbe(t *testing.T, ctx context.Context, token string, scope ownedNativeScope, ports ...int) func(time.Time) time.Time {
	t.Helper()
	return measureOwnedStream(t, ctx, token, scope, "", ports...).Wait
}

func measureOwnedStream(t *testing.T, ctx context.Context, token string, scope ownedNativeScope, path string, ports ...int) ownedStreamMeasurement {
	return measureOwnedStreamMode(t, ctx, token, scope, path, false, ports...)
}

// measureOwnedStreamMode permits an expected native-quota refusal so the
// exhaustion acceptance can record the refusal and continue through top-up.
func measureOwnedStreamMode(t *testing.T, ctx context.Context, token string, scope ownedNativeScope, path string, allowRefusal bool, ports ...int) ownedStreamMeasurement {
	t.Helper()
	require.Equal(t, "https://panel:3443", authorizedPanelBase())
	nodeIP, runnerIP := net.ParseIP(os.Getenv("FUSION_OWNED_STREAM_NODE_IP")), net.ParseIP(os.Getenv("FUSION_OWNED_STREAM_RUNNER_IP"))
	require.True(t, nodeIP != nil && nodeIP.IsPrivate() && runnerIP != nil && runnerIP.IsPrivate(), "isolated lab IPs required")
	nodePort := 10002
	if len(ports) == 1 && os.Getenv("FUSION_OWNED_STREAM_DIRECT_NODE_IP") != "" {
		switch ports[0] {
		case 7443:
			directIP := net.ParseIP(os.Getenv("FUSION_OWNED_STREAM_DIRECT_NODE_IP"))
			require.True(t, directIP != nil && directIP.IsPrivate(), "isolated direct Node IP required")
			nodeIP, nodePort = directIP, 10001
		case 8443:
			nodePort = 10002
		}
	}
	request, err := http.NewRequestWithContext(ctx, "GET", authorizedPanelBase()+"/api/users/by-username/"+scope.Name, nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	require.Equal(t, 200, response.StatusCode)
	var user struct {
		Response struct {
			ID                                            int
			Username, Description, Tag, VlessUuid, Status string
			ExpireAt                                      time.Time
			TrafficLimitBytes                             int64
		}
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&user))
	require.True(t, user.Response.Username == scope.Name && user.Response.Description == scope.Marker && user.Response.Tag == "FUSION_R1_TEST" && user.Response.VlessUuid != "", "new owned credential scope required")
	if allowRefusal {
		require.Equal(t, "DISABLED", user.Response.Status, "exhausted native account must be disabled before fresh-stream probe")
	} else {
		require.Equal(t, "ACTIVE", user.Response.Status, "probe requires actual active Panel account")
	}
	require.True(t, user.Response.ExpireAt.After(time.Now()))
	t.Logf("owned Panel account ACTIVE, future expiry, native quota bytes=%d", user.Response.TrafficLimitBytes)
	sink := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		for {
			if _, err := io.WriteString(w, strings.Repeat("x", 64)); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}))
	listener, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	sink.Listener = listener
	sink.Start()
	t.Cleanup(sink.Close)
	sinkURL := "http://" + net.JoinHostPort(runnerIP.String(), strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)) + "/owned-stream"
	if value := os.Getenv("FUSION_OWNED_STREAM_SINK_IP"); value != "" {
		ip := net.ParseIP(value)
		require.True(t, ip != nil && ip.IsPrivate() && !ip.Equal(runnerIP) && !ip.Equal(nodeIP), "separate owned sink required")
		sinkURL = "http://" + net.JoinHostPort(ip.String(), "8088") + "/owned-stream"
	}
	if path != "" {
		require.Contains(t, []string{"/owned-prelude", "/owned-stream"}, path)
		require.NotEmpty(t, os.Getenv("FUSION_OWNED_STREAM_SINK_IP"))
		sinkURL = strings.TrimSuffix(sinkURL, "/owned-stream") + path
	}
	checkpoint, _ := json.Marshal(map[string]string{"url": sinkURL, "owned_credential": user.Response.VlessUuid})
	require.NoError(t, os.WriteFile("/work/stream-sink.json", checkpoint, 0600))
	local, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := local.Addr().(*net.TCPAddr).Port
	require.NoError(t, local.Close())
	cfg := map[string]any{"log": map[string]any{"loglevel": "debug"}, "inbounds": []any{map[string]any{"listen": "127.0.0.1", "port": port, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": false}}}, "outbounds": []any{map[string]any{"protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": nodeIP.String(), "port": nodePort, "users": []any{map[string]any{"id": user.Response.VlessUuid, "encryption": "none"}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}}}}
	if os.Getenv("FUSION_OWNED_STREAM_SECURITY") == "reality" {
		port, e := strconv.Atoi(os.Getenv("FUSION_OWNED_STREAM_PORT"))
		require.NoError(t, e)
		if len(ports) > 0 {
			require.Len(t, ports, 1)
			require.Contains(t, []int{7443, 8443}, ports[0])
			port = ports[0]
		}
		require.Contains(t, []int{7443, 8443}, port)
		outbound := cfg["outbounds"].([]any)[0].(map[string]any)
		node := outbound["settings"].(map[string]any)["vnext"].([]any)[0].(map[string]any)
		node["port"] = port
		node["users"].([]any)[0].(map[string]any)["flow"] = "xtls-rprx-vision"
		sni, pbk, sid := os.Getenv("FUSION_OWNED_STREAM_SNI"), os.Getenv("FUSION_OWNED_STREAM_PBK"), os.Getenv("FUSION_OWNED_STREAM_SID")
		require.NotEmpty(t, sni)
		require.NotEmpty(t, pbk)
		require.NotEmpty(t, sid)
		outbound["streamSettings"] = map[string]any{"network": "raw", "security": "reality", "realitySettings": map[string]any{"serverName": sni, "fingerprint": "firefox", "publicKey": pbk, "shortId": sid}}
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	cmd := exec.CommandContext(ctx, "/checks/xray", "run", "-c", "stdin:")
	cmd.Stdin = strings.NewReader(string(raw))
	var signals ownedStreamDiagnostic
	cmd.Stdout = &signals
	cmd.Stderr = &signals
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	require.Eventually(t, func() bool {
		conn, e := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if e != nil {
			return false
		}
		conn.Close()
		return true
	}, 3*time.Second, 50*time.Millisecond)
	proxy := &url.URL{Scheme: "socks5h", Host: address}
	transport := &http.Transport{Proxy: http.ProxyURL(proxy), ResponseHeaderTimeout: 6 * time.Second, DisableKeepAlives: true}
	t.Cleanup(transport.CloseIdleConnections)
	streamRequest, err := http.NewRequestWithContext(ctx, "GET", sinkURL, nil)
	require.NoError(t, err)
	var stream *http.Response
	for attempt := 0; attempt < 4; attempt++ {
		stream, err = (&http.Client{Transport: transport}).Do(streamRequest.Clone(ctx))
		if err == nil {
			break
		}
		if attempt < 3 {
			time.Sleep(2 * time.Second)
		}
	}
	if err != nil {
		t.Logf("owned stream client diagnostic flags: transport=%s xray_flags=%s", ownedTransportErrorClass(err), signals.summary())
		if allowRefusal {
			return ownedStreamMeasurement{ConnectError: ownedTransportErrorClass(err)}
		}
	}
	require.NoError(t, err, "actual owned VLESS stream must connect before any disable")
	if stream.StatusCode != 200 && allowRefusal {
		stream.Body.Close()
		return ownedStreamMeasurement{ResponseStatus: stream.StatusCode, ConnectError: "http_status"}
	}
	require.Equal(t, 200, stream.StatusCode)
	t.Cleanup(func() { _ = stream.Body.Close() })
	var bytes atomic.Int64
	ended := make(chan time.Time, 1)
	go func() {
		defer func() { ended <- time.Now() }()
		buf := make([]byte, 1024)
		for {
			n, e := stream.Body.Read(buf)
			bytes.Add(int64(n))
			if e != nil {
				return
			}
		}
	}()
	require.Eventually(t, func() bool { return bytes.Load() >= 128 }, 3*time.Second, 50*time.Millisecond)
	t.Log("actual owned VLESS bypass stream established before disable; no direct HTTP fallback")
	waitForStop := func(sourceAt time.Time) time.Time {
		before := bytes.Load()
		remaining := time.Until(sourceAt.Add(180 * time.Second))
		require.Positive(t, remaining)
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case endedAt := <-ended:
			require.False(t, endedAt.Before(sourceAt), "stream must remain open until the source disable")
			t.Logf("actual existing owned VLESS stream stopped: trigger_to_eof_ms=%d received_bytes=%d", endedAt.Sub(sourceAt).Milliseconds(), bytes.Load())
			return endedAt
		case <-timer.C:
			t.Errorf("stock Node stream did not end within 180 seconds after source disable; received additional bytes=%d (no terminal/containment PASS)", bytes.Load()-before)
			return time.Time{}
		}
	}
	return ownedStreamMeasurement{Bytes: bytes.Load, End: ended, Close: stream.Body.Close, Wait: waitForStop, ResponseStatus: stream.StatusCode, PanelUserID: user.Response.ID}
}

func ownedTransportErrorClass(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection_refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection_reset"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		// The client.Do failure occurs before any HTTP response/body exists;
		// EOF here is an explicit transport close, not a successful response.
		return "connection_closed_before_http"
	default:
		return "other_transport"
	}
}

func TestOwnedTransportErrorClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "refused", err: &url.Error{Op: "Get", URL: "http://owned.invalid", Err: syscall.ECONNREFUSED}, want: "connection_refused"},
		{name: "reset", err: &url.Error{Op: "Get", URL: "http://owned.invalid", Err: syscall.ECONNRESET}, want: "connection_reset"},
		{name: "eof_before_http", err: &url.Error{Op: "Get", URL: "http://owned.invalid", Err: io.EOF}, want: "connection_closed_before_http"},
		{name: "unexpected_eof_before_http", err: &url.Error{Op: "Get", URL: "http://owned.invalid", Err: io.ErrUnexpectedEOF}, want: "connection_closed_before_http"},
		{name: "unknown", err: errors.New("synthetic transport failure"), want: "other_transport"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ownedTransportErrorClass(tc.err))
		})
	}
}
