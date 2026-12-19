package service

import (
	"context"
	"errors"
	supportdto "remnawave-fusion/internal/contracts/support"
	"strings"
	"unicode/utf8"
)

var ErrSupportText = errors.New("support text must contain 1 to 4096 characters")

func (s *SupportService) WithR1Support(port supportdto.Store) (*SupportService, error) {
	if s == nil || port == nil {
		return nil, errors.New("canonical support unavailable")
	}
	copy := *s
	copy.r1 = port
	return &copy, nil
}
func (s *SupportService) SendR1Support(ctx context.Context, c supportdto.Command) (supportdto.Message, error) {
	c.Text = strings.TrimSpace(c.Text)
	if ValidateSupportMessage(c.Text, nil, "") != nil || !utf8.ValidString(c.Text) || strings.ContainsRune(c.Text, 0) {
		return supportdto.Message{}, ErrSupportText
	}
	if s == nil || s.r1 == nil {
		return supportdto.Message{}, errors.New("canonical support unavailable")
	}
	return s.r1.Send(ctx, c)
}
func (s *SupportService) R1SupportMessages(ctx context.Context, ticket string, before int64) ([]supportdto.Message, bool, error) {
	if s == nil || s.r1 == nil {
		return nil, false, errors.New("canonical support unavailable")
	}
	return s.r1.Messages(ctx, ticket, before)
}

func (s *SupportService) R1SupportState(ctx context.Context) (supportdto.State, error) {
	return s.r1.State(ctx)
}
func (s *SupportService) ReadR1Support(ctx context.Context, through int64) error {
	return s.r1.Read(ctx, through)
}

func (s *SupportService) R1SupportQueue(ctx context.Context, q supportdto.QueueQuery) (supportdto.QueuePage, error) {
	return s.r1.Queue(ctx, q)
}
func (s *SupportService) ReadR1SupportTicket(ctx context.Context, ticket string, through int64) error {
	return s.r1.ReadTicket(ctx, ticket, through)
}
func (s *SupportService) CloseR1SupportTicket(ctx context.Context, ticket string) error {
	return s.r1.CloseTicket(ctx, ticket)
}

func (s *SupportService) ClaimR1SupportTicket(ctx context.Context, ticket string, release bool) error {
	return s.r1.ClaimTicket(ctx, ticket, release)
}

func (s *SupportService) R1SupportTemplates(ctx context.Context) ([]supportdto.Template, error) {
	return s.r1.Templates(ctx)
}
func (s *SupportService) CreateR1SupportTemplate(ctx context.Context, title, text string) error {
	return s.r1.CreateTemplate(ctx, title, text)
}
func (s *SupportService) DeleteR1SupportTemplate(ctx context.Context, id int, revision string) error {
	return s.r1.DeleteTemplate(ctx, id, revision)
}
