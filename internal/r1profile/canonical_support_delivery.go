package r1profile

import (
	"context"
	"database/sql"
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/notifier"
)

type canonicalSupportReplyDelivery struct {
	db         *sql.DB
	smtp       supportReplyEmailSender
	userDomain string
	now        func() time.Time
}

type supportReplyEmailSender interface {
	SendEmailContext(context.Context, string, string, string) error
}

type pendingSupportReply struct {
	messageID, lease, email, body string
	userID                        uuid.UUID
	allowed                       bool
}

func newCanonicalSupportReplyDelivery(db *sql.DB, cfg *config.Config, now func() time.Time) *canonicalSupportReplyDelivery {
	if db == nil || cfg == nil || cfg.SMTPHost == "" || now == nil {
		return nil
	}
	return &canonicalSupportReplyDelivery{db: db, smtp: notifier.NewSMTPNotifier(cfg), userDomain: cfg.UserDomain, now: now}
}

// Tick is called by the existing R1 scheduler. The reply and outbox row are
// committed together by SupportStore; delivery is at-least-once and leased.
func (w *canonicalSupportReplyDelivery) Tick(ctx context.Context) error {
	for range 10 {
		item, err := w.claim(ctx)
		if err != nil || item == nil {
			return err
		}
		if !item.allowed || item.email == "" {
			if err = w.finish(ctx, item, false, true); err != nil {
				return err
			}
			continue
		}
		body := "<html><body style='font-family:sans-serif'>" +
			"<p>Поддержка ответила на ваше обращение.</p><blockquote>" + html.EscapeString(item.body) + "</blockquote>"
		if link := supportReplyURL(w.userDomain); link != "" {
			body += "<p><a href=\"" + html.EscapeString(link) + "\">Открыть личный кабинет</a></p>"
		}
		body += "</body></html>"
		sendCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		sendErr := w.smtp.SendEmailContext(sendCtx, item.email, "Ответ поддержки", body)
		cancel()
		if err = w.finish(ctx, item, sendErr == nil, false); err != nil {
			return err
		}
		if sendErr != nil {
			return fmt.Errorf("support_reply_delivery_pending")
		}
	}
	return nil
}

func (w *canonicalSupportReplyDelivery) claim(ctx context.Context) (*pendingSupportReply, error) {
	lease := uuid.NewString()
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	item := &pendingSupportReply{lease: lease}
	err = tx.QueryRowContext(ctx, `WITH candidate AS (
	 SELECT q.message_id FROM support_notification_outbox q
	 WHERE q.state IN ('pending','leased') AND q.next_attempt_at<=clock_timestamp()
	 ORDER BY q.next_attempt_at,q.message_id LIMIT 1 FOR UPDATE SKIP LOCKED
	), claimed AS (
	 UPDATE support_notification_outbox q SET state='leased',lease_token=$1,lease_until=clock_timestamp()+interval '2 minutes',
	 attempts=attempts+1,next_attempt_at=clock_timestamp()+interval '2 minutes'
	 FROM candidate c WHERE q.message_id=c.message_id
	 RETURNING q.message_id,q.user_id
	)
	SELECT c.message_id::text,c.user_id,COALESCE(u.verified_email,''),m.body,
	 u.access_state='enabled' AND COALESCE(p.support,true)
	FROM claimed c JOIN support_messages m ON m.id=c.message_id JOIN users u ON u.id=c.user_id
	LEFT JOIN benefit_preferences p ON p.user_id=c.user_id`, lease).Scan(&item.messageID, &item.userID, &item.email, &item.body, &item.allowed)
	if errorsIsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return item, nil
}

func errorsIsNoRows(err error) bool { return err == sql.ErrNoRows }

func (w *canonicalSupportReplyDelivery) finish(ctx context.Context, item *pendingSupportReply, delivered, cancelled bool) error {
	state := "pending"
	var next any = w.now().Add(2 * time.Minute)
	if delivered {
		state = "delivered"
	} else if cancelled {
		state = "cancelled"
	} else {
		// Bounded retry delay; SMTP errors are not persisted or logged.
	}
	result, err := w.db.ExecContext(ctx, `UPDATE support_notification_outbox SET state=$3,lease_token=NULL,lease_until=NULL,
	 delivered_at=CASE WHEN $3='delivered' THEN clock_timestamp() ELSE NULL END,next_attempt_at=$4
	 WHERE message_id=$1 AND lease_token=$2 AND state='leased'`, item.messageID, item.lease, state, next)
	if err != nil {
		return err
	}
	if n, e := result.RowsAffected(); e != nil || n != 1 {
		return fmt.Errorf("support_reply_delivery_lease_lost")
	}
	return nil
}

func supportReplyURL(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	u.Path = "/dashboard"
	q := u.Query()
	q.Set("section", "help")
	q.Set("chat", "1")
	u.RawQuery = q.Encode()
	return strings.TrimSpace(u.String())
}
