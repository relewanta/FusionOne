package bot

import (
	"context"
	"database/sql"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/repository"
	"testing"
)

type actorAdminStore struct {
	repository.AdminUserRepository
	role string
}

func (s actorAdminStore) GetByTelegramID(context.Context, int64) (*repository.AdminUser, error) {
	if s.role == "deleted" {
		return nil, sql.ErrNoRows
	}
	return &repository.AdminUser{ID: 7, Role: s.role}, nil
}

type actorBotContext struct {
	tele.Context
	sent int
}

func (c *actorBotContext) Sender() *tele.User                     { return &tele.User{ID: 77} }
func (c *actorBotContext) Send(interface{}, ...interface{}) error { c.sent++; return nil }
func TestAdminMenuRejectsNonStaffRoles(t *testing.T) {
	for _, role := range []string{"deleted", "", "user", "owner", "ADMIN"} {
		t.Run(role, func(t *testing.T) {
			c := &actorBotContext{}
			h := &Handler{repo: &repository.Repository{AdminUser: actorAdminStore{role: role}}}
			if err := h.handleAdminMenu(c); err != nil {
				t.Fatal(err)
			}
			if c.sent != 0 {
				t.Fatal("nonstaff reached menu")
			}
		})
	}
}
