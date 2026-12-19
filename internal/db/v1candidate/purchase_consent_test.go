package v1candidate

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPurchaseConsentSQLQuoteClaimAndFinalAdmissionRecheck(t *testing.T) {
	db, _, base, c, now := draftFixture(t)
	seedOpenSalesFixture(t, db)
	s, err := NewConsentedDraftStore(t.Context(), db, base.policy, func() time.Time { return *now })
	require.NoError(t, err)
	_, err = s.CreateOrdinary(t.Context(), c)
	require.ErrorIs(t, err, ErrLegalRevision)
	arc, err := NewLegalArchive(t.Context(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	b := legalFixtureBundle()
	owner := salesOwner(*now)
	pub, err := arc.Publish(owner, LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_legal"}, b)
	require.NoError(t, err)
	_, err = s.CreateOrdinary(t.Context(), c)
	require.ErrorIs(t, err, ErrConsentRequired)
	_, err = s.CreateBypass(t.Context(), BypassDraftCommand{ID: uuid.NewString(), OwnerID: c.OwnerID, PackageID: uuid.NewString(), SelectionHash: strings.Repeat("a", 64), Channel: "web"})
	require.ErrorIs(t, err, ErrConsentRequired)
	_, err = s.CreateAddon(t.Context(), AddonDraftCommand{ID: uuid.NewString(), OwnerID: c.OwnerID, PeriodID: uuid.NewString(), Channel: "web", Quantity: 1, ExpectedPeriodRevision: 1, ExpectedAnchorVersion: 1, ExpectedBaseLimit: 3})
	require.ErrorIs(t, err, ErrConsentRequired)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	draft, err := s.CreateOrdinary(t.Context(), c)
	require.NoError(t, err)
	j, err := NewAttemptJournal(s)
	require.NoError(t, err)
	attempt := AttemptCommand{ID: uuid.NewString(), OrderID: c.ID, OwnerID: c.OwnerID, Provider: "platega", Merchant: "fixture", SnapshotHash: draft.Quote.Hash()}
	b.Terms += " revision two"
	pub, err = arc.Publish(owner, LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_revision", ExpectedRevision: 1}, b)
	require.NoError(t, err)
	_, err = j.Claim(t.Context(), attempt)
	require.ErrorIs(t, err, ErrConsentRequired)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM payment_attempts WHERE order_id=$1`, c.ID).Scan(&count))
	require.Zero(t, count)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	_, err = j.Claim(t.Context(), attempt)
	require.NoError(t, err)
	b.Terms += " revision three"
	pub, err = arc.Publish(owner, LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_revision", ExpectedRevision: 2}, b)
	require.NoError(t, err)
	require.ErrorIs(t, j.admitCreate(t.Context(), attempt), ErrConsentRequired)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	require.NoError(t, j.admitCreate(t.Context(), attempt))
	var admitted string
	require.NoError(t, db.QueryRow(`SELECT safe_diff->>'legal_version' FROM admin_audit WHERE action='sales_create_admitted' AND safe_diff->>'AttemptID'=$1`, attempt.ID).Scan(&admitted))
	require.Equal(t, pub.Version, admitted)
}

func TestPurchaseConsentSQLPublicationCannotOvertakeAdmittedTransaction(t *testing.T) {
	db, _, base, c, now := draftFixture(t)
	s, err := NewConsentedDraftStore(t.Context(), db, base.policy, func() time.Time { return *now })
	require.NoError(t, err)
	arc, err := NewLegalArchive(t.Context(), db, func() time.Time { return *now }, &legalFixtureAuthority{})
	require.NoError(t, err)
	b := legalFixtureBundle()
	owner := salesOwner(*now)
	pub, err := arc.Publish(owner, LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_legal"}, b)
	require.NoError(t, err)
	exec(t, db, `INSERT INTO benefit_consents VALUES($1,$2,'web',$3)`, c.OwnerID, pub.Version, *now)
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer tx.Rollback()
	require.NoError(t, inboundSaleLock(t.Context(), tx))
	_, err = s.consentVersion(t.Context(), tx, c.OwnerID)
	require.NoError(t, err)
	var wg sync.WaitGroup
	result := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		b.Terms += " new edition"
		_, e := arc.Publish(owner, LegalPublishCommand{ID: uuid.NewString(), Reason: "fixture_revision", ExpectedRevision: 1}, b)
		result <- e
	}()
	select {
	case e := <-result:
		t.Fatalf("publication passed an active admission fence: %v", e)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, tx.Rollback())
	wg.Wait()
	require.NoError(t, <-result)
	require.ErrorIs(t, s.checkConsent(t.Context(), c.OwnerID), ErrConsentRequired)
}
