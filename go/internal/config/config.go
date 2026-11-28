// Package config загружает несекретные настройки из config.yaml и
// переопределения/секреты из переменных окружения.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"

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

	// Несекретные параметры Atlas (docs/MIGRATIONS-PLAN.md). URL баз — только env.
	AtlasDialect       string
	AtlasSchema        string
	AtlasMigrationsDir string
	AtlasDevDatabase   string
}

// fileConfig намеренно содержит только несекретные поля, которые оба процесса
// читают через Config. Неизвестные ключи, в том числе секреты, отклоняются.
type fileConfig struct {
	StoragePath        string `yaml:"OMR_STORAGE_PATH"`
	Port               string `yaml:"OMR_PORT"`
	DiezaURL           string `yaml:"OMR_DIEZA_URL"`
	AppleClientID      string `yaml:"OMR_APPLE_CLIENT_ID"`
	AtlasDialect       string `yaml:"OMR_ATLAS_DIALECT"`
	AtlasSchema        string `yaml:"OMR_ATLAS_SCHEMA"`
	AtlasMigrationsDir string `yaml:"OMR_ATLAS_MIGRATIONS_DIR"`
	AtlasDevDatabase   string `yaml:"OMR_ATLAS_DEV_DATABASE"`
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

		AtlasDialect:       file.AtlasDialect,
		AtlasSchema:        file.AtlasSchema,
		AtlasMigrationsDir: file.AtlasMigrationsDir,
		AtlasDevDatabase:   file.AtlasDevDatabase,
	}
	if v := os.Getenv("OMR_ATLAS_DIALECT"); v != "" {
		cfg.AtlasDialect = v
	}
	if v := os.Getenv("OMR_ATLAS_SCHEMA"); v != "" {
		cfg.AtlasSchema = v
	}
	if v := os.Getenv("OMR_ATLAS_MIGRATIONS_DIR"); v != "" {
		cfg.AtlasMigrationsDir = v
	}
	if v := os.Getenv("OMR_ATLAS_DEV_DATABASE"); v != "" {
		cfg.AtlasDevDatabase = v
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

	if cfg.StoragePath == "" {
		cfg.StoragePath = "/var/lib/dieza-omr"
	}
	if cfg.Port == "" {
		cfg.Port = "8142"
	}
	if cfg.DiezaURL == "" {
		cfg.DiezaURL = "https://dieza.net"
	}
	if cfg.AtlasDialect == "" {
		cfg.AtlasDialect = "postgres"
	}
	if cfg.AtlasSchema == "" {
		cfg.AtlasSchema = "public"
	}
	if cfg.AtlasMigrationsDir == "" {
		cfg.AtlasMigrationsDir = "migrations"
	}
	if cfg.AtlasDevDatabase == "" {
		cfg.AtlasDevDatabase = "dieza_omr_dev"
	}
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("OMR_DATABASE_URL не задан")
	}
	if cfg.SessionKey == "" {
		return nil, fmt.Errorf("OMR_SESSION_KEY не задан")
	}
	return cfg, nil
}
