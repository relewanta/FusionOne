package service

import (
	"crypto/sha256"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	SupportFileLimit      = 20 << 20
	SupportVideoLimit     = 100 << 20
	SupportMultipartLimit = SupportVideoLimit + (1 << 20)
)

func SupportFileSizeLimit(contentType string) int64 {
	if contentType == "video/mp4" || contentType == "video/quicktime" {
		return SupportVideoLimit
	}
	return SupportFileLimit
}

func ValidateSupportFileSize(size int64, contentType string) error {
	if size < 0 || size > SupportFileSizeLimit(contentType) {
		return fmt.Errorf("Видео должно быть не больше 100 МБ, остальные файлы — 20 МБ")
	}
	return nil
}

func isAllowedMimeType(contentType string) bool {
	kind, _, _ := mime.ParseMediaType(contentType)
	allowed := map[string]bool{
		"image/jpeg":                   true,
		"image/png":                    true,
		"image/webp":                   true,
		"video/mp4":                    true,
		"video/quicktime":              true,
		"application/pdf":              true,
		"application/zip":              true,
		"application/x-rar-compressed": true,
		"text/plain":                   true,
	}
	return allowed[kind]
}

func supportFingerprint(text string, file []byte) string {
	hash := sha256.New()
	hash.Write([]byte(text))
	hash.Write([]byte{0})
	hash.Write(file)
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func ValidateSupportMessage(text string, fileBytes []byte, contentType string) error {
	if strings.TrimSpace(text) == "" && len(fileBytes) == 0 {
		return fmt.Errorf("Напишите сообщение или прикрепите файл")
	}
	if utf8.RuneCountInString(text) > 4096 {
		return fmt.Errorf("Сообщение должно быть не длиннее 4096 символов")
	}
	if err := ValidateSupportFileSize(int64(len(fileBytes)), DetectSupportContentType(fileBytes)); err != nil {
		return err
	}
	if len(fileBytes) > 0 && !isAllowedMimeType(contentType) {
		return fmt.Errorf("Поддерживаются JPG, PNG, WebP, MP4, MOV, PDF, ZIP, RAR и TXT")
	}
	return nil
}

func DetectSupportContentType(data []byte) string {
	if len(data) >= 12 && string(data[4:8]) == "ftyp" && string(data[8:12]) == "qt  " {
		return "video/quicktime"
	}
	detected := http.DetectContentType(data)
	kind, _, err := mime.ParseMediaType(detected)
	if err != nil {
		return detected
	}
	return kind
}
