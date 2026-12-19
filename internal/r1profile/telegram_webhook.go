package r1profile

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/config"
)

const telegramWebhookPath = "/tg/webhook"

var telegramSecretPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)

// TelegramWebhookConfig is an explicit opt-in to the canonical R1 incoming
// transport. Its secret is never included in formatting or logs.
type TelegramWebhookConfig struct {
	PublicURL string
	Host      string
	Secret    string
	BotID     int64
}

func (*TelegramWebhookConfig) String() string   { return "[private R1 Telegram webhook configuration]" }
func (*TelegramWebhookConfig) GoString() string { return "[private R1 Telegram webhook configuration]" }

func parseTelegramWebhookConfig(secret, username, userDomain string, cfg *config.Config) (*TelegramWebhookConfig, error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if cfg == nil || !telegramSecretPattern.MatchString(secret) || !regexp.MustCompile(`^[A-Za-z0-9_]{5,32}$`).MatchString(username) || secret == cfg.BotToken || secret == cfg.JWTAdminSecret || secret == cfg.JWTUserSecret || cfg.MFAKeys == nil || !cfg.MFAKeys.IndependentFrom(secret) {
		return nil, ErrStartup
	}
	tokenID, _, ok := strings.Cut(cfg.BotToken, ":")
	botID, err := strconv.ParseInt(tokenID, 10, 64)
	if !ok || err != nil || botID < 1 {
		return nil, ErrStartup
	}
	u, err := url.Parse(userDomain)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || strings.ContainsAny(u.Host, "\r\n\\") {
		return nil, ErrStartup
	}
	app, err := url.Parse(cfg.MiniAppURL)
	if err != nil || app.Scheme != "https" || !strings.EqualFold(app.Host, u.Host) || app.User != nil || app.RawQuery != "" || app.Fragment != "" || (app.Path != "/app" && app.Path != "/app/") {
		return nil, ErrStartup
	}
	u.Path = telegramWebhookPath
	return &TelegramWebhookConfig{PublicURL: u.String(), Host: strings.ToLower(u.Host), Secret: secret, BotID: botID}, nil
}

type telegramWebhook struct {
	bot        *tele.Bot
	secret     string
	publicURL  string
	host       string
	botID      int64
	redis      *redis.Client
	failures   *atomic.Uint64
	db         *sql.DB
	conn       *sql.Conn
	backend    int
	registered atomic.Bool
	leaseMu    sync.Mutex
	closed     bool
}

func newTelegramWebhook(ctx context.Context, db *sql.DB, client *redis.Client, bot *tele.Bot, failures *atomic.Uint64, c *TelegramWebhookConfig) (*telegramWebhook, error) {
	if ctx == nil || db == nil || client == nil || bot == nil || failures == nil || c == nil || !telegramSecretPattern.MatchString(c.Secret) || c.BotID <= 0 || bot.Token == "" || bot.Me == nil || bot.Me.ID != c.BotID {
		return nil, ErrStartup
	}
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Scheme != "https" || u.Path != telegramWebhookPath || strings.ToLower(u.Host) != c.Host || u.RawQuery != "" || u.User != nil || c.Host == "" {
		return nil, ErrStartup
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, ErrStartup
	}
	t := &telegramWebhook{bot: bot, secret: c.Secret, publicURL: c.PublicURL, host: c.Host, botID: c.BotID, redis: client, failures: failures, db: db, conn: conn}
	var acquired bool
	err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0)),pg_backend_pid()`, "fusion:r1-telegram:"+strconv.FormatInt(c.BotID, 10)).Scan(&acquired, &t.backend)
	if err != nil || !acquired {
		_ = t.Close()
		return nil, ErrStartup
	}
	return t, nil
}

func (t *telegramWebhook) Register() error {
	if t == nil || t.bot == nil {
		return ErrStartup
	}
	log.Print("telegram_webhook_registration_attempt")
	if err := t.bot.SetWebhook(&tele.Webhook{Endpoint: &tele.WebhookEndpoint{PublicURL: t.publicURL}, MaxConnections: 2, AllowedUpdates: []string{"message"}, DropUpdates: false, SecretToken: t.secret}); err != nil {
		var apiErr *tele.Error
		if errors.As(err, &apiErr) {
			log.Printf("telegram_webhook_registration_failed api_code=%d", apiErr.Code)
		} else {
			message := err.Error()
			if start := strings.LastIndexByte(message, '('); start >= 0 && strings.HasSuffix(message, ")") {
				if code, parseErr := strconv.Atoi(message[start+1 : len(message)-1]); parseErr == nil && code >= 100 && code <= 599 {
					log.Printf("telegram_webhook_registration_failed api_code=%d", code)
				} else {
					log.Printf("telegram_webhook_registration_failed error_type=%T", err)
				}
			} else {
				log.Printf("telegram_webhook_registration_failed error_type=%T", err)
			}
		}
		return ErrStartup
	}
	t.registered.Store(true)
	return nil
}

func (t *telegramWebhook) Registered() bool {
	return t != nil && t.registered.Load()
}

func retryTelegramWebhookRegistration(ctx context.Context, register func() error, initialBackoff, maxBackoff time.Duration) {
	if ctx == nil || register == nil || initialBackoff <= 0 || maxBackoff < initialBackoff {
		return
	}
	backoff := initialBackoff
	for ctx.Err() == nil {
		if register() == nil {
			return
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return
		case <-timer.C:
		}
		if backoff < maxBackoff/2 {
			backoff *= 2
		} else {
			backoff = maxBackoff
		}
	}
}

func (t *telegramWebhook) alive(ctx context.Context) bool {
	t.leaseMu.Lock()
	defer t.leaseMu.Unlock()
	if t.closed {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var pid int
	if t.conn != nil && t.conn.QueryRowContext(probe, `SELECT pg_backend_pid()`).Scan(&pid) == nil && pid == t.backend {
		return true
	}
	t.discardConnLocked()
	conn, err := t.db.Conn(probe)
	if err != nil {
		return false
	}
	var acquired bool
	if err = conn.QueryRowContext(probe, `SELECT pg_try_advisory_lock(hashtextextended($1,0)),pg_backend_pid()`, "fusion:r1-telegram:"+strconv.FormatInt(t.botID, 10)).Scan(&acquired, &pid); err != nil || !acquired {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = conn.Close()
		return false
	}
	t.conn, t.backend = conn, pid
	return true
}

func (t *telegramWebhook) discardConnLocked() {
	if t.conn == nil {
		return
	}
	_ = t.conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = t.conn.Close()
	t.conn = nil
}

func (t *telegramWebhook) Close() error {
	t.leaseMu.Lock()
	defer t.leaseMu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true
	t.discardConnLocked()
	return nil
}

func (t *telegramWebhook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if t == nil || r.Method != http.MethodPost || r.URL.Path != telegramWebhookPath || r.Host == "" || !strings.EqualFold(r.Host, t.host) {
		http.NotFound(w, r)
		return
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(t.secret)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if mediaType := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]); mediaType != "application/json" {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	var raw json.RawMessage
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := d.Decode(&raw); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid update", http.StatusBadRequest)
		}
		return
	}
	if d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid update", http.StatusBadRequest)
		return
	}
	var fields map[string]json.RawMessage
	var update tele.Update
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &update) != nil || fields["update_id"] == nil || update.ID <= 0 {
		http.Error(w, "invalid update", http.StatusBadRequest)
		return
	}
	if !t.alive(r.Context()) {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	key := "r1:telegram:update:" + strconv.FormatInt(t.botID, 10) + ":" + strconv.Itoa(update.ID)
	begin, err := telegramBeginUpdateScript.Run(ctx, t.redis, []string{key + ":done", key + ":processing"}, 2*time.Minute.Milliseconds(), 48*time.Hour.Milliseconds()).Int64()
	if err != nil {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	if begin == 2 {
		w.WriteHeader(http.StatusOK)
		return
	}
	if begin != 1 {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	before := t.failures.Load()
	t.bot.ProcessUpdate(update)
	failed := ctx.Err() != nil
	if t.failures.Load() != before {
		failed = true
	}
	if failed {
		ctxRelease, cancelRelease := context.WithTimeout(context.Background(), time.Second)
		_, _ = telegramReleaseUpdateScript.Run(ctxRelease, t.redis, []string{key + ":done", key + ":processing"}, 0, 0).Result()
		cancelRelease()
		http.Error(w, "temporarily unavailable", http.StatusBadGateway)
		return
	}
	ctxFinish, cancelFinish := context.WithTimeout(context.Background(), time.Second)
	defer cancelFinish()
	if err = telegramReleaseUpdateScript.Run(ctxFinish, t.redis, []string{key + ":done", key + ":processing"}, 1, 48*time.Hour.Milliseconds()).Err(); err != nil {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

var telegramBeginUpdateScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[1]) == 1 then return 2 end
if redis.call('SET', KEYS[2], '1', 'PX', ARGV[1], 'NX') then return 1 end
return 0
`)

var telegramReleaseUpdateScript = redis.NewScript(`
if ARGV[1] == '1' then redis.call('SET', KEYS[1], '1', 'PX', ARGV[2]) end
redis.call('DEL', KEYS[2])
return 1
`)
