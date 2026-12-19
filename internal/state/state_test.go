package state

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatePayload_Serialization(t *testing.T) {
	t.Run("Сериализация и десериализация JSON payload", func(t *testing.T) {
		original := statePayload{
			State: "wait_promo",
			Data:  "DISCOUNT20",
		}

		bytes, err := json.Marshal(original)
		require.NoError(t, err)

		var restored statePayload
		err = json.Unmarshal(bytes, &restored)
		require.NoError(t, err)

		assert.Equal(t, original.State, restored.State)
		assert.Equal(t, original.Data, restored.Data)
	})
}

func TestManager_NilSafety(t *testing.T) {
	var nilMgr *Manager
	emptyMgr := &Manager{client: nil}

	t.Run("Безопасная работа с nil Manager", func(t *testing.T) {
		assert.Nil(t, nilMgr.Client())
		assert.NoError(t, nilMgr.Set(123, "state", "data"))

		st, dt := nilMgr.Get(123)
		assert.Empty(t, st)
		assert.Empty(t, dt)

		assert.NoError(t, nilMgr.Clear(123))
		assert.False(t, nilMgr.IncrementRateLimit("127.0.0.1", 5, time.Minute))
		assert.False(t, nilMgr.IncrementRateLimitContext(context.Background(), "127.0.0.1", 5, time.Minute))
		nilMgr.MarkActive(nil, 123)
	})

	t.Run("Безопасная работа с Manager без Redis клиента (client == nil)", func(t *testing.T) {
		assert.Nil(t, emptyMgr.Client())
		assert.NoError(t, emptyMgr.Set(123, "state", "data"))

		st, dt := emptyMgr.Get(123)
		assert.Empty(t, st)
		assert.Empty(t, dt)

		assert.NoError(t, emptyMgr.Clear(123))
		assert.False(t, emptyMgr.IncrementRateLimit("127.0.0.1", 5, time.Minute))
		assert.False(t, emptyMgr.IncrementRateLimitContext(context.Background(), "127.0.0.1", 5, time.Minute))
		emptyMgr.MarkActive(nil, 123)
	})
}
