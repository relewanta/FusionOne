package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/domain/traffic"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"time"
)

type ExhaustionOutbox interface {
	Claim(context.Context, int) ([]traffic.ExhaustionNotice, error)
	Current(context.Context, traffic.ExhaustionNotice) (bool, error)
	Finish(context.Context, traffic.ExhaustionNotice, bool, bool, time.Time) error
	LeaseDuration() time.Duration
	Now(context.Context) (time.Time, error)
}
type ExhaustionPreferences interface {
	NotificationPreferences(context.Context, uuid.UUID) (repository.NotificationPreferences, error)
}
type ExhaustionApproval func(context.Context, uuid.UUID) error

var ErrExhaustionPending = errors.New("exhaustion_delivery_remains_pending")

type ExhaustionDelivery struct {
	outbox  ExhaustionOutbox
	prefs   ExhaustionPreferences
	sender  notifier.Notifier
	approve ExhaustionApproval
	worker  string
	batch   int
	timeout time.Duration
	topup   string
}

func NewExhaustionDelivery(q ExhaustionOutbox, p ExhaustionPreferences, n notifier.Notifier, approve ExhaustionApproval, worker string, batch int, timeout time.Duration, topup string) (*ExhaustionDelivery, error) {
	if q == nil || p == nil || n == nil || approve == nil || worker == "" || batch < 1 || batch > 100 || timeout <= 0 || timeout > time.Minute || q.LeaseDuration() < time.Duration(batch)*(timeout+2*time.Second) {
		return nil, ErrExhaustionPending
	}
	return &ExhaustionDelivery{q, p, n, approve, worker, batch, timeout, topup}, nil
}

// Only explicitly bound by the R1 scheduler; construction never sends messages.
func (s *ExhaustionDelivery) Tick(ctx context.Context) error {
	return s.Run(actor.WithContext(ctx, actor.Principal{Kind: actor.Worker, Channel: actor.Job, ID: s.worker}))
}
func (s *ExhaustionDelivery) Run(ctx context.Context) error {
	p := actor.FromContext(ctx)
	if p.Kind != actor.Worker || p.Channel != actor.Job || p.ID != s.worker || p.AccountID != "" {
		return actor.ErrForbidden
	}
	claims, err := s.outbox.Claim(ctx, s.batch)
	if err != nil {
		return err
	}
	pending := false
	for _, n := range claims {
		if err = ctx.Err(); err != nil {
			return err
		}
		attempt, cancel := context.WithTimeout(ctx, s.timeout)
		delivered, drop, notBefore, e := s.send(attempt, n)
		cancel()
		persist, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		ack := s.outbox.Finish(persist, n, delivered, drop, notBefore)
		stop()
		if e != nil || ack != nil {
			pending = true
		}
	}
	if pending {
		return ErrExhaustionPending
	}
	return nil
}
func (s *ExhaustionDelivery) send(ctx context.Context, n traffic.ExhaustionNotice) (bool, bool, time.Time, error) {
	zero := time.Time{}
	current, err := s.outbox.Current(ctx, n)
	if err != nil {
		return false, false, zero, err
	}
	if !current {
		return false, true, zero, nil
	}
	owner, err := uuid.Parse(n.OwnerID)
	if err != nil {
		return false, false, zero, ErrExhaustionPending
	}
	prefs, err := s.prefs.NotificationPreferences(ctx, owner)
	if err != nil {
		return false, false, zero, err
	}
	if err = prefs.Validate(); err != nil {
		return false, false, zero, err
	}
	if !prefs.Traffic {
		return false, true, zero, nil
	}
	now, err := s.outbox.Now(ctx)
	if err != nil {
		return false, false, zero, err
	}
	if next := prefs.NextAllowedTime(now); next.After(now) {
		return false, false, next, ErrExhaustionPending
	}
	if err = s.approve(ctx, owner); err != nil {
		return false, false, zero, err
	}
	var markup *tele.ReplyMarkup
	if s.topup != "" {
		markup = &tele.ReplyMarkup{}
		markup.Inline(markup.Row(markup.WebApp("Добавить трафик", &tele.WebApp{URL: s.topup})))
	}
	err = s.sender.SendWithMarkup(ctx, owner, bypassExhaustedMessage, markup)
	var deferred *notifier.DeferredNotificationError
	if errors.As(err, &deferred) {
		return false, false, deferred.Until, err
	}
	return err == nil, false, zero, err
}
