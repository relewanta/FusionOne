package service

import (
	"strings"
	"unicode"
)

// Prefer panel metadata. Raw User-Agent may contain a persistent device ID and
// is never a suitable display name. Do not infer a specific model from an OS.
func deviceDisplayName(model, platform, agent string) string {
	clean := func(v string) string {
		v = strings.Join(strings.FieldsFunc(v, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }), " ")
		r := []rune(v)
		if len(r) > 100 {
			v = string(r[:100]) + "…"
		}
		return v
	}
	model = clean(model)
	switch strings.ToLower(model) {
	case "", "unknown", "undefined", "null", "none", "device", "устройство", "generic", "android", "ios":
		model = ""
	}
	if model != "" && !strings.Contains(model, "/") {
		return model
	}
	ua := strings.ToLower(agent)
	os := strings.ToLower(platform) + " " + ua
	name := "Устройство"
	switch {
	case strings.Contains(os, "ipad"):
		name = "iPad"
	case strings.Contains(os, "iphone"):
		name = "iPhone"
	case strings.Contains(os, "android"):
		name = "Устройство Android"
	case strings.Contains(os, "ios"):
		name = "Устройство iOS"
	case strings.Contains(os, "windows"):
		name = "Компьютер с Windows"
	case strings.Contains(os, "macos") || strings.Contains(os, "mac os") || strings.Contains(os, "macintosh"):
		name = "Mac"
	case strings.Contains(os, "linux"):
		name = "Устройство Linux"
	}
	for _, app := range []string{"v2rayTun", "v2rayNG", "Shadowrocket", "Streisand", "Hiddify", "Happ", "Incy"} {
		if strings.Contains(ua, strings.ToLower(app)) {
			return name + " · " + app
		}
	}
	return name
}
