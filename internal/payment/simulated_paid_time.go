package payment

import (
	"context"
	"time"
)

// Only a verified snapshot from THIS fixture adapter supplies the synthetic
// timestamp. No extra request, live paid_at assumption or now fallback exists.
func (p *ExactPlatega) SimulatedPaidTime(ctx context.Context, status ExactStatus) (time.Time, string, error) {
	if ctx == nil {
		return time.Time{}, "", ErrExactConfig
	}
	if err := ctx.Err(); err != nil {
		return time.Time{}, "", err
	}
	if p == nil || !p.cfg.Fixture || p.cfg.Capabilities.Scope != "synthetic" || p.cfg.MerchantID != LocalSimulatorMerchant || status.producer != p || !status.verified || status.state != "CONFIRMED" || status.merchant != p.cfg.MerchantID {
		return time.Time{}, "", ErrExactConfig
	}
	at := status.simulatedPaidAt
	if at == nil || at.IsZero() || at.Nanosecond()%1000 != 0 {
		return time.Time{}, "", ErrExactResponse
	}
	return at.UTC(), "simulated-paid-time:" + status.transaction, nil
}
