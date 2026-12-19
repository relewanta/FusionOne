package state

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"os"
	"testing"
	"time"
)

func TestManagerOnlyReadsCurrentJSONState(t *testing.T) {
	addr := os.Getenv("INTEGRATION_REDIS_ADDR")
	if addr == "" {
		t.Skip("INTEGRATION_REDIS_ADDR not set")
	}
	manager := New(addr)
	defer manager.Client().Close()
	id := time.Now().UnixNano()
	key := fmt.Sprintf("state:%d", id)
	t.Cleanup(func() { manager.Client().Del(t.Context(), key) })
	require.NoError(t, manager.Set(id, "wait_promo", "MONTH99"))
	state, data := manager.Get(id)
	require.Equal(t, "wait_promo", state)
	require.Equal(t, "MONTH99", data)
	for _, raw := range []string{"wait_promo|MONTH99", "wait_promo", "{malformed"} {
		require.NoError(t, manager.Client().Set(t.Context(), key, raw, time.Minute).Err())
		state, data = manager.Get(id)
		require.Empty(t, state)
		require.Empty(t, data)
	}
}
