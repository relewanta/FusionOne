package payment

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestOrderReturnOriginAllowlistAndExactOrderRoute(t *testing.T) {
	order := "90000000-0000-4000-8000-000000000002"
	target, err := OrderReturnURL("https://account.example.test/", []string{"https://account.example.test"}, order)
	require.NoError(t, err)
	require.Equal(t, "https://account.example.test/orders/"+order, target)
	for _, origin := range []string{"http://account.example.test", "//account.example.test", "https://evil.example.test", "https://account.example.test.evil.test", "https://user@account.example.test", "https://account.example.test/x", "https://account.example.test/?redirect=https://evil.test", "https://account.example.test/#x", "https://*.example.test", "https://account.example.test:0", "https://account.example.test:65536"} {
		_, err = OrderReturnURL(origin, []string{"https://account.example.test"}, order)
		require.Error(t, err, origin)
	}
	for _, port := range []string{":1", ":65535"} {
		_, err = OrderReturnURL("https://account.example.test"+port, []string{"https://account.example.test" + port}, order)
		require.NoError(t, err, port)
	}
	for _, id := range []string{"", order + "?redirect=https://evil.test", "../login", strings.ToUpper(order), "00000000-0000-0000-0000-000000000000"} {
		if id == strings.ToUpper(order) && id == order {
			continue
		}
		_, err = OrderReturnURL("https://account.example.test", []string{"https://account.example.test"}, id)
		require.Error(t, err, id)
	}
	_, err = OrderReturnURL("https://account.example.test", nil, order)
	require.Error(t, err)
	cfg := exactFixtureConfig("http://127.0.0.1:9")
	cfg.OrderReturnOrigin = "https://account.example.test"
	cfg.AllowedReturnOrigins = []string{"https://account.example.test"}
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	require.True(t, p.OwnsOrderReturns())
	cfg.ReturnURL = "https://elsewhere.example.test"
	_, err = NewExactPlatega(cfg)
	require.Error(t, err, "conflicting static return must not override fixed route")
}
