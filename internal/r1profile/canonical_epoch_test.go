package r1profile

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	orderdto "remnawave-fusion/internal/contracts/order"
	"remnawave-fusion/internal/db/v1candidate"
)

func TestCanonicalEpochSQLAuthenticatedRequestCrossingRestoreIsRejected(t *testing.T) {
	for i, action := range []string{"quote", "pay", "consent"} {
		t.Run(action, func(t *testing.T) {
			f := newCanonicalAuthFixture(t)
			f.cfg.Business = businessFixturePolicy()
			var armed atomic.Bool
			var calls atomic.Int32
			var restored string
			f.auth.Now = func() time.Time {
				// Gate and s.user read the old policy. Transition AFTER that read,
				// at JWT validation: request-entry authentication still sees old p.
				if armed.Load() && calls.Add(1) == 3 {
					armed.Store(false)
					sales, e := v1candidate.NewSalesStore(f.f.DB, func() time.Time { return f.now }, nil)
					require.NoError(t, e)
					restored, e = sales.BeginRestore(t.Context())
					require.NoError(t, e)
					_, e = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=$1`, f.now.Add(-time.Minute))
					require.NoError(t, e)
				}
				return f.now
			}
			f.cfg.Auth = &f.auth
			started, err := NewStartup(t.Context(), f.cfg)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, started.close()) })
			f.startup = started
			offer := seedCanonicalMonthly(t, f, f.now)
			cookie, _ := f.mini(t, 97001+int64(i))
			acceptPurchaseLegal(t, f, offer, f.now, recorderCanonicalRequest(f), cookie)
			var owner string
			require.NoError(t, f.f.DB.QueryRow(`SELECT id FROM users WHERE telegram_id=$1`, 97001+i).Scan(&owner))
			pub := seedPurchaseLegal(t, f, offer, f.now)
			body, _ := json.Marshal(orderdto.Request{SchemaVersion: 1, OwnerRef: owner, Kind: "ordinary_period", ProductRef: offer, Quantity: 3, Currency: "RUB", Revision: 1})
			path := "/api/user/orders/quote"
			if action == "pay" {
				path = "/api/user/orders/" + uuid.NewString() + "/pay"
				body = nil
			}
			if action == "consent" {
				path = "/api/user/agreements/accept"
				body, _ = json.Marshal(map[string]string{"version": pub.Version, "source": "web"})
			}
			calls.Store(0)
			armed.Store(true)
			req := httptest.NewRequest("POST", path, strings.NewReader(string(body)))
			req.Host = "my.example.test"
			req.AddCookie(cookie)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("If-Match", strings.Repeat("a", 64))
			w := httptest.NewRecorder()
			f.startup.handler().ServeHTTP(w, req)
			require.NotEmpty(t, restored)
			require.Equal(t, 401, w.Code, w.Body.String())
			var count int
			require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM orders WHERE user_id=$1`, owner).Scan(&count))
			require.Zero(t, count)
		})
	}
}

func TestCanonicalEpochSQLConsentUsesOneConnectionWithoutNestedFence(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	f.cfg.Business = businessFixturePolicy()
	started, err := NewStartup(t.Context(), f.cfg)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, started.close()) })
	f.startup = started
	offer := seedCanonicalMonthly(t, f, f.now)
	cookie, _ := f.mini(t, 97009)
	pub := seedPurchaseLegal(t, f, offer, f.now)
	f.startup.db.SetMaxOpenConns(1)
	body, _ := json.Marshal(map[string]string{"version": pub.Version, "source": "miniapp"})
	var wg sync.WaitGroup
	codes := make(chan int, 4)
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req := httptest.NewRequest("POST", "/api/user/agreements/accept", strings.NewReader(string(body))).WithContext(ctx)
			req.Host = "my.example.test"
			req.Header.Set("Content-Type", "application/json")
			req.AddCookie(cookie)
			w := httptest.NewRecorder()
			f.startup.handler().ServeHTTP(w, req)
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		require.Equal(t, 200, code)
	}
}
