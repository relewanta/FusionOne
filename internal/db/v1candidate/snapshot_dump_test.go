package v1candidate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	osexec "os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// Real database-only dump/restore, not encrypted archive/media/Panel acceptance.
// Every database belongs to the disposable integration fixture; no live volume.
func TestSnapshotDumpSQLAcceptedBanRollbackAndRepeatedFreshEpoch(t *testing.T) {
	f := newQueueFixture(t, true)
	for _, tool := range []string{"pg_dump", "pg_restore"} {
		_, err := osexec.LookPath(tool)
		require.NoError(t, err, "owned runner must provide PostgreSQL tools")
	}
	base, err := url.Parse(os.Getenv("INTEGRATION_DATABASE_URL"))
	require.NoError(t, err)
	var sourceName string
	require.NoError(t, f.a.db.QueryRow(`SELECT current_database()`).Scan(&sourceName))
	sourceURL := *base
	sourceURL.Path = "/" + sourceName
	tool := func(name string, input []byte, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		command := osexec.CommandContext(ctx, name, args...)
		command.Stdin = bytes.NewReader(input)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		require.NoError(t, command.Run(), "%s", stderr.String())
		return stdout.Bytes()
	}
	state := func(db *sql.DB) string {
		t.Helper()
		var value string
		require.NoError(t, db.QueryRow(`SELECT jsonb_build_object('money',(SELECT jsonb_agg(to_jsonb(f) ORDER BY id) FROM financial_events f),'rights',(SELECT jsonb_agg(to_jsonb(p) ORDER BY id) FROM access_periods p))::text`).Scan(&value))
		return value
	}
	before := state(f.a.db)
	skew := time.Second
	reader, err := NewRestoreSessionReader(f.a.db, &skew)
	require.NoError(t, err)
	original, err := reader.ReadSessionPolicy(t.Context())
	require.NoError(t, err)
	secret := strings.Repeat("snapshot-test-only-", 3)
	oldToken, err := original.IssueUser(secret, uuid.MustParse(f.c.OwnerID), "", *f.now, time.Hour)
	require.NoError(t, err)
	dump := tool("pg_dump", nil, "--format=custom", "--dbname="+sourceURL.String())
	require.NotEmpty(t, dump)
	hash := fmt.Sprintf("%x", sha256.Sum256(dump))
	// This restriction is deliberately later than the selected snapshot.
	exec(t, f.a.db, `UPDATE users SET access_state='banned',disabled_reason='fixture_post_snapshot_ban' WHERE id=$1`, f.c.OwnerID)
	previousEpoch, previousToken := original.Epoch, oldToken
	for i := 0; i < 2; i++ {
		name := "snapshot_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		exec(t, f.a.db, `CREATE DATABASE `+name)
		targetURL := *base
		targetURL.Path = "/" + name
		target, e := sql.Open("postgres", targetURL.String())
		require.NoError(t, e)
		t.Cleanup(func() {
			require.NoError(t, target.Close())
			exec(t, f.a.db, `DROP DATABASE `+name)
		})
		tool("pg_restore", dump, "--exit-on-error", "--single-transaction", "--dbname="+targetURL.String())
		require.NoError(t, Verify(t.Context(), target, Fingerprint()))
		var restored, source string
		require.NoError(t, target.QueryRow(`SELECT access_state FROM users WHERE id=$1`, f.c.OwnerID).Scan(&restored))
		require.NoError(t, f.a.db.QueryRow(`SELECT access_state FROM users WHERE id=$1`, f.c.OwnerID).Scan(&source))
		require.Equal(t, "banned", source)
		require.Equal(t, "enabled", restored, "post-snapshot ban loss is accepted, not protected recovery")
		require.Equal(t, before, state(target), "snapshot money/rights must be restored exactly")
		*f.now = f.now.Add(time.Minute)
		sales, e := NewSalesStore(target, func() time.Time { return *f.now }, nil)
		require.NoError(t, e)
		epoch, e := sales.BeginRestore(t.Context())
		require.NoError(t, e)
		require.NotEqual(t, previousEpoch, epoch)
		var revision int64
		require.NoError(t, target.QueryRow(`SELECT revision FROM security_recovery_state`).Scan(&revision))
		require.NoError(t, sales.CompleteSnapshotRestore(t.Context(), epoch, revision, hash))
		currentReader, e := NewRestoreSessionReader(target, &skew)
		require.NoError(t, e)
		current, e := currentReader.ReadSessionPolicy(t.Context())
		require.NoError(t, e)
		_, e = current.ValidateUser(oldToken, secret, *f.now)
		require.Error(t, e)
		_, e = current.ValidateUser(previousToken, secret, *f.now)
		require.Error(t, e)
		fresh, e := current.IssueUser(secret, uuid.MustParse(f.c.OwnerID), "", *f.now, time.Hour)
		require.NoError(t, e)
		_, e = current.ValidateUser(fresh, secret, *f.now)
		require.NoError(t, e)
		require.Equal(t, before, state(target), "completion must preserve the copied financial state")
		var nonpaused int
		require.NoError(t, target.QueryRow(`SELECT count(*) FROM sales_policy WHERE mode<>'paused'`).Scan(&nonpaused))
		require.Zero(t, nonpaused)
		previousEpoch, previousToken = epoch, fresh
	}
}
