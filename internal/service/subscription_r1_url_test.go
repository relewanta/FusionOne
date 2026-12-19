package service

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

type feedIssuerFixture struct {
	owner      uuid.UUID
	key        string
	generated  []string
	wrongOwner bool
}

func (f *feedIssuerFixture) EnsureSubscriptionToken(_ context.Context, owner uuid.UUID, key string) (string, error) {
	if owner != f.owner {
		return "", sql.ErrNoRows
	}
	f.generated = append(f.generated, key)
	if f.key == "" {
		f.key = key
	}
	return f.key, nil
}
func (f *feedIssuerFixture) SubscriptionOwner(_ context.Context, key string) (uuid.UUID, error) {
	if key != f.key {
		return uuid.Nil, sql.ErrNoRows
	}
	if f.wrongOwner {
		return uuid.New(), nil
	}
	return f.owner, nil
}

func TestR1SubscriptionProfileNeverPublishesDirectPanelLink(t *testing.T) {
	owner := uuid.New()
	issuer := &feedIssuerFixture{owner: owner}
	s := NewUnifiedSubscriptionService(nil, &config.Config{UserDomain: "https://fusion.example.test"})
	s.r1 = &r1FeedAccess{tokens: issuer}
	u := &repository.User{ID: owner, SubscriptionURL: "https://panel.example.test/PRIVATE-DIRECT-LINK"}
	first, err := s.ProfileURL(t.Context(), u)
	require.NoError(t, err)
	second, err := s.ProfileURL(t.Context(), u)
	require.NoError(t, err)
	require.Equal(t, first, second, "aggregate URL remains stable at the authoritative token source")
	require.Equal(t, "https://fusion.example.test/api/sub/"+issuer.key, first)
	require.Len(t, issuer.key, 64)
	require.Len(t, issuer.generated, 2)
	require.NotEqual(t, issuer.generated[0], issuer.generated[1])
	require.NotContains(t, first, "PRIVATE-DIRECT-LINK")
	issuer.wrongOwner = true
	url, err := s.ProfileURL(t.Context(), u)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Empty(t, url)
	issuer.wrongOwner = false
	issuer.key = "PRIVATE-HOSTILE/KEY"
	url, err = s.ProfileURL(t.Context(), u)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Empty(t, url)
	require.NotContains(t, err.Error(), "PRIVATE")
	s.r1.tokens = &feedFixtureTokens{owner: owner}
	url, err = s.ProfileURL(t.Context(), u)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
	require.Empty(t, url, "read-only source cannot silently use legacy URL")
	_, err = s.ProfileURL(t.Context(), nil)
	require.ErrorIs(t, err, ErrSubscriptionNotFound)
	issuer.key = strings.Repeat("a", 64)
	s.r1.tokens = issuer
	u.ID = uuid.Nil
	_, err = s.ProfileURL(t.Context(), u)
	require.ErrorIs(t, err, ErrSubscriptionUnavailable)
}
