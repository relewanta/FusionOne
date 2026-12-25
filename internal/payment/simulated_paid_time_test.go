package payment

import (
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLocalPlategaSimulatorPaidTimeImmutableAndFixtureOnly(t *testing.T) {
	sim, err := NewLocalPlategaSimulator(localTestSecret)
	require.NoError(t, err)
	stamp := time.Date(2026, 10, 29, 1, 2, 3, 123456000, time.UTC)
	sim.now = func() time.Time { return stamp }
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	p := localExact(t, server.URL)
	e := exactFixtureContext()
	invoice, err := p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	pending, err := p.Lookup(t.Context(), e, invoice.ExternalTx)
	require.NoError(t, err)
	_, _, err = p.SimulatedPaidTime(t.Context(), pending)
	require.Error(t, err)
	code, _ := simulatorControl(t, server.URL, "POST", "/__sim/transactions/"+invoice.ExternalTx+"/CONFIRMED", "")
	require.Equal(t, 200, code)
	status, err := p.Lookup(t.Context(), e, invoice.ExternalTx)
	require.NoError(t, err)
	first, ref, err := p.SimulatedPaidTime(t.Context(), status)
	require.NoError(t, err)
	require.Equal(t, stamp, first)
	require.NotEmpty(t, ref)
	sim.mu.Lock()
	stamp = stamp.Add(time.Hour)
	sim.mu.Unlock()
	code, _ = simulatorControl(t, server.URL, "POST", "/__sim/transactions/"+invoice.ExternalTx+"/CONFIRMED", "")
	require.Equal(t, 200, code)
	second, again, err := p.SimulatedPaidTime(t.Context(), status)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, ref, again)
	p.cfg.Fixture = false
	_, _, err = p.SimulatedPaidTime(t.Context(), status)
	require.Error(t, err, "must never supply a guessed live paid_at")
}
