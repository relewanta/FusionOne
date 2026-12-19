package service

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"remnawave-fusion/internal/config"
)

func TestSupportLargeVideoNotifiesTelegramInsteadOfUploadingOverBotLimit(t *testing.T) {
	called := false
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		require.Equal(t, "/botTEST/sendMessage", r.URL.Path)
		var body struct {
			Text     string `json:"text"`
			ThreadID string `json:"message_thread_id"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		require.Contains(t, body.Text, "Большое видео")
		require.Contains(t, body.Text, "https://admin.example.test/admin?tab=support")
		require.Equal(t, "7", body.ThreadID)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":1,"type":"private"}}}`)
	}))
	defer api.Close()
	bot, err := tele.NewBot(tele.Settings{Token: "TEST", Offline: true, URL: api.URL, Client: api.Client()})
	require.NoError(t, err)
	svc := &SupportService{cfg: &config.Config{UserDomain: "https://example.test", AdminDomain: "https://admin.example.test"}, supportBot: bot}
	svc.sendMediaOrTextToTopic(&tele.Chat{ID: 1}, 7, "Видео клиента", "video", "movie.mp4", make([]byte, 50_000_001))
	require.True(t, called)
}

func TestSupportFileLimitsDependOnDetectedType(t *testing.T) {
	require.NoError(t, ValidateSupportFileSize(100<<20, "video/mp4"))
	require.NoError(t, ValidateSupportFileSize(100<<20, "video/quicktime"))
	require.Error(t, ValidateSupportFileSize((100<<20)+1, "video/mp4"))
	require.Error(t, ValidateSupportFileSize((20<<20)+1, "application/pdf"))
	require.Error(t, ValidateSupportFileSize((20<<20)+1, "image/jpeg"))
}
