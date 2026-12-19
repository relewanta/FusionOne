package service

import (
	"context"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"strconv"
)

// Revalidate membership before reading a ticket, performing I/O or mutating it.
// Actor metadata is established by server adapters, never by a request body.
func (s *SupportService) currentSupportActor(ctx context.Context) (*repository.AdminUser, error) {
	p := actor.FromContext(ctx)
	id, err := strconv.Atoi(p.ID)
	if err != nil || id <= 0 || p.Kind != actor.Staff || (p.Channel != actor.HTTP && p.Channel != actor.Telegram) || s.repo == nil || s.repo.AdminUser == nil {
		return nil, actor.ErrForbidden
	}
	admin, err := s.repo.AdminUser.GetByID(ctx, id)
	if err != nil || admin == nil || admin.ID != id {
		return nil, actor.ErrForbidden
	}
	p.Role = admin.Role
	if p.Authorize(actor.Support, "") != nil || (p.Channel == actor.Telegram && admin.TelegramID <= 0) {
		return nil, actor.ErrForbidden
	}
	return admin, nil
}
