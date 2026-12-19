package v1candidate

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPurchaseReadySQLDirectAcknowledgesWhileOptionalBypassUnknown(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	f.driver.unknown = true
	_, err := f.q.RunOnce(ctx, f.bypass)
	require.ErrorIs(t, err, ErrVPNUnknown)
	f.driver.unknown = false
	applied, err := f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.True(t, applied)
	var status string
	require.NoError(t, f.a.db.QueryRow(`SELECT status FROM orders WHERE id=$1`, f.c.ID).Scan(&status))
	require.Equal(t, "fulfilled", status, "ordinary payment needs direct, not optional bypass")
	ready, err := f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.False(t, ready, "combined readiness must not silently degrade")
	*f.now = f.now.Add(11 * time.Second)
	_, err = f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	ready, err = f.q.CurrentReady(ctx, f.c.OwnerID)
	require.NoError(t, err)
	require.True(t, ready)
}
func TestPurchaseReadySQLMissingDirectAndRetiredDirectStillBlock(t *testing.T) {
	f := newQueueFixture(t, true)
	ctx := context.Background()
	_, err := f.q.RunOnce(ctx, f.bypass)
	require.NoError(t, err)
	var status string
	require.NoError(t, f.a.db.QueryRow(`SELECT status FROM orders WHERE id=$1`, f.c.ID).Scan(&status))
	require.NotEqual(t, "fulfilled", status)
	retired := id(2990)
	exec(t, f.a.db, `INSERT INTO remote_identities(id,user_id,mode,epoch,remote_ref,state) VALUES($1,$2,'ordinary',1,'fixture:retired-direct','retired')`, retired, f.c.OwnerID)
	_, err = f.q.RunOnce(ctx, f.ordinary)
	require.NoError(t, err)
	require.NoError(t, f.a.db.QueryRow(`SELECT status FROM orders WHERE id=$1`, f.c.ID).Scan(&status))
	require.NotEqual(t, "fulfilled", status, "unresolved old direct credential is not optional")
	_, err = f.q.RunOnce(ctx, retired)
	require.NoError(t, err)
	require.NoError(t, f.a.db.QueryRow(`SELECT status FROM orders WHERE id=$1`, f.c.ID).Scan(&status))
	require.Equal(t, "fulfilled", status)
}
