package logger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

var emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
var addressPattern = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|[0-9A-Fa-f]*:[0-9A-Fa-f:]+`)
var assertionPattern = regexp.MustCompile(`(?i)(otp|code|код)[ =:]+[0-9]{4,8}|initdata[ =:]+[^\s,;]+`)
var jwtPattern = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{20,}`)
var urlPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)

func sensitiveKey(key string) bool {
	k := strings.NewReplacer("_", "", "-", "", ".", "").Replace(strings.ToLower(key))
	if k == "ip" || k == "clientip" || k == "remoteip" || k == "sourceip" || k == "peerip" || k == "realip" || strings.Contains(k, "ipaddress") {
		return true
	}
	if strings.Contains(k, "password") {
		return true
	}
	for _, v := range []string{"password", "secret", "authorization", "cookie", "token", "otp", "initdata", "email", "remoteaddr", "subscriptionurl", "vpnurl", "body", "supportbody", "encryptedsecret", "telegramid", "userid", "accountid", "dsn", "databaseurl", "connectionstring", "connectionurl"} {
		if k == v || strings.HasSuffix(k, v) {
			return true
		}
	}
	return false
}
func redactAttr(secrets []string) func([]string, slog.Attr) slog.Attr {
	redact := func(value string) string {
		for _, secret := range secrets {
			if len(secret) >= 8 {
				value = strings.ReplaceAll(value, secret, "[REDACTED]")
			}
		}
		value = urlPattern.ReplaceAllStringFunc(value, func(raw string) string {
			// Retain only a known public Telegram method for useful error diagnosis.
			u, e := url.Parse(raw)
			if e == nil && u.Hostname() == "api.telegram.org" {
				name := strings.TrimRight(u.Path[strings.LastIndex(u.Path, "/")+1:], ":,.;)")
				switch name {
				case "getMe", "sendMessage", "sendPhoto", "getFile", "setWebhook", "deleteWebhook":
					return "telegram:" + name + " [REDACTED]"
				}
			}
			return "[REDACTED]"
		})
		value = assertionPattern.ReplaceAllString(value, "[REDACTED]")
		value = jwtPattern.ReplaceAllString(value, "[REDACTED]")
		value = emailPattern.ReplaceAllString(value, "[REDACTED]")
		return addressPattern.ReplaceAllStringFunc(value, func(raw string) string {
			if _, e := netip.ParseAddr(raw); e == nil {
				return "[REDACTED]"
			}
			return raw
		})
	}
	var clean func(any) any
	clean = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, v := range x {
				if sensitiveKey(k) {
					x[k] = "[REDACTED]"
				} else {
					x[k] = clean(v)
				}
			}
			return x
		case []any:
			for i, v := range x {
				x[i] = clean(v)
			}
			return x
		case string:
			return redact(x)
		default:
			return v
		}
	}
	return func(_ []string, a slog.Attr) slog.Attr {
		if sensitiveKey(a.Key) {
			a.Value = slog.StringValue("[REDACTED]")
			return a
		}
		a.Value = a.Value.Resolve()
		switch a.Value.Kind() {
		case slog.KindString:
			a.Value = slog.StringValue(redact(a.Value.String()))
		case slog.KindAny:
			switch v := a.Value.Any().(type) {
			case error:
				a.Value = slog.StringValue(redact(v.Error()))
			case fmt.Stringer:
				a.Value = slog.StringValue(redact(v.String()))
			default:
				raw, e := json.Marshal(v)
				if e != nil {
					a.Value = slog.StringValue("[REDACTED]")
					break
				}
				var data any
				decoder := json.NewDecoder(bytes.NewReader(raw))
				decoder.UseNumber()
				if decoder.Decode(&data) != nil {
					a.Value = slog.StringValue("[REDACTED]")
					break
				}
				a.Value = slog.AnyValue(clean(data))
			}
		}
		return a
	}
}
