package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
	"html"
	"image"
	_ "image/png"
	"remnawave-fusion/internal/domain/actor"
	"remnawave-fusion/internal/repository"
	"remnawave-fusion/internal/utils"
	"time"
)

func (s *SupportService) HandleAdminTopicMessage(ctx context.Context, threadID int, adminID int64, adminName, text, caption string, incoming ...*IncomingMedia) error {
	admin, err := s.currentSupportActor(ctx)
	if err != nil {
		return err
	}
	var media *IncomingMedia
	if len(incoming) > 0 {
		media = incoming[0]
	}
	key := ""
	size := int64(0)
	if media != nil {
		key = media.RequestID
		size = media.Size
	}
	fp := supportMediaFingerprint(fmt.Sprintf("%d:%s:%s", threadID, text, caption), nil, media)
	return s.supportCommand(ctx, "admin", fmt.Sprint(admin.ID), key, fp, size, func(ctx context.Context, command *SupportService) error {
		return command.handleAdminTopicMessage(ctx, threadID, adminID, adminName, text, caption, incoming...)
	})
}

func (s *SupportService) handleAdminTopicMessage(ctx context.Context, threadID int, adminID int64, adminName, text, caption string, incoming ...*IncomingMedia) error {
	admin, authErr := s.currentSupportActor(ctx)
	if authErr != nil {
		return authErr
	}
	if actor.FromContext(ctx).Channel != actor.Telegram || admin.TelegramID != adminID {
		return actor.ErrForbidden
	}
	adminName = admin.Name
	var media *IncomingMedia
	if len(incoming) > 0 {
		media = incoming[0]
	}
	size := int64(0)
	if media != nil {
		size = media.Size
		if size <= 0 || size > 20<<20 {
			return fmt.Errorf("invalid attachment size")
		}
	}
	ctx, release, err := s.admitSupport(ctx, fmt.Sprintf("admin:%d", admin.ID), size)
	if err != nil {
		return err
	}
	defer release()

	st := repository.GetSettings(s.repo.Settings, s.cfg)
	if st.SupportChannel == "web" {
		return nil
	}
	ticket, err := s.repo.Ticket.GetOpenByThreadID(ctx, threadID)
	if err != nil || ticket == nil {
		return nil
	}

	textLog := text
	if textLog == "" {
		textLog = caption
	}

	var mediaType, fileID string
	if media != nil {
		if s.storage == nil {
			return fmt.Errorf("хранилище вложений недоступно")
		}
		data, e := readSupportMedia(ctx, media)
		if e != nil {
			return e
		}
		fileID, err = s.saveFileBytes(ctx, data, media.MimeType, media.FileName)
		if err != nil {
			return err
		}
		defer s.compensateSupportFile(ctx, fileID)
		mediaType = media.Type
	}

	if text == "" && caption == "" && fileID != "" {
		textLog = ""
	}
	err = s.repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{
		TicketID:   ticket.ID,
		SenderType: "admin",
		SenderID:   fmt.Sprintf("%d", admin.ID),
		SenderName: adminName,
		Text:       textLog, MediaType: mediaType, MediaFileID: fileID,
		RequestKey: func() string {
			if media != nil {
				return media.RequestID
			}
			return ""
		}(), RequestFingerprint: supportMediaFingerprint(fmt.Sprintf("%d:%s:%s", threadID, text, caption), nil, media),
	})

	if err != nil {
		return err
	}
	return nil
}

func (s *SupportService) ProcessUserMessage(ctx context.Context, req UserSupportMessageReq) error {
	key := ""
	if req.RawMsg != nil && req.RawMsg.Chat != nil && req.RawMsg.ID > 0 {
		key = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("support-bot:%d:%d", req.RawMsg.Chat.ID, req.RawMsg.ID))).String()
	}
	size := int64(0)
	if req.Media != nil {
		size = req.Media.Size
	}
	fp := supportMediaFingerprint(req.Text+":"+req.Caption, nil, req.Media)
	return s.supportCommand(ctx, "user", req.SenderID.String(), key, fp, size, func(ctx context.Context, command *SupportService) error {
		return command.processUserMessage(ctx, req, key, fp)
	})
}

func (s *SupportService) processUserMessage(ctx context.Context, req UserSupportMessageReq, key, fingerprint string) error {
	if req.Media != nil && s.storage == nil {
		return fmt.Errorf("хранилище вложений недоступно")
	}
	size := int64(0)
	if req.Media != nil {
		size = req.Media.Size
		if size <= 0 || size > 20<<20 {
			return fmt.Errorf("invalid attachment size")
		}
	}
	ctx, release, err := s.admitSupport(ctx, "user:"+req.SenderID.String(), size)
	if err != nil {
		return err
	}
	defer release()

	ticket, err := s.repo.Ticket.GetOpenByUserID(ctx, req.SenderID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if ticket == nil || errors.Is(err, sql.ErrNoRows) {
		tID := utils.RandHex(15)
		if errCreate := s.repo.Ticket.Create(ctx, tID, req.SenderID); errCreate != nil {
			// Race Condition Fallback (Если UNIQUE Constraint сработал)
			ticket, err = s.repo.Ticket.GetOpenByUserID(ctx, req.SenderID)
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

	st := repository.GetSettings(s.repo.Settings, s.cfg)
	useTelegram := st.SupportChannel == "telegram" || st.SupportChannel == "both"
	threadID := ticket.SupportThreadID

	if useTelegram && threadID == 0 && s.cfg.SupportGroupID != 0 && s.supportBot != nil {
		topic, errCreate := s.supportBot.CreateTopic(&tele.Chat{ID: s.cfg.SupportGroupID}, &tele.Topic{Name: fmt.Sprintf("🎫 Тикет #%s (%s)", ticket.ID, req.SenderName)})
		if errCreate == nil && topic != nil {
			threadID = topic.ThreadID
			ticket.SupportThreadID = threadID
			_ = s.repo.Ticket.UpdateThreadID(ctx, ticket.ID, threadID)

			u, _ := s.repo.User.GetByID(ctx, req.SenderID)
			subInfo, devices := "⛔️ Неактивна", 3
			if u != nil {
				devices = u.DevicesCount
				if u.ExpireAt.Valid && u.ExpireAt.Time.After(time.Now().UTC()) {
					subInfo = fmt.Sprintf("✅ До %s", u.ExpireAt.Time.Format("02.01.2006"))
				}
			}
			cardText := fmt.Sprintf("🎫 <b>Новый тикет #%s</b>\n👤 <b>Клиент:</b> @%s (UUID: <code>%s</code>)\n⏳ <b>Подписка:</b> %s\n📱 <b>Слоты:</b> %d устр.", ticket.ID, html.EscapeString(req.SenderName), req.SenderID.String(), subInfo, devices)
			_, _ = s.supportBot.Send(&tele.Chat{ID: s.cfg.SupportGroupID}, cardText, &tele.SendOptions{ThreadID: threadID}, tele.ModeHTML)
		}
	}

	var mediaType, fileID string
	if s.storage != nil && req.Media != nil {
		mediaType = req.Media.Type
		mime := req.Media.MimeType
		if mime == "" {
			mime = "application/octet-stream"
		}
		data, e := readSupportMedia(ctx, req.Media)
		if e != nil {
			return e
		}
		id, errUpload := s.saveFileBytes(ctx, data, mime, req.Media.FileName)
		if errUpload != nil {
			return fmt.Errorf("ошибка сохранения файла: %w", errUpload)
		}
		fileID = id
		defer s.compensateSupportFile(ctx, fileID)
	}

	textLog := req.Text
	if textLog == "" {
		textLog = req.Caption
	}

	err = s.repo.Ticket.CreateMessage(ctx, &repository.TicketMessage{
		TicketID:    ticket.ID,
		SenderType:  "user",
		SenderID:    req.SenderID.String(),
		SenderName:  req.SenderName,
		Text:        textLog,
		MediaType:   mediaType,
		MediaFileID: fileID, RequestKey: key, RequestFingerprint: fingerprint,
	})
	if err != nil {
		return err
	}

	if useTelegram {
		if threadID != 0 && s.supportBot != nil && req.RawMsg != nil {
			_, _ = s.supportBot.Copy(&tele.Chat{ID: s.cfg.SupportGroupID}, req.RawMsg, &tele.SendOptions{ThreadID: threadID})
		}
		admins, _ := s.repo.AdminUser.ListAll(ctx)
		for _, admin := range admins {
			if admin.TelegramID != 0 && s.notifier != nil {
				msgText := fmt.Sprintf("🎫 <b>Новое сообщение в тикете #%s</b>\nОт: @%s\n\n%s", ticket.ID[:6], html.EscapeString(req.SenderName), html.EscapeString(textLog))
				menu := &tele.ReplyMarkup{}
				menu.Inline(menu.Row(menu.Data("Открыть тикет", "admin_ticket_view", ticket.ID)))
				_ = s.notifier.SendToAdmin(admin.TelegramID, msgText, menu)
			}
		}
	}

	return nil
}

func (s *SupportService) sendMediaOrTextToTopic(to tele.Recipient, threadID int, text, mediaType, fileName string, fileBytes []byte) {
	// Hosted Telegram Bot API cannot accept 100 MiB uploads. Keep the private
	// attachment in the conversation and notify the operator instead of silently
	// failing sendVideo or building another huge multipart body in memory.
	if len(fileBytes) > 50_000_000 {
		text += "\n\n📎 Большое видео доступно в веб-переписке."
		adminURL := safeSupportURL(s.cfg.AdminDomain, "/admin?tab=support")
		if adminURL == "" {
			adminURL = safeSupportURL(s.cfg.UserDomain, "/admin?tab=support")
		}
		if link := adminURL; link != "" {
			text += ` <a href="` + html.EscapeString(link) + `">Открыть поддержку</a>`
		}
		fileBytes = nil
	}
	var opts *tele.SendOptions
	if threadID != 0 {
		opts = &tele.SendOptions{ThreadID: threadID}
	}

	if len(fileBytes) > 0 {
		// WebP is valid inline media in our web chat; send it as a document to
		// Telegram, whose sendPhoto conversion is not guaranteed for this format.
		if mediaType == "photo" && supportPhotoNeedsDocument(fileBytes) {
			mediaType = "document"
		}
		tgFile := tele.FromReader(bytes.NewReader(fileBytes))
		var sendable tele.Sendable
		switch mediaType {
		case "photo":
			sendable = &tele.Photo{File: tgFile, Caption: text}
		case "video":
			sendable = &tele.Video{File: tgFile, Caption: text}
		default:
			sendable = &tele.Document{File: tgFile, Caption: text, FileName: fileName}
		}
		if opts != nil {
			_, _ = s.supportBot.Send(to, sendable, opts, tele.ModeHTML)
		} else {
			_, _ = s.supportBot.Send(to, sendable, tele.ModeHTML)
		}
	} else if text != "" {
		if opts != nil {
			_, _ = s.supportBot.Send(to, text, opts, tele.ModeHTML)
		} else {
			_, _ = s.supportBot.Send(to, text, tele.ModeHTML)
		}
	}
}

func supportPhotoNeedsDocument(data []byte) bool {
	if DetectSupportContentType(data) == "image/webp" {
		return true
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return false
	}
	// Telegram sendPhoto limits: sum of sides <=10000 and aspect ratio <=20.
	return int64(cfg.Width)+int64(cfg.Height) > 10000 ||
		int64(max(cfg.Width, cfg.Height)) > 20*int64(min(cfg.Width, cfg.Height))
}
