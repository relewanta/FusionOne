package service

import (
	"context"
	"fmt"
	tele "gopkg.in/telebot.v3"
	"html"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"strings"
	"unicode/utf8"
)

func (s *SupportService) ReplyToTicket(ctx context.Context, req ReplyRequest) error {
	admin, err := s.currentSupportActor(ctx)
	if err != nil {
		return err
	}
	size := int64(len(req.FileBytes))
	if req.Media != nil {
		size = req.Media.Size
	}
	fp := supportMediaFingerprint(req.TicketID+":"+req.Text, req.FileBytes, req.Media)
	return s.supportCommand(ctx, "admin", fmt.Sprint(admin.ID), req.RequestID, fp, size, func(ctx context.Context, command *SupportService) error { return command.replyToTicket(ctx, req) })
}

func (s *SupportService) replyToTicket(ctx context.Context, req ReplyRequest) error {
	admin, authErr := s.currentSupportActor(ctx)
	if authErr != nil {
		return authErr
	}
	req.AdminID, req.AdminName = admin.ID, admin.Name
	size := int64(len(req.FileBytes))
	if req.Media != nil {
		size = req.Media.Size
		if size <= 0 || size > 20<<20 {
			return fmt.Errorf("invalid attachment size")
		}
	}
	ctx, release, err := s.admitSupport(ctx, fmt.Sprintf("admin:%d", admin.ID), size)
	if err != nil {
		return err
	}
	defer release()
	if req.Media != nil {
		req.FileBytes, err = readSupportMedia(ctx, req.Media)
		if err != nil {
			return err
		}
		req.FileName = req.Media.FileName
		req.ContentType = req.Media.MimeType
	}

	if err := ValidateSupportFileSize(int64(len(req.FileBytes)), DetectSupportContentType(req.FileBytes)); err != nil {
		return err
	}
	fingerprint := supportMediaFingerprint(req.TicketID+":"+req.Text, req.FileBytes, req.Media)
	if req.RequestID != "" {
		id, err := s.repo.SupportRequest(ctx, "admin", fmt.Sprint(req.AdminID), req.RequestID, fingerprint)
		if err != nil {
			return err
		}
		if id > 0 {
			return nil
		}
	}

	if utf8.RuneCountInString(req.Text) > 4096 {
		return fmt.Errorf("сообщение должно быть не длиннее 4096 символов")
	}
	if len(req.FileBytes) > 0 && s.storage == nil {
		return fmt.Errorf("хранилище вложений недоступно")
	}

	ticket, err := s.repo.Ticket.GetByID(ctx, req.TicketID)
	if err != nil || ticket == nil {
		return fmt.Errorf("тикет не найден")
	}
	if ticket.Status == "closed" {
		return fmt.Errorf("обращение уже закрыто")
	}

	var mediaType, fileID string
	if s.storage != nil && len(req.FileBytes) > 0 {
		req.FileBytes, req.ContentType, req.FileName = prepareSupportMedia(ctx, req.FileBytes, req.FileName)
		if strings.HasPrefix(req.ContentType, "image/") {
			mediaType = "photo"
		} else if strings.HasPrefix(req.ContentType, "video/") {
			mediaType = "video"
		} else {
			mediaType = "document"
		}
		id, errUpload := s.savePreparedFileBytes(ctx, req.FileBytes, req.ContentType, req.FileName)
		if errUpload != nil {
			return fmt.Errorf("ошибка сохранения файла: %w", errUpload)
		}
		fileID = id
		defer s.compensateSupportFile(ctx, fileID)
	}

	if req.Text == "" && fileID == "" {
		return fmt.Errorf("заполните текст или прикрепите файл")
	}
	textLog := req.Text

	msg := &repository.TicketMessage{
		TicketID:    ticket.ID,
		SenderType:  "admin",
		SenderID:    fmt.Sprintf("%d", req.AdminID),
		SenderName:  req.AdminName,
		Text:        textLog,
		MediaType:   mediaType,
		MediaFileID: fileID,
		RequestKey:  req.RequestID, RequestFingerprint: fingerprint,
	}
	if err := s.repo.Ticket.CreateMessage(ctx, msg); err != nil {
		return err
	}

	if msg.Replayed {
		return nil
	}
	st := repository.GetSettings(s.repo.Settings, s.cfg)
	if (st.SupportChannel == "telegram" || st.SupportChannel == "both") && s.supportBot != nil && ticket.SupportThreadID != 0 {
		caption := fmt.Sprintf("✍️ <b>Ответ из Веб-админки (%s):</b>\n\n%s", html.EscapeString(req.AdminName), html.EscapeString(req.Text))
		s.sendMediaOrTextToTopic(&tele.Chat{ID: s.cfg.SupportGroupID}, ticket.SupportThreadID, caption, mediaType, req.FileName, req.FileBytes)
	}

	return nil
}

func (s *SupportService) CloseTicket(ctx context.Context, ticketID string) error {
	if _, err := s.currentSupportActor(ctx); err != nil {
		return err
	}
	ticket, err := s.repo.Ticket.GetByID(ctx, ticketID)
	if err != nil || ticket == nil {
		return fmt.Errorf("тикет не найден")
	}
	if ticket.Status == "closed" {
		return nil
	}

	if err := s.repo.Ticket.UpdateStatus(ctx, ticket.ID, "closed"); err != nil {
		return err
	}

	st := repository.GetSettings(s.repo.Settings, s.cfg)
	if (st.SupportChannel == "telegram" || st.SupportChannel == "both") && ticket.SupportThreadID != 0 && s.supportBot != nil {
		s.supportBot.CloseTopic(&tele.Chat{ID: s.cfg.SupportGroupID}, &tele.Topic{ThreadID: ticket.SupportThreadID})
	}

	if s.supportBot != nil {
		u, _ := s.repo.User.GetByID(ctx, ticket.UserID)
		if u != nil && u.TelegramID.Valid {
			_, _ = s.supportBot.Send(&tele.User{ID: u.TelegramID.Int64}, "✅ <b>Ваше обращение закрыто.</b>", tele.ModeHTML)
		}
	}

	return nil
}

func (s *SupportService) HandleCloseCmdFromGroup(ctx context.Context, threadID int) (string, error) {
	if actor.FromContext(ctx).Channel != actor.Telegram {
		return "", actor.ErrForbidden
	}
	if _, err := s.currentSupportActor(ctx); err != nil {
		return "", err
	}
	ticket, err := s.repo.Ticket.GetOpenByThreadID(ctx, threadID)
	if err != nil || ticket == nil {
		return "⚠️ Обращение не найдено или уже закрыто.", nil
	}
	if err := s.repo.Ticket.UpdateStatus(ctx, ticket.ID, "closed"); err != nil {
		return "", err
	}
	if s.supportBot != nil {
		s.supportBot.CloseTopic(&tele.Chat{ID: s.cfg.SupportGroupID}, &tele.Topic{ThreadID: threadID})
		u, _ := s.repo.User.GetByID(ctx, ticket.UserID)
		if u != nil && u.TelegramID.Valid {
			s.supportBot.Send(&tele.User{ID: u.TelegramID.Int64}, "✅ <b>Ваше обращение закрыто.</b>", tele.ModeHTML)
		}
	}
	return "✅ Обращение закрыто!", nil
}
