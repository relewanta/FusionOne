package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

var ErrSubscriptionUnavailable = errors.New("подписка временно недоступна")

// A policy refusal is not an outage: an older complete feed must not override
// the Panel's current admission decision (including HTTP200 HWID placeholders).
var errSubscriptionRejected = fmt.Errorf("%w: upstream admission refused", ErrSubscriptionUnavailable)

type subscriptionCacheEntry struct {
	response *SubscriptionResponse
	until    time.Time
}

// Non-zero-size identity tokens fence earlier cache writers without unbounded
// per-key tombstones or a generation counter that can wrap.
type subscriptionCacheVersion struct{ marker byte }

// Only active requests are retained. A refusal fences earlier requests for the
// same cache key; later requests and other devices keep independent lifetimes.
type subscriptionFlight struct{ rejected bool }

var ErrSubscriptionNotFound = errors.New("подписка не найдена")

type UnifiedSubscriptionService struct {
	r1           *r1FeedAccess
	repo         *repository.Repository
	cfg          *config.Config
	client       *http.Client
	cacheMu      sync.Mutex
	cache        map[[32]byte]subscriptionCacheEntry
	cacheVersion *subscriptionCacheVersion
	flights      map[[32]byte]map[*subscriptionFlight]struct{}
}

func (s *UnifiedSubscriptionService) startSubscriptionFlight(key [32]byte) (*subscriptionFlight, *subscriptionCacheVersion) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.flights == nil {
		s.flights = make(map[[32]byte]map[*subscriptionFlight]struct{})
	}
	if s.flights[key] == nil {
		s.flights[key] = make(map[*subscriptionFlight]struct{})
	}
	f := &subscriptionFlight{}
	s.flights[key][f] = struct{}{}
	return f, s.cacheVersion
}

func (s *UnifiedSubscriptionService) finishSubscriptionFlight(key [32]byte, f *subscriptionFlight) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	delete(s.flights[key], f)
	if len(s.flights[key]) == 0 {
		delete(s.flights, key)
	}
}

func (s *UnifiedSubscriptionService) rejectCachedSubscription(key [32]byte) {
	s.cacheMu.Lock()
	delete(s.cache, key)
	for f := range s.flights[key] {
		f.rejected = true
	}
	s.cacheVersion = &subscriptionCacheVersion{}
	s.cacheMu.Unlock()
}

func NewUnifiedSubscriptionService(repo *repository.Repository, cfg *config.Config) *UnifiedSubscriptionService {
	return &UnifiedSubscriptionService{repo: repo, cfg: cfg, client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Keep existing panel links until bypass is explicitly enabled. Once issued,
// the unified URL stays stable even when sales/access are temporarily disabled.
func (s *UnifiedSubscriptionService) ProfileURL(ctx context.Context, u *repository.User) (string, error) {
	if s.r1 != nil {
		if u == nil {
			return "", ErrSubscriptionNotFound
		}
		return s.URL(ctx, u.ID)
	}
	_, err := s.repo.Bypass.SubscriptionToken(ctx, u.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if errors.Is(err, sql.ErrNoRows) {
		c, err := s.repo.Bypass.Config(ctx)
		if err != nil {
			return "", err
		}
		if !c.Enabled {
			return u.SubscriptionURL, nil
		}
	}
	return s.URL(ctx, u.ID)
}
func (s *UnifiedSubscriptionService) URL(ctx context.Context, id uuid.UUID) (string, error) {
	base, err := url.Parse(strings.TrimRight(s.cfg.UserDomain, "/"))
	if err != nil || base.Host == "" || base.Scheme != "https" || base.User != nil {
		return "", fmt.Errorf("USER_DOMAIN должен быть публичным HTTPS-адресом")
	}
	bytes := make([]byte, 32)
	if _, err = rand.Read(bytes); err != nil {
		return "", err
	}
	if s.r1 != nil {
		issuer, ok := s.r1.tokens.(R1SubscriptionTokenIssuer)
		if !ok || id == uuid.Nil {
			return "", ErrSubscriptionUnavailable
		}
		token, err := issuer.EnsureSubscriptionToken(ctx, id, hex.EncodeToString(bytes))
		if err != nil || len(token) != 64 {
			return "", ErrSubscriptionUnavailable
		}
		if _, err = hex.DecodeString(token); err != nil {
			return "", ErrSubscriptionUnavailable
		}
		owner, err := s.r1.tokens.SubscriptionOwner(ctx, token)
		if err != nil || owner != id {
			return "", ErrSubscriptionUnavailable
		}
		return strings.TrimRight(s.cfg.UserDomain, "/") + "/api/sub/" + token, nil
	}
	token, err := s.repo.Bypass.EnsureSubscriptionToken(ctx, id, hex.EncodeToString(bytes))
	if err != nil {
		return "", err
	}
	return strings.TrimRight(s.cfg.UserDomain, "/") + "/api/sub/" + token, nil
}

// RotateURL revokes the existing canonical bearer before returning its
// replacement. The caller supplies the epoch from its authenticated session.
func (s *UnifiedSubscriptionService) RotateURL(ctx context.Context, id uuid.UUID, epoch string) (string, error) {
	if s == nil || s.r1 == nil || id == uuid.Nil || epoch == "" {
		return "", ErrSubscriptionUnavailable
	}
	base, err := url.Parse(strings.TrimRight(s.cfg.UserDomain, "/"))
	if err != nil || base.Host == "" || base.Scheme != "https" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return "", ErrSubscriptionUnavailable
	}
	rotator, ok := s.r1.tokens.(R1SubscriptionTokenRotator)
	if !ok {
		return "", ErrSubscriptionUnavailable
	}
	bytes := make([]byte, 32)
	if _, err = rand.Read(bytes); err != nil {
		return "", ErrSubscriptionUnavailable
	}
	token, err := rotator.RotateSubscriptionToken(ctx, id, hex.EncodeToString(bytes), epoch)
	if err != nil || len(token) != 64 {
		return "", ErrSubscriptionUnavailable
	}
	if _, err = hex.DecodeString(token); err != nil {
		return "", ErrSubscriptionUnavailable
	}
	owner, err := s.r1.tokens.SubscriptionOwner(ctx, token)
	if err != nil || owner != id {
		return "", ErrSubscriptionUnavailable
	}
	return strings.TrimRight(s.cfg.UserDomain, "/") + "/api/sub/" + token, nil
}

// fetch trusts only the configured subscription origin and path, never an arbitrary
// URL from an HTTP request or an upstream redirect. Errors must not expose keys.
type subscriptionSource struct {
	Body    []byte
	Headers http.Header
}

// SubscriptionResponse carries only public subscription metadata, never upstream
// cookies, cache validators, credentials, or transport-specific response headers.
type SubscriptionResponse struct {
	Body        []byte
	ContentType string
	Headers     http.Header
	ExpiresAt   time.Time
	HasTelegram bool
}

// The management page belongs to the combined account, not either upstream
// Remnawave account. The HTTP handler supplies Profile-Web-Page-Url locally.
var subscriptionResponseHeaders = []string{"Content-Disposition", "Profile-Title", "Profile-Update-Interval", "Support-Url", "Announce", "Announce-Url", "Routing", "Routing-Enable", "Routing-Button-Url", "Routing-Button-Name"}

func (s *UnifiedSubscriptionService) fetch(ctx context.Context, target string, headers http.Header) (*subscriptionSource, error) {
	base, err := url.Parse(strings.TrimRight(s.cfg.SubBaseURL, "/"))
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	u, err := url.Parse(target)
	if err != nil || base.Host == "" || base.Scheme != "https" || base.User != nil || u.User != nil || u.Scheme != base.Scheme || u.Host != base.Host || !strings.HasPrefix(u.Path, strings.TrimRight(base.Path, "/")+"/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrSubscriptionUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	// Remnawave selects its configured response rule/template for the real
	// importing client. Never impersonate a different VPN application.
	for _, k := range []string{"User-Agent", "Accept", "Accept-Language", "X-Hwid", "X-Device-Os", "X-Ver-Os", "X-Device-Model", "X-Client-Version"} {
		if v := headers.Get(k); v != "" {
			limit := 512
			if k == "User-Agent" || k == "Accept" || k == "Accept-Language" {
				limit = 4096
			}
			if len(v) > limit || strings.ContainsAny(v, "\r\n") {
				return nil, ErrSubscriptionUnavailable
			}
			req.Header.Set(k, v)
		}
	}
	// Go otherwise invents its own user agent when the original was absent.
	if headers.Get("User-Agent") == "" {
		req.Header["User-Agent"] = []string{""}
	}
	// Both records see the same device identity. Credentials/cookies stay local.
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	defer resp.Body.Close()
	for _, key := range []string{"X-Hwid-Max-Devices-Reached", "X-Hwid-Limit"} {
		for _, value := range resp.Header.Values(key) {
			if strings.EqualFold(strings.TrimSpace(value), "true") {
				return nil, errSubscriptionRejected
			}
		}
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode < 500 {
			return nil, errSubscriptionRejected
		}
		return nil, ErrSubscriptionUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
	if err != nil || len(data) > 4<<20 {
		return nil, ErrSubscriptionUnavailable
	}
	meta := make(http.Header)
	for _, key := range subscriptionResponseHeaders {
		if value := resp.Header.Get(key); value != "" {
			if len(value) > 64<<10 {
				return nil, ErrSubscriptionUnavailable
			}
			meta.Set(key, value)
		}
	}
	return &subscriptionSource{Body: data, Headers: meta}, nil
}

// MergeSubscriptionLinks supports raw and base64 lists. Structured configs are
// rejected here; MergeSubscriptionContent handles complete Xray JSON profiles.
func MergeSubscriptionLinks(parts ...[]byte) ([]byte, error) {
	seen := map[string]bool{}
	lines := []string{}
	for _, part := range parts {
		raw := string(trimSubscription(part))
		if raw == "" {
			return nil, ErrSubscriptionUnavailable
		}
		if !strings.Contains(raw, "://") {
			encoded := strings.Join(strings.Fields(raw), "")
			decoded := false
			for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
				b, err := encoding.DecodeString(encoded)
				if err == nil {
					raw = strings.TrimSpace(string(b))
					decoded = true
					break
				}
			}
			if !decoded {
				return nil, fmt.Errorf("панель должна отдавать подписку в формате списка ссылок")
			}
		}
		for _, line := range strings.Split(raw, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			u, err := url.Parse(line)
			if err != nil {
				return nil, ErrSubscriptionUnavailable
			}
			switch u.Scheme {
			case "vless", "vmess", "trojan", "ss", "ssr", "hysteria2", "hy2", "tuic":
			default:
				return nil, fmt.Errorf("неподдерживаемый формат подписки")
			}
			if u.Host == "" || len(line) > 65536 {
				return nil, ErrSubscriptionUnavailable
			}
			if !seen[line] {
				lines = append(lines, line)
				seen[line] = true
			}
		}
	}
	if len(lines) == 0 {
		return nil, ErrSubscriptionUnavailable
	}
	return []byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(lines, "\n") + "\n"))), nil
}

// Content is retained for callers needing only body and expiry.
func (s *UnifiedSubscriptionService) Content(ctx context.Context, token string, headers http.Header) ([]byte, time.Time, error) {
	response, err := s.Response(ctx, token, headers)
	if err != nil {
		return nil, time.Time{}, err
	}
	return response.Body, response.ExpiresAt, nil
}
func (s *UnifiedSubscriptionService) Response(ctx context.Context, token string, headers http.Header) (*SubscriptionResponse, error) {
	if s.r1 != nil {
		return s.responseR1(ctx, token, headers)
	}
	if len(token) != 64 {
		return nil, ErrSubscriptionNotFound
	}
	if _, err := hex.DecodeString(token); err != nil {
		return nil, ErrSubscriptionNotFound
	}
	id, err := s.repo.Bypass.SubscriptionOwner(ctx, token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSubscriptionNotFound
	}
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	u, err := s.repo.User.GetByID(ctx, id)
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	if !u.IsActive || !u.ExpireAt.Valid || !u.ExpireAt.Time.After(time.Now()) || u.SubscriptionURL == "" {
		return nil, ErrSubscriptionNotFound
	}
	targets := []string{u.SubscriptionURL}
	c, err := s.repo.Bypass.Config(ctx)
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	if c.Enabled {
		a, e := s.repo.Bypass.Account(ctx, id, false)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, ErrSubscriptionUnavailable
		}
		if e == nil && a.Provisioned && a.PurchasedBytes > a.UsedBytes {
			targets = append(targets, strings.TrimRight(s.cfg.SubBaseURL, "/")+"/"+a.ShortUUID)
		}
	}
	// Cache only a previously complete response, scoped to this exact importing
	// identity, targets and entitlement state. Every request rechecks DB access first.
	cacheInput := token + "|" + strings.Join(targets, "|") + "|" + u.ExpireAt.Time.String() + fmt.Sprint(u.DevicesCount, c.SquadIDs)
	keys := []string{}
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		cacheInput += "|" + key + ":" + strings.Join(headers.Values(key), ",")
	}
	cacheKey := sha256.Sum256([]byte(cacheInput))
	flight, version := s.startSubscriptionFlight(cacheKey)
	defer s.finishSubscriptionFlight(cacheKey, flight)
	cachedResponse := func() *SubscriptionResponse {
		s.cacheMu.Lock()
		defer s.cacheMu.Unlock()
		entry, ok := s.cache[cacheKey]
		if !flight.rejected && ok && time.Now().Before(entry.until) {
			return entry.response
		}
		return nil
	}
	type result struct {
		index int
		data  *subscriptionSource
		err   error
	}
	ch := make(chan result, len(targets))
	for i, target := range targets {
		go func(i int, target string) { data, e := s.fetch(ctx, target, headers); ch <- result{i, data, e} }(i, target)
	}
	parts := make([][]byte, len(targets))
	sources := make([]*subscriptionSource, len(targets))
	var fetchErr error
	for range targets {
		r := <-ch
		if r.err != nil {
			if fetchErr == nil || errors.Is(r.err, errSubscriptionRejected) {
				fetchErr = r.err
			}
			continue
		}
		parts[r.index] = r.data.Body
		sources[r.index] = r.data
	}
	// Collect both results before considering fallback: a fast outage must not
	// hide a slower policy refusal from the other identity.
	if fetchErr != nil {
		if errors.Is(fetchErr, errSubscriptionRejected) {
			s.rejectCachedSubscription(cacheKey)
		} else if cached := cachedResponse(); cached != nil {
			return cached, nil
		}
		return nil, fetchErr
	}
	content, contentType, err := MergeSubscriptionContent(parts...)
	if err != nil {
		return nil, err
	}
	response := &SubscriptionResponse{Body: content, ContentType: contentType, Headers: sources[0].Headers, ExpiresAt: u.ExpireAt.Time, HasTelegram: u.TelegramID.Valid}
	s.cacheMu.Lock()
	if flight.rejected {
		s.cacheMu.Unlock()
		return nil, ErrSubscriptionUnavailable
	}
	if s.cache == nil {
		s.cache = map[[32]byte]subscriptionCacheEntry{}
	}
	size := 0
	for key, entry := range s.cache {
		if time.Now().After(entry.until) {
			delete(s.cache, key)
		} else {
			size += len(entry.response.Body)
		}
	}
	if version == s.cacheVersion && len(content) < 1<<20 && len(s.cache) < 64 && size+len(content) < 8<<20 {
		s.cache[cacheKey] = subscriptionCacheEntry{response: response, until: time.Now().Add(30 * time.Second)}
	}
	s.cacheMu.Unlock()
	return response, nil
}
