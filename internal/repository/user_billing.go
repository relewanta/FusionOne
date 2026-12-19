package repository

import (
	"context"

	"github.com/google/uuid"
)

func (r *userRepo) SetTariff(ctx context.Context, userID uuid.UUID, tariffID uuid.UUID) error {
	// A paid invoice consumes only its own discount in the payment transaction.
	_, err := r.db.ExecContext(ctx, "UPDATE users SET tariff_id = $1 WHERE id = $2", tariffID, userID)
	return err
}

func (r *userRepo) SetDevicesCount(ctx context.Context, userID uuid.UUID, devices int) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET devices_count = $1, scheduled_device_limit = 0 WHERE id = $2", devices, userID)
	return err
}

func (r *userRepo) SetScheduledDeviceLimit(ctx context.Context, userID uuid.UUID, limit int) error {
	_, err := r.db.ExecContext(ctx, "UPDATE users SET scheduled_device_limit = $1 WHERE id = $2", limit, userID)
	return err
}
