package admin

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
)

type operationReadFixture struct {
	calls int
	err   error
}

func (f *operationReadFixture) Read(context.Context, string, int) (v1candidate.OperationsView, error) {
	f.calls++
	return v1candidate.OperationsView{SchemaVersion: 1, Orders: []v1candidate.OperationOrder{}}, f.err
}
func TestOwnerOperationsHTTPCanonicalFenceAndNoLegacyFallback(t *testing.T) {
	f := &operationReadFixture{}
	h, err := (&Handler{}).WithR1Operations(f)
	require.NoError(t, err)
	send := func(method, path, role string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"transaction_id":"legacy"}`))
		req = req.WithContext(actor.WithContext(req.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "staff", Role: role}))
		w := httptest.NewRecorder()
		h.HandleOperations(w, req)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w
	}
	require.Equal(t, 403, send("GET", "/?limit=1", "moderator").Code)
	require.Zero(t, f.calls)
	require.Equal(t, 400, send("GET", "/?limit=101", "admin").Code)
	require.Zero(t, f.calls)
	require.Equal(t, 200, send("GET", "/?limit=1", "admin").Code)
	require.Equal(t, 1, f.calls)
	require.Equal(t, 503, send("POST", "/", "admin").Code)
	require.Equal(t, 1, f.calls)
	f.err = actor.ErrForbidden
	require.Equal(t, 403, send("GET", "/", "admin").Code)
	// An R1 source-only profile cannot silently expose the legacy DB/provider path.
	h = &Handler{r1Sources: &OwnerSourcesHTTP{}}
	require.Equal(t, 503, send("GET", "/", "admin").Code)
}

type operationCommandFixture struct {
	operationReadFixture
	command  v1candidate.OwnerOperationCommand
	executed int
}

func (f *operationCommandFixture) Execute(_ context.Context, c v1candidate.OwnerOperationCommand) (v1candidate.OwnerOperationResult, error) {
	f.command = c
	f.executed++
	return v1candidate.OwnerOperationResult{ID: c.ID, State: "requested"}, f.err
}
func TestOwnerOperationsHTTPRejectsClientFactsAndRedactsErrors(t *testing.T) {
	f := &operationCommandFixture{}
	h, err := (&Handler{}).WithR1Operations(f)
	require.NoError(t, err)
	send := func(body, role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/admin/operations", strings.NewReader(body))
		r = r.WithContext(actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "owner", Role: role}))
		w := httptest.NewRecorder()
		h.HandleOperations(w, r)
		return w
	}
	for _, body := range []string{`{"verified":true}`, `{"confirmed":true}`, `{"no_charge":true}`, `{"counter":123}`, `{"command_id":"a","command_id":"b"}`, `{"action":"retry_paid"} {}`} {
		require.Equal(t, 400, send(body, "admin").Code, body)
	}
	require.Zero(t, f.executed)
	require.Equal(t, 403, send(`{}`, "moderator").Code)
	require.Zero(t, f.executed)
	require.Equal(t, 200, send(`{"action":"retry_paid","command_id":"fixture","reason":"retry"}`, "admin").Code)
	require.Equal(t, 1, f.executed)
	f.err = errors.New("private merchant credential error")
	w := send(`{}`, "admin")
	require.Equal(t, 409, w.Code)
	require.NotContains(t, w.Body.String(), "private")
}

func TestOwnerOperationsHTTPDistinguishesReadOnlyPanelObservationResults(t *testing.T) {
	f := &operationCommandFixture{operationReadFixture: operationReadFixture{err: v1candidate.ErrVPNUnknown}}
	h, err := (&Handler{}).WithR1Operations(f)
	require.NoError(t, err)
	send := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/admin/operations", strings.NewReader(`{"action":"resolve_native_unknown","command_id":"fixture","reason":"t092_panel_observation"}`))
		r = r.WithContext(actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "owner", Role: "admin"}))
		w := httptest.NewRecorder()
		h.HandleOperations(w, r)
		return w
	}
	w := send()
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "operation_unresolved")
	f.err = v1candidate.ErrVPNPanelObservationUnavailable
	w = send()
	require.Equal(t, 503, w.Code)
	require.Contains(t, w.Body.String(), "panel_observation_unavailable")
	f.err = v1candidate.ErrVPNStateConflict
	w = send()
	require.Equal(t, 409, w.Code)
	require.Contains(t, w.Body.String(), "panel_state_conflict")
	require.NotContains(t, w.Body.String(), "native_observation_failed")
}
