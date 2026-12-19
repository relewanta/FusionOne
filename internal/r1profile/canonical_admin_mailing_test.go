package r1profile

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestCanonicalAdminMailingUsesR1ConsentQueueAndIdempotency(t *testing.T) {
	f := newCanonicalAuthFixtureConfig(t, func(c *CanonicalAuthConfig) { c.Config.RedisURL = "redis:6379" })
	cookie, _ := supportStaffSecurityFixture(t, f, "admin")
	key := uuid.NewString()
	send := func(text string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/admin/mailing", strings.NewReader(`{"text":"`+text+`","buttons":"","request_id":"`+key+`"}`))
		req.Host = "admin.example.test"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://admin.example.test")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(cookie)
		out := httptest.NewRecorder()
		f.startup.handler().ServeHTTP(out, req)
		return out
	}
	first := send("Launch update")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, http.StatusOK, send("Launch update").Code)
	require.Equal(t, http.StatusConflict, send("Different content").Code)
	var count int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM mailings WHERE request_key=$1`, key).Scan(&count))
	require.Equal(t, 1, count)
	var event int
	require.NoError(t, f.f.DB.QueryRow(`SELECT count(*) FROM admin_audit WHERE action='mailing_create'`).Scan(&event))
	require.Equal(t, 1, event)
	inspector := asynq.NewInspector(asynq.RedisClientOpt{Addr: "redis:6379"})
	defer inspector.Close()
	queue, err := inspector.GetQueueInfo("r1-mailing")
	require.NoError(t, err)
	require.Equal(t, 1, queue.Pending)
}
