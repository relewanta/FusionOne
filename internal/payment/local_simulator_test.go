package payment

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const localTestSecret = "local-simulation-secret-32bytes-minimum"

func simulatorControl(t *testing.T, base, method, path, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, base+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-MerchantId", LocalSimulatorMerchant)
	req.Header.Set("X-Secret", localTestSecret)
	req.Header.Set("Content-Type", "application/json")
	c := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer c.CloseIdleConnections()
	res, err := c.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, raw
}
func localExact(t *testing.T, base string) *ExactPlatega {
	t.Helper()
	cfg := exactFixtureConfig(base)
	cfg.Secret = localTestSecret
	p, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	return p
}

func TestLocalPlategaExportRecoversOnlyMatchingTransaction(t *testing.T) {
	sim, err := NewLocalPlategaSimulator(localTestSecret)
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	provider := localExact(t, server.URL)
	ctx := t.Context()
	expected := exactFixtureContext()
	invoice, err := provider.Create(ctx, expected, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	now := time.Now().UTC()
	status, err := provider.LookupExportRange(ctx, expected, now.Add(-time.Hour), now.Add(time.Hour))
	require.NoError(t, err)
	_, merchant, transaction, err := status.Values()
	require.NoError(t, err)
	require.Equal(t, LocalSimulatorMerchant, merchant)
	require.Equal(t, invoice.ExternalTx, transaction)
	wrong := expected
	wrong.OrderID = "60000000-0000-4000-8000-000000000002"
	_, err = provider.LookupExportRange(ctx, wrong, now.Add(-time.Hour), now.Add(time.Hour))
	require.Error(t, err)
	_, err = provider.LookupExportRange(ctx, expected, now.Add(-3*time.Hour), now.Add(-2*time.Hour))
	require.Error(t, err, "an empty export never establishes no-charge")
	_, err = provider.LookupExportRange(ctx, expected, now, now.Add(32*24*time.Hour))
	require.Error(t, err)
}
func TestLocalPlategaSimulatorExactMoneyLifecycleAndConcurrency(t *testing.T) {
	sim, err := NewLocalPlategaSimulator(localTestSecret)
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	p := localExact(t, server.URL)
	e := exactFixtureContext()
	invoice, err := p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	require.EqualValues(t, 204, invoice.AmountMinor)
	status, err := p.Lookup(t.Context(), e, invoice.ExternalTx)
	require.NoError(t, err)
	require.Equal(t, "PENDING", status.State())
	path := "/__sim/transactions/" + invoice.ExternalTx + "/CONFIRMED"
	var wg sync.WaitGroup
	// Repeated terminal controls remain stable under simultaneous observations.
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := simulatorControl(t, server.URL, "POST", path, "")
			require.Equal(t, 200, code)
		}()
	}
	wg.Wait()
	status, err = p.Lookup(t.Context(), e, invoice.ExternalTx)
	require.NoError(t, err)
	require.Equal(t, "CONFIRMED", status.State())
	code, _ := simulatorControl(t, server.URL, "POST", "/__sim/transactions/"+invoice.ExternalTx+"/CHARGEBACKED", "")
	require.Equal(t, 200, code)
	status, err = p.Lookup(t.Context(), e, invoice.ExternalTx)
	require.NoError(t, err)
	require.Equal(t, "CHARGEBACKED", status.State())
	code, _ = simulatorControl(t, server.URL, "POST", path, "")
	require.Equal(t, 409, code)
	changed := e
	changed.AmountMinor++
	_, err = p.Lookup(t.Context(), changed, invoice.ExternalTx)
	require.Error(t, err, "GET must retain original amount and signed binding")
	// Duplicate creates are intentionally not advertised as provider idempotency.
	second, err := p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	require.NotEqual(t, invoice.ExternalTx, second.ExternalTx)
}
func TestLocalPlategaSimulatorLostResponseAndRejectedCreate(t *testing.T) {
	sim, err := NewLocalPlategaSimulator(localTestSecret)
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()
	p := localExact(t, server.URL)
	e := exactFixtureContext()
	code, _ := simulatorControl(t, server.URL, "POST", "/__sim/fault", `{"mode":"lose_next_create_response"}`)
	require.Equal(t, 200, code)
	_, err = p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
	require.Error(t, err)
	code, raw := simulatorControl(t, server.URL, "GET", "/__sim/transactions", "")
	require.Equal(t, 200, code)
	var list struct {
		Transactions []simulatedTransaction `json:"transactions"`
	}
	require.NoError(t, json.Unmarshal(raw, &list))
	require.Len(t, list.Transactions, 1, "lost response can still mean a created transaction")
	status, err := p.Lookup(t.Context(), e, list.Transactions[0].ID)
	require.NoError(t, err)
	require.Equal(t, "PENDING", status.State())
	code, _ = simulatorControl(t, server.URL, "POST", "/__sim/fault", `{"mode":"reject_next_create"}`)
	require.Equal(t, 200, code)
	_, err = p.Create(t.Context(), e, func(string, string, time.Time) error { return nil })
	require.Error(t, err)
	_, raw = simulatorControl(t, server.URL, "GET", "/__sim/transactions", "")
	require.NoError(t, json.Unmarshal(raw, &list))
	require.Len(t, list.Transactions, 1)
	// Exact decimal parsing: no rounding, subminor or overflow acceptance.
	for _, amount := range []string{"0", "-1", "1.001", "90071992547409.92", "1e999999"} {
		code, _ = simulatorControl(t, server.URL, "POST", "/transaction/process", `{"paymentMethod":2,"paymentDetails":{"amount":`+amount+`,"currency":"RUB"},"payload":"fixture"}`)
		require.Equal(t, 400, code)
	}
	req := httptest.NewRequest("POST", "/__sim/fault", strings.NewReader(`{"mode":"reject_next_create"}`))
	w := httptest.NewRecorder()
	sim.Handler().ServeHTTP(w, req)
	require.Equal(t, 401, w.Code)
	code, _ = simulatorControl(t, server.URL, "POST", "/__sim/fault", `{"mode":"none","mode":"reject_next_create"}`)
	require.Equal(t, 400, code)
}

func TestLocalPlategaStagingPageConfirmsOrCancelsOnlySyntheticOrders(t *testing.T) {
	const origin = "https://stage.example.test:8443"
	sim, err := NewLocalPlategaSimulatorAt(localTestSecret, origin)
	require.NoError(t, err)
	server := httptest.NewServer(sim.Handler())
	defer server.Close()

	create := func(order, ret string) string {
		body := `{"paymentMethod":2,"paymentDetails":{"amount":1,"currency":"RUB"},"payload":"` + order + `","return":"` + ret + `"}`
		status, raw := simulatorControl(t, server.URL, "POST", "/transaction/process", body)
		require.Equal(t, http.StatusOK, status)
		var response struct {
			ID       string `json:"transactionId"`
			Redirect string `json:"redirect"`
		}
		require.NoError(t, json.Unmarshal(raw, &response))
		require.Equal(t, origin+"/simulated/"+response.ID, response.Redirect)
		return response.ID
	}
	order := "20000000-0000-4000-8000-000000000001"
	tx := create(order, origin+"/orders/"+order)
	page, err := http.Get(server.URL + "/simulated/" + tx)
	require.NoError(t, err)
	pageBody, err := io.ReadAll(page.Body)
	page.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, page.StatusCode)
	require.Contains(t, string(pageBody), "Деньги не списываются")
	require.Contains(t, string(pageBody), "Имитировать успешную оплату")
	require.Contains(t, string(pageBody), "Имитировать отклонённую оплату")
	postAction := func(id, state, requestOrigin string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodPost, server.URL+"/simulated/"+id+"/"+state, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Origin", requestOrigin)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	}
	result, err := postAction(tx, "CONFIRMED", origin)
	require.NoError(t, err)
	_ = result.Body.Close()
	require.Equal(t, http.StatusSeeOther, result.StatusCode)
	require.Equal(t, origin+"/orders/"+order, result.Header.Get("Location"))
	status, raw := simulatorControl(t, server.URL, "GET", "/transaction/"+tx, "")
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, string(raw), `"status":"CONFIRMED"`)

	badOrder := "20000000-0000-4000-8000-000000000002"
	bad := create(badOrder, "https://attacker.example/orders/"+badOrder)
	result, err = postAction(bad, "CANCELED", "https://attacker.example")
	require.NoError(t, err)
	_ = result.Body.Close()
	require.Equal(t, http.StatusBadRequest, result.StatusCode, "cross-origin form must not simulate a payment")
	result, err = postAction(bad, "CANCELED", origin)
	require.NoError(t, err)
	_ = result.Body.Close()
	require.Equal(t, http.StatusSeeOther, result.StatusCode)
	require.Equal(t, "/simulated/"+bad, result.Header.Get("Location"), "untrusted provider return must not become an open redirect")
	result, err = postAction(bad, "CHARGEBACKED", origin)
	require.NoError(t, err)
	_ = result.Body.Close()
	require.Equal(t, http.StatusBadRequest, result.StatusCode)
	escapedOrder := "20000000-0000-4000-8000-000000000003"
	escaped := create(escapedOrder, origin+"/orders%2f"+escapedOrder)
	result, err = postAction(escaped, "CONFIRMED", origin)
	require.NoError(t, err)
	_ = result.Body.Close()
	require.Equal(t, http.StatusSeeOther, result.StatusCode)
	require.Equal(t, "/simulated/"+escaped, result.Header.Get("Location"), "encoded path separators must not qualify as an order return")
}

func TestLocalPlategaStagingOriginIsExactAndBounded(t *testing.T) {
	for _, origin := range []string{"http://stage.example.test:8443", "https://stage.example.test/path", "https://user@stage.example.test", "https://stage.example.test:0", "https://stage.example.test:65536", "https://*.example.test"} {
		_, err := NewLocalPlategaSimulatorAt(localTestSecret, origin)
		require.Error(t, err, "origin %q must be rejected", origin)
	}
	_, err := NewLocalPlategaSimulatorAt(localTestSecret, "https://stage.example.test:8443")
	require.NoError(t, err)
}
func TestLocalPlategaSimulatorMainLoopbackOnlyAndShutdown(t *testing.T) {
	binary := "/p218-main"
	if _, err := os.Stat(binary); err != nil {
		t.Skip("requires freshly compiled actual main")
	}
	env := []string{"PATH=/usr/bin:/bin", "GOMAXPROCS=1", "GOMEMLIMIT=96MiB", "R1_SIMULATOR_ADDR=127.0.0.1:8087", "R1_SIMULATOR_SECRET=" + localTestSecret}
	cmd := exec.Command(binary, "r1-platega-simulator")
	cmd.Env = env
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	require.NoError(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = cmd.Process.Kill()
			<-done
		}
	})
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	ready := false
	for !ready {
		res, err := client.Get("http://127.0.0.1:8087/livez")
		if err == nil {
			res.Body.Close()
			ready = res.StatusCode == 200
		}
		if ready {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("simulator main did not start")
		case <-tick.C:
		}
	}
	provider := localExact(t, "http://127.0.0.1:8087")
	invoice, err := provider.Create(t.Context(), exactFixtureContext(), func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	code, _ := simulatorControl(t, "http://127.0.0.1:8087", "POST", "/__sim/transactions/"+invoice.ExternalTx+"/CONFIRMED", "")
	require.Equal(t, 200, code)
	status, err := provider.Lookup(t.Context(), exactFixtureContext(), invoice.ExternalTx)
	require.NoError(t, err)
	require.Equal(t, "CONFIRMED", status.State())
	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	select {
	case err := <-done:
		stopped = true
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("simulator did not drain")
	}
	for _, addr := range []string{"0.0.0.0:8087", "localhost:8087", "192.0.2.1:8087", "127.0.0.1:0"} {
		rejected := exec.Command(binary, "r1-platega-simulator")
		rejected.Env = append(env[:len(env)-2:len(env)-2], "R1_SIMULATOR_ADDR="+addr, "R1_SIMULATOR_SECRET="+localTestSecret)
		rejected.Stdout = io.Discard
		rejected.Stderr = io.Discard
		require.Error(t, rejected.Run())
	}
}

func TestLocalPlategaOneTimeMethodsAndUnpaidCancellation(t *testing.T) {
	simulator, err := NewLocalPlategaSimulator(localTestSecret)
	require.NoError(t, err)
	handler := simulator.Handler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/transaction/process" {
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var body map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &body))
			for field := range body {
				switch field {
				case "paymentMethod", "paymentDetails", "description", "return", "failedUrl", "payload", "metadata":
				default:
					t.Errorf("unexpected field in one-time payment request: %s", field)
				}
			}
			r.Body = io.NopCloser(strings.NewReader(string(raw)))
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	cfg := exactFixtureConfig(server.URL)
	cfg.Secret = localTestSecret
	cfg.Capabilities.PaymentMethods = []int{2, 11, 13}
	cfg.SyntheticUnpaidCancellation = true
	provider, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	require.Equal(t, []int{2, 11, 13}, []int{provider.PaymentMethods()[0].ID, provider.PaymentMethods()[1].ID, provider.PaymentMethods()[2].ID})
	for _, method := range []int{11, 13} {
		order := exactFixtureContext()
		order.PaymentMethod = method
		invoice, err := provider.Create(t.Context(), order, func(string, string, time.Time) error { return nil })
		require.NoError(t, err)
		changed := order
		changed.PaymentMethod = 2
		_, err = provider.Lookup(t.Context(), changed, invoice.ExternalTx)
		require.Error(t, err)
		status, err := provider.CancelUnpaid(t.Context(), order, invoice.ExternalTx)
		require.NoError(t, err)
		require.True(t, status.IsSyntheticCancellation())
	}
	order := exactFixtureContext()
	invoice, err := provider.Create(t.Context(), order, func(string, string, time.Time) error { return nil })
	require.NoError(t, err)
	code, _ := simulatorControl(t, server.URL, "POST", "/__sim/transactions/"+invoice.ExternalTx+"/CONFIRMED", "")
	require.Equal(t, http.StatusOK, code)
	verified, err := provider.CancelUnpaid(t.Context(), order, invoice.ExternalTx)
	require.NoError(t, err)
	require.Equal(t, "CONFIRMED", verified.State(), "cancellation must never refund a payment that won the race")

	cfg.SyntheticUnpaidCancellation = false
	disabled, err := NewExactPlatega(cfg)
	require.NoError(t, err)
	_, err = disabled.CancelUnpaid(t.Context(), order, invoice.ExternalTx)
	require.ErrorIs(t, err, ErrLiveFinancialDisabled)
}
