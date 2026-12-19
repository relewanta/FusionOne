package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"
	domainBilling "remnawave-fusion/internal/domain/billing"
)

type PromoDiscount struct {
	Percent   int
	ID        uuid.NullUUID
	TariffIDs []string
	Code      string
	Reserved  bool
}

var ErrActivePromoExists = errors.New("active promo already exists")

func (d *PromoDiscount) ForTariff(id uuid.UUID) int {
	if d == nil || d.Percent <= 0 {
		return 0
	}
	if len(d.TariffIDs) == 0 {
		return d.Percent
	}
	for _, allowed := range d.TariffIDs {
		if allowed == id.String() {
			return d.Percent
		}
	}
	return 0
}

func (r *Repository) PromoDiscount(ctx context.Context, user uuid.UUID, lock bool) (*PromoDiscount, error) {
	query := `SELECT COALESCE(active_discount,0),active_discount_id,discount_tariff_ids,active_promo_code,
 EXISTS(SELECT 1 FROM checkout_attempts c WHERE c.discount_id=users.active_discount_id) FROM users WHERE id=$1`
	if lock {
		query += " FOR UPDATE"
	}
	d := &PromoDiscount{}
	err := r.db.QueryRowContext(ctx, query, user).Scan(&d.Percent, &d.ID, pq.Array(&d.TariffIDs), &d.Code, &d.Reserved)
	return d, err
}

func (r *Repository) GrantPromoDiscount(ctx context.Context, user uuid.UUID, code string, percent int, tariffs []string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE users SET active_discount=$1,active_discount_id=$2,active_promo_code=$3,
 discount_tariff_ids=$4,discount_granted_at=NOW() WHERE id=$5 AND COALESCE(active_discount,0)=0`, percent, uuid.New(), code, pq.Array(tariffs), user)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrActivePromoExists
	}
	return nil
}

func (r *Repository) NewPromoCustomer(ctx context.Context, user uuid.UUID) (bool, error) {
	var eligible bool
	err := r.db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT 1 FROM payments WHERE user_id=$1 AND status IN ('paid','provisioning','fulfilled'))
 AND NOT EXISTS(SELECT 1 FROM user_benefits WHERE user_id=$1 AND benefit_type='initial_trial')`, user).Scan(&eligible)
	return eligible, err
}

type ReservedDiscountError struct {
	Checkout *CheckoutAttempt
	Status   string
}

func (e *ReservedDiscountError) Error() string {
	return "Промокод уже применён к другому счёту. Откройте его в истории платежей; для замены обратитесь в поддержку."
}

// Validate and reserve the exact grant under the user row lock, before external I/O.
func (r *Repository) startSubscriptionCheckout(ctx context.Context, user uuid.UUID, target string, amount float64, provider string, tariff *Tariff, data []byte) (uuid.UUID, error) {
	id := uuid.New()
	err := r.WithTx(ctx, func(tx *Repository) error {
		d, err := tx.PromoDiscount(ctx, user, true)
		if err != nil {
			return err
		}
		parts := strings.Split(target, "|")
		if len(parts) != 2 || parts[0] != tariff.ID.String() {
			return fmt.Errorf("некорректный тариф заказа")
		}
		devices, err := strconv.Atoi(parts[1])
		if err != nil || devices < 1 || devices > domainBilling.MaxDevices {
			return fmt.Errorf("некорректный лимит устройств")
		}
		percent := d.ForTariff(tariff.ID)
		var grant any
		if percent > 0 {
			if !d.ID.Valid {
				return fmt.Errorf("скидка не подготовлена; обновите кабинет")
			}
			old := &CheckoutAttempt{}
			var status string
			err = tx.db.QueryRowContext(ctx, `SELECT c.id,c.target,c.amount,c.transaction_id,c.pay_url,c.state,COALESCE(p.status,'')
 FROM checkout_attempts c LEFT JOIN payments p ON p.transaction_id=c.transaction_id WHERE c.discount_id=$1`, d.ID.UUID).
				Scan(&old.ID, &old.Target, &old.Amount, &old.TransactionID, &old.PayURL, &old.State, &status)
			if err == nil {
				return &ReservedDiscountError{Checkout: old, Status: status}
			}
			if err != sql.ErrNoRows {
				return err
			}
			grant = d.ID.UUID
		}
		quote := domainBilling.SubscriptionQuote(domainBilling.Plan{Price: tariff.Price, IncludedDevices: tariff.IncludedDevices, ExtraDevicePrice: tariff.ExtraDevicePrice}, devices, percent)
		if quote.Amount <= 0 || math.Abs(quote.Amount-amount) > 0.005 {
			return fmt.Errorf("цена изменилась; обновите кабинет и повторите выбор тарифа")
		}
		_, err = tx.db.ExecContext(ctx, `INSERT INTO checkout_attempts(id,user_id,target,amount,provider_id,request_snapshot,discount_id)
 VALUES($1,$2,$3,$4,$5,$6,$7)`, id, user, target, amount, provider, string(data), grant)
		return err
	})
	return id, err
}
