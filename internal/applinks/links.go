// Package applinks builds app-specific subscription imports locally.
package applinks

import (
	"errors"
	"net/url"
	"strings"

	"remnawave-fusion/internal/applinks/incylink"
)

type Link struct {
	ImportURL string `json:"import_url"`
	CopyURL   string `json:"copy_url"`
	Encrypted bool   `json:"encrypted"`
	Error     string `json:"error,omitempty"`
}

func Scheme(id, configured string) string {
	if configured != "" {
		return configured
	}
	switch id {
	case "happ":
		return "happ://add/"
	case "incy":
		return "incy://add/"
	case "v2raytun":
		return "v2raytun://import/"
	}
	return ""
}

func SupportsEncryption(id, configured string) bool {
	u, err := url.Parse(Scheme(id, configured))
	return err == nil && (u.Scheme == "happ" || u.Scheme == "incy")
}

func Build(id, configured, target string, encrypted bool, name string) (Link, error) {
	var result Link
	targetURL, err := url.Parse(target)
	if err != nil || len(target) > 8192 || strings.ContainsAny(target, "\r\n\t") || targetURL.Host == "" || targetURL.User != nil || (targetURL.Scheme != "http" && targetURL.Scheme != "https") {
		return result, errors.New("invalid subscription URL")
	}
	scheme := Scheme(id, configured)
	u, err := url.Parse(scheme)
	if err != nil || u.Scheme == "" || !strings.HasPrefix(strings.ToLower(scheme), strings.ToLower(u.Scheme)+"://") {
		return result, errors.New("invalid app scheme")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "javascript", "vbscript", "data", "file", "ftp", "blob", "about":
		return result, errors.New("invalid app scheme")
	}
	if encrypted {
		var link string
		switch u.Scheme {
		case "happ":
			link, err = encryptHapp(target)
		case "incy":
			link, err = incylink.EncryptLink(target, name)
		default:
			return result, errors.New("encrypted imports are unsupported for this app")
		}
		if err != nil {
			return result, err
		}
		return Link{ImportURL: link, CopyURL: link, Encrypted: true}, nil
	}
	// A crypto prefix without an encoded payload would create a broken import.
	if (u.Scheme == "happ" || u.Scheme == "incy") && strings.HasPrefix(u.Host, "crypt") {
		return result, errors.New("use the encrypted-links setting instead of a crypto scheme")
	}
	if !strings.HasSuffix(scheme, "/") && !strings.HasSuffix(scheme, "=") && !strings.HasSuffix(scheme, "?") {
		scheme += "/"
	}
	return Link{ImportURL: scheme + target, CopyURL: target}, nil
}
