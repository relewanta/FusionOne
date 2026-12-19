package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrIdentityConflict = errors.New("способ входа уже привязан к другому аккаунту или аккаунт не найден")

type User struct {
	ID                   uuid.UUID
	SerialID             int
	TelegramID           sql.NullInt64
	Email                sql.NullString
	TgUsername           string
	VPNUsername          string
	SubscriptionURL      string
	CreatedAt            time.Time
	ExpireAt             sql.NullTime
	ActiveDiscount       int
	IsActive             bool
	DevicesCount         int
	ScheduledDeviceLimit int
	TariffID             uuid.NullUUID
	WebToken             string
	AgreementsAccepted   bool
	OnboardingCompleted  bool
}

type AdminUserView struct {
	OwnerRevision int64
	ID            uuid.UUID
	TelegramID    sql.NullInt64
	Email         sql.NullString
	TgUsername    string
	VPNUsername   string
	ExpireAt      sql.NullTime
	Devices       int
	FraudScore    int
	TariffID      uuid.NullUUID
	IsActive      bool
}

type UserHistoryItem struct {
	Type        string    `json:"type"`
	Action      string    `json:"action"`
	Description string    `json:"description"`
	Amount      float64   `json:"amount"`
	CreatedAt   time.Time `json:"created_at"`
}

type UserBatchItem struct {
	ID         uuid.UUID
	SerialID   int
	TelegramID sql.NullInt64
	Email      sql.NullString
}

type UserRepository interface {
	GetByID(ctx context.Context, id uuid.UUID) (*User, error)
	GetUserForUpdate(ctx context.Context, id uuid.UUID) (*User, error)
	GetByTelegramID(ctx context.Context, tgID int64) (*User, error)
	GetByEmail(ctx context.Context, email string) (*User, error)

	EnsureUserTelegram(ctx context.Context, tgID int64, tgName string) (*User, error)
	EnsureUserEmail(ctx context.Context, email string) (*User, error)
	LinkTelegram(ctx context.Context, id uuid.UUID, tgID int64, tgName string) error
	LinkEmail(ctx context.Context, id uuid.UUID, email string) error
	MergeAccounts(ctx context.Context, primaryID, secondaryID uuid.UUID) error

	CompleteOnboarding(ctx context.Context, userID uuid.UUID) error

	SetTariff(ctx context.Context, userID uuid.UUID, tariffID uuid.UUID) error
	SetDevicesCount(ctx context.Context, userID uuid.UUID, devices int) error
	SetScheduledDeviceLimit(ctx context.Context, userID uuid.UUID, limit int) error

	GetSubscriptionURL(ctx context.Context, userID uuid.UUID) (string, error)
	GetExpireTime(ctx context.Context, userID uuid.UUID) (time.Time, error)

	GetVPNSyncInfo(ctx context.Context, userID uuid.UUID) (vpnUsername string, devicesCount int, err error)
	GetVPNAddDaysInfo(ctx context.Context, userID uuid.UUID) (tgName, vpnName, subURL string, currentExpire sql.NullTime, devicesCount int, err error)
	UpdateExpireAt(ctx context.Context, userID uuid.UUID, expireTime time.Time) error
	UpsertVPNUser(ctx context.Context, userID uuid.UUID, vpnName, subURL string, expireTime time.Time) error

	GetAdminUsers(ctx context.Context, searchQuery string, limit, offset int, status ...string) ([]AdminUserView, int, error)
	GetUserHistory(ctx context.Context, userID uuid.UUID) ([]UserHistoryItem, error)
	GetActiveUsersBatch(ctx context.Context, lastSerial int, limit int) ([]UserBatchItem, error)
	DeactivateUser(ctx context.Context, userID uuid.UUID) error

	IncrementFraudScore(ctx context.Context, userID uuid.UUID, amount int) error
	LogAction(ctx context.Context, userID uuid.UUID, action, desc string) error
}

type userRepo struct {
	db DBTX
}

func (r *userRepo) scanUser(row *sql.Row) (*User, error) {
	u := &User{}
	var tgName, vpnName, webToken, subURL sql.NullString
	var activeDiscount, devicesCount, scheduledLimit sql.NullInt32
	var isActive, agreementsAccepted, onboardingCompleted sql.NullBool

	err := row.Scan(
		&u.ID, &u.SerialID, &u.TelegramID, &u.Email, &tgName, &vpnName, &subURL,
		&u.CreatedAt, &u.ExpireAt, &activeDiscount,
		&isActive, &devicesCount, &scheduledLimit, &u.TariffID,
		&webToken, &agreementsAccepted, &onboardingCompleted,
	)
	if err != nil {
		return nil, err
	}

	u.TgUsername = tgName.String
	u.VPNUsername = vpnName.String
	u.SubscriptionURL = subURL.String
	u.WebToken = webToken.String

	if activeDiscount.Valid {
		u.ActiveDiscount = int(activeDiscount.Int32)
	}
	if isActive.Valid {
		u.IsActive = isActive.Bool
	} else {
		u.IsActive = true
	}
	if devicesCount.Valid {
		u.DevicesCount = int(devicesCount.Int32)
	}
	if scheduledLimit.Valid {
		u.ScheduledDeviceLimit = int(scheduledLimit.Int32)
	}
	if agreementsAccepted.Valid {
		u.AgreementsAccepted = agreementsAccepted.Bool
	}
	if onboardingCompleted.Valid {
		u.OnboardingCompleted = onboardingCompleted.Bool
	}

	return u, nil
}

func (r *userRepo) GetByID(ctx context.Context, id uuid.UUID) (*User, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed 
		FROM users WHERE id = $1`, id)
	return r.scanUser(row)
}

func (r *userRepo) GetUserForUpdate(ctx context.Context, id uuid.UUID) (*User, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed 
		FROM users WHERE id = $1 FOR UPDATE`, id)
	return r.scanUser(row)
}

func (r *userRepo) GetByTelegramID(ctx context.Context, tgID int64) (*User, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed 
		FROM users WHERE telegram_id = $1`, tgID)
	return r.scanUser(row)
}

func (r *userRepo) GetByEmail(ctx context.Context, email string) (*User, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, serial_id, telegram_id, email, tg_username, vpn_username, subscription_url, created_at, expire_at, active_discount, is_active, COALESCE(devices_count, 0), scheduled_device_limit, tariff_id, web_token, agreements_accepted, onboarding_completed 
		FROM users WHERE email = $1`, email)
	return r.scanUser(row)
}

func (r *userRepo) EnsureUserTelegram(ctx context.Context, tgID int64, tgName string) (*User, error) {
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO users (telegram_id, tg_username, created_at, agreements_accepted) 
		VALUES ($1, $2, $3, FALSE) 
		ON CONFLICT (telegram_id) DO UPDATE SET tg_username = EXCLUDED.tg_username
		RETURNING id`,
		tgID, tgName, time.Now().UTC()).Scan(&id)
	if err != nil {
		return nil, err
	}
	return r.GetByID(ctx, id)
}

func (r *userRepo) EnsureUserEmail(ctx context.Context, email string) (*User, error) {
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx, `
		INSERT INTO users (email, created_at, agreements_accepted) 
		VALUES ($1, $2, FALSE) 
		ON CONFLICT (email) DO NOTHING
		RETURNING id`,
		email, time.Now().UTC()).Scan(&id)

	if err == sql.ErrNoRows {
		return r.GetByEmail(ctx, email)
	}
	if err != nil {
		return nil, err
	}
	return r.GetByID(ctx, id)
}

func (r *userRepo) LinkTelegram(ctx context.Context, id uuid.UUID, tgID int64, tgName string) error {
	result, err := r.db.ExecContext(ctx, "UPDATE users SET telegram_id = $1, tg_username = $2 WHERE id = $3 AND (telegram_id IS NULL OR telegram_id = $1)", tgID, tgName, id)
	return identityUpdateResult(result, err)
}

func (r *userRepo) LinkEmail(ctx context.Context, id uuid.UUID, email string) error {
	result, err := r.db.ExecContext(ctx, "UPDATE users SET email = $1 WHERE id = $2 AND (COALESCE(email, '') = '' OR email = $1)", email, id)
	return identityUpdateResult(result, err)
}

func identityUpdateResult(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return ErrIdentityConflict
	}
	return nil
}

func (r *userRepo) CompleteOnboarding(ctx context.Context, userID uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET onboarding_completed = TRUE WHERE id = $1", userID)
	return err
}

func (r *userRepo) IncrementFraudScore(ctx context.Context, userID uuid.UUID, amount int) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET fraud_score = COALESCE(fraud_score, 0) + $1 WHERE id = $2", amount, userID)
	return err
}

func (r *userRepo) LogAction(ctx context.Context, userID uuid.UUID, action, desc string) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO user_logs (user_id, action, description, created_at) VALUES ($1, $2, $3, $4)", userID, action, desc, time.Now().UTC())
	return err
}
