package worker

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/service"
	"testing"
)

type fulfillmentBilling struct {
	service.IBillingService
	called       int
	err          error
	user, tariff uuid.UUID
	tx           string
	devices      int
	principal    actor.Principal
}

func (b *fulfillmentBilling) ExecuteSubscriptionPurchase(ctx context.Context, tx string, user, tariff uuid.UUID, devices int) error {
	b.called++
	b.principal = actor.FromContext(ctx)
	b.user = user
	b.tariff = tariff
	b.tx = tx
	b.devices = devices
	return b.err
}
func TestHandleFulfillPurchaseTask_Tariff(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "retry_activation"}[fail], func(t *testing.T) {
			b := &fulfillmentBilling{}
			if fail {
				b.err = errors.New("panel offline")
			}
			p := FulfillPurchasePayload{UserID: uuid.New(), TargetID: uuid.NewString(), TargetType: "tariff", TransactionID: "tx", DevicesCount: 3}
			data, e := json.Marshal(p)
			require.NoError(t, e)
			err := HandleFulfillPurchaseTask(nil, nil, &service.Services{Billing: b}, nil)(context.Background(), asynq.NewTask(TaskFulfillPurchase, data))
			if fail {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, 1, b.called)
			require.Equal(t, actor.Worker, b.principal.Kind)
			require.Equal(t, actor.Job, b.principal.Channel)
			require.NoError(t, b.principal.Authorize(actor.FulfillPayment, p.UserID.String()))
			require.Error(t, b.principal.Authorize(actor.Support, ""))
			require.Equal(t, p.UserID, b.user)
			require.Equal(t, p.TargetID, b.tariff.String())
			require.Equal(t, 3, b.devices)
			require.Equal(t, "tx", b.tx)
		})
	}
}
