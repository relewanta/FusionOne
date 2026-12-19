package payment

import (
	"net/url"
	"strconv"
	"strings"
)

func canonicalOrderOrigin(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") || strings.ContainsAny(u.Host, "*\\\r\n ") {
		return "", ErrExactConfig
	}
	if port := u.Port(); port != "" {
		n, parseErr := strconv.Atoi(port)
		if parseErr != nil || n < 1 || n > 65535 {
			return "", ErrExactConfig
		}
	}
	return "https://" + u.Host, nil
}

// Trusted server origin + explicit exact-origin allowlist only. Never accepts a
// request redirect/Host header, Telegram deep link, auth token or client owner.
func OrderReturnURL(origin string, allowlist []string, orderID string) (string, error) {
	canonical, err := canonicalOrderOrigin(origin)
	if err != nil || !exactID(orderID) {
		return "", ErrExactConfig
	}
	allowed := false
	for _, value := range allowlist {
		v, err := canonicalOrderOrigin(value)
		if err != nil {
			return "", ErrExactConfig
		}
		allowed = allowed || v == canonical
	}
	if !allowed {
		return "", ErrExactConfig
	}
	return canonical + "/orders/" + orderID, nil
}
func (p *ExactPlatega) OwnsOrderReturns() bool { return p != nil && p.cfg.OrderReturnOrigin != "" }
