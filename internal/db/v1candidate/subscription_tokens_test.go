package v1candidate

import (
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/domain/actor"
	"strings"
	"sync"
	"testing"
)

func TestSubscriptionTokensSQLStableConcurrentOwnerAndRestrictiveState(t *testing.T) {
	f := newQueueFixture(t, false)
	s, err := NewSubscriptionTokens(f.a)
	require.NoError(t, err)
	owner := uuid.MustParse(f.c.OwnerID)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	var wg sync.WaitGroup
	tokens := make(chan string, 8)
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			v, e := s.EnsureSubscriptionToken(ctx, owner, fmt.Sprintf("%064x", i+1))
			tokens <- v
			errs <- e
		})
	}
	wg.Wait()
	close(tokens)
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	var stable string
	for v := range tokens {
		if stable == "" {
			stable = v
		}
		require.Equal(t, stable, v)
	}
	restarted, err := NewSubscriptionTokens(f.a)
	require.NoError(t, err)
	id, e := restarted.SubscriptionOwner(t.Context(), stable)
	require.NoError(t, e)
	require.Equal(t, owner, id)
	v, e := restarted.EnsureSubscriptionToken(ctx, owner, strings.Repeat("f", 64))
	require.NoError(t, e)
	require.Equal(t, stable, v)
	_, err = s.EnsureSubscriptionToken(t.Context(), owner, strings.Repeat("a", 64))
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = s.EnsureSubscriptionToken(ctx, uuid.New(), strings.Repeat("a", 64))
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = s.EnsureSubscriptionToken(ctx, owner, "not-a-token")
	require.Error(t, err)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=true`)
	_, err = s.EnsureSubscriptionToken(ctx, owner, strings.Repeat("b", 64))
	require.ErrorIs(t, err, ErrActivationProof)
	_, err = s.SubscriptionOwner(t.Context(), stable)
	require.True(t, errors.Is(err, sql.ErrNoRows))
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=false`)
	exec(t, f.a.db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, owner)
	_, err = s.SubscriptionOwner(t.Context(), stable)
	require.ErrorIs(t, err, sql.ErrNoRows)
	_, err = s.EnsureSubscriptionToken(ctx, owner, strings.Repeat("b", 64))
	require.ErrorIs(t, err, ErrActivationProof)
	var count int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM combined_subscriptions`).Scan(&count))
	require.Equal(t, 1, count)
}

func TestSubscriptionTokenRotationRevokesPriorBearerUnderCurrentEpoch(t *testing.T) {
	f := newQueueFixture(t, false)
	s, err := NewSubscriptionTokens(f.a)
	require.NoError(t, err)
	owner := uuid.MustParse(f.c.OwnerID)
	ctx := actor.WithContext(t.Context(), actor.Principal{Kind: actor.User, Channel: actor.HTTP, ID: owner.String()})
	old, err := s.EnsureSubscriptionToken(ctx, owner, strings.Repeat("a", 64))
	require.NoError(t, err)
	var epoch string
	require.NoError(t, f.a.db.QueryRow(`SELECT restore_epoch FROM security_recovery_state WHERE singleton`).Scan(&epoch))
	rotated, err := s.RotateSubscriptionToken(ctx, owner, strings.Repeat("b", 64), epoch)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("b", 64), rotated)
	_, err = s.SubscriptionOwner(t.Context(), old)
	require.ErrorIs(t, err, sql.ErrNoRows, "old URL must stop resolving immediately")
	newOwner, err := s.SubscriptionOwner(t.Context(), rotated)
	require.NoError(t, err)
	require.Equal(t, owner, newOwner)
	_, err = s.RotateSubscriptionToken(t.Context(), owner, strings.Repeat("c", 64), epoch)
	require.ErrorIs(t, err, actor.ErrForbidden)
	_, err = s.RotateSubscriptionToken(ctx, owner, strings.Repeat("c", 64), uuid.NewString())
	require.ErrorIs(t, err, auth.ErrRestoreSession)
	exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=true`)
	_, err = s.RotateSubscriptionToken(ctx, owner, strings.Repeat("d", 64), epoch)
	require.ErrorIs(t, err, auth.ErrRestoreSession)
}

func previousSubscriptionDB(t *testing.T) *sql.DB {
	t.Helper()
	db := staffUpgradeDB(t, true)
	for _, q := range []string{staffSecuritySQL, supportSQL, supportTeamSQL, supportTemplatesSQL, supportFilesSQL} {
		exec(t, db, q)
	}
	h, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, preSubscriptionFingerprint(), h)
	exec(t, db, `INSERT INTO security_recovery_state VALUES(true,$1,true,NULL,7)`, uuid.NewString())
	return db
}

func TestSubscriptionUpgradeSQLConcurrentHeldPreservesOwnerMFAAndACL(t *testing.T) {
	db := previousSubscriptionDB(t)
	exec(t, db, `INSERT INTO admin_users(login,password_hash,role) VALUES('fixture-owner','fixture-hash','admin');INSERT INTO admin_mfa(admin_id,secret,enabled) SELECT id,'fixture-encrypted-secret',true FROM admin_users`)
	before := func() string {
		var v string
		require.NoError(t, db.QueryRow(`SELECT jsonb_build_array((SELECT row_to_json(s) FROM security_recovery_state s),(SELECT row_to_json(a) FROM admin_users a),(SELECT row_to_json(m) FROM admin_mfa m))::text`).Scan(&v))
		return v
	}()
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	reader, writer := "sub_read_"+suffix, "sub_write_"+suffix
	exec(t, db, `CREATE ROLE `+reader+` NOLOGIN; CREATE ROLE `+writer+` NOLOGIN;GRANT SELECT ON users TO `+reader+`;GRANT SELECT,INSERT,UPDATE ON users TO `+writer)
	t.Cleanup(func() { exec(t, db, `DROP OWNED BY `+reader+`,`+writer+`;DROP ROLE `+reader+`,`+writer) })
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() { errs <- UpgradeSubscriptionTokens(t.Context(), db) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var after string
	require.NoError(t, db.QueryRow(`SELECT jsonb_build_array((SELECT row_to_json(s) FROM security_recovery_state s),(SELECT row_to_json(a) FROM admin_users a),(SELECT row_to_json(m) FROM admin_mfa m))::text`).Scan(&after))
	require.Equal(t, before, after)
	var read, write, readerWrite bool
	require.NoError(t, db.QueryRow(`SELECT has_table_privilege($1,'combined_subscriptions','SELECT'),has_table_privilege($2,'combined_subscriptions','INSERT'),has_table_privilege($1,'combined_subscriptions','INSERT')`, reader, writer).Scan(&read, &write, &readerWrite))
	require.True(t, read)
	require.True(t, write)
	require.False(t, readerWrite)
	require.NoError(t, UpgradeSubscriptionTokens(t.Context(), db))
}

func TestSubscriptionUpgradeSQLRejectsUnheldUnknownAndDrift(t *testing.T) {
	for _, condition := range []string{"unheld", "unknown", "drift"} {
		t.Run(condition, func(t *testing.T) {
			db := previousSubscriptionDB(t)
			switch condition {
			case "unheld":
				exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false`)
			case "unknown":
				exec(t, db, `UPDATE schema_fingerprint SET source_hash=repeat('f',64)`)
			case "drift":
				exec(t, db, `ALTER TABLE users ADD COLUMN unapproved integer`)
			}
			require.Error(t, UpgradeSubscriptionTokens(t.Context(), db))
			var exists bool
			require.NoError(t, db.QueryRow(`SELECT to_regclass('public.combined_subscriptions') IS NOT NULL`).Scan(&exists))
			require.False(t, exists)
		})
	}
}
