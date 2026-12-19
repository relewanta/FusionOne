package r1profile

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"net/http"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/entitlement"
	"remnawave-fusion/internal/service"
	"strings"
	"testing"
	"time"
)

// URL publication must use the owner token store, without invoking native I/O.
type profileURLSource struct{}

func (profileURLSource) AdmitFeedHWID(context.Context, string, string) error {
	return service.ErrSubscriptionUnavailable
}
func (profileURLSource) FeedSnapshotForHWID(context.Context, string, string) (entitlement.FeedSnapshot, error) {
	return entitlement.FeedSnapshot{}, service.ErrSubscriptionUnavailable
}

func TestCanonicalProfilePurchaseStatusUsesCurrentPeriodSource(t *testing.T) {
	paid := v1candidate.EntitlementTerms{Current: &v1candidate.PeriodTerms{Period: entitlement.Period{Source: entitlement.Source{Kind: "paid"}}}}
	trial := v1candidate.EntitlementTerms{Current: &v1candidate.PeriodTerms{Period: entitlement.Period{Source: entitlement.Source{Kind: "trial"}}}}
	scheduledPaid := v1candidate.EntitlementTerms{Current: trial.Current, NextPaid: &v1candidate.PeriodTerms{Period: entitlement.Period{Source: entitlement.Source{Kind: "paid"}}}}
	require.True(t, profileHasCurrentPaidPeriod(paid))
	require.False(t, profileHasCurrentPaidPeriod(trial))
	require.False(t, profileHasCurrentPaidPeriod(scheduledPaid), "a scheduled purchase must not relabel current trial access")
	require.False(t, profileHasCurrentPaidPeriod(v1candidate.EntitlementTerms{}))
}

func TestCanonicalProfileSubscriptionSQLReadyOwnerAndPendingStaySeparate(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	s := f.startup.auth
	clocked, err := v1candidate.NewPeriodAllocator(t.Context(), f.f.DB, s.c.Now, nil, nil)
	require.NoError(t, err)
	tokens, err := v1candidate.NewSubscriptionTokens(clocked)
	require.NoError(t, err)
	s.subscription, err = service.NewUnifiedSubscriptionService(nil, s.c.Config).WithR1Feed(profileURLSource{}, tokens, func(context.Context, entitlement.FeedIdentity) (string, error) {
		return "", service.ErrSubscriptionUnavailable
	}, s.c.Now)
	require.NoError(t, err)
	owner := f.f.Owner
	policy, err := s.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner})
	var ready service.ProfileView
	require.NoError(t, s.publishProfileSubscription(ctx, &ready, uuid.MustParse(owner), policy.Epoch, true))
	require.True(t, ready.HasActiveVPN)
	require.True(t, strings.HasPrefix(ready.User.SubscriptionURL, "https://my.example.test/api/sub/"))
	var repeated service.ProfileView
	require.NoError(t, s.publishProfileSubscription(ctx, &repeated, uuid.MustParse(owner), policy.Epoch, true))
	require.Equal(t, ready.User.SubscriptionURL, repeated.User.SubscriptionURL)
	pending := ready
	require.NoError(t, s.publishProfileSubscription(ctx, &pending, uuid.MustParse(owner), policy.Epoch, false))
	require.Empty(t, pending.User.SubscriptionURL)
	require.False(t, pending.HasActiveVPN)
	foreign := ready
	require.Error(t, s.publishProfileSubscription(t.Context(), &foreign, uuid.MustParse(owner), policy.Epoch, true))
	require.Empty(t, foreign.User.SubscriptionURL)
	require.False(t, foreign.HasActiveVPN)
	// An active local paid period has no native receipt in this fixture. The real
	// /me adapter must keep the URL hidden rather than trust a local expiry alone.
	require.NoError(t, s.bindBusiness(t.Context(), businessFixturePolicy()))
	jwt, err := policy.IssueUser(s.c.Config.JWTUserSecret, uuid.MustParse(owner), "", s.c.Now(), 24*time.Hour)
	require.NoError(t, err)
	w := f.request(http.MethodGet, "/api/user/me", "", &http.Cookie{Name: "user_token", Value: jwt})
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"subscription_url":""`)
	require.Contains(t, w.Body.String(), `"has_active_vpn":false`)
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET restore_epoch=$1`, uuid.NewString())
	require.NoError(t, err)
	stale := ready
	require.Error(t, s.publishProfileSubscription(ctx, &stale, uuid.MustParse(owner), policy.Epoch, true))
	require.Empty(t, stale.User.SubscriptionURL)
	require.False(t, stale.HasActiveVPN)
}

func TestCanonicalSubscriptionRotateUsesAuthenticatedUserPrincipal(t *testing.T) {
	f := newCanonicalAuthFixture(t)
	s := f.startup.auth
	clocked, err := v1candidate.NewPeriodAllocator(t.Context(), f.f.DB, s.c.Now, nil, nil)
	require.NoError(t, err)
	tokens, err := v1candidate.NewSubscriptionTokens(clocked)
	require.NoError(t, err)
	s.subscription, err = service.NewUnifiedSubscriptionService(nil, s.c.Config).WithR1Feed(profileURLSource{}, tokens, func(context.Context, entitlement.FeedIdentity) (string, error) {
		return "", service.ErrSubscriptionUnavailable
	}, s.c.Now)
	require.NoError(t, err)
	require.NoError(t, s.bindBusiness(t.Context(), businessFixturePolicy()))
	f.startup.ingress = s.Handler()

	ownerID := uuid.MustParse(f.f.Owner)
	policy, err := s.reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	userContext := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: ownerID.String()})
	oldURL, err := s.subscription.URL(userContext, ownerID)
	require.NoError(t, err)
	oldToken := strings.TrimPrefix(oldURL, "https://my.example.test/api/sub/")
	require.Len(t, oldToken, 64)

	jwt, err := policy.IssueUser(s.c.Config.JWTUserSecret, ownerID, "", s.c.Now(), 24*time.Hour)
	require.NoError(t, err)
	w := f.request(http.MethodPost, "/api/user/subscription/rotate", `{"confirm":true}`, &http.Cookie{Name: "user_token", Value: jwt})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var newToken string
	require.NoError(t, f.f.DB.QueryRow(`SELECT token FROM combined_subscriptions WHERE user_id=$1`, ownerID).Scan(&newToken))
	require.NotEqual(t, oldToken, newToken)
	_, err = tokens.SubscriptionOwner(t.Context(), oldToken)
	require.Error(t, err, "the previous bearer is revoked")
	newOwner, err := tokens.SubscriptionOwner(t.Context(), newToken)
	require.NoError(t, err)
	require.Equal(t, ownerID, newOwner)
}
