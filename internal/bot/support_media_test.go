package bot

import (
	"context"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"testing"
)

func TestBothBotsDeferAttachmentDownload(t *testing.T) {
	for _, msg := range []*tele.Message{{Photo: &tele.Photo{File: tele.File{FileSize: 12}}}, {Document: &tele.Document{File: tele.File{FileSize: 13}, FileName: "file.txt"}}, {Video: &tele.Video{File: tele.File{FileSize: 14}}}} {
		media := lazySupportMedia(nil, msg)
		require.NotNil(t, media)
		require.Nil(t, media.Reader)
		require.NotNil(t, media.Open)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := media.Open(ctx)
		require.ErrorIs(t, err, context.Canceled)
	}
	require.Nil(t, lazySupportMedia(nil, &tele.Message{Text: "text"}))
}
