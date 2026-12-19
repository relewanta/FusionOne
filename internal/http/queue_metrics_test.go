package http

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestRedisOOMCounterStrictSupportedSection(t *testing.T) {
	for _, row := range []struct {
		raw   string
		total uint64
	}{
		{"# Errorstats\r\n", 0},
		{"# Errorstats\nerrorstat_ERR:count=3\n", 0},
		{"# Errorstats\nerrorstat_OOM:count=7\n", 7},
		{"# Errorstats\nerrorstat_OOM:count=18446744073709551615\n", ^uint64(0)},
	} {
		got, err := redisOOMErrors(row.raw)
		require.NoError(t, err)
		require.Equal(t, row.total, got)
	}
	for _, raw := range []string{"", "# Stats\n", "errorstat_OOM:count=1", "# Errorstats\n# Errorstats", "# Errorstats\nerrorstat_OOM:count=-1", "# Errorstats\nerrorstat_OOM:count=18446744073709551616", "# Errorstats\nerrorstat_OOM:count=1\nerrorstat_OOM:count=2", "# Errorstats\nerrorstat_OOM:count=1;token=private", "# Errorstats\nerrorstat_OOM:count=1.5"} {
		_, err := redisOOMErrors(raw)
		require.Error(t, err)
		require.Equal(t, "queue_metrics_unavailable", err.Error())
	}
}
