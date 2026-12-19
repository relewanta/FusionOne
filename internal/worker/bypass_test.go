package worker

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/service"
	"testing"
)

type retryBypassService struct {
	service.IBypassService
	err error
}

func (s *retryBypassService) Fulfill(context.Context, string, uuid.UUID) error { return s.err }
func TestBypassWorkerReturnsProvisioningFailureForRetry(t *testing.T) {
	offline := errors.New("panel unavailable")
	bypass := &retryBypassService{err: offline}
	handler := HandleFulfillPurchaseTask(nil, nil, &service.Services{Bypass: bypass}, nil)
	payload, err := json.Marshal(FulfillPurchasePayload{UserID: uuid.New(), TargetType: "bypass", TransactionID: "paid-invoice"})
	require.NoError(t, err)
	task := asynq.NewTask(TaskFulfillPurchase, payload)
	require.ErrorIs(t, handler(context.Background(), task), offline)
	bypass.err = nil
	require.NoError(t, handler(context.Background(), task))
}
