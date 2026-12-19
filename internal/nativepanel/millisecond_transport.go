package nativepanel

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
	"time"
)

type exactExpiryKey struct{}

func withExactExpiry(ctx context.Context, expiry time.Time) context.Context {
	return context.WithValue(ctx, exactExpiryKey{}, expiry.UTC())
}

// MillisecondTransport repairs the SDK's RFC3339 encoder, which discards all
// fractions. It changes only the one frozen expiry on the exact SDK PATCH.
type MillisecondTransport struct{ Base http.RoundTripper }

var sdkExpiry = regexp.MustCompile(`"expireAt":"([^"]+)"`)

func (t MillisecondTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	expiry, ok := r.Context().Value(exactExpiryKey{}).(time.Time)
	if !ok {
		return base.RoundTrip(r)
	}
	if r.Method != http.MethodPatch || r.URL.Path != "/api/users" || r.Body == nil || expiry.Nanosecond()%int(time.Millisecond) != 0 {
		return nil, ErrTarget
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 65537))
	_ = r.Body.Close()
	if err != nil || len(body) > 65536 {
		return nil, ErrTarget
	}
	matches := sdkExpiry.FindAllSubmatchIndex(body, -1)
	if len(matches) != 1 {
		return nil, ErrTarget
	}
	m := matches[0]
	encoded, err := time.Parse(time.RFC3339, string(body[m[2]:m[3]]))
	if err != nil || !encoded.Equal(expiry.Truncate(time.Second)) {
		return nil, ErrTarget
	}
	value := []byte(expiry.Format(time.RFC3339Nano))
	updated := make([]byte, 0, len(body)+len(value))
	updated = append(updated, body[:m[2]]...)
	updated = append(updated, value...)
	updated = append(updated, body[m[3]:]...)
	clone := r.Clone(r.Context())
	clone.Body = io.NopCloser(bytes.NewReader(updated))
	clone.ContentLength = int64(len(updated))
	clone.GetBody = nil
	return base.RoundTrip(clone)
}
