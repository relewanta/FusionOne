package payment

import (
	"context"
	"encoding/json"
	"time"

	"remnawave-fusion/internal/recovery"
)

// ExportConfirmationCandidate is an observed export field, not authority to
// record paid_at or grant rights. Platega has not documented its semantics.
type ExportConfirmationCandidate struct {
	Time time.Time
}

// FetchExportConfirmationCandidate queries the authenticated merchant export
// in UTC and binds its single matching row to an already verified status.
// Absence, ambiguity and malformed timestamps remain unresolved.
func (p *ExactPlatega) FetchExportConfirmationCandidate(ctx context.Context, status ExactStatus, from, to time.Time) (ExportConfirmationCandidate, error) {
	var out ExportConfirmationCandidate
	if p == nil || status.producer != p || !status.verified || status.state != "CONFIRMED" || from.IsZero() || to.IsZero() || !from.Before(to) || to.Sub(from) > 31*24*time.Hour {
		return out, ErrExactConfig
	}
	if err := p.readyLookup(status.expected); err != nil {
		return out, err
	}
	query := struct {
		From       time.Time `json:"from"`
		To         time.Time `json:"to"`
		TimeZoneID string    `json:"timeZoneId"`
	}{from.UTC(), to.UTC(), "UTC"}
	_, raw, err := p.send(ctx, "POST", "/transaction/export/json", query)
	if err != nil || recovery.ValidateJSONStructure(raw) != nil {
		return out, ErrExactResponse
	}
	var rows []struct {
		RecordID, Payload, Status string
		ConfirmedAt               *string
	}
	if json.Unmarshal(raw, &rows) != nil {
		return out, ErrExactResponse
	}
	var matched bool
	for _, row := range rows {
		bound := p.verifyReference(row.Payload, status.expected)
		if row.RecordID != status.transaction && !bound {
			continue
		}
		if matched || row.RecordID != status.transaction || !bound || row.Status != "CONFIRMED" || row.ConfirmedAt == nil {
			return ExportConfirmationCandidate{}, ErrExactResponse
		}
		matched = true
		at, err := time.ParseInLocation("2006-01-02 15:04:05", *row.ConfirmedAt, time.UTC)
		if err != nil || at.Before(from) || at.After(to) {
			return ExportConfirmationCandidate{}, ErrExactResponse
		}
		out.Time = at
	}
	if !matched {
		return ExportConfirmationCandidate{}, ErrExactResponse
	}
	return out, nil
}
