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

func clearSSOEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"OMR_SSO_MODE", "OMR_SSO_ISSUER", "OMR_SSO_CLIENT_ID", "OMR_SSO_CLIENT_SECRET", "OMR_SSO_REDIRECT_URL", "OMR_SSO_SCOPES", "OMR_SSO_LEGACY_ISSUER"} {
		t.Setenv(key, "")
	}
}

func TestSSOMode(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	clearSSOEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SSOMode != "legacy" || cfg.SSOIssuer != "https://sso.dieza.net" || cfg.SSOClientID != "omr-web" ||
		cfg.SSORedirectURL != "https://omr.dieza.net/auth/callback" || cfg.SSOScopes != "openid profile email offline_access" {
		t.Fatalf("SSO defaults: %+v", cfg)
	}
	if cfg.SSOEnabled() {
		t.Fatal("по умолчанию режим legacy, OIDC выключен")
	}

	t.Setenv("OMR_SSO_MODE", "oidc")
	cfg, err = Load()
	if err != nil || !cfg.SSOEnabled() || cfg.SSOClientSecret != "" {
		t.Fatalf("oidc без секрета — публичный клиент (goauth), должно быть валидно: %+v %v", cfg, err)
	}
	t.Setenv("OMR_SSO_CLIENT_SECRET", "s3cret")
	cfg, err = Load()
	if err != nil || !cfg.SSOEnabled() || cfg.SSOClientSecret != "s3cret" {
		t.Fatalf("oidc с секретом: %+v %v", cfg, err)
	}

	t.Setenv("OMR_SSO_MODE", "weird")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "OMR_SSO_MODE") {
		t.Fatalf("неизвестный режим: %v", err)
	}

	// несекретные значения — из YAML, env их перекрывает; секрет в YAML недопустим
	t.Setenv("OMR_SSO_MODE", "")
	path := writeConfig(t, "OMR_SSO_ISSUER: https://sso.example.test\nOMR_SSO_CLIENT_ID: other\n")
	t.Setenv("OMR_CONFIG_FILE", path)
	cfg, err = Load()
	if err != nil || cfg.SSOIssuer != "https://sso.example.test" || cfg.SSOClientID != "other" {
		t.Fatalf("YAML: %+v %v", cfg, err)
	}
	t.Setenv("OMR_SSO_ISSUER", "https://env.example.test/")
	cfg, _ = Load()
	if cfg.SSOIssuer != "https://env.example.test" {
		t.Fatalf("env должен перекрывать YAML и срезать слеш: %q", cfg.SSOIssuer)
	}
	path = writeConfig(t, "OMR_SSO_CLIENT_SECRET: leaked\n")
	t.Setenv("OMR_CONFIG_FILE", path)
	if _, err := Load(); err == nil {
		t.Fatal("секрет клиента в YAML должен отклоняться")
	}
}

func TestSSOLegacyIssuer(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	clearSSOEnv(t)

	cfg, err := Load()
	if err != nil || cfg.SSOLegacyIssuer != "" {
		t.Fatalf("по умолчанию legacy issuer пуст: %q %v", cfg.SSOLegacyIssuer, err)
	}

	t.Setenv("OMR_SSO_LEGACY_ISSUER", "https://sso.dieza.net/")
	t.Setenv("OMR_SSO_ISSUER", "https://auth.dieza.net")
	cfg, err = Load()
	if err != nil || cfg.SSOLegacyIssuer != "https://sso.dieza.net" || cfg.SSOIssuer != "https://auth.dieza.net" {
		t.Fatalf("legacy из env со срезанным слешем: %+v %v", cfg, err)
	}

	// равен основному issuer (с точностью до слеша) — отключён, без ошибки
	t.Setenv("OMR_SSO_LEGACY_ISSUER", "https://auth.dieza.net/")
	cfg, err = Load()
	if err != nil || cfg.SSOLegacyIssuer != "" {
		t.Fatalf("legacy == issuer должен отключаться: %q %v", cfg.SSOLegacyIssuer, err)
	}

	// из YAML; env его перекрывает
	t.Setenv("OMR_SSO_ISSUER", "")
	t.Setenv("OMR_SSO_LEGACY_ISSUER", "")
	t.Setenv("OMR_CONFIG_FILE", writeConfig(t, "OMR_SSO_ISSUER: https://auth.dieza.net\nOMR_SSO_LEGACY_ISSUER: https://sso.dieza.net/\n"))
	cfg, err = Load()
	if err != nil || cfg.SSOLegacyIssuer != "https://sso.dieza.net" {
		t.Fatalf("legacy из YAML: %q %v", cfg.SSOLegacyIssuer, err)
	}
	t.Setenv("OMR_SSO_LEGACY_ISSUER", "https://old.example.test")
	cfg, _ = Load()
	if cfg.SSOLegacyIssuer != "https://old.example.test" {
		t.Fatalf("env должен перекрывать YAML: %q", cfg.SSOLegacyIssuer)
	}
}
