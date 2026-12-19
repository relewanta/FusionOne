package v1candidate

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrQuotaRead = errors.New("quota_remote_read_failed")

type QuotaHTTPBinding func(context.Context, QuotaReadTarget) (RemnawaveCounterIdentity, error)
type QuotaReadToken func(context.Context) (string, error)

// Uses the pinned SDK v3.4.4 GET /api/users/{userId} contract (numeric ID).
// Binding/token are trusted server configuration, never owner/client fields.
// The response may contain credentials: no body, token or URL is logged or
// included in errors. HTTP success never supplies terminal/NO_RESET proof.
func NewRemnawaveQuotaReader(origin string, client *http.Client, token QuotaReadToken, binding QuotaHTTPBinding, now func() time.Time) (QuotaCounterReader, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || client == nil || token == nil || binding == nil || now == nil {
		return nil, ErrQuotaRead
	}
	fixed := u.Scheme + "://" + u.Host
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	// A caller deadline is also mandatory. Bound a misconfigured client timeout.
	if c.Timeout <= 0 || c.Timeout > QuotaPollTarget {
		c.Timeout = QuotaPollTarget
	}
	return func(ctx context.Context, target QuotaReadTarget) (QuotaObservation, error) {
		var zero QuotaObservation
		if _, ok := ctx.Deadline(); !ok {
			return zero, ErrQuotaRead
		}
		expected, e := binding(ctx, target)
		if e != nil || expected.ID <= 0 || expected.Username == "" || target.RemoteRef != strconv.FormatInt(expected.ID, 10) {
			return zero, ErrQuotaRead
		}
		secret, e := token(ctx)
		if e != nil || secret == "" || strings.ContainsAny(secret, "\r\n") {
			return zero, ErrQuotaRead
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, fixed+"/api/users/"+strconv.FormatInt(expected.ID, 10), nil)
		if e != nil {
			return zero, ErrQuotaRead
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Accept", "application/json")
		response, e := c.Do(req)
		if e != nil {
			return zero, ErrQuotaRead
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return zero, ErrQuotaRead
		}
		raw, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		if e != nil || len(raw) > 1<<20 {
			return zero, ErrQuotaRead
		}
		// Receipt time is NOT provider event time or proof of fresh native telemetry.
		v, e := DecodeActiveRemnawaveCounter(raw, expected, target.Scope, "panel_counter_"+uuid.NewString(), now())
		if e != nil {
			return zero, ErrQuotaRead
		}
		return v, nil
	}, nil
}
