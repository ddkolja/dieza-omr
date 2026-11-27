// Package config загружает настройки из переменных окружения.
package config

import (
	"fmt"
	"os"
)

type Config struct {
	DatabaseURL   string
	StoragePath   string
	Port          string
	SessionKey    string
	DiezaURL      string // единый вход dieza.net
	AppleClientID string // Apple Sign In Service ID
	ModelPath     string // путь к ONNX-модели U-Net
}

func Load() (*Config, error) {
	cfg := &Config{
		DatabaseURL:   os.Getenv("OMR_DATABASE_URL"),
		StoragePath:   os.Getenv("OMR_STORAGE_PATH"),
		Port:          os.Getenv("OMR_PORT"),
		SessionKey:    os.Getenv("OMR_SESSION_KEY"),
		DiezaURL:      os.Getenv("OMR_DIEZA_URL"),
		AppleClientID: os.Getenv("OMR_APPLE_CLIENT_ID"),
		ModelPath:     os.Getenv("OMR_MODEL_PATH"),
	}

	// Значения по умолчанию
	if cfg.StoragePath == "" {
		cfg.StoragePath = "/var/lib/dieza-omr"
	}
	if cfg.Port == "" {
		cfg.Port = "8142"
	}
	if cfg.DiezaURL == "" {
		cfg.DiezaURL = "https://dieza.net"
	}

	// Проверка обязательных
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("OMR_DATABASE_URL не задан")
	}
	if cfg.SessionKey == "" {
		return nil, fmt.Errorf("OMR_SESSION_KEY не задан")
	}

	return cfg, nil
}
