package cron

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/db/v1candidate"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
	"remnawave-fusion/internal/state"
	"remnawave-fusion/internal/worker"
)

type Scheduler struct {
	lifecycleMu     sync.Mutex
	stopOnce        sync.Once
	r1Root          context.Context
	r1Cancel        context.CancelFunc
	r1Done          chan struct{}
	r1Started       bool
	logs            *logger.ManagedLogs
	r1VPN           func(context.Context) error
	r1Queue         *v1candidate.VPNQueue
	r1Recovery      bool
	r1InboundSafety func(context.Context) error
	r1Notifications func(context.Context) error
	r1Finance       func(context.Context) error
	r1SupportFiles  func(context.Context) error
	r1RestoreCheck  func(context.Context) error
	r1Benefits      *v1candidate.BenefitRuntime
	r1Provision     func(context.Context) error
	r1Quota         func(context.Context) error
	cfg             *config.Config
	repo            *repository.Repository
	services        *service.Services
	redis           *redis.Client
	asynq           *asynq.Client
	stopChan        chan struct{}
}

func NewScheduler(cfg *config.Config, repo *repository.Repository, services *service.Services, redisClient *redis.Client, asynqClient *asynq.Client) *Scheduler {
	return &Scheduler{
		cfg:      cfg,
		repo:     repo,
		services: services,
		redis:    redisClient,
		asynq:    asynqClient,
		stopChan: make(chan struct{}),
	}
}

func (s *Scheduler) SetManagedLogs(logs *logger.ManagedLogs) { s.logs = logs }

func (s *Scheduler) Start() {
	if s.r1VPN != nil {
		_ = s.StartR1(context.Background())
		return
	} // Explicit profile only.

	go s.notificationLoop()
	go s.supportLoop()
	go s.vpnLoop()
	go s.trialLoop()
	go s.bypassLoop(false)
	go s.bypassLoop(true)
	ticker := time.NewTicker(1 * time.Minute)
	go func() {
		for {
			select {
			case <-ticker.C:
				s.runJobs()
			case <-s.stopChan:
				ticker.Stop()
				return
			}
		}
	}()
}

func (s *Scheduler) Stop() {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	if s.r1Cancel != nil {
		s.r1Cancel()
	}
	s.stopOnce.Do(func() { close(s.stopChan) })
}

func (s *Scheduler) runJobs() {
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	if s.logs != nil {
		if _, err := s.logs.Prune(); err != nil {
			slog.Error("Private log expiry unavailable")
		}
		if s.repo != nil {
			if err := s.repo.ExpireDiagnosticAudit(ctx); err != nil {
				slog.Error("Administrative log expiry unavailable")
			}
		}
	}
	if s.repo != nil {
		_ = s.repo.MaintainEphemeralState(ctx)
		if _, err := s.repo.PurgeExpiredActivity(ctx, time.Now()); err != nil {
			slog.Warn("Activity retention cleanup unavailable")
		}
	}

	if release, ok := state.AcquireLease(ctx, s.redis, "cron_lock:check_subscriptions", 5*time.Minute); ok {
		s.processSubscriptions(ctx)
		release()
	}
	if release, ok := state.AcquireLease(ctx, s.redis, "cron_lock:clean_support_media", 1*time.Hour); ok {
		s.cleanSupportMedia(ctx)
		release()
	}
	if s.asynq != nil {
		_, _ = s.asynq.EnqueueContext(ctx, asynq.NewTask(worker.TaskReconcilePayments, nil), asynq.Unique(2*time.Minute), asynq.Timeout(2*time.Minute), asynq.MaxRetry(1))
	}
	if release, ok := state.AcquireLease(ctx, s.redis, "cron_lock:check_stuck_payments", 5*time.Minute); ok {
		s.checkStuckPayments(ctx)
		release()
	}

	// Запускаем обработку автоматизаций раз в час
	if time.Now().UTC().Minute() == 0 {
		if release, ok := state.AcquireLease(ctx, s.redis, "cron_lock:process_automations", 55*time.Minute); ok {
			_ = s.services.Automation.ProcessAutomations(ctx)
			release()
		}
	}
}

func (s *Scheduler) processSubscriptions(ctx context.Context) {
	if s.repo == nil {
		return
	}
	if err := s.repo.QueueCustomerNotifications(ctx); err != nil {
		slog.Warn("Customer notifications could not be queued", "error", err)
	}
}

func (s *Scheduler) checkStuckPayments(ctx context.Context) {
	if s.repo == nil || s.asynq == nil {
		return
	}
	// Платежи, находящиеся в статусе "paid" больше двух минут, вероятнее всего отвалились на этапе Asynq Enqueue
	stuck, err := s.repo.Payment.GetStuckPayments(ctx, 2*time.Minute)
	if err != nil || len(stuck) == 0 {
		return
	}

	for _, p := range stuck {
		task, err := worker.PurchaseTask(&p)
		if err != nil {
			continue
		}
		_, _ = s.asynq.EnqueueContext(ctx, task)
	}

}

func (s *Scheduler) cleanSupportMedia(ctx context.Context) {
	if s.asynq != nil {
		_, _ = s.asynq.EnqueueContext(ctx, asynq.NewTask(worker.TaskCleanSupportMedia, nil), asynq.MaxRetry(2), asynq.Timeout(10*time.Minute))
	}
}
