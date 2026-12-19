package repository

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type GuideArticle struct {
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Summary   string `json:"summary"`
	Category  string `json:"category"`
	Body      string `json:"body"`
	Published bool   `json:"published"`
}

var guideSlugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func ValidGuideSlug(slug string) bool {
	return len(slug) > 0 && len(slug) <= 80 && guideSlugPattern.MatchString(slug)
}

func ValidateGuideArticles(articles []GuideArticle) error {
	if len(articles) > 60 {
		return fmt.Errorf("не более 60 инструкций")
	}
	seen := map[string]bool{}
	total := 0
	for _, a := range articles {
		if !ValidGuideSlug(a.Slug) || seen[a.Slug] {
			return fmt.Errorf("адреса инструкций должны быть уникальными: строчные латинские буквы, цифры и дефисы, до 80 символов")
		}
		seen[a.Slug] = true
		title := strings.TrimSpace(a.Title)
		if title == "" || utf8.RuneCountInString(a.Title) > 160 || utf8.RuneCountInString(a.Summary) > 500 || utf8.RuneCountInString(a.Category) > 80 || utf8.RuneCountInString(a.Body) > 30000 {
			return fmt.Errorf("инструкция: заголовок до 160, описание до 500, раздел до 80, текст до 30 000 символов")
		}
		if a.Published && strings.TrimSpace(a.Body) == "" {
			return fmt.Errorf("перед публикацией добавьте текст инструкции «%s»", title)
		}
		total += utf8.RuneCountInString(a.Title + a.Summary + a.Category + a.Body)
	}
	if total > 200000 {
		return fmt.Errorf("общий объём инструкций — до 200 000 символов")
	}
	return nil
}

// The former application-specific steps become ordinary editable articles on first use.
// An explicitly stored [] stays empty; deleted articles never regenerate.
func DefaultGuideArticles(apps []VPNApp) []GuideArticle {
	result := []GuideArticle{}
	seen := map[string]bool{}
	platforms := []struct{ key, label string }{{"ios", "iPhone и iPad"}, {"android", "Android"}, {"windows", "Windows"}, {"mac", "macOS"}}
	for _, app := range apps {
		for _, platform := range platforms {
			steps := []string{}
			switch raw := app.Instructions[platform.key].(type) {
			case []string:
				steps = raw
			case []interface{}:
				for _, v := range raw {
					if text, ok := v.(string); ok {
						steps = append(steps, text)
					}
				}
			case string:
				steps = strings.Split(raw, "\n")
			}
			body := []string{"Личная ссылка подписки находится в разделе «Настройка» вашего кабинета. Не передавайте её другим людям."}
			if link := app.Links[platform.key]; link != "" {
				body = append(body, "## Установите приложение\n\n[Скачать "+app.Name+"]("+link+")")
			}
			clean := []string{}
			for _, step := range steps {
				if strings.TrimSpace(step) != "" {
					clean = append(clean, strings.TrimSpace(step))
				}
			}
			if len(clean) == 0 && app.Links[platform.key] == "" {
				continue
			}
			if len(clean) > 0 {
				list := []string{}
				for i, step := range clean {
					step = strings.ReplaceAll(step, "ссылку подписки ниже:", "ссылку подписки в кабинете.")
					list = append(list, fmt.Sprintf("%d. %s", i+1, step))
				}
				body = append(body, "## Добавьте подписку\n\n"+strings.Join(list, "\n"))
			}
			body = append(body, "## Включите VPN\n\nВыберите сервер в приложении и включите подключение. Разрешите создание VPN-подключения, если устройство попросит.")
			slug := "setup-" + strings.ReplaceAll(strings.ToLower(app.ID), "_", "-") + "-" + platform.key
			if len(slug) > 72 {
				slug = slug[:72]
			}
			slug = strings.Trim(slug, "-")
			if seen[slug] {
				slug += fmt.Sprintf("-%d", len(result)+1)
			}
			seen[slug] = true
			candidate := GuideArticle{Slug: slug, Title: app.Name + " на " + platform.label, Summary: "Установка приложения, добавление подписки и первое подключение.", Category: platform.label, Body: strings.Join(body, "\n\n"), Published: true}
			next := append(result, candidate)
			if ValidateGuideArticles(next) == nil {
				result = next
			}
			if len(result) >= 60 {
				return result
			}
		}
	}
	return result
}
