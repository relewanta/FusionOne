package service

import (
	"context"
	"database/sql"
	"github.com/stretchr/testify/require"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"testing"
)

type supportActorStore struct {
	repository.AdminUserRepository
	role    string
	deleted bool
}

func (s supportActorStore) GetByID(context.Context, int) (*repository.AdminUser, error) {
	if s.deleted {
		return nil, sql.ErrNoRows
	}
	return &repository.AdminUser{ID: 7, Role: s.role, TelegramID: 77}, nil
}
func TestSupportActorRejectsBeforeTicketIO(t *testing.T) {
	for _, ch := range []actor.Channel{actor.HTTP, actor.Telegram} {
		for _, state := range []string{"absent", "user", "worker", "deleted", "viewer"} {
			t.Run(string(ch)+"/"+state, func(t *testing.T) {
				// Ticket/storage adapters intentionally absent: unauthorized calls must not reach them.
				svc := &SupportService{repo: &repository.Repository{AdminUser: supportActorStore{role: "viewer", deleted: state == "deleted"}}}
				p := actor.Principal{Kind: actor.Staff, Channel: ch, ID: "7", Role: "admin"}
				if state == "user" {
					p.Kind = actor.User
				}
				if state == "worker" {
					p.Kind = actor.Worker
				}
				ctx := context.Background()
				if state != "absent" {
					ctx = actor.WithContext(ctx, p)
				}
				require.ErrorIs(t, svc.CloseTicket(ctx, "known-ticket"), actor.ErrForbidden)
				require.ErrorIs(t, svc.ReplyToTicket(ctx, ReplyRequest{TicketID: "known-ticket", AdminID: 7}), actor.ErrForbidden)
				_, err := svc.HandleCloseCmdFromGroup(ctx, 42)
				require.ErrorIs(t, err, actor.ErrForbidden)
				require.ErrorIs(t, svc.HandleAdminTopicMessage(ctx, 42, 77, "spoofed", "text", ""), actor.ErrForbidden)
			})
		}
	}
}
