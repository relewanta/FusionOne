package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// HTTP contract double only. Source/SQL/permission/queue semantics are proved by
// P048 store tests, not by this double or by a successful HTTP status.
type ownerHTTPDouble struct{ grants, previews, applies, devices atomic.Int64 }

func (p *ownerHTTPDouble) Grant(_ context.Context, c v1candidate.OwnerSourceCommand, _ catalog.ServerPolicy) (v1candidate.PeriodTerms, error) {
	p.grants.Add(1)
	return v1candidate.PeriodTerms{ID: c.ID}, nil
}
func (p *ownerHTTPDouble) Preview(context.Context, v1candidate.OwnerSourceCommand) (v1candidate.SourcePreview, error) {
	p.previews.Add(1)
	return v1candidate.SourcePreview{}, nil
}
func (p *ownerHTTPDouble) Apply(context.Context, v1candidate.SourcePreview) (time.Time, error) {
	p.applies.Add(1)
	return time.Date(2028, 3, 1, 0, 0, 0, 0, time.UTC), nil
}
func (p *ownerHTTPDouble) CheckDevices(_ context.Context, _ v1candidate.OwnerSourceCommand, n int64) (v1candidate.EntitlementTerms, error) {
	p.devices.Add(1)
	if n != 10 {
		return v1candidate.EntitlementTerms{}, errors.New("fixture allocation mismatch")
	}
	return v1candidate.EntitlementTerms{Devices: 10, AccountRevision: 1}, nil
}
func ownerHTTPFixture(t *testing.T, limit int) (*Handler, *ownerHTTPDouble, *time.Time) {
	t.Helper()
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	p := &ownerHTTPDouble{}
	port, err := NewOwnerSourcesHTTP(p, func(context.Context, string) (catalog.ServerPolicy, error) { return catalog.ServerPolicy{}, nil }, func() time.Time { return now }, time.Minute, limit)
	require.NoError(t, err)
	h, err := (&Handler{}).WithR1OwnerSources(port)
	require.NoError(t, err)
	return h, p, &now
}
func ownerHTTPCall(h *Handler, devices bool, body string, who actor.Principal) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/admin/add_days", strings.NewReader(body))
	r = r.WithContext(actor.WithContext(r.Context(), who))
	w := httptest.NewRecorder()
	if devices {
		h.HandleWebAdminSetDevices(w, r)
	} else {
		h.HandleWebAdminAddDays(w, r)
	}
	return w
}
func httpOwner() actor.Principal {
	return actor.Principal{ID: "fixture-owner", Kind: actor.Staff, Channel: actor.HTTP, Role: "admin"}
}

const ownerHTTPCommand = `"command_id":"10000000-0000-4000-8000-000000000001","user_id":"10000000-0000-4000-8000-000000000002","account_revision":1,"reason":"fixture_reason"`

func TestR1OwnerHTTPRoutesNeverFallBackToLegacy(t *testing.T) {
	h, p, _ := ownerHTTPFixture(t, 4)
	w := ownerHTTPCall(h, false, `{`+ownerHTTPCommand+`,"days":3}`, httpOwner())
	require.Equal(t, 200, w.Code)
	require.EqualValues(t, 1, p.grants.Load())
	require.Contains(t, w.Body.String(), `"delivery":"pending"`)
	w = ownerHTTPCall(h, true, `{`+ownerHTTPCommand+`,"devices":10}`, httpOwner())
	require.Equal(t, 200, w.Code)
	w = ownerHTTPCall(h, true, `{`+ownerHTTPCommand+`,"devices":11}`, httpOwner())
	require.Equal(t, 409, w.Code)
	w = ownerHTTPCall(h, false, `{`+ownerHTTPCommand+`,"days":-1}`, httpOwner())
	require.Equal(t, 409, w.Code)
	require.Zero(t, p.applies.Load())
	moderator := httpOwner()
	moderator.Role = "moderator"
	w = ownerHTTPCall(h, false, `{`+ownerHTTPCommand+`,"days":3}`, moderator)
	require.Equal(t, 403, w.Code)
	require.EqualValues(t, 1, p.grants.Load())
	w = ownerHTTPCall(h, false, `{"user_id":"10000000-0000-4000-8000-000000000002","days":3}`, httpOwner())
	require.Equal(t, 400, w.Code)
	_, err := (&Handler{}).WithR1OwnerSources(nil)
	require.Error(t, err)
}
func TestR1OwnerHTTPPreviewOpaqueBoundedActorCommandExpiry(t *testing.T) {
	h, p, now := ownerHTTPFixture(t, 1)
	body := `{` + ownerHTTPCommand + `,"days":-1,"period_id":"10000000-0000-4000-8000-000000000003"`
	w := ownerHTTPCall(h, false, body+`,"preview_only":true}`, httpOwner())
	require.Equal(t, 200, w.Code)
	require.Zero(t, p.applies.Load())
	var response struct {
		PreviewID string `json:"preview_id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.NotEmpty(t, response.PreviewID)
	apply := body + `,"preview_id":"` + response.PreviewID + `"}`
	other := httpOwner()
	other.ID = "fixture-another-owner"
	require.Equal(t, 409, ownerHTTPCall(h, false, apply, other).Code)
	require.Equal(t, 409, ownerHTTPCall(h, false, strings.Replace(apply, `"days":-1`, `"days":-2`, 1), httpOwner()).Code)
	require.Equal(t, 429, ownerHTTPCall(h, false, body+`,"preview_only":true}`, httpOwner()).Code)
	require.Equal(t, 200, ownerHTTPCall(h, false, apply, httpOwner()).Code)
	require.Equal(t, 200, ownerHTTPCall(h, false, apply, httpOwner()).Code) // store, not HTTP double, deduplicates effect
	*now = now.Add(time.Minute)
	require.Equal(t, 409, ownerHTTPCall(h, false, apply, httpOwner()).Code)
	require.Equal(t, 200, ownerHTTPCall(h, false, body+`,"preview_only":true}`, httpOwner()).Code) // bounded expired-slot GC
	require.EqualValues(t, 2, p.applies.Load())
}
func TestR1OwnerHTTPConcurrentPreviewCache(t *testing.T) {
	h, _, _ := ownerHTTPFixture(t, 16)
	var wg sync.WaitGroup
	codes := make(chan int, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := ownerHTTPCall(h, false, `{`+ownerHTTPCommand+`,"days":-1,"period_id":"10000000-0000-4000-8000-000000000003","preview_only":true}`, httpOwner())
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		require.Equal(t, 200, c)
	}
}
