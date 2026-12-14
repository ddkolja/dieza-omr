// Package config загружает несекретные настройки из config.yaml и
// переопределения/секреты из переменных окружения.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	DatabaseURL   string
	StoragePath   string
	Port          string
	SessionKey    string
	DiezaURL      string // единый вход dieza.net
	AppleClientID string // Apple Sign In Service ID
	ModelPath     string // путь к ONNX-модели U-Net (только env)

	// Единый вход SSO (OIDC). SSOMode: legacy — прежние механизмы входа, oidc — вход через sso.dieza.net.
	SSOMode         string
	SSOIssuer       string
	SSOClientID     string
	SSOClientSecret string // только env; необязателен (публичный клиент goauth)
	SSORedirectURL  string
	SSOScopes       string
	// SSOLegacyIssuer — прежний SSO, чьи Bearer-токены ещё принимаются на время миграции iOS; пусто = выключено.
	SSOLegacyIssuer string
}

// fileConfig намеренно содержит только несекретные поля, которые оба процесса
// читают через Config. Неизвестные ключи, в том числе секреты, отклоняются.
type fileConfig struct {
	StoragePath    string `yaml:"OMR_STORAGE_PATH"`
	Port           string `yaml:"OMR_PORT"`
	DiezaURL       string `yaml:"OMR_DIEZA_URL"`
	AppleClientID  string `yaml:"OMR_APPLE_CLIENT_ID"`
	SSOMode        string `yaml:"OMR_SSO_MODE"`
	SSOIssuer      string `yaml:"OMR_SSO_ISSUER"`
	SSOClientID    string `yaml:"OMR_SSO_CLIENT_ID"`
	SSORedirectURL string `yaml:"OMR_SSO_REDIRECT_URL"`
	SSOScopes      string `yaml:"OMR_SSO_SCOPES"`
	SSOLegacy      string `yaml:"OMR_SSO_LEGACY_ISSUER"`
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
		DatabaseURL:   os.Getenv("OMR_DATABASE_URL"),
		StoragePath:   file.StoragePath,
		Port:          file.Port,
		SessionKey:    os.Getenv("OMR_SESSION_KEY"),
		DiezaURL:      file.DiezaURL,
		AppleClientID: file.AppleClientID,
		ModelPath:     os.Getenv("OMR_MODEL_PATH"),

		SSOMode:         file.SSOMode,
		SSOIssuer:       file.SSOIssuer,
		SSOClientID:     file.SSOClientID,
		SSOClientSecret: os.Getenv("OMR_SSO_CLIENT_SECRET"),
		SSORedirectURL:  file.SSORedirectURL,
		SSOScopes:       file.SSOScopes,
		SSOLegacyIssuer: file.SSOLegacy,
	}
	if v := os.Getenv("OMR_STORAGE_PATH"); v != "" {
		cfg.StoragePath = v
	}
	if v := os.Getenv("OMR_PORT"); v != "" {
		cfg.Port = v
	}
	if v := os.Getenv("OMR_DIEZA_URL"); v != "" {
		cfg.DiezaURL = v
	}
	if v := os.Getenv("OMR_APPLE_CLIENT_ID"); v != "" {
		cfg.AppleClientID = v
	}

	for env, dst := range map[string]*string{
		"OMR_SSO_MODE": &cfg.SSOMode, "OMR_SSO_ISSUER": &cfg.SSOIssuer, "OMR_SSO_CLIENT_ID": &cfg.SSOClientID,
		"OMR_SSO_REDIRECT_URL": &cfg.SSORedirectURL, "OMR_SSO_SCOPES": &cfg.SSOScopes, "OMR_SSO_LEGACY_ISSUER": &cfg.SSOLegacyIssuer,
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
	setDefault(&cfg.SSOMode, "legacy")
	setDefault(&cfg.SSOIssuer, "https://sso.dieza.net")
	setDefault(&cfg.SSOClientID, "omr-web")
	setDefault(&cfg.SSORedirectURL, "https://omr.dieza.net/auth/callback")
	setDefault(&cfg.SSOScopes, "openid profile email offline_access")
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
	if cfg.Port == "" {
		cfg.Port = "8142"
	}
	if cfg.DiezaURL == "" {
		cfg.DiezaURL = "https://dieza.net"
	}
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("OMR_DATABASE_URL не задан")
	}
	if cfg.SessionKey == "" {
		return nil, fmt.Errorf("OMR_SESSION_KEY не задан")
	}
	return cfg, nil
}

// SSOEnabled — вход идёт через OIDC-сервер SSO (режим oidc).
func (c *Config) SSOEnabled() bool { return c.SSOMode == "oidc" }
