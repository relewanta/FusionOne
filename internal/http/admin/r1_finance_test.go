package admin

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/orderdraft"
)

type financeReadFixture struct {
	operationReadFixture
	from, to     time.Time
	financeCalls int
}

func (f *financeReadFixture) Finance(_ context.Context, from, to time.Time) (v1candidate.FinancialSummary, error) {
	f.financeCalls++
	f.from, f.to = from, to
	return v1candidate.FinancialSummary{SchemaVersion: 1, Currency: "RUB", Timezone: "UTC", GrossCollectedMinor: "18014398509481982000"}, f.err
}
func TestFinanceHTTPStrictWindowCurrentOwnerAndNoLegacyFallback(t *testing.T) {
	f := &financeReadFixture{}
	h, err := (&Handler{}).WithR1Operations(f)
	require.NoError(t, err)
	send := func(method, path, role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r = r.WithContext(actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "staff", Role: role}))
		w := httptest.NewRecorder()
		h.HandleOperations(w, r)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		return w
	}
	good := "/?view=finance&from=2026-10-01T00:00:00Z&to=2026-11-01T00:00:00Z"
	require.Equal(t, 403, send("GET", good, "moderator").Code)
	require.Zero(t, f.financeCalls)
	for _, path := range []string{"/?view=finance", "/?view=other&from=a&to=b", good + "&fees_minor=0", good + "&from=2026-10-02T00:00:00Z", "/?view=finance&from=bad&to=bad", "/?view=finance;bad"} {
		require.Equal(t, 400, send("GET", path, "admin").Code)
	}
	require.Zero(t, f.financeCalls)
	require.Equal(t, 405, send("POST", good, "admin").Code)
	w := send("GET", good, "admin")
	require.Equal(t, 200, w.Code)
	require.Contains(t, w.Body.String(), `"gross_collected_minor":"18014398509481982000"`)
	require.Contains(t, w.Body.String(), `"fees_minor":null`)
	require.Equal(t, 1, f.financeCalls)
	require.Zero(t, f.calls)
	require.Equal(t, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), f.from)
	require.Equal(t, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), f.to)
	for _, row := range []struct {
		err    error
		status int
	}{{actor.ErrForbidden, 403}, {orderdraft.ErrInvalid, 400}, {errors.New("sensitive_internal_marker"), 503}} {
		f.err = row.err
		w = send("GET", good, "admin")
		require.Equal(t, row.status, w.Code)
		require.NotContains(t, w.Body.String(), "sensitive_internal_marker")
	}
	h = &Handler{}
	require.Equal(t, 503, send("GET", good, "admin").Code)
}
