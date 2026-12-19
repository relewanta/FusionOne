package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/domain/entitlement"
)

func TestR1SubscriptionEarlierFetchCannotRefillCacheAfterAdmissionRefusal(t *testing.T) {
	for _, same := range []bool{true, false} {
		name := "same_device"
		if !same {
			name = "different_device"
		}
		t.Run(name, func(t *testing.T) {
			var phase atomic.Int32
			var held atomic.Bool
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				positive := func() {
					_, _ = w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@node.example.test:443#test\n"))
				}
				switch phase.Load() {
				case 1:
					if r.URL.Path == "/sub/ordinary" && held.CompareAndSwap(false, true) {
						// Hold an earlier positive read while a later request is refused.
						close(entered)
						select {
						case <-release:
							positive()
						case <-r.Context().Done():
						}
						return
					}
					if r.URL.Path == "/sub/ordinary" {
						w.Header().Set("X-Hwid-Limit", "true")
						positive()
					} else {
						w.WriteHeader(503)
					}
				case 3:
					w.WriteHeader(503)
				default:
					positive()
				}
			}))
			defer server.Close()
			defer once.Do(func() { close(release) })
			owner := uuid.New()
			now := time.Now()
			token := strings.Repeat("a", 64)
			s := NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: server.URL + "/sub"})
			s.client = server.Client()
			s.r1 = &r1FeedAccess{admit: allowFeedAdmissionFixture, tokens: &feedFixtureTokens{owner: owner}, now: func() time.Time { return now },
				targets: func(_ context.Context, i entitlement.FeedIdentity) (string, error) {
					return server.URL + "/sub/" + i.Mode, nil
				},
				snapshot: func(context.Context, string, string) (entitlement.FeedSnapshot, error) {
					return entitlement.FeedSnapshot{OwnerID: owner.String(), Revision: strings.Repeat("1", 64), ExpiresAt: now.Add(time.Hour),
						Identities: []entitlement.FeedIdentity{{Mode: "bypass", NativeEnabled: true}, {Mode: "ordinary", NativeEnabled: true}}}, nil
				}}
			headers := http.Header{"X-Hwid": {"test-device-123"}}
			_, err := s.Response(t.Context(), token, headers)
			require.NoError(t, err)
			phase.Store(1)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { _, e := s.Response(ctx, token, headers); done <- e }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("earlier read never entered")
			}
			refusedHeaders := headers.Clone()
			if !same {
				refusedHeaders.Set("X-Hwid", "other-test-device")
			}
			_, err = s.Response(ctx, token, refusedHeaders)
			require.ErrorIs(t, err, ErrSubscriptionUnavailable)
			phase.Store(2)
			once.Do(func() { close(release) })
			if same {
				require.ErrorIs(t, <-done, ErrSubscriptionUnavailable, "a newer admission refusal must also fence the earlier response itself")
			} else {
				require.NoError(t, <-done, "a different device refusal must not cancel this response")
			}
			phase.Store(3)
			response, err := s.Response(ctx, token, headers)
			if same {
				require.ErrorIs(t, err, ErrSubscriptionUnavailable, "a prior in-flight fetch must not resurrect a cache invalidated by admission refusal")
				require.Nil(t, response)
			} else {
				require.NoError(t, err, "a different device refusal cannot invalidate this device's existing cache")
				require.NotNil(t, response)
			}

			phase.Store(2)
			_, err = s.Response(ctx, token, headers)
			require.NoError(t, err, "a new successful request after refusal is independently admissible")
			phase.Store(3)
			_, err = s.Response(ctx, token, headers)
			require.NoError(t, err, "a fresh positive response may populate its own cache")
			s.cacheMu.Lock()
			remaining := len(s.flights)
			s.cacheMu.Unlock()
			require.Zero(t, remaining, "completed requests must not accumulate refusal tombstones")
		})
	}
}
