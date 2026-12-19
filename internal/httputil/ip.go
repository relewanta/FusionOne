package httputil

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

type trustedProxyContextKey struct{}

// The policy is attached to each request rather than kept in mutable globals.
func TrustedProxyHeaders(prefixes []netip.Prefix) func(http.Handler) http.Handler {
	policy := slices.Clone(prefixes)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), trustedProxyContextKey{}, policy)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func isTrustedProxy(r *http.Request, ipStr string) bool {
	ip, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	policy, configured := r.Context().Value(trustedProxyContextKey{}).([]netip.Prefix)
	if !configured || len(policy) == 0 {
		return ip.IsLoopback()
	}
	for _, prefix := range policy {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func GetRealIP(r *http.Request) string {
	remoteHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remoteHost = strings.TrimSpace(r.RemoteAddr)
	}

	if !isTrustedProxy(r, remoteHost) {
		if parsed := net.ParseIP(remoteHost); parsed != nil {
			return parsed.String()
		}
		return remoteHost
	}

	if realIP := strings.TrimSpace(r.Header.Get("X-Real-IP")); realIP != "" {
		if parsed := net.ParseIP(realIP); parsed != nil {
			return parsed.String()
		}
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			ipStr := strings.TrimSpace(parts[i])
			parsed := net.ParseIP(ipStr)
			if parsed == nil || parsed.IsUnspecified() {
				return remoteHost
			}
			if !isTrustedProxy(r, parsed.String()) {
				return parsed.String()
			}
		}
	}

	return remoteHost
}

// IsLoopbackClient evaluates the effective client identity using only headers
// accepted from configured trusted proxies.
func IsLoopbackClient(r *http.Request) bool {
	ip, err := netip.ParseAddr(GetRealIP(r))
	return err == nil && ip.Unmap().IsLoopback()
}
