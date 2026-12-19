package logger

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestManagedLogsAgeClassesAccessAndMinimization(t *testing.T) {
	now := time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC)
	dir := privateLogTestDir(t)
	s, err := OpenManagedLogs(dir, func() time.Time { return now })
	require.NoError(t, err)
	defer s.Close()
	a := LogAccess{Admin: true, Read: true, ActorID: "7"}
	log := slog.New(s.Handler(slog.LevelDebug, "synthetic-sensitive-token"))
	for _, class := range []string{"app", "error", "security", "admin_audit"} {
		log.With("log_class", class).Info("safe synthetic-sensitive-token user@example.test 203.0.113.4", "otp", "123456", "initData", "private-value")
		rows, err := s.Read(a, class)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		for _, secret := range []string{"synthetic-sensitive-token", "user@example.test", "203.0.113.4", "123456", "private-value"} {
			require.NotContains(t, string(rows[0]), secret)
		}
	}
	for name, access := range map[string]LogAccess{"anonymous": {}, "user": {Read: true, ActorID: "7"}, "support": {Read: true, ActorID: "8"}, "admin_without_permission": {Admin: true, ActorID: "7"}, "erase_is_not_read": {Admin: true, Erase: true, ActorID: "7"}} {
		t.Run(name, func(t *testing.T) { _, err := s.Read(access, "app"); require.ErrorIs(t, err, ErrLogAccess) })
	}
	start := now
	for _, days := range []int{14, 30, 90, 180} {
		now = start.Add(time.Duration(days) * 24 * time.Hour)
		for class, d := range logDays {
			rows, err := s.Read(a, class)
			require.NoError(t, err)
			if d <= days {
				require.Empty(t, rows)
			} else {
				require.Len(t, rows, 1)
			}
		}
		_, err = s.Prune()
		require.NoError(t, err)
		now = now.Add(time.Minute)
		_, err = s.Prune()
		require.NoError(t, err)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "only ownership marker remains after180days+1minute")
}

func TestManagedLogsConcurrentWriteAndAuditedClassErase(t *testing.T) {
	now := time.Date(2028, 1, 1, 23, 59, 59, 0, time.FixedZone("synthetic", 9*3600))
	dir := privateLogTestDir(t)
	s, err := OpenManagedLogs(dir, func() time.Time { return now })
	require.NoError(t, err)
	defer s.Close()
	log := slog.New(s.Handler(slog.LevelInfo))
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); log.Info("synthetic concurrent entry") }()
	}
	wg.Wait()
	a := LogAccess{Admin: true, Read: true, Erase: true, ActorID: "7"}
	rows, err := s.Read(a, "app")
	require.NoError(t, err)
	require.Len(t, rows, 12)
	for _, raw := range rows {
		require.True(t, json.Valid(raw))
	}
	_, err = s.EarlyErase(LogAccess{Admin: true, Read: true, ActorID: "7"}, "app", "fixture-operation")
	require.ErrorIs(t, err, ErrLogAccess)
	_, err = s.EarlyErase(a, "admin_audit", "fixture-operation")
	require.ErrorIs(t, err, ErrLogPolicy)
	_, err = s.EarlyErase(a, "app/selected-record", "fixture-operation")
	require.ErrorIs(t, err, ErrLogPolicy)
	n, err := s.EarlyErase(a, "app", "fixture-operation")
	require.NoError(t, err)
	require.Equal(t, 1, n)
	rows, err = s.Read(a, "app")
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = s.Read(a, "admin_audit")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Contains(t, string(rows[0]), "early_log_erase_intent")
	// Audit persistence failure closes deletion. Outside data/symlink untouched.
	log.Info("keep when intent cannot persist")
	name := filepath.Join(dir, "admin_audit-"+now.UTC().Format(segmentTime)+".jsonl")
	require.NoError(t, os.Remove(name))
	outside := filepath.Join(privateLogTestDir(t), "protected")
	require.NoError(t, os.WriteFile(outside, []byte("protected"), 0600))
	require.NoError(t, os.Symlink(outside, name))
	_, err = s.EarlyErase(a, "app", "fixture-denied-operation")
	require.Error(t, err)
	raw, err := os.ReadFile(outside)
	require.NoError(t, err)
	require.Equal(t, "protected", string(raw))
	app, err := os.ReadFile(filepath.Join(dir, "app-"+now.UTC().Format(segmentTime)+".jsonl"))
	require.NoError(t, err)
	require.Contains(t, string(app), "keep when intent")
}

func TestManagedLogsOwnershipAndUnsupportedClasses(t *testing.T) {
	dir := privateLogTestDir(t)
	now := func() time.Time { return time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC) }
	require.NoError(t, os.WriteFile(filepath.Join(dir, "unrelated"), []byte("keep"), 0600))
	_, err := OpenManagedLogs(dir, now)
	require.ErrorIs(t, err, ErrLogPolicy)
	other := privateLogTestDir(t)
	s, err := OpenManagedLogs(other, now)
	require.NoError(t, err)
	_, err = OpenManagedLogs(other, now)
	require.ErrorIs(t, err, ErrLogPolicy)
	h := s.Handler(slog.LevelInfo)
	r := slog.NewRecord(now(), slog.LevelInfo, "no financial data here", 0)
	r.Add("log_class", "financial")
	require.ErrorIs(t, h.Handle(context.Background(), r), ErrLogPolicy)
	require.NoError(t, s.Close())
	s, err = OpenManagedLogs(other, now)
	require.NoError(t, err)
	require.NoError(t, s.Close())
	raw, err := os.ReadFile(filepath.Join(dir, "unrelated"))
	require.NoError(t, err)
	require.True(t, strings.Contains(string(raw), "keep"))
}

func privateLogTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0700))
	return dir
}
