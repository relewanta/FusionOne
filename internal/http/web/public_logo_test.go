package web

import (
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestPublicLogoFallbackAlwaysReturnsAnImage(t *testing.T) {
	h := &Handler{}
	w := httptest.NewRecorder()
	h.HandleLogo(w, httptest.NewRequest("GET", "/logo.png", nil))
	require.Equal(t, 200, w.Code)
	require.Equal(t, "image/svg+xml", w.Header().Get("Content-Type"))
	require.Contains(t, w.Body.String(), "<svg")
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
}
