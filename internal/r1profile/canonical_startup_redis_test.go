package r1profile

import (
	"context"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/state"
)

func TestCanonicalStartupSQLRedisDownPreservesPGDueWorkAndClosesLogin(t *testing.T) {
	// Reserve then close our own endpoint; never target an unrelated service.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	down := state.New(address)
	t.Cleanup(func() { require.NoError(t, down.Client().Close()) })
	f := newCanonicalAuthFixtureConfig(t, func(c *CanonicalAuthConfig) { c.State = down; c.SnapshotRestore = true })
	_, err = f.f.DB.Exec(`UPDATE security_recovery_state SET recovery_hold=false,restore_completed_at=clock_timestamp()-interval '1 second'`)
	require.NoError(t, err)
	allocator, err := v1candidate.NewPeriodAllocator(t.Context(), f.f.DB, func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }, nil, nil)
	require.NoError(t, err)
	_, err = allocator.ReadTerms(t.Context(), f.f.Owner)
	require.NoError(t, err)
	// A stale due cache must be repaired from PG source periods with no browser,
	// even though the separate authentication service cannot reach Redis.
	_, err = f.f.DB.Exec(`UPDATE account_entitlement_projection SET next_transition_at=clock_timestamp()-interval '10 seconds' WHERE user_id=$1`, f.f.Owner)
	require.NoError(t, err)
	call, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.NoError(t, f.startup.scheduler.RunR1Once(call))
	var future bool
	require.NoError(t, f.f.DB.QueryRow(`SELECT next_transition_at>clock_timestamp() FROM account_entitlement_projection WHERE user_id=$1`, f.f.Owner).Scan(&future))
	require.True(t, future)
	var periods int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM access_periods WHERE user_id=$1`, f.f.Owner).Scan(&periods))
	require.Equal(t, 1, periods)
	readiness := f.startup.checkReadiness(t.Context())
	require.False(t, readiness.Ready)
	require.False(t, readiness.Checks["redis"])
	require.True(t, readiness.Checks["database"])
	hash, err := bcrypt.GenerateFromPassword([]byte("fixture-owned-redis-password"), bcrypt.MinCost)
	require.NoError(t, err)
	_, err = f.f.DB.Exec(`INSERT INTO admin_users(login,password_hash,role) VALUES('redis-down-owner',$1,'admin')`, string(hash))
	require.NoError(t, err)
	r := httptest.NewRequest("POST", "https://admin.example.test/api/admin/login", strings.NewReader(`{"login":"redis-down-owner","password":"fixture-owned-redis-password"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://admin.example.test")
	w := httptest.NewRecorder()
	f.startup.handler().ServeHTTP(w, r)
	require.Contains(t, []int{429, 503}, w.Code, "Redis loss cannot bypass rate-limited login")
	require.Empty(t, w.Result().Cookies(), "no login/setup session may be minted with unavailable rate storage")
}
