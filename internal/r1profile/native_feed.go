package r1profile

import (
	"context"
	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/nativepanel"
	"remnawave-fusion/internal/service"
	"time"
)

type feedAdmissionKey struct{}

// Only the server's token-resolved feed service grants this local admission
// context. It is an accepted HWID claim, not hardware authentication/Node proof.
type canonicalFeedSource struct{ queue *v1candidate.VPNQueue }

func (s canonicalFeedSource) AdmitFeedHWID(ctx context.Context, owner, hash string) error {
	return s.queue.AdmitFeedHWID(context.WithValue(ctx, feedAdmissionKey{}, true), owner, hash)
}
func (s canonicalFeedSource) FeedSnapshotForHWID(ctx context.Context, owner, hash string) (entitlement.FeedSnapshot, error) {
	return s.queue.FeedSnapshotForHWID(ctx, owner, hash)
}

func (s *CanonicalIngress) bindNativeFeed(queue *v1candidate.VPNQueue, c *StockNativeConfig) error {
	client, err := remapi.NewClient(c.PanelURL, remapi.StaticToken{Token: c.Token}, remapi.WithClient(&http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}))
	if err != nil {
		return ErrStartup
	}
	reader, err := nativepanel.NewReader(remapi.NewClientExt(client))
	if err != nil {
		return ErrStartup
	}
	targets, err := reader.SubscriptionTargets(c.FeedBaseURL, func(_ context.Context, i entitlement.FeedIdentity) (nativepanel.FeedBinding, error) {
		b, e := nativepanel.ProvisionedBinding(i)
		return nativepanel.FeedBinding{Identity: i, Panel: b}, e
	})
	if err != nil {
		return ErrStartup
	}
	tokens, err := v1candidate.NewSubscriptionTokens(s.allocator)
	if err != nil {
		return ErrStartup
	}
	cfg := *s.c.Config
	cfg.SubBaseURL = c.FeedBaseURL
	feed, err := service.NewUnifiedSubscriptionService(nil, &cfg).WithR1Feed(canonicalFeedSource{queue}, tokens, targets, s.c.Now)
	if err != nil {
		return ErrStartup
	}
	s.feed = web.NewHandler(&cfg, nil, &service.Services{Subscription: feed}, nil, nil, nil, nil, nil, nil)
	s.subscription = feed
	return nil
}

func (s *CanonicalIngress) publishProfileSubscription(ctx context.Context, view *service.ProfileView, owner uuid.UUID, epoch string, ready bool) error {
	view.User.SubscriptionURL = ""
	view.HasActiveVPN = false
	if !ready || s.subscription == nil {
		return nil
	}
	var link string
	err := s.reader.WithCurrentEpoch(ctx, epoch, s.c.Now(), func(bound context.Context) error {
		var e error
		link, e = s.subscription.URL(bound, owner)
		return e
	})
	if err != nil {
		return err
	}
	view.User.SubscriptionURL = link
	view.HasActiveVPN = true
	view.StatusText = "Активна"
	return nil
}
