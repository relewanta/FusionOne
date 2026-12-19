package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
	"html"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/utils"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *SupportService) ProcessWebUserMessage(ctx context.Context, userID uuid.UUID, text string, fileBytes []byte, fileName, contentType string, requestID ...string) error {
	key := ""
	if len(requestID) > 0 {
		key = requestID[0]
	}
	return s.supportCommand(ctx, "user", userID.String(), key, supportFingerprint(strings.TrimSpace(text), fileBytes), int64(len(fileBytes)), func(ctx context.Context, command *SupportService) error {
		return command.processWebUserMessage(ctx, userID, text, fileBytes, fileName, contentType, requestID...)
	})
}

func (s *SupportService) processWebUserMessage(ctx context.Context, userID uuid.UUID, text string, fileBytes []byte, fileName, contentType string, requestID ...string) error {
	text = strings.TrimSpace(text)
	if text == "" && len(fileBytes) == 0 {
		return fmt.Errorf("заполните текст или прикрепите файл")
	}
	if utf8.RuneCountInString(text) > 4096 {
		return fmt.Errorf("сообщение должно быть не длиннее 4096 символов")
	}
	if err := ValidateSupportFileSize(int64(len(fileBytes)), DetectSupportContentType(fileBytes)); err != nil {
		return err
	}
	if len(fileBytes) > 0 && s.storage == nil {
		return fmt.Errorf("хранилище вложений недоступно")
	}

	key := ""
	if len(requestID) > 0 {
		key = requestID[0]
	}
	fingerprint := supportFingerprint(text, fileBytes)
	if key != "" {
		id, err := s.repo.SupportRequest(ctx, "user", userID.String(), key, fingerprint)
		if err != nil {
			return err
		}
		if id > 0 {
			return nil
		}
	}

	ctx, release, err := s.admitSupport(ctx, "user:"+userID.String(), int64(len(fileBytes)))
	if err != nil {
		return err
	}
	defer release()

	u, err := s.repo.User.GetByID(ctx, userID)
	if err != nil {
		return err
	}

	ticket, err := s.repo.Ticket.GetOpenByUserID(ctx, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if ticket == nil || errors.Is(err, sql.ErrNoRows) {
		tID := utils.RandHex(15)
		if errCreate := s.repo.Ticket.Create(ctx, tID, userID); errCreate != nil {
			// Race Condition Fallback (Если UNIQUE Constraint сработал)
			ticket, err = s.repo.Ticket.GetOpenByUserID(ctx, userID)
			if err != nil || ticket == nil {
				return fmt.Errorf("ошибка создания обращения: %w", errCreate)
			}
		} else {
			ticket, err = s.repo.Ticket.GetByID(ctx, tID)
			if err != nil {
				return err
			}
		}
	}

	var mediaType, fileID string
	if s.storage != nil && len(fileBytes) > 0 {
		fileBytes, contentType, fileName = prepareSupportMedia(ctx, fileBytes, fileName)
		if strings.HasPrefix(contentType, "image/") {
			mediaType = "photo"
		} else if strings.HasPrefix(contentType, "video/") {
			mediaType = "video"
		} else {
			mediaType = "document"
		}
		id, errUpload := s.savePreparedFileBytes(ctx, fileBytes, contentType, fileName)
		if errUpload != nil {
			return fmt.Errorf("ошибка сохранения файла: %w", errUpload)
		}
		fileID = id
		defer s.compensateSupportFile(ctx, fileID)
	}

	textLog := text

	userName := u.TgUsername
	if userName == "" {
		userName = u.Email.String
	}
	if userName == "" {
		userName = "WebUser"
	}

	msg := &repository.TicketMessage{
		TicketID:    ticket.ID,
		SenderType:  "user",
		SenderID:    userID.String(),
		SenderName:  userName,
		Text:        textLog,
		MediaType:   mediaType,
		MediaFileID: fileID, RequestKey: key, RequestFingerprint: fingerprint,
	}
	err = s.repo.Ticket.CreateMessage(ctx, msg)
	if err != nil {
		return err
	}

	if msg.Replayed {
		return nil
	}

	st := repository.GetSettings(s.repo.Settings, s.cfg)
	useTelegram := st.SupportChannel == "telegram" || st.SupportChannel == "both"
	threadID := ticket.SupportThreadID

	if useTelegram && threadID == 0 && s.cfg.SupportGroupID != 0 && s.supportBot != nil {
		topic, errCreate := s.supportBot.CreateTopic(&tele.Chat{ID: s.cfg.SupportGroupID}, &tele.Topic{Name: fmt.Sprintf("🎫 Тикет #%s (%s)", ticket.ID, userName)})
		if errCreate == nil && topic != nil {
			threadID = topic.ThreadID
			ticket.SupportThreadID = threadID
			_ = s.repo.Ticket.UpdateThreadID(ctx, ticket.ID, threadID)

			subInfo, devices := "⛔️ Неактивна", u.DevicesCount
			if u.ExpireAt.Valid && u.ExpireAt.Time.After(time.Now().UTC()) {
				subInfo = fmt.Sprintf("✅ До %s", u.ExpireAt.Time.Format("02.01.2006"))
			}
			cardText := fmt.Sprintf("🎫 <b>Новый тикет #%s (WEB)</b>\n👤 <b>Клиент:</b> %s\n⏳ <b>Подписка:</b> %s\n📱 <b>Слоты:</b> %d устр.", ticket.ID, html.EscapeString(userName), subInfo, devices)
			_, _ = s.supportBot.Send(&tele.Chat{ID: s.cfg.SupportGroupID}, cardText, &tele.SendOptions{ThreadID: threadID}, tele.ModeHTML)
		}
	}

	if useTelegram && s.supportBot != nil && threadID != 0 {
		caption := fmt.Sprintf("👤 <b>Сообщение с сайта:</b>\n\n%s", html.EscapeString(textLog))
		s.sendMediaOrTextToTopic(&tele.Chat{ID: s.cfg.SupportGroupID}, threadID, caption, mediaType, fileName, fileBytes)

		admins, _ := s.repo.AdminUser.ListAll(ctx)
		for _, admin := range admins {
			if admin.TelegramID != 0 && s.notifier != nil {
				msgText := fmt.Sprintf("🎫 <b>Новое сообщение в тикете #%s</b>\nОт: %s (WEB)\n\n%s", ticket.ID[:6], html.EscapeString(userName), html.EscapeString(textLog))
				menu := &tele.ReplyMarkup{}
				menu.Inline(menu.Row(menu.Data("Открыть тикет", "admin_ticket_view", ticket.ID)))
				_ = s.notifier.SendToAdmin(admin.TelegramID, msgText, menu)
			}
		}
	}

	return nil
}
