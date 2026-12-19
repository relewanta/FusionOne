package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type Ticket struct {
	ID              string       `json:"id"`
	UserID          uuid.UUID    `json:"user_id"`
	SupportThreadID int          `json:"support_thread_id"`
	Status          string       `json:"status"`
	AssignedAdminID int          `json:"assigned_admin_id"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
	TgUsername      string       `json:"tg_username,omitempty"`
	VpnUsername     string       `json:"vpn_username,omitempty"`
	ExpireAt        sql.NullTime `json:"expire_at,omitempty"`
	Devices         int          `json:"devices,omitempty"`
	LastMessage     string       `json:"last_message"`
	LastSenderType  string       `json:"last_sender_type"`
	UnreadCount     int          `json:"unread_count"`
}

type TicketMessage struct {
	ID                 int       `json:"id"`
	TicketID           string    `json:"ticket_id"`
	SenderType         string    `json:"sender_type"`
	SenderID           string    `json:"sender_id"`
	SenderName         string    `json:"sender_name"`
	Text               string    `json:"text"`
	MediaType          string    `json:"media_type"`
	MediaFileID        string    `json:"media_file_id"`
	MediaFileName      string    `json:"media_file_name,omitempty"`
	MediaFileSize      int64     `json:"media_file_size,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	RequestKey         string    `json:"-"`
	RequestFingerprint string    `json:"-"`
	Replayed           bool      `json:"-"`
}

type SupportTemplate struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
}

type TicketRepository interface {
	Create(ctx context.Context, id string, userID uuid.UUID) error
	GetByID(ctx context.Context, id string) (*Ticket, error)
	GetOpenByThreadID(ctx context.Context, threadID int) (*Ticket, error)
	GetOpenByUserID(ctx context.Context, userID uuid.UUID) (*Ticket, error)
	UpdateStatus(ctx context.Context, id string, status string) error
	UpdateThreadID(ctx context.Context, id string, threadID int) error
	AssignAdmin(ctx context.Context, id string, adminID int) error
	ListAllWithDetails(ctx context.Context, status string) ([]Ticket, error)
	CreateMessage(ctx context.Context, msg *TicketMessage) error
	GetTicketMessages(ctx context.Context, ticketID string) ([]TicketMessage, error)
	ClearMessageMedia(ctx context.Context, fileID string) error
	ListTemplates(ctx context.Context) ([]SupportTemplate, error)
	CreateTemplate(ctx context.Context, title, text string) error
	DeleteTemplate(ctx context.Context, id int) error
}

type ticketRepo struct {
	db DBTX
}

func (r *ticketRepo) Create(ctx context.Context, id string, userID uuid.UUID) error {
	now := time.Now().UTC()
	_, err := r.db.ExecContext(ctx, "INSERT INTO tickets (id, user_id, status, created_at, updated_at) VALUES ($1, $2, 'open', $3, $4)", id, userID, now, now)
	return err
}

func (r *ticketRepo) GetByID(ctx context.Context, id string) (*Ticket, error) {
	row := r.db.QueryRowContext(ctx, "SELECT id, user_id, COALESCE(support_thread_id, 0), status, COALESCE(assigned_admin_id, 0), created_at, updated_at FROM tickets WHERE id = $1", id)
	var t Ticket
	if err := row.Scan(&t.ID, &t.UserID, &t.SupportThreadID, &t.Status, &t.AssignedAdminID, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *ticketRepo) GetOpenByThreadID(ctx context.Context, threadID int) (*Ticket, error) {
	row := r.db.QueryRowContext(ctx, "SELECT id, user_id, status, COALESCE(assigned_admin_id, 0), created_at, updated_at FROM tickets WHERE support_thread_id = $1 AND status = 'open'", threadID)
	var t Ticket
	t.SupportThreadID = threadID
	if err := row.Scan(&t.ID, &t.UserID, &t.Status, &t.AssignedAdminID, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *ticketRepo) GetOpenByUserID(ctx context.Context, userID uuid.UUID) (*Ticket, error) {
	row := r.db.QueryRowContext(ctx, "SELECT id, COALESCE(support_thread_id, 0), status, COALESCE(assigned_admin_id, 0), created_at, updated_at FROM tickets WHERE user_id = $1 AND status = 'open'", userID)
	var t Ticket
	t.UserID = userID
	if err := row.Scan(&t.ID, &t.SupportThreadID, &t.Status, &t.AssignedAdminID, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

func (r *ticketRepo) UpdateStatus(ctx context.Context, id string, status string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE tickets SET status = $1, updated_at = $2 WHERE id = $3", status, time.Now().UTC(), id)
	return err
}

func (r *ticketRepo) UpdateThreadID(ctx context.Context, id string, threadID int) error {
	_, err := r.db.ExecContext(ctx, "UPDATE tickets SET support_thread_id = $1, updated_at = $2 WHERE id = $3", threadID, time.Now().UTC(), id)
	return err
}

func (r *ticketRepo) AssignAdmin(ctx context.Context, id string, adminID int) error {
	_, err := r.db.ExecContext(ctx, "UPDATE tickets SET assigned_admin_id = $1, updated_at = $2 WHERE id = $3", adminID, time.Now().UTC(), id)
	return err
}

func (r *ticketRepo) ListAllWithDetails(ctx context.Context, status string) ([]Ticket, error) {
	return listSupportTickets(ctx, r.db, status, "admin:0")
}

func (r *ticketRepo) CreateMessage(ctx context.Context, msg *TicketMessage) error {
	// Lock ticket before accepting a message: closing cannot race with a reply.
	now := time.Now().UTC()
	err := r.db.QueryRowContext(ctx, `WITH live AS (
      SELECT id,user_id FROM tickets WHERE id=$1 AND status='open' FOR UPDATE
    ), attachment AS (
      SELECT id FROM files WHERE id=$7 AND support_state='ready' FOR UPDATE
    ), inserted AS (
      INSERT INTO ticket_messages(ticket_id,sender_type,sender_id,sender_name,text,media_type,media_file_id,created_at,request_key,request_fingerprint)
      SELECT id,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid,$10 FROM live WHERE ($7='' OR EXISTS(SELECT 1 FROM attachment)) ON CONFLICT(sender_type,sender_id,request_key) WHERE request_key IS NOT NULL DO NOTHING RETURNING id,ticket_id,sender_type
    ), touched AS (
      UPDATE tickets SET updated_at=$8 WHERE id IN (SELECT ticket_id FROM inserted)
    ), notified AS (
      INSERT INTO support_notifications(message_id,user_id)
      SELECT i.id,t.user_id FROM inserted i JOIN live t ON i.ticket_id=t.id WHERE i.sender_type='admin'
    ) SELECT id FROM inserted`, msg.TicketID, msg.SenderType, msg.SenderID, msg.SenderName, msg.Text, msg.MediaType, msg.MediaFileID, now, msg.RequestKey, msg.RequestFingerprint).Scan(&msg.ID)
	if err == sql.ErrNoRows {
		if msg.RequestKey != "" {
			if id, lookupErr := supportRequest(ctx, r.db, msg.SenderType, msg.SenderID, msg.RequestKey, msg.RequestFingerprint); lookupErr == nil && id > 0 {
				msg.ID = id
				msg.Replayed = true
				return nil
			} else if lookupErr != nil {
				return lookupErr
			}
		}
		return fmt.Errorf("обращение уже закрыто")
	}
	if err == nil {
		msg.CreatedAt = now
	}
	return err
}

func (r *ticketRepo) GetTicketMessages(ctx context.Context, ticketID string) ([]TicketMessage, error) {
	query := `
		SELECT id, ticket_id, sender_type, sender_id, COALESCE(sender_name, ''), COALESCE(text, ''), COALESCE(media_type, ''), COALESCE(media_file_id, ''), created_at
		FROM ticket_messages WHERE ticket_id = $1 ORDER BY id ASC`
	rows, err := r.db.QueryContext(ctx, query, ticketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var msgs []TicketMessage
	for rows.Next() {
		var m TicketMessage
		if err := rows.Scan(&m.ID, &m.TicketID, &m.SenderType, &m.SenderID, &m.SenderName, &m.Text, &m.MediaType, &m.MediaFileID, &m.CreatedAt); err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	if msgs == nil {
		msgs = []TicketMessage{}
	}
	return msgs, rows.Err()
}

func (r *ticketRepo) ClearMessageMedia(ctx context.Context, fileID string) error {
	_, err := r.db.ExecContext(ctx, "UPDATE ticket_messages SET media_file_id = '', text = CASE WHEN text = '' THEN '[Файл удален]' ELSE text || ' [Файл удален]' END WHERE media_file_id = $1", fileID)
	return err
}

func (r *ticketRepo) ListTemplates(ctx context.Context) ([]SupportTemplate, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT id, title, text, created_at FROM support_templates ORDER BY id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []SupportTemplate
	for rows.Next() {
		var t SupportTemplate
		if err := rows.Scan(&t.ID, &t.Title, &t.Text, &t.CreatedAt); err == nil {
			list = append(list, t)
		}
	}
	if list == nil {
		list = []SupportTemplate{}
	}
	return list, rows.Err()
}

func (r *ticketRepo) CreateTemplate(ctx context.Context, title, text string) error {
	_, err := r.db.ExecContext(ctx, "INSERT INTO support_templates (title, text, created_at) VALUES ($1, $2, $3)", title, text, time.Now().UTC())
	return err
}

func (r *ticketRepo) DeleteTemplate(ctx context.Context, id int) error {
	_, err := r.db.ExecContext(ctx, "DELETE FROM support_templates WHERE id = $1", id)
	return err
}
