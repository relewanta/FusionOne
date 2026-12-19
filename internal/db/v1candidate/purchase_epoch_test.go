package v1candidate

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
)

func TestPurchaseEpochSQLLateOldSessionCannotCreateOrAdmit(t *testing.T) {
	db, _, base, c, now := draftFixture(t)
	seedOpenSalesFixture(t, db)
	s, err := NewConsentedDraftStore(t.Context(), db, base.policy, func() time.Time { return *now })
	require.NoError(t, err)
	arc, err := NewLegalArchive(t.Context(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	pub, err := arc.Publish(salesOwner(*now), LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_legal"}, legalFixtureBundle())
	require.NoError(t, err)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	var epoch string
	require.NoError(t, db.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	old := WithPurchaseEpoch(t.Context(), epoch)
	d, err := s.CreateOrdinary(old, c)
	require.NoError(t, err)
	j, err := NewAttemptJournal(s)
	require.NoError(t, err)
	attempt := AttemptCommand{ID: uuid.NewString(), OrderID: c.ID, OwnerID: c.OwnerID, Provider: "fixture", Merchant: "fixture", SnapshotHash: d.Quote.Hash()}
	_, err = j.Claim(old, attempt)
	require.NoError(t, err)
	next := uuid.NewString()
	exec(t, db, `UPDATE security_recovery_state SET restore_epoch=$1`, next)
	require.ErrorIs(t, s.checkConsent(old, c.OwnerID), auth.ErrRestoreSession)
	fresh := c
	fresh.ID = uuid.NewString()
	_, err = s.CreateOrdinary(old, fresh)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	_, err = j.Claim(old, attempt)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	require.ErrorIs(t, j.admitCreate(old, attempt), auth.ErrRestoreSession)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='sales_create_admitted'`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, s.checkConsent(WithPurchaseEpoch(t.Context(), next), c.OwnerID))
	require.ErrorIs(t, s.checkConsent(WithPurchaseEpoch(t.Context(), ""), c.OwnerID), auth.ErrRestoreSession)
}

func TestPurchaseEpochSQLConsentChecksEpochAndHoldInItsTransaction(t *testing.T) {
	db, _, c, _, _, r, _, cfg := runtimeFixture(t)
	seedOpenSalesFixture(t, db)
	var epoch string
	require.NoError(t, db.QueryRow(`SELECT restore_epoch FROM security_recovery_state`).Scan(&epoch))
	ctx := promoOwner(c.OwnerID)
	owner := uuid.MustParse(c.OwnerID)
	require.ErrorIs(t, r.AcceptForEpoch(ctx, owner, cfg.LegalVersion, "web", uuid.NewString()), auth.ErrRestoreSession)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_consents WHERE user_id=$1`, owner).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, r.AcceptForEpoch(ctx, owner, cfg.LegalVersion, "web", epoch))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true`)
	require.ErrorIs(t, r.AcceptForEpoch(ctx, owner, cfg.LegalVersion, "web", epoch), auth.ErrRestoreSession)
	next := uuid.NewString()
	exec(t, db, `UPDATE security_recovery_state SET restore_epoch=$1,recovery_hold=false`, next)
	require.ErrorIs(t, r.AcceptForEpoch(ctx, owner, cfg.LegalVersion, "web", epoch), auth.ErrRestoreSession)
	require.NoError(t, r.AcceptForEpoch(ctx, owner, cfg.LegalVersion, "web", next))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM benefit_consents WHERE user_id=$1`, owner).Scan(&count))
	require.Equal(t, 1, count)
}
