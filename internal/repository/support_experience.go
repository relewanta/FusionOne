package repository

import (
	"context"
	"database/sql"
	"fmt"
	"github.com/google/uuid"
)

const supportTicketFrom = ` FROM tickets t LEFT JOIN users u ON u.id=t.user_id
 LEFT JOIN support_read_cursors c ON c.ticket_id=t.id AND c.viewer=$2
 LEFT JOIN LATERAL (SELECT text,sender_type,media_file_id FROM ticket_messages WHERE ticket_id=t.id ORDER BY id DESC LIMIT 1) m ON TRUE
 WHERE ($1='' OR $1='all' OR t.status=$1) AND ($3='' OR strpos(lower(concat_ws(' ',t.id,t.user_id::text,u.tg_username,u.email,m.text)),lower($3))>0)
 AND (NOT $4 OR m.sender_type='user') `

func listSupportTickets(ctx context.Context, db DBTX, status, viewer string) ([]Ticket, error) {
	return supportTicketsPage(ctx, db, status, viewer, "", false, 500, 0)
}
func supportTicketsPage(ctx context.Context, db DBTX, status, viewer, query string, waiting bool, limit, offset int) ([]Ticket, error) {
	rows, err := db.QueryContext(ctx, `SELECT t.id,t.user_id,COALESCE(t.support_thread_id,0),t.status,COALESCE(t.assigned_admin_id,0),t.created_at,t.updated_at,
 COALESCE(NULLIF(u.tg_username,''),u.email,''),COALESCE(u.vpn_username,''),u.expire_at,COALESCE(u.devices_count,0),
 CASE WHEN m.media_file_id<>'' AND COALESCE(m.text,'')='' THEN 'Вложение' ELSE COALESCE(m.text,'') END,COALESCE(m.sender_type,''),
 (SELECT COUNT(*) FROM ticket_messages n WHERE n.ticket_id=t.id AND n.sender_type='user' AND n.id>COALESCE(c.message_id,0))`+supportTicketFrom+` ORDER BY t.updated_at DESC,t.id DESC LIMIT $5 OFFSET $6`, status, viewer, query, waiting, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Ticket{}
	for rows.Next() {
		var t Ticket
		if err := rows.Scan(&t.ID, &t.UserID, &t.SupportThreadID, &t.Status, &t.AssignedAdminID, &t.CreatedAt, &t.UpdatedAt, &t.TgUsername, &t.VpnUsername, &t.ExpireAt, &t.Devices, &t.LastMessage, &t.LastSenderType, &t.UnreadCount); err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

type SupportQueuePage struct {
	Tickets                       []Ticket
	Total, OpenCount, UnreadCount int
}

func (r *Repository) SupportQueue(ctx context.Context, status string, adminID int, query string, waiting bool, offset int) (SupportQueuePage, error) {
	viewer := fmt.Sprintf("admin:%d", adminID)
	var p SupportQueuePage
	var err error
	p.Tickets, err = supportTicketsPage(ctx, r.db, status, viewer, query, waiting, 100, offset)
	if err != nil {
		return p, err
	}
	err = r.db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*)`+supportTicketFrom+`),
 (SELECT COUNT(*) FROM tickets WHERE status='open'),
 (SELECT COUNT(*) FROM ticket_messages n JOIN tickets t ON t.id=n.ticket_id LEFT JOIN support_read_cursors c ON c.ticket_id=t.id AND c.viewer=$2 WHERE t.status='open' AND n.sender_type='user' AND n.id>COALESCE(c.message_id,0))`, status, viewer, query, waiting).Scan(&p.Total, &p.OpenCount, &p.UnreadCount)
	return p, err
}

type SupportState struct {
	UnreadCount     int    `json:"unread_count"`
	LatestMessageID int    `json:"latest_message_id"`
	LastMessage     string `json:"last_message"`
	LastSenderType  string `json:"last_sender_type"`
	TicketStatus    string `json:"ticket_status"`
	TicketID        string `json:"ticket_id"`
}

func (r *Repository) UserSupportState(ctx context.Context, userID uuid.UUID) (SupportState, error) {
	var s SupportState
	err := r.db.QueryRowContext(ctx, `SELECT
 (SELECT COUNT(*) FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id LEFT JOIN support_read_cursors c ON c.ticket_id=t.id AND c.viewer=$2 WHERE t.user_id=$1 AND m.sender_type='admin' AND m.id>COALESCE(c.message_id,0)),
 COALESCE((SELECT MAX(m.id) FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id WHERE t.user_id=$1),0),
 COALESCE((SELECT m.text FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id WHERE t.user_id=$1 ORDER BY m.id DESC LIMIT 1),''),
 COALESCE((SELECT m.sender_type FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id WHERE t.user_id=$1 ORDER BY m.id DESC LIMIT 1),''),
 COALESCE((SELECT status FROM tickets WHERE user_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),''),
 COALESCE((SELECT id FROM tickets WHERE user_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),'')`, userID, "user:"+userID.String()).Scan(&s.UnreadCount, &s.LatestMessageID, &s.LastMessage, &s.LastSenderType, &s.TicketStatus, &s.TicketID)
	return s, err
}

// Cursor is clamped to an existing message belonging to this user/ticket, and never moves backwards.
func (r *Repository) ReadUserSupport(ctx context.Context, userID uuid.UUID, through int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO support_read_cursors(ticket_id,viewer,message_id)
 SELECT t.id,$2,MAX(m.id) FROM tickets t JOIN ticket_messages m ON m.ticket_id=t.id
 WHERE t.user_id=$1 AND m.id<=$3 GROUP BY t.id
 ON CONFLICT(ticket_id,viewer) DO UPDATE SET message_id=GREATEST(support_read_cursors.message_id,EXCLUDED.message_id)`, userID, "user:"+userID.String(), through)
	return err
}
func (r *Repository) ReadAdminSupport(ctx context.Context, ticketID string, adminID, through int) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO support_read_cursors(ticket_id,viewer,message_id)
 SELECT ticket_id,$2,MAX(id) FROM ticket_messages WHERE ticket_id=$1 AND id<=$3 GROUP BY ticket_id
 ON CONFLICT(ticket_id,viewer) DO UPDATE SET message_id=GREATEST(support_read_cursors.message_id,EXCLUDED.message_id)`, ticketID, fmt.Sprintf("admin:%d", adminID), through)
	return err
}

// Stable IDs, bounded history. A user sees replies even after closing a ticket.
func (r *Repository) SupportMessagesPage(ctx context.Context, userID *uuid.UUID, ticketID string, before int) ([]TicketMessage, bool, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT m.id,m.ticket_id,m.sender_type,m.sender_id,COALESCE(m.sender_name,''),COALESCE(m.text,''),COALESCE(m.media_type,''),COALESCE(m.media_file_id,''),m.created_at,COALESCE(f.original_filename,''),COALESCE(f.size,0)
 FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id LEFT JOIN files f ON f.id=m.media_file_id
 WHERE (($1::uuid IS NOT NULL AND t.user_id=$1) OR ($1::uuid IS NULL AND m.ticket_id=$2)) AND ($3=0 OR m.id<$3)
 ORDER BY m.id DESC LIMIT 101`, userID, ticketID, before)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	list := []TicketMessage{}
	for rows.Next() {
		var m TicketMessage
		if err := rows.Scan(&m.ID, &m.TicketID, &m.SenderType, &m.SenderID, &m.SenderName, &m.Text, &m.MediaType, &m.MediaFileID, &m.CreatedAt, &m.MediaFileName, &m.MediaFileSize); err != nil {
			return nil, false, err
		}
		list = append(list, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(list) > 100
	if more {
		list = list[:100]
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list, more, nil
}

type SupportNotification struct {
	MessageID int
	UserID    uuid.UUID
	Text      string
	Lease     string
	Attempts  int
}

func (r *Repository) ClaimSupportNotification(ctx context.Context) (*SupportNotification, error) {
	n := &SupportNotification{Lease: uuid.NewString()}
	err := r.db.QueryRowContext(ctx, `WITH due AS (
 SELECT message_id FROM support_notifications WHERE delivered_at IS NULL AND cancelled_at IS NULL AND failed_at IS NULL AND next_attempt_at<=NOW() ORDER BY next_attempt_at,message_id FOR UPDATE SKIP LOCKED LIMIT 1
 ) UPDATE support_notifications n SET attempts=attempts+1,lease=$1,next_attempt_at=NOW()+INTERVAL '90 seconds'
 FROM due,ticket_messages m WHERE n.message_id=due.message_id AND m.id=n.message_id RETURNING n.message_id,n.user_id,m.text,n.attempts`, n.Lease).Scan(&n.MessageID, &n.UserID, &n.Text, &n.Attempts)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return n, err
}
func (r *Repository) FinishSupportNotification(ctx context.Context, n *SupportNotification, deliveryErr error) error {
	if deliveryErr == nil {
		_, err := r.db.ExecContext(ctx, `UPDATE support_notifications SET delivered_at=NOW(),lease='',last_error='' WHERE message_id=$1 AND lease=$2`, n.MessageID, n.Lease)
		return err
	}
	delay := min(3600, 10*(1<<min(n.Attempts, 8)))
	// Store a generic failure, never provider responses that may contain private data.
	_, err := r.db.ExecContext(ctx, `UPDATE support_notifications SET lease='',last_error='delivery_failed',next_attempt_at=NOW()+($3*INTERVAL '1 second') WHERE message_id=$1 AND lease=$2`, n.MessageID, n.Lease, delay)
	return err
}
func (r *Repository) CancelSupportNotification(ctx context.Context, n *SupportNotification, reason string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE support_notifications SET cancelled_at=NOW(),lease='',last_error=$3 WHERE message_id=$1 AND lease=$2`, n.MessageID, n.Lease, reason)
	return err
}

func supportRequest(ctx context.Context, db DBTX, kind, sender, key, fingerprint string) (int, error) {
	var id int
	var actual string
	err := db.QueryRowContext(ctx, `SELECT id,request_fingerprint FROM ticket_messages WHERE sender_type=$1 AND sender_id=$2 AND request_key=$3::uuid`, kind, sender, key).Scan(&id, &actual)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if actual != fingerprint {
		return 0, fmt.Errorf("ключ отправки уже использован для другого сообщения")
	}
	return id, nil
}
func (r *Repository) SupportRequest(ctx context.Context, kind, sender, key, fingerprint string) (int, error) {
	return supportRequest(ctx, r.db, kind, sender, key, fingerprint)
}

// The committed message determines the attachment, including idempotent replays.
// Scope by the authenticated sender, never by a client-provided file ID.
type SupportAttachmentSummary struct {
	OriginalSize int64  `json:"original_size"`
	StoredSize   int64  `json:"stored_size"`
	MimeType     string `json:"mime_type"`
	FileName     string `json:"file_name"`
}

func (r *Repository) SupportAttachmentSummary(ctx context.Context, kind, sender, key string, originalSize int64) *SupportAttachmentSummary {
	if originalSize <= 0 || key == "" {
		return nil
	}
	summary := &SupportAttachmentSummary{OriginalSize: originalSize}
	err := r.db.QueryRowContext(ctx, `SELECT f.size,f.mime_type,f.original_filename
		FROM ticket_messages m JOIN files f ON f.id=m.media_file_id
		WHERE m.sender_type=$1 AND m.sender_id=$2 AND m.request_key=$3::uuid`, kind, sender, key).
		Scan(&summary.StoredSize, &summary.MimeType, &summary.FileName)
	if err != nil {
		return nil
	} // Failure of optional feedback must not turn a committed send into an error.
	return summary
}

func (r *Repository) UserOwnsSupportFile(ctx context.Context, userID uuid.UUID, fileID string) (bool, error) {
	var owns bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ticket_messages m JOIN tickets t ON t.id=m.ticket_id WHERE t.user_id=$1 AND m.media_file_id=$2)`, userID, fileID).Scan(&owns)
	return owns, err
}

func (r *Repository) SupportQueueCounters(ctx context.Context, adminID int) (int, int, error) {
	var open, unread int
	err := r.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM tickets WHERE status='open'),(SELECT count(*) FROM ticket_messages n JOIN tickets t ON t.id=n.ticket_id LEFT JOIN support_read_cursors c ON c.ticket_id=t.id AND c.viewer=$1 WHERE t.status='open' AND n.sender_type='user' AND n.id>COALESCE(c.message_id,0))`, fmt.Sprintf("admin:%d", adminID)).Scan(&open, &unread)
	return open, unread, err
}
