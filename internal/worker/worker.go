package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"remnawave-fusion/internal/domain/actor"
	"time"

	remapi "github.com/Jolymmiles/remnawave-api-go/v3/api"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	tele "gopkg.in/telebot.v3"

	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/logger"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/service"
)

const (
	TaskMailingProcess    = "mailing:process"
	TaskMailingSend       = "mailing:send"
	TaskFulfillPurchase   = "billing:fulfill_purchase"
	TaskCleanSupportMedia = "support:clean_media"
)

type FulfillPurchasePayload struct {
	UserID        uuid.UUID `json:"user_id"`
	TargetType    string    `json:"target_type"`
	TargetID      string    `json:"target_id"`
	DevicesCount  int       `json:"devices_count"`
	TransactionID string    `json:"transaction_id"`
}

type MailingSendPayload struct {
	MailingID   int       `json:"mailing_id"`
	UserID      uuid.UUID `json:"user_id"`
	TelegramID  int64     `json:"telegram_id,omitempty"`
	Email       string    `json:"email,omitempty"`
	TextContent string    `json:"text_content"`
	MediaType   string    `json:"media_type"`
	MediaFileID string    `json:"media_file_id"`
	ReplyMarkup string    `json:"reply_markup"`
}

func HandleMailingTask(repo *repository.Repository, asynqClient *asynq.Client) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var payload struct {
			MailingID int `json:"mailing_id"`
		}
		if err := json.Unmarshal(t.Payload(), &payload); err != nil {
			return err
		}

		m, err := repo.Mailing.GetByID(ctx, payload.MailingID)
		if err != nil {
			return err
		}
		if m.Status == "completed" || m.Status == "cancelled" {
			return nil
		}

		if err := repo.Mailing.UpdateStatus(ctx, payload.MailingID, "processing"); err != nil {
			return err
		}
		lastSerial := m.LastProcessedSerial
		for {
			users, err := repo.User.GetActiveUsersBatch(ctx, lastSerial, 500)
			if err != nil {
				return err
			}
			if len(users) == 0 {
				break
			}

			enqueueFailed := false
			for _, u := range users {
				sendPayload, _ := json.Marshal(MailingSendPayload{
					MailingID: payload.MailingID, UserID: u.ID, TelegramID: u.TelegramID.Int64, Email: u.Email.String, TextContent: m.TextContent, MediaType: m.MediaType, MediaFileID: m.MediaFileID, ReplyMarkup: m.ReplyMarkup,
				})
				if asynqClient != nil {
					if _, errEnq := asynqClient.EnqueueContext(ctx, asynq.NewTask(TaskMailingSend, sendPayload), asynq.Queue("r1-mailing"), asynq.MaxRetry(3), asynq.Timeout(30*time.Second)); errEnq != nil {
						enqueueFailed = true
						break
					}
				}
				lastSerial = u.SerialID
			}
			if err := repo.Mailing.UpdateLastProcessedSerial(ctx, payload.MailingID, lastSerial); err != nil {
				return err
			}
			if enqueueFailed {
				return fmt.Errorf("redis enqueue failed, retrying batch later")
			}
		}
		return repo.Mailing.UpdateStatus(ctx, payload.MailingID, "completed")
	}
}

func HandleMailingSendTask(repo *repository.Repository, notif notifier.Notifier) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var payload MailingSendPayload
		if err := json.Unmarshal(t.Payload(), &payload); err != nil {
			return err
		}
		if notif == nil {
			return fmt.Errorf("mailing notifier is unavailable")
		}
		if payload.MailingID <= 0 || payload.UserID == uuid.Nil {
			return fmt.Errorf("%w: invalid mailing recipient", asynq.SkipRetry)
		}
		key := fmt.Sprintf("mailing:%d:%s", payload.MailingID, payload.UserID)
		return repo.WithOperationLock(ctx, key, func(ctx context.Context) error {
			recorded, err := repo.Mailing.DeliveryRecorded(ctx, payload.MailingID, payload.UserID)
			if err != nil || recorded {
				return err
			}
			if recipient, ok := notif.(interface {
				SendMailingRecipient(context.Context, uuid.UUID, int64, string, string, string, string, string) error
			}); ok {
				err = recipient.SendMailingRecipient(ctx, payload.UserID, payload.TelegramID, payload.Email, payload.TextContent, payload.MediaType, payload.MediaFileID, payload.ReplyMarkup)
			} else {
				err = notif.SendMailing(ctx, payload.UserID, payload.TextContent, payload.MediaType, payload.MediaFileID, payload.ReplyMarkup)
			}
			if errors.Is(err, notifier.ErrMarketingNotAllowed) {
				return nil
			}
			blocked := errors.Is(err, tele.ErrBlockedByUser) || errors.Is(err, tele.ErrUserIsDeactivated) || errors.Is(err, tele.ErrChatNotFound) || errors.Is(err, tele.ErrNotStartedByUser)
			if err != nil && !blocked {
				return err // Asynq retries temporary network, SMTP and Telegram failures.
			}
			if blocked {
				if stateErr := repo.RecordDeliveryState(ctx, payload.UserID, "telegram", "unreachable"); stateErr != nil {
					return stateErr
				}
				slog.Info("Telegram delivery unavailable; VPN entitlement retained", "user_id", payload.UserID)
			}
			recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			return repo.Mailing.RecordDelivery(recordCtx, payload.MailingID, payload.UserID, err == nil)
		})
	}
}

func HandleFulfillPurchaseTask(cfg *config.Config, repo *repository.Repository, services *service.Services, notif notifier.Notifier) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		var p FulfillPurchasePayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return err
		}
		principal := actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: "payment-fulfillment", AccountID: p.UserID.String()}
		if err := principal.Authorize(actor.FulfillPayment, p.UserID.String()); err != nil {
			return err
		}
		ctx = actor.WithContext(ctx, principal)
		switch p.TargetType {
		case "bypass":
			if services.Bypass == nil {
				return fmt.Errorf("bypass service unavailable")
			}
			return services.Bypass.Fulfill(ctx, p.TransactionID, p.UserID)
		case "device":
			return services.Billing.ExecuteDevicePurchase(ctx, p.TransactionID, p.UserID)
		case "tariff":
			id, err := uuid.Parse(p.TargetID)
			if err != nil {
				return err
			}
			return services.Billing.ExecuteSubscriptionPurchase(ctx, p.TransactionID, p.UserID, id, p.DevicesCount)
		default:
			return fmt.Errorf("unknown purchase type")
		}
	}
}

func HandleCleanSupportMediaTask(services *service.Services) asynq.HandlerFunc {
	return func(ctx context.Context, t *asynq.Task) error {
		return services.Support.CleanupMedia(ctx)
	}
}

type WorkerServer struct {
	srv *asynq.Server
	mux *asynq.ServeMux
}

// NewMailingWorkerServer consumes only the isolated R1 mailing queue. It does
// not register payment, provisioning, or legacy notification tasks.
func NewMailingWorkerServer(cfg *config.Config, repo *repository.Repository, notif notifier.Notifier, asynqClient *asynq.Client) *WorkerServer {
	concurrency := cfg.WorkerConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: cfg.RedisURL}, asynq.Config{Concurrency: concurrency, Queues: map[string]int{"r1-mailing": 1}, Logger: logger.NewQueueLogger(nil),
		IsFailure: func(err error) bool {
			var deferred *notifier.DeferredNotificationError
			return !errors.As(err, &deferred)
		},
		RetryDelayFunc: func(count int, err error, task *asynq.Task) time.Duration {
			var deferred *notifier.DeferredNotificationError
			if errors.As(err, &deferred) {
				return max(time.Second, time.Until(deferred.Until))
			}
			return asynq.DefaultRetryDelayFunc(count, err, task)
		},
	})
	mux := asynq.NewServeMux()
	mux.HandleFunc(TaskMailingProcess, HandleMailingTask(repo, asynqClient))
	mux.HandleFunc(TaskMailingSend, HandleMailingSendTask(repo, notif))
	return &WorkerServer{srv: srv, mux: mux}
}

func NewWorkerServer(cfg *config.Config, repo *repository.Repository, services *service.Services, remClient *remapi.ClientExt, notif notifier.Notifier, asynqClient *asynq.Client, managers ...*payment.Manager) *WorkerServer {
	concurrency := cfg.WorkerConcurrency
	if concurrency <= 0 {
		concurrency = 10
	}

	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: cfg.RedisURL}, asynq.Config{Concurrency: concurrency, Logger: logger.NewQueueLogger(nil),
		IsFailure: func(err error) bool {
			var deferred *notifier.DeferredNotificationError
			return !errors.As(err, &deferred)
		},
		RetryDelayFunc: func(count int, err error, task *asynq.Task) time.Duration {
			var deferred *notifier.DeferredNotificationError
			if errors.As(err, &deferred) {
				return max(time.Second, time.Until(deferred.Until))
			}
			return asynq.DefaultRetryDelayFunc(count, err, task)
		},
	})
	mux := asynq.NewServeMux()
	if len(managers) > 0 && managers[0] != nil && asynqClient != nil {
		mux.HandleFunc(TaskReconcilePayments, func(ctx context.Context, _ *asynq.Task) error {
			return ReconcilePendingPayments(ctx, repo, managers[0], func(ctx context.Context, task *asynq.Task) error {
				_, err := asynqClient.EnqueueContext(ctx, task)
				return err
			})
		})
	}

	mux.HandleFunc(TaskMailingProcess, HandleMailingTask(repo, asynqClient))
	mux.HandleFunc(TaskMailingSend, HandleMailingSendTask(repo, notif))
	mux.HandleFunc(TaskFulfillPurchase, HandleFulfillPurchaseTask(cfg, repo, services, notif))
	mux.HandleFunc(TaskCleanSupportMedia, HandleCleanSupportMediaTask(services))

	return &WorkerServer{srv: srv, mux: mux}
}

func (w *WorkerServer) Start() {
	if err := w.StartChecked(); err != nil {
		slog.Error("Queue worker could not start", "error", err)
		os.Exit(1)
	}
}
func (w *WorkerServer) StartChecked() error {
	if w == nil || w.srv == nil {
		return errors.New("queue worker unavailable")
	}
	return w.srv.Start(w.mux)
}
func (w *WorkerServer) Stop() {
	if w.srv != nil {
		w.srv.Shutdown()
	}
}
