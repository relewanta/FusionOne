package worker

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
)

type deliveryNotifier struct {
	notifier.Notifier
	send func() error
}

func (n deliveryNotifier) SendMailing(context.Context, uuid.UUID, string, string, string, string) error {
	return n.send()
}

func TestMailingRetriesTransientFailureAndRecordsDeliveryOnce(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "retry and deduplicate", true: "blocked recipient"}[blocked], func(t *testing.T) {
			db := reconciliationTestDB(t)
			repo := repository.New(db)
			ctx := context.Background()
			user := uuid.New()
			_, err := db.Exec(`INSERT INTO users(id,email) VALUES($1,'recipient@example.test')`, user)
			require.NoError(t, err)
			id, err := repo.Mailing.Create(ctx, "Hello", "text", "", "")
			require.NoError(t, err)
			payload, err := json.Marshal(MailingSendPayload{MailingID: id, UserID: user, TextContent: "Hello"})
			require.NoError(t, err)
			task := asynq.NewTask(TaskMailingSend, payload)
			var calls atomic.Int32
			notif := deliveryNotifier{send: func() error {
				call := calls.Add(1)
				if blocked {
					return tele.ErrBlockedByUser
				}
				if call == 1 {
					return errors.New("temporary network failure")
				}
				return nil
			}}
			handle := HandleMailingSendTask(repo, notif)
			if !blocked {
				require.ErrorContains(t, handle(ctx, task), "temporary network failure")
			}
			require.NoError(t, handle(ctx, task))
			var workers sync.WaitGroup
			results := make(chan error, 8)
			for range 8 {
				workers.Go(func() { results <- handle(ctx, task) })
			}
			workers.Wait()
			close(results)
			for result := range results {
				require.NoError(t, result)
			}
			wantCalls, wantStatus, successes, failures := int32(2), "sent", 1, 0
			if blocked {
				wantCalls, wantStatus, successes, failures = 1, "blocked", 0, 1
			}
			require.Equal(t, wantCalls, calls.Load())
			var status string
			require.NoError(t, db.QueryRow(`SELECT status FROM mailing_deliveries WHERE mailing_id=$1 AND user_id=$2`, id, user).Scan(&status))
			require.Equal(t, wantStatus, status)
			campaign, err := repo.Mailing.GetByID(ctx, id)
			require.NoError(t, err)
			require.Equal(t, successes, campaign.SuccessCount)
			require.Equal(t, failures, campaign.FailedCount)
		})
	}
}
