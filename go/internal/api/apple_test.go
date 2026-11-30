package api

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"

	"dieza-omr/internal/config"
)

// signAppleJWT подписывает claims тестовым RSA-ключом (kid="test-key").
func signAppleJWT(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signing := enc(map[string]any{"alg": "RS256", "kid": "test-key", "typ": "JWT"}) + "." + enc(claims)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// appleTestServer — сервер с уже загруженным кэшем ключей: сеть в тестах не нужна.
func appleTestServer(t *testing.T) (*Server, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{cfg: &config.Config{AppleClientID: "net.dieza.omr.test"}}
	srv.appleKeys = []appleKey{{kid: "test-key", n: key.N, e: key.E}}
	srv.appleKeysFetched = time.Now()
	return srv, key
}

// TestVerifyAppleIDToken — P0-9: токен проверяется без паник, sub обязателен,
// aud принимается строкой и массивом, чужая подпись и просрочка отклоняются.
func TestVerifyAppleIDToken(t *testing.T) {
	srv, key := appleTestServer(t)
	ctx := context.Background()
	claims := func() map[string]any {
		return map[string]any{
			"sub": "001234.abcdef.0001",
			"aud": "net.dieza.omr.test",
			"iss": "https://appleid.apple.com",
			"exp": time.Now().Add(time.Hour).Unix(),
		}
	}

	got, err := srv.verifyAppleIDToken(ctx, signAppleJWT(t, key, claims()))
	if err != nil {
		t.Fatalf("valid token: %v", err)
	}
	if got["sub"] != "001234.abcdef.0001" {
		t.Fatalf("sub: %v", got["sub"])
	}

	// aud массивом — Apple присылает так для части клиентов.
	asArray := claims()
	asArray["aud"] = []any{"other.client", "net.dieza.omr.test"}
	if _, err := srv.verifyAppleIDToken(ctx, signAppleJWT(t, key, asArray)); err != nil {
		t.Fatalf("aud as array: %v", err)
	}

	cases := map[string]map[string]any{
		"без sub":       func() map[string]any { c := claims(); delete(c, "sub"); return c }(),
		"чужой aud":     func() map[string]any { c := claims(); c["aud"] = "evil.client"; return c }(),
		"чужой iss":     func() map[string]any { c := claims(); c["iss"] = "https://evil.example"; return c }(),
		"просрочен":     func() map[string]any { c := claims(); c["exp"] = time.Now().Add(-time.Minute).Unix(); return c }(),
		"без exp":       func() map[string]any { c := claims(); delete(c, "exp"); return c }(),
		"sub не строка": func() map[string]any { c := claims(); c["sub"] = 12345; return c }(),
	}
	for name, c := range cases {
		if _, err := srv.verifyAppleIDToken(ctx, signAppleJWT(t, key, c)); err == nil {
			t.Errorf("%s: ожидали отказ, получили nil", name)
		}
	}

	// Подпись чужим ключом при совпадающем kid — отказ, не паника.
	foreign, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.verifyAppleIDToken(ctx, signAppleJWT(t, foreign, claims())); err == nil {
		t.Error("подпись чужим ключом принята")
	}

	// Мусор вместо JWT — отказ, не паника.
	for _, bad := range []string{"", "a.b", "a.b.c.d", "!!!.???.###"} {
		if _, err := srv.verifyAppleIDToken(ctx, bad); err == nil {
			t.Errorf("мусор %q принят", bad)
		}
	}
}
