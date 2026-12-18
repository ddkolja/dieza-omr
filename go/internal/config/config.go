// Package config загружает несекретные настройки из config.yaml и
// переопределения/секреты из переменных окружения.
package config

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	DatabaseURL          string
	StoragePath          string
	StaticDir            string
	Port                 string
	SessionKey           string
	DiezaURL             string // единый вход dieza.net
	DiezaProfileURL      string // URL профиля legacy-входа dieza.net (/api/me)
	DiezaSIDSecret       string // только env; секрет подписи legacy cookie sid
	SSOSecret            string // только env; секрет подписи legacy cookie dn_sso
	TelegramBotToken     string // только env; токен бота Telegram Login Widget
	AppleClientID        string // Apple Sign In Service ID (web)
	AppleBundleID        string // Apple App Bundle ID (native ScoreOMR)
	StripeSecretKey      string // только env
	StripeWebhookSecret  string // только env
	AppStoreSharedSecret string // только env
	OpenAccess           bool   // только env (OMR_OPEN_ACCESS); временный открытый доступ
	ModelPath            string // путь к ONNX-модели U-Net (только env)

	// Единый вход SSO (OIDC). SSOMode: legacy — прежние механизмы входа, oidc — вход через sso.dieza.net.
	BaseURL          string
	SSOMode          string
	SSOIssuer        string
	SSOClientID      string
	SSOClientSecret  string // только env; необязателен (публичный клиент goauth)
	SSORedirectURL   string
	SSOScopes        string
	SSOPostLogoutURL string
	SSOProviders     []string
	// SSOLegacyIssuer — прежний SSO, чьи Bearer-токены ещё принимаются на время миграции iOS; пусто = выключено.
	SSOLegacyIssuer      string
	AllowInsecureCookies bool // явный opt-in для локальных не-TLS HTTP-стендов
}

// fileConfig намеренно содержит только несекретные поля, которые оба процесса
// читают через Config. Неизвестные ключи, в том числе секреты, отклоняются.
type fileConfig struct {
	StoragePath          string `yaml:"OMR_STORAGE_PATH"`
	StaticDir            string `yaml:"OMR_STATIC_DIR"`
	Port                 string `yaml:"OMR_PORT"`
	BaseURL              string `yaml:"OMR_BASE_URL"`
	DiezaURL             string `yaml:"OMR_DIEZA_URL"`
	DiezaProfileURL      string `yaml:"OMR_DIEZA_PROFILE_URL"`
	AppleClientID        string `yaml:"OMR_APPLE_CLIENT_ID"`
	AppleBundleID        string `yaml:"OMR_APPLE_BUNDLE_ID"`
	SSOMode              string `yaml:"OMR_SSO_MODE"`
	SSOIssuer            string `yaml:"OMR_SSO_ISSUER"`
	SSOClientID          string `yaml:"OMR_SSO_CLIENT_ID"`
	SSORedirectURL       string `yaml:"OMR_SSO_REDIRECT_URL"`
	SSOScopes            string `yaml:"OMR_SSO_SCOPES"`
	SSOLegacy            string `yaml:"OMR_SSO_LEGACY_ISSUER"`
	SSOPostLogoutURL     string `yaml:"OMR_SSO_POST_LOGOUT_URL"`
	SSOProviders         string `yaml:"OMR_SSO_PROVIDERS"`
	AllowInsecureCookies bool   `yaml:"OMR_ALLOW_INSECURE_COOKIES"`
}

func readFile(path string, required bool) (fileConfig, error) {
	var values fileConfig
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) && !required {
		return values, nil
	}
	if err != nil {
		return values, fmt.Errorf("open config %s: %w", path, err)
	}
	defer f.Close()

	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err := decoder.Decode(&values); err != nil {
		return values, fmt.Errorf("decode config %s: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return values, fmt.Errorf("decode config %s: multiple YAML documents", path)
		}
		return values, fmt.Errorf("decode config %s: %w", path, err)
	}
	return values, nil
}

func Load() (*Config, error) {
	path := os.Getenv("OMR_CONFIG_FILE")
	required := path != ""
	if path == "" {
		path = "config.yaml"
	}
	file, err := readFile(path, required)
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		DatabaseURL:          os.Getenv("OMR_DATABASE_URL"),
		StoragePath:          file.StoragePath,
		StaticDir:            file.StaticDir,
		Port:                 file.Port,
		SessionKey:           os.Getenv("OMR_SESSION_KEY"),
		DiezaURL:             file.DiezaURL,
		DiezaProfileURL:      file.DiezaProfileURL,
		DiezaSIDSecret:       os.Getenv("DIEZA_SID_SECRET"),
		SSOSecret:            os.Getenv("OMR_SSO_SECRET"),
		TelegramBotToken:     os.Getenv("TELEGRAM_BOT_TOKEN"),
		AppleClientID:        file.AppleClientID,
		AppleBundleID:        file.AppleBundleID,
		StripeSecretKey:      os.Getenv("STRIPE_SECRET_KEY"),
		StripeWebhookSecret:  os.Getenv("STRIPE_WEBHOOK_SECRET"),
		AppStoreSharedSecret: os.Getenv("APPSTORE_SHARED_SECRET"),
		ModelPath:            os.Getenv("OMR_MODEL_PATH"),

		BaseURL:              file.BaseURL,
		SSOMode:              file.SSOMode,
		SSOIssuer:            file.SSOIssuer,
		SSOClientID:          file.SSOClientID,
		SSOClientSecret:      os.Getenv("OMR_SSO_CLIENT_SECRET"),
		SSORedirectURL:       file.SSORedirectURL,
		SSOScopes:            file.SSOScopes,
		SSOPostLogoutURL:     file.SSOPostLogoutURL,
		SSOLegacyIssuer:      file.SSOLegacy,
		AllowInsecureCookies: file.AllowInsecureCookies,
	}
	providersRaw := file.SSOProviders
	if v := os.Getenv("OMR_SSO_PROVIDERS"); v != "" {
		providersRaw = v
	}
	cfg.SSOProviders = parseSSOProviders(providersRaw)
	if v := os.Getenv("OMR_ALLOW_INSECURE_COOKIES"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("OMR_ALLOW_INSECURE_COOKIES=%q: %w", v, err)
		}
		cfg.AllowInsecureCookies = b
	}
	if v := os.Getenv("OMR_OPEN_ACCESS"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("OMR_OPEN_ACCESS=%q: %w", v, err)
		}
		cfg.OpenAccess = b
	}

	for env, dst := range map[string]*string{
		"OMR_STORAGE_PATH": &cfg.StoragePath, "OMR_STATIC_DIR": &cfg.StaticDir,
		"OMR_PORT": &cfg.Port, "OMR_DIEZA_URL": &cfg.DiezaURL,
		"OMR_DIEZA_PROFILE_URL": &cfg.DiezaProfileURL,
		"OMR_APPLE_CLIENT_ID":   &cfg.AppleClientID, "OMR_APPLE_BUNDLE_ID": &cfg.AppleBundleID,
		"OMR_BASE_URL": &cfg.BaseURL, "OMR_SSO_MODE": &cfg.SSOMode, "OMR_SSO_ISSUER": &cfg.SSOIssuer,
		"OMR_SSO_CLIENT_ID": &cfg.SSOClientID, "OMR_SSO_REDIRECT_URL": &cfg.SSORedirectURL,
		"OMR_SSO_SCOPES": &cfg.SSOScopes, "OMR_SSO_LEGACY_ISSUER": &cfg.SSOLegacyIssuer,
		"OMR_SSO_POST_LOGOUT_URL": &cfg.SSOPostLogoutURL,
	} {
		if v := os.Getenv(env); v != "" {
			*dst = v
		}
	}
	setDefault := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	setDefault(&cfg.BaseURL, "https://omr.dieza.net")
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if err := validateHTTPURL("OMR_BASE_URL", cfg.BaseURL); err != nil {
		return nil, err
	}
	setDefault(&cfg.SSOMode, "legacy")
	setDefault(&cfg.SSOIssuer, "https://sso.dieza.net")
	setDefault(&cfg.SSOClientID, "omr-web")
	setDefault(&cfg.SSORedirectURL, "https://omr.dieza.net/auth/callback")
	setDefault(&cfg.SSOScopes, "openid profile email offline_access")
	setDefault(&cfg.SSOPostLogoutURL, cfg.BaseURL+"/")
	if err := validateHTTPURL("OMR_SSO_POST_LOGOUT_URL", cfg.SSOPostLogoutURL); err != nil {
		return nil, err
	}
	cfg.SSOIssuer = strings.TrimRight(cfg.SSOIssuer, "/")
	cfg.SSOLegacyIssuer = strings.TrimRight(cfg.SSOLegacyIssuer, "/")
	if cfg.SSOLegacyIssuer == cfg.SSOIssuer {
		cfg.SSOLegacyIssuer = "" // совпадает с основным — второго проверяющего не нужно
	}
	switch cfg.SSOMode {
	case "legacy":
	case "oidc":
		// OMR_SSO_CLIENT_SECRET необязателен: goauth — публичный PKCE-клиент, старый SSO — конфиденциальный.
	default:
		return nil, fmt.Errorf("OMR_SSO_MODE=%q: допустимо legacy или oidc", cfg.SSOMode)
	}

	if cfg.StoragePath == "" {
		cfg.StoragePath = "/var/lib/dieza-omr"
	}
	cfg.StaticDir = strings.TrimSpace(cfg.StaticDir)
	if cfg.StaticDir == "" {
		cfg.StaticDir = "/home/ubuntu/dieza-omr/app/static"
	}
	if cfg.Port == "" {
		cfg.Port = "8142"
	}
	setDefault(&cfg.DiezaURL, "https://dieza.net")
	cfg.DiezaURL = strings.TrimRight(strings.TrimSpace(cfg.DiezaURL), "/")
	if err := validateHTTPURL("OMR_DIEZA_URL", cfg.DiezaURL); err != nil {
		return nil, err
	}
	setDefault(&cfg.DiezaProfileURL, "https://games.dieza.net/api/me")
	cfg.DiezaProfileURL = strings.TrimSpace(cfg.DiezaProfileURL)
	if err := validateHTTPURL("OMR_DIEZA_PROFILE_URL", cfg.DiezaProfileURL); err != nil {
		return nil, err
	}
	cfg.AppleBundleID = strings.TrimSpace(cfg.AppleBundleID)
	setDefault(&cfg.AppleBundleID, "net.dieza.scoreomr")
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("OMR_DATABASE_URL не задан")
	}
	if cfg.SessionKey == "" {
		return nil, fmt.Errorf("OMR_SESSION_KEY не задан")
	}
	if len(cfg.SessionKey) < 32 {
		return nil, fmt.Errorf("OMR_SESSION_KEY должен быть не короче 32 байт")
	}
	if cfg.AllowInsecureCookies && isHTTPSURL(cfg.BaseURL) {
		return nil, fmt.Errorf("OMR_ALLOW_INSECURE_COOKIES=true недопустимо при https в OMR_BASE_URL (%s)", cfg.BaseURL)
	}
	if cfg.AllowInsecureCookies && isHTTPSURL(cfg.SSORedirectURL) {
		return nil, fmt.Errorf("OMR_ALLOW_INSECURE_COOKIES=true недопустимо при https в OMR_SSO_REDIRECT_URL (%s)", cfg.SSORedirectURL)
	}
	return cfg, nil
}

func validateHTTPURL(name, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) || u.Host == "" {
		return fmt.Errorf("%s=%q: ожидается http(s) URL с хостом", name, raw)
	}
	return nil
}

func parseSSOProviders(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{"google", "github", "telegram"}
	}
	out := make([]string, 0)
	seen := make(map[string]struct{})
	for _, part := range strings.Split(raw, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func isHTTPSURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		return true
	}
	u, err := url.Parse(trimmed)
	return err == nil && strings.EqualFold(u.Scheme, "https")
}

// SSOEnabled — вход идёт через OIDC-сервер SSO (режим oidc).
func (c *Config) SSOEnabled() bool { return c.SSOMode == "oidc" }
