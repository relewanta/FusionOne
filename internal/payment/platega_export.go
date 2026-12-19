package payment

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"remnawave-fusion/internal/recovery"
)

// TestInvoiceExportNoMatch is an opaque, short lived observation for the
// isolated one-ruble recovery tool. The provider export is corroborating
// evidence only; the journal additionally requires the durable pre-transport
// dispatch marker to be absent before it can resolve an attempt as local no-send.
type TestInvoiceExportNoMatch struct {
	expected ExactContext
	from, to time.Time
	rows     int
}

func (p TestInvoiceExportNoMatch) Matches(e ExactContext) bool {
	return p.expected == e && e.valid() && !p.from.IsZero() && p.from.Before(p.to) && p.rows >= 0
}

func (p TestInvoiceExportNoMatch) Window() (time.Time, time.Time, int) {
	return p.from, p.to, p.rows
}

// VerifyTestInvoiceNotSent performs a bounded authenticated Platega export
// lookup for the exact signed attempt payload. A matching row or malformed/
// incomplete export fails closed. This result alone never proves no-send.
func (p *ExactPlatega) VerifyTestInvoiceNotSent(ctx context.Context, expected ExactContext, from, to time.Time) (TestInvoiceExportNoMatch, error) {
	if err := p.readyLookup(expected); err != nil {
		return TestInvoiceExportNoMatch{}, err
	}
	if from.IsZero() || to.IsZero() || !from.Before(to) || to.Sub(from) > 31*24*time.Hour {
		return TestInvoiceExportNoMatch{}, ErrExactConfig
	}
	request := struct {
		From       time.Time `json:"from"`
		To         time.Time `json:"to"`
		TimeZoneID string    `json:"timeZoneId"`
	}{from.UTC(), to.UTC(), "UTC"}
	_, raw, err := p.send(ctx, "POST", "/transaction/export/json", request)
	if err != nil {
		return TestInvoiceExportNoMatch{}, err
	}
	if len(raw) > PlategaExportMaxBytes || recovery.ValidateJSONStructure(raw) != nil {
		return TestInvoiceExportNoMatch{}, ErrExactResponse
	}
	var rows []struct {
		RecordID string `json:"recordId"`
		Payload  string `json:"payload"`
	}
	if json.Unmarshal(raw, &rows) != nil {
		return TestInvoiceExportNoMatch{}, ErrExactResponse
	}
	for _, row := range rows {
		if !exactID(row.RecordID) || row.Payload == "" || len(row.Payload) > PlategaPayloadMaxBytes {
			return TestInvoiceExportNoMatch{}, ErrExactResponse
		}
		if p.verifyReference(row.Payload, expected) {
			return TestInvoiceExportNoMatch{}, errors.New("matching_platega_transaction_exists")
		}
	}
	return TestInvoiceExportNoMatch{expected: expected, from: from.UTC(), to: to.UTC(), rows: len(rows)}, nil
}

// LookupExportRange requests a bounded UTC provider export, then independently
// verifies the unique matching transaction via the authenticated status API.
func (p *ExactPlatega) LookupExportRange(ctx context.Context, expected ExactContext, from, to time.Time) (ExactStatus, error) {
	if err := p.readyLookup(expected); err != nil {
		return ExactStatus{}, err
	}
	if from.IsZero() || to.IsZero() || !from.Before(to) || to.Sub(from) > 31*24*time.Hour {
		return ExactStatus{}, ErrExactConfig
	}
	request := struct {
		From       time.Time `json:"from"`
		To         time.Time `json:"to"`
		TimeZoneID string    `json:"timeZoneId"`
	}{from.UTC(), to.UTC(), "UTC"}
	_, raw, err := p.send(ctx, "POST", "/transaction/export/json", request)
	if err != nil {
		return ExactStatus{}, err
	}
	return p.LookupExport(ctx, expected, raw)
}

// LookupExport recovers a transaction UUID from a bounded, operator-supplied
// JSON export. Payload is our authenticated frozen reference; metadata is not
// returned by the observed merchant API. Export is only an ID hint: a fresh
// authenticated GET must verify merchant, exact gross amount and reference.
// Missing/ambiguous matches never authorize a replacement create or payment.
// Downloading exports and attaching recovered IDs remain operator-controlled.
func (p *ExactPlatega) LookupExport(ctx context.Context, expected ExactContext, raw []byte) (ExactStatus, error) {
	if err := p.readyLookup(expected); err != nil {
		return ExactStatus{}, err
	}
	if len(raw) > PlategaExportMaxBytes || recovery.ValidateJSONStructure(raw) != nil {
		return ExactStatus{}, ErrExactResponse
	}
	var rows []struct{ RecordID, Payload string }
	if json.Unmarshal(raw, &rows) != nil {
		return ExactStatus{}, ErrExactResponse
	}
	transaction := ""
	for _, row := range rows {
		if !p.verifyReference(row.Payload, expected) {
			continue
		}
		if transaction != "" || !exactID(row.RecordID) {
			return ExactStatus{}, ErrExactResponse
		}
		transaction = row.RecordID
	}
	if transaction == "" {
		return ExactStatus{}, ErrExactResponse
	}
	return p.Lookup(ctx, expected, transaction)
}
