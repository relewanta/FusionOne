package r1profile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestT073SupportSQLForeignTicketReadWriteCloseDenied(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	owner, _ := f.mini(t, 73001)
	other, _ := f.mini(t, 73002)
	message := supportSent(t, f, owner, "TEST private ticket marker")
	for _, cookie := range []*http.Cookie{nil, other, owner} {
		for _, req := range []struct{ method, path, body string }{
			{"GET", "/api/admin/support/messages?ticket_id=" + message.TicketID, ""},
			{"GET", "/api/admin/support/tickets", ""},
			{"POST", "/api/admin/support/close", supportCloseBody(message.TicketID)},
			{"POST", "/api/admin/support/messages", supportBody("forged staff", uuid.NewString(), message.TicketID)},
		} {
			var cookies []*http.Cookie
			if cookie != nil {
				cookies = append(cookies, cookie)
			}
			r := f.request(req.method, req.path, req.body, cookies...)
			require.Equal(t, 401, r.Code, req.path)
			require.NotContains(t, r.Body.String(), message.Text)
		}
	}
	for _, req := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/user/support/messages?ticket_id=" + message.TicketID, "", 403},
		{"POST", "/api/user/support/messages", supportBody("foreign write", uuid.NewString(), message.TicketID), 400},
	} {
		r := f.request(req.method, req.path, req.body, other)
		require.Equal(t, req.status, r.Code)
		require.NotContains(t, r.Body.String(), message.Text)
	}
	var state string
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT state,(SELECT count(*) FROM support_messages WHERE ticket_id=$1) FROM support_tickets WHERE id=$1`, message.TicketID).Scan(&state, &count))
	require.Equal(t, "open", state)
	require.Equal(t, 1, count)
	staff, _ := supportStaffSecurityFixture(t, f, "moderator")
	r := f.request("POST", "/api/admin/support/close", supportCloseBody(message.TicketID), staff)
	require.Equal(t, 200, r.Code, r.Body.String())
}

func TestT073TelegramSQLRealHTTPFailuresTimeoutAndRecovery(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.auth.Config.BotToken = "123:fixture"
	f.auth.ClosedTest, _ = parseClosedTestPolicy(initPolicy)
	var mode atomic.Int32
	var sends atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sends.Add(1)
		require.Equal(t, "/bot123:fixture/sendMessage", r.URL.Path)
		body, e := io.ReadAll(r.Body)
		require.NoError(t, e)
		require.Contains(t, string(body), "987654321")
		switch mode.Load() {
		case 1:
			w.WriteHeader(500)
			io.WriteString(w, `{"ok":false,"error_code":500,"description":"TEST unavailable"}`)
		case 2:
			w.WriteHeader(429)
			io.WriteString(w, `{"ok":false,"error_code":429,"description":"TEST quota","parameters":{"retry_after":1}}`)
		case 3:
			conn, _, e := w.(http.Hijacker).Hijack()
			require.NoError(t, e)
			conn.Close()
		case 4:
			<-r.Context().Done()
		default:
			io.WriteString(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":987654321,"type":"private"},"text":"TEST reply"}}`)
		}
	}))
	defer server.Close()
	base := server.Client().Transport.(*http.Transport).Clone()
	base.Proxy = nil
	base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	base.TLSClientConfig.ServerName = "example.com" // httptest certificate SAN, verification remains enabled.
	defer base.CloseIdleConnections()
	transport, e := newClosedTelegram(t.Context(), f.f.DB, &ClosedTelegramConfig{Secret: closedTelegramFixtureSecret, Username: "fixture_bot"}, &f.auth, base)
	require.NoError(t, e)
	defer transport.Close()
	transport.bot.Handle("/start", func(c tele.Context) error { return c.Send("TEST reply") })
	request := func() int {
		r := httptest.NewRequest("POST", closedTelegramPath, strings.NewReader(`{"update_id":1,"message":{"message_id":1,"from":{"id":987654321},"chat":{"id":987654321,"type":"private"},"text":"/start"}}`))
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", closedTelegramFixtureSecret)
		w := httptest.NewRecorder()
		transport.ServeHTTP(w, r)
		require.Empty(t, w.Body.String(), "transport credentials/errors must remain private")
		return w.Code
	}
	for i, name := range []string{"unavailable", "rate_limit", "connection_loss", "timeout"} {
		t.Run(name, func(t *testing.T) {
			before := sends.Load()
			mode.Store(int32(i + 1))
			began := time.Now()
			require.Equal(t, 502, request())
			require.Equal(t, before+1, sends.Load(), "no implicit uncertain-send retry")
			elapsed := time.Since(began)
			require.Less(t, elapsed, 6*time.Second)
			if i == 3 {
				require.GreaterOrEqual(t, elapsed, 3500*time.Millisecond)
			}
			mode.Store(0)
			require.Equal(t, 200, request(), "receiver lock and failure flag recover")
			require.Equal(t, before+2, sends.Load())
		})
	}
}

// An actual dump/restore of this disposable database exercises the same
// BeginRestore/CompleteSnapshotRestore barrier used by the host commands.
func TestT073MiniSQLDumpRestoreOldAssertionsFreshLoginAndMFAPreserved(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	old, assertion := f.mini(t, 73003)
	staff, id := supportStaffSecurityFixture(t, f, "admin")
	secret := "JBSWY3DPEHPK3PXP"
	cipher, e := f.auth.Config.MFAKeys.Encrypt(strconv.Itoa(id), secret)
	require.NoError(t, e)
	_, e = f.f.DB.Exec(`UPDATE admin_mfa SET secret=$2,enabled=true,last_counter=42 WHERE admin_id=$1`, id, cipher)
	require.NoError(t, e)
	var password, login string
	require.NoError(t, f.f.DB.QueryRow(`SELECT login,password_hash FROM admin_users WHERE id=$1`, id).Scan(&login, &password))
	require.NoError(t, f.startup.close())
	var name string
	require.NoError(t, f.f.DB.QueryRow(`SELECT current_database()`).Scan(&name))
	dsn, e := url.Parse(os.Getenv("INTEGRATION_DATABASE_URL"))
	require.NoError(t, e)
	dsn.Path = "/" + name
	tool := func(binary string, input []byte, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, binary, args...)
		command.Stdin = bytes.NewReader(input)
		var stdout, stderr bytes.Buffer
		command.Stdout = &stdout
		command.Stderr = &stderr
		require.NoError(t, command.Run(), "owned database tool: %s", stderr.String())
		return stdout.Bytes()
	}
	dump := tool("pg_dump", nil, "--format=custom", "--dbname="+dsn.String())
	require.NotEmpty(t, dump)
	snapshotHash := sha256.Sum256(dump)
	tool("pg_restore", dump, "--clean", "--if-exists", "--exit-on-error", "--single-transaction", "--dbname="+dsn.String())
	sales, e := v1candidate.NewSalesStore(f.f.DB, func() time.Time { return f.now }, nil)
	require.NoError(t, e)
	f.advance(2 * time.Second)
	epoch, e := sales.BeginRestore(t.Context())
	require.NoError(t, e)
	started, e := NewStartup(t.Context(), f.cfg)
	require.NoError(t, e)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	require.Equal(t, 503, f.request("POST", "/api/auth/telegram/miniapp", assertion).Code)
	var revision int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&revision))
	require.NoError(t, sales.CompleteSnapshotRestore(t.Context(), epoch, revision, hex.EncodeToString(snapshotHash[:])))
	for _, cookie := range []*http.Cookie{nil, old} {
		var cookies []*http.Cookie
		if cookie != nil {
			cookies = append(cookies, cookie)
		}
		r := f.request("POST", "/api/auth/telegram/miniapp", assertion, cookies...)
		require.Equal(t, 401, r.Code)
		for _, cleared := range r.Result().Cookies() {
			require.Empty(t, cleared.Value, "DR may clear an old cookie, never mint a family")
			require.Negative(t, cleared.MaxAge)
		}
	}
	require.Equal(t, 401, f.request("GET", "/api/user/me", "", old).Code)
	require.Equal(t, 401, f.request("GET", "/api/admin/me", "", staff).Code)
	boundary, _ := json.Marshal(map[string]string{"initData": signedCanonicalAssertion(f.auth.Config.BotToken, 73003, f.now)})
	require.Equal(t, 401, f.request("POST", "/api/auth/telegram/miniapp", string(boundary)).Code, "completion equality is not fresh")
	f.advance(2 * time.Second)
	fresh, _ := f.mini(t, 73003)
	require.Equal(t, 200, f.request("GET", "/api/user/me", "", fresh).Code)
	var hash, restoredCipher string
	var enabled bool
	var counter int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT a.password_hash,m.secret,m.enabled,m.last_counter FROM admin_users a JOIN admin_mfa m ON m.admin_id=a.id WHERE a.id=$1`, id).Scan(&hash, &restoredCipher, &enabled, &counter))
	require.Equal(t, password, hash)
	require.NoError(t, bcrypt.CompareHashAndPassword([]byte(hash), []byte("fixture-staff-password")))
	require.Equal(t, cipher, restoredCipher)
	require.True(t, enabled)
	require.EqualValues(t, 42, counter)
	plain, e := f.auth.Config.MFAKeys.Decrypt(strconv.Itoa(id), restoredCipher)
	require.NoError(t, e)
	require.Equal(t, secret, plain)
	code, e := auth.TOTP(secret, f.now.Unix()/30)
	require.NoError(t, e)
	body, _ := json.Marshal(map[string]string{"login": login, "password": "fixture-staff-password"})
	mfaRequired := f.request("POST", "/api/admin/login", string(body))
	require.Equal(t, 200, mfaRequired.Code)
	require.Contains(t, mfaRequired.Body.String(), `"mfa_required":true`)
	require.Empty(t, mfaRequired.Result().Cookies(), "MFA remains required")
	body, _ = json.Marshal(map[string]string{"login": login, "password": "fixture-staff-password", "code": code})
	r := f.request("POST", "/api/admin/login", string(body))
	require.Equal(t, 200, r.Code, r.Body.String())
	require.Len(t, r.Result().Cookies(), 1)
}
