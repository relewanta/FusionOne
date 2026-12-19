package v1candidate

import (
	"context"
	"reflect"
	"time"

	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/payment"
)

// AttemptExportReader is a server-owned source of a bounded export. Its content
// is only a hint; signed context and an authenticated provider GET are required.
type AttemptExportReader interface {
	ReadAttemptExport(context.Context, string) ([]byte, error)
}

type ProviderAttemptExportEvidence struct {
	provider *payment.ExactPlatega
	now      func() time.Time
}

func (*ProviderAttemptExportEvidence) NoChargeSupported() bool { return false }

func NewProviderAttemptExportEvidence(provider *payment.ExactPlatega, now func() time.Time) (*ProviderAttemptExportEvidence, error) {
	if provider == nil || now == nil {
		return nil, orderdraft.ErrInvalid
	}
	return &ProviderAttemptExportEvidence{provider: provider, now: now}, nil
}

func (e *ProviderAttemptExportEvidence) ResolveAttemptEvidence(ctx context.Context, attempt AttemptRecord, ref string) (AttemptResolutionEvidence, error) {
	if e == nil || ref != "provider_export" || attempt.CreatedAt.IsZero() {
		return AttemptResolutionEvidence{}, ErrResolutionProof
	}
	provider, merchant := e.provider.Scope()
	if attempt.Provider != provider || attempt.Merchant != merchant {
		return AttemptResolutionEvidence{}, ErrAttemptScope
	}
	// Bound the search, not the provider's execution time. An absent row is
	// unresolved, including when a delayed request falls outside this window.
	from := attempt.CreatedAt.UTC().Add(-5 * time.Minute)
	to := e.now().UTC()
	if limit := from.Add(31 * 24 * time.Hour); to.After(limit) {
		to = limit
	}
	if !from.Before(to) {
		return AttemptResolutionEvidence{}, ErrResolutionProof
	}
	status, err := e.provider.LookupExportRange(ctx, exactAttemptContext(attempt), from, to)
	if err != nil {
		return AttemptResolutionEvidence{}, ErrResolutionProof
	}
	return AttemptResolutionEvidence{Reference: ref, Status: status}, nil
}

type AttemptExportEvidence struct {
	provider *payment.ExactPlatega
	source   AttemptExportReader
}

func (*AttemptExportEvidence) NoChargeSupported() bool { return false }

func NewAttemptExportEvidence(provider *payment.ExactPlatega, source AttemptExportReader) (*AttemptExportEvidence, error) {
	if provider == nil || source == nil || (reflect.ValueOf(source).Kind() == reflect.Pointer && reflect.ValueOf(source).IsNil()) {
		return nil, orderdraft.ErrInvalid
	}
	return &AttemptExportEvidence{provider: provider, source: source}, nil
}

func (e *AttemptExportEvidence) ResolveAttemptEvidence(ctx context.Context, attempt AttemptRecord, ref string) (AttemptResolutionEvidence, error) {
	if e == nil || !safeEvidenceRef.MatchString(ref) {
		return AttemptResolutionEvidence{}, ErrResolutionProof
	}
	provider, merchant := e.provider.Scope()
	if attempt.Provider != provider || attempt.Merchant != merchant {
		return AttemptResolutionEvidence{}, ErrAttemptScope
	}
	raw, err := e.source.ReadAttemptExport(ctx, ref)
	if err != nil || len(raw) > payment.PlategaExportMaxBytes {
		return AttemptResolutionEvidence{}, ErrResolutionProof
	}
	status, err := e.provider.LookupExport(ctx, exactAttemptContext(attempt), raw)
	if err != nil {
		return AttemptResolutionEvidence{}, ErrResolutionProof
	}
	// Export + GET do not establish a resumable payment URL or no-charge fact.
	return AttemptResolutionEvidence{Reference: ref, Status: status}, nil
}
