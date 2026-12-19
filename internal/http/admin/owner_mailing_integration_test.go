package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/auth"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/repository"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOwnerMutationSQLMailingAtomicReplayAndPrivacy(t *testing.T) {
	db, h, ctx := ownerLab(t)
	key := uuid.New()
	first, err := h.repo.CreateOwnerMailing(ctx, key, "private synthetic body", "private synthetic buttons")
	require.NoError(t, err)
	again, err := h.repo.CreateOwnerMailing(ctx, key, "private synthetic body", "private synthetic buttons")
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID)
	_, err = h.repo.CreateOwnerMailing(ctx, key, "different", "")
	require.ErrorIs(t, err, repository.ErrMailingRequestConflict)
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='mailing'`).Scan(&n))
	require.Equal(t, 1, n)
	var audit string
	require.NoError(t, db.QueryRow(`SELECT row_to_json(a)::text FROM owner_domain_audit a WHERE resource='mailing'`).Scan(&audit))
	require.NotContains(t, audit, "private synthetic")
	require.NotContains(t, audit, key.String())
	require.Contains(t, audit, `"reason_code":"owner_create"`)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'mailing') NOT VALID`)
	require.NoError(t, err)
	failed := uuid.New()
	_, err = h.repo.CreateOwnerMailing(ctx, failed, "audit fails", "")
	require.Error(t, err)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM mailings WHERE request_key=$1`, failed).Scan(&n))
	require.Zero(t, n)
	// Replay has no new mutation/audit; it remains authorized even if a new audit insert would fail.
	again, err = h.repo.CreateOwnerMailing(ctx, key, "private synthetic body", "private synthetic buttons")
	require.NoError(t, err)
	require.Equal(t, first.ID, again.ID)
}
func TestOwnerMutationSQLMailingConcurrentReplay(t *testing.T) {
	db, h, ctx := ownerLab(t)
	key := uuid.New()
	start := make(chan struct{})
	var wg sync.WaitGroup
	ids := make(chan int, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			row, err := h.repo.CreateOwnerMailing(ctx, key, "same", "")
			errs <- err
			if err == nil {
				ids <- row.ID
			}
		}()
	}
	close(start)
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	same := 0
	for id := range ids {
		if same == 0 {
			same = id
		}
		require.Equal(t, same, id)
	}
	var n int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='mailing'`).Scan(&n))
	require.Equal(t, 1, n)
}
func TestOwnerMutationSQLMailingRevocationAfterWait(t *testing.T) {
	for _, replay := range []bool{false, true} {
		for _, kind := range []string{"role", "token"} {
			t.Run(fmt.Sprintf("%s/replay=%v", kind, replay), func(t *testing.T) {
				db, h, ctx := ownerLab(t)
				key := uuid.New()
				expected := 0
				if replay {
					_, err := h.repo.CreateOwnerMailing(ctx, key, "same", "")
					require.NoError(t, err)
					expected = 1
				}
				token := "synthetic-mailing-token"
				now := time.Now().UTC()
				p := actor.FromContext(ctx).WithStaffSession(repository.SessionTokenDigest(token), now.Add(-time.Minute), now.Add(time.Hour))
				bound := actor.WithContext(ctx, p)
				blocker, err := db.BeginTx(context.Background(), nil)
				require.NoError(t, err)
				defer blocker.Rollback()
				_, err = blocker.Exec(`SELECT pg_advisory_xact_lock(hashtextextended('fusion:mailing:'||$1,0))`, key.String())
				require.NoError(t, err)
				result := make(chan error, 1)
				go func() { _, err := h.repo.CreateOwnerMailing(bound, key, "same", ""); result <- err }()
				require.Eventually(t, func() bool {
					var n int
					err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'SELECT pg_advisory_xact_lock(hashtextextended(''fusion:mailing:''%'`).Scan(&n)
					return err == nil && n == 1
				}, 3*time.Second, 10*time.Millisecond)
				if kind == "role" {
					_, err = db.Exec(`UPDATE admin_users SET role='moderator' WHERE id=$1`, p.ID)
					require.NoError(t, err)
				} else {
					require.NoError(t, h.repo.RevokeSession(ctx, token, now.Add(time.Hour)))
				}
				require.NoError(t, blocker.Commit())
				require.ErrorIs(t, <-result, actor.ErrForbidden)
				var n int
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM mailings WHERE request_key=$1`, key).Scan(&n))
				require.Equal(t, expected, n)
				require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='mailing'`).Scan(&n))
				require.Equal(t, expected, n)
			})
		}
	}
}
func TestOwnerMutationSQLMailingQueueCommitAndRetry(t *testing.T) {
	if os.Getenv("INTEGRATION_REDIS_ADDR") == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set; requires owned integration fixture")
	}
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.Equal(t, "redis:6379", addr, "only disposable P013 Redis")
	db, h, ctx := ownerOperationsLab(t)
	opt := asynq.RedisClientOpt{Addr: addr, DB: 1}
	h.asynqClient = asynq.NewClient(opt)
	defer func() { h.asynqClient.Close() }()
	inspector := asynq.NewInspector(opt)
	defer inspector.Close()
	token, err := auth.GenerateJWT(h.cfg.JWTAdminSecret, mustOwnerID(t, ctx), "fixture", "admin")
	require.NoError(t, err)
	send := func(key uuid.UUID, text string) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(map[string]string{"text": text, "request_id": key.String()})
		r := httptest.NewRequest("POST", "/api/admin/mailing", strings.NewReader(string(raw)))
		r.AddCookie(&http.Cookie{Name: "admin_token", Value: token})
		w := httptest.NewRecorder()
		middleware.RequireAdmin(h.cfg.JWTAdminSecret, h.HandleWebAdminMailing, h.repo.AdminUser)(w, r)
		return w
	}
	// Queue unavailable AFTER SQL save: receipt must be503, retry reuses committed record/audit.
	require.NoError(t, h.asynqClient.Close())
	key := uuid.New()
	require.Equal(t, 503, send(key, "<b>safe</b>").Code)
	var id, n int
	require.NoError(t, db.QueryRow(`SELECT id FROM mailings WHERE request_key=$1`, key).Scan(&id))
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM owner_domain_audit WHERE resource='mailing'`).Scan(&n))
	require.Equal(t, 1, n)
	h.asynqClient = asynq.NewClient(opt)
	require.Equal(t, 200, send(key, "<b>safe</b>").Code)
	require.Equal(t, 200, send(key, "<b>safe</b>").Code)
	info, err := inspector.GetTaskInfo("default", "admin-mailing-"+strconv.Itoa(id))
	require.NoError(t, err)
	require.Equal(t, "mailing:process", info.Type)
	require.Equal(t, 409, send(key, "changed").Code)
	_, err = db.Exec(`ALTER TABLE owner_domain_audit ADD CONSTRAINT synthetic_failure CHECK(resource<>'mailing') NOT VALID`)
	require.NoError(t, err)
	failed := uuid.New()
	require.Equal(t, 500, send(failed, "audit fails").Code)
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM mailings WHERE request_key=$1`, failed).Scan(&n))
	require.Zero(t, n)
	pending, err := inspector.ListPendingTasks("default")
	require.NoError(t, err)
	require.Len(t, pending, 1, "audit failure did not enqueue")
	require.NoError(t, inspector.DeleteTask("default", info.ID))
}
func mustOwnerID(t *testing.T, ctx context.Context) int {
	t.Helper()
	id, err := strconv.Atoi(actor.FromContext(ctx).ID)
	require.NoError(t, err)
	return id
}
