package entitlement

import "time"

// CheckPaidConfiguration is an advisory quote-time check, not a reservation or
// payment authority. The SAME check runs after verified payment under the SQL
// account lock. A stale paid choice goes to durable financial resolution.
// Current paid devices remain valid to their boundary; only one different
// future paid configuration may exist. Nonpaid sources keep their own base3.
func (l *Ledger) CheckPaidConfiguration(terms Terms, devices int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := TermsFromServer(terms.Snapshot()); err != nil {
		return err
	}
	if devices < int64(terms.Snapshot().IncludedDevices) {
		return InvalidInput
	}
	return l.checkPaidConfiguration(terms, devices, utc(l.clock.Now()))
}
func (l *Ledger) checkPaidConfiguration(terms Terms, devices int64, now time.Time) error {
	for _, p := range l.periods {
		if !p.End.After(now) {
			continue
		}
		if p.PolicyID != terms.Snapshot().PolicyID || (p.Source.Kind == "paid" && p.Start.After(now) && p.Devices != devices) {
			return Code("incompatible_future_configuration")
		}
	}
	return nil
}
