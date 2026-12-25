package payment

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/recovery"
)

const LocalSimulatorMerchant = "90000000-0000-4000-8000-000000000001"

var ErrLocalSimulator = errors.New("local_simulator_unavailable")

type simulatedTransaction struct {
	CreatedAt time.Time  `json:"-"`
	PaidAt    *time.Time `json:"paidAt,omitempty"`
	ID        string     `json:"id"`
	Merchant  string     `json:"merchantId"`
	State     string     `json:"status"`
	Method    string     `json:"paymentMethod"`
	Payload   string     `json:"payload"`
	Details   struct {
		Amount   json.Number `json:"amount"`
		Currency string      `json:"currency"`
	} `json:"paymentDetails"`
	Return string `json:"-"`
}

// LocalPlategaSimulator contains ephemeral synthetic transactions only. It is
// neither a payment provider nor a durable financial/recovery journal. Each
// create makes a new transaction: provider idempotency is deliberately unproved.
type LocalPlategaSimulator struct {
	secret         []byte
	redirectOrigin string
	mu             sync.Mutex
	records        map[string]simulatedTransaction
	nextFault      string
	now            func() time.Time
}

func NewLocalPlategaSimulator(secret string) (*LocalPlategaSimulator, error) {
	return NewLocalPlategaSimulatorAt(secret, "https://pay.example.test")
}

// NewLocalPlategaSimulatorAt supports only an explicitly pinned HTTPS origin
// for the synthetic staging payment page; live provider wiring cannot use it.
func NewLocalPlategaSimulatorAt(secret, redirectOrigin string) (*LocalPlategaSimulator, error) {
	if len(secret) < 32 {
		return nil, ErrLocalSimulator
	}
	origin, err := exactHTTPSOrigin(redirectOrigin)
	if err != nil || origin != redirectOrigin {
		return nil, ErrLocalSimulator
	}
	return &LocalPlategaSimulator{secret: []byte(secret), redirectOrigin: origin, records: map[string]simulatedTransaction{}, now: time.Now}, nil
}
func (*LocalPlategaSimulator) String() string   { return "[ephemeral local Platega simulator]" }
func (*LocalPlategaSimulator) GoString() string { return "[ephemeral local Platega simulator]" }
func simulatorJSON(w http.ResponseWriter, status int, value any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func simulatorDecode(w http.ResponseWriter, r *http.Request, value any) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(value) == nil && d.Decode(new(any)) == io.EOF
}

func (s *LocalPlategaSimulator) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
		simulatorJSON(w, 200, map[string]any{"simulated": true, "durable": false})
	})
	mux.HandleFunc("POST /transaction/process", s.create)
	mux.HandleFunc("POST /transaction/export/json", s.export)
	mux.HandleFunc("GET /transaction/{id}", s.lookup)
	mux.HandleFunc("GET /simulated/{id}", s.paymentPage)
	mux.HandleFunc("POST /simulated/{id}/{state}", s.completePaymentPage)
	mux.HandleFunc("GET /__sim/transactions", s.inventory)
	mux.HandleFunc("POST /__sim/transactions/{id}/{state}", s.transition)
	mux.HandleFunc("POST /__sim/fault", s.fault)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Fusion-Simulated", "true")
		if r.Method == "GET" && r.URL.Path == "/livez" {
			mux.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/simulated/") && (r.Method == http.MethodGet || r.Method == http.MethodPost) {
			mux.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("X-MerchantId") != LocalSimulatorMerchant || !hmac.Equal([]byte(r.Header.Get("X-Secret")), s.secret) {
			simulatorJSON(w, 401, map[string]string{"error": "simulator_credentials_required"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Synthetic-only export fixture; it is not a real provider capability proof.
func (s *LocalPlategaSimulator) export(w http.ResponseWriter, r *http.Request) {
	var q struct {
		From       time.Time `json:"from"`
		To         time.Time `json:"to"`
		TimeZoneID string    `json:"timeZoneId"`
	}
	if !simulatorDecode(w, r, &q) || q.TimeZoneID != "UTC" || !q.From.Before(q.To) || q.To.Sub(q.From) > 31*24*time.Hour {
		simulatorJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_fixture_export"})
		return
	}
	s.mu.Lock()
	rows := make([]map[string]string, 0, len(s.records))
	for _, v := range s.records {
		if !v.CreatedAt.Before(q.From) && !v.CreatedAt.After(q.To) {
			rows = append(rows, map[string]string{"recordId": v.ID, "payload": v.Payload, "status": v.State})
		}
	}
	s.mu.Unlock()
	simulatorJSON(w, http.StatusOK, rows)
}
func (s *LocalPlategaSimulator) create(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Method  int `json:"paymentMethod"`
		Details struct {
			Amount   json.RawMessage `json:"amount"`
			Currency string          `json:"currency"`
		} `json:"paymentDetails"`
		Description string `json:"description"`
		Payload     string `json:"payload"`
		Return      string `json:"return"`
		Failed      string `json:"failedUrl"`
		Metadata    struct {
			UserID    string `json:"userId"`
			UserEmail string `json:"user_email,omitempty"`
		} `json:"metadata"`
	}
	if !simulatorDecode(w, r, &request) {
		simulatorJSON(w, 400, map[string]string{"error": "invalid_fixture_request"})
		return
	}
	minor, err := exactMinor(request.Details.Amount)
	if err != nil || !knownPlategaMethod(request.Method) || request.Details.Currency != "RUB" || len(request.Payload) == 0 || len(request.Payload) > 2048 {
		simulatorJSON(w, 400, map[string]string{"error": "invalid_fixture_request"})
		return
	}
	s.mu.Lock()
	if len(s.records) >= 1024 {
		s.mu.Unlock()
		simulatorJSON(w, 503, map[string]string{"error": "simulator_capacity"})
		return
	}
	fault := s.nextFault
	s.nextFault = ""
	if fault == "reject_next_create" {
		s.mu.Unlock()
		simulatorJSON(w, 400, map[string]any{"statusCode": 400, "message": "synthetic no-side-effect rejection"})
		return
	}
	v := simulatedTransaction{ID: uuid.NewString(), Merchant: LocalSimulatorMerchant, State: "PENDING", Method: "SBPQR", Payload: request.Payload, Return: request.Return, CreatedAt: s.now().UTC()}
	if request.Method != 2 {
		v.Method = "METHOD_" + strconv.Itoa(request.Method)
	}
	v.Details.Amount = minorJSON(minor)
	v.Details.Currency = "RUB"
	s.records[v.ID] = v
	s.mu.Unlock()
	if fault == "lose_next_create_response" {
		if h, ok := w.(http.Hijacker); ok {
			if conn, _, e := h.Hijack(); e == nil {
				conn.Close()
				return
			}
		}
		return
	}
	simulatorJSON(w, 200, map[string]string{"transactionId": v.ID, "merchantId": v.Merchant, "status": v.State, "redirect": s.redirectOrigin + "/simulated/" + v.ID})
}

func (s *LocalPlategaSimulator) paymentPage(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	v, ok := s.records[r.PathValue("id")]
	s.mu.Unlock()
	if !ok {
		simulatorJSON(w, http.StatusNotFound, map[string]string{"error": "simulated_transaction_missing"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	_, _ = fmt.Fprintf(w, "<!doctype html><html lang=\"ru\"><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>Тестовая оплата</title><main><h1>Тестовая оплата</h1><p>Изолированная проверка. Деньги не списываются.</p><p>Сумма: %s %s</p><p>Статус: %s</p>", html.EscapeString(v.Details.Amount.String()), html.EscapeString(v.Details.Currency), html.EscapeString(v.State))
	if v.State == "PENDING" {
		_, _ = fmt.Fprintf(w, "<form method=\"post\" action=\"/simulated/%s/CONFIRMED\"><button type=\"submit\">Имитировать успешную оплату</button></form><form method=\"post\" action=\"/simulated/%s/CANCELED\"><button type=\"submit\">Имитировать отклонённую оплату</button></form>", html.EscapeString(v.ID), html.EscapeString(v.ID))
	} else {
		_, _ = fmt.Fprint(w, "<p>Результат тестовой оплаты зафиксирован.</p>")
		if safeStageReturn(v.Return, s.redirectOrigin) {
			_, _ = fmt.Fprint(w, "<a href=\""+html.EscapeString(v.Return)+"\">Вернуться в Fusion</a>")
		}
	}
	_, _ = fmt.Fprint(w, "</main></html>")
}

func safeStageReturn(value, origin string) bool {
	u, err := url.Parse(value)
	if err != nil || value == "" || u.Scheme+"://"+u.Host != origin || u.User != nil || u.RawPath != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if !strings.HasPrefix(u.Path, "/orders/") {
		return false
	}
	return exactID(strings.TrimPrefix(u.Path, "/orders/"))
}

func (s *LocalPlategaSimulator) completePaymentPage(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != s.redirectOrigin || r.ContentLength != 0 || (r.PathValue("state") != "CONFIRMED" && r.PathValue("state") != "CANCELED") {
		http.Error(w, "invalid_test_payment", http.StatusBadRequest)
		return
	}
	v, status := s.setTransactionState(r.PathValue("id"), r.PathValue("state"))
	if status != http.StatusOK {
		simulatorJSON(w, status, map[string]string{"error": "test_payment_transition_rejected"})
		return
	}
	if safeStageReturn(v.Return, s.redirectOrigin) {
		http.Redirect(w, r, v.Return, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/simulated/"+v.ID, http.StatusSeeOther)
}
func (s *LocalPlategaSimulator) lookup(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	v, ok := s.records[r.PathValue("id")]
	s.mu.Unlock()
	if !ok {
		simulatorJSON(w, 404, map[string]string{"error": "simulated_transaction_missing"})
		return
	}
	simulatorJSON(w, 200, v)
}
func (s *LocalPlategaSimulator) inventory(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	records := make([]simulatedTransaction, 0, len(s.records))
	for _, v := range s.records {
		records = append(records, v)
	}
	s.mu.Unlock()
	simulatorJSON(w, 200, map[string]any{"simulated": true, "durable": false, "transactions": records})
}
func (s *LocalPlategaSimulator) transition(w http.ResponseWriter, r *http.Request) {
	// No amount/payload mutation API. Repeated terminal observations are stable.
	if r.ContentLength != 0 {
		simulatorJSON(w, 400, map[string]string{"error": "empty_body_required"})
		return
	}
	v, status := s.setTransactionState(r.PathValue("id"), r.PathValue("state"))
	if status != http.StatusOK {
		message := "invalid_simulated_state"
		if status == http.StatusNotFound {
			message = "simulated_transaction_missing"
		} else if status == http.StatusConflict {
			message = "simulated_terminal_state"
		}
		simulatorJSON(w, status, map[string]string{"error": message})
		return
	}
	simulatorJSON(w, http.StatusOK, v)
}

func (s *LocalPlategaSimulator) setTransactionState(id, next string) (simulatedTransaction, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.records[id]
	if !ok {
		return simulatedTransaction{}, http.StatusNotFound
	}
	if next != "CONFIRMED" && next != "CANCELED" && next != "CHARGEBACKED" {
		return simulatedTransaction{}, http.StatusBadRequest
	}
	if next != v.State && !((v.State == "PENDING" && (next == "CONFIRMED" || next == "CANCELED")) || (v.State == "CONFIRMED" && next == "CHARGEBACKED")) {
		return simulatedTransaction{}, http.StatusConflict
	}
	if next == "CONFIRMED" && v.State == "PENDING" {
		stamp := s.now().UTC().Truncate(time.Microsecond)
		v.PaidAt = &stamp
	}
	v.State = next
	s.records[id] = v
	return v, http.StatusOK
}
func (s *LocalPlategaSimulator) fault(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Mode string `json:"mode"`
	}
	if !simulatorDecode(w, r, &v) || (v.Mode != "none" && v.Mode != "reject_next_create" && v.Mode != "lose_next_create_response") {
		simulatorJSON(w, 400, map[string]string{"error": "invalid_simulated_fault"})
		return
	}
	s.mu.Lock()
	s.nextFault = v.Mode
	s.mu.Unlock()
	simulatorJSON(w, 200, map[string]bool{"simulated": true})
}

// RunLocalPlategaSimulator is a separate opt-in main command. Literal loopback
// binding prevents exposure of test controls through Fusion's serving listener.
func RunLocalPlategaSimulator(ctx context.Context, addr, secret string) error {
	return RunLocalPlategaSimulatorAt(ctx, addr, secret, "https://pay.example.test")
}

func RunLocalPlategaSimulatorAt(ctx context.Context, addr, secret, redirectOrigin string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() || ctx == nil {
		return ErrLocalSimulator
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return ErrLocalSimulator
	}
	sim, err := NewLocalPlategaSimulatorAt(secret, redirectOrigin)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return ErrLocalSimulator
	}
	server := &http.Server{Handler: sim.Handler(), ReadHeaderTimeout: time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return ErrLocalSimulator
		}
		return nil
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := server.Shutdown(drain)
		_ = server.Close()
		<-done
		if err != nil {
			return ErrLocalSimulator
		}
		return nil
	}
}
