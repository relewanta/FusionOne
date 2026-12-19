package r1profile

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tele "gopkg.in/telebot.v3"
)

const closedTelegramPath = "/api/bot/test-update"

// ClosedTelegramConfig enables only an authenticated, closed TEST receiver.
// Setting it never registers/changes a webhook, starts polling or sends a probe.
type ClosedTelegramConfig struct {
	Secret   string
	Username string
}

func (*ClosedTelegramConfig) String() string   { return "[private TEST Telegram transport]" }
func (*ClosedTelegramConfig) GoString() string { return "[private TEST Telegram transport]" }

type closedTelegram struct {
	bot        *tele.Bot
	policy     *ClosedTestPolicy
	secret     string
	conn       *sql.Conn
	backend    int
	leaseMu    sync.Mutex
	updateMu   sync.Mutex
	closed     bool
	sendFailed atomic.Bool
}

func newClosedTelegram(ctx context.Context, db *sql.DB, c *ClosedTelegramConfig, auth *CanonicalAuthConfig, base http.RoundTripper) (*closedTelegram, error) {
	if db == nil || c == nil || auth == nil || auth.Config == nil || auth.Config.MFAKeys == nil || auth.ClosedTest == nil || !regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`).MatchString(c.Secret) || !regexp.MustCompile(`^[A-Za-z0-9_]{5,32}$`).MatchString(c.Username) {
		return nil, ErrStartup
	}
	token := auth.Config.BotToken
	idText, _, ok := strings.Cut(token, ":")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil || id <= 0 || c.Secret == token || c.Secret == auth.Config.JWTAdminSecret || c.Secret == auth.Config.JWTUserSecret || !auth.Config.MFAKeys.IndependentFrom(c.Secret) {
		return nil, ErrStartup
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, ErrStartup
	}
	t := &closedTelegram{policy: auth.ClosedTest, secret: c.Secret, conn: conn}
	var acquired bool
	// A dedicated physical connection owns this lock for the instance lifetime.
	// It is never returned to the pool with a live session lock.
	err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0)),pg_backend_pid()`, "fusion:closed-telegram:"+idText).Scan(&acquired, &t.backend)
	if err != nil || !acquired {
		t.Close()
		return nil, ErrStartup
	}
	if base == nil {
		base = http.DefaultTransport
	}
	client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrStartup }}
	client.Transport = &closedTelegramSender{base: base, policy: t.policy, token: token, alive: t.alive}
	t.bot, err = tele.NewBot(tele.Settings{Token: token, Offline: true, Synchronous: true, Client: client, OnError: func(error, tele.Context) { t.sendFailed.Store(true) }})
	if err != nil {
		t.Close()
		return nil, ErrStartup
	}
	t.bot.Me = &tele.User{ID: id, Username: c.Username, IsBot: true}
	return t, nil
}

func (t *closedTelegram) alive(ctx context.Context) bool {
	t.leaseMu.Lock()
	defer t.leaseMu.Unlock()
	if t.closed {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var pid int
	return t.conn.QueryRowContext(probe, `SELECT pg_backend_pid()`).Scan(&pid) == nil && pid == t.backend
}

func (t *closedTelegram) Close() error {
	t.leaseMu.Lock()
	defer t.leaseMu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	// Discard the physical connection (and its session lock), even when SQL is
	// unavailable. sql.Conn.Close alone would put a locked connection in the pool.
	_ = t.conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = t.conn.Close()
	return nil
}

func (t *closedTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost || r.URL.Path != closedTelegramPath {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(t.secret)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var update tele.Update
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if d.Decode(&update) != nil || d.Decode(new(any)) != io.EOF || update.ID < 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// No callbacks, edits, group events, files or writes. Repeated read commands
	// may repeat a reply; this endpoint makes no exactly-once delivery claim.
	m := update.Message
	if m == nil || update.Callback != nil || !canonicalPrivateParticipant(m, t.policy) {
		w.WriteHeader(http.StatusOK)
		return
	}
	parts := strings.Fields(m.Text)
	if len(parts) == 0 {
		w.WriteHeader(http.StatusOK)
		return
	}
	command := strings.TrimSuffix(parts[0], "@"+t.bot.Me.Username)
	if command != "/start" && command != "/status" && command != "/orders" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if !t.updateMu.TryLock() {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer t.updateMu.Unlock()
	if !t.alive(r.Context()) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	t.sendFailed.Store(false)
	t.bot.ProcessUpdate(update)
	if t.sendFailed.Load() {
		// A failed/uncertain reply must not look delivered. Telegram may retry a
		// read command; no financial or account mutations occur on this path.
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func canonicalPrivateParticipant(m *tele.Message, policy *ClosedTestPolicy) bool {
	return m != nil && m.Sender != nil && !m.Sender.IsBot && m.Sender.ID > 0 && m.Chat != nil && m.Chat.Type == tele.ChatPrivate && m.Chat.ID == m.Sender.ID && policy.allows(m.Sender.ID)
}

type closedTelegramSender struct {
	base   http.RoundTripper
	policy *ClosedTestPolicy
	token  string
	alive  func(context.Context) bool
}

func (t *closedTelegramSender) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost || r.URL.Scheme != "https" || r.URL.Host != "api.telegram.org" || r.URL.User != nil || r.URL.RawQuery != "" || r.URL.Path != "/bot"+t.token+"/sendMessage" || r.Body == nil || r.Header.Get("Content-Type") != "application/json" || t.policy == nil {
		return nil, ErrStartup
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, (16<<10)+1))
	r.Body.Close()
	if err != nil || len(raw) > 16<<10 {
		return nil, ErrStartup
	}
	var payload struct {
		Chat json.RawMessage `json:"chat_id"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, ErrStartup
	}
	var chat string
	if json.Unmarshal(payload.Chat, &chat) != nil {
		chat = string(payload.Chat)
	}
	id, err := strconv.ParseInt(chat, 10, 64)
	if err != nil || !t.policy.allows(id) || !t.alive(r.Context()) {
		return nil, ErrStartup
	}
	request := r.Clone(r.Context())
	request.Body = io.NopCloser(bytes.NewReader(raw))
	request.ContentLength = int64(len(raw))
	// No HTTP retry or redirect can replay an uncertain Telegram send.
	request.GetBody = nil
	return t.base.RoundTrip(request)
}
