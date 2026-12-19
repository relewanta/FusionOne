package v1candidate

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	osexec "os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Real owned PostgreSQL + separate process, existing SYNTHETIC native verifiers.
// This proves local recovery invariants, never Panel/Node terminal or DR gates.
func TestVPNFeedHWIDRecoveryChild(t *testing.T) {
	name := os.Getenv("FUSION_FEED_RESTART_DB")
	if name == "" {
		return
	}
	require.Equal(t, catalogDSN, os.Getenv("INTEGRATION_DATABASE_URL"))
	require.Regexp(t, regexp.MustCompile(`^catalog_[a-f0-9]{32}$`), name)
	u, err := url.Parse(catalogDSN)
	require.NoError(t, err)
	u.Path = "/" + name
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	defer db.Close()
	now, err := time.Parse(time.RFC3339Nano, os.Getenv("FUSION_FEED_RESTART_NOW"))
	require.NoError(t, err)
	a, err := NewPeriodAllocator(t.Context(), db, func() time.Time { return now }, periodFixtureAuthority{}, nil)
	require.NoError(t, err)
	quota, err := NewQuotaStore(t.Context(), a)
	require.NoError(t, err)
	quota.SetCounterAuthority(quotaFixtureAuthority{})
	require.NoError(t, quota.SetNativeSquads([]uuid.UUID{uuid.MustParse(id(90))}))
	_, err = NewDeviceAdmissionStore(a, deviceFixtureAuthority{})
	require.NoError(t, err)
	driver := &queueFixtureDriver{now: &now}
	q, err := NewVPNQueue(t.Context(), a, VPNQueuePolicy{Lease: 10 * time.Second, RetryDelay: time.Second}, driver)
	require.NoError(t, err)
	view, err := q.FeedSnapshotForHWID(t.Context(), os.Getenv("FUSION_FEED_RESTART_OWNER"), strings.Repeat("a", 64))
	switch os.Getenv("FUSION_FEED_RESTART_EXPECT") {
	case "allowed":
		require.NoError(t, err)
		require.Len(t, view.Identities, 2)
		require.Equal(t, os.Getenv("FUSION_FEED_RESTART_REVISION"), view.Revision)
	case "denied":
		require.Error(t, err)
		require.True(t, errors.Is(err, ErrDeviceRegistry) || errors.Is(err, ErrActivationProof), "denial must come from a real fence, not broken fixture connectivity")
		require.Empty(t, view.Identities)
	default:
		t.Fatal("explicit isolated restart expectation required")
	}
	require.Zero(t, driver.writes, "reconstruction cannot invent a new native write or ACK")
}

func TestVPNFeedHWIDRecoverySeparateProcessKeepsRegistryAndRevocation(t *testing.T) {
	f, request, entry := accessFixture(t)
	drainQuotaFixture(t, &f)
	before, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	require.NoError(t, err)
	var name string
	require.NoError(t, f.db.QueryRow(`SELECT current_database()`).Scan(&name))
	require.NoError(t, f.db.Close())
	child := func(expected string) {
		cmd := osexec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestVPNFeedHWIDRecoveryChild$", "-test.v", "-test.timeout=45s")
		cmd.Env = append(os.Environ(), "FUSION_FEED_RESTART_DB="+name, "FUSION_FEED_RESTART_NOW="+f.now.Format(time.RFC3339Nano),
			"FUSION_FEED_RESTART_OWNER="+f.owner, "FUSION_FEED_RESTART_EXPECT="+expected, "FUSION_FEED_RESTART_REVISION="+before.Revision)
		output, e := cmd.CombinedOutput()
		require.NoError(t, e, "separate process: %s", output)
	}
	child("allowed")
	u, err := url.Parse(catalogDSN)
	require.NoError(t, err)
	u.Path = "/" + name
	control, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	defer control.Close()
	exec(t, control, `UPDATE registered_devices SET state='revoked',revision=revision+1 WHERE id=$1`, entry.ID)
	child("denied")
	var count int
	require.NoError(t, control.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1`, f.owner).Scan(&count))
	require.Equal(t, 1, count, "neither restart nor denied read creates a replacement slot")
}

func TestVPNFeedHWIDRecoveryConnectionLossAndRepeatedAdmission(t *testing.T) {
	f, request, _ := accessFixture(t)
	drainQuotaFixture(t, &f)
	f.db.SetMaxOpenConns(1)
	f.db.SetMaxIdleConns(1)
	before, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	require.NoError(t, err)
	writes := f.driver.writes
	var victim int
	var name string
	require.NoError(t, f.db.QueryRow(`SELECT pg_backend_pid(),current_database()`).Scan(&victim, &name))
	admin, err := sql.Open("postgres", catalogDSN)
	require.NoError(t, err)
	defer admin.Close()
	var owned bool
	require.NoError(t, admin.QueryRow(`SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND datname=$2)`, victim, name).Scan(&owned))
	require.True(t, owned)
	var killed bool
	require.NoError(t, admin.QueryRow(`SELECT pg_terminate_backend($1)`, victim).Scan(&killed))
	require.True(t, killed)
	view, err := f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	if err != nil {
		require.Empty(t, view.Identities)
	} else {
		require.Equal(t, before.Revision, view.Revision)
	}
	view, err = f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	require.NoError(t, err)
	require.Equal(t, before.Revision, view.Revision)
	var replacement int
	require.NoError(t, f.db.QueryRow(`SELECT pg_backend_pid()`).Scan(&replacement))
	require.NotEqual(t, victim, replacement)
	var wg sync.WaitGroup
	results := make(chan error, 6)
	for i := 0; i < 6; i++ {
		r := request
		if i%2 == 1 {
			r.IdentityID = f.bypass
		}
		wg.Add(1)
		go func(r DeviceAdmissionRequest) {
			defer wg.Done()
			_, e := f.s.a.devices.Admit(t.Context(), r)
			results <- e
		}(r)
	}
	wg.Wait()
	close(results)
	for e := range results {
		require.NoError(t, e)
	}
	view, err = f.q.FeedSnapshotForHWID(t.Context(), f.owner, request.HWIDHash)
	require.NoError(t, err)
	require.Equal(t, before.Revision, view.Revision)
	var count int
	require.NoError(t, f.db.QueryRow(`SELECT count(*) FROM registered_devices WHERE user_id=$1`, f.owner).Scan(&count))
	require.Equal(t, 1, count)
	require.Equal(t, writes, f.driver.writes, "transport reconnect/replayed registration must not dispatch another native write")
}
