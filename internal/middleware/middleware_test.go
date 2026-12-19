package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

func TestAdminAuthMiddleware(t *testing.T) {
	secret := "test-jwt-admin-secret-key"

	nextHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := GetAdminClaims(r.Context())
		if claims != nil {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(claims.Role))
		} else {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})

	t.Run("Отказ без куки admin_token", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/admin/users", nil)
		rec := httptest.NewRecorder()

		AdminAuth(secret, nextHandler, testAdminUsers{}).ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("Отказ с некорректным JWT токеном в куки", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/admin/users", nil)
		req.AddCookie(&http.Cookie{Name: "admin_token", Value: "invalid.jwt.token"})
		rec := httptest.NewRecorder()

		AdminAuth(secret, nextHandler, testAdminUsers{}).ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})

	t.Run("Успешный пропуск авторизованного модератора", func(t *testing.T) {
		token, err := auth.GenerateJWT(secret, 1, "mod_user", "moderator")
		assert.NoError(t, err)

		req := httptest.NewRequest("GET", "/api/admin/users", nil)
		req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		rec := httptest.NewRecorder()

		AdminAuth(secret, nextHandler, testAdminUsers{}).ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "moderator", rec.Body.String())
	})
}

func TestAdminServiceBearerIsInternalAndCurrentAccountBound(t *testing.T) {
	secret := "test-jwt-admin-secret-key"
	token, err := auth.GenerateJWT(secret, 2, "admin_user", "admin")
	assert.NoError(t, err)
	cfg := &config.Config{
		AdminServiceToken:        token,
		AdminServiceLogin:        "admin_user",
		AdminServiceAllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	}
	calls := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		claims := GetAdminClaims(r.Context())
		assert.Equal(t, 2, claims.ID)
		assert.Equal(t, "admin_user", claims.Login)
		principal := actor.FromContext(r.Context())
		assert.Equal(t, "2", principal.ID)
		assert.Equal(t, "admin", principal.Role)
		digest, _, expires, present := principal.StaffSessionProof()
		assert.True(t, present)
		assert.Equal(t, repository.SessionTokenDigest(token), digest)
		assert.True(t, expires.After(time.Now()))
		w.WriteHeader(http.StatusNoContent)
	})
	authenticate := AdminAuthWithService(secret, next, testAdminUsers{}, cfg)

	request := func(remote, supplied string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/tariffs", nil)
		req.RemoteAddr = remote
		req.Header.Set("Authorization", "Bearer "+supplied)
		rec := httptest.NewRecorder()
		authenticate.ServeHTTP(rec, req)
		return rec
	}
	assert.Equal(t, http.StatusNoContent, request("127.0.0.1:9000", token).Code)
	assert.Equal(t, http.StatusUnauthorized, request("203.0.113.8:9000", token).Code)
	assert.Equal(t, http.StatusUnauthorized, request("127.0.0.1:9000", "another-token").Code)
	assert.Equal(t, 1, calls)

	cfg.AdminServiceToken = ""
	assert.Equal(t, http.StatusUnauthorized, request("127.0.0.1:9000", token).Code)
	assert.Equal(t, 1, calls)
}

func TestRequireAdminMiddleware(t *testing.T) {
	secret := "test-jwt-admin-secret-key"

	adminOnlyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("admin_granted"))
	})

	t.Run("Запрет доступа для роли moderator", func(t *testing.T) {
		token, err := auth.GenerateJWT(secret, 1, "mod_user", "moderator")
		assert.NoError(t, err)

		req := httptest.NewRequest("POST", "/api/admin/add_days", nil)
		req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		rec := httptest.NewRecorder()

		RequireAdmin(secret, adminOnlyHandler, testAdminUsers{}).ServeHTTP(rec, req)

		assert.Equal(t, http.StatusForbidden, rec.Code)
	})

	t.Run("Успешный доступ для роли admin", func(t *testing.T) {
		token, err := auth.GenerateJWT(secret, 2, "admin_user", "admin")
		assert.NoError(t, err)

		req := httptest.NewRequest("POST", "/api/admin/add_days", nil)
		req.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		rec := httptest.NewRecorder()

		RequireAdmin(secret, adminOnlyHandler, testAdminUsers{}).ServeHTTP(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "admin_granted", rec.Body.String())
	})
}

func TestTimeoutMiddleware(t *testing.T) {
	t.Run("Таймаут срабатывает", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(100 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		})

		timeoutHandler := Timeout(10 * time.Millisecond)(handler)

		req := httptest.NewRequest("GET", "/", nil)
		rec := httptest.NewRecorder()

		timeoutHandler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Contains(t, rec.Body.String(), "Request Timeout")
	})
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

func doRequest(h http.Handler, method, host, path, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	req.Host = host
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCORSMiddleware(t *testing.T) {
	cfg := &config.Config{
		UserDomain:    "https://my.example.com",
		AdminDomain:   "https://admin.example.com",
		LandingDomain: "https://example.com",
	}
	h := CORS(cfg)(okHandler())

	t.Run("Пользовательский домен разрешён", func(t *testing.T) {
		rec := doRequest(h, "GET", "my.example.com", "/api/user/me", "https://my.example.com")
		assert.Equal(t, "https://my.example.com", rec.Header().Get("Access-Control-Allow-Origin"))
		assert.Equal(t, "true", rec.Header().Get("Access-Control-Allow-Credentials"))
	})

	t.Run("Лендинг разрешён для обычного API", func(t *testing.T) {
		rec := doRequest(h, "GET", "example.com", "/api/web/config", "https://example.com")
		assert.Equal(t, "https://example.com", rec.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("Чужой Origin не получает заголовков", func(t *testing.T) {
		rec := doRequest(h, "GET", "my.example.com", "/api/user/me", "https://evil.example.org")
		assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))
		assert.Empty(t, rec.Header().Get("Access-Control-Allow-Credentials"))
	})

	t.Run("Без Origin заголовков нет", func(t *testing.T) {
		rec := doRequest(h, "GET", "my.example.com", "/api/user/me", "")
		assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("Админский API только с админского домена", func(t *testing.T) {
		rec := doRequest(h, "GET", "admin.example.com", "/api/admin/users", "https://admin.example.com")
		assert.Equal(t, "https://admin.example.com", rec.Header().Get("Access-Control-Allow-Origin"))

		rec = doRequest(h, "GET", "admin.example.com", "/api/admin/users", "https://my.example.com")
		assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("Preflight разрешённого домена", func(t *testing.T) {
		rec := doRequest(h, "OPTIONS", "my.example.com", "/api/user/pay", "https://my.example.com")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Header().Get("Access-Control-Allow-Methods"), "POST")
	})
}

func TestHostGuardMiddleware(t *testing.T) {
	cfg := &config.Config{
		UserDomain:    "https://my.example.com",
		AdminDomain:   "https://admin.example.com",
		LandingDomain: "https://example.com",
	}
	h := HostGuard(cfg)(okHandler())

	cases := []struct {
		name string
		host string
		path string
		want int
	}{
		{"админка на админском домене", "admin.example.com", "/api/admin/users", http.StatusOK},
		{"админка с портом в Host", "admin.example.com:443", "/api/admin/users", http.StatusOK},
		{"админка на пользовательском домене", "my.example.com", "/api/admin/users", http.StatusNotFound},
		{"админка на лендинге", "example.com", "/api/admin/users", http.StatusNotFound},
		{"вебхук оплаты на админском домене", "admin.example.com", "/payment/webhook", http.StatusNotFound},
		{"вебхук Telegram на админском домене", "admin.example.com", "/tg/webhook", http.StatusNotFound},
		{"пользовательский API на админском домене", "admin.example.com", "/api/user/me", http.StatusNotFound},
		{"вход на админском домене", "admin.example.com", "/api/auth/verify", http.StatusNotFound},
		{"вебхук оплаты на пользовательском домене", "my.example.com", "/payment/webhook", http.StatusOK},
		{"вебхук Telegram на пользовательском домене", "my.example.com", "/tg/webhook", http.StatusOK},
		{"вход на пользовательском домене", "my.example.com", "/api/auth/verify", http.StatusOK},
		{"конфиг на лендинге", "example.com", "/api/web/config", http.StatusOK},
		{"вход на лендинге", "example.com", "/api/auth/verify", http.StatusNotFound},
		{"Telegram на лендинге", "example.com", "/tg/webhook", http.StatusNotFound},
		{"Host в другом регистре", "ADMIN.Example.com", "/api/user/me", http.StatusNotFound},
		{"прочие домены (например, старый домен вебхука)", "whtg.example.com", "/tg/webhook", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doRequest(h, "POST", tc.host, tc.path, "")
			assert.Equal(t, tc.want, rec.Code)
		})
	}

	t.Run("Один домен для всего: ограничения не применяются", func(t *testing.T) {
		single := HostGuard(&config.Config{
			UserDomain:  "https://example.com",
			AdminDomain: "https://example.com",
		})(okHandler())
		assert.Equal(t, http.StatusOK, doRequest(single, "GET", "example.com", "/api/admin/users", "").Code)
		assert.Equal(t, http.StatusOK, doRequest(single, "GET", "example.com", "/api/user/me", "").Code)
	})

	t.Run("ADMIN_DOMAIN не задан (разработка): ограничений нет", func(t *testing.T) {
		dev := HostGuard(&config.Config{})(okHandler())
		assert.Equal(t, http.StatusOK, doRequest(dev, "GET", "localhost:8080", "/api/admin/users", "").Code)
	})
}

// IDs match the moderator/admin fixtures above; production always uses the DB.
type testAdminUsers struct{ repository.AdminUserRepository }

func (testAdminUsers) GetByID(ctx context.Context, id int) (*repository.AdminUser, error) {
	switch id {
	case 1:
		return &repository.AdminUser{ID: 1, Login: "mod_user", Role: "moderator"}, nil
	case 2:
		return &repository.AdminUser{ID: 2, Login: "admin_user", Role: "admin"}, nil
	default:
		return nil, sql.ErrNoRows
	}
}
