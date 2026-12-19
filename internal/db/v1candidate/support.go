package v1candidate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	supportdto "remnawave-fusion/internal/contracts/support"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
)

var ErrSupportConflict = errors.New("support request conflict")
var ErrSupportUnavailable = errors.New("support unavailable")

func supportUUID(v string) bool {
	id, err := uuid.Parse(v)
	return err == nil && id != uuid.Nil && id.String() == v
}

type SupportAuthority interface {
	AuthorizeSupport(context.Context, *sql.Tx, actor.Principal, string) error
}
type SupportStore struct {
	db        *sql.DB
	conn      *sql.Conn
	authority SupportAuthority
	now       func() time.Time
}

func NewSupportStore(ctx context.Context, db *sql.DB, a SupportAuthority, now func() time.Time) (*SupportStore, error) {
	if db == nil || a == nil || now == nil || Verify(ctx, db, Fingerprint()) != nil {
		return nil, ErrSupportUnavailable
	}
	return &SupportStore{db: db, authority: a, now: now}, nil
}
func (s *SupportStore) principal(ctx context.Context) (actor.Principal, error) {
	p := actor.FromContext(ctx)
	if p.Channel != actor.HTTP && p.Channel != actor.Telegram {
		return p, actor.ErrForbidden
	}
	if p.Kind == actor.User {
		if !supportUUID(p.ID) || p.Authorize(actor.Self, p.ID) != nil {
			return p, actor.ErrForbidden
		}
	} else if p.Kind == actor.Staff {
		id, err := strconv.Atoi(p.ID)
		if err != nil || id < 1 || strconv.Itoa(id) != p.ID || p.Authorize(actor.Support, "") != nil {
			return p, actor.ErrForbidden
		}
	} else {
		return p, actor.ErrForbidden
	}
	return p, nil
}
func (s *SupportStore) begin(ctx context.Context, p actor.Principal, ticket string) (*sql.Tx, string, error) {
	var tx *sql.Tx
	var err error
	if s.conn != nil {
		tx, err = s.conn.BeginTx(ctx, nil)
	} else {
		tx, err = s.db.BeginTx(ctx, nil)
	}
	if err != nil {
		return nil, "", err
	}
	// Serialize one actor's concurrent requests across transports, including replay.
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "support:"+string(p.Kind)+":"+p.ID); err != nil {
		tx.Rollback()
		return nil, "", err
	}
	owner := p.ID
	if err = s.authority.AuthorizeSupport(ctx, tx, p, owner); err != nil {
		tx.Rollback()
		return nil, "", err
	}
	if p.Kind == actor.Staff && ticket != "" {
		if !supportUUID(ticket) {
			tx.Rollback()
			return nil, "", actor.ErrForbidden
		}
		if err = tx.QueryRowContext(ctx, `SELECT user_id FROM support_tickets WHERE id=$1`, ticket).Scan(&owner); err != nil {
			tx.Rollback()
			return nil, "", actor.ErrForbidden
		}
	}
	return tx, owner, nil
}

const supportColumns = `message_number,ticket_id,sender_type,sender_id,body,created_at,COALESCE(attachment_id::text,''),
 COALESCE((SELECT mime_type FROM files WHERE id=attachment_id),''),
 COALESCE((SELECT original_filename FROM files WHERE id=attachment_id),''),
 COALESCE((SELECT size_bytes FROM files WHERE id=attachment_id),0)`

func scanSupport(row interface{ Scan(...any) error }) (supportdto.Message, error) {
	var m supportdto.Message
	err := row.Scan(&m.ID, &m.TicketID, &m.SenderType, &m.SenderID, &m.Text, &m.CreatedAt, &m.FileID, &m.MediaType, &m.MediaFileName, &m.MediaFileSize)
	if m.FileID != "" {
		m.MediaFileID = "/api/files/" + m.FileID
		if strings.HasPrefix(m.MediaType, "image/") {
			m.MediaType = "photo"
		} else if strings.HasPrefix(m.MediaType, "video/") {
			m.MediaType = "video"
		} else {
			m.MediaType = "document"
		}
	}
	return m, err
}
func (s *SupportStore) Send(ctx context.Context, c supportdto.Command) (supportdto.Message, error) {
	return s.send(ctx, c, "")
}
func (s *SupportStore) send(ctx context.Context, c supportdto.Command, fileID string) (supportdto.Message, error) {
	var empty supportdto.Message
	if (c.Text == "" && fileID == "") || strings.TrimSpace(c.Text) != c.Text || !utf8.ValidString(c.Text) || utf8.RuneCountInString(c.Text) > 4096 || strings.ContainsRune(c.Text, 0) {
		return empty, ErrSupportConflict
	}
	p, err := s.principal(ctx)
	if err != nil {
		return empty, err
	}
	if !supportUUID(c.RequestID) || (c.TicketID != "" && !supportUUID(c.TicketID)) || (p.Kind == actor.Staff && c.TicketID == "") {
		return empty, ErrSupportConflict
	}
	tx, owner, err := s.begin(ctx, p, c.TicketID)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	kind := "user"
	if p.Kind == actor.Staff {
		kind = "admin"
	}
	prior, err := scanSupport(tx.QueryRowContext(ctx, `SELECT `+supportColumns+` FROM support_messages WHERE sender_type=$1 AND sender_id=$2 AND request_key=$3`, kind, p.ID, c.RequestID))
	if err == nil {
		if prior.Text != c.Text || prior.FileID != fileID || (c.TicketID != "" && c.TicketID != prior.TicketID) {
			return empty, ErrSupportConflict
		}
		if err = tx.Commit(); err != nil {
			return empty, err
		}
		return prior, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	now := s.now().UTC()
	if now.IsZero() {
		return empty, ErrSupportUnavailable
	}
	if fileID == "" {
		var reserved bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_file_requests WHERE actor_key=$1 AND request_key=$2)`, kind+":"+p.ID, c.RequestID).Scan(&reserved); err != nil {
			return empty, err
		}
		if reserved {
			return empty, ErrSupportConflict
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO support_ingress_usage(actor_key,day,window_start,requests) VALUES($1,$2::date,$3,1)
 ON CONFLICT(actor_key,day) DO UPDATE SET window_start=GREATEST(support_ingress_usage.window_start,EXCLUDED.window_start),
 requests=CASE WHEN support_ingress_usage.window_start<EXCLUDED.window_start THEN 1 ELSE support_ingress_usage.requests+1 END
 WHERE support_ingress_usage.window_start<EXCLUDED.window_start OR support_ingress_usage.requests<$4`, kind+":"+p.ID, now.Format("2006-01-02"), now.Truncate(time.Minute), supportdto.RequestsPerMinute)
		if err != nil {
			return empty, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return empty, err
		}
		if n != 1 {
			return empty, repository.ErrSupportRate
		}
	} else {
		var matches bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM files WHERE id=$1 AND user_id=$2 AND state='staged' AND support_actor_key=$3 AND support_request_key=$4)`, fileID, owner, kind+":"+p.ID, c.RequestID).Scan(&matches)
		if err != nil {
			return empty, err
		}
		if !matches {
			return empty, ErrSupportConflict
		}
	}

	ticket := c.TicketID
	if p.Kind == actor.User && ticket == "" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM support_tickets WHERE user_id=$1 AND state='open' FOR UPDATE`, owner).Scan(&ticket)
		if errors.Is(err, sql.ErrNoRows) {
			ticket = uuid.NewString()
			_, err = tx.ExecContext(ctx, `INSERT INTO support_tickets(id,user_id,revision,state,created_at,updated_at) VALUES($1,$2,1,'open',$3,$3)`, ticket, owner, now)
		}
		if err != nil {
			return empty, err
		}
	}
	var state string
	if err = tx.QueryRowContext(ctx, `SELECT state FROM support_tickets WHERE id=$1 AND user_id=$2 FOR UPDATE`, ticket, owner).Scan(&state); err != nil || state != "open" {
		return empty, ErrSupportUnavailable
	}
	messageID := uuid.NewString()
	m, err := scanSupport(tx.QueryRowContext(ctx, `INSERT INTO support_messages(id,ticket_id,user_id,body,sender_type,sender_id,request_key,created_at,attachment_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid) RETURNING `+supportColumns, messageID, ticket, owner, c.Text, kind, p.ID, c.RequestID, now, fileID))
	if err != nil {
		return empty, err
	}
	if p.Kind == actor.Staff {
		if _, err = tx.ExecContext(ctx, `INSERT INTO support_notification_outbox(message_id,user_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, messageID, owner); err != nil {
			return empty, err
		}
	}
	if fileID != "" {
		result, err := tx.ExecContext(ctx, `UPDATE files SET state='attached' WHERE id=$1 AND state='staged' AND user_id=$2`, fileID, owner)
		if err != nil {
			return empty, err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return empty, ErrSupportUnavailable
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE support_tickets SET revision=revision+1,updated_at=$2 WHERE id=$1`, ticket, now); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return m, nil
}
func (s *SupportStore) Messages(ctx context.Context, ticket string, before int64) ([]supportdto.Message, bool, error) {
	p, err := s.principal(ctx)
	if err != nil {
		return nil, false, err
	}
	if p.Kind == actor.Staff && !supportUUID(ticket) {
		return nil, false, actor.ErrForbidden
	}
	if before < 0 {
		return nil, false, ErrSupportUnavailable
	}
	tx, owner, err := s.begin(ctx, p, ticket)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if ticket != "" {
		var owns bool
		if !supportUUID(ticket) || tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_tickets WHERE id=$1 AND user_id=$2)`, ticket, owner).Scan(&owns) != nil || !owns {
			return nil, false, actor.ErrForbidden
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+supportColumns+` FROM support_messages WHERE user_id=$1 AND ($2='' OR ticket_id=NULLIF($2,'')::uuid) AND ($3::bigint=0 OR message_number<$3) ORDER BY message_number DESC LIMIT 101`, owner, ticket, before)
	if err != nil {
		return nil, false, err
	}
	list := []supportdto.Message{}
	for rows.Next() {
		m, e := scanSupport(rows)
		if e != nil {
			rows.Close()
			return nil, false, e
		}
		list = append(list, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, false, err
	}
	more := len(list) > 100
	if more {
		list = list[:100]
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	if err = tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("support read commit: %w", err)
	}
	return list, more, nil
}

func (s *SupportStore) State(ctx context.Context) (supportdto.State, error) {
	var state supportdto.State
	p, err := s.principal(ctx)
	if err != nil || p.Kind != actor.User {
		return state, actor.ErrForbidden
	}
	tx, owner, err := s.begin(ctx, p, "")
	if err != nil {
		return state, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM support_messages m LEFT JOIN support_read_cursors c ON c.ticket_id=m.ticket_id AND c.viewer=$2 WHERE m.user_id=$1 AND m.sender_type='admin' AND m.message_number>COALESCE(c.message_id,0)),
 COALESCE((SELECT max(message_number) FROM support_messages WHERE user_id=$1),0),
 COALESCE((SELECT body FROM support_messages WHERE user_id=$1 ORDER BY message_number DESC LIMIT 1),''),
 COALESCE((SELECT sender_type FROM support_messages WHERE user_id=$1 ORDER BY message_number DESC LIMIT 1),''),
 COALESCE((SELECT state FROM support_tickets WHERE user_id=$1 ORDER BY updated_at DESC,id DESC LIMIT 1),''),
 COALESCE((SELECT id::text FROM support_tickets WHERE user_id=$1 ORDER BY updated_at DESC,id DESC LIMIT 1),'')`, owner, "user:"+owner).Scan(&state.UnreadCount, &state.LatestMessageID, &state.LastMessage, &state.LastSenderType, &state.TicketStatus, &state.TicketID)
	if err != nil {
		return state, err
	}
	if err = tx.Commit(); err != nil {
		return supportdto.State{}, err
	}
	return state, nil
}
func (s *SupportStore) Read(ctx context.Context, through int64) error {
	p, err := s.principal(ctx)
	if err != nil || p.Kind != actor.User || through < 1 {
		return actor.ErrForbidden
	}
	tx, owner, err := s.begin(ctx, p, "")
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO support_read_cursors(ticket_id,viewer,message_id)
 SELECT ticket_id,$2,max(message_number) FROM support_messages WHERE user_id=$1 AND message_number<=$3 GROUP BY ticket_id
 ON CONFLICT(ticket_id,viewer) DO UPDATE SET message_id=GREATEST(support_read_cursors.message_id,EXCLUDED.message_id)`, owner, "user:"+owner, through)
	if err != nil {
		return err
	}
	return tx.Commit()
}
