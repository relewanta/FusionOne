package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	tele "gopkg.in/telebot.v3"
	"html"
	"log/slog"
	"net/url"
	"remnawave-fusion/internal/config"
	"remnawave-fusion/internal/notifier"
	"remnawave-fusion/internal/repository"
	"strings"
	"time"
)

type CustomerNotificationService struct {
	repo     *repository.Repository
	cfg      *config.Config
	notifier notifier.Notifier
}

func NewCustomerNotificationService(repo *repository.Repository, cfg *config.Config, n notifier.Notifier) *CustomerNotificationService {
	return &CustomerNotificationService{repo: repo, cfg: cfg, notifier: n}
}

// Quiet hours affect reminders and offers; payment confirmations are immediate.
func NextNotificationTime(now time.Time, p repository.NotificationPreferences) time.Time {
	return p.NextAllowedTime(now)
}
func NotificationText(s repository.NotificationScenario, p repository.NotificationPreferences, expiry time.Time, remaining int64) string {
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		loc = time.UTC
	}
	local := expiry.In(loc)
	traffic := strings.ReplaceAll(fmt.Sprintf("%.1f", float64(max(0, remaining))/1e9), ".", ",")
	if remaining > 0 && remaining < 100000000 {
		traffic = "меньше 0,1"
	}
	text := strings.NewReplacer("{date}", local.Format("02.01.2006"), "{time}", local.Format("15:04 (UTC-07:00)"), "{remaining_gb}", traffic).Replace(s.Body)
	return html.EscapeString(text)
}
func NotificationURL(base, action, token string, mini bool) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	q := u.Query()
	if mini {
		path := map[string]string{"billing": "billing", "setup": "setup", "home": "", "bypass": "billing", "support": "support"}[action]
		u.Path = strings.TrimRight(u.Path, "/") + "/" + path
		if action == "bypass" {
			q.Set("target", "bypass")
		}
		if action == "support" {
			q.Set("chat", "1")
		}
	} else {
		u.Path = "/dashboard"
		section := map[string]string{"billing": "billing", "setup": "connect", "home": "overview", "bypass": "billing", "support": "help"}[action]
		q.Set("section", section)
		if action == "bypass" {
			q.Set("target", "bypass")
		}
		if action == "support" {
			q.Set("chat", "1")
		}
	}
	if token != "" {
		q.Set("notice", token)
	}
	u.RawQuery = q.Encode()
	return u.String()
}
func (s *CustomerNotificationService) Process(ctx context.Context) error {
	if s.notifier == nil {
		return nil
	}
	scenarios, err := s.repo.NotificationScenarios(ctx)
	if err != nil {
		return err
	}
	byID := map[string]repository.NotificationScenario{}
	for _, scenario := range scenarios {
		byID[scenario.ID] = scenario
	}
	for i := 0; i < 30; i++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		n, err := s.repo.ClaimCustomerNotification(ctx)
		if err != nil {
			return err
		}
		if n == nil {
			return nil
		}
		if err = s.deliver(ctx, n, byID); err != nil {
			return err
		}
	}
	return nil
}
func (s *CustomerNotificationService) deliver(ctx context.Context, n *repository.CustomerNotification, scenarios map[string]repository.NotificationScenario) error {
	now := time.Now().UTC()
	purchase := strings.HasPrefix(n.Kind, "purchase_")
	started := time.Now()
	phase := func(value string) {
		if purchase {
			slog.Info("R1 purchase notification delivery", "phase", value, "kind", n.Kind, "attempt", n.Attempts, "elapsed_ms", time.Since(started).Milliseconds())
		}
	}
	phase("started")
	finish := func(status, body, reason string, next time.Time) error {
		phase("finish_" + status + "_started")
		err := s.repo.FinishCustomerNotification(ctx, n, status, body, reason, next)
		if err != nil && purchase {
			slog.Warn("R1 purchase notification finish failed", "kind", n.Kind, "attempt", n.Attempts, "error_type", fmt.Sprintf("%T", err))
		}
		phase("finish_" + status + "_completed")
		return err
	}
	scenario, exists := scenarios[n.Kind]
	if !exists || !scenario.Enabled {
		return finish("cancelled", "", "Сценарий отключён", now)
	}
	phase("preferences_started")
	p, err := s.repo.NotificationPreferences(ctx, n.UserID)
	if err != nil {
		phase("preferences_failed")
		return err
	}
	phase("user_lookup_started")
	user, err := s.repo.User.GetByID(ctx, n.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		phase("user_missing")
		return finish("cancelled", "", "Аккаунт не найден", now)
	}
	if err != nil {
		phase("user_lookup_failed")
		return err
	}
	phase("user_lookup_completed")
	if !user.IsActive {
		return finish("cancelled", "", "Аккаунт отключён", now)
	}
	if !purchase {
		allowed := p.Reminders
		if n.Kind == "bypass_low" {
			allowed = p.Traffic
		}
		if n.Kind == "winback" {
			allowed = p.Marketing
		}
		if !allowed {
			return finish("cancelled", "", "Отключено пользователем", now)
		}
		if !n.Expiry.Valid || !user.ExpireAt.Valid || !n.Expiry.Time.Equal(user.ExpireAt.Time) {
			return finish("cancelled", "", "Срок подписки изменился", now)
		}
		left := user.ExpireAt.Time.Sub(now)
		switch n.Kind {
		case "expiry_72h", "expiry_24h", "expiry_3h", "trial_3h":
			if left <= 0 || left > time.Duration(scenario.Hours)*time.Hour {
				return finish("cancelled", "", "Напоминание устарело", now)
			}
			for _, other := range scenarios {
				if other.Enabled && other.Hours > 0 && other.Hours < scenario.Hours && strings.HasPrefix(other.ID, "expiry_") && strings.HasPrefix(n.Kind, "expiry_") && left <= time.Duration(other.Hours)*time.Hour {
					return finish("cancelled", "", "Есть более актуальное напоминание", now)
				}
			}
		case "expired", "trial_expired":
			if left > 0 || left < -24*time.Hour {
				return finish("cancelled", "", "Сообщение устарело", now)
			}
		case "winback":
			if left > -time.Duration(scenario.Hours)*time.Hour || left < -time.Duration(scenario.Hours+168)*time.Hour {
				return finish("cancelled", "", "Предложение устарело", now)
			}
		case "setup_help":
			if left <= 0 || user.OnboardingCompleted || now.Sub(n.CreatedAt) > 48*time.Hour {
				return finish("cancelled", "", "Настройка завершена или доступ закончился", now)
			}
		}
		if next := NextNotificationTime(now, p); next.After(now) {
			return finish("deferred", "", "", next)
		}
	}
	remaining := int64(0)
	if n.Kind == "bypass_low" {
		quota, left, threshold, enabled, err := s.repo.TrafficNotificationState(ctx, n.UserID)
		if err != nil {
			return err
		}
		remaining = left
		if !enabled || !n.Quota.Valid || quota != n.Quota.Int64 || remaining <= 0 || remaining > threshold || !user.ExpireAt.Time.After(now) {
			return finish("cancelled", "", "Остаток пакета изменился", now)
		}
	}
	expiry := user.ExpireAt.Time
	if purchase {
		var payload struct {
			Expiry time.Time `json:"expiry"`
		}
		if err = json.Unmarshal(n.Payload, &payload); err != nil {
			return finish("failed", "", "Некорректные данные покупки", now)
		}
		if !payload.Expiry.IsZero() {
			expiry = payload.Expiry
		}
	}
	body := NotificationText(scenario, p, expiry, remaining)
	markup := &tele.ReplyMarkup{}
	app, browser := "", ""
	if s.cfg != nil {
		app = NotificationURL(s.cfg.MiniAppURL, scenario.Action, n.Token, true)
		browser = NotificationURL(s.cfg.UserDomain, scenario.Action, n.Token, false)
	}
	if app != "" {
		markup.Inline(markup.Row(markup.WebApp(scenario.Button, &tele.WebApp{URL: app})))
	} else if browser != "" {
		markup.Inline(markup.Row(markup.URL(scenario.Button, browser)))
	}
	// A browser link also gives email recipients the same next action.
	if browser != "" {
		body += "\n\n<a href=\"" + html.EscapeString(browser) + "\">" + html.EscapeString(scenario.Button) + "</a>"
	}
	phase("send_started")
	err = s.notifier.SendWithMarkup(ctx, n.UserID, body, markup)
	if err == nil {
		phase("send_completed")
		return finish("sent", body, "", now)
	}
	phase("send_failed")
	if purchase {
		slog.Warn("R1 purchase notification send failed", "kind", n.Kind, "attempt", n.Attempts, "error_type", fmt.Sprintf("%T", err))
	}
	permanent := errors.Is(err, tele.ErrBlockedByUser) || errors.Is(err, tele.ErrUserIsDeactivated) || errors.Is(err, tele.ErrChatNotFound) || errors.Is(err, tele.ErrNotStartedByUser)
	if permanent || n.Attempts >= 12 {
		return finish("failed", body, "Не удалось доставить сообщение", now)
	}
	return finish("retry", body, "Временная ошибка доставки; повторим позже", now.Add(time.Duration(min(3600, 30*(1<<min(n.Attempts, 7))))*time.Second))
}
