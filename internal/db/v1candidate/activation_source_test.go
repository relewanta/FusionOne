package v1candidate

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestActivationSourceSQLVerifiedMethodsOnceUnknownAndPrivacy(t *testing.T) {
	db, d, _, now, a := periodFixture(t)
	ids, err := NewIdentities(t.Context(), db)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ids.EnsureEmail(t.Context(), "source-only@example.test")
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	_, err = ids.EnsureTelegram(t.Context(), 7345678)
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM users WHERE signup_source IS NOT NULL`).Scan(&count))
	require.Equal(t, 2, count)
	// Retrying a historical login does not manufacture historical attribution.
	exec(t, db, `UPDATE users SET verified_email='historical@example.test' WHERE id=$1`, userA)
	_, err = ids.EnsureEmail(t.Context(), "historical@example.test")
	require.NoError(t, err)
	var historical *string
	require.NoError(t, db.QueryRow(`SELECT signup_source FROM users WHERE id=$1`, userA).Scan(&historical))
	require.Nil(t, historical)
	reject(t, db, `UPDATE users SET signup_source='email_otp' WHERE id=$1`, userA)
	reject(t, db, `UPDATE users SET signup_source='telegram_assertion' WHERE verified_email='source-only@example.test'`)
	reject(t, db, `INSERT INTO users(id,access_state,revision,signup_source) VALUES($1,'enabled',1,'https://raw-referrer.invalid/private')`, id(69801))
	exec(t, db, `UPDATE users SET created_at=$1`, *now)
	ops, owner, _ := financeFixture(t, db, d, a, now)
	view, err := ops.Activation(owner, *now, now.Add(time.Microsecond))
	require.NoError(t, err)
	got := map[string]string{}
	for _, row := range view.SignupSources {
		got[row.Source] = row.Accounts
	}
	require.Equal(t, "1", got["email_otp"])
	require.Equal(t, "1", got["telegram_assertion"])
	require.Equal(t, "2", got["unknown"])
	before, err := ops.Activation(owner, now.Add(-time.Second), *now)
	require.NoError(t, err)
	for _, row := range before.SignupSources {
		require.Equal(t, "0", row.Accounts)
	}
	require.Equal(t, "UNAVAILABLE", view.SourceAttribution)
	require.Nil(t, view.WorkingTunnelAccounts)
}

func TestIdentitiesSQLVerifiedEmailLinkIsOwnerScopedAndNeverMerges(t *testing.T) {
	db, _, _, _, _ := periodFixture(t)
	ids, err := NewIdentities(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE users SET verified_email=NULL WHERE id=$1`, userA)
	exec(t, db, `UPDATE users SET verified_email='other@example.test' WHERE id=$1`, userB)
	require.NoError(t, ids.LinkVerifiedEmail(t.Context(), uuid.MustParse(userA), " New@Example.Test "))
	var email string
	var revision int64
	require.NoError(t, db.QueryRow(`SELECT verified_email,revision FROM users WHERE id=$1`, userA).Scan(&email, &revision))
	require.Equal(t, "new@example.test", email)
	require.EqualValues(t, 2, revision)
	require.NoError(t, ids.LinkVerifiedEmail(t.Context(), uuid.MustParse(userA), "new@example.test"), "same verified link is idempotent")
	require.ErrorIs(t, ids.LinkVerifiedEmail(t.Context(), uuid.MustParse(userA), "other@example.test"), ErrIdentityConflict)
	require.ErrorIs(t, ids.LinkVerifiedEmail(t.Context(), uuid.MustParse(userB), "third@example.test"), ErrIdentityConflict)
	var owner string
	require.NoError(t, db.QueryRow(`SELECT id FROM users WHERE verified_email='other@example.test'`).Scan(&owner))
	require.Equal(t, userB, owner, "conflict does not merge identities")
}

func TestActivationSourceUpgradeSQLHeldConcurrentAndNoBackfill(t *testing.T) {
	db := previousRefundTimingDB(t)
	exec(t, db, refundTimingSQL)
	exec(t, db, callbackStatusesSQL)
	exec(t, db, financeSettingsSQL)
	exec(t, db, `INSERT INTO users(id,verified_email,access_state,revision) VALUES($1,'historical-source@example.test','enabled',1)`, id(69810))
	hash, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, preActivationSourceFingerprint(), hash)
	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errors <- UpgradeActivationSource(t.Context(), db) }()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var source *string
	require.NoError(t, db.QueryRow(`SELECT signup_source FROM users WHERE id=$1`, id(69810)).Scan(&source))
	require.Nil(t, source)
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false`)
	require.Error(t, UpgradeActivationSource(t.Context(), db))
	exec(t, db, `UPDATE security_recovery_state SET recovery_hold=true;ALTER TABLE users ADD COLUMN unexpected integer`)
	require.Error(t, UpgradeActivationSource(t.Context(), db))
}
