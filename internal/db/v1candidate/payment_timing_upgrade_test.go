package v1candidate

import (
	"database/sql"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func previousPaymentTimingDB(t *testing.T) *sql.DB {
	t.Helper()
	db := previousSubscriptionDB(t)
	exec(t, db, subscriptionSQL)
	hash, err := catalogHash(t.Context(), db)
	require.NoError(t, err)
	exec(t, db, `UPDATE schema_fingerprint SET source_hash=$1,catalog_hash=$2`, prePaymentTimingFingerprint(), hash)
	return db
}

func TestPaymentTimingUpgradeSQLConcurrentHeldAndDataPreserved(t *testing.T) {
	db := previousPaymentTimingDB(t)
	exec(t, db, `INSERT INTO users(id,access_state,revision) VALUES($1,'enabled',1)`, userA)
	order(t, db, 17, userA, "ordinary_period")
	paid(t, db, 17, userA)
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- UpgradePaymentTiming(t.Context(), db) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, Verify(t.Context(), db, Fingerprint()))
	var provider, legacy sql.NullTime
	var confirmed sql.NullTime
	require.NoError(t, db.QueryRow(`SELECT paid_at,provider_paid_at,payment_confirmed_at FROM financial_events WHERE id=$1`, id(2017)).Scan(&legacy, &provider, &confirmed))
	require.True(t, legacy.Valid)
	require.True(t, provider.Valid)
	require.True(t, legacy.Time.Equal(provider.Time))
	require.False(t, confirmed.Valid, "historical confirmation time must not be invented")
	order(t, db, 18, userA, "ordinary_period")
	exec(t, db, `INSERT INTO payment_attempts(id,order_id,user_id,provider,merchant,external_tx,state) VALUES($1,$2,$3,'fixture','fixture',$4,'terminal')`, id(1018), id(18), userA, id(18))
	reject(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at) VALUES($1,$2,$3,$4,'paid',101,'RUB','fixture-missing-times','{"fixture":true}','fixture',NULL,now())`, id(2018), id(18), userA, id(1018))
	exec(t, db, `INSERT INTO financial_events(id,order_id,user_id,attempt_id,kind,amount_minor,currency,source_ref,evidence,actor,paid_at,received_at,payment_confirmed_at) VALUES($1,$2,$3,$4,'paid',101,'RUB','fixture-confirmed-only','{"fixture":true}','fixture',NULL,now(),now())`, id(2018), id(18), userA, id(1018))
	require.NoError(t, db.QueryRow(`SELECT provider_paid_at,payment_confirmed_at FROM financial_events WHERE id=$1`, id(2018)).Scan(&provider, &confirmed))
	require.False(t, provider.Valid)
	require.True(t, confirmed.Valid)
	reject(t, db, `UPDATE financial_events SET payment_confirmed_at=now() WHERE id=$1`, id(2018))
	var held bool
	require.NoError(t, db.QueryRow(`SELECT recovery_hold FROM security_recovery_state`).Scan(&held))
	require.True(t, held)
}

func TestPaymentTimingUpgradeSQLRejectsUnheldAndSchemaDrift(t *testing.T) {
	for _, mode := range []string{"unheld", "drift", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			db := previousPaymentTimingDB(t)
			switch mode {
			case "unheld":
				exec(t, db, `UPDATE security_recovery_state SET recovery_hold=false`)
			case "drift":
				exec(t, db, `ALTER TABLE users ADD COLUMN unapproved integer`)
			case "unknown":
				exec(t, db, `UPDATE schema_fingerprint SET source_hash=repeat('f',64)`)
			}
			require.Error(t, UpgradePaymentTiming(t.Context(), db))
			var present bool
			require.NoError(t, db.QueryRow(`SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema='public' AND table_name='financial_events' AND column_name='payment_confirmed_at')`).Scan(&present))
			require.False(t, present)
		})
	}
}
