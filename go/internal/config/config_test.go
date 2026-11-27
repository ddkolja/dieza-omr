package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupEnv(t *testing.T, configPath string) {
	t.Helper()
	t.Setenv("OMR_CONFIG_FILE", configPath)
	t.Setenv("OMR_DATABASE_URL", "postgres:///dieza_omr_test")
	t.Setenv("OMR_SESSION_KEY", "test-session-key")
	for _, key := range []string{"OMR_PORT", "OMR_STORAGE_PATH", "OMR_DIEZA_URL", "OMR_APPLE_CLIENT_ID"} {
		t.Setenv(key, "")
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadFileAndEnvironmentPrecedence(t *testing.T) {
	path := writeConfig(t, "OMR_PORT: '9000'\nOMR_STORAGE_PATH: /tmp/omr-files\nOMR_DIEZA_URL: https://example.test\nOMR_APPLE_CLIENT_ID: public-id\n")
	setupEnv(t, path)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9000" || cfg.StoragePath != "/tmp/omr-files" || cfg.DiezaURL != "https://example.test" || cfg.AppleClientID != "public-id" {
		t.Fatalf("YAML settings not applied: %+v", cfg)
	}
	t.Setenv("OMR_PORT", "9100")
	t.Setenv("OMR_STORAGE_PATH", "/tmp/override")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "9100" || cfg.StoragePath != "/tmp/override" || cfg.DiezaURL != "https://example.test" {
		t.Fatalf("environment did not override YAML: %+v", cfg)
	}
}

func TestLoadWithoutOptionalFile(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != "8142" || cfg.StoragePath != "/var/lib/dieza-omr" || cfg.DiezaURL != "https://dieza.net" {
		t.Fatalf("defaults changed: %+v", cfg)
	}
}

func TestLoadRejectsSecretInFile(t *testing.T) {
	path := writeConfig(t, "OMR_DATABASE_URL: postgres:///should-not-be-here\n")
	setupEnv(t, path)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "OMR_DATABASE_URL") {
		t.Fatalf("expected unknown secret key error, got %v", err)
	}
}

func TestLoadRejectsMultipleDocuments(t *testing.T) {
	path := writeConfig(t, "OMR_PORT: '9000'\n---\nOMR_PORT: '9001'\n")
	setupEnv(t, path)
	if _, err := Load(); err == nil {
		t.Fatal("expected multiple-document error")
	}
}

func TestLoadExplicitMissingFile(t *testing.T) {
	setupEnv(t, filepath.Join(t.TempDir(), "missing.yaml"))
	if _, err := Load(); err == nil {
		t.Fatal("expected missing config error")
	}
}

func TestRepositoryConfigParses(t *testing.T) {
	setupEnv(t, "../../../config.yaml")
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
}
