package r1profile

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Retain only fixed diagnostic flags; Xray debug strings/credentials are discarded.
type trafficSignals struct {
	mu    sync.Mutex
	flags map[string]bool
}

func (s *trafficSignals) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flags == nil {
		s.flags = map[string]bool{}
	}
	text := strings.ToLower(string(p))
	for _, pattern := range []string{"reality", "received real certificate", "invalid connection", "failed", "connection refused", "timeout", "eof", "handshake", "config", "geosite", "geoip", "vision", "flow", "invalid user", "rejected", "accepted", "network is unreachable", "permission denied"} {
		if strings.Contains(text, pattern) {
			s.flags[pattern] = true
		}
	}
	return len(p), nil
}
func (s *trafficSignals) summary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var flags []string
	for flag := range s.flags {
		flags = append(flags, flag)
	}
	sort.Strings(flags)
	return strings.Join(flags, ",")
}

// Only the owned opt-in integration calls this helper. Neither configuration,
// credentials nor client logs leave the isolated runner; no direct fallback.
func ownedTrafficLink(t *testing.T, ctx context.Context, token, role string, scope, otherScope ownedNativeScope, feed []byte) string {
	t.Helper()
	normalizeVLESSID := func(value string) string {
		value = strings.TrimSpace(strings.Trim(value, "{}"))
		return strings.ToLower(strings.ReplaceAll(value, "-", ""))
	}
	origin := authorizedPanelBase()
	require.Equal(t, "https://panel:3443", origin, "native traffic probe must use the owned isolated Panel")
	r, err := http.NewRequestWithContext(ctx, "GET", origin+"/api/users/by-username/"+scope.Name, nil)
	require.NoError(t, err)
	r.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	require.True(t, err == nil, "owned credential lookup transport failed")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		Response struct {
			ID                                               int
			Username, Description, Tag, VlessUuid, ShortUuid string
		}
	}
	require.Equal(t, 200, resp.StatusCode)
	require.NoError(t, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v))
	require.True(t, v.Response.Username == scope.Name && v.Response.Description == scope.Marker && v.Response.Tag == "FUSION_R1_TEST" && v.Response.VlessUuid != "", "owned credential scope mismatch")
	otherReq, err := http.NewRequestWithContext(ctx, "GET", origin+"/api/users/by-username/"+otherScope.Name, nil)
	require.NoError(t, err)
	otherReq.Header.Set("Authorization", "Bearer "+token)
	otherResp, err := client.Do(otherReq)
	require.True(t, err == nil, "owned second credential lookup transport failed")
	if err != nil {
		return ""
	}
	var other struct {
		Response struct {
			ID                                               int
			Username, Description, Tag, VlessUuid, ShortUuid string
		}
	}
	require.Equal(t, 200, otherResp.StatusCode)
	require.NoError(t, json.NewDecoder(io.LimitReader(otherResp.Body, 1<<20)).Decode(&other))
	otherResp.Body.Close()
	require.True(t, other.Response.Username == otherScope.Name && other.Response.Description == otherScope.Marker && other.Response.Tag == "FUSION_R1_TEST" && other.Response.VlessUuid != "", "owned second credential scope mismatch")
	type upstreamCheck struct {
		status, links int
		matches       bool
	}
	upstreamContains := func(short, expected string) upstreamCheck {
		req, requestErr := http.NewRequestWithContext(ctx, "GET", origin+"/api/sub/"+short, nil)
		if requestErr != nil {
			return upstreamCheck{}
		}
		req.Header.Set("User-Agent", "v2rayNG/1.10.11")
		req.Header.Set("X-Hwid", "fusion-r1-device-0001")
		res, requestErr := client.Do(req)
		if requestErr != nil {
			return upstreamCheck{}
		}
		defer res.Body.Close()
		result := upstreamCheck{status: res.StatusCode}
		if res.StatusCode != 200 {
			return result
		}
		data, readErr := io.ReadAll(io.LimitReader(res.Body, 256*1024+1))
		if readErr != nil || len(data) > 256*1024 {
			return result
		}
		text := strings.TrimSpace(string(data))
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
			if decoded, decodeErr := enc.DecodeString(text); decodeErr == nil {
				text = string(decoded)
				break
			}
		}
		for _, line := range strings.Split(text, "\n") {
			u, parseErr := url.Parse(strings.TrimSpace(line))
			if parseErr == nil && u.Scheme == "vless" && u.User != nil {
				result.links++
				if normalizeVLESSID(u.User.Username()) == normalizeVLESSID(expected) {
					result.matches = true
				}
			}
		}
		return result
	}
	currentUpstream := upstreamContains(v.Response.ShortUuid, v.Response.VlessUuid)
	otherUpstream := upstreamContains(other.Response.ShortUuid, other.Response.VlessUuid)
	sdkContains := func(username, expected string) (int, bool) {
		api, apiErr := remapi.NewClient(origin, remapi.StaticToken{Token: token}, remapi.WithClient(client))
		if apiErr != nil {
			return 0, false
		}
		generated, getErr := api.SubscriptionsGetSubscriptionByUsername(ctx, remapi.SubscriptionsGetSubscriptionByUsernameParams{Username: username})
		if getErr != nil {
			return 0, false
		}
		result, ok := generated.(*remapi.SubscriptionResponse)
		if !ok {
			return 0, false
		}
		for _, link := range result.Response.Links {
			parsed, parseErr := url.Parse(link)
			if parseErr == nil && parsed.Scheme == "vless" && parsed.User != nil && normalizeVLESSID(parsed.User.Username()) == normalizeVLESSID(expected) {
				return len(result.Response.Links), true
			}
		}
		return len(result.Response.Links), false
	}
	currentSDKLinks, currentSDKMatches := sdkContains(v.Response.Username, v.Response.VlessUuid)
	otherSDKLinks, otherSDKMatches := sdkContains(other.Response.Username, other.Response.VlessUuid)
	if checkpoint := os.Getenv("FUSION_NATIVE_E2E_CHECKPOINT"); checkpoint != "" {
		credentials := []map[string]any{
			{"role": role, "panel_user_id": v.Response.ID, "vless_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(v.Response.VlessUuid)))},
			{"role": map[bool]string{true: "bypass", false: "direct"}[role == "direct"], "panel_user_id": other.Response.ID, "vless_sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(other.Response.VlessUuid)))},
		}
		raw, marshalErr := json.Marshal(map[string]any{"panel_credentials": credentials})
		require.NoError(t, marshalErr)
		require.NoError(t, os.WriteFile(checkpoint, raw, 0600))
	}
	body := strings.TrimSpace(string(feed))
	encoding := "plain"
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if raw, e := enc.DecodeString(body); e == nil {
			body = string(raw)
			encoding = "base64"
			break
		}
	}
	var profiles []struct{ Outbounds []json.RawMessage }
	jsonFeed := json.Unmarshal([]byte(body), &profiles) == nil
	jsonProfiles, vlessOutbounds := 0, 0
	if jsonFeed {
		jsonProfiles = len(profiles)
		for _, profile := range profiles {
			for _, raw := range profile.Outbounds {
				var outbound struct {
					Protocol string
					Settings struct {
						Vnext []struct{ Users []struct{ ID string } }
					}
				}
				if json.Unmarshal(raw, &outbound) == nil && outbound.Protocol == "vless" {
					vlessOutbounds++
					for _, node := range outbound.Settings.Vnext {
						for _, user := range node.Users {
							if normalizeVLESSID(user.ID) == normalizeVLESSID(v.Response.VlessUuid) {
								return string(raw)
							}
						}
					}
				}
			}
		}
	}
	validVLESSIDs, currentCredentialLinks, otherCredentialLinks := 0, 0, 0
	for _, line := range strings.Split(body, "\n") {
		u, e := url.Parse(strings.TrimSpace(line))
		if e == nil && u.Scheme == "vless" && u.User != nil {
			if _, parseErr := uuid.Parse(u.User.Username()); parseErr == nil {
				validVLESSIDs++
			}
			if normalizeVLESSID(u.User.Username()) == normalizeVLESSID(v.Response.VlessUuid) {
				currentCredentialLinks++
			}
			if normalizeVLESSID(u.User.Username()) == normalizeVLESSID(other.Response.VlessUuid) {
				otherCredentialLinks++
			}
			if normalizeVLESSID(u.User.Username()) == normalizeVLESSID(v.Response.VlessUuid) {
				return strings.TrimSpace(line)
			}
		}
	}
	// Report only shape/equality facts, never credentials, IDs, endpoints or URLs.
	t.Logf("owned feed diagnostic: encoding=%s json_array=%t profiles=%d vless_outbounds=%d requested_role_credential_links=%d other_role_credential_links=%d valid_uuid_links=%d current_panel_http=%d current_panel_links=%d current_panel_matches_user=%t other_panel_http=%d other_panel_links=%d other_panel_matches_user=%t current_sdk_links=%d current_sdk_matches_user=%t other_sdk_links=%d other_sdk_matches_user=%t short_keys_present=%t bytes=%d", encoding, jsonFeed, jsonProfiles, vlessOutbounds, currentCredentialLinks, otherCredentialLinks, validVLESSIDs, currentUpstream.status, currentUpstream.links, currentUpstream.matches, otherUpstream.status, otherUpstream.links, otherUpstream.matches, currentSDKLinks, currentSDKMatches, otherSDKLinks, otherSDKMatches, v.Response.ShortUuid != "" && other.Response.ShortUuid != "", len(body))
	t.Fatal("combined feed contains no owned VLESS link for this role")
	return ""
}

func runOwnedTraffic(t *testing.T, ctx context.Context, link string) bool {
	t.Helper()
	var outbound map[string]any
	if strings.HasPrefix(strings.TrimSpace(link), "{") {
		require.NoError(t, json.Unmarshal([]byte(link), &outbound))
	} else {
		u, err := url.Parse(link)
		require.True(t, err == nil && u.Scheme == "vless" && u.User != nil, "owned VLESS configuration unavailable")
		q := u.Query()
		fp := q.Get("fp")
		if fp == "" {
			fp = "chrome"
		}
		port, err := strconv.Atoi(u.Port())
		require.True(t, err == nil && port > 0 && port <= 65535, "invalid owned destination port")
		outbound = map[string]any{"protocol": "vless", "settings": map[string]any{"vnext": []any{map[string]any{"address": u.Hostname(), "port": port, "users": []any{map[string]any{"id": u.User.Username(), "encryption": "none", "flow": q.Get("flow")}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{"serverName": q.Get("sni"), "fingerprint": fp, "publicKey": q.Get("pbk"), "shortId": q.Get("sid"), "spiderX": q.Get("spx")}}}
		if q.Get("security") == "none" {
			outbound["streamSettings"] = map[string]any{"network": "tcp", "security": "none"}
		}
	}
	require.Equal(t, "vless", outbound["protocol"])
	settings, ok := outbound["settings"].(map[string]any)
	require.True(t, ok, "owned outbound settings missing")
	nodes, ok := settings["vnext"].([]any)
	require.True(t, ok && len(nodes) == 1, "one owned endpoint required")
	node, ok := nodes[0].(map[string]any)
	require.True(t, ok, "owned endpoint invalid")
	host, ok := node["address"].(string)
	require.True(t, ok, "owned destination missing")
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	require.True(t, err == nil, "owned destination lookup failed")
	destination := ""
	ownedNodeIPs := map[string]bool{}
	for _, raw := range strings.Split(os.Getenv("FUSION_OWNED_TEST_NODE_IPS"), ",") {
		if ip := net.ParseIP(strings.TrimSpace(raw)); ip != nil && ip.IsPrivate() {
			ownedNodeIPs[ip.String()] = true
		}
	}
	if len(ownedNodeIPs) > 0 {
		for _, ip := range ips {
			if ownedNodeIPs[ip.String()] {
				destination = ip.String()
				break
			}
		}
	} else {
		for _, ip := range ips {
			if ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
				destination = ip.String()
				break
			}
		}
	}
	require.True(t, destination != "", "owned destination must resolve to a public address")
	node["address"] = destination
	endpoint, probeErr := net.DialTimeout("tcp", net.JoinHostPort(destination, fmt.Sprint(node["port"])), 2*time.Second)
	if probeErr != nil {
		t.Log("owned endpoint public TCP unreachable")
		return false
	}
	endpoint.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	localPort := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())
	cfg := map[string]any{"log": map[string]any{"loglevel": "debug"}, "inbounds": []any{map[string]any{"listen": "127.0.0.1", "port": localPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": false}}}, "outbounds": []any{outbound}}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	call, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(call, "/checks/xray", "run", "-c", "stdin:")
	cmd.Env = []string{"GOMAXPROCS=1", "GOMEMLIMIT=64MiB", "HOME=/work", "TMPDIR=/work"}
	cmd.Stdin = strings.NewReader(string(raw))
	var signals trafficSignals
	cmd.Stdout = &signals
	cmd.Stderr = &signals
	require.NoError(t, cmd.Start(), "pinned Xray client could not start")
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	ready := false
	for i := 0; i < 30; i++ {
		conn, e := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if e == nil {
			conn.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Log("client listener unavailable; flags=" + signals.summary())
		return false
	}
	proxyURL := &url.URL{Scheme: "socks5h", Host: address}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSHandshakeTimeout: 5 * time.Second, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 8 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	targetURL, expectedBody := "https://example.com/", "Example Domain"
	if local := os.Getenv("FUSION_OWNED_TRAFFIC_TEST_URL"); local != "" {
		u, parseErr := url.Parse(local)
		require.NoError(t, parseErr)
		ip := net.ParseIP(u.Hostname())
		require.True(t, u.Scheme == "http" && ip != nil && ip.IsPrivate() && u.Port() == "8088" && u.Path == "/owned-once", "owned traffic fixture must be the isolated private sink")
		targetURL, expectedBody = local, "owned-t074-vless"
	}
	for attempt := 0; attempt < 2; attempt++ {
		r, err := http.NewRequestWithContext(call, "GET", targetURL, nil)
		require.NoError(t, err)
		resp, err := client.Do(r)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16385))
			resp.Body.Close()
			if readErr == nil && resp.StatusCode == 200 && len(body) <= 16384 && strings.Contains(string(body), expectedBody) {
				return true
			}
			t.Logf("owned tunnel response status=%d expected_body=%t", resp.StatusCode, strings.Contains(string(body), "Example Domain"))
		} else {
			cause := err
			if u, ok := err.(*url.Error); ok {
				cause = u.Err
			}
			t.Logf("owned tunnel HTTPS error class: %T; flags=%s", cause, signals.summary())
		}
		if attempt == 0 {
			time.Sleep(2 * time.Second)
		}
	}
	return false
}

func ownedPanelFeedRefused(t *testing.T, ctx context.Context, token string, scope ownedNativeScope, hwid string) bool {
	t.Helper()
	require.Equal(t, "https://panel:3443", authorizedPanelBase(), "owned feed probe requires isolated Panel")
	r, err := http.NewRequestWithContext(ctx, "GET", authorizedPanelBase()+"/api/users/by-username/"+scope.Name, nil)
	require.NoError(t, err)
	r.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(r)
	require.True(t, err == nil, "owned Panel metadata unavailable")
	defer resp.Body.Close()
	var v struct {
		Response struct{ Username, Description, Tag, VlessUuid, ShortUuid string }
	}
	require.NoError(t, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v))
	require.True(t, v.Response.Username == scope.Name && v.Response.Description == scope.Marker && v.Response.Tag == "FUSION_R1_TEST" && v.Response.ShortUuid != "" && v.Response.VlessUuid != "", "owned public subscription scope mismatch")
	r, err = http.NewRequestWithContext(ctx, "GET", authorizedPanelBase()+"/api/sub/"+url.PathEscape(v.Response.ShortUuid), nil)
	require.NoError(t, err)
	r.Header.Set("User-Agent", "v2rayNG/1.10.11")
	r.Header.Set("X-Hwid", hwid)
	response, err := client.Do(r)
	require.True(t, err == nil, "owned public subscription transport unavailable")
	defer response.Body.Close()
	require.True(t, response.StatusCode == 200 || response.StatusCode == 403, "public subscription result is inconclusive")
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	require.NoError(t, err)
	if raw, e := base64.StdEncoding.DecodeString(strings.TrimSpace(string(body))); e == nil {
		body = raw
	}
	return !strings.Contains(string(body), v.Response.VlessUuid)
}
