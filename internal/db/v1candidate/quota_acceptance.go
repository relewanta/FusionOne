package v1candidate

import "time"

// Owner-approved acceptance limits, not measured provider guarantees.
const QuotaPollTarget = 10 * time.Second
const QuotaDisconnectDeadline = 60 * time.Second

// Integer byte maximum for min(1% of quota,100MB), without float rounding.
func QuotaOvershootLimit(quota int64) (int64, error) {
	if quota <= 0 {
		return 0, ErrQuotaLedger
	}
	n := quota / 100
	if n > 100_000_000 {
		n = 100_000_000
	}
	return n, nil
}
