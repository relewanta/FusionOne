package cron

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

const (
	bypassSyncInterval = 10 * time.Second
	bypassSweepTimeout = 25 * time.Second
	bypassSyncWorkers  = 4
	bypassSyncBatch    = 200
)

// Independent loops keep subscription scans, payments, automations and Telegram
// latency out of the traffic enforcement path. A native panel quota stays in place.
func (s *Scheduler) bypassLoop(notifications bool) {
	ticker := time.NewTicker(bypassSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopChan:
			return
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), bypassSweepTimeout)
		job := "bypass_sync_fast"
		if notifications {
			job = "bypass_exhaustion_notifications"
		}
		s.withBypassLease(ctx, job, func() {
			if s.repo == nil || s.services == nil || s.services.Bypass == nil {
				return
			}
			var err error
			if notifications {
				err = s.services.Bypass.DeliverExhaustionNotifications(ctx)
			} else {
				err = syncBypassAccounts(ctx, s.repo, s.services.Bypass)
			}
			if err != nil {
				slog.Warn("Bypass background job pending", "job", job, "error", err)
			}
		})
		cancel()
		select {
		case <-s.stopChan:
			return
		case <-ticker.C:
		}
	}
}

// A stale owner must never delete a newer replica's lock after its lease expires.
func (s *Scheduler) withBypassLease(ctx context.Context, key string, run func()) {
	if s.redis == nil {
		run()
		return
	}
	token := uuid.NewString()
	key = "cron_lock:" + key
	locked, err := s.redis.SetNX(ctx, key, token, bypassSweepTimeout+10*time.Second).Result()
	if err != nil || !locked {
		return
	}
	defer func() {
		release, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.redis.Eval(release, `if redis.call('get',KEYS[1]) == ARGV[1] then return redis.call('del',KEYS[1]) else return 0 end`, []string{key}, token).Err()
	}()
	run()
}

// 200 is a page size, not a per-minute cap. Each attempted account falls out of
// this sweep's fixed cutoff; further pages proceed even after individual failures.
func syncBypassAccounts(ctx context.Context, repo *repository.Repository, bypass service.IBypassService) error {
	before := time.Now().Add(-bypassSyncInterval)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		ids, err := repo.Bypass.AccountsDueForSync(ctx, before, bypassSyncBatch)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		jobs := make(chan uuid.UUID, len(ids))
		for _, id := range ids {
			jobs <- id
		}
		close(jobs)
		var wg sync.WaitGroup
		var mu sync.Mutex
		var attemptErr error
		for i := 0; i < min(bypassSyncWorkers, len(ids)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for id := range jobs {
					if ctx.Err() != nil {
						return
					}
					if err := repo.Bypass.MarkSyncAttempt(ctx, id); err != nil {
						mu.Lock()
						if attemptErr == nil {
							attemptErr = err
						}
						mu.Unlock()
						continue
					}
					if err := bypass.Sync(ctx, id); err != nil {
						slog.Warn("Bypass sync pending", "user_id", id, "error", err)
					}
				}
			}()
		}
		wg.Wait()
		if attemptErr != nil {
			return attemptErr
		}
	}
}
