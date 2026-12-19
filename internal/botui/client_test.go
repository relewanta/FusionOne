package botui

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	tele "gopkg.in/telebot.v3"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStyledButtonsPreserveTelegramPayload(t *testing.T) {
	var request map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true,"result":{"message_id":1,"chat":{"id":7,"type":"private"}}}`)
	}))
	defer server.Close()
	bot, err := tele.NewBot(tele.Settings{Token: "test", Offline: true, URL: server.URL, Client: Client(server.Client())})
	require.NoError(t, err)
	menu := &tele.ReplyMarkup{}
	menu.Inline(menu.Row(menu.WebApp("Открыть", &tele.WebApp{URL: "https://example.test/app"})), menu.Row(menu.Data("Продлить подписку", "renew")), menu.Row(menu.Data("Помощь", "help")))
	_, err = bot.Send(&tele.User{ID: 7}, "Текст", menu)
	require.NoError(t, err)
	var markup struct {
		Rows [][]map[string]any `json:"inline_keyboard"`
	}
	require.NoError(t, json.Unmarshal([]byte(request["reply_markup"]), &markup))
	require.Equal(t, "primary", markup.Rows[0][0]["style"])
	require.Equal(t, "success", markup.Rows[1][0]["style"])
	require.Equal(t, "\frenew", markup.Rows[1][0]["callback_data"])
	require.NotContains(t, markup.Rows[2][0], "style")
	require.Equal(t, "Текст", request["text"])
}
func TestStyledTransportLeavesOtherRequestsUntouched(t *testing.T) {
	body := `{"reply_markup":"not a keyboard","text":"unchanged"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.JSONEq(t, body, string(raw))
		w.WriteHeader(200)
	}))
	defer server.Close()
	req, err := http.NewRequestWithContext(context.Background(), "POST", server.URL+"/botTEST/sendMessage", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := Client(server.Client()).Do(req)
	require.NoError(t, err)
	resp.Body.Close()
}
