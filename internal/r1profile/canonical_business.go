package r1profile

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/domain/orderdraft"
	"remnawave-fusion/internal/http/web"
	"remnawave-fusion/internal/httputil"
	"remnawave-fusion/internal/middleware"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/recovery"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

// Platega accepts Telegram buyers by their stable numeric sender ID in the
// documented telegram.org form. Prefer a verified email when one is linked.
func plategaCustomerEmail(identity v1candidate.Identity) (string, error) {
	if identity.Email.Valid {
		return v1candidate.CanonicalEmail(identity.Email.String)
	}
	if identity.TelegramID.Valid && identity.TelegramID.Int64 > 0 {
		return v1candidate.CanonicalEmail(strconv.FormatInt(identity.TelegramID.Int64, 10) + "@telegram.org")
	}
	return "", payment.ErrCustomerEmailRequired
}

// Quote policy is explicit operator configuration. Unknown native/PSP limits
// stay unknown; wiring this boundary never publishes tariffs or opens payments.
type BusinessConfig struct {
	Publication            *PublicationConfig   `json:"publication,omitempty"`
	ApprovedLegal          *LegalApproval       `json:"approved_legal,omitempty"`
	QuoteTTL               string               `json:"quote_ttl"`
	Limits                 orderdraft.Limits    `json:"limits"`
	DataPolicyRef          string               `json:"data_policy_ref"`
	Checkout               *LocalCheckoutConfig `json:"checkout,omitempty"`
	StockCredentialReissue bool                 `json:"stock_credential_reissue,omitempty"`
}

func parseBusinessConfig(raw string) (*BusinessConfig, error) {
	if raw == "" {
		return nil, nil
	}
	if recovery.ValidateJSONStructure([]byte(raw)) != nil {
		return nil, ErrStartup
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	var c BusinessConfig
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF {
		return nil, ErrStartup
	}
	ttl, err := time.ParseDuration(c.QuoteTTL)
	if err != nil || ttl <= 0 || ttl%time.Microsecond != 0 || c.DataPolicyRef == "" {
		return nil, ErrStartup
	}
	return &c, nil
}

// Only GetByID is exposed to these existing HTTP handlers. No legacy user SQL
// or mutable email lookup can be reached through the canonical serving profile.
type businessUsers struct {
	repository.UserRepository
	identities *v1candidate.Identities
}

func (u businessUsers) GetByID(ctx context.Context, id uuid.UUID) (*repository.User, error) {
	v, err := u.identities.ByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return &repository.User{ID: v.ID}, nil
}

func (s *CanonicalIngress) bindBusiness(ctx context.Context, c *BusinessConfig) error {
	configured := c != nil
	if !configured {
		// The draft store also serves canonical reads. No limits are assumed
		// and no draft is admitted by the HTTP ingress in this configuration.
		c = &BusinessConfig{QuoteTTL: defaultQuoteTTL}
	}
	if c.ApprovedLegal != nil {
		var err error
		s.legalPublisher, err = v1candidate.NewLegalArchive(ctx, s.security.DB(), func() time.Time { return s.c.Now().UTC().Truncate(time.Microsecond) }, canonicalApprovedLegalAuthority{approval: *c.ApprovedLegal})
		if err != nil {
			return ErrStartup
		}
	}
	// A production checkout must also run receipt reconciliation and provide
	// the existing signed-reference export recovery path for unknown creates.
	if c.Checkout != nil && c.Checkout.Live && (c.Checkout.Workers == nil || !c.Checkout.ExportRecovery) {
		return ErrStartup
	}
	// Publication cannot claim a lower minimum than the configured merchant.
	if c.Publication != nil && c.Publication.MinimumMinor != nil && c.Checkout != nil {
		capabilities := c.Checkout.Capabilities
		if !c.Checkout.LiveReadOnly {
			capabilities = launchMerchantCapabilities(capabilities)
		}
		if !capabilities.MinimumMinor.Known || *c.Publication.MinimumMinor < capabilities.MinimumMinor.Value {
			return ErrStartup
		}
	}
	if configured && (s.c.AttemptEvidence != nil || s.c.RefundEvidence != nil) && c.Checkout == nil {
		return ErrStartup
	}
	if c.Checkout != nil && c.Checkout.ExportRecovery && (s.c.AttemptEvidence != nil || (!s.c.SnapshotRestore && s.c.Guard == nil)) {
		return ErrStartup
	}
	if c.Checkout != nil && c.Checkout.RefundConfirmation && (!c.Checkout.LiveReadOnly || s.c.RefundEvidence != nil) {
		return ErrStartup
	}
	s.quoteDefaults = quoteSettings{TTL: c.QuoteTTL, Limits: c.Limits, DataPolicyRef: c.DataPolicyRef}
	// Narrow known capabilities by the owner launch cap; never prove unknown ones.
	owned := *c
	owned.Limits = launchLimits(c.Limits)
	c = &owned
	quoteConfigured := configured && c.DataPolicyRef != ""
	ttl, err := time.ParseDuration(c.QuoteTTL)
	if err != nil {
		return ErrStartup
	}
	drafts, err := v1candidate.NewConsentedDraftStore(ctx, s.security.DB(), v1candidate.DraftPolicy{TTL: ttl, Limits: c.Limits, DataPolicyRef: c.DataPolicyRef}, s.c.Now)
	if err != nil {
		return ErrStartup
	}
	promos, err := v1candidate.NewPromoStore(drafts, s.allocator, canonicalPromoAuthority{now: s.c.Now})
	if err != nil {
		return ErrStartup
	}
	s.promos, err = service.NewUserService(s.c.Config, nil, nil).WithR1Promos(promos)
	if err != nil {
		return ErrStartup
	}
	reads, err := v1candidate.NewOrderReads(s.allocator, drafts)
	if err != nil {
		return ErrStartup
	}
	quotes, err := v1candidate.NewPurchaseQuotes(reads)
	if err != nil {
		return ErrStartup
	}
	// Snapshot mode needs no external capsule. Verified provider capabilities,
	// sales/auth/quote fences and durable attempt idempotency stay mandatory.
	var journal *v1candidate.AttemptJournal
	var provider *payment.ExactPlatega
	if c.Checkout != nil {
		if c.Checkout.Live {
			provider, err = c.Checkout.liveProvider(s.c.Config, func(ctx context.Context, owner string) (string, error) {
				id, e := uuid.Parse(owner)
				if e != nil {
					return "", v1candidate.ErrIdentity
				}
				identity, e := s.users.ByID(ctx, id)
				if e != nil {
					return "", v1candidate.ErrIdentity
				}
				return plategaCustomerEmail(identity)
			})
		} else if c.Checkout.LiveReadOnly {
			provider, err = c.Checkout.readOnlyProvider(s.c.Config)
		} else {
			provider, err = c.Checkout.provider()
		}
		if err != nil {
			return ErrStartup
		}
		journal, err = v1candidate.NewAttemptJournal(drafts)
		if err != nil {
			return ErrStartup
		}
		if err = s.bindFinance(ctx, journal, provider, c.Checkout.Workers); err != nil {
			return err
		}
		// Keep receipt reconciliation independent of native provisioning.
		// Live admission requires the native feed boundary used by sales resume.
		if quoteConfigured && !c.Checkout.LiveReadOnly && (!c.Checkout.Live || s.nativeFeed) && (s.c.SnapshotRestore || s.c.Guard != nil) {
			var checkout *v1candidate.Checkout
			if s.c.SnapshotRestore {
				checkout, err = v1candidate.NewSnapshotCheckout(journal, provider)
			} else {
				checkout, err = v1candidate.NewCheckout(journal, s.c.Guard, provider)
			}
			if err != nil {
				return ErrStartup
			}
			quotes, err = quotes.WithCheckout(checkout)
			if err != nil {
				return ErrStartup
			}
		}
	}
	repo := &repository.Repository{User: businessUsers{identities: s.users}}
	h := web.NewHandler(s.c.Config, repo, nil, nil, nil, s.c.State, nil, nil, nil)
	links := service.NewAccountLinkService(repo, s.c.State, nil, nil)
	h, err = h.WithR1AccountLinkSessions(s.reader, links, s.c.Now)
	if err != nil {
		return ErrStartup
	}
	h.SetR1Orders(reads)
	h.SetR1PurchaseQuotes(quotes)
	// The allocator owns one registry. Preserve it when adding checkout to
	// the ingress during startup.
	if s.devices == nil {
		s.deviceAuthority = &canonicalDeviceOwner{}
		s.devices, err = v1candidate.NewDeviceAdmissionStore(s.allocator, s.deviceAuthority)
		if err != nil {
			return ErrStartup
		}
	}
	s.deviceAuthority.feed = s.nativeFeed
	if err := h.SetR1Devices(s.allocator, s.devices); err != nil {
		return ErrStartup
	}
	s.business = h
	s.orders = reads
	s.quoteConfigured = quoteConfigured
	if !configured {
		return nil // Keep the existing read-only canonical owner operations port.
	}
	sales, err := v1candidate.NewSalesStore(s.security.DB(), s.c.Now, canonicalTestSalesAuthority{policy: c, native: s.nativeFeed && quotes.PaymentsBound(), config: s.c.Config})
	if err != nil {
		return ErrStartup
	}
	h.SetR1Sales(sales)
	operations, err := v1candidate.NewOwnerOperations(reads, sales)
	if err != nil {
		return ErrStartup
	}
	ports := v1candidate.OwnerOperationPorts{Credentials: s.credentials, NativeQueue: s.c.NativeQueue}
	ports.RefundBenefits, err = v1candidate.NewRefundBenefits(s.allocator, canonicalRefundBenefitAuthority{})
	if err != nil {
		return ErrStartup
	}
	if journal != nil {
		refundEvidence := s.c.RefundEvidence
		if c.Checkout.RefundConfirmation {
			refundEvidence, err = v1candidate.NewProviderRefundEvidence(journal, provider)
			if err != nil {
				return ErrStartup
			}
		}
		ports.Refunds, err = v1candidate.NewRefundStore(journal, canonicalRefundAuthority{evidence: refundEvidence})
		if err != nil {
			return ErrStartup
		}
		ports.RefundRequestsOnly = refundEvidence == nil
	}
	evidence := s.c.AttemptEvidence
	if c.Checkout != nil && c.Checkout.ExportRecovery {
		evidence, err = v1candidate.NewProviderAttemptExportEvidence(provider, s.c.Now)
		if err != nil {
			return ErrStartup
		}
	}
	if evidence != nil {
		var resolver *v1candidate.AttemptResolver
		if s.c.SnapshotRestore {
			resolver, err = v1candidate.NewSnapshotAttemptResolver(journal, canonicalOwnerReadAuthority{}, evidence)
		} else {
			resolver, err = v1candidate.NewAttemptResolver(journal, s.c.Guard, canonicalOwnerReadAuthority{}, evidence)
		}
		if err != nil {
			return ErrStartup
		}
		ports.Resolver = resolver
	}
	operations, err = operations.WithCommands(ports)
	if err != nil {
		return ErrStartup
	}
	s.admin, err = s.admin.WithR1Operations(operations)
	if err != nil {
		return ErrStartup
	}
	s.publisher, err = v1candidate.NewCatalogPublisher(ctx, s.security.DB(), s.c.Now, canonicalPublicationAuthority{config: c.Publication, limits: c.Limits})
	if err != nil {
		return ErrStartup
	}
	return nil
}

func (s *CanonicalIngress) quoteOrder(w http.ResponseWriter, r *http.Request) {
	if !s.quoteConfigured {
		httputil.RespondError(w, http.StatusServiceUnavailable, "quote_policy_unavailable")
		return
	}
	s.business.HandleR1Quote(w, r)
}

func (s *CanonicalIngress) businessUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("user_token")
		if err != nil {
			unauthorized(w)
			return
		}
		_, claims, err := s.user(r.Context(), cookie.Value)
		if err != nil {
			unauthorized(w)
			return
		}
		ctx := v1candidate.WithPurchaseEpoch(r.Context(), claims.RestoreEpoch)
		ctx = context.WithValue(ctx, middleware.UserClaimsContextKey, claims)
		next(w, r.WithContext(ctx))
	}
}

func launchLimits(limits orderdraft.Limits) orderdraft.Limits {
	if limits.DeviceMaximumKnown && limits.DeviceMaximum > catalog.MaximumDevices {
		limits.DeviceMaximum = catalog.MaximumDevices
	}
	if limits.PSPMaximumKnown && limits.PSPMaximumMinor > 100000000 {
		limits.PSPMaximumMinor = 100000000
	}
	return limits
}

// Report verified quote constraints separately from base runtime readiness.
func businessCapabilitiesKnown(c *BusinessConfig) bool {
	if c == nil || c.DataPolicyRef == "" {
		return false
	}
	l := launchLimits(c.Limits)
	return l.DeviceMaximumKnown && l.PSPMaximumKnown && l.DeviceMaximum >= 3 && l.PSPMaximumMinor > 0 && l.DeviceEvidenceRef != "" && l.PSPEvidenceRef != ""
}
