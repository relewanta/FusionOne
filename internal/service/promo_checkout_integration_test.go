package service

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/payment"
	"remnawave-fusion/internal/repository"
)

func promoFixture(t *testing.T) (*sql.DB, *repository.Repository, *UserService, *BillingService, *payment.Manager, *intentProvider, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	db := bypassTestDB(t)
	repo := repository.New(db)
	id := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,devices_count) VALUES($1,3)`, id)
	require.NoError(t, err)
	month := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	year := uuid.New()
	_, err = db.Exec(`INSERT INTO tariffs(id,name,price,duration_days,included_devices,extra_device_price,is_active) VALUES($1,'Год',1990,365,3,50,true)`, year)
	require.NoError(t, err)
	provider := &intentProvider{}
	manager := payment.NewManager()
	manager.Register(provider)
	manager.SetDefault(provider.ID())
	user := NewUserService(&config.Config{}, repo, &integrationVPN{})
	billing := NewBillingService(repo, &integrationVPN{}, NewPricingService(repo))
	return db, repo, user, billing, manager, provider, id, month, year
}

func grantPromo(t *testing.T, repo *repository.Repository, user *UserService, id uuid.UUID, code string, percent int, tariffs ...uuid.UUID) {
	t.Helper()
	ids := []string{}
	for _, tariff := range tariffs {
		ids = append(ids, tariff.String())
	}
	require.NoError(t, repo.CreateScopedPromo(context.Background(), &repository.Promocode{Code: code, PromoType: "discount", RewardValue: float64(percent), MaxUses: 100, TariffIDs: ids}))
	_, _, err := user.ActivatePromo(context.Background(), id, code)
	require.NoError(t, err)
}

func TestScopedPromoOnlyOneEligiblePaidPurchase(t *testing.T) {
	db, repo, user, billing, manager, provider, id, month, year := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "MONTH99", 99, month)
	p, err := user.GetProfileView(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []string{month.String()}, p.User.DiscountTariffIDs)
	annual, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", year, 3)
	require.NoError(t, err)
	require.Equal(t, 1990.0, annual.FinalPrice)
	_, err = ConfirmPayment(ctx, repo, annual.TransactionID, 1990, provider.ID())
	require.NoError(t, err)
	require.NoError(t, billing.ExecuteSubscriptionPurchase(ctx, annual.TransactionID, id, year, 3))
	d, err := repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 99, d.Percent, "unrelated full-price purchase must keep the monthly coupon")
	invoice, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.NoError(t, err)
	require.Equal(t, 1.99, invoice.FinalPrice)
	d, err = repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.True(t, d.Reserved)
	require.Equal(t, 99, d.Percent, "creation is reservation, not consumption")
	_, err = ConfirmPayment(ctx, repo, invoice.TransactionID, 1.98, provider.ID())
	require.Error(t, err)
	d, err = repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 99, d.Percent)
	_, err = ConfirmPayment(ctx, repo, invoice.TransactionID, 1.99, provider.ID())
	require.NoError(t, err)
	d, err = repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Zero(t, d.Percent)
	require.False(t, d.ID.Valid)
	_, err = ConfirmPayment(ctx, repo, invoice.TransactionID, 1.99, provider.ID())
	require.ErrorIs(t, err, ErrPaymentAlreadyProcessed)
	require.NoError(t, billing.ExecuteSubscriptionPurchase(ctx, invoice.TransactionID, id, month, 3))
	_, _, err = user.ActivatePromo(ctx, id, "MONTH99")
	require.Error(t, err)
	next, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.NoError(t, err)
	require.Equal(t, 199.0, next.FinalPrice)
	var uses int
	require.NoError(t, db.QueryRow(`SELECT current_uses FROM promocodes WHERE code='MONTH99'`).Scan(&uses))
	require.Equal(t, 1, uses)
}

func TestPromoCannotBeReusedThroughAbandonedOrOldInvoices(t *testing.T) {
	db, repo, user, billing, manager, provider, id, month, _ := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "ONCE20", 20, month)
	first, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.NoError(t, err)
	require.NoError(t, repo.AbandonCheckout(ctx, id, first.TransactionID))
	_, err = db.Exec(`UPDATE checkout_attempts SET created_at=NOW()-INTERVAL '2 hours' WHERE transaction_id=$1`, first.TransactionID)
	require.NoError(t, err)
	_, err = billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 4)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Промокод уже применён")
	resumed, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.NoError(t, err)
	require.Equal(t, first.TransactionID, resumed.TransactionID)
	require.Equal(t, 159.2, resumed.FinalPrice)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
			if e == nil && v.TransactionID != first.TransactionID {
				e = fmt.Errorf("created a second discounted invoice")
			}
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	require.Equal(t, int32(1), provider.calls.Load())
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM checkout_attempts WHERE user_id=$1`, id).Scan(&count))
	require.Equal(t, 1, count)
}

func TestPromoConfirmationDoesNotConsumeANewerGrant(t *testing.T) {
	_, repo, user, billing, manager, provider, id, month, _ := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "FIRST20", 20, month)
	first, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.NoError(t, err)
	_, err = ConfirmPayment(ctx, repo, first.TransactionID, 159.2, provider.ID())
	require.NoError(t, err)
	grantPromo(t, repo, user, id, "NEXT30", 30, month)
	require.NoError(t, billing.ExecuteSubscriptionPurchase(ctx, first.TransactionID, id, month, 3))
	require.NoError(t, billing.ExecuteSubscriptionPurchase(ctx, first.TransactionID, id, month, 3))
	d, err := repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 30, d.Percent)
	require.Equal(t, "NEXT30", d.Code)
}

func TestPromoScopeChangesOnlyUnreservedGrants(t *testing.T) {
	_, repo, user, billing, manager, _, id, month, year := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "LIMIT99", 99)
	promo, err := repo.Promocode.GetForUpdate(ctx, "LIMIT99")
	require.NoError(t, err)
	oldRevision := promo.ScopeRevision()
	require.NoError(t, repo.UpdatePromoScope(ctx, "LIMIT99", oldRevision, []string{month.String()}))
	require.ErrorIs(t, repo.UpdatePromoScope(ctx, "LIMIT99", oldRevision, []string{year.String()}), repository.ErrPromoScopeConflict)
	d, err := repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 0, d.ForTariff(year))
	require.Equal(t, 99, d.ForTariff(month))
	invoice, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.NoError(t, err)
	promo, err = repo.Promocode.GetForUpdate(ctx, "LIMIT99")
	require.NoError(t, err)
	require.NoError(t, repo.UpdatePromoScope(ctx, "LIMIT99", promo.ScopeRevision(), []string{year.String()}))
	d, err = repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 99, d.ForTariff(month), "issued invoice keeps its grant snapshot")
	saved, err := repo.Payment.GetByTransactionID(ctx, invoice.TransactionID)
	require.NoError(t, err)
	require.Equal(t, 1.99, saved.Amount)
}

func TestPromoReservationRevalidatesPriceAndUnknownProvider(t *testing.T) {
	db, repo, user, billing, manager, provider, id, month, _ := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "SAFE20", 20, month)
	tariff, err := repo.Tariff.GetByID(ctx, month)
	require.NoError(t, err)
	_, err = repo.StartCheckout(ctx, id, month.String()+"|3", 1.99, provider.ID(), tariff)
	require.Error(t, err)
	provider.fail = true
	_, err = billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 3)
	require.Error(t, err)
	_, err = billing.CreateSubscriptionInvoiceForDevices(ctx, manager, id, "", "", month, 4)
	require.Error(t, err)
	require.Equal(t, int32(1), provider.calls.Load())
	d, err := repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 20, d.Percent)
	require.True(t, d.Reserved)
	var state string
	require.NoError(t, db.QueryRow(`SELECT state FROM checkout_attempts WHERE user_id=$1`, id).Scan(&state))
	require.Equal(t, "unknown", state)
}

func TestPromoMergePreservesReservationAndPreventsReplay(t *testing.T) {
	db, repo, user, billing, manager, provider, secondary, month, _ := promoFixture(t)
	ctx := context.Background()
	primary := uuid.New()
	_, err := db.Exec(`INSERT INTO users(id,email) VALUES($1,'promo-merge@example.test')`, primary)
	require.NoError(t, err)
	grantPromo(t, repo, user, secondary, "MERGE20", 20, month)
	invoice, err := billing.CreateSubscriptionInvoiceForDevices(ctx, manager, secondary, "", "", month, 3)
	require.NoError(t, err)
	require.NoError(t, repo.WithTx(ctx, func(tx *repository.Repository) error { return tx.User.MergeAccounts(ctx, primary, secondary) }))
	d, err := repo.PromoDiscount(ctx, primary, false)
	require.NoError(t, err)
	require.Equal(t, 20, d.Percent)
	require.True(t, d.Reserved)
	_, err = ConfirmPayment(ctx, repo, invoice.TransactionID, 159.2, provider.ID())
	require.NoError(t, err)
	d, err = repo.PromoDiscount(ctx, primary, false)
	require.NoError(t, err)
	require.Zero(t, d.Percent)
	_, _, err = user.ActivatePromo(ctx, primary, "MERGE20")
	require.Error(t, err)
}

func TestPromoOnlyNewRejectsTrialAndParallelDiscounts(t *testing.T) {
	db, repo, user, _, _, _, id, month, _ := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "ACTIVE20", 20, month)
	require.NoError(t, repo.CreateScopedPromo(ctx, &repository.Promocode{Code: "ANOTHER30", PromoType: "discount", RewardValue: 30, MaxUses: 100, TariffIDs: []string{month.String()}}))
	_, _, err := user.ActivatePromo(ctx, id, "ANOTHER30")
	require.Error(t, err)
	var count int
	require.NoError(t, db.QueryRow(`SELECT current_uses FROM promocodes WHERE code='ANOTHER30'`).Scan(&count))
	require.Zero(t, count)
	d, err := repo.PromoDiscount(ctx, id, false)
	require.NoError(t, err)
	require.Equal(t, 20, d.Percent)
	trial := uuid.New()
	_, err = db.Exec(`INSERT INTO users(id) VALUES($1);`, trial)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO user_benefits(user_id,benefit_type,reason,days_added) VALUES($1,'initial_trial','trial',3)`, trial)
	require.NoError(t, err)
	require.NoError(t, repo.CreateScopedPromo(ctx, &repository.Promocode{Code: "NEWONLY", PromoType: "discount", RewardValue: 50, MaxUses: 100, OnlyNew: true, TariffIDs: []string{month.String()}}))
	_, _, err = user.ActivatePromo(ctx, trial, "NEWONLY")
	require.Error(t, err)
}

func TestPromoUniqueReservationUnderConcurrentDatabaseRequests(t *testing.T) {
	_, repo, user, _, _, provider, id, month, _ := promoFixture(t)
	ctx := context.Background()
	grantPromo(t, repo, user, id, "RACE99", 99, month)
	tariff, err := repo.Tariff.GetByID(ctx, month)
	require.NoError(t, err)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repo.StartCheckout(ctx, id, month.String()+"|3", 1.99, provider.ID(), tariff)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	successes := 0
	for err := range errs {
		if err == nil {
			successes++
		} else {
			var reserved *repository.ReservedDiscountError
			require.ErrorAs(t, err, &reserved)
		}
	}
	require.Equal(t, 1, successes)
}
