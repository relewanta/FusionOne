package http

import (
	"fmt"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/container"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/testutil"
	"strings"
	"testing"
)

func TestRedisOOMActualAsynqQueuePrivateMetricsAndNoEviction(t *testing.T) {
	if os.Getenv("INTEGRATION_REDIS_ADDR") == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set; requires owned integration fixture")
	}
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	require.NotEmpty(t, addr)
	sm := state.New(addr)
	t.Cleanup(func() { _ = sm.Client().Close() })
	repo := repository.New(testutil.Postgres(t))
	const token = "synthetic-private-metrics-token-0123456789"
	app := &container.Container{Config: &config.Config{MetricsToken: token}, Repo: repo, State: sm}
	mux := http.NewServeMux()
	registerHealthRoutes(mux, app)
	send := func(auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/metrics", nil)
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, send("").Code)
	require.Equal(t, 401, send("wrong").Code)
	first := send(token)
	require.Equal(t, 200, first.Code, first.Body.String())
	require.Contains(t, first.Body.String(), "fusion_redis_oom_errors_total 0\n")
	// Only this owned isolated Redis is filled. No consumer/worker is started.
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	queue := "p114_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	payload := []byte(strings.Repeat("synthetic-only-", 16384))
	var accepted []string
	var rejected error
	for i := 0; i < 2048; i++ {
		id := fmt.Sprintf("p114-%d", i)
		info, err := client.EnqueueContext(t.Context(), asynq.NewTask("fixture:p114", payload), asynq.Queue(queue), asynq.TaskID(id))
		if err != nil {
			rejected = err
			break
		}
		accepted = append(accepted, info.ID)
	}
	require.NotEmpty(t, accepted)
	require.Error(t, rejected)
	require.Contains(t, rejected.Error(), "OOM")
	// A healthy connection does not establish queue write admission.
	require.NoError(t, sm.Client().Ping(t.Context()).Err())
	raw, err := sm.Client().Info(t.Context(), "errorstats").Result()
	require.NoError(t, err)
	total, err := redisOOMErrors(raw)
	require.NoError(t, err)
	require.Positive(t, total)
	seen, err := sm.Client().LRange(t.Context(), "asynq:{"+queue+"}:pending", 0, -1).Result()
	require.NoError(t, err)
	require.ElementsMatch(t, accepted, seen, "no accepted job evicted; failed write adds no acknowledged ID")
	stats, err := sm.Client().Info(t.Context(), "stats").Result()
	require.NoError(t, err)
	require.Contains(t, stats, "evicted_keys:0\r\n")
	w := send(token)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Contains(t, w.Body.String(), fmt.Sprintf("fusion_redis_oom_errors_total %d\n", total))
	for _, private := range []string{queue, token, "synthetic-only-"} {
		require.NotContains(t, w.Body.String(), private)
	}
	// Auth stays required even under pressure; an absent or failed capability never
	// emits a false zero metric. The exported counter survives independent scrapes.
	require.Equal(t, 401, send("").Code)
	require.Equal(t, 200, send(token).Code)
	app.State = nil
	require.Equal(t, 503, send(token).Code)
	app.State = sm
	require.NoError(t, sm.Client().Close())
	w = send(token)
	require.Equal(t, 503, w.Code)
	require.NotContains(t, w.Body.String(), "fusion_redis_oom_errors_total")
	app.Config.MetricsToken = ""
	require.Equal(t, 404, send(token).Code)
}
