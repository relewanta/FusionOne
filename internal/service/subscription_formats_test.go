package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/config"
	"strings"
	"testing"
)

func xraySubscriptionFixture(name, key string) []byte {
	return []byte(fmt.Sprintf(`{"remarks":%q,"dns":{"servers":["https://dns.example.test/dns-query"]},"routing":{"domainStrategy":"IPIfNonMatch","rules":[{"type":"field","domain":["domain:example.test"],"outboundTag":"PROXY"}]},"outbounds":[{"tag":"PROXY","protocol":"vless","settings":{"vnext":[{"address":"same-node.example.test","port":443,"users":[{"id":%q,"encryption":"none"}]}]},"streamSettings":{"network":"xhttp","security":"tls","xhttpSettings":{"path":"/rollup/v7","extra":{"xmux":{"maxConcurrency":8}}}}},{"tag":"DIRECT","protocol":"freedom"}],"custom":{"largeInteger":9007199254740993,"uri":"https://example.test/<test>"}}`, name, key))
}
func TestMergeSubscriptionJSONPreservesCompleteProfiles(t *testing.T) {
	direct, bypass := xraySubscriptionFixture("Прямой", "direct-key"), xraySubscriptionFixture("Обход", "bypass-key")
	body, kind, err := MergeSubscriptionContent(append([]byte("["), append(direct, ']')...), bypass)
	require.NoError(t, err)
	require.Equal(t, "application/json; charset=utf-8", kind)
	var profiles []json.RawMessage
	require.NoError(t, json.Unmarshal(body, &profiles))
	require.Len(t, profiles, 2)
	require.JSONEq(t, string(direct), string(profiles[0]))
	require.JSONEq(t, string(bypass), string(profiles[1]))
	require.Contains(t, string(body), "9007199254740993", "numbers must not round through float64")
	require.Contains(t, string(body), "/rollup/v7")
	require.Contains(t, string(body), "direct-key")
	require.Contains(t, string(body), "bypass-key")
	// Do not deduplicate by remarks, server address, tag, or transport.
	duplicateNames := xraySubscriptionFixture("Прямой", "other-key")
	body, _, err = MergeSubscriptionContent(direct, duplicateNames)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(body, &profiles))
	require.Len(t, profiles, 2)
	// When a quota expires, only the main source remains; no profile is rebuilt.
	body, kind, err = MergeSubscriptionContent(direct)
	require.NoError(t, err)
	require.Equal(t, direct, body)
	require.Equal(t, "application/json; charset=utf-8", kind)
}
func TestMergeSubscriptionFormatSelection(t *testing.T) {
	direct := "vless://direct@direct.example.test:443#Direct\n"
	bypass := "vless://bypass@relay.example.test:443#Bypass\n"
	encoded := []byte(base64.StdEncoding.EncodeToString([]byte(direct)))
	for _, tc := range []struct {
		name          string
		first, second []byte
		raw           bool
	}{{"plain", []byte(direct), []byte(base64.RawURLEncoding.EncodeToString([]byte(bypass))), true}, {"base64", encoded, []byte(bypass), false}} {
		t.Run(tc.name, func(t *testing.T) {
			body, kind, err := MergeSubscriptionContent(tc.first, tc.second)
			require.NoError(t, err)
			require.Equal(t, "text/plain; charset=utf-8", kind)
			if !tc.raw {
				body, err = base64.StdEncoding.DecodeString(string(body))
				require.NoError(t, err)
			}
			require.Equal(t, direct+bypass, string(body))
		})
	}
	unknown := []byte(`{"outbounds":[{"type":"vless","tag":"proxy"}],"route":{"final":"proxy"}}`)
	body, _, err := MergeSubscriptionContent(unknown)
	require.NoError(t, err)
	require.Equal(t, unknown, body, "single structured response is passed through")
	for _, parts := range [][][]byte{{xraySubscriptionFixture("A", "a"), encoded}, {unknown, unknown}, {[]byte(`[{"outbounds":`)}, {[]byte(`[] trailing`)}, {[]byte("<html>not a subscription</html>")}} {
		_, _, err := MergeSubscriptionContent(parts...)
		require.Error(t, err)
	}
	body, _, err = MergeSubscriptionContent([]byte("[]"), xraySubscriptionFixture("Bypass", "b"))
	require.NoError(t, err)
	require.True(t, json.Valid(body))
}
func TestSubscriptionFetchForwardsRealClientAndOnlySafeMetadata(t *testing.T) {
	var got http.Header
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Profile-Title", "Калитка")
		w.Header().Set("Profile-Update-Interval", "2")
		w.Header().Set("Routing", "custom-routing")
		w.Header().Set("Set-Cookie", "private=secret")
		w.Header().Set("Cache-Control", "public,max-age=9999")
		w.Header().Set("ETag", "private-key")
		_, _ = w.Write(xraySubscriptionFixture("One", "test-key"))
	}))
	defer upstream.Close()
	svc := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: upstream.URL + "/sub"})
	svc.client = upstream.Client()
	for _, agent := range []string{"Happ/3.4.0", "Incy/1.2.0", "v2rayTun/2.0.0", ""} {
		headers := http.Header{"User-Agent": {agent}, "Accept": {"application/json"}, "X-Hwid": {"same-device"}, "X-Device-Os": {"Android"}, "Authorization": {"Bearer local-secret"}, "Cookie": {"session=private"}, "X-Forwarded-For": {"192.0.2.1"}}
		source, err := svc.fetch(context.Background(), upstream.URL+"/sub/main", headers)
		require.NoError(t, err)
		require.Equal(t, agent, got.Get("User-Agent"))
		require.Equal(t, "application/json", got.Get("Accept"))
		require.Equal(t, "same-device", got.Get("X-Hwid"))
		require.Equal(t, "Android", got.Get("X-Device-Os"))
		require.Empty(t, got.Get("Authorization"))
		require.Empty(t, got.Get("Cookie"))
		require.Empty(t, got.Get("X-Forwarded-For"))
		require.Equal(t, "custom-routing", source.Headers.Get("Routing"))
		require.Equal(t, "2", source.Headers.Get("Profile-Update-Interval"))
		require.Empty(t, source.Headers.Get("Set-Cookie"))
		require.Empty(t, source.Headers.Get("ETag"))
		require.Empty(t, source.Headers.Get("Cache-Control"))
	}
	_, err := svc.fetch(context.Background(), upstream.URL+"/sub/main", http.Header{"User-Agent": {strings.Repeat("x", 4097)}})
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	_, err = svc.fetch(context.Background(), upstream.URL+"/sub/main", http.Header{"X-Hwid": {strings.Repeat("x", 513)}})
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
}
func TestSubscriptionFetchDoesNotFollowRedirectOrReturnUpstreamErrors(t *testing.T) {
	calls := 0
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Location", "/sub/private-token")
		w.WriteHeader(302)
		_, _ = w.Write([]byte("private-token"))
	}))
	defer upstream.Close()
	svc := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: upstream.URL + "/sub"})
	svc.client = upstream.Client()
	svc.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	_, err := svc.fetch(context.Background(), upstream.URL+"/sub/main", nil)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Equal(t, 1, calls)
	require.NotContains(t, err.Error(), "private-token")
}
