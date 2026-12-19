package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/domain/entitlement"
)

type R1FeedSource interface {
	AdmitFeedHWID(context.Context, string, string) error
	FeedSnapshotForHWID(context.Context, string, string) (entitlement.FeedSnapshot, error)
}

type R1SubscriptionTokenOwner interface {
	SubscriptionOwner(context.Context, string) (uuid.UUID, error)
}

// Optional publishing capability on the SAME token source. A read-only source
// may serve existing tokens but must never fall back to a public Panel URL.
type R1SubscriptionTokenIssuer interface {
	EnsureSubscriptionToken(context.Context, uuid.UUID, string) (string, error)
}
type R1SubscriptionTokenRotator interface {
	RotateSubscriptionToken(context.Context, uuid.UUID, string, string) (string, error)
}
type R1SubscriptionTarget func(context.Context, entitlement.FeedIdentity) (string, error)
type r1FeedAccess struct {
	admit    func(context.Context, string, string) error
	snapshot func(context.Context, string, string) (entitlement.FeedSnapshot, error)
	targets  R1SubscriptionTarget
	tokens   R1SubscriptionTokenOwner
	now      func() time.Time
}

var subscriptionHWID = regexp.MustCompile(`^[A-Za-z0-9=-]{10,64}$`)

// HWID is the accepted subscription-level client claim, not physical identity
// proof. Normalize its one unambiguous value before any upstream or cache use.
func subscriptionHWIDHeaders(headers http.Header) (http.Header, error) {
	var hwid string
	found := false
	for key, values := range headers {
		if !strings.EqualFold(key, "X-Hwid") {
			continue
		}
		if found || len(values) != 1 || !subscriptionHWID.MatchString(values[0]) {
			return nil, ErrSubscriptionUnavailable
		}
		found, hwid = true, values[0]
	}
	if !found {
		return nil, ErrSubscriptionUnavailable
	}
	result := headers.Clone()
	for key := range result {
		if strings.EqualFold(key, "X-Hwid") {
			delete(result, key)
		}
	}
	result.Set("X-Hwid", hwid)
	return result, nil
}

// Explicit serving profile; existing durable aggregate token lookup is reused.
// URLs must be resolved by a trusted server binding for each exact identity.
// No implicit legacy-rights fallback or partial profile is permitted.
func (s *UnifiedSubscriptionService) WithR1Feed(q R1FeedSource, tokens R1SubscriptionTokenOwner, targets R1SubscriptionTarget, now func() time.Time) (*UnifiedSubscriptionService, error) {
	if s == nil || s.cfg == nil || s.client == nil || q == nil || tokens == nil || targets == nil || now == nil {
		return nil, ErrSubscriptionUnavailable
	}
	return &UnifiedSubscriptionService{repo: s.repo, cfg: s.cfg, client: s.client, r1: &r1FeedAccess{admit: q.AdmitFeedHWID, snapshot: q.FeedSnapshotForHWID, targets: targets, tokens: tokens, now: now}}, nil
}
func (s *UnifiedSubscriptionService) responseR1(ctx context.Context, token string, headers http.Header) (*SubscriptionResponse, error) {
	if len(token) != 64 {
		return nil, ErrSubscriptionNotFound
	}
	if _, err := hex.DecodeString(token); err != nil {
		return nil, ErrSubscriptionNotFound
	}
	headers, err := subscriptionHWIDHeaders(headers)
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	owner, err := s.r1.tokens.SubscriptionOwner(ctx, token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSubscriptionNotFound
	}
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	hwid := sha256.Sum256([]byte(headers.Get("X-Hwid")))
	hwidHash := hex.EncodeToString(hwid[:])
	if s.r1.admit == nil || s.r1.admit(ctx, owner.String(), hwidHash) != nil {
		return nil, ErrSubscriptionUnavailable
	}
	snapshot, err := s.r1.snapshot(ctx, owner.String(), hwidHash)
	if err != nil || snapshot.OwnerID != owner.String() || len(snapshot.Revision) != 64 || !snapshot.ExpiresAt.After(s.r1.now()) || len(snapshot.Identities) != 2 {
		return nil, ErrSubscriptionUnavailable
	}
	if snapshot.Identities[0].Mode != "bypass" || snapshot.Identities[1].Mode != "ordinary" || !snapshot.Identities[1].NativeEnabled {
		return nil, ErrSubscriptionUnavailable
	}
	// The ordinary identity is required for every paid subscription. Bypass is
	// included only when the canonical desired native target enables it; its
	// disabled Panel identity may legitimately reject device admission.
	identities := []entitlement.FeedIdentity{snapshot.Identities[1]}
	if snapshot.Identities[0].NativeEnabled {
		identities = append(identities, snapshot.Identities[0])
	}
	targets := make([]string, len(identities))
	for i, id := range identities {
		targets[i], err = s.r1.targets(ctx, id)
		if err != nil || targets[i] == "" {
			return nil, ErrSubscriptionUnavailable
		}
	}
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	// Raw byte lengths and grouping counts avoid aliases between header keys,
	// values and cardinalities, including non-UTF8 HTTP header bytes.
	fields := []string{token, snapshot.Revision, strconv.Itoa(len(targets))}
	fields = append(fields, targets...)
	fields = append(fields, strconv.Itoa(len(keys)))
	for _, key := range keys {
		values := headers[key]
		fields = append(fields, key, strconv.Itoa(len(values)))
		fields = append(fields, values...)
	}
	h := sha256.New()
	for _, field := range fields {
		h.Write([]byte(strconv.Itoa(len(field)) + ":" + field))
	}
	var key [32]byte
	copy(key[:], h.Sum(nil))
	flight, version := s.startSubscriptionFlight(key)
	defer s.finishSubscriptionFlight(key, flight)
	recheck := func() error {
		currentOwner, e := s.r1.tokens.SubscriptionOwner(ctx, token)
		if e != nil || currentOwner != owner {
			return ErrSubscriptionUnavailable
		}
		current, e := s.r1.snapshot(ctx, owner.String(), hwidHash)
		if e != nil || current.Revision != snapshot.Revision || current.OwnerID != snapshot.OwnerID || !current.ExpiresAt.Equal(snapshot.ExpiresAt) || !current.ExpiresAt.After(s.r1.now()) {
			return ErrSubscriptionUnavailable
		}
		return nil
	}
	sources := make([]*subscriptionSource, len(targets))
	var fetchErr error
	for i, target := range targets {
		sources[i], err = s.fetch(ctx, target, headers)
		if err != nil {
			if fetchErr == nil || errors.Is(err, errSubscriptionRejected) {
				fetchErr = err
			}
		} else if len(sources[i].Body) == 0 && fetchErr == nil {
			fetchErr = ErrSubscriptionUnavailable
		}
	}
	if fetchErr != nil {
		if errors.Is(fetchErr, errSubscriptionRejected) {
			s.rejectCachedSubscription(key)
			return nil, ErrSubscriptionUnavailable
		}
		if recheck() != nil {
			return nil, ErrSubscriptionUnavailable
		}
		s.cacheMu.Lock()
		entry, ok := s.cache[key]
		valid := !flight.rejected && ok && s.r1.now().Before(entry.until)
		s.cacheMu.Unlock()
		if valid {
			return cloneSubscription(entry.response), nil
		}
		return nil, ErrSubscriptionUnavailable
	}
	parts := make([][]byte, len(sources))
	for i := range sources {
		parts[i] = sources[i].Body
	}
	body, contentType, err := MergeSubscriptionContent(parts...)
	if err != nil {
		return nil, ErrSubscriptionUnavailable
	}
	if recheck() != nil {
		return nil, ErrSubscriptionUnavailable
	}
	response := &SubscriptionResponse{Body: body, ContentType: contentType, Headers: sources[0].Headers.Clone(), ExpiresAt: snapshot.ExpiresAt, HasTelegram: snapshot.HasTelegram}
	until := s.r1.now().Add(30 * time.Second)
	if snapshot.ExpiresAt.Before(until) {
		until = snapshot.ExpiresAt
	}
	s.cacheMu.Lock()
	if flight.rejected {
		s.cacheMu.Unlock()
		return nil, ErrSubscriptionUnavailable
	}
	if s.cache == nil {
		s.cache = map[[32]byte]subscriptionCacheEntry{}
	}
	size := 0
	for k, entry := range s.cache {
		if !s.r1.now().Before(entry.until) {
			delete(s.cache, k)
		} else {
			size += len(entry.response.Body)
		}
	}
	if version == s.cacheVersion && len(body) < 1<<20 && len(s.cache) < 64 && size+len(body) < 8<<20 {
		s.cache[key] = subscriptionCacheEntry{response: cloneSubscription(response), until: until}
	}
	s.cacheMu.Unlock()
	return response, nil
}
func cloneSubscription(v *SubscriptionResponse) *SubscriptionResponse {
	copy := *v
	copy.Body = append([]byte(nil), v.Body...)
	copy.Headers = v.Headers.Clone()
	return &copy
}
