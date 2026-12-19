package v1candidate_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/service"
)

func TestSubscriptionFeedSQLCanonicalTokenSurvivesRestartAndClosesOnHold(t *testing.T) {
	f := v1candidate.NewBrowserFeedFixture(t)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Hwid") == "" {
			w.WriteHeader(400)
			return
		}
		_, _ = w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@node.example.test:443#" + strings.TrimPrefix(r.URL.Path, "/sub/") + "\n"))
	}))
	defer upstream.Close()
	previous := http.DefaultTransport
	http.DefaultTransport = upstream.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previous })
	newFeed := func() *service.UnifiedSubscriptionService {
		x, err := service.NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: upstream.URL + "/sub", UserDomain: "https://my.example.test"}).WithR1Feed(f.Queue, f.Tokens, func(_ context.Context, id entitlement.FeedIdentity) (string, error) {
			return upstream.URL + "/sub/" + id.Mode, nil
		}, f.Now)
		require.NoError(t, err)
		return x
	}
	owner := uuid.MustParse(f.Owner)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: f.Owner})
	url, err := newFeed().URL(ctx, owner)
	require.NoError(t, err)
	_, err = newFeed().URL(t.Context(), owner)
	require.ErrorIs(t, err, service.ErrSubscriptionUnavailable)
	url2, err := newFeed().URL(ctx, owner)
	require.NoError(t, err)
	require.Equal(t, url, url2)
	token := strings.TrimPrefix(url, "https://my.example.test/api/sub/")
	r, err := newFeed().Response(t.Context(), token, http.Header{"X-Hwid": {"p136-synthetic-device"}})
	require.NoError(t, err)
	require.Contains(t, string(r.Body), "ordinary")
	require.Contains(t, string(r.Body), "bypass")
	require.NoError(t, f.Hold())
	_, err = newFeed().Response(t.Context(), token, http.Header{"X-Hwid": {"p136-synthetic-device"}})
	require.Error(t, err)
}

type feedPipelineToken struct{ owner uuid.UUID }

func (f feedPipelineToken) SubscriptionOwner(_ context.Context, token string) (uuid.UUID, error) {
	if token != strings.Repeat("a", 64) {
		return uuid.Nil, service.ErrSubscriptionNotFound
	}
	return f.owner, nil
}

// Real owned PostgreSQL-to-service path; upstream and native receipts remain
// explicit local fixtures. This never asserts an external production gate.
func TestSubscriptionFeedSQLAdmissionPendingCacheRevocationAndReconstruction(t *testing.T) {
	f := v1candidate.NewBrowserFeedFixture(t)
	var requests atomic.Int32
	var outage atomic.Bool
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if outage.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Header.Get("X-Hwid") == "" {
			t.Error("upstream request lost HWID")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte("vless://aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa@node.example.test:443#" + strings.TrimPrefix(r.URL.Path, "/sub/") + "\n"))
	}))
	t.Cleanup(upstream.Close)
	// The service uses the standard default transport. This sequential test trusts
	// only its own ephemeral TLS server, and restores the transport before return.
	previous := http.DefaultTransport
	http.DefaultTransport = upstream.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = previous })
	newFeed := func() *service.UnifiedSubscriptionService {
		feed, err := service.NewUnifiedSubscriptionService(nil, &config.Config{SubBaseURL: upstream.URL + "/sub"}).WithR1Feed(
			f.Queue, feedPipelineToken{owner: uuid.MustParse(f.Owner)}, func(_ context.Context, id entitlement.FeedIdentity) (string, error) {
				return upstream.URL + "/sub/" + id.Mode, nil
			}, f.Now)
		require.NoError(t, err)
		return feed
	}
	feed := newFeed()
	token := strings.Repeat("a", 64)
	firstHeaders := http.Header{"X-Hwid": {"p136-synthetic-device"}}
	first, err := feed.Response(t.Context(), token, firstHeaders)
	require.NoError(t, err)
	require.Contains(t, string(first.Body), "ordinary")
	require.Contains(t, string(first.Body), "bypass")
	require.EqualValues(t, 2, requests.Load())
	secondHeaders := http.Header{"X-Hwid": {"pipeline-second-device"}}
	_, err = feed.Response(t.Context(), token, secondHeaders)
	require.ErrorIs(t, err, service.ErrSubscriptionUnavailable, "new registry must await both native projections")
	require.EqualValues(t, 2, requests.Load(), "pending admission cannot contact either source")
	f.Reconcile()
	second, err := feed.Response(t.Context(), token, secondHeaders)
	require.NoError(t, err)
	require.EqualValues(t, 4, requests.Load())
	outage.Store(true)
	cached, err := feed.Response(t.Context(), token, secondHeaders)
	require.NoError(t, err)
	require.Equal(t, second.Body, cached.Body)
	require.EqualValues(t, 6, requests.Load())
	_, err = newFeed().Response(t.Context(), token, secondHeaders)
	require.ErrorIs(t, err, service.ErrSubscriptionUnavailable, "a reconstructed service has no persisted positive cache")
	require.EqualValues(t, 8, requests.Load())
	hash := sha256.Sum256([]byte(secondHeaders.Get("X-Hwid")))
	_, err = f.DB.ExecContext(t.Context(), `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE user_id=$1 AND hwid_hash=$2`, f.Owner, hex.EncodeToString(hash[:]))
	require.NoError(t, err)
	for _, instance := range []*service.UnifiedSubscriptionService{feed, newFeed()} {
		response, err := instance.Response(t.Context(), token, secondHeaders)
		require.ErrorIs(t, err, service.ErrSubscriptionUnavailable)
		require.Nil(t, response, "warm cache and restart must preserve a durable HWID tombstone")
	}
	require.EqualValues(t, 8, requests.Load(), "revocation closes before upstream/cache access")
	var devices int
	require.NoError(t, f.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM registered_devices WHERE user_id=$1`, f.Owner).Scan(&devices))
	require.Equal(t, 2, devices, "refresh/cache/reconstruction cannot create duplicate device rows")
}
