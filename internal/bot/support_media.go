package bot

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
	"io"
	"remnawave-fusion/internal/service"
)

// Only builds metadata here. Both bots open/download after service admission.
func lazySupportMedia(bot *tele.Bot, msg *tele.Message) *service.IncomingMedia {
	var f *tele.File
	var m service.IncomingMedia
	switch {
	case msg.Photo != nil:
		f = &msg.Photo.File
		m = service.IncomingMedia{Type: "photo", FileName: "photo.jpg", MimeType: "image/jpeg", Size: f.FileSize}
	case msg.Document != nil:
		f = &msg.Document.File
		m = service.IncomingMedia{Type: "document", FileName: msg.Document.FileName, MimeType: msg.Document.MIME, Size: f.FileSize}
	case msg.Video != nil:
		f = &msg.Video.File
		m = service.IncomingMedia{Type: "video", FileName: "video.mp4", MimeType: "video/mp4", Size: f.FileSize}
	default:
		return nil
	}
	m.Identity = f.FileID
	if msg.Chat != nil && msg.ID > 0 {
		m.RequestID = uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("support-topic:%d:%d", msg.Chat.ID, msg.ID))).String()
	}

	m.Open = func(ctx context.Context) (io.ReadCloser, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if bot == nil {
			return nil, fmt.Errorf("bot unavailable")
		}
		r, err := bot.File(f)
		if err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			r.Close()
			return nil, err
		}
		return r, nil
	}
	return &m
}
