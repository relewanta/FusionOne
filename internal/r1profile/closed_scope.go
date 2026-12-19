package r1profile

import (
	"regexp"

	"remnawave-fusion/internal/db/v1candidate"
)

// ClosedTestPolicy restricts TEST ingress. It cannot authorize documents, money,
// native completion or production readiness. IDs are never logged/serialized.
type ClosedTestPolicy struct {
	allowed       map[int64]struct{}
	browserEmails map[string]int64
	approval      string
}

func (*ClosedTestPolicy) String() string   { return "[private closed TEST policy]" }
func (*ClosedTestPolicy) GoString() string { return "[private closed TEST policy]" }
func (p *ClosedTestPolicy) allows(id int64) bool {
	if p == nil {
		return true
	}
	_, ok := p.allowed[id]
	return ok
}
func (p *ClosedTestPolicy) browserTelegramID(email string) (int64, bool) {
	if p == nil {
		return 0, false
	}
	id, ok := p.browserEmails[email]
	return id, ok && p.allows(id)
}
func parseClosedTestPolicy(raw string) (*ClosedTestPolicy, error) {
	if raw == "" {
		return nil, nil
	}
	var input struct {
		Allowed       []int64 `json:"allowed_telegram_ids"`
		BrowserEmails []struct {
			Email      string `json:"email"`
			TelegramID int64  `json:"telegram_id"`
		} `json:"browser_email_bindings"`
		Approval string `json:"owner_approval_ref"`
	}
	if decodeRuntimeJSON(raw, &input) != nil || len(input.Allowed) < 1 || len(input.Allowed) > 8 || len(input.BrowserEmails) > len(input.Allowed) || !regexp.MustCompile(`^[A-Za-z0-9:_-]{8,160}$`).MatchString(input.Approval) {
		return nil, ErrStartup
	}
	p := &ClosedTestPolicy{allowed: map[int64]struct{}{}, browserEmails: map[string]int64{}, approval: input.Approval}
	for _, id := range input.Allowed {
		if id <= 0 {
			return nil, ErrStartup
		}
		if _, ok := p.allowed[id]; ok {
			return nil, ErrStartup
		}
		p.allowed[id] = struct{}{}
	}
	boundIDs := map[int64]struct{}{}
	for _, binding := range input.BrowserEmails {
		email, err := v1candidate.CanonicalEmail(binding.Email)
		if err != nil || email != binding.Email || binding.TelegramID <= 0 {
			return nil, ErrStartup
		}
		if _, ok := p.allowed[binding.TelegramID]; !ok {
			return nil, ErrStartup
		}
		if _, ok := p.browserEmails[email]; ok {
			return nil, ErrStartup
		}
		if _, ok := boundIDs[binding.TelegramID]; ok {
			return nil, ErrStartup
		}
		p.browserEmails[email] = binding.TelegramID
		boundIDs[binding.TelegramID] = struct{}{}
	}
	return p, nil
}
