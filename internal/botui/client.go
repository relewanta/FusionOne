// Package botui adds current Telegram keyboard styles without forking the bot
// framework. It only decorates outbound keyboard JSON; polling and file uploads
// keep their original transport, timeouts and proxy settings.
package botui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

type styledTransport struct{ base http.RoundTripper }

func Client(original *http.Client) *http.Client {
	var client http.Client
	if original != nil {
		client = *original
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client.Transport = &styledTransport{base: base}
	return &client
}
func (t *styledTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	method := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
	switch method {
	case "sendMessage", "editMessageText", "editMessageReplyMarkup", "sendPhoto", "sendVideo", "sendDocument":
	default:
		return t.base.RoundTrip(req)
	}
	if req.Body == nil || !strings.HasPrefix(req.Header.Get("Content-Type"), "application/json") || req.ContentLength < 0 || req.ContentLength > 1<<20 {
		return t.base.RoundTrip(req)
	}
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body.Close()
	request := req.Clone(req.Context())
	request.Body = io.NopCloser(bytes.NewReader(raw))
	var payload map[string]json.RawMessage
	if json.Unmarshal(raw, &payload) == nil {
		if markup, ok := payload["reply_markup"]; ok {
			var encoded string
			asString := json.Unmarshal(markup, &encoded) == nil
			if asString {
				markup = []byte(encoded)
			}
			if decorated, changed := styleMarkup(markup); changed {
				if asString {
					payload["reply_markup"], _ = json.Marshal(string(decorated))
				} else {
					payload["reply_markup"] = decorated
				}
				if updated, e := json.Marshal(payload); e == nil {
					raw = updated
				}
			}
		}
	}
	request.Body = io.NopCloser(bytes.NewReader(raw))
	request.ContentLength = int64(len(raw))
	request.Header.Del("Content-Length")
	request.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(raw)), nil }
	return t.base.RoundTrip(request)
}
func styleMarkup(raw []byte) ([]byte, bool) {
	var markup map[string]json.RawMessage
	if json.Unmarshal(raw, &markup) != nil {
		return raw, false
	}
	changed := false
	for _, key := range []string{"inline_keyboard", "keyboard"} {
		var rows [][]map[string]json.RawMessage
		if json.Unmarshal(markup[key], &rows) != nil {
			continue
		}
		for _, row := range rows {
			for _, button := range row {
				if _, explicit := button["style"]; explicit {
					continue
				}
				var text string
				_ = json.Unmarshal(button["text"], &text)
				style := buttonStyle(text)
				if style != "" {
					button["style"], _ = json.Marshal(style)
					changed = true
				}
			}
		}
		markup[key], _ = json.Marshal(rows)
	}
	if !changed {
		return raw, false
	}
	out, err := json.Marshal(markup)
	return out, err == nil
}
func buttonStyle(label string) string {
	label = strings.ToLower(label)
	for _, word := range []string{"продлить", "оплатить", "купить", "добавить трафик", "подтвердить"} {
		if strings.Contains(label, word) {
			return "success"
		}
	}
	for _, word := range []string{"открыть", "подключить", "выбрать подписку", "другие тарифы", "прочитать ответ"} {
		if strings.Contains(label, word) {
			return "primary"
		}
	}
	if strings.Contains(label, "удалить аккаунт") {
		return "danger"
	}
	return ""
}
