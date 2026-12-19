package repository

import (
	"context"
	"database/sql"
	"errors"
	"github.com/google/uuid"
	"time"
)

type AdminMailing struct {
	ID         int           `json:"id"`
	RequestKey uuid.NullUUID `json:"-"`
	RequestID  string        `json:"request_id"`
	Text       string        `json:"text"`
	Buttons    string        `json:"buttons"`
	Status     string        `json:"status"`
	Sent       int           `json:"sent"`
	Blocked    int           `json:"blocked"`
	CreatedAt  time.Time     `json:"created_at"`
}

var ErrMailingRequestConflict = errors.New("mailing request key has different content")

func (r *Repository) CreateAdminMailing(ctx context.Context, key uuid.UUID, text, buttons string) (*AdminMailing, error) {
	row, _, err := r.createAdminMailing(ctx, key, text, buttons)
	return row, err
}
func (r *Repository) createAdminMailing(ctx context.Context, key uuid.UUID, text, buttons string) (*AdminMailing, bool, error) {
	var id int
	err := r.db.QueryRowContext(ctx, `INSERT INTO mailings(text_content,media_type,media_file_id,reply_markup,status,created_at,request_key) VALUES($1,'text','',$2,'pending',NOW(),$3) ON CONFLICT(request_key) WHERE request_key IS NOT NULL DO NOTHING RETURNING id`, text, buttons, key).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	created := err == nil
	row := &AdminMailing{}
	err = r.db.QueryRowContext(ctx, "SELECT id,text_content,reply_markup,status FROM mailings WHERE request_key=$1", key).Scan(&row.ID, &row.Text, &row.Buttons, &row.Status)
	if err != nil {
		return nil, false, err
	}
	if row.Text != text || row.Buttons != buttons {
		return nil, false, ErrMailingRequestConflict
	}
	return row, created, nil
}
func (r *Repository) AdminMailings(ctx context.Context) ([]AdminMailing, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT m.id,m.request_key,m.text_content,COALESCE(m.reply_markup,''),m.status,m.created_at,(SELECT COUNT(*) FROM mailing_deliveries d WHERE d.mailing_id=m.id AND d.status='sent'),(SELECT COUNT(*) FROM mailing_deliveries d WHERE d.mailing_id=m.id AND d.status='blocked') FROM mailings m ORDER BY m.id DESC LIMIT 30`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminMailing{}
	for rows.Next() {
		var row AdminMailing
		if err := rows.Scan(&row.ID, &row.RequestKey, &row.Text, &row.Buttons, &row.Status, &row.CreatedAt, &row.Sent, &row.Blocked); err != nil {
			return nil, err
		}
		if row.RequestKey.Valid {
			row.RequestID = row.RequestKey.UUID.String()
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
func (r *Repository) DisableAdminPromo(ctx context.Context, code string) error {
	result, err := r.db.ExecContext(ctx, "UPDATE promocodes SET expires_at=NOW() WHERE code=$1", code)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type AdminAuditEvent struct {
	ID         int64     `json:"id"`
	ActorID    int       `json:"actor_id"`
	ActorLogin string    `json:"actor_login"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	SubjectID  string    `json:"subject_id"`
	StatusCode int       `json:"status_code"`
	CreatedAt  time.Time `json:"created_at"`
}

func (r *Repository) WriteAdminAudit(ctx context.Context, event AdminAuditEvent) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO admin_audit_events(actor_id,actor_login,method,path,subject_id,status_code) VALUES($1,$2,$3,$4,$5,$6)", event.ActorID, event.ActorLogin, event.Method, event.Path, event.SubjectID, event.StatusCode)
	return err
}
func (r *Repository) AdminAudit(ctx context.Context, before int64) ([]AdminAuditEvent, error) {
	query := "SELECT id,actor_id,actor_login,method,path,subject_id,status_code,created_at FROM admin_audit_events"
	args := []any{}
	if before > 0 {
		query += " WHERE id<$1"
		args = append(args, before)
	}
	query += " ORDER BY id DESC LIMIT 51"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AdminAuditEvent{}
	for rows.Next() {
		var row AdminAuditEvent
		if err := rows.Scan(&row.ID, &row.ActorID, &row.ActorLogin, &row.Method, &row.Path, &row.SubjectID, &row.StatusCode, &row.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
