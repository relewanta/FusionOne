package repository

import (
	"context"
	"time"
)

type SupportInternalNote struct {
	ID        int64     `json:"id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	Author    string    `json:"author"`
}

func (r *Repository) AddSupportNote(ctx context.Context, ticketID string, adminID int, text string) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO support_internal_notes(ticket_id,admin_id,text) VALUES($1,$2,$3)`, ticketID, adminID, text)
	return err
}

func (r *Repository) SupportNotes(ctx context.Context, ticketID string) ([]SupportInternalNote, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT n.id,n.text,n.created_at,a.name FROM support_internal_notes n JOIN admin_users a ON a.id=n.admin_id WHERE n.ticket_id=$1 ORDER BY n.id DESC LIMIT 50`, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes := []SupportInternalNote{}
	for rows.Next() {
		var note SupportInternalNote
		if err := rows.Scan(&note.ID, &note.Text, &note.CreatedAt, &note.Author); err != nil {
			return nil, err
		}
		notes = append(notes, note)
	}
	return notes, rows.Err()
}

func (r *Repository) AssignSupportTicket(ctx context.Context, ticketID string, adminID int, release, canReleaseOthers bool) (bool, error) {
	query := `UPDATE tickets SET assigned_admin_id=$2 WHERE id=$1 AND status='open' AND (assigned_admin_id IS NULL OR assigned_admin_id=$2)`
	args := []any{ticketID, adminID}
	if release {
		query = `UPDATE tickets SET assigned_admin_id=NULL WHERE id=$1 AND status='open' AND (assigned_admin_id=$2 OR $3)`
		args = append(args, canReleaseOthers)
	}
	result, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
