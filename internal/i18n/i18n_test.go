package i18n

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestI18n_GetAndSprintf(t *testing.T) {
	tempDir := t.TempDir()
	jsonFile := filepath.Join(tempDir, "ru.json")

	content := `{
		"bot": {
			"buttons": {
				"buy": "🚀 Купить подписку",
				"buy_device_confirm": "💳 Купить за %.2f руб."
			},
			"profile": {
				"welcome": "👋 Добро пожаловать, %s!"
			}
		}
	}`
	err := os.WriteFile(jsonFile, []byte(content), 0644)
	require.NoError(t, err)

	i18nInst, err := New(jsonFile)
	require.NoError(t, err)

	t.Run("Извлечение плоского ключа", func(t *testing.T) {
		res := i18nInst.Get("bot.buttons.buy")
		assert.Equal(t, "🚀 Купить подписку", res)
	})

	t.Run("Форматирование строки через Sprintf", func(t *testing.T) {
		res := i18nInst.Sprintf("bot.profile.welcome", "Алексей")
		assert.Equal(t, "👋 Добро пожаловать, Алексей!", res)

		resPrice := i18nInst.Sprintf("bot.buttons.buy_device_confirm", 150.50)
		assert.Equal(t, "💳 Купить за 150.50 руб.", resPrice)
	})

	t.Run("Возврат пути при отсутствии ключа (fallback)", func(t *testing.T) {
		res := i18nInst.Get("bot.unknown.key")
		assert.Equal(t, "bot.unknown.key", res)
	})

	t.Run("Потокобезопасное параллельное чтение (Race condition check)", func(t *testing.T) {
		var wg sync.WaitGroup
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = i18nInst.Get("bot.buttons.buy")
				_ = i18nInst.Sprintf("bot.profile.welcome", "User")
				_ = i18nInst.GetRawJSON()
			}()
		}
		wg.Wait()
	})
}
