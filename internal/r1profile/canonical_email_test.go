package r1profile

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type capturedSMTP struct{ Recipient, Body string }

func canonicalSMTP(t *testing.T, faults ...*atomic.Int32) (int, string, <-chan capturedSMTP) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "owned SMTP fixture CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	require.NoError(t, err)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, pub, key)
	require.NoError(t, err)
	caFile := filepath.Join(t.TempDir(), "smtp-fixture-ca.pem")
	require.NoError(t, os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	messages := make(chan capturedSMTP, 8)
	closed := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	connections := map[net.Conn]bool{}
	go func() {
		defer close(closed)
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			mu.Lock()
			connections[conn] = true
			mu.Unlock()
			wg.Add(1)
			go func(raw net.Conn) {
				defer wg.Done()
				defer raw.Close()
				defer func() { mu.Lock(); delete(connections, raw); mu.Unlock() }()
				raw.SetDeadline(time.Now().Add(10 * time.Second))
				mode := int32(0)
				if len(faults) > 0 {
					mode = faults[0].Load()
				}
				if mode == 1 {
					return
				} // EOF before greeting.
				if mode == 2 {
					raw.Write([]byte("421 TEST temporarily unavailable\r\n"))
					return
				}
				if mode == 3 {
					raw.SetDeadline(time.Now().Add(30 * time.Second))
					raw.Read(make([]byte, 1))
					return
				} // Stall until sender deadline closes TCP.
				var conn net.Conn = raw
				reader := textproto.NewReader(bufio.NewReader(conn))
				writer := bufio.NewWriter(conn)
				send := func(s string) bool {
					if _, e := writer.WriteString(s + "\r\n"); e != nil {
						return false
					}
					return writer.Flush() == nil
				}
				if !send("220 fixture ESMTP") {
					return
				}
				secure := false
				recipient := ""
				for {
					line, e := reader.ReadLine()
					if e != nil {
						return
					}
					upper := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						if !send("250-fixture\r\n250-STARTTLS\r\n250 SIZE 65536") {
							return
						}
					case upper == "STARTTLS":
						if secure || !send("220 Ready for TLS") {
							return
						}
						encrypted := tls.Server(raw, &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{cert, der}, PrivateKey: key}}})
						if encrypted.Handshake() != nil {
							return
						}
						conn = encrypted
						reader = textproto.NewReader(bufio.NewReader(conn))
						writer = bufio.NewWriter(conn)
						secure = true
					case strings.HasPrefix(upper, "MAIL FROM:"):
						if !secure {
							send("530 TLS required")
							return
						}
						if !send("250 OK") {
							return
						}
					case strings.HasPrefix(upper, "RCPT TO:"):
						if mode == 4 {
							send("451 TEST retry recipient later")
							return
						}
						recipient = strings.TrimSpace(line[len("RCPT TO:"):])
						if !send("250 OK") {
							return
						}
					case upper == "DATA":
						if !secure || !send("354 End with dot") {
							return
						}
						body, e := io.ReadAll(io.LimitReader(reader.DotReader(), 65537))
						if e != nil || len(body) > 65536 {
							return
						}
						if mode == 5 {
							return
						} // Uncertain DATA acceptance: no final acknowledgement.
						messages <- capturedSMTP{recipient, string(body)}
						if !send("250 Queued") {
							return
						}
					case upper == "QUIT":
						send("221 Bye")
						return
					default:
						if !send("502 Unsupported") {
							return
						}
					}
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-closed
		mu.Lock()
		for c := range connections {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	return listener.Addr().(*net.TCPAddr).Port, caFile, messages
}
func TestCanonicalEmailSQLActualMainSTARTTLSChallengeReplayBanAndRestart(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	_, err := os.Stat("/p215-main")
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes'`)
	require.NoError(t, err)
	var faults atomic.Int32
	port, ca, messages := canonicalSMTP(t, &faults)
	keys, _ := json.Marshal(map[string]string{"k1": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))})
	env := []string{"PATH=/usr/bin:/bin", "TMPDIR=/tmp", "GOTMPDIR=/tmp", "GOMAXPROCS=1", "GOMEMLIMIT=96MiB", "DATABASE_URL=" + f.cfg.DatabaseURL, "PORT=8085", "R1_AUTH_REDIS_ADDR=redis:6379", "R1_VERIFIED_CLOCK_SKEW=0s", "JWT_ADMIN_SECRET=" + f.auth.Config.JWTAdminSecret, "JWT_USER_SECRET=" + f.auth.Config.JWTUserSecret, "MFA_ACTIVE_KEY_ID=k1", "MFA_ENCRYPTION_KEYS=" + string(keys), "SMTP_HOST=127.0.0.1", "SMTP_PORT=" + strconv.Itoa(port), "SMTP_FROM=fixture@example.test", "SSL_CERT_FILE=" + ca}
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
		case e := <-done:
			require.NoError(t, e)
		case <-time.After(20 * time.Second):
			cmd.Process.Kill()
			<-done
			t.Fatal("email main failed shutdown")
		}
	}
	t.Cleanup(stop)
	client := &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{Proxy: nil}}
	t.Cleanup(client.CloseIdleConnections)

	realIP := "192.0.2.10"
	type result struct {
		status  int
		raw     []byte
		cookies []*http.Cookie
		err     error
	}
	call := func(method, path, body string, cookie *http.Cookie) result {
		req, e := http.NewRequest(method, "http://127.0.0.1:8085"+path, strings.NewReader(body))
		if e != nil {
			return result{err: e}
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Real-IP", realIP)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, e := client.Do(req)
		if e != nil {
			return result{err: e}
		}
		defer resp.Body.Close()
		raw, e := io.ReadAll(io.LimitReader(resp.Body, 65536))
		return result{resp.StatusCode, raw, resp.Cookies(), e}
	}
	request := func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		r := call(method, path, body, cookie)
		require.NoError(t, r.err)
		return r.status, r.raw, r.cookies
	}

	start := func() {
		cmd = exec.Command("/p215-main")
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
			resp, e := client.Get("http://127.0.0.1:8085/livez")
			if e == nil {
				resp.Body.Close()
				if resp.StatusCode == 200 {
					return
				}
			}
			select {
			case <-deadline.C:
				t.Fatal("email main not live")
			case <-poll.C:
			}
		}
	}
	start()
	getCode := func(email string) string {
		send, _ := json.Marshal(map[string]string{"email": email})
		status, raw, _ := request("POST", "/api/auth/send-code", string(send), nil)
		require.Equal(t, 200, status, string(raw))
		select {
		case m := <-messages:
			require.Equal(t, "<"+email+">", m.Recipient)
			match := regexp.MustCompile(`>([0-9]{6})</div>`).FindStringSubmatch(m.Body)
			require.Len(t, match, 2)
			return match[1]
		case <-time.After(3 * time.Second):
			t.Fatal("owned SMTP did not capture OTP")
			return ""
		}
	}
	for mode, name := range []string{"eof", "unavailable", "timeout", "recipient", "uncertain-data"} {
		t.Run("transport_"+name, func(t *testing.T) {
			email := "test-" + name + "@example.test"
			realIP = "192.0.2." + strconv.Itoa(30+mode)
			faults.Store(int32(mode + 1))
			began := time.Now()
			status, raw, cookies := request("POST", "/api/auth/send-code", `{"email":"`+email+`"}`, nil)
			require.Equal(t, 503, status, string(raw))
			require.Empty(t, cookies)
			require.Less(t, time.Since(began), 14*time.Second, "SMTP must finish before HTTP WriteTimeout")
			require.NotContains(t, string(raw), "421")
			require.NotContains(t, string(raw), "451")
			var count int
			require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE verified_email=$1`, email).Scan(&count))
			require.Zero(t, count)
			faults.Store(0)
			code := getCode(email)
			body, _ := json.Marshal(map[string]string{"email": email, "code": code})
			status, raw, cookies = request("POST", "/api/auth/verify", string(body), nil)
			require.Equal(t, 200, status, string(raw))
			require.Len(t, cookies, 1)
			status, _, _ = request("POST", "/api/auth/verify", string(body), nil)
			require.Equal(t, 401, status)
		})
	}
	realIP = "192.0.2.10"
	code := getCode("signup@example.test")
	verify, _ := json.Marshal(map[string]string{"email": "signup@example.test", "code": code})
	status, raw, cookies := request("POST", "/api/auth/verify", string(verify), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	cookie := cookies[0]
	require.True(t, cookie.HttpOnly)
	require.True(t, cookie.Secure)
	status, _, _ = request("POST", "/api/auth/verify", string(verify), nil)
	require.Equal(t, 401, status)
	status, raw, _ = request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 200, status, string(raw))
	require.Contains(t, string(raw), `"email":"signup@example.test"`)
	stop()
	start()
	status, raw, _ = request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 200, status, string(raw))
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE verified_email='signup@example.test'`).Scan(&count))
	require.Equal(t, 1, count)
	_, err = f.f.DB.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture' WHERE verified_email='signup@example.test'`)
	require.NoError(t, err)
	code = getCode("signup@example.test")
	verify, _ = json.Marshal(map[string]string{"email": "signup@example.test", "code": code})
	status, _, _ = request("POST", "/api/auth/verify", string(verify), nil)
	require.Equal(t, 401, status)
	status, _, _ = request("GET", "/api/user/me", "", cookie)
	require.Equal(t, 401, status)
	// Expiry is performed by Redis itself, without sleeping ten minutes or using
	// a fake verifier. Confirm original TTL then expire that exact owned key.
	realIP = "192.0.2.11"
	code = getCode("expiry@example.test")
	var currentEpoch string
	require.NoError(t, f.f.DB.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&currentEpoch))
	keyName := "otp:r1:" + currentEpoch + ":expiry@example.test"
	ttl, e := f.auth.State.Client().PTTL(t.Context(), keyName).Result()
	require.NoError(t, e)
	require.Greater(t, ttl, 9*time.Minute)
	require.LessOrEqual(t, ttl, 10*time.Minute)
	require.NoError(t, f.auth.State.Client().PExpireAt(t.Context(), keyName, time.Unix(0, 0)).Err())
	expired, _ := json.Marshal(map[string]string{"email": "expiry@example.test", "code": code})
	status, _, _ = request("POST", "/api/auth/verify", string(expired), nil)
	require.Equal(t, 401, status)
	// The three-attempt counter is account/challenge scoped and cannot be
	// bypassed by submitting the correct code after exhausting it.
	realIP = "192.0.2.12"
	code = getCode("attempts@example.test")
	wrong := "000000"
	if code == wrong {
		wrong = "000001"
	}
	bad, _ := json.Marshal(map[string]string{"email": "attempts@example.test", "code": wrong})
	for range 3 {
		status, _, _ = request("POST", "/api/auth/verify", string(bad), nil)
		require.Equal(t, 401, status)
	}
	exhausted, _ := json.Marshal(map[string]string{"email": "attempts@example.test", "code": code})
	status, _, _ = request("POST", "/api/auth/verify", string(exhausted), nil)
	require.Equal(t, 401, status)
	// Four concurrent confirmations of one challenge produce exactly one session.
	realIP = "192.0.2.13"
	code = getCode("parallel@example.test")
	parallel, _ := json.Marshal(map[string]string{"email": "parallel@example.test", "code": code})
	begin := make(chan struct{})
	results := make(chan result, 4)
	for range 4 {
		go func() { <-begin; results <- call("POST", "/api/auth/verify", string(parallel), nil) }()
	}
	close(begin)
	winners := 0
	var active *http.Cookie
	for range 4 {
		r := <-results
		require.NoError(t, r.err)
		if r.status == 200 {
			winners++
			require.Len(t, r.cookies, 1)
			active = r.cookies[0]
		} else {
			require.Equal(t, 401, r.status)
		}
	}
	require.Equal(t, 1, winners)
	var identity string
	require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE verified_email='parallel@example.test'`).Scan(&identity))
	_, err = f.f.DB.Exec(`INSERT INTO session_barriers(kind,subject,not_before) VALUES('user',$1,clock_timestamp())`, identity)
	require.NoError(t, err)
	status, _, _ = request("GET", "/api/user/me", "", active)
	require.Equal(t, 401, status, "primary revoke barrier must apply immediately")
	code = getCode("parallel@example.test")
	parallel, _ = json.Marshal(map[string]string{"email": "parallel@example.test", "code": code})
	status, raw, cookies = request("POST", "/api/auth/verify", string(parallel), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	active = cookies[0]
	// Exhausting the send quota must not produce a fourth SMTP delivery.
	realIP = "192.0.2.14"
	for range 3 {
		getCode("limited@example.test")
	}
	status, _, _ = request("POST", "/api/auth/send-code", `{"email":"limited@example.test"}`, nil)
	require.Equal(t, 429, status)
	realIP = "192.0.2.15"

	code = getCode("recovery@example.test")
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1,restore_completed_at=clock_timestamp()-interval '2 minutes'`, uuid.NewString())
	require.NoError(t, err)
	oldChallenge, _ := json.Marshal(map[string]string{"email": "recovery@example.test", "code": code})
	status, _, _ = request("POST", "/api/auth/verify", string(oldChallenge), nil)
	require.Equal(t, 401, status)
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM users WHERE verified_email='recovery@example.test'`).Scan(&count))
	require.Zero(t, count)
	stop()
	// The same owned server certificate must fail without its trusted CA. No
	// InsecureSkipVerify or opportunistic cleartext SMTP fallback is permitted.
	filtered := make([]string, 0, len(env))
	for _, v := range env {
		if !strings.HasPrefix(v, "SSL_CERT_FILE=") {
			filtered = append(filtered, v)
		}
	}
	env = filtered
	start()
	status, _, cookies = request("POST", "/api/auth/send-code", `{"email":"tls-failure@example.test"}`, nil)
	require.Equal(t, 503, status)
	require.Empty(t, cookies)
	stop()
	env = append(env, "SSL_CERT_FILE="+ca)
	start()
	realIP = "192.0.2.16"
	code = getCode("logout@example.test")
	last, _ := json.Marshal(map[string]string{"email": "logout@example.test", "code": code})
	status, raw, cookies = request("POST", "/api/auth/verify", string(last), nil)
	require.Equal(t, 200, status, string(raw))
	require.Len(t, cookies, 1)
	status, _, _ = request("POST", "/api/auth/logout", "{}", cookies[0])
	require.Equal(t, 200, status, "ordinary snapshot model acknowledges committed local revocation")
	var held, tombstone bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT recovery_hold,EXISTS(SELECT 1 FROM revoked_sessions) FROM security_recovery_state`).Scan(&held, &tombstone))
	require.False(t, held)
	require.True(t, tombstone)
	status, _, _ = request("GET", "/api/user/me", "", cookies[0])
	require.Equal(t, 401, status)
	stop()
	start()
	status, _, _ = request("GET", "/api/user/me", "", cookies[0])
	require.Equal(t, 401, status, "local SQL tombstone survives restart")
	stop()
}
