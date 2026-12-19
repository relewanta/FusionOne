package v1candidate_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/cron"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/r1profile"
)

type signalHTTPDriver struct{ endpoint string }

func (signalHTTPDriver) Ready(context.Context) error { return nil }
func (d signalHTTPDriver) Write(ctx context.Context, s v1candidate.VPNWriteScope) (v1candidate.VPNCompletion, error) {
	body, _ := json.Marshal(map[string]string{"identity_id": s.IdentityID})
	req, err := http.NewRequestWithContext(ctx, "POST", d.endpoint, bytes.NewReader(body))
	if err != nil {
		return v1candidate.VPNCompletion{}, err
	}
	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if response != nil {
		response.Body.Close()
	}
	if err == nil {
		err = errors.New("fixture_response_unavailable")
	}
	return v1candidate.VPNCompletion{}, err
}
func (signalHTTPDriver) Resolve(context.Context, v1candidate.VPNWriteScope) (v1candidate.VPNCompletion, error) {
	return v1candidate.VPNCompletion{}, errors.New("fixture_resolve_not_expected")
}
func (signalHTTPDriver) VerifyCompletion(v1candidate.VPNWriteScope, v1candidate.VPNCompletion) error {
	return v1candidate.ErrVPNTerminal
}
func TestLifecycleSQLSignalChild(t *testing.T) {
	if os.Getenv("R1_SIGNAL_CHILD") != "1" {
		t.Skip("subprocess helper only")
	}
	base := os.Getenv("INTEGRATION_DATABASE_URL")
	require.Equal(t, "postgres://p014:p014-local-only@postgres:5432/fusion_p014?sslmode=disable&connect_timeout=3", base)
	name := os.Getenv("R1_SIGNAL_DATABASE")
	require.True(t, regexp.MustCompile(`^catalog_[a-f0-9]{32}$`).MatchString(name))
	dsn, err := url.Parse(base)
	require.NoError(t, err)
	dsn.Path = "/" + name
	db, err := sql.Open("postgres", dsn.String())
	require.NoError(t, err)
	at, err := time.Parse(time.RFC3339Nano, os.Getenv("R1_SIGNAL_CLOCK"))
	require.NoError(t, err)
	q, p := v1candidate.LifecycleChildQueue(t, db, at, signalHTTPDriver{os.Getenv("R1_SIGNAL_ENDPOINT")})
	recovery, err := v1candidate.NewRecoveryWorker(p, q, "fixture-lifecycle", v1candidate.RecoveryPolicy{Batch: 1, MaxBatches: 1, Timeout: time.Minute, AttemptTimeout: 30 * time.Second}, func(context.Context, string) error { return nil })
	require.NoError(t, err)
	scheduler := cron.NewScheduler(nil, nil, nil, nil, nil)
	require.NoError(t, scheduler.SetR1Transitions(p, q))
	require.NoError(t, scheduler.SetR1Recovery(recovery))
	lifecycle, err := r1profile.NewLifecycle(scheduler, 3*time.Second, nil, nil, func() error {
		var unknown int
		if err := db.QueryRow(`SELECT count(*) FROM vpn_write_attempts WHERE phase='unknown'`).Scan(&unknown); err != nil {
			return err
		}
		if unknown != 1 {
			return errors.New("DB_closed_before_unknown_persisted")
		}
		if err := db.Close(); err != nil {
			return err
		}
		fmt.Println("DB_CLOSE_AFTER_UNKNOWN")
		return nil
	})
	require.NoError(t, err)
	root, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	require.NoError(t, lifecycle.Run(root))
}
func TestLifecycleSQLSIGTERMDuringHTTPPreservesUnknownThenLatestGeneration(t *testing.T) {
	db, q, owner, _, now := v1candidate.LifecycleAdapterFixture(t)
	entered := make(chan string, 1)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"identity_id"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(400)
			return
		}
		entered <- body.ID
		<-r.Context().Done()
	}))
	defer remote.Close()
	exe, err := os.Executable()
	require.NoError(t, err)
	command := exec.Command(exe, "-test.run=^TestLifecycleSQLSignalChild$", "-test.v", "-test.timeout=15s")
	var database string
	require.NoError(t, db.QueryRow(`SELECT current_database()`).Scan(&database))
	command.Env = append(os.Environ(), "R1_SIGNAL_DATABASE="+database, "R1_SIGNAL_CHILD=1", "R1_SIGNAL_ENDPOINT="+remote.URL, "R1_SIGNAL_CLOCK="+now.Format(time.RFC3339Nano))
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	require.NoError(t, command.Start())
	defer command.Process.Kill()
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	var identity string
	select {
	case identity = <-entered:
	case err := <-done:
		t.Fatalf("child stopped before request: %v: %.2000s", err, output.String())
	case <-time.After(5 * time.Second):
		t.Fatal("child never entered remote call")
	}
	require.NoError(t, command.Process.Signal(syscall.SIGTERM))
	select {
	case err := <-done:
		require.NoError(t, err, "%.2000s", output.String())
	case <-time.After(5 * time.Second):
		t.Fatal("SIGTERM drain exceeded bound")
	}
	require.Contains(t, output.String(), "DB_CLOSE_AFTER_UNKNOWN")
	var phase string
	var desired, applied int64
	require.NoError(t, db.QueryRow(`SELECT p.phase,p.desired_generation,p.applied_generation FROM vpn_projection p WHERE p.identity_id=$1`, identity).Scan(&phase, &desired, &applied))
	require.Equal(t, "unknown", phase)
	require.Greater(t, desired, applied)
	_, err = db.Exec(`UPDATE users SET access_state='banned',disabled_reason='fixture-stop-newest',revision=revision+1 WHERE id=$1`, owner)
	require.NoError(t, err)
	*now = now.Add(2 * time.Second)
	acknowledged, resolves, writes := v1candidate.LifecycleFixtureResolve(t, q, now, identity)
	require.False(t, acknowledged, "old terminal result is not newer generation success")
	require.Equal(t, 1, resolves)
	require.Zero(t, writes)
	acknowledged, resolves, writes = v1candidate.LifecycleFixtureResolve(t, q, now, identity)
	require.True(t, acknowledged)
	require.Zero(t, resolves)
	require.Equal(t, 1, writes)
	var target string
	require.NoError(t, db.QueryRow(`SELECT desired->'native'->>'enabled' FROM vpn_projection WHERE identity_id=$1`, identity).Scan(&target))
	require.Equal(t, "false", target)
	var money int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM financial_events`).Scan(&money))
	require.Equal(t, 1, money)
	require.False(t, strings.Contains(output.String(), "PASS_API_CONTROL_PLANE"), "no native integration proof claimed")
}
