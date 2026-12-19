package notifier

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSplitFrom(t *testing.T) {
	t.Run("Только адрес", func(t *testing.T) {
		env, hdr, err := splitFrom("noreply@example.com")
		assert.NoError(t, err)
		assert.Equal(t, "noreply@example.com", env)
		assert.Equal(t, "<noreply@example.com>", hdr)
	})

	t.Run("Имя и адрес: в конверт идёт только адрес", func(t *testing.T) {
		env, hdr, err := splitFrom("Калитка VPN <noreply@example.com>")
		assert.NoError(t, err)
		assert.Equal(t, "noreply@example.com", env)
		assert.Contains(t, hdr, "<noreply@example.com>")
	})

	t.Run("Некорректное значение", func(t *testing.T) {
		_, _, err := splitFrom("resend")
		assert.Error(t, err)
	})
}
