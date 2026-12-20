package r1profile

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/repository"
)

const (
	quoteSettingsKey    = "r1_quote_settings"
	businessSettingsKey = "r1_business_settings"
	defaultQuoteTTL     = "10m"
)

type quoteSettings struct {
	TTL           string            `json:"quote_ttl"`
	DataPolicyRef string            `json:"data_policy_ref"`
	Limits        orderdraft.Limits `json:"limits"`
}

func (q quoteSettings) valid() bool {
	ttl, err := time.ParseDuration(q.TTL)
	return err == nil && ttl > 0 && ttl <= time.Hour && ttl%time.Microsecond == 0 &&
		len(q.DataPolicyRef) <= 256 && q.DataPolicyRef == strings.TrimSpace(q.DataPolicyRef) &&
		len(q.Limits.DeviceEvidenceRef) <= 256 && len(q.Limits.PSPEvidenceRef) <= 256 &&
		q.Limits.DeviceMaximum >= 0 && q.Limits.PSPMaximumMinor >= 0
}

// These settings need operator evidence. Existing tariff, trial, and consent
// records are still the source of truth for the corresponding product state.
type businessSettings struct {
	Publication *PublicationConfig `json:"publication,omitempty"`
	// Deprecated deployment-time hash pin, retained for settings compatibility.
	ApprovedLegal          *LegalApproval           `json:"approved_legal,omitempty"`
	LegalDraft             *v1candidate.LegalBundle `json:"legal_draft,omitempty"`
	Checkout               *LocalCheckoutConfig     `json:"checkout,omitempty"`
	StockCredentialReissue bool                     `json:"stock_credential_reissue,omitempty"`
}

type checkoutEnvironment struct {
	merchant, secret, payloadKeys, simulatorSecret string
}

func readQuoteSettings(ctx context.Context, settings repository.SettingsRepository, defaults quoteSettings) (quoteSettings, bool, error) {
	raw, err := settings.Get(ctx, quoteSettingsKey)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, false, nil
	}
	var q quoteSettings
	if err != nil || len(raw) > 4096 || decodeRuntimeJSON(raw, &q) != nil || !q.valid() {
		return q, false, ErrStartup
	}
	return q, true, nil
}

// Read operator settings using the ordinary runtime database role.
func loadBusinessSettings(ctx context.Context, settings repository.SettingsRepository, env checkoutEnvironment) (*BusinessConfig, error) {
	raw, err := settings.Get(ctx, businessSettingsKey)
	var c *BusinessConfig
	switch {
	case err == nil:
		var b businessSettings
		if len(raw) > 600*1024 || decodeRuntimeJSON(raw, &b) != nil || (b.Checkout != nil && b.Checkout.PayloadKeys != nil) {
			return nil, ErrStartup
		}
		// Legal drafts and the deprecated deployment-time legal pin are not
		// business configuration and must not enable sales/runtime operations.
		if b.Publication != nil || b.Checkout != nil || b.StockCredentialReissue {
			c = &BusinessConfig{QuoteTTL: defaultQuoteTTL, Publication: b.Publication, ApprovedLegal: b.ApprovedLegal, Checkout: b.Checkout, StockCredentialReissue: b.StockCredentialReissue}
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return nil, ErrStartup
	}
	defaults := quoteSettings{TTL: defaultQuoteTTL}
	if c != nil {
		defaults = quoteSettings{TTL: c.QuoteTTL, DataPolicyRef: c.DataPolicyRef, Limits: c.Limits}
	}
	q, configured, err := readQuoteSettings(ctx, settings, defaults)
	if err != nil || (c == nil && !configured) {
		return nil, err
	}
	if c == nil {
		c = &BusinessConfig{}
	}
	c.QuoteTTL, c.DataPolicyRef, c.Limits = q.TTL, q.DataPolicyRef, q.Limits
	checkout := c.Checkout
	if checkout == nil {
		return c, nil
	}
	if checkout.Live || checkout.LiveReadOnly {
		if env.merchant == "" || env.secret == "" {
			c.Checkout = nil
			return c, nil
		}
	} else {
		checkout.Secret = env.simulatorSecret
		if checkout.Secret == "" {
			c.Checkout = nil
			return c, nil
		}
	}
	{
		if env.payloadKeys == "" {
			c.Checkout = nil
			return c, nil
		}
		if decodeRuntimeJSON(env.payloadKeys, &checkout.PayloadKeys) != nil {
			return nil, ErrStartup
		}
	}
	return c, nil
}
