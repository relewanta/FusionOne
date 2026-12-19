package admin

import (
	"fmt"
	"github.com/google/uuid"
	"net/url"
	"regexp"
	"remnawave-fusion/internal/applinks"
	"remnawave-fusion/internal/repository"
	"strings"
	"unicode/utf8"
)

func validPublicURL(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\t") {
		return false
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return true
	}
	parsed, err := url.Parse(raw)
	return err == nil && parsed.User == nil && parsed.Host != "" && (parsed.Scheme == "https" || parsed.Scheme == "http")
}
func validateSettings(s *repository.AppSettings) error {
	if err := repository.ValidateGuideArticles(s.GuideArticles); err != nil {
		return err
	}
	if s.TrialDays < 0 || s.TrialDays > 30 || (s.TrialEnabled && s.TrialDays < 1) || s.TrialDevices < 1 || s.TrialDevices > 20 {
		return fmt.Errorf("пробный доступ: от 1 до 30 дней и от 1 до 20 устройств")
	}
	if s.TrialBypassGB < 0 || s.TrialBypassGB > 1000 {
		return fmt.Errorf("обходной трафик пробного периода: от 0 до 1000 ГБ")
	}
	s.TrialTariffID = strings.TrimSpace(s.TrialTariffID)
	if s.TrialEnabled && s.TrialTariffID == "" {
		return fmt.Errorf("выберите тариф с серверами для пробного доступа в разделе «Регистрация»")
	}
	if s.TrialTariffID != "" {
		id, err := uuid.Parse(s.TrialTariffID)
		if err != nil || id == uuid.Nil {
			return fmt.Errorf("неверный тариф пробного доступа")
		}
		s.TrialTariffID = id.String()
	}
	s.LegalRevision = strings.TrimSpace(s.LegalRevision)
	if !regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`).MatchString(s.LegalRevision) {
		return fmt.Errorf("укажите редакцию документов: до 64 букв, цифр, точек или дефисов")
	}
	s.AppName = strings.TrimSpace(s.AppName)
	if s.AppName == "" || utf8.RuneCountInString(s.AppName) > 100 {
		return fmt.Errorf("название сервиса: от 1 до 100 символов")
	}
	if !validPublicURL(s.TermsUrl) || !validPublicURL(s.RulesUrl) || !validPublicURL(s.PrivacyUrl) {
		return fmt.Errorf("документы должны использовать ссылки HTTP(S) или путь на вашем сайте")
	}
	if s.SupportChannel != "web" && s.SupportChannel != "telegram" && s.SupportChannel != "both" {
		return fmt.Errorf("неверный канал поддержки")
	}
	if s.StorageBackend != "local" {
		return fmt.Errorf("неверное хранилище файлов")
	}
	if s.SupportMediaMaxDays < 0 || s.SupportMediaMaxDays > 3650 || s.SupportMediaMaxSizeMB < 0 || s.SupportMediaMaxSizeMB > 10000000 {
		return fmt.Errorf("проверьте срок хранения (0–3650 дней) и объём медиа (0–10 000 000 МБ)")
	}
	if utf8.RuneCountInString(s.LandingFAQText) > 50000 {
		return fmt.Errorf("вопросы для лендинга: не более 50 000 символов")
	}
	if utf8.RuneCountInString(s.AccountFAQText) > 50000 {
		return fmt.Errorf("вопросы для личного кабинета: не более 50 000 символов")
	}
	if len(s.VpnApps) < 1 || len(s.VpnApps) > 20 {
		return fmt.Errorf("настройте от 1 до 20 VPN-приложений")
	}
	ids := map[string]bool{}
	for _, app := range s.VpnApps {
		if !regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`).MatchString(app.ID) || ids[app.ID] {
			return fmt.Errorf("ID VPN-приложений должны быть уникальными: латинские буквы, цифры, дефисы и подчёркивания")
		}
		ids[app.ID] = true
		if app.EncryptedLinks && !applinks.SupportsEncryption(app.ID, app.Scheme) {
			return fmt.Errorf("шифрование ссылок поддерживается только для Happ и Incy: %s", app.Name)
		}
		if parsed, err := url.Parse(app.Scheme); err == nil && (parsed.Scheme == "happ" || parsed.Scheme == "incy") && strings.HasPrefix(parsed.Host, "crypt") {
			return fmt.Errorf("у %s укажите обычную схему импорта и включите переключатель шифрования", app.Name)
		}
		if strings.TrimSpace(app.Name) == "" || utf8.RuneCountInString(app.Name) > 100 || utf8.RuneCountInString(app.Description) > 1000 {
			return fmt.Errorf("проверьте название и описание VPN-приложения %s", app.ID)
		}
		if app.Scheme != "" && !regexp.MustCompile(`^(happ|incy|v2raytun|v2rayng|v2box|hiddify|streisand|shadowrocket|sing-box|clash|clash-verge|nekobox|nekoray|foxray)://[^\s<>]*$`).MatchString(app.Scheme) {
			return fmt.Errorf("неподдерживаемая схема импорта у %s; оставьте поле пустым для ручного подключения", app.Name)
		}
		for _, link := range app.Links {
			if !validPublicURL(link) {
				return fmt.Errorf("небезопасная ссылка скачивания у %s", app.Name)
			}
		}
		for _, raw := range app.Instructions {
			switch steps := raw.(type) {
			case []interface{}:
				if len(steps) > 30 {
					return fmt.Errorf("не более 30 шагов инструкции")
				}
				for _, step := range steps {
					v, ok := step.(string)
					if !ok || utf8.RuneCountInString(v) > 2000 {
						return fmt.Errorf("шаги инструкции должны быть текстом до 2000 символов")
					}
				}
			case string:
				if utf8.RuneCountInString(steps) > 20000 {
					return fmt.Errorf("слишком длинная инструкция")
				}
			case []string:
				if len(steps) > 30 {
					return fmt.Errorf("не более 30 шагов инструкции")
				}
				for _, step := range steps {
					if utf8.RuneCountInString(step) > 2000 {
						return fmt.Errorf("шаги инструкции должны быть текстом до 2000 символов")
					}
				}
			default:
				return fmt.Errorf("неверный формат инструкции")
			}
		}
	}
	return nil
}

// ValidateSettings exposes the same production validation to the canonical
// R1 adapter without routing its writes through the legacy settings repository.
func ValidateSettings(s *repository.AppSettings) error { return validateSettings(s) }
func validateAutomation(rule *repository.AutomationRule) error {
	rule.Name = strings.TrimSpace(rule.Name)
	if rule.Name == "" || utf8.RuneCountInString(rule.Name) > 100 || rule.ConditionType != "inactivity_days" || rule.ActionType != "add_days" || rule.ConditionValue < 1 || rule.ConditionValue > 3650 || rule.ActionValue < 1 || rule.ActionValue > 365 || utf8.RuneCountInString(rule.NotificationText) > 4096 {
		return fmt.Errorf("укажите название до 100 символов, неактивность 1–3650 дней и бонус 1–365 дней; уведомление — до 4096 символов")
	}
	return nil
}
func validateMailing(text, buttons string) error {
	if strings.TrimSpace(text) == "" || utf8.RuneCountInString(text) > 4096 {
		return fmt.Errorf("текст рассылки: от 1 до 4096 символов с разметкой")
	}
	if buttons == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(buttons), "\n")
	if len(lines) > 10 {
		return fmt.Errorf("не более 10 кнопок")
	}
	for _, line := range lines {
		parts := strings.SplitN(line, "|", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || utf8.RuneCountInString(strings.TrimSpace(parts[0])) > 64 {
			return fmt.Errorf("кнопка: название до 64 символов | https://адрес")
		}
		u, err := url.Parse(strings.TrimSpace(parts[1]))
		if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "tg") || len(parts[1]) > 2048 {
			return fmt.Errorf("кнопки должны содержать безопасную ссылку HTTP(S) или Telegram")
		}
	}
	return nil
}
