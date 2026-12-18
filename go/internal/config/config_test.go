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
	t.Setenv("OMR_SESSION_KEY", "test-session-key-0123456789abcdef")
	for _, key := range []string{
		"OMR_PORT", "OMR_STORAGE_PATH", "OMR_STATIC_DIR", "OMR_BASE_URL", "OMR_DIEZA_URL",
		"OMR_DIEZA_PROFILE_URL", "OMR_APPLE_CLIENT_ID", "OMR_APPLE_BUNDLE_ID", "OMR_ALLOW_INSECURE_COOKIES",
		"DIEZA_SID_SECRET", "OMR_SSO_SECRET", "TELEGRAM_BOT_TOKEN",
		"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET", "APPSTORE_SHARED_SECRET", "OMR_OPEN_ACCESS",
	} {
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
	for _, key := range []string{"OMR_SSO_MODE", "OMR_SSO_ISSUER", "OMR_SSO_CLIENT_ID", "OMR_SSO_CLIENT_SECRET", "OMR_SSO_REDIRECT_URL", "OMR_SSO_SCOPES", "OMR_SSO_LEGACY_ISSUER", "OMR_SSO_POST_LOGOUT_URL", "OMR_SSO_PROVIDERS"} {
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

func TestLoadSessionKeyValidation(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	clearSSOEnv(t)

	for _, tc := range []struct {
		name string
		key  string
		ok   bool
	}{
		{"пустой ключ", "", false},
		{"короткий ключ (31 байт)", strings.Repeat("a", 31), false},
		{"ровно 32 байта", strings.Repeat("a", 32), true},
		{"длинный ключ", strings.Repeat("k", 64), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OMR_SESSION_KEY", tc.key)
			cfg, err := Load()
			if tc.ok && (err != nil || cfg == nil) {
				t.Fatalf("ожидался успех, получено: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("ожидалась ошибка для ключа длиной %d", len(tc.key))
			}
		})
	}
}

func TestLoadAllowInsecureCookies(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	clearSSOEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowInsecureCookies {
		t.Fatal("по умолчанию OMR_ALLOW_INSECURE_COOKIES должен быть false")
	}

	// По умолчанию BaseURL / SSORedirectURL — https://..., поэтому true должен падать fail-fast.
	t.Setenv("OMR_ALLOW_INSECURE_COOKIES", "true")
	if _, err := Load(); err == nil {
		t.Fatal("ожидалась ошибка при OMR_ALLOW_INSECURE_COOKIES=true и https URL")
	}

	// https в BaseURL при http SSORedirectURL -> ошибка.
	t.Setenv("OMR_SSO_REDIRECT_URL", "http://localhost:8142/auth/callback")
	if _, err := Load(); err == nil {
		t.Fatal("ожидалась ошибка при https OMR_BASE_URL и OMR_ALLOW_INSECURE_COOKIES=true")
	}

	// http в BaseURL при https SSORedirectURL -> ошибка.
	t.Setenv("OMR_BASE_URL", "http://localhost:8142")
	t.Setenv("OMR_SSO_REDIRECT_URL", "HTTPS://omr.dieza.net/auth/callback")
	if _, err := Load(); err == nil {
		t.Fatal("ожидалась ошибка при uppercase HTTPS SSORedirectURL")
	}

	t.Setenv("OMR_SSO_REDIRECT_URL", "http://localhost:8142/auth/callback")
	cfg, err = Load()
	if err != nil || !cfg.AllowInsecureCookies {
		t.Fatalf("при http BaseURL и SSORedirectURL допустимо: %+v %v", cfg, err)
	}

	t.Setenv("OMR_ALLOW_INSECURE_COOKIES", "not-a-bool")
	if _, err := Load(); err == nil {
		t.Fatal("некорректное bool-значение должно отклоняться")
	}

	// Из YAML + переопределение из env.
	t.Setenv("OMR_ALLOW_INSECURE_COOKIES", "")
	t.Setenv("OMR_BASE_URL", "")
	t.Setenv("OMR_SSO_REDIRECT_URL", "")
	path := writeConfig(t, "OMR_BASE_URL: http://192.168.1.10:8142\nOMR_ALLOW_INSECURE_COOKIES: true\nOMR_SSO_REDIRECT_URL: http://192.168.1.10:8142/auth/callback\n")
	t.Setenv("OMR_CONFIG_FILE", path)
	cfg, err = Load()
	if err != nil || !cfg.AllowInsecureCookies {
		t.Fatalf("из YAML: %+v %v", cfg, err)
	}

	t.Setenv("OMR_ALLOW_INSECURE_COOKIES", "false")
	t.Setenv("OMR_BASE_URL", "https://omr.dieza.net")
	t.Setenv("OMR_SSO_REDIRECT_URL", "https://omr.dieza.net/auth/callback")
	cfg, err = Load()
	if err != nil || cfg.AllowInsecureCookies {
		t.Fatalf("env false должен перекрывать YAML true: %+v %v", cfg, err)
	}
}

func TestLoadBaseURLPostLogoutAndProviders(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	clearSSOEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://omr.dieza.net" || cfg.SSOPostLogoutURL != "https://omr.dieza.net/" {
		t.Fatalf("defaults BaseURL/PostLogout: %+v", cfg)
	}
	wantDefault := []string{"google", "github", "telegram"}
	if len(cfg.SSOProviders) != len(wantDefault) {
		t.Fatalf("default SSOProviders = %v", cfg.SSOProviders)
	}
	for i, w := range wantDefault {
		if cfg.SSOProviders[i] != w {
			t.Fatalf("default SSOProviders[%d] = %q, want %q", i, cfg.SSOProviders[i], w)
		}
	}

	// Trailing slash trim + derived post-logout URL + providers dedup/lowercase/trim.
	t.Setenv("OMR_BASE_URL", "http://localhost:8142/")
	t.Setenv("OMR_SSO_PROVIDERS", " GitHub , google, TELEGRAM, google ")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "http://localhost:8142" || cfg.SSOPostLogoutURL != "http://localhost:8142/" {
		t.Fatalf("custom BaseURL/PostLogout: %+v", cfg)
	}
	if got := strings.Join(cfg.SSOProviders, ","); got != "github,google,telegram" {
		t.Fatalf("SSOProviders = %v", cfg.SSOProviders)
	}

	// Явный OMR_SSO_POST_LOGOUT_URL.
	t.Setenv("OMR_SSO_POST_LOGOUT_URL", "https://omr.example.test/goodbye")
	cfg, err = Load()
	if err != nil || cfg.SSOPostLogoutURL != "https://omr.example.test/goodbye" {
		t.Fatalf("explicit SSOPostLogoutURL: %+v %v", cfg, err)
	}

	// Невалидные URL отклоняются.
	t.Setenv("OMR_SSO_POST_LOGOUT_URL", "ftp://bad.example/")
	if _, err := Load(); err == nil {
		t.Fatal("недопустимая схема OMR_SSO_POST_LOGOUT_URL должна отклоняться")
	}
	t.Setenv("OMR_SSO_POST_LOGOUT_URL", "")
	t.Setenv("OMR_BASE_URL", "not-a-url")
	if _, err := Load(); err == nil {
		t.Fatal("некорректный OMR_BASE_URL должен отклоняться")
	}
	t.Setenv("OMR_BASE_URL", "https://")
	if _, err := Load(); err == nil {
		t.Fatal("OMR_BASE_URL без хоста должен отклоняться")
	}

	// Загрузка из YAML + перекрытие env.
	t.Setenv("OMR_BASE_URL", "")
	t.Setenv("OMR_SSO_PROVIDERS", "")
	path := writeConfig(t, "OMR_BASE_URL: https://stage.omr.example/\nOMR_SSO_POST_LOGOUT_URL: https://stage.omr.example/done\nOMR_SSO_PROVIDERS: google,telegram\n")
	t.Setenv("OMR_CONFIG_FILE", path)
	cfg, err = Load()
	if err != nil || cfg.BaseURL != "https://stage.omr.example" || cfg.SSOPostLogoutURL != "https://stage.omr.example/done" || strings.Join(cfg.SSOProviders, ",") != "google,telegram" {
		t.Fatalf("YAML BaseURL/PostLogout/Providers: %+v %v", cfg, err)
	}
}

func TestLoadConsolidatedSecretsAndPaths(t *testing.T) {
	t.Chdir(t.TempDir())
	setupEnv(t, "")
	clearSSOEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StaticDir != "/home/ubuntu/dieza-omr/app/static" ||
		cfg.DiezaProfileURL != "https://games.dieza.net/api/me" ||
		cfg.AppleBundleID != "net.dieza.scoreomr" ||
		cfg.OpenAccess {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	// Секреты и биллинг загружаются только из env; в config.yaml отклоняются.
	for _, secretKey := range []string{
		"DIEZA_SID_SECRET", "OMR_SSO_SECRET", "TELEGRAM_BOT_TOKEN",
		"STRIPE_SECRET_KEY", "STRIPE_WEBHOOK_SECRET", "APPSTORE_SHARED_SECRET",
	} {
		path := writeConfig(t, secretKey+": leaked-value\n")
		t.Setenv("OMR_CONFIG_FILE", path)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), secretKey) {
			t.Fatalf("expected secret %s in YAML to be rejected, got %v", secretKey, err)
		}
	}

	t.Setenv("OMR_CONFIG_FILE", writeConfig(t, "OMR_STATIC_DIR: /srv/omr/static\nOMR_DIEZA_PROFILE_URL: https://profile.example/me\nOMR_APPLE_BUNDLE_ID: net.dieza.custom\n"))
	t.Setenv("DIEZA_SID_SECRET", "sid-secret")
	t.Setenv("OMR_SSO_SECRET", "sso-secret")
	t.Setenv("TELEGRAM_BOT_TOKEN", "tg-token")
	t.Setenv("STRIPE_SECRET_KEY", "sk_test_123")
	t.Setenv("STRIPE_WEBHOOK_SECRET", "whsec_123")
	t.Setenv("APPSTORE_SHARED_SECRET", "appstore-secret")
	t.Setenv("OMR_OPEN_ACCESS", "1")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StaticDir != "/srv/omr/static" ||
		cfg.DiezaProfileURL != "https://profile.example/me" ||
		cfg.AppleBundleID != "net.dieza.custom" ||
		cfg.DiezaSIDSecret != "sid-secret" ||
		cfg.SSOSecret != "sso-secret" ||
		cfg.TelegramBotToken != "tg-token" ||
		cfg.StripeSecretKey != "sk_test_123" ||
		cfg.StripeWebhookSecret != "whsec_123" ||
		cfg.AppStoreSharedSecret != "appstore-secret" ||
		!cfg.OpenAccess {
		t.Fatalf("consolidated env/config not applied: %+v", cfg)
	}

	// Невалидные URL и bool отклоняются fail-fast.
	t.Setenv("OMR_DIEZA_PROFILE_URL", "not-a-url")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid OMR_DIEZA_PROFILE_URL to fail")
	}
	t.Setenv("OMR_DIEZA_PROFILE_URL", "")
	t.Setenv("OMR_DIEZA_URL", "ftp://bad.example")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid OMR_DIEZA_URL to fail")
	}
	t.Setenv("OMR_DIEZA_URL", "")
	t.Setenv("OMR_OPEN_ACCESS", "not-a-bool")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid OMR_OPEN_ACCESS to fail")
	}
}
