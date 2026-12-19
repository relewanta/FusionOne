package v1candidate

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/domain/actor"
)

const supportQueueFrom = ` FROM support_tickets t JOIN users u ON u.id=t.user_id
 LEFT JOIN support_read_cursors c ON c.ticket_id=t.id AND c.viewer=$2
 LEFT JOIN LATERAL (SELECT body,sender_type FROM support_messages WHERE ticket_id=t.id ORDER BY message_number DESC LIMIT 1) m ON true
 WHERE ($1='' OR $1='all' OR t.state=$1)
 AND ($3='' OR strpos(lower(concat_ws(' ',t.id::text,t.user_id::text,u.verified_email,u.telegram_id::text,m.body)),lower($3))>0)
 AND (NOT $4 OR m.sender_type='user') `

func (s *SupportStore) Queue(ctx context.Context, q supportdto.QueueQuery) (supportdto.QueuePage, error) {
	page := supportdto.QueuePage{Tickets: []supportdto.Ticket{}}
	p, err := s.principal(ctx)
	if err != nil || p.Kind != actor.Staff {
		return page, actor.ErrForbidden
	}
	if (q.Status != "" && q.Status != "all" && q.Status != "open" && q.Status != "closed") || q.Offset < 0 || q.Offset > 1000000 || !utf8.ValidString(q.Query) || utf8.RuneCountInString(q.Query) > 200 || strings.ContainsRune(q.Query, 0) {
		return page, ErrSupportConflict
	}
	tx, _, err := s.begin(ctx, p, "")
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	viewer := "admin:" + p.ID
	err = tx.QueryRowContext(ctx, `SELECT (SELECT count(*)`+supportQueueFrom+`),
 (SELECT count(*) FROM support_tickets WHERE state='open'),
 (SELECT count(*) FROM support_messages n JOIN support_tickets t ON t.id=n.ticket_id LEFT JOIN support_read_cursors c ON c.ticket_id=t.id AND c.viewer=$2 WHERE t.state='open' AND n.sender_type='user' AND n.message_number>COALESCE(c.message_id,0))`, q.Status, viewer, strings.TrimSpace(q.Query), q.Waiting).Scan(&page.Total, &page.OpenCount, &page.UnreadCount)
	if err != nil {
		return page, err
	}
	if q.Summary {
		page.Total = page.OpenCount
		return page, tx.Commit()
	}
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.user_id,t.state,t.created_at,t.updated_at,COALESCE(t.assigned_admin_id,0),COALESCE(m.body,''),COALESCE(m.sender_type,''),
 (SELECT count(*) FROM support_messages n WHERE n.ticket_id=t.id AND n.sender_type='user' AND n.message_number>COALESCE(c.message_id,0))`+supportQueueFrom+` ORDER BY t.updated_at DESC,t.id DESC LIMIT 100 OFFSET $5`, q.Status, viewer, strings.TrimSpace(q.Query), q.Waiting, q.Offset)
	if err != nil {
		return page, err
	}
	for rows.Next() {
		var t supportdto.Ticket
		if err = rows.Scan(&t.ID, &t.UserID, &t.Status, &t.CreatedAt, &t.UpdatedAt, &t.AssignedAdminID, &t.LastMessage, &t.LastSenderType, &t.UnreadCount); err != nil {
			rows.Close()
			return page, err
		}
		page.Tickets = append(page.Tickets, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return page, err
	}
	return page, tx.Commit()
}

func (s *SupportStore) staffTicket(ctx context.Context, ticket string) (*sql.Tx, error) {
	p, err := s.principal(ctx)
	if err != nil || p.Kind != actor.Staff || !supportUUID(ticket) {
		return nil, actor.ErrForbidden
	}
	tx, _, err := s.begin(ctx, p, ticket)
	return tx, err
}
func (s *SupportStore) ReadTicket(ctx context.Context, ticket string, through int64) error {
	if through < 1 {
		return ErrSupportConflict
	}
	tx, err := s.staffTicket(ctx, ticket)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO support_read_cursors(ticket_id,viewer,message_id)
 SELECT ticket_id,$2,max(message_number) FROM support_messages WHERE ticket_id=$1 AND message_number<=$3 GROUP BY ticket_id
 ON CONFLICT(ticket_id,viewer) DO UPDATE SET message_id=GREATEST(support_read_cursors.message_id,EXCLUDED.message_id)`, ticket, "admin:"+actor.FromContext(ctx).ID, through)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *SupportStore) CloseTicket(ctx context.Context, ticket string) error {
	tx, err := s.staffTicket(ctx, ticket)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM support_tickets WHERE id=$1 FOR UPDATE`, ticket).Scan(&state); err != nil {
		return err
	}
	if state == "closed" {
		return tx.Commit()
	}
	if state != "open" {
		return ErrSupportConflict
	}
	now := s.now().UTC()
	if now.IsZero() {
		return ErrSupportUnavailable
	}
	var revision int64
	if err = tx.QueryRowContext(ctx, `UPDATE support_tickets SET state='closed',revision=revision+1,updated_at=$2 WHERE id=$1 RETURNING revision`, ticket, now).Scan(&revision); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO admin_audit(id,actor,reason,action,safe_diff,occurred_at) VALUES($1,$2,'staff_support_close','support_closed',jsonb_build_object('ticket_id',$3::text,'state','closed','revision',$4::bigint),$5)`, uuid.NewString(), actor.FromContext(ctx).ID, ticket, revision, now)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrSupportUnavailable
	}
	return tx.Commit()
}
