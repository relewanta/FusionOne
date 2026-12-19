package http

import (
	"errors"
	"strconv"
	"strings"
)

// Redis's process-lifetime OOM error counter is an observation, not a promise
// that another job will fit. PING can succeed while noeviction rejects writes.
// Absence of OOM means zero only inside a supported, valid errorstats section.
func redisOOMErrors(raw string) (uint64, error) {
	invalid := errors.New("queue_metrics_unavailable")
	if len(raw) > 65536 {
		return 0, invalid
	}
	header, seen := false, false
	var total uint64
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		if line == "# Errorstats" {
			if header {
				return 0, invalid
			}
			header = true
			continue
		}
		if !header || !strings.HasPrefix(line, "errorstat_") {
			return 0, invalid
		}
		parts := strings.SplitN(line, ":count=", 2)
		if len(parts) != 2 || parts[0] == "errorstat_" || parts[1] == "" {
			return 0, invalid
		}
		for _, r := range parts[1] {
			if r < '0' || r > '9' {
				return 0, invalid
			}
		}
		count, err := strconv.ParseUint(parts[1], 10, 64)
		if err != nil {
			return 0, invalid
		}
		if parts[0] == "errorstat_OOM" {
			if seen {
				return 0, invalid
			}
			total = count
			seen = true
		}
	}
	if !header {
		return 0, invalid
	}
	return total, nil
}
