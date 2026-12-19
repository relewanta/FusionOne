package nativepanel

// This opt-in test consumes secrets through stdin, never arguments, environment
// or evidence. Provisioning/ownership and cleanup belong to the bounded controller.
import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestAuthorizedNativePanel(t *testing.T) {
	if os.Getenv("FUSION_AUTHORIZED_TEST_PANEL") != "1" {
		t.Skip("explicit disposable TEST controller only")
	}
	origin := os.Getenv("FUSION_OWNED_TEST_PANEL_ORIGIN")
	if origin != isolatedPanelOrigin {
		t.Fatal("owned isolated Panel origin required")
	}
	var in struct {
		Token   string
		Binding Binding
		Squad   string
		Expiry  time.Time
	}
	if json.NewDecoder(io.LimitReader(os.Stdin, 16384)).Decode(&in) != nil || !strings.HasPrefix(in.Binding.Username, "fusion-r1-test-") || !validBinding(in.Binding) || in.Expiry.Before(time.Now()) || in.Expiry.After(time.Now().Add(11*time.Minute)) {
		t.Fatal("invalid bounded test input")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	hc := authorizedPanelClient(t, origin)
	c, err := remapi.NewClient(origin, remapi.StaticToken{Token: in.Token}, remapi.WithClient(hc))
	if err != nil {
		t.Fatal("SDK construction failed")
	}
	b, err := NewBackend(remapi.NewClientExt(c))
	if err != nil {
		t.Fatal("backend construction failed")
	}
	cap, quota := int64(1), int64(1000000)
	target := v1candidate.VPNNativeTarget{Enabled: true, Devices: &cap, Expiry: &in.Expiry, Squads: []string{in.Squad}, TrafficLimitBytes: &quota, TrafficStrategy: "NO_RESET"}
	if _, err = b.Apply(ctx, in.Binding, target); err != nil {
		t.Fatal("enabled SDK write/readback failed:", err)
	}
	t.Log("SDK enabled exact target: PASS (no terminal ACK)")
	creds, err := b.reader.ReadCredentials(ctx, in.Binding)
	if err != nil || !creds.BoundTo(in.Binding) {
		t.Fatal("credential readback failed")
	}
	t.Log("identity-bound credential readback: PASS")
	generated, genErr := c.SubscriptionsGetSubscriptionByUsername(ctx, remapi.SubscriptionsGetSubscriptionByUsernameParams{Username: in.Binding.Username})
	if genErr != nil {
		t.Log("protected generated subscription: BLOCKED SDK response unavailable")
	} else if sub, ok := generated.(*remapi.SubscriptionResponse); ok {
		bound := false
		for _, link := range sub.Response.Links {
			bound = bound || strings.Contains(link, creds.VLESS().String())
		}
		t.Logf("protected generated subscription: found=%t links=%d contains_bound_vless=%t", sub.Response.IsFound, len(sub.Response.Links), bound)
	} else {
		t.Log("protected generated subscription: BLOCKED response type")
	}
	h, err := b.reader.ReadHardware(ctx, in.Binding)
	if err != nil {
		t.Fatal("HWID readback failed")
	}
	t.Logf("HWID snapshot before subscription: count=%d (no physical admission proof)", h.Count())
	// Exact SDK public subscription route; deliberately no X-Hwid or panel token.
	// A credential returned here is evidence about an available bypass path, not
	// an authenticated Fusion device or successful VPN connection.
	read := func(label string) {
		req, _ := http.NewRequestWithContext(ctx, "GET", origin+"/api/sub/"+creds.SubscriptionKey(), nil)
		req.Header.Set("User-Agent", "v2rayNG/1.10.11")
		res, e := hc.Do(req)
		if e != nil {
			t.Log(label + ": transport BLOCKED")
			return
		}
		defer res.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(res.Body, 262145))
		if e != nil || len(raw) > 262144 {
			t.Fatal("subscription body limit/read failed")
		}
		if decoded, e := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw))); e == nil {
			raw = decoded
		}
		t.Logf("%s: http=%d bytes=%d json=%t contains_vless_uri=%t contains_bound_vless=%t", label, res.StatusCode, len(raw), json.Valid(raw), strings.Contains(string(raw), "vless://"), strings.Contains(string(raw), creds.VLESS().String()))
	}
	read("public subscription without X-Hwid enabled")
	h, err = b.reader.ReadHardware(ctx, in.Binding)
	if err != nil {
		t.Fatal("post-subscription HWID readback failed")
	}
	t.Logf("HWID snapshot after subscription: count=%d", h.Count())
	if _, err = b.Apply(ctx, in.Binding, v1candidate.VPNNativeTarget{}); err != nil {
		t.Fatal("disabled SDK write/readback failed:", err)
	}
	observed, err := b.reader.Observe(ctx, in.Binding)
	if err != nil || !observed.Matches(in.Binding, v1candidate.VPNNativeTarget{}) {
		t.Fatal("disabled independent readback failed")
	}
	t.Log("SDK disabled independent readback: PASS (Node revoke UNRUN; no terminal ACK)")
	read("public subscription without X-Hwid disabled")
	t.Log("server fencing/W_server/Node propagation/physical shared-cap/connection/cached-credential revoke: UNRUN")
}
