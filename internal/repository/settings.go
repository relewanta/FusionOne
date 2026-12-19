package repository

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/lib/pq"
	"sort"
	"strconv"
	"strings"

	"remnawave-fusion/internal/config"
)

type SettingsRepository interface {
	Get(ctx context.Context, key string) (string, error)
	GetAll(ctx context.Context) (map[string]string, error)
	Set(ctx context.Context, key, value string) error
	SetMultiple(ctx context.Context, settings map[string]string) error
}

type settingsRepo struct {
	db DBTX
}

func (r *settingsRepo) Get(ctx context.Context, key string) (string, error) {
	var val string
	err := r.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key = $1", key).Scan(&val)
	return val, err
}

func (r *settingsRepo) GetAll(ctx context.Context) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, "SELECT key, value FROM settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		res[k] = v
	}
	return res, rows.Err()
}

func (r *settingsRepo) Set(ctx context.Context, key, value string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES ($1, $2) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}

func (r *settingsRepo) SetMultiple(ctx context.Context, settings map[string]string) error {
	keys := make([]string, 0, len(settings))
	for key := range settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := r.Set(ctx, k, settings[k]); err != nil {
			return err
		}
	}
	return nil
}

type VPNApp struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	Description    string                 `json:"description"`
	Badge          string                 `json:"badge"`
	Scheme         string                 `json:"scheme"`
	EncryptedLinks bool                   `json:"encrypted_links"`
	Links          map[string]string      `json:"links"`
	Instructions   map[string]interface{} `json:"instructions"`
}

type AppSettings struct {
	TrialTariffID         string         `json:"trial_tariff_id"`
	TrialEnabled          bool           `json:"trial_enabled"`
	TrialDays             int            `json:"trial_days"`
	TrialBypassGB         int            `json:"trial_bypass_gb"`
	TrialDevices          int            `json:"trial_devices"`
	LegalRevision         string         `json:"legal_revision"`
	GuideArticles         []GuideArticle `json:"guide_articles"`
	LandingFAQText        string         `json:"landing_faq_text"`
	AccountFAQText        string         `json:"account_faq_text"`
	AccountFAQEnabled     bool           `json:"account_faq_enabled"`
	TermsUrl              string         `json:"terms_url"`
	RulesUrl              string         `json:"rules_url"`
	PrivacyUrl            string         `json:"privacy_url"`
	AppName               string         `json:"app_name"`
	VpnApps               []VPNApp       `json:"vpn_apps"`
	SupportChannel        string         `json:"support_channel"`
	StorageBackend        string         `json:"storage_backend"`
	SupportMediaMaxDays   int            `json:"support_media_max_days"`
	SupportMediaMaxSizeMB int            `json:"support_media_max_size_mb"`
}

func DefaultVPNApps(cfg *config.Config) []VPNApp {
	app1Links := map[string]string{"ios": "", "android": "", "windows": "", "mac": ""}
	app2Links := map[string]string{"ios": "", "android": "", "windows": "", "mac": ""}
	if cfg != nil {
		app1Links = map[string]string{
			"ios":     cfg.AppURLiOS,
			"android": cfg.AppURLAndroid,
			"windows": cfg.AppURLWin,
			"mac":     cfg.AppURLMac,
		}
		app2Links = map[string]string{
			"ios":     cfg.AppURLiOS,
			"android": cfg.AppURLAndroid,
			"windows": cfg.AppURLWin,
			"mac":     cfg.AppURLMac,
		}
	}

	app1Instructions := map[string]interface{}{
		"ios":     []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "Откройте приложение Happ.", "Нажмите значок «+» в правом верхнем углу и выберите «Вставить из буфера»."},
		"android": []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "Откройте приложение Happ.", "Нажмите значок «+» и выберите «Вставить из буфера»."},
		"windows": []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "Откройте Happ на ПК.", "Нажмите «Добавить подписку» и вставьте скопированную ссылку."},
		"mac":     []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "Откройте Happ на Mac.", "Нажмите «+» и импортируйте подписку из буфера."},
	}

	app2Instructions := map[string]interface{}{
		"ios":     []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "Откройте приложение Incy.", "Нажмите «Добавить сервер» -> «Импорт из буфера»."},
		"android": []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "Откройте приложение Incy.", "Нажмите «+» для добавления скопированной ссылки."},
		"windows": []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "В приложении Incy нажмите «Импортировать URL»."},
		"mac":     []string{"Скопируйте ссылку подписки в разделе «Настройка» вашего кабинета.", "В приложении Incy нажмите «Импортировать URL»."},
	}

	return []VPNApp{
		{
			ID:           "happ",
			Name:         "Happ",
			Description:  "Быстрое подключение и высокий аптайм",
			Badge:        "star",
			Scheme:       "happ://add/",
			Links:        app1Links,
			Instructions: app1Instructions,
		},
		{
			ID:           "incy",
			Name:         "Incy",
			Description:  "Альтернативный надежный клиент",
			Badge:        "",
			Scheme:       "incy://add/",
			Links:        app2Links,
			Instructions: app2Instructions,
		},
		{
			ID:          "v2raytun",
			Name:        "v2rayTun",
			Description: "Импорт единой подписки",
			Scheme:      "v2raytun://import/",
			Links:       map[string]string{"ios": "", "android": "", "windows": "", "mac": ""},
			Instructions: map[string]interface{}{
				"ios":     []string{"Скопируйте ссылку подписки.", "В v2rayTun добавьте подписку из буфера обмена."},
				"android": []string{"Скопируйте ссылку подписки.", "В v2rayTun добавьте подписку из буфера обмена."},
			},
		},
	}
}

func GetSettings(repo SettingsRepository, cfg *config.Config) AppSettings {
	s, err := LoadSettings(context.Background(), repo, cfg)
	if err != nil {
		s.VpnApps = DefaultVPNApps(cfg)
		s.AppName = "Remnawave"
		s.SupportChannel = "web"
		s.StorageBackend = "local"
		return s
	}
	return s
}

// LoadSettings distinguishes unavailable settings from a successful empty result.
func LoadSettings(ctx context.Context, repo SettingsRepository, cfg *config.Config) (AppSettings, error) {
	m, err := repo.GetAll(ctx)
	if err != nil {
		return AppSettings{}, err
	}
	return settingsFromValues(m, cfg)
}

// LoadPublicSettings fetches only public presentation/trial configuration. The
// logo body, credentials and private storage/support settings are never read.
func (r *Repository) LoadPublicSettings(ctx context.Context, cfg *config.Config) (AppSettings, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT key, value FROM settings WHERE key = ANY($1)`, pq.Array([]string{"trial_tariff_id", "trial_enabled", "trial_days", "trial_devices", "trial_bypass_gb", "legal_revision", "app_name", "vpn_apps", "terms_url", "rules_url", "privacy_url", "landing_faq_text", "account_faq_text", "account_faq_enabled", "support_channel"}))
	if err != nil {
		return AppSettings{}, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err = rows.Scan(&k, &v); err != nil {
			return AppSettings{}, err
		}
		m[k] = v
	}
	if err = rows.Err(); err != nil {
		return AppSettings{}, err
	}
	return settingsFromValues(m, cfg)
}
func settingsFromValues(m map[string]string, cfg *config.Config) (AppSettings, error) {
	var s AppSettings
	var err error

	s.TrialTariffID = m["trial_tariff_id"]
	s.TrialDays = 3
	// Trial is an explicitly controlled feature. Missing legacy settings must
	// fail closed instead of inheriting a positive TRIAL_DAYS value.
	s.TrialEnabled = false
	if cfg != nil {
		s.TrialDays = cfg.TrialDays
	}
	s.TrialDevices = 3
	s.LegalRevision = "1"
	if v, ok := m["trial_enabled"]; ok {
		s.TrialEnabled, err = strconv.ParseBool(v)
		if err != nil {
			return s, errors.New("invalid trial_enabled")
		}
	}
	if v, ok := m["trial_days"]; ok {
		s.TrialDays, err = strconv.Atoi(v)
		if err != nil {
			return s, errors.New("invalid trial_days")
		}
	}
	if v, ok := m["trial_devices"]; ok {
		s.TrialDevices, err = strconv.Atoi(v)
		if err != nil {
			return s, errors.New("invalid trial_devices")
		}
	}
	if v, ok := m["trial_bypass_gb"]; ok {
		s.TrialBypassGB, err = strconv.Atoi(v)
		if err != nil || s.TrialBypassGB < 0 || s.TrialBypassGB > 1000 {
			return s, errors.New("invalid trial_bypass_gb")
		}
	}
	if v := m["legal_revision"]; v != "" {
		s.LegalRevision = v
	}
	s.LandingFAQText = FAQBody(m["landing_faq_text"])
	s.AccountFAQText = FAQBody(m["account_faq_text"])
	s.AccountFAQEnabled = true
	if value, ok := m["account_faq_enabled"]; ok {
		s.AccountFAQEnabled, err = strconv.ParseBool(value)
		if err != nil {
			return s, errors.New("invalid account_faq_enabled")
		}
	}

	s.TermsUrl = m["terms_url"]
	s.RulesUrl = m["rules_url"]
	s.PrivacyUrl = m["privacy_url"]
	s.AppName = m["app_name"]
	if s.AppName == "" {
		s.AppName = "Remnawave"
	}

	s.SupportChannel = m["support_channel"]
	if s.SupportChannel == "" {
		s.SupportChannel = "web"
	}

	s.StorageBackend = m["storage_backend"]
	if s.StorageBackend == "" {
		s.StorageBackend = "local"
	}

	if maxDaysStr, ok := m["support_media_max_days"]; ok {
		s.SupportMediaMaxDays, _ = strconv.Atoi(maxDaysStr)
	}
	if maxSizeStr, ok := m["support_media_max_size_mb"]; ok {
		s.SupportMediaMaxSizeMB, _ = strconv.Atoi(maxSizeStr)
	}

	if appsJSON, ok := m["vpn_apps"]; ok && appsJSON != "" {
		if err := json.Unmarshal([]byte(appsJSON), &s.VpnApps); err != nil {
			return s, errors.New("invalid VPN app settings")
		}
	}
	if len(s.VpnApps) == 0 {
		s.VpnApps = DefaultVPNApps(cfg)
	}
	if raw, ok := m["guide_articles"]; ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.GuideArticles); err != nil {
			return s, errors.New("invalid guide articles settings")
		}
		if s.GuideArticles == nil {
			s.GuideArticles = []GuideArticle{}
		}
	} else {
		s.GuideArticles = DefaultGuideArticles(s.VpnApps)
	}
	return s, nil
}

// FAQBody stores only question/answer entries; there is no section introduction.
func FAQBody(value string) string {
	start := strings.Index(strings.ToLower(value), "<b>")
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(value[start:])
}
