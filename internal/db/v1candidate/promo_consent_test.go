package v1candidate

import (
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"testing"
	"time"
)

func TestPromoConsentSQLRedemptionAndReplayRequireCurrentLegalAndEpoch(t *testing.T) {
	db, d, _, s, c, now := promoFixture(t)
	seedOpenSalesFixture(t, db)
	// Exact same strict flag as NewConsentedDraftStore; ordinary fixture remains
	// unchanged so existing standalone source-contract tests retain their scope.
	d.requireConsent = true
	ctx := promoOwner(c.OwnerID)
	_, err := s.Redeem(ctx, c.OwnerID, "DEMO20")
	require.ErrorIs(t, err, ErrLegalRevision)
	arc, err := NewLegalArchive(t.Context(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	b := legalFixtureBundle()
	pub, err := arc.Publish(salesOwner(*now), LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_legal"}, b)
	require.NoError(t, err)
	_, err = s.Redeem(ctx, c.OwnerID, "DEMO20")
	require.ErrorIs(t, err, ErrConsentRequired)
	var uses, grants int
	require.NoError(t, db.QueryRow(`SELECT current_uses FROM promo_definitions WHERE code='DEMO20'`).Scan(&uses))
	require.Zero(t, uses)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM promo_grants`).Scan(&grants))
	require.Zero(t, grants)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	var epoch string
	require.NoError(t, db.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	session := WithPurchaseEpoch(ctx, epoch)
	first, err := s.Redeem(session, c.OwnerID, "DEMO20")
	require.NoError(t, err)
	b.Terms += " synthetic revision two"
	pub, err = arc.Publish(salesOwner(*now), LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_revision", ExpectedRevision: 1}, b)
	require.NoError(t, err)
	_, err = s.Redeem(session, c.OwnerID, "DEMO20")
	require.ErrorIs(t, err, ErrConsentRequired)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	next := uuid.NewString()
	exec(t, db, `UPDATE security_recovery_state SET restore_epoch=$1`, next)
	_, err = s.Redeem(session, c.OwnerID, "DEMO20")
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	replay, err := s.Redeem(WithPurchaseEpoch(ctx, next), c.OwnerID, "DEMO20")
	require.NoError(t, err)
	require.Equal(t, first.Ref, replay.Ref)
	require.NoError(t, db.QueryRow(`SELECT current_uses FROM promo_definitions WHERE code='DEMO20'`).Scan(&uses))
	require.Equal(t, 1, uses)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM promo_grants`).Scan(&grants))
	require.Equal(t, 1, grants)
}
