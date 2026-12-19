package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	_ "github.com/lib/pq"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestMiniAppSessionPostgresReloadAndRevoke(t *testing.T) {
	dsn := os.Getenv("INTEGRATION_DATABASE_URL")
	if (dsn != "postgres://p009:p009-local-only@postgres:5432/fusion_p009?sslmode=disable&connect_timeout=3" && dsn != "postgres://p010:p010-local-only@postgres:5432/fusion_p010?sslmode=disable&connect_timeout=3") || os.Getenv("INTEGRATION_REDIS_ADDR") != "redis:6379" {
		t.Skip("requires fresh isolated P009 PostgreSQL/Redis")
	}
	base, e := sql.Open("postgres", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if _, e = base.Exec(`CREATE SCHEMA miniapp_p009`); e != nil {
		t.Fatal(e)
	}
	defer base.Exec(`DROP SCHEMA miniapp_p009 CASCADE`)
	parsed, _ := url.Parse(dsn)
	q := parsed.Query()
	q.Set("search_path", "miniapp_p009,public")
	parsed.RawQuery = q.Encode()
	db, e := sql.Open("postgres", parsed.String())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	files, e := filepath.Glob("../../db/migrations/*.sql")
	if e != nil || len(files) == 0 {
		t.Fatal("migrations missing", e)
	}
	for _, f := range files {
		raw, e := os.ReadFile(f)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	repo := repository.New(db)
	sm := state.New("redis:6379", 1)
	defer sm.Client().Close()
	logicalNow := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return logicalNow }
	bot := "fixture-nonproduction-bot-token"
	key := strings.Repeat("j", 32)
	authService := service.NewTelegramAuthService(repo, sm, nil, nil, 5*time.Minute, clock)
	h := &Handler{repo: repo, state: sm, cfg: &config.Config{BotToken: bot, JWTUserSecret: key, TelegramExchangeTTLSeconds: 300, TelegramSessionTTLSeconds: 86400}, services: &service.Services{Auth: authService}, authNow: clock}
	sign := func(at time.Time) string {
		v := url.Values{"auth_date": {fmt.Sprint(at.Unix())}, "user": {`{"id":12345,"first_name":"fixture"}`}}
		ks := []string{}
		for k := range v {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		lines := []string{}
		for _, k := range ks {
			lines = append(lines, k+"="+v.Get(k))
		}
		s := hmac.New(sha256.New, []byte("WebAppData"))
		s.Write([]byte(bot))
		m := hmac.New(sha256.New, s.Sum(nil))
		m.Write([]byte(strings.Join(lines, "\n")))
		v.Set("hash", hex.EncodeToString(m.Sum(nil)))
		return v.Encode()
	}
	raw := sign(logicalNow)
	call := func(data string, cookie *http.Cookie) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"initData": data})
		r := httptest.NewRequest("POST", "/api/auth/telegram", strings.NewReader(string(b)))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.HandleTelegramMiniAppAuth(w, r)
		return w
	}
	first := call(raw, nil)
	if first.Code != 200 || len(first.Result().Cookies()) != 1 {
		t.Fatalf("first exchange status %d", first.Code)
	}
	cookie := first.Result().Cookies()[0]
	claims, e := auth.ValidateUserJWTAt(cookie.Value, key, logicalNow)
	if e != nil {
		t.Fatal(e)
	}
	t.Run("fresh_repeat_same_token_no_lifetime_extension", func(t *testing.T) {
		logicalNow = logicalNow.Add(time.Minute)
		w := call(raw, nil)
		cs := w.Result().Cookies()
		if w.Code != 200 || len(cs) != 1 || cs[0].Value != cookie.Value || cs[0].MaxAge >= cookie.MaxAge {
			t.Fatal("repeat created/extended another session")
		}
	})
	t.Run("23_hour_assertion_needs_live_same_family_cookie", func(t *testing.T) {
		logicalNow = claims.SessionIssuedAt().Add(23 * time.Hour)
		if w := call(raw, nil); w.Code != 401 {
			t.Fatal("old assertion minted session")
		}
		w := call(raw, cookie)
		if w.Code != 200 || len(w.Result().Cookies()) != 0 {
			t.Fatal("reload did not resume existing session without minting")
		}
	})
	t.Run("single_session_revoke_cannot_be_replayed", func(t *testing.T) {
		if _, e = db.Exec(`UPDATE users SET tg_username='operator-updated' WHERE id=$1`, claims.UserID); e != nil {
			t.Fatal(e)
		}

		logicalNow = claims.SessionIssuedAt().Add(2 * time.Minute)
		if e := repo.RevokeSession(context.Background(), cookie.Value, claims.ExpiresAt.Time); e != nil {
			t.Fatal(e)
		}
		if w := call(raw, nil); w.Code != 401 {
			t.Fatal("reissued individually revoked family")
		}
		if w := call(raw, cookie); w.Code != 401 {
			t.Fatal("resumed individually revoked family")
		}
	})
	var savedName string
	if e = db.QueryRow(`SELECT tg_username FROM users WHERE id=$1`, claims.UserID).Scan(&savedName); e != nil || savedName != "operator-updated" {
		t.Fatal("revoked assertion mutated profile", e)
	}
	t.Run("full_revoke_barrier_blocks_old_assertion_and_allows_new", func(t *testing.T) {
		if _, e = db.Exec(`DELETE FROM revoked_sessions`); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec(`INSERT INTO session_barriers(kind,subject,not_before) VALUES('user',$1,$2) ON CONFLICT(kind,subject) DO UPDATE SET not_before=EXCLUDED.not_before`, claims.UserID.String(), logicalNow); e != nil {
			t.Fatal(e)
		}
		if w := call(raw, nil); w.Code != 401 {
			t.Fatal("full revoke bypassed by old assertion")
		}
		if w := call(raw, cookie); w.Code != 401 {
			t.Fatal("full revoke bypassed by cookie")
		}
		logicalNow = logicalNow.Add(time.Second)
		w := call(sign(logicalNow), nil)
		if w.Code != 200 {
			t.Fatal("fresh assertion after cutoff rejected")
		}
		cs := w.Result().Cookies()
		if len(cs) != 1 || cs[0].Value == cookie.Value {
			t.Fatal("new family missing")
		}
	})
	t.Run("expired_cookie_cannot_resume_old_assertion", func(t *testing.T) {
		logicalNow = claims.ExpiresAt.Time
		if w := call(raw, cookie); w.Code != 401 {
			t.Fatal("expired family resumed")
		}
	})
	t.Run("MiniApp_activity_never_lifts_ban", func(t *testing.T) {
		if _, e = db.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture-ban' WHERE id=$1`, claims.UserID); e != nil {
			t.Fatal(e)
		}
		logicalNow = logicalNow.Add(time.Second)
		if w := call(sign(logicalNow), nil); w.Code != 200 {
			t.Fatal("authenticated banned account login failed unexpectedly")
		}
		var access string
		var enabled bool
		if e = db.QueryRow(`SELECT access_state,is_active FROM users WHERE id=$1`, claims.UserID).Scan(&access, &enabled); e != nil || access != "banned" || enabled {
			t.Fatal("Mini App activity lifted ban", e)
		}
	})

}
