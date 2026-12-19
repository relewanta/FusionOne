package bot

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestConfirmLinkMenu(t *testing.T) {
	t.Run("Генерация меню подтверждения слияния", func(t *testing.T) {
		menu := ConfirmLinkMenu()
		assert.NotNil(t, menu)
		assert.NotEmpty(t, menu.InlineKeyboard)
	})
}
