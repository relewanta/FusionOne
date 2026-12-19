package repository

import (
	"context"
	"strings"
)

// Optional acknowledgement data. A lookup failure must never turn a committed
// send into an error and provoke a duplicate upload.
func (r *Repository) SupportMessageForRequest(ctx context.Context, kind, sender, key string) *TicketMessage {
	if key == "" {
		return nil
	}
	var m TicketMessage
	err := r.db.QueryRowContext(ctx, `SELECT m.id,m.ticket_id,m.sender_type,m.sender_id,COALESCE(m.sender_name,''),COALESCE(m.text,''),COALESCE(m.media_type,''),COALESCE(m.media_file_id,''),m.created_at,COALESCE(f.original_filename,''),COALESCE(f.size,0)
 FROM ticket_messages m LEFT JOIN files f ON f.id=m.media_file_id
 WHERE m.sender_type=$1 AND m.sender_id=$2 AND m.request_key=$3::uuid`, kind, sender, key).
		Scan(&m.ID, &m.TicketID, &m.SenderType, &m.SenderID, &m.SenderName, &m.Text, &m.MediaType, &m.MediaFileID, &m.CreatedAt, &m.MediaFileName, &m.MediaFileSize)
	if err != nil {
		return nil
	}
	if m.MediaFileID != "" && !strings.HasPrefix(m.MediaFileID, "http") {
		m.MediaFileID = "/api/files/" + m.MediaFileID
	}
	return &m
}
