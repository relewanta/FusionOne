package r1profile

// Fixtures live only in the race test binary, alongside the shipped containers.
// Neither publication authority nor synthetic merchant limits enter production.
import (
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/testutil"
)

func TestCanonicalDeploymentFixture(t *testing.T) {
	mode := os.Getenv("FUSION_DEPLOYMENT_LAB")
	if mode == "" {
		t.Skip("owned isolated Compose controller only")
	}
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	require.Equal(t, "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3", dsn)
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	business := businessFixturePolicy()
	business.Checkout = localCheckoutFixture("http://127.0.0.1:8099")
	business.Checkout.ReturnOrigin = "https://bot:8443"
	business.Checkout.Workers = financeFixturePolicy()
	if mode == "prepare" {
		f := &canonicalAuthFixture{f: testutil.R1DeviceFixture{DB: db}}
		now := time.Now().UTC().Truncate(time.Microsecond)
		offer := seedCanonicalMonthly(t, f, now)
		seedPurchaseLegal(t, f, offer, now)
		hash, e := bcrypt.GenerateFromPassword([]byte("browser-owner-pass"), bcrypt.MinCost)
		require.NoError(t, e)
		_, err = db.Exec(`INSERT INTO admin_users(login,password_hash,role) VALUES('browser-owner',$1,'admin')`, string(hash))
		require.NoError(t, err)
		// This database was freshly installed by this controller; never TEST/prod.
		_, err = db.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '2 minutes';UPDATE sales_policy SET mode='open',revision=revision+1`)
		require.NoError(t, err)
		raw, e := json.Marshal(business)
		require.NoError(t, e)
		require.NoError(t, os.WriteFile("/tmp/deployment-business.json", raw, 0600))
		return
	}
	require.Equal(t, "serve", mode)
	supportOnly := strings.HasPrefix(os.Getenv("FUSION_DEPLOYMENT_SCENARIO"), "support")
	supportUI := os.Getenv("FUSION_DEPLOYMENT_SCENARIO") == "support-ui"
	sim, err := payment.NewLocalPlategaSimulator(business.Checkout.Secret)
	require.NoError(t, err)
	psp := httptest.NewUnstartedServer(sim.Handler())
	psp.Listener.Close()
	psp.Listener, err = net.Listen("tcp", "127.0.0.1:8099")
	require.NoError(t, err)
	psp.Start()
	defer psp.Close()
	target, _ := url.Parse("http://frontend:8080")
	proxy := httputil.NewSingleHostReverseProxy(target)
	const telegramID = 9944001
	done := make(chan bool, 1)
	jsonReply := func(w http.ResponseWriter, value any) {
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, json.NewEncoder(w).Encode(value))
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/__lab/") {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			r.Header.Set("X-Real-IP", host)
			r.Header.Del("X-Forwarded-For")
			proxy.ServeHTTP(w, r)
			return
		}
		switch r.URL.Path {
		case "/__lab/init":
			id := int64(telegramID)
			if r.URL.Query().Get("foreign") == "1" {
				id++
			}
			jsonReply(w, map[string]string{"initData": signedCanonicalAssertion("fixture:telegram-never-external", id, time.Now().Add(-time.Second))})
		case "/__lab/state":
			var events, periods, attempts int
			var amount int64
			err := db.QueryRow(`SELECT (SELECT count(*) FROM financial_events WHERE user_id=u.id),(SELECT count(*) FROM access_periods WHERE user_id=u.id),(SELECT count(*) FROM payment_attempts WHERE user_id=u.id),(SELECT COALESCE(sum(amount_minor),0) FROM financial_events WHERE user_id=u.id) FROM users u WHERE telegram_id=$1`, telegramID).Scan(&events, &periods, &attempts, &amount)
			if err != nil {
				http.Error(w, "state", 500)
				return
			}
			jsonReply(w, map[string]any{"events": events, "periods": periods, "attempts": attempts, "amount_minor": amount})
		case "/__lab/settle", "/__lab/unknown":
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			path, body := "/__sim/fault", `{"mode":"lose_next_create_response"}`
			if r.URL.Path == "/__lab/settle" {
				var tx string
				err := db.QueryRow(`SELECT p.external_tx FROM payment_attempts p JOIN users u ON p.user_id=u.id WHERE u.telegram_id=$1 ORDER BY p.created_at DESC LIMIT 1`, telegramID).Scan(&tx)
				if err != nil {
					http.Error(w, "transaction", 500)
					return
				}
				path, body = "/__sim/transactions/"+tx+"/CONFIRMED", ""
			}
			control := httptest.NewRequest("POST", path, strings.NewReader(body))
			control.Header.Set("X-MerchantId", payment.LocalSimulatorMerchant)
			control.Header.Set("X-Secret", business.Checkout.Secret)
			sim.Handler().ServeHTTP(w, control)
		case "/__lab/finish":
			if r.Method != "POST" {
				http.Error(w, "method", 405)
				return
			}
			jsonReply(w, true)
			done <- r.URL.Query().Get("ok") == "1"
		default:
			http.NotFound(w, r)
		}
	})
	web := httptest.NewUnstartedServer(handler)
	web.Listener.Close()
	web.Listener, err = net.Listen("tcp", "0.0.0.0:8443")
	require.NoError(t, err)
	web.StartTLS()
	defer web.Close()
	t.Log("DEPLOYMENT_LAB_READY: exact Compose runtime pair; local-only TLS/Telegram/PSP")
	select {
	case ok := <-done:
		require.True(t, ok, "actual-container browser scenario")
	case <-time.After(5 * time.Minute):
		t.Fatal("deployment browser deadline")
	}
	var events, periods int
	var amount int64
	require.NoError(t, db.QueryRow(`SELECT count(*),COALESCE(sum(amount_minor),0),(SELECT count(*) FROM access_periods) FROM financial_events`).Scan(&events, &amount, &periods))
	if supportOnly {
		require.Zero(t, events)
		require.Zero(t, periods)
		require.Zero(t, amount)
		var files, messages int
		var charged int64
		require.NoError(t, db.QueryRow(`SELECT (SELECT count(*) FROM files WHERE state='attached'),(SELECT count(*) FROM support_messages),(SELECT sum(staff_bytes) FROM support_ingress_usage)`).Scan(&files, &messages, &charged))
		require.Equal(t, 1, files)
		if supportUI {
			require.Equal(t, 3, messages)
			var closed int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM support_tickets WHERE state='closed'`).Scan(&closed))
			require.Equal(t, 1, closed)
		} else {
			require.Equal(t, 1, messages)
		}
		require.EqualValues(t, len("owned deployment diagnostic"), charged)
	} else {
		require.Equal(t, 1, events)
		require.Equal(t, 1, periods)
		require.EqualValues(t, 24900, amount)
	}
}
