package repository

import (
	"context"
	"github.com/google/uuid"
	"time"
)

type Mailing struct {
	ID                  int
	TextContent         string
	MediaType           string
	MediaFileID         string
	ReplyMarkup         string
	Status              string
	LastProcessedSerial int
	SuccessCount        int
	FailedCount         int
	CreatedAt           time.Time
}

type MailingRepository interface {
	DeliveryRecorded(ctx context.Context, mailingID int, userID uuid.UUID) (bool, error)
	RecordDelivery(ctx context.Context, mailingID int, userID uuid.UUID, sent bool) error
	Create(ctx context.Context, textContent, mediaType, mediaFileID, replyMarkup string) (int, error)
	GetByID(ctx context.Context, id int) (*Mailing, error)
	UpdateStatus(ctx context.Context, id int, status string) error
	UpdateProgress(ctx context.Context, id int, lastProcessedSerial, successCount, failedCount int) error
	UpdateLastProcessedSerial(ctx context.Context, id int, lastProcessedSerial int) error
	IncrementProgress(ctx context.Context, id int, isSuccess bool) error
}

func (r *mailingRepo) DeliveryRecorded(ctx context.Context, mailingID int, userID uuid.UUID) (bool, error) {
	var recorded bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM mailing_deliveries WHERE mailing_id=$1 AND user_id=$2)`, mailingID, userID).Scan(&recorded)
	return recorded, err
}

// The receipt and counters change atomically; a repeated task cannot increment
// progress twice. Transient failures are not terminal delivery receipts.
func (r *mailingRepo) RecordDelivery(ctx context.Context, mailingID int, userID uuid.UUID, sent bool) error {
	status := "blocked"
	if sent {
		status = "sent"
	}
	_, err := r.db.ExecContext(ctx, `WITH delivered AS (
 INSERT INTO mailing_deliveries(mailing_id,user_id,status) VALUES($1,$2,$3)
 ON CONFLICT(mailing_id,user_id) DO NOTHING RETURNING status
 ) UPDATE mailings SET
 success_count=success_count+(SELECT COUNT(*) FROM delivered WHERE status='sent'),
 failed_count=failed_count+(SELECT COUNT(*) FROM delivered WHERE status='blocked')
 WHERE id=$1 AND EXISTS(SELECT 1 FROM delivered)`, mailingID, userID, status)
	return err
}

type mailingRepo struct {
	db DBTX
}

func (r *mailingRepo) Create(ctx context.Context, textContent, mediaType, mediaFileID, replyMarkup string) (int, error) {
	var mailingID int
	query := `
		INSERT INTO mailings (text_content, media_type, media_file_id, reply_markup, status, created_at)
		VALUES ($1, $2, $3, $4, 'pending', $5)
		RETURNING id`
	err := r.db.QueryRowContext(ctx, query, textContent, mediaType, mediaFileID, replyMarkup, time.Now().UTC()).Scan(&mailingID)
	return mailingID, err
}

func (r *mailingRepo) GetByID(ctx context.Context, id int) (*Mailing, error) {
	m := &Mailing{ID: id}
	query := `
		SELECT text_content, media_type, media_file_id, reply_markup, status, last_processed_serial, success_count, failed_count
		FROM mailings WHERE id = $1`
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&m.TextContent, &m.MediaType, &m.MediaFileID, &m.ReplyMarkup,
		&m.Status, &m.LastProcessedSerial, &m.SuccessCount, &m.FailedCount,
	)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func (r *mailingRepo) UpdateStatus(ctx context.Context, id int, status string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE mailings SET status = $1 WHERE id = $2", status, id)
	return err
}

func (r *mailingRepo) UpdateProgress(ctx context.Context, id int, lastProcessedSerial, successCount, failedCount int) error {
	query := `UPDATE mailings SET last_processed_serial = $1, success_count = $2, failed_count = $3 WHERE id = $4`
	_, err := r.db.ExecContext(ctx, query, lastProcessedSerial, successCount, failedCount, id)
	return err
}

func (r *mailingRepo) UpdateLastProcessedSerial(ctx context.Context, id int, lastProcessedSerial int) error {
	query := `UPDATE mailings SET last_processed_serial = $1 WHERE id = $2`
	_, err := r.db.ExecContext(ctx, query, lastProcessedSerial, id)
	return err
}

func (r *mailingRepo) IncrementProgress(ctx context.Context, id int, isSuccess bool) error {
	if isSuccess {
		_, err := r.db.ExecContext(ctx, "UPDATE mailings SET success_count = success_count + 1 WHERE id = $1", id)
		return err
	}
	_, err := r.db.ExecContext(ctx, "UPDATE mailings SET failed_count = failed_count + 1 WHERE id = $1", id)
	return err
}
