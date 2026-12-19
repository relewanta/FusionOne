// Package r1profile assembles explicit candidate application profiles. It never
// starts main, a bot, a payment provider or a background loop on construction.
package r1profile

import (
	"context"
	"database/sql"
	"errors"
	"remnawave-fusion/internal/cron"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/catalog"
	"remnawave-fusion/internal/http/admin"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/service"
	"time"
)

type SourceConfig struct {
	Sessions                *Sessions
	Operations              v1candidate.OwnerOperationPorts
	Sales                   *v1candidate.SalesStore
	Devices                 *v1candidate.DeviceAdmissionStore
	CredentialAuthority     v1candidate.CredentialAuthority
	CredentialProvisioner   v1candidate.CredentialProvisioner
	Checkout                *v1candidate.Checkout
	Recovery                *v1candidate.RecoveryWorker
	Exhaustion              *v1candidate.ExhaustionQueue
	NotificationPreferences service.ExhaustionPreferences
	Notifier                notifier.Notifier
	NotificationApproval    service.ExhaustionApproval
	NotificationBatch       int
	NotificationTimeout     time.Duration
	TopupURL                string
	Subscription            *service.UnifiedSubscriptionService
	SubscriptionTokens      service.R1SubscriptionTokenOwner
	SubscriptionTarget      service.R1SubscriptionTarget
	Allocator               *v1candidate.PeriodAllocator
	Drafts                  *v1candidate.DraftStore
	Queue                   *v1candidate.VPNQueue
	Transitions             *v1candidate.TransitionProcessor
	Authority               v1candidate.BenefitRuntimeAuthority
	OwnerAuthority          v1candidate.OwnerSourceAuthority
	PromoAuthority          v1candidate.PromoAuthority
	WorkerID                string
	Retry, PreviewTTL       time.Duration
	PreviewCapacity         int
	Now                     func() time.Time
	User                    *service.UserService
	Owner                   *admin.Handler
}
type Sources struct {
	Metrics      *v1candidate.VPNQueue
	Devices      *v1candidate.DeviceAdmissionStore
	Credentials  *v1candidate.CredentialRevoke
	Quotes       *v1candidate.PurchaseQuotes
	Orders       *v1candidate.OrderReads
	Subscription *service.UnifiedSubscriptionService
	Runtime      *v1candidate.BenefitRuntime
	Onboarding   *service.OnboardingService
	Benefit      *service.BenefitService
	User         *service.UserService
	VPN          *service.VPNService
	Automation   service.IAutomationService
	Owner        *admin.Handler
	Scheduler    *cron.Scheduler
}
type ownerAuthority struct {
	base    v1candidate.OwnerSourceAuthority
	runtime *v1candidate.BenefitRuntime
}

func (a ownerAuthority) AuthorizeOwnerSource(ctx context.Context, tx *sql.Tx, p actor.Principal, c v1candidate.OwnerSourceCommand, policy catalog.ServerPolicy) error {
	if err := a.base.AuthorizeOwnerSource(ctx, tx, p, c, policy); err != nil {
		return err
	}
	if c.Days > 0 {
		return a.runtime.AuthorizeConsent(ctx, tx, c.OwnerID)
	}
	return nil
}

type promoAuthority struct {
	base    v1candidate.PromoAuthority
	runtime *v1candidate.BenefitRuntime
}

func (a promoAuthority) AuthorizePromo(ctx context.Context, tx *sql.Tx, p actor.Principal, owner string, rev int64, code string) error {
	if err := a.base.AuthorizePromo(ctx, tx, p, owner, rev, code); err != nil {
		return err
	}
	return a.runtime.AuthorizeConsent(ctx, tx, owner)
}

type configuredOwner struct{ *v1candidate.OwnerSources }

func (s configuredOwner) Grant(ctx context.Context, c v1candidate.OwnerSourceCommand, _ catalog.ServerPolicy) (v1candidate.PeriodTerms, error) {
	return s.GrantConfigured(ctx, c)
}
func NewSources(c SourceConfig) (*Sources, error) {
	if c.Sessions != nil && (c.Now == nil || !c.Queue.UsesRestoreReader(c.Sessions.Reader)) {
		return nil, errors.New("coherent_r1_restore_profile_required")
	}
	if c.Allocator == nil || c.Queue == nil || c.Transitions == nil || !c.Transitions.OwnsQueue(c.Queue) || c.OwnerAuthority == nil || c.PromoAuthority == nil || c.User == nil || c.Owner == nil {
		return nil, errors.New("coherent_r1_source_profile_required")
	}
	if c.Devices != nil && !c.Devices.OwnsAllocator(c.Allocator) {
		return nil, errors.New("coherent_r1_device_registry_required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	runtime, err := v1candidate.NewLegalBenefitRuntime(ctx, c.Allocator, c.Authority, c.WorkerID, c.Retry)
	if err != nil {
		return nil, err
	}
	if !runtime.OwnsQueue(c.Queue) {
		return nil, errors.New("coherent_r1_source_queue_required")
	}
	owner, err := v1candidate.NewOwnerSources(c.Allocator, ownerAuthority{c.OwnerAuthority, runtime}, c.PreviewTTL)
	if err != nil {
		return nil, err
	}
	// Configured grant resolves current/replayed policy INSIDE its transaction.
	// The transport's legacy policy argument is deliberately unused by this port.
	transport, err := admin.NewOwnerSourcesHTTP(configuredOwner{owner}, func(context.Context, string) (catalog.ServerPolicy, error) { return catalog.ServerPolicy{}, nil }, c.Now, c.PreviewTTL, c.PreviewCapacity)
	if err != nil {
		return nil, err
	}
	handler, err := c.Owner.WithR1OwnerSources(transport)
	if err != nil {
		return nil, err
	}
	onboarding, err := service.NewR1OnboardingService(runtime)
	if err != nil {
		return nil, err
	}
	benefit, err := service.NewR1BenefitService(runtime.Benefits())
	if err != nil {
		return nil, err
	}
	vpn, err := service.NewR1VPNService(c.Allocator)
	if err != nil {
		return nil, err
	}
	scheduler := cron.NewScheduler(nil, nil, nil, nil, nil)
	if err = scheduler.SetR1Transitions(c.Transitions, c.Queue); err != nil {
		return nil, err
	}
	if c.Sessions != nil {
		if err = scheduler.SetR1RestoreSessions(c.Sessions.Reader, c.Sessions.now); err != nil {
			return nil, err
		}
		if c.CredentialProvisioner == nil {
			return nil, errors.New("coherent_r1_initial_provisioner_required")
		}
		initial, e := v1candidate.NewInitialProvisioner(c.Queue, c.CredentialProvisioner, c.Sessions.Reader)
		if e != nil {
			return nil, e
		}
		if err = scheduler.SetR1InitialProvisioning(initial); err != nil {
			return nil, err
		}
	}
	if c.Recovery != nil {
		if err = scheduler.SetR1Recovery(c.Recovery); err != nil {
			return nil, err
		}
	} else if err = scheduler.SetR1SourceOnly(c.Transitions); err != nil {
		return nil, err
	}
	if c.Exhaustion != nil {
		if c.Recovery == nil || !c.Exhaustion.OwnsQueue(c.Queue) {
			return nil, errors.New("coherent_r1_exhaustion_required")
		}
		delivery, e := service.NewExhaustionDelivery(c.Exhaustion, c.NotificationPreferences, c.Notifier, c.NotificationApproval, c.WorkerID, c.NotificationBatch, c.NotificationTimeout, c.TopupURL)
		if e != nil {
			return nil, e
		}
		if err = scheduler.SetR1Notifications(delivery.Tick); err != nil {
			return nil, err
		}
	} else if c.Notifier != nil || c.NotificationPreferences != nil || c.NotificationApproval != nil {
		return nil, errors.New("coherent_r1_exhaustion_required")
	}
	if err = scheduler.SetR1Benefits(runtime); err != nil {
		return nil, err
	}
	// Last fallible binding: NewPromoStore attaches to this exact DraftStore and
	// refuses an already-bound/mismatched store, avoiding a second pricing journal.
	promos, err := v1candidate.NewPromoStore(c.Drafts, c.Allocator, promoAuthority{c.PromoAuthority, runtime})
	if err != nil {
		return nil, err
	}
	user, err := c.User.WithR1Promos(promos)
	if err != nil {
		return nil, err
	}
	var subscription *service.UnifiedSubscriptionService
	if c.Subscription != nil || c.SubscriptionTokens != nil || c.SubscriptionTarget != nil {
		if c.Subscription == nil {
			return nil, errors.New("coherent_r1_subscription_profile_required")
		}
		subscription, err = c.Subscription.WithR1Feed(c.Queue, c.SubscriptionTokens, c.SubscriptionTarget, c.Now)
		if err != nil {
			return nil, err
		}
	}
	reads, err := v1candidate.NewOrderReads(c.Allocator, c.Drafts)
	if err != nil {
		return nil, err
	}
	quotes, err := v1candidate.NewPurchaseQuotes(reads)
	if err != nil {
		return nil, err
	}
	if c.Checkout != nil {
		quotes, err = quotes.WithCheckout(c.Checkout)
		if err != nil {
			return nil, err
		}
	}
	var credentials *v1candidate.CredentialRevoke
	if c.CredentialAuthority != nil {
		credentials, err = v1candidate.NewCredentialRevoke(c.Queue, c.CredentialAuthority)
		if err != nil {
			return nil, err
		}
		if c.Sessions != nil {
			credentials, err = credentials.WithR1Restrictions(c.Sessions.journal, c.Sessions.Reader)
			if err != nil {
				return nil, err
			}
		}
		if c.CredentialProvisioner != nil {
			credentials, err = credentials.WithProvisioner(c.CredentialProvisioner)
			if err != nil {
				return nil, err
			}
		}
	} else if c.CredentialProvisioner != nil {
		return nil, errors.New("credential_authority_required")
	}
	if c.Sales != nil {
		ops, e := v1candidate.NewOwnerOperations(reads, c.Sales)
		if e != nil {
			return nil, e
		}
		ports := c.Operations
		if ports.Credentials != nil && ports.Credentials != credentials {
			return nil, errors.New("coherent_r1_operation_credentials_required")
		}
		ports.Credentials = credentials
		ops, e = ops.WithCommands(ports)
		if e != nil {
			return nil, e
		}
		handler, e = handler.WithR1Operations(ops)
		if e != nil {
			return nil, e
		}
	} else if c.Operations.Resolver != nil || c.Operations.Refunds != nil || c.Operations.RefundBenefits != nil || c.Operations.Credentials != nil || c.Operations.Counter != nil {
		return nil, errors.New("canonical_sales_authority_required")
	}
	return &Sources{Metrics: c.Queue, Devices: c.Devices, Credentials: credentials, Quotes: quotes, Orders: reads, Subscription: subscription, Runtime: runtime, Onboarding: onboarding, Benefit: benefit, User: user, VPN: vpn, Automation: runtime, Owner: handler, Scheduler: scheduler}, nil
}
