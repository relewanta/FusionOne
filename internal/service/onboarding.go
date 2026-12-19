package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/repository"
)

var ErrDocumentsUnavailable = errors.New("документы сервиса пока не опубликованы; обратитесь в поддержку")
var ErrLegalVersionChanged = errors.New("условия обновились; ознакомьтесь с новой редакцией")

type CanonicalOnboarding interface {
	Accept(context.Context, uuid.UUID, string, string) error
}
type OnboardingService struct {
	r1            CanonicalOnboarding
	repo          *repository.Repository
	cfg           *config.Config
	trialRequests chan struct{}
}

func NewOnboardingService(repo *repository.Repository, cfg *config.Config) *OnboardingService {
	return &OnboardingService{repo: repo, cfg: cfg, trialRequests: make(chan struct{}, 1)}
}

// Explicit startup profile, without legacy consent/pending writers.
func NewR1OnboardingService(port CanonicalOnboarding) (*OnboardingService, error) {
	if port == nil {
		return nil, errors.New("r1_onboarding_port_required")
	}
	return &OnboardingService{r1: port, trialRequests: make(chan struct{}, 1)}, nil
}
func (s *OnboardingService) Accept(ctx context.Context, id uuid.UUID, version, source string) error {
	if s.r1 != nil {
		if err := s.r1.Accept(ctx, id, version, source); err != nil {
			return err
		}
		select {
		case s.trialRequests <- struct{}{}:
		default:
		}
		return nil
	}
	st, err := repository.LoadSettings(ctx, s.repo.Settings, s.cfg)
	if err != nil {
		return err
	}
	if !st.DocumentsReady() {
		return ErrDocumentsUnavailable
	}
	if version != st.LegalVersion() {
		return ErrLegalVersionChanged
	}
	days := 0
	if st.TrialEnabled {
		days = st.TrialDays
	}
	if err := s.repo.RecordLegalAcceptance(ctx, id, version, source, map[string]string{"terms": st.TermsUrl, "rules": st.RulesUrl, "privacy": st.PrivacyUrl, "revision": st.LegalRevision}, days, st.TrialDevices, int64(st.TrialBypassGB)*1000000000); err != nil {
		return err
	}
	// Wake only after commit. The durable queue remains authoritative; a full
	// channel coalesces wakeups and never blocks the request or loses a trial.
	select {
	case s.trialRequests <- struct{}{}:
	default:
	}
	return nil
}

// TrialRequests wakes the local worker; persisted requests survive restarts.
func (s *OnboardingService) TrialRequests() <-chan struct{} { return s.trialRequests }
