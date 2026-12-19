package v1candidate

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"sync"
	"testing"
	"time"
)

func initialFixture(t *testing.T) (queueFixture, *RestoreSessionReader) {
	t.Helper()
	db, d, c, now, _ := periodFixture(t)
	c.Devices = 4
	_, err := d.CreateOrdinary(t.Context(), c)
	require.NoError(t, err)
	*now = now.Add(3 * time.Second)
	paidPeriodSource(t, db, d, c, *now, 3001)
	a, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return *now }, periodFixtureAuthority{}, nil)
	require.NoError(t, err)
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	driver := &queueFixtureDriver{now: now}
	q, err := NewVPNQueue(t.Context(), a, VPNQueuePolicy{Lease: 10 * time.Second, RetryDelay: time.Second}, driver)
	require.NoError(t, err)
	f := queueFixture{a: a, q: q, driver: driver, c: c, now: now, epoch: uuid.NewString()}
	exec(t, db, `INSERT INTO security_recovery_state VALUES(true,$1,false,$2,1)`, f.epoch, *now)
	_, err = a.AllocatePaid(t.Context(), c.ID, c.OwnerID)
	require.NoError(t, err)
	skew := time.Duration(0)
	reader, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	return f, reader
}
func initialWorkerContext(ctx context.Context) context.Context {
	return actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: InitialProvisionWorker})
}

func TestInitialProvisionSQLConcurrentPublishesOneDisabledPairWithoutRights(t *testing.T) {
	f, r := initialFixture(t)
	p := &provisionFixture{}
	p.before = func(scope CredentialProvisionScope) {
		tx, err := f.a.db.BeginTx(t.Context(), nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = tx.Exec(`SET LOCAL lock_timeout='500ms'`)
		require.NoError(t, err)
		var rev int64
		require.NoError(t, tx.QueryRow(`SELECT revision FROM users WHERE id=$1 FOR UPDATE`, scope.OwnerID).Scan(&rev))
	}
	w, err := NewInitialProvisioner(f.q, p, r)
	require.NoError(t, err)
	var before string
	require.NoError(t, f.a.db.QueryRow(`SELECT jsonb_build_array((SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events))::text`).Scan(&before))
	ctx := initialWorkerContext(t.Context())
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() { errs <- w.Run(ctx) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var identities, projections, planned, published int
	require.NoError(t, f.a.db.QueryRow(`SELECT (SELECT count(*) FROM remote_identities),(SELECT count(*) FROM vpn_projection),(SELECT count(*) FROM admin_audit WHERE action='credential_initial_planned'),(SELECT count(*) FROM admin_audit WHERE action='credential_initial_published')`).Scan(&identities, &projections, &planned, &published))
	require.Equal(t, 2, identities)
	require.Equal(t, 2, projections)
	require.Equal(t, 1, planned)
	require.Equal(t, 1, published)
	var after string
	require.NoError(t, f.a.db.QueryRow(`SELECT jsonb_build_array((SELECT count(*) FROM access_periods),(SELECT count(*) FROM financial_events))::text`).Scan(&after))
	require.Equal(t, before, after)
	require.NoError(t, w.Run(ctx))
	p.mu.Lock()
	require.Len(t, p.seen, 2)
	p.mu.Unlock()
}

func TestInitialProvisionSQLLostReplyRestartResolvesSamePlan(t *testing.T) {
	f, r := initialFixture(t)
	p := &provisionFixture{failMode: "bypass"}
	w, err := NewInitialProvisioner(f.q, p, r)
	require.NoError(t, err)
	ctx := initialWorkerContext(t.Context())
	require.ErrorIs(t, w.Run(ctx), ErrVPNUnknown)
	var n int
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM remote_identities`).Scan(&n))
	require.Zero(t, n, "no half pair published")
	p.mu.Lock()
	require.Len(t, p.seen, 2)
	p.failMode = ""
	p.mu.Unlock()
	*f.now = f.now.Add(time.Minute)
	restarted, err := NewInitialProvisioner(f.q, p, r)
	require.NoError(t, err)
	require.NoError(t, restarted.Run(ctx))
	p.mu.Lock()
	require.Len(t, p.seen, 2, "stable unique scopes survive restart")
	p.mu.Unlock()
	require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM remote_identities`).Scan(&n))
	require.Equal(t, 2, n)
}

func TestInitialProvisionSQLRestrictiveSourcesAndLateBanStayClosed(t *testing.T) {
	for _, mode := range []string{"hold", "expired", "existing_unknown", "ban_during_io"} {
		t.Run(mode, func(t *testing.T) {
			f, r := initialFixture(t)
			p := &provisionFixture{}
			switch mode {
			case "hold":
				exec(t, f.a.db, `UPDATE security_recovery_state SET recovery_hold=true`)
			case "expired":
				terms, e := f.a.ReadTerms(t.Context(), f.c.OwnerID)
				require.NoError(t, e)
				*f.now = terms.Current.Period.End
			case "existing_unknown":
				exec(t, f.a.db, `INSERT INTO remote_identities VALUES($1,$2,'ordinary',1,'fixture-unknown','unknown')`, uuid.NewString(), f.c.OwnerID)
			case "ban_during_io":
				var once sync.Once
				p.before = func(CredentialProvisionScope) {
					once.Do(func() {
						exec(t, f.a.db, `UPDATE users SET access_state='banned',disabled_reason='fixture',revision=revision+1 WHERE id=$1`, f.c.OwnerID)
					})
				}
			}
			w, e := NewInitialProvisioner(f.q, p, r)
			require.NoError(t, e)
			_ = w.Run(initialWorkerContext(t.Context()))
			var published int
			require.NoError(t, f.a.db.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='credential_initial_published'`).Scan(&published))
			require.Zero(t, published)
			if mode != "ban_during_io" {
				p.mu.Lock()
				require.Empty(t, p.seen)
				p.mu.Unlock()
			}
		})
	}
}
