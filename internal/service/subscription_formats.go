package service

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// Keep each Xray profile opaque. Rebuilding outbounds from share links loses
// transport settings, DNS, routing rules and panel-specific extension fields.
func MergeSubscriptionContent(parts ...[]byte) ([]byte, string, error) {
	if len(parts) == 0 {
		return nil, "", ErrSubscriptionUnavailable
	}
	jsonFormat := subscriptionIsJSON(parts[0])
	for _, part := range parts {
		if subscriptionIsJSON(part) != jsonFormat {
			return nil, "", fmt.Errorf("%w: источники вернули разные форматы подписки", ErrSubscriptionUnavailable)
		}
	}
	if jsonFormat {
		for _, part := range parts {
			if !json.Valid(trimSubscription(part)) {
				return nil, "", fmt.Errorf("%w: некорректный JSON подписки", ErrSubscriptionUnavailable)
			}
		}
		if len(parts) == 1 {
			return bytes.Clone(trimSubscription(parts[0])), "application/json; charset=utf-8", nil
		}
		profiles := []json.RawMessage{}
		for _, part := range parts {
			raw := trimSubscription(part)
			var next []json.RawMessage
			if raw[0] == '[' {
				if err := json.Unmarshal(raw, &next); err != nil {
					return nil, "", ErrSubscriptionUnavailable
				}
			} else {
				next = []json.RawMessage{json.RawMessage(raw)}
			}
			for _, profile := range next {
				if !isXrayProfile(profile) {
					return nil, "", fmt.Errorf("%w: объединение этого JSON-шаблона не поддерживается", ErrSubscriptionUnavailable)
				}
				// Preserve unknown fields and numeric values exactly; do not deserialize
				// settings through float64, or conflate profiles sharing a server address.
				profiles = append(profiles, profile)
			}
		}
		merged, err := json.Marshal(profiles)
		if err != nil {
			return nil, "", ErrSubscriptionUnavailable
		}
		return merged, "application/json; charset=utf-8", nil
	}
	merged, err := MergeSubscriptionLinks(parts...)
	if err != nil {
		return nil, "", err
	}
	// Both raw and base64 sources can participate in a link-list subscription.
	// The main source decides the wire format, rather than our proxy forcing it.
	if strings.Contains(string(trimSubscription(parts[0])), "://") {
		merged, err = base64.StdEncoding.DecodeString(string(merged))
		if err != nil {
			return nil, "", ErrSubscriptionUnavailable
		}
	}
	return merged, "text/plain; charset=utf-8", nil
}
func trimSubscription(part []byte) []byte {
	return bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(part), []byte{0xef, 0xbb, 0xbf}))
}
func subscriptionIsJSON(part []byte) bool {
	part = trimSubscription(part)
	return len(part) > 0 && (part[0] == '{' || part[0] == '[')
}
func isXrayProfile(raw json.RawMessage) bool {
	var profile map[string]json.RawMessage
	if err := json.Unmarshal(raw, &profile); err != nil || profile == nil {
		return false
	}
	// sing-box uses "type" rather than "protocol". Concatenating full sing-box
	// objects into an Xray array would silently break selectors and routing.
	var outbounds []map[string]json.RawMessage
	if err := json.Unmarshal(profile["outbounds"], &outbounds); err != nil || len(outbounds) == 0 {
		return false
	}
	for _, outbound := range outbounds {
		var protocol string
		if err := json.Unmarshal(outbound["protocol"], &protocol); err != nil || protocol == "" {
			return false
		}
	}
	return true
}
