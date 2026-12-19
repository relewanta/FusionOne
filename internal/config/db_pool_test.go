package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDBPoolSettings(t *testing.T) {
	for _, key := range []string{"DB_MAX_OPEN_CONNS", "DB_MAX_IDLE_CONNS", "DB_OPERATIONAL_RESERVE"} {
		t.Setenv(key, "")
	}
	open, idle, reserve := loadDBPoolSettings()
	require.Equal(t, [3]int{16, 4, 8}, [3]int{open, idle, reserve})
	t.Setenv("DB_MAX_OPEN_CONNS", "2")
	t.Setenv("DB_MAX_IDLE_CONNS", "0")
	t.Setenv("DB_OPERATIONAL_RESERVE", "1")
	open, idle, reserve = loadDBPoolSettings()
	require.Equal(t, [3]int{2, 0, 1}, [3]int{open, idle, reserve})
	for _, input := range []struct{ key, value string }{
		{"DB_MAX_OPEN_CONNS", "0"}, {"DB_MAX_OPEN_CONNS", "-1"}, {"DB_MAX_OPEN_CONNS", "1"},
		{"DB_MAX_OPEN_CONNS", "bad"}, {"DB_MAX_OPEN_CONNS", "9223372036854775808"},
		{"DB_MAX_IDLE_CONNS", "3"}, {"DB_MAX_IDLE_CONNS", "-1"},
		{"DB_OPERATIONAL_RESERVE", "0"}, {"DB_OPERATIONAL_RESERVE", "-1"},
	} {
		t.Run(input.key+"/"+input.value, func(t *testing.T) {
			t.Setenv(input.key, input.value)
			require.Panics(t, func() { loadDBPoolSettings() })
		})
	}
}
