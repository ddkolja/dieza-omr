package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"github.com/go-chi/chi/v5"
)

type testApplePKI struct {
	rootPool *x509.CertPool
	x5c      []string
	leafKey  *ecdsa.PrivateKey
}

func newTestApplePKI(t *testing.T) *testApplePKI {
	t.Helper()
	now := time.Now()

	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Apple Root CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}

	interKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	interTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "Test Apple Intermediate CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	interCert, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatal(err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "Test Apple Leaf"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, interCert, &leafKey.PublicKey, interKey)
	if err != nil {
		t.Fatal(err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(rootCert)

	return &testApplePKI{
		rootPool: pool,
		x5c: []string{
			base64.StdEncoding.EncodeToString(leafDER),
			base64.StdEncoding.EncodeToString(interDER),
			base64.StdEncoding.EncodeToString(rootDER),
		},
		leafKey: leafKey,
	}
}

func (p *testApplePKI) signJWS(t *testing.T, alg string, x5c []string, key *ecdsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	hdrJSON, _ := json.Marshal(map[string]any{"alg": alg, "x5c": x5c})
	payJSON, _ := json.Marshal(claims)
	h := base64.RawURLEncoding.EncodeToString(hdrJSON)
	pay := base64.RawURLEncoding.EncodeToString(payJSON)
	digest := sha256.Sum256([]byte(h + "." + pay))

	sig := make([]byte, 64)
	if key != nil {
		r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		rBytes := r.Bytes()
		sBytes := s.Bytes()
		copy(sig[32-len(rBytes):32], rBytes)
		copy(sig[64-len(sBytes):64], sBytes)
	}
	return h + "." + pay + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestAppStoreNotifyJWSVerification(t *testing.T) {
	pki := newTestApplePKI(t)
	roguePKI := newTestApplePKI(t)

	srv := &Server{
		cfg:             &config.Config{AppleBundleID: "net.dieza.scoreomr"},
		appStoreRootCAs: pki.rootPool,
		router:          chi.NewRouter(),
	}
	srv.setupRoutes()

	validTx := pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
		"originalTransactionId": "tx-100",
		"productId":             "net.dieza.scoreomr.monthly",
		"expiresDate":           float64(time.Now().Add(time.Hour).UnixMilli()),
	})
	// Use productId that doesn't trigger DB nil in notify (or notificationType unknown) so we verify JWS verification path cleanly without DB.
	validOuter := pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
		"notificationType": "TEST",
		"data": map[string]any{
			"bundleId":              "net.dieza.scoreomr",
			"signedTransactionInfo": validTx,
		},
	})

	postNotify := func(signedPayload string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]string{"signedPayload": signedPayload})
		req := httptest.NewRequest(http.MethodPost, "/api/appstore/notify", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	if rec := postNotify(validOuter); rec.Code != http.StatusOK {
		t.Fatalf("valid signed notification = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// Неподписанный/поддельный/недоверенный JWS отклоняется 4xx.
	parts := strings.Split(validOuter, ".")
	tamperedPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"notificationType":"SUBSCRIBED","data":{"signedTransactionInfo":"a.b.c"}}`))
	forgedOuter := parts[0] + "." + tamperedPayload + "." + parts[2]

	unsignedOuter := pki.signJWS(t, "none", pki.x5c, nil, map[string]any{"notificationType": "SUBSCRIBED"})
	untrustedOuter := roguePKI.signJWS(t, "ES256", roguePKI.x5c, roguePKI.leafKey, map[string]any{
		"notificationType": "TEST",
		"data":             map[string]any{"signedTransactionInfo": validTx},
	})
	outerWithForgedTx := pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
		"notificationType": "TEST",
		"data": map[string]any{
			"bundleId":              "net.dieza.scoreomr",
			"signedTransactionInfo": "forged.tx.jws",
		},
	})

	cases := map[string]string{
		"empty":                  "",
		"malformed":              "not-a-jws",
		"alg none":               unsignedOuter,
		"tampered payload":       forgedOuter,
		"untrusted root ca":      untrustedOuter,
		"forged inner tx JWS":    outerWithForgedTx,
		"missing x5c":            pki.signJWS(t, "ES256", nil, pki.leafKey, map[string]any{"notificationType": "TEST"}),
		"wrong key for x5c leaf": pki.signJWS(t, "ES256", pki.x5c, roguePKI.leafKey, map[string]any{"notificationType": "TEST"}),
	}
	for name, sp := range cases {
		rec := postNotify(sp)
		if rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("%s: status = %d, want 4xx (%s)", name, rec.Code, rec.Body.String())
		}
	}
}

func TestXDiezaAppStoreHeader(t *testing.T) {
	pki := newTestApplePKI(t)
	roguePKI := newTestApplePKI(t)

	srv := &Server{
		cfg:             &config.Config{AppleBundleID: "net.dieza.scoreomr"},
		appStoreRootCAs: pki.rootPool,
	}
	ctx := context.Background()
	const accountID int64 = 15

	validJWS := pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
		"originalTransactionId": "tx-app-1",
		"productId":             "net.dieza.scoreomr.monthly",
		"expiresDate":           float64(time.Now().Add(time.Hour).UnixMilli()),
		"appAccountToken":       formatAccountUUID(accountID),
	})
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("X-Dieza-AppStore", validJWS)
	if !srv.syncAppStoreHeader(ctx, accountID, req) {
		t.Fatal("expected valid X-Dieza-AppStore JWS to pass")
	}

	// Чужой appAccountToken -> отказ
	wrongTokenJWS := pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
		"originalTransactionId": "tx-app-1",
		"productId":             "net.dieza.scoreomr.monthly",
		"expiresDate":           float64(time.Now().Add(time.Hour).UnixMilli()),
		"appAccountToken":       formatAccountUUID(999),
	})
	req2 := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req2.Header.Set("X-Dieza-AppStore", wrongTokenJWS)
	if srv.syncAppStoreHeader(ctx, accountID, req2) {
		t.Fatal("expected mismatched appAccountToken to be rejected")
	}

	// Истекшая / отозванная / недоверенная JWS -> отказ
	for name, badJWS := range map[string]string{
		"expired": pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
			"productId": "net.dieza.scoreomr.monthly", "expiresDate": float64(time.Now().Add(-time.Minute).UnixMilli()),
		}),
		"revoked": pki.signJWS(t, "ES256", pki.x5c, pki.leafKey, map[string]any{
			"productId": "net.dieza.scoreomr.monthly", "expiresDate": float64(time.Now().Add(time.Hour).UnixMilli()), "revocationDate": float64(time.Now().UnixMilli()),
		}),
		"untrusted": roguePKI.signJWS(t, "ES256", roguePKI.x5c, roguePKI.leafKey, map[string]any{
			"productId": "net.dieza.scoreomr.monthly", "expiresDate": float64(time.Now().Add(time.Hour).UnixMilli()),
		}),
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		r.Header.Set("X-Dieza-AppStore", badJWS)
		if srv.syncAppStoreHeader(ctx, accountID, r) {
			t.Errorf("%s: expected rejection", name)
		}
	}

	// Проверим также writeAPIMeWithHeader с X-Dieza-AppStore -> entitled:true
	r := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	r.Header.Set("X-Dieza-AppStore", validJWS)
	r = r.WithContext(context.WithValue(r.Context(), ctxKeyAccount, &db.Account{ID: accountID}))
	rec := httptest.NewRecorder()
	srv.writeAPIMeWithHeader(rec, r, stubAccountMeReader{entitled: false, providers: []string{"apple"}}, srv.syncAppStoreHeader(ctx, accountID, r))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entitled":true`) {
		t.Fatalf("expected entitled:true with X-Dieza-AppStore, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestStripeWebhookUsesConfigSecret(t *testing.T) {
	t.Setenv("STRIPE_WEBHOOK_SECRET", "whsec_from_env_should_be_ignored")
	srv := &Server{cfg: &config.Config{}}

	req := httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	srv.handleStripeWebhook(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 when cfg.StripeWebhookSecret is empty, got %d", rec.Code)
	}

	srv.cfg.StripeWebhookSecret = "whsec_from_cfg"
	req = httptest.NewRequest(http.MethodPost, "/api/stripe/webhook", strings.NewReader(`{}`))
	req.Header.Set("Stripe-Signature", "t=1,v1=bad")
	rec = httptest.NewRecorder()
	srv.handleStripeWebhook(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid Stripe signature, got %d", rec.Code)
	}
}
