package r1profile

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"remnawave-fusion/internal/repository"
)

// canonicalNotificationUsers adapts the user lookup used by the existing
// customer notification service to the canonical R1 schema.
type canonicalNotificationUsers struct {
	repository.UserRepository
	db *sql.DB
}

func (u canonicalNotificationUsers) GetByID(ctx context.Context, id uuid.UUID) (*repository.User, error) {
	var user repository.User
	var email sql.NullString
	var telegramID sql.NullInt64
	var accessState string
	var expiry sql.NullTime
	var onboarding bool
	err := u.db.QueryRowContext(ctx, `
		SELECT users.id, users.verified_email, users.telegram_id, users.access_state,
		       account_entitlement_projection.expiry_at, users.onboarding_completed
		FROM users
		LEFT JOIN account_entitlement_projection ON account_entitlement_projection.user_id=users.id
		WHERE users.id=$1`, id).Scan(&user.ID, &email, &telegramID, &accessState, &expiry, &onboarding)
	if err != nil {
		return nil, err
	}
	user.Email = email
	user.TelegramID = telegramID
	user.IsActive = accessState == "enabled"
	user.ExpireAt = expiry
	user.OnboardingCompleted = onboarding
	return &user, nil
}
