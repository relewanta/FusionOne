package admin

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"remnawave-fusion/internal/state"
	"strings"
	"testing"
	"time"
)

func TestLoginFailsClosedWhenRateLimiterUnavailable(t *testing.T) {
	h, _, mock := setupAdminAuthTestEnv(t)
	h.state = state.New("127.0.0.1:1")
	defer h.state.Client().Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	req := httptest.NewRequest("POST", "/api/admin/login", strings.NewReader(`{"login":"admin","password":"password"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.HandleWebAdminLogin(rec, req)
	require.Equal(t, 429, rec.Code)
	require.NoError(t, mock.ExpectationsWereMet())
}
