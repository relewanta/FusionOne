package r1profile

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"time"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/contracts/integration"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
)

func decodeRuntimeJSON(raw string, value any) error {
	if len(raw) > 32768 || recovery.ValidateJSONStructure([]byte(raw)) != nil {
		return ErrStartup
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		return ErrStartup
	}
	return nil
}

type LocalCheckoutConfig struct {
	Workers            *FinanceWorkerConfig             `json:"workers,omitempty"`
	ExportRecovery     bool                             `json:"export_recovery,omitempty"`
	RefundConfirmation bool                             `json:"refund_confirmation,omitempty"`
	LiveReadOnly       bool                             `json:"live_read_only,omitempty"`
	Live               bool                             `json:"live,omitempty"`
	Endpoint           string                           `json:"endpoint"`
	ReturnOrigin       string                           `json:"return_origin"`
	PayloadKeyID       string                           `json:"payload_key_id"`
	PayloadKeys        map[string][]byte                `json:"payload_keys"`
	Capabilities       integration.MerchantCapabilities `json:"capabilities"`
	Timeout            string                           `json:"timeout"`
	Secret             string                           `json:"-"`
}

func (LocalCheckoutConfig) String() string   { return "[private local checkout configuration]" }
func (LocalCheckoutConfig) GoString() string { return "[private local checkout configuration]" }
func (c *LocalCheckoutConfig) provider() (*payment.ExactPlatega, error) {
	if c == nil || c.Live || c.LiveReadOnly || c.Capabilities.Scope != "synthetic" || c.Capabilities.Merchant != payment.LocalSimulatorMerchant || c.ReturnOrigin == "" {
		return nil, ErrStartup
	}
	timeout, err := time.ParseDuration(c.Timeout)
	if err != nil {
		return nil, ErrStartup
	}
	p, err := payment.NewExactPlatega(payment.ExactConfig{Endpoint: c.Endpoint, MerchantID: payment.LocalSimulatorMerchant, Secret: c.Secret, Fixture: true, Capabilities: launchMerchantCapabilities(c.Capabilities), OrderReturnOrigin: c.ReturnOrigin, AllowedReturnOrigins: []string{c.ReturnOrigin}, CurrentPayloadKey: c.PayloadKeyID, PayloadKeys: c.PayloadKeys, Timeout: timeout})
	if err != nil {
		return nil, ErrStartup
	}
	return p, nil
}

func (c *LocalCheckoutConfig) liveProvider(cfg *config.Config, customerEmail func(context.Context, string) (string, error)) (*payment.ExactPlatega, error) {
	if c == nil || !c.Live || c.LiveReadOnly || cfg == nil || !payment.OfficialPlategaAPIEndpoint(c.Endpoint) ||
		c.Capabilities.Merchant != cfg.PlategaMID || cfg.PlategaSecret == "" || c.ReturnOrigin == "" || customerEmail == nil ||
		c.Capabilities.CheckExternalCheckout() != "verified_external_checkout" {
		return nil, ErrStartup
	}
	timeout, err := time.ParseDuration(c.Timeout)
	if err != nil {
		return nil, ErrStartup
	}
	return payment.NewExactPlatega(payment.ExactConfig{Endpoint: c.Endpoint, MerchantID: cfg.PlategaMID, Secret: cfg.PlategaSecret, LiveOperationsAuthorized: true, LiveReadOnlyAuthorized: true, Capabilities: c.Capabilities, OrderReturnOrigin: c.ReturnOrigin, AllowedReturnOrigins: []string{c.ReturnOrigin}, CurrentPayloadKey: c.PayloadKeyID, PayloadKeys: c.PayloadKeys, Timeout: timeout, CustomerEmail: customerEmail})
}

// Explicit opt-in only permits authenticated reads for existing, signed Fusion
// attempts. It cannot create invoices or enable purchase routes.
func (c *LocalCheckoutConfig) readOnlyProvider(cfg *config.Config) (*payment.ExactPlatega, error) {
	if c == nil || !c.LiveReadOnly || cfg == nil || !payment.OfficialPlategaAPIEndpoint(c.Endpoint) || c.Capabilities.Scope != "live_read_only" || c.Capabilities.Provider != "platega" || c.Capabilities.Currency != "RUB" || c.Capabilities.Merchant != cfg.PlategaMID || cfg.PlategaSecret == "" {
		return nil, ErrStartup
	}
	timeout, err := time.ParseDuration(c.Timeout)
	if err != nil {
		return nil, ErrStartup
	}
	p, err := payment.NewExactPlatega(payment.ExactConfig{Endpoint: c.Endpoint, MerchantID: cfg.PlategaMID, Secret: cfg.PlategaSecret, LiveReadOnlyAuthorized: true, Capabilities: c.Capabilities, CurrentPayloadKey: c.PayloadKeyID, PayloadKeys: c.PayloadKeys, Timeout: timeout})
	if err != nil {
		return nil, ErrStartup
	}
	return p, nil
}

// Launch rules restrict configured capabilities to the approved bounds.
func launchMerchantCapabilities(c integration.MerchantCapabilities) integration.MerchantCapabilities {
	c.ManualReviewMissingID = true
	if c.MinimumMinor.Known && c.MinimumMinor.Value < 100 {
		c.MinimumMinor.Value = 100
	}
	if c.MaximumMinor.Known && c.MaximumMinor.Value > 100000000 {
		c.MaximumMinor.Value = 100000000
	}
	return c
}
