package r1profile

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"remnawave-fusion/internal/bot"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"strings"
	"testing"
	"time"
)

const matrixBotToken = "123:synthetic-matrix-only"
const matrixTicketSecret = "MATRIX-PRIVATE-TICKET"

type matrixMiniBot struct {
	p                                    *matrixFileProof
	runtime                              *Sessions
	sm                                   *state.Manager
	capture                              *assemblyOTP
	wire                                 *assemblyTelegram
	telegram                             *tele.Bot
	oldMini, lastMini                    *http.Cookie
	oldAssertion, oldOTP, email, oldLink string
	pendingID, requests                  int
	linkUser                             uuid.UUID
}

func matrixAssertion(id int64, at time.Time) string {
	user := fmt.Sprintf(`{"id":%d,"first_name":"Synthetic"}`, id)
	fields := url.Values{"auth_date": {fmt.Sprint(at.Unix())}, "user": {user}}
	seed := hmac.New(sha256.New, []byte("WebAppData"))
	seed.Write([]byte(matrixBotToken))
	mac := hmac.New(sha256.New, seed.Sum(nil))
	mac.Write([]byte("auth_date=" + fields.Get("auth_date") + "\nuser=" + user))
	fields.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return fields.Encode()
}
func (m *matrixMiniBot) request(method, path string, body map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "https://example.test"+path, strings.NewReader(string(raw)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://example.test")
	m.requests++
	r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", m.requests)
	for _, c := range cookies {
		if c != nil {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	m.runtime.HTTP.ServeHTTP(w, r)
	return w
}
func (m *matrixMiniBot) mini(raw string, cookie *http.Cookie) *httptest.ResponseRecorder {
	if cookie == nil {
		return m.request("POST", "/api/auth/telegram/miniapp", map[string]string{"initData": raw})
	}
	return m.request("POST", "/api/auth/telegram/miniapp", map[string]string{"initData": raw}, cookie)
}
func (m *matrixMiniBot) callback(sender int64, endpoint, data string) string {
	payload := "\f" + endpoint
	if data != "" {
		payload += "|" + data
	}
	m.telegram.ProcessUpdate(tele.Update{ID: 1, Callback: &tele.Callback{ID: "matrix", Sender: &tele.User{ID: sender}, Message: &tele.Message{ID: 1, Chat: &tele.Chat{ID: sender, Type: tele.ChatPrivate}}, Data: payload}})
	return m.wire.take()
}
func (m *matrixMiniBot) link(t *testing.T) string {
	t.Helper()
	policy, err := m.p.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	token, err := policy.IssueUser(matrixKey, m.linkUser, "", m.p.now, time.Hour)
	require.NoError(t, err)
	w := m.request("GET", "/api/user/link/telegram", nil, &http.Cookie{Name: "user_token", Value: token})
	require.Equal(t, 200, w.Code, w.Body.String())
	var b map[string]string
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &b))
	u, err := url.Parse(b["link"])
	require.NoError(t, err)
	challenge := u.Query().Get("start")
	require.NotEmpty(t, challenge)
	return challenge
}
func matrixMiniBotSnapshot(t *testing.T, p *matrixFileProof) *matrixMiniBot {
	t.Helper()
	m := &matrixMiniBot{p: p, sm: state.New(os.Getenv("INTEGRATION_REDIS_ADDR")), capture: &assemblyOTP{}, wire: &assemblyTelegram{}, email: uuid.NewString() + "@example.test"}
	t.Cleanup(func() { _ = m.sm.Client().Close() })
	var err error
	m.telegram, err = tele.NewBot(tele.Settings{Token: matrixBotToken, Offline: true, Synchronous: true, Client: &http.Client{Transport: m.wire}, OnError: func(err error, _ tele.Context) { t.Errorf("matrix dispatch: %v", err) }})
	require.NoError(t, err)
	m.telegram.Me = &tele.User{ID: 123, Username: "synthetic_matrix_bot"}
	cfg := &config.Config{JWTAdminSecret: matrixKey, JWTUserSecret: matrixKey, BotToken: matrixBotToken, MFAKeys: p.mfaKeys, TelegramExchangeTTLSeconds: 300, TelegramSessionTTLSeconds: 3600}
	a := service.NewAuthService(p.repo, m.sm, m.capture, nil)
	links := service.NewAccountLinkService(p.repo, m.sm, nil, nil)
	services := &service.Services{Auth: a, AccountLink: links, Support: service.NewSupportService(cfg, p.repo, nil)}
	skew := time.Second
	m.runtime, err = AssembleSessions(SessionConfig{Primary: p.primary, VerifiedSkew: &skew, Now: func() time.Time { return p.now }, Config: cfg, Repo: p.repo, Auth: a, Links: links,
		Web: web.NewHandler(cfg, p.repo, services, nil, nil, m.sm, m.telegram, nil, nil), Admin: admin.NewHandler(cfg, p.repo, services, nil, m.sm, m.capture), Bot: bot.NewHandler(cfg, p.repo, services, nil, m.sm, m.telegram, nil)})
	require.NoError(t, err)
	// Existing stable accounts are in the actual old legacy snapshot.
	_, err = p.repo.DB().Exec(`UPDATE users SET telegram_id=8860123 WHERE id=$1`, p.owner)
	require.NoError(t, err)
	var banned string
	require.NoError(t, p.primary.QueryRow(`SELECT user_id FROM remote_identities WHERE remote_ref='fixture/retired'`).Scan(&banned))
	_, err = p.repo.DB().Exec(`UPDATE users SET telegram_id=99 WHERE id=$1`, banned)
	require.NoError(t, err)
	_, err = p.repo.DB().Exec(`UPDATE admin_users SET telegram_id=CASE login WHEN 'remove' THEN 77 WHEN 'healthy' THEN 78 WHEN 'downgrade' THEN 79 ELSE telegram_id END`)
	require.NoError(t, err)
	pending := &repository.AdminUser{Login: "stale-pending", PasswordHash: "unused", Role: "admin", Name: "Synthetic"}
	require.NoError(t, p.repo.AdminUser.Create(t.Context(), pending))
	m.pendingID = pending.ID
	cipher, err := p.mfaKeys.Encrypt(fmt.Sprint(pending.ID), "JBSWY3DPEHPK3PXP")
	require.NoError(t, err)
	ok, err := p.repo.StorePendingMFA(t.Context(), pending.ID, cipher)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, p.repo.Settings.Set(t.Context(), "support_channel", "both"))
	require.NoError(t, p.repo.Ticket.CreateMessage(t.Context(), &repository.TicketMessage{TicketID: "matrix-ticket", SenderType: "user", SenderID: p.owner.String(), Text: matrixTicketSecret}))
	require.Contains(t, m.callback(77, "admin_ticket_view", "matrix-ticket"), matrixTicketSecret)
	m.oldAssertion = matrixAssertion(8860123, p.now)
	w := m.mini(m.oldAssertion, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	m.oldMini = w.Result().Cookies()[0]
	m.lastMini = m.oldMini
	w = m.request("POST", "/api/auth/send-code", map[string]string{"email": m.email})
	require.Equal(t, 200, w.Code, w.Body.String())
	m.oldOTP = m.capture.code
	require.NotEmpty(t, m.oldOTP)
	u, err := p.repo.User.EnsureUserEmail(t.Context(), uuid.NewString()+"@example.test")
	require.NoError(t, err)
	m.linkUser = u.ID
	m.oldLink = m.link(t)
	require.NoError(t, m.sm.Set(19998, "confirm_tg_link", p.oldEpoch+"|"+m.oldLink))
	return m
}
func (m *matrixMiniBot) held(t *testing.T) {
	t.Helper()
	require.Equal(t, 503, m.mini(m.oldAssertion, m.oldMini).Code)
	require.Equal(t, 503, m.request("POST", "/api/auth/verify", map[string]string{"email": m.email, "code": m.oldOTP}).Code)
	for _, sender := range []int64{77, 78, 99, 19998} {
		require.Contains(t, m.callback(sender, "admin_ticket_view", "matrix-ticket"), "Сервис восстанавливается")
	}
	// Text/media cannot consume restored bot state while held.
	for _, media := range []bool{false, true} {
		message := &tele.Message{ID: 2, Sender: &tele.User{ID: 19998}, Chat: &tele.Chat{ID: 19998, Type: tele.ChatPrivate}, Text: "stale pending"}
		if media {
			message.Text = ""
			message.Document = &tele.Document{File: tele.File{FileID: "synthetic", FileSize: 1}, FileName: "fixture.txt"}
		}
		m.telegram.ProcessUpdate(tele.Update{ID: 2, Message: message})
		require.Contains(t, m.wire.take(), "Сервис восстанавливается")
	}
}
func (m *matrixMiniBot) verify(t *testing.T) {
	t.Helper()
	p := m.p
	// Each restore really reinstates the old pending row before offline hold.
	pending, err := p.repo.AdminMFA(t.Context(), m.pendingID)
	require.NoError(t, err)
	require.Nil(t, pending)
	require.Equal(t, m.oldOTP, m.sm.Client().Get(t.Context(), "otp:r1:"+p.oldEpoch+":"+m.email).Val(), "old Redis challenge still exists")
	require.Equal(t, m.linkUser.String(), m.sm.Client().Get(t.Context(), "tg_link:r1:"+p.oldEpoch+":"+m.oldLink).Val())
	require.Equal(t, 401, m.mini(m.oldAssertion, nil).Code)
	require.Equal(t, 401, m.mini(m.oldAssertion, m.oldMini).Code)
	require.Equal(t, 401, m.mini(m.oldAssertion, m.lastMini).Code)
	require.Equal(t, 401, m.request("GET", "/api/user/me", nil, m.lastMini).Code)
	w := m.request("POST", "/api/auth/verify", map[string]string{"email": m.email, "code": m.oldOTP})
	require.Equal(t, 401, w.Code, w.Body.String())
	require.Empty(t, w.Result().Cookies())
	policy, err := p.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	// Both sides of the strict completion+known-skew boundary, including a
	// pre-completion assertion with an allowed future timestamp.
	p.now = policy.CompletedAt.Add(policy.AllowedClockSkew + 2*time.Second)
	for _, at := range []time.Time{policy.CompletedAt.Add(-time.Second), policy.CompletedAt.Add(policy.AllowedClockSkew)} {
		w = m.mini(matrixAssertion(8860123, at), nil)
		require.Equal(t, 401, w.Code, w.Body.String())
		require.Empty(t, w.Result().Cookies())
	}
	raw := matrixAssertion(8860123, p.now)
	w = m.mini(raw, nil)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Len(t, w.Result().Cookies(), 1)
	m.lastMini = w.Result().Cookies()[0]
	claims, err := policy.ValidateUser(m.lastMini.Value, matrixKey, p.now)
	require.NoError(t, err)
	require.Equal(t, p.lastEpoch, claims.RestoreEpoch)
	require.NotEmpty(t, claims.SessionFamily)
	w = m.mini(raw, m.lastMini)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Empty(t, w.Result().Cookies(), "resume does not extend family")
	w = m.mini(matrixAssertion(99, p.now), nil)
	require.Equal(t, 401, w.Code, w.Body.String())
	require.Empty(t, w.Result().Cookies(), "fresh assertion cannot revive a banned account")
	w = m.request("POST", "/api/auth/send-code", map[string]string{"email": m.email})
	require.Equal(t, 200, w.Code, w.Body.String())
	code := m.capture.code
	w = m.request("POST", "/api/auth/verify", map[string]string{"email": m.email, "code": code})
	require.Equal(t, 200, w.Code, w.Body.String())
	require.NotEmpty(t, w.Result().Cookies())
	require.Equal(t, 401, m.request("POST", "/api/auth/verify", map[string]string{"email": m.email, "code": code}).Code)
	require.NotContains(t, m.callback(77, "admin_ticket_view", "matrix-ticket"), matrixTicketSecret, "removed staff cannot regain privilege from old dump")
	require.Contains(t, m.callback(78, "admin_ticket_view", "matrix-ticket"), matrixTicketSecret, "healthy current staff still works")
	require.Contains(t, m.callback(99, "admin_ticket_close", "matrix-ticket"), "Доступ требует проверки владельца")
	require.Contains(t, m.callback(19998, "confirm_link_exec", ""), "Ссылка устарела")
	_, err = p.repo.User.GetByTelegramID(t.Context(), 19998)
	require.ErrorIs(t, err, sql.ErrNoRows)
	freshLink := m.link(t)
	require.NoError(t, m.sm.Set(19999, "confirm_tg_link", p.lastEpoch+"|"+freshLink))
	require.Contains(t, m.callback(19999, "confirm_link_exec", ""), "Telegram успешно привязан")
	linked, err := p.repo.User.GetByTelegramID(t.Context(), 19999)
	require.NoError(t, err)
	require.Equal(t, m.linkUser, linked.ID)
	// Enabled MFA remains byte-identical even after fresh Mini/OTP/bot work.
	matrixVerifyPreserved(t, p)
}
