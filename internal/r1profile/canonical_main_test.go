package r1profile

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/service"
)

func TestCanonicalMainSQLRealBinaryBootstrapLoginPricingRestartAndRevoke(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := os.Stat("/p214-main")
	require.NoError(t, err, "test requires freshly compiled actual main")
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes'`)
	require.NoError(t, err)
	keys, _ := json.Marshal(map[string]string{"k1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	env := []string{"PATH=/usr/bin:/bin", "TMPDIR=/tmp", "GOTMPDIR=/tmp", "GOMAXPROCS=1", "GOMEMLIMIT=96MiB", "DATABASE_URL=" + f.cfg.DatabaseURL, "MIGRATION_DATABASE_URL=" + migrationFixtureDSN(t, f.cfg), "PORT=8084", "R1_AUTH_REDIS_ADDR=redis:6379", "R1_VERIFIED_CLOCK_SKEW=0s", "JWT_ADMIN_SECRET=" + f.auth.Config.JWTAdminSecret, "JWT_USER_SECRET=" + f.auth.Config.JWTUserSecret, "MFA_ACTIVE_KEY_ID=k1", "MFA_ENCRYPTION_KEYS=" + string(keys), "BOT_TOKEN=" + f.auth.Config.BotToken, "TELEGRAM_EXCHANGE_TTL_SECONDS=120", "TELEGRAM_SESSION_TTL_SECONDS=600", "ADMIN_LOGIN=fixture-owner", "ADMIN_PASSWORD=fixture-owner-password"}
	policy, err := json.Marshal(businessFixturePolicy())
	require.NoError(t, err)
	env = append(env, seedBusinessProcessSettings(t, f, []string{"R1_BUSINESS_POLICY=" + string(policy)})...)
	offer := seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	init := exec.Command("/p214-main", "r1-owner-init")
	init.Env = env
	init.Stdout = io.Discard
	init.Stderr = io.Discard
	require.NoError(t, init.Run())
	var cmd *exec.Cmd
	var done chan error
	stopped := true
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(20 * time.Second):
			cmd.Process.Kill()
			<-done
			t.Fatal("actual main did not drain")
		}
	}
	t.Cleanup(stop)
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	t.Cleanup(client.CloseIdleConnections)
	start := func() {
		cmd = exec.Command("/p214-main")
		cmd.Env = env
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		done = make(chan error, 1)
		require.NoError(t, cmd.Start())
		stopped = false
		go func(c *exec.Cmd, ch chan error) { ch <- c.Wait() }(cmd, done)
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		poll := time.NewTicker(20 * time.Millisecond)
		defer poll.Stop()
		for {
			resp, e := client.Get("http://127.0.0.1:8084/livez")
			if e == nil {
				resp.Body.Close()
				if resp.StatusCode == 200 {
					return
				}
			}
			select {
			case <-deadline.C:
				t.Fatal("actual main failed liveness")
			case <-poll.C:
			}
		}
	}
	request := func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		req, err := http.NewRequest(method, "http://127.0.0.1:8084"+path, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
		require.NoError(t, err)
		return resp.StatusCode, raw, resp.Cookies()
	}
	start()
	assertion := signedCanonicalAssertion(f.auth.Config.BotToken, 34567, time.Now().UTC().Add(-time.Second))
	body, _ := json.Marshal(map[string]string{"initData": assertion})
	status, raw, cookies := request("POST", "/api/auth/telegram/miniapp", string(body), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	user := cookies[0]
	status, raw, _ = request("GET", "/api/user/me", "", user)
	require.Equal(t, 200, status, string(raw))
	require.Contains(t, string(raw), `"has_telegram":true`)
	status, raw, cookies = request("POST", "/api/admin/login", `{"login":"fixture-owner","password":"fixture-owner-password"}`, nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	require.Contains(t, string(raw), `"mfa_setup_required":true`)
	require.Len(t, cookies, 1)
	setupCookie := cookies[0]
	status, raw, _ = request("GET", "/api/admin/security", "", setupCookie)
	require.Equal(t, http.StatusOK, status, string(raw))
	var security struct {
		Revision string `json:"revision"`
	}
	require.NoError(t, json.Unmarshal(raw, &security))
	setupBody, _ := json.Marshal(map[string]string{"action": "setup_mfa", "password": "fixture-owner-password", "expected_revision": security.Revision})
	status, raw, _ = request("POST", "/api/admin/security", string(setupBody), setupCookie)
	require.Equal(t, http.StatusOK, status, string(raw))
	var enrollment service.MFAEnrollment
	require.NoError(t, json.Unmarshal(raw, &enrollment))
	code, err := auth.TOTP(enrollment.Secret, time.Now().Unix()/30)
	require.NoError(t, err)
	enableBody, _ := json.Marshal(map[string]string{"action": "enable_mfa", "password": "fixture-owner-password", "code": code, "expected_revision": enrollment.Revision})
	status, raw, _ = request("POST", "/api/admin/security", string(enableBody), setupCookie)
	require.Equal(t, http.StatusOK, status, string(raw))
	require.Contains(t, string(raw), `"mfa_setup_complete":true`)
	// This local integration fixture reuses a single OTP within its 30-second
	// window; replay rejection itself is asserted by the dedicated MFA test.
	_, err = f.f.DB.Exec(`UPDATE admin_mfa SET last_counter=0 WHERE admin_id=(SELECT id FROM admin_users WHERE login='fixture-owner')`)
	require.NoError(t, err)
	code, err = auth.TOTP(enrollment.Secret, time.Now().Unix()/30)
	require.NoError(t, err)
	loginBody, _ := json.Marshal(map[string]string{"login": "fixture-owner", "password": "fixture-owner-password", "code": code})
	status, raw, cookies = request("POST", "/api/admin/login", string(loginBody), nil)
	require.Equal(t, http.StatusOK, status, string(raw))
	require.Len(t, cookies, 1)
	owner := cookies[0]
	status, raw, _ = request("GET", "/api/admin/me", "", owner)
	require.Equal(t, 200, status, string(raw))
	require.Contains(t, string(raw), `"role":"admin"`)
	for n, want := range map[string]int64{"3": 19900, "4": 24900, "5": 29900, "6": 34900, "10": 54900} {
		status, raw, _ = request("GET", "/api/public/pricing?devices="+n, "", nil)
		require.Equal(t, 200, status, string(raw))
		var value struct {
			Amount    int64 `json:"amount_minor"`
			Available bool  `json:"checkout_available"`
			Pricing   struct {
				Seconds int64 `json:"period_seconds"`
			} `json:"pricing"`
		}
		require.NoError(t, json.Unmarshal(raw, &value))
		require.Equal(t, want, value.Amount)
		require.EqualValues(t, 2592000, value.Pricing.Seconds)
		require.False(t, value.Available, "information must not silently publish sales")
	}
	status, raw, _ = request("GET", "/api/user/devices", "", user)
	require.Equal(t, 200, status, string(raw))
	require.Contains(t, string(raw), `"used":0`)
	status, raw, _ = request("GET", "/api/admin/operations?view=finance&include_test=true&from=2028-02-29T00:00:00Z&to=2028-03-01T00:00:00Z", "", owner)
	require.Equal(t, 200, status, string(raw))
	require.Contains(t, string(raw), `"gross_collected_minor":"822"`)
	status, raw, _ = request("GET", "/api/user/conditions", "", user)
	require.Equal(t, 200, status, string(raw))
	status, raw, _ = request("GET", "/api/user/orders", "", user)
	require.Equal(t, 200, status, string(raw))
	var uid string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=34567`).Scan(&uid))
	acceptPurchaseLegal(t, f, offer, time.Now(), request, user)
	selection, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: uid, Kind: "ordinary_period", ProductRef: offer, Quantity: 4, Currency: "RUB", Revision: 1})
	status, raw, _ = request("POST", "/api/user/orders/quote", string(selection), user)
	require.Equal(t, 201, status, string(raw))
	var quote orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &quote))
	require.EqualValues(t, 24900, quote.AmountMinor)
	var epoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	stop()
	start()
	status, raw, _ = request("GET", "/api/user/me", "", user)
	require.Equal(t, 200, status, string(raw))
	status, raw, _ = request("GET", "/api/user/orders/"+quote.ID, "", user)
	require.Equal(t, 200, status, string(raw))
	var resumed orderdto.ReadView
	require.NoError(t, json.Unmarshal(raw, &resumed))
	require.Equal(t, quote.Purchased, resumed.Purchased)
	var persisted string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&persisted))
	require.Equal(t, epoch, persisted)
	_, err = f.f.DB.Exec(`UPDATE admin_users SET role='moderator' WHERE login='fixture-owner'`)
	require.NoError(t, err)
	status, _, _ = request("GET", "/api/admin/tariffs", "", owner)
	require.Equal(t, 403, status)
	status, _, _ = request("POST", "/api/auth/logout", "{}", user)
	require.Equal(t, 200, status, "owner-selected ordinary snapshot model commits local revocation")
	status, _, _ = request("GET", "/api/user/me", "", user)
	require.Equal(t, 401, status)
	var held bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.False(t, held, "ordinary local logout does not establish a recovery hold")
	stop()
	start()
	status, _, _ = request("GET", "/api/user/me", "", user)
	require.Equal(t, 401, status, "durable local revocation survives process restart")
	stop()
}
