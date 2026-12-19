package v1candidate

import (
	"context"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestVPNFeedSQLHWIDUsesOneAccountRegistryForBothIdentities(t *testing.T) {
	f, request, _ := accessFixture(t)
	drainQuotaFixture(t, &f)
	first, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	require.NoError(t, err)
	require.Len(t, first.Identities, 2)
	_, err = f.q.FeedSnapshotForHWID(t.Context(), f.owner, strings.Repeat("b", 64))
	require.ErrorIs(t, err, ErrDeviceRegistry, "a valid unknown hash cannot use another identity's free panel limit")
	other := request
	other.HWIDHash = strings.Repeat("b", 64)
	other.IdentityID = f.bypass
	_, err = f.s.a.devices.Admit(t.Context(), other)
	require.NoError(t, err)
	_, err = f.q.FeedSnapshotForHWID(t.Context(), f.owner, other.HWIDHash)
	require.ErrorIs(t, err, ErrActivationProof, "registration does not bypass pending native proof")
	drainQuotaFixture(t, &f)
	one, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	require.NoError(t, err)
	two, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, other.HWIDHash)
	require.NoError(t, err)
	require.Equal(t, one.Identities, two.Identities)
	require.NotEqual(t, one.Revision, two.Revision, "serving revision binds the actual HWID request")
	var count int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1 AND state='registered'`, f.owner).Scan(&count))
	require.Equal(t, 2, count, "both serving identities consult one registry without enrolling on GET")
}

func TestVPNFeedSQLHWIDRevocationSlotBanHoldAndExpiryCloseIssuance(t *testing.T) {
	for _, change := range []string{"revocation", "slot", "ban", "hold", "expiry"} {
		t.Run(change, func(t *testing.T) {
			f, request, entry := accessFixture(t)
			drainQuotaFixture(t, &f)
			_, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
			require.NoError(t, err)
			switch change {
			case "revocation":
				_, err = f.s.a.devices.Unbind(t.Context(), DeviceUnbindCommand{ID: id(9901), OwnerID: f.owner, DeviceID: entry.ID, ExpectedRevision: entry.Revision})
				require.NoError(t, err)
			case "slot":
				exec(t, f.db, `UPDATE registered_devices SET slot_no=99,revision=revision+1 WHERE id=$1`, entry.ID)
			case "ban":
				exec(t, f.db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.owner)
			case "hold":
				exec(t, f.db, `UPDATE security_recovery_state SET recovery_hold=TRUE,revision=revision+1 WHERE singleton`)
			case "expiry":
				terms, e := f.s.a.ReadTerms(t.Context(), f.owner)
				require.NoError(t, e)
				*f.now = *terms.Expiry
			}
			_, err = f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
			require.Error(t, err, "no stale subscription snapshot after a restrictive change")
		})
	}
}

func TestVPNFeedHWIDMalformedHashFailsBeforeAnyStorage(t *testing.T) {
	var q *VPNQueue
	for _, hash := range []string{"", strings.Repeat("a", 63), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		_, err := q.FeedSnapshotForHWID(t.Context(), userA, hash)
		require.ErrorIs(t, err, ErrDeviceRegistry)
	}
	_, err := q.FeedSnapshotForHWID(t.Context(), userA, strings.Repeat("a", 64))
	require.ErrorIs(t, err, ErrActivationProof)
}

func TestVPNFeedSQLCanonicalRevisionAndMissingHalfClosed(t *testing.T) {
	f := quotaNativeSetup(t)
	ctx := context.Background()
	first, err := f.q.FeedSnapshot(ctx, f.owner)
	require.NoError(t, err)
	require.Len(t, first.Identities, 2)
	require.Len(t, first.Revision, 64)
	same, err := f.q.FeedSnapshot(ctx, f.owner)
	require.NoError(t, err)
	require.Equal(t, first.Revision, same.Revision)
	// A native/rights revision changes even if aggregate token stays the same.
	exec(t, f.db, `UPDATE users SET telegram_id=123456,revision=revision+1 WHERE id=$1`, f.owner)
	_, err = f.q.FeedSnapshot(ctx, f.owner)
	require.ErrorIs(t, err, ErrActivationProof)
	drainQuotaFixture(t, &f)
	second, err := f.q.FeedSnapshot(ctx, f.owner)
	require.NoError(t, err)
	require.NotEqual(t, first.Revision, second.Revision)
	require.True(t, second.HasTelegram)
	exec(t, f.db, `UPDATE remote_identities SET state='retired' WHERE id=$1`, f.bypass)
	drainQuotaFixture(t, &f)
	_, err = f.q.FeedSnapshot(ctx, f.owner)
	require.ErrorIs(t, err, ErrActivationProof, "no direct-only fallback under combined identity")
	exec(t, f.db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.owner)
	_, err = f.q.FeedSnapshot(ctx, f.owner)
	require.ErrorIs(t, err, ErrActivationProof)
}
