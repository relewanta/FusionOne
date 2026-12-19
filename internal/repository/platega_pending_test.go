package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPlategaPendingSQLLocalAgeDoesNotProveNoCharge(t *testing.T) {
	for _, state := range []string{"pending", "expired"} {
		t.Run(state, func(t *testing.T) {
			db, repo := integrityDB(t)
			ctx := context.Background()
			user, attempt := uuid.New(), uuid.New()
			at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
			_, err := db.Exec(`INSERT INTO users(id) VALUES($1)`, user)
			require.NoError(t, err)
			_, err = db.Exec(`INSERT INTO payments(transaction_id,user_id,amount,target_tariff,status,created_at,provider_id) VALUES('local-merchant-id',$1,1,'buy_device',$2,$3,'platega')`, user, state, at)
			require.NoError(t, err)
			_, err = db.Exec(`INSERT INTO checkout_attempts(id,user_id,target,amount,transaction_id,pay_url,state,created_at,provider_id,request_snapshot) VALUES($1,$2,'buy_device',1,'local-merchant-id','https://pay.example.test/owned','ready',$3,'platega','{}')`, attempt, user, at)
			require.NoError(t, err)
			open, err := repo.OpenCheckout(ctx, user)
			require.NoError(t, err)
			require.NotNil(t, open, "local age must not permit a replacement create")
			require.Equal(t, attempt, open.ID)
			checks, err := repo.PendingPaymentChecks(ctx, 1)
			require.NoError(t, err)
			require.Equal(t, []PendingPaymentCheck{{TransactionID: "local-merchant-id", ProviderID: "platega"}}, checks)
			checks, err = repo.PendingPaymentChecks(ctx, 1)
			require.NoError(t, err)
			require.Empty(t, checks, "bounded polling respects last_checked_at")
			var stored string
			require.NoError(t, db.QueryRow(`SELECT status FROM payments WHERE transaction_id='local-merchant-id'`).Scan(&stored))
			require.Equal(t, state, stored)
			first, err := repo.Payment.MarkPaid(ctx, "local-merchant-id")
			require.NoError(t, err)
			require.True(t, first, "late authoritative CONFIRMED is still recordable")
			again, err := repo.Payment.MarkPaid(ctx, "local-merchant-id")
			require.NoError(t, err)
			require.False(t, again)
			open, err = repo.OpenCheckout(ctx, user)
			require.NoError(t, err)
			require.Nil(t, open)
		})
	}
}
