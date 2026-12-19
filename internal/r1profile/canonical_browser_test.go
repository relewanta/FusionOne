package r1profile

// The lab exists only in a test binary. Browser requests reach the actual main
// process; only Telegram assertions and PSP are synthetic. Snapshot restore
// matches the owner-selected runtime model; native access remains closed.
import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/payment"
)

func TestCanonicalBrowserMini(t *testing.T) {
	if os.Getenv("FUSION_BROWSER_LAB") != "1" {
		t.Skip("owned browser controller only")
	}
	f := newCanonicalAuthFixture(t)
	f.auth.SnapshotRestore = true
	_, err := f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
	require.NoError(t, err)
	offer := seedCanonicalMonthly(t, f, time.Now().UTC().Truncate(time.Microsecond))
	pub := seedPurchaseLegal(t, f, offer, time.Now())
	followup := os.Getenv("FUSION_BROWSER_FOLLOWUP") == "1"
	edge := os.Getenv("FUSION_BROWSER_EDGE") == "1"
	var localBot *tele.Bot
	var wire *assemblyTelegram
	if followup {
		hash, e := bcrypt.GenerateFromPassword([]byte("browser-owner-pass"), bcrypt.MinCost)
		require.NoError(t, e)
		_, e = f.f.DB.Exec(`INSERT INTO admin_users(login,password_hash,role) VALUES('browser-owner',$1,'admin')`, string(hash))
		require.NoError(t, e)
		wire = &assemblyTelegram{}
		localBot, e = tele.NewBot(tele.Settings{Token: "123:fixture", Offline: true, Synchronous: true, Client: &http.Client{Transport: wire}})
		require.NoError(t, e)
		localBot.Me = &tele.User{ID: 123, Username: "fixture_bot"}
		localConfig := f.cfg
		localAuth := f.auth
		localAuth.Now = time.Now
		localConfig.Auth = &localAuth
		localConfig.Business = businessFixturePolicy()
		localConfig.Telegram = localBot
		local, e := NewStartup(t.Context(), localConfig)
		require.NoError(t, e)
		t.Cleanup(func() { require.NoError(t, local.close()) })
	}
	sim, err := payment.NewLocalPlategaSimulator(strings.Repeat("s", 40))
	require.NoError(t, err)
	provider := httptest.NewServer(sim.Handler())
	defer provider.Close()
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture(provider.URL)
	business.Checkout.Workers = financeFixturePolicy()
	bj, _ := json.Marshal(business)
	processEnv := []string{"R1_BUSINESS_POLICY=" + string(bj), "R1_PLATEGA_SIMULATOR_SECRET=" + business.Checkout.Secret}
	if edge {
		// Nginx $host omits the nondefault TLS fixture port. Configure the
		// public origins explicitly, as required for a proxied deployment.
		processEnv = append(processEnv, "USER_DOMAIN=https://runner:8086", "ADMIN_DOMAIN=https://runner:8086", "MINI_APP_URL=https://runner:8086/app/")
	}
	startCanonicalProcess(t, f, processEnv)
	const telegramID = 9833001
	target, _ := url.Parse("http://127.0.0.1:8084")
	proxy := httputil.NewSingleHostReverseProxy(target)
	done := make(chan bool, 1)
	var mu sync.Mutex
	fault := ""
	jsonReply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	owner := func() (string, error) {
		var id string
		e := f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=$1`, telegramID).Scan(&id)
		return id, e
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/__lab/") {
			if r.Method != "POST" && r.URL.Path != "/__lab/init" && r.URL.Path != "/__lab/state" {
				http.Error(w, "method", 405)
				return
			}
			switch r.URL.Path {
			case "/__lab/init":
				jsonReply(w, map[string]string{"initData": signedCanonicalAssertion(f.auth.Config.BotToken, telegramID, time.Now().Add(-time.Second))})
			case "/__lab/fault":
				mu.Lock()
				fault = r.URL.Query().Get("path")
				mu.Unlock()
				jsonReply(w, true)
			case "/__lab/publish":
				arc, e := v1candidate.NewLegalArchive(r.Context(), f.f.DB, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, canonicalLegalFixtureAuthority{})
				if e != nil {
					http.Error(w, "archive", 500)
					return
				}
				bundle, _, e := arc.Revision(r.Context(), pub.Version)
				if e != nil {
					http.Error(w, "revision", 500)
					return
				}
				bundle.Terms += " synthetic revised terms"
				ctx := actor.WithContext(r.Context(), actor.Principal{Kind: actor.Staff, Channel: actor.HTTP, ID: "fixture-owner", Role: "admin"})
				next, e := arc.Publish(ctx, v1candidate.LegalPublishCommand{ID: uuid.NewString(), Reason: "browser_synthetic_edition", ExpectedRevision: 1}, bundle)
				if e != nil {
					http.Error(w, "publish", 500)
					return
				}
				jsonReply(w, map[string]string{"version": next.Version})
			case "/__lab/settle", "/__lab/unknown":
				path := "/__sim/fault"
				body := `{"mode":"lose_next_create_response"}`
				if r.URL.Path == "/__lab/settle" {
					var tx string
					id, e := owner()
					if e != nil {
						http.Error(w, "owner", 500)
						return
					}
					e = f.f.DB.QueryRow(`SELECT external_tx FROM payment_attempts WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, id).Scan(&tx)
					if e != nil {
						http.Error(w, "transaction", 500)
						return
					}
					path = "/__sim/transactions/" + tx + "/CONFIRMED"
					body = ""
				}
				req, _ := http.NewRequestWithContext(r.Context(), "POST", provider.URL+path, strings.NewReader(body))
				req.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
				req.Header.Set("X-Secret", business.Checkout.Secret)
				res, e := provider.Client().Do(req)
				if e != nil {
					http.Error(w, "simulator", 500)
					return
				}
				res.Body.Close()
				w.WriteHeader(res.StatusCode)
			case "/__lab/expire":
				id, e := owner()
				if e != nil {
					http.Error(w, "owner", 500)
					return
				}
				var epoch string
				var completed time.Time
				e = f.f.DB.QueryRow(`SELECT restore_epoch,restore_completed_at FROM security_recovery_state`).Scan(&epoch, &completed)
				if e != nil {
					http.Error(w, "epoch", 500)
					return
				}
				p := auth.RestoreSessionPolicy{Epoch: epoch, CompletedAt: completed, ClockSkewKnown: true}
				token, e := p.IssueUser(f.auth.Config.JWTUserSecret, uuid.MustParse(id), "", time.Now().Add(-time.Minute), time.Second)
				if e != nil {
					http.Error(w, "token", 500)
					return
				}
				jsonReply(w, map[string]string{"token": token})
			case "/__lab/telegram":
				if !followup {
					http.NotFound(w, r)
					return
				}
				sender, chat, kind, text := int64(telegramID), int64(telegramID), tele.ChatPrivate, "/orders"
				switch r.URL.Query().Get("mode") {
				case "status":
					text = "/status"
				case "foreign":
					sender++
					chat = sender
				case "group":
					kind = tele.ChatGroup
					chat = -1
				}
				localBot.ProcessUpdate(tele.Update{ID: 1, Message: &tele.Message{ID: 1, Sender: &tele.User{ID: sender}, Chat: &tele.Chat{ID: chat, Type: kind}, Text: text}})
				jsonReply(w, map[string]string{"captured": wire.take()})
			case "/__lab/state":
				id, e := owner()
				if e != nil {
					http.Error(w, "owner", 500)
					return
				}
				var attempts, events, periods int
				var amount int64
				e = f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM payment_attempts WHERE user_id=$1),(SELECT count(*) FROM financial_events WHERE user_id=$1),(SELECT count(*) FROM access_periods WHERE user_id=$1),(SELECT COALESCE(sum(amount_minor),0) FROM financial_events WHERE user_id=$1)`, id).Scan(&attempts, &events, &periods, &amount)
				if e != nil {
					http.Error(w, "state", 500)
					return
				}
				jsonReply(w, map[string]any{"attempts": attempts, "events": events, "periods": periods, "amount_minor": amount, "foreign_order": f.f.Order})
			case "/__lab/finish":
				select {
				case done <- r.URL.Query().Get("ok") == "1":
				default:
				}
				jsonReply(w, true)
			default:
				http.NotFound(w, r)
			}
			return
		}
		// Actual handler output exported by TestRedirectExternalScriptAndManualFallback.
		// This fixture proves CSP execution, not native credential issuance.
		if edge && (r.URL.Path == "/api/redirect" || r.URL.Path == "/api/redirect-script.js") {
			file, contentType := "redirect.html", "text/html; charset=utf-8"
			if r.URL.Path == "/api/redirect-script.js" {
				file, contentType = "redirect.js", "application/javascript; charset=utf-8"
			}
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "no-store, private")
			http.ServeFile(w, r, filepath.Join("/tmp/p068-fixture", file))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			mu.Lock()
			blocked := fault != "" && r.URL.Path == fault
			if blocked {
				fault = ""
			}
			mu.Unlock()
			if blocked {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(503)
				fmt.Fprint(w, `{"error":"synthetic_api_outage"}`)
				return
			}
			proxy.ServeHTTP(w, r)
			return
		}
		root := "/tmp/browser-dist"
		if strings.HasPrefix(r.URL.Path, "/app") {
			http.ServeFile(w, r, filepath.Join(root, "app.html"))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/logo.png" {
			http.FileServer(http.Dir(root)).ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(root, "index.html"))
	})
	listener, err := net.Listen("tcp", "0.0.0.0:8086")
	require.NoError(t, err)
	var ingress http.Handler = handler
	if edge {
		backendListener, e := net.Listen("tcp", "0.0.0.0:8081")
		require.NoError(t, e)
		backend := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
		go backend.Serve(backendListener)
		defer func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if backend.Shutdown(ctx) != nil {
				backend.Close()
			}
		}()
		edgeURL, e := url.Parse("http://frontend:8080")
		require.NoError(t, e)
		edgeProxy := httputil.NewSingleHostReverseProxy(edgeURL)
		ingress = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/__lab/") {
				handler.ServeHTTP(w, r)
				return
			}
			edgeProxy.ServeHTTP(w, r)
		})
	}
	web := httptest.NewUnstartedServer(ingress)
	web.Listener.Close()
	web.Listener = listener
	web.StartTLS()
	defer web.Close()
	t.Log("BROWSER_LAB_READY: actual main + ephemeral PG/Redis + synthetic Telegram/PSP; snapshot model; TLS local only")
	select {
	case ok := <-done:
		require.True(t, ok, "browser scenario failed")
	case <-time.After(8 * time.Minute):
		t.Fatal("browser completion deadline")
	}
	id, e := owner()
	require.NoError(t, e)
	var events, periods int
	var amount int64
	require.NoError(t, f.f.DB.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE user_id=$1),(SELECT count(*) FROM access_periods WHERE user_id=$1),(SELECT COALESCE(sum(amount_minor),0) FROM financial_events WHERE user_id=$1)`, id).Scan(&events, &periods, &amount))
	require.Equal(t, 1, events)
	require.Equal(t, 1, periods)
	require.EqualValues(t, 24900, amount)
	t.Log("browser-paid DB invariant: one financial event, one period, exact24900 minor; native remains pending")
}
