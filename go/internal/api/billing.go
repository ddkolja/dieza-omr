package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/checkout/session"
	"github.com/stripe/stripe-go/v78/webhook"
)

// Apple Root CA - G3 (SHA-256: 63343ABFB89A6A03EBB57E9B3F5FA7BE7C4F5C756F3017B3A8C488C3653E9179).
const appleRootCAG3PEM = `-----BEGIN CERTIFICATE-----
MIICQzCCAcmgAwIBAgIILcX8iNLFS5UwCgYIKoZIzj0EAwMwZzEbMBkGA1UEAwwS
QXBwbGUgUm9vdCBDQSAtIEczMSYwJAYDVQQLDB1BcHBsZSBDZXJ0aWZpY2F0aW9u
IEF1dGhvcml0eTETMBEGA1UECgwKQXBwbGUgSW5jLjELMAkGA1UEBhMCVVMwHhcN
MTQwNDMwMTgxOTA2WhcNMzkwNDMwMTgxOTA2WjBnMRswGQYDVQQDDBJBcHBsZSBS
b290IENBIC0gRzMxJjAkBgNVBAsMHUFwcGxlIENlcnRpZmljYXRpb24gQXV0aG9y
aXR5MRMwEQYDVQQKDApBcHBsZSBJbmMuMQswCQYDVQQGEwJVUzB2MBAGByqGSM49
AgEGBSuBBAAiA2IABJjpLz1AcqTtkyJygRMc3RCV8cWjTnHcFBbZDuWmBSp3ZHtf
TjjTuxxEtX/1H7YyYl3J6YRbTzBPEVoA/VhYDKX1DyxNB0cTddqXl5dvMVztK517
IDvYuVTZXpmkOlEKMaNCMEAwHQYDVR0OBBYEFLuw3qFYM4iapIqZ3r6966/ayySr
MA8GA1UdEwEB/wQFMAMBAf8wDgYDVR0PAQH/BAQDAgEGMAoGCCqGSM49BAMDA2gA
MGUCMQCD6cHEFl4aXTQY2e3v9GwOAEZLuN+yRhHFD/3meoyhpmvOwgPUnPWTxnS4
at+qIxUCMG1mihDK1A3UT82NQz60imOlM27jbdoXt2QfyFMm+YhidDkLF1vLUagM
6BgD56KyKA==
-----END CERTIFICATE-----`

var (
	appleRootOnce sync.Once
	appleRootPool *x509.CertPool
)

func defaultAppleRootCAs() *x509.CertPool {
	appleRootOnce.Do(func() {
		pool := x509.NewCertPool()
		if block, _ := pem.Decode([]byte(appleRootCAG3PEM)); block != nil {
			if cert, err := x509.ParseCertificate(block.Bytes); err == nil {
				pool.AddCert(cert)
			}
		}
		appleRootPool = pool
	})
	return appleRootPool
}

func (s *Server) appStoreRoots() *x509.CertPool {
	if s != nil && s.appStoreRootCAs != nil {
		return s.appStoreRootCAs
	}
	return defaultAppleRootCAs()
}

func (s *Server) handleBillingCheckout(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)

	// Проверяем есть ли уже активная подписка
	entitled, _ := s.svc.Entitled(r.Context(), account.ID)
	if entitled {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	stripe.Key = s.stripeSecretKey()
	if stripe.Key == "" {
		http.Error(w, "Stripe not configured", http.StatusInternalServerError)
		return
	}

	// Создаём Checkout Session
	params := &stripe.CheckoutSessionParams{
		PaymentMethodTypes: stripe.StringSlice([]string{"card"}),
		Mode:               stripe.String(string(stripe.CheckoutSessionModeSubscription)),
		SuccessURL:         stripe.String(s.cfg.DiezaURL + "/subscribe?paid=1"),
		CancelURL:          stripe.String(s.cfg.DiezaURL + "/subscribe"),
		CustomerEmail:      stripe.String(""),
		Metadata: map[string]string{
			"account_id": fmt.Sprintf("%d", account.ID),
		},
		LineItems: []*stripe.CheckoutSessionLineItemParams{
			{
				PriceData: &stripe.CheckoutSessionLineItemPriceDataParams{
					Currency: stripe.String("eur"),
					ProductData: &stripe.CheckoutSessionLineItemPriceDataProductDataParams{
						Name: stripe.String("Dieza ScoreOMR — распознавание нот"),
					},
					UnitAmount: stripe.Int64(500), // 5.00 EUR в центах
					Recurring:  &stripe.CheckoutSessionLineItemPriceDataRecurringParams{Interval: stripe.String("month")},
				},
				Quantity: stripe.Int64(1),
			},
		},
	}

	sess, err := session.New(params)
	if err != nil {
		slog.ErrorContext(r.Context(), "stripe checkout failed", "err", err)
		http.Error(w, "failed to create checkout", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, sess.URL, http.StatusSeeOther)
}

func (s *Server) handleStripeWebhook(w http.ResponseWriter, r *http.Request) {
	const MaxBodyBytes = int64(65536)
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}

	sigHeader := r.Header.Get("Stripe-Signature")
	webhookSecret := s.stripeWebhookSecret()
	if webhookSecret == "" {
		http.Error(w, "webhook secret not configured", http.StatusInternalServerError)
		return
	}

	event, err := webhook.ConstructEvent(payload, sigHeader, webhookSecret)
	if err != nil {
		slog.WarnContext(r.Context(), "stripe webhook verify failed", "err", err)
		http.Error(w, "invalid signature", http.StatusBadRequest)
		return
	}

	ctx := r.Context()

	switch event.Type {
	case "checkout.session.completed":
		var sess stripe.CheckoutSession
		if err := json.Unmarshal(event.Data.Raw, &sess); err != nil {
			slog.WarnContext(ctx, "stripe webhook parse checkout failed", "err", err)
		} else {
			s.handleCheckoutCompleted(ctx, &sess)
		}
	case "customer.subscription.updated", "customer.subscription.deleted":
		var sub stripe.Subscription
		if err := json.Unmarshal(event.Data.Raw, &sub); err != nil {
			slog.WarnContext(ctx, "stripe webhook parse subscription failed", "err", err)
		} else {
			s.handleSubscriptionChanged(ctx, &sub)
		}
	case "invoice.payment_failed":
		var inv stripe.Invoice
		if err := json.Unmarshal(event.Data.Raw, &inv); err != nil {
			slog.WarnContext(ctx, "stripe webhook parse invoice failed", "err", err)
		} else {
			s.handlePaymentFailed(ctx, &inv)
		}
	}

	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleCheckoutCompleted(ctx context.Context, sess *stripe.CheckoutSession) {
	accountIDStr := sess.Metadata["account_id"]
	if accountIDStr == "" {
		return
	}
	var accountID int64
	fmt.Sscanf(accountIDStr, "%d", &accountID)
	if accountID == 0 {
		return
	}

	// Активируем подписку на 7 дней trial + затем по вебхукам
	// Stripe вернёт subscription.id в sess.Subscription
	subID := sess.Subscription.ID
	if subID == "" {
		return
	}

	// Сохраняем mapping account -> stripe subscription.
	// Ошибки БД в обработчиках вебхуков логируются, ответ Stripe остаётся 200 (как раньше).
	if err := s.svc.UpsertStripeSubscription(ctx, accountID, subID, time.Unix(sess.Subscription.CurrentPeriodEnd, 0)); err != nil {
		slog.ErrorContext(ctx, "stripe checkout upsert failed", "account_id", accountID, "err", err)
	}
}

func (s *Server) handleSubscriptionChanged(ctx context.Context, sub *stripe.Subscription) {
	// Находим аккаунт по subscription ID
	accountID, err := s.svc.StripeSubscriptionAccount(ctx, sub.ID)
	if errors.Is(err, service.ErrNotFound) {
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "stripe subscription lookup failed", "sub_id", sub.ID, "err", err)
		return
	}

	status := string(sub.Status)
	currentPeriodEnd := time.Unix(sub.CurrentPeriodEnd, 0)

	if err := s.svc.UpdateStripeSubscription(ctx, accountID, status, currentPeriodEnd); err != nil {
		slog.ErrorContext(ctx, "stripe subscription update failed", "sub_id", sub.ID, "err", err)
	}

	// Если статус active — выдаём право
	if status == "active" || status == "trialing" {
		if err := s.svc.GrantEntitlement(ctx, accountID, "stripe", sub.ID, currentPeriodEnd, "Stripe subscription"); err != nil {
			slog.ErrorContext(ctx, "stripe grant entitlement failed", "sub_id", sub.ID, "err", err)
		}
	} else if status == "canceled" || status == "past_due" {
		// Убираем право
		if err := s.svc.RevokeStripeEntitlement(ctx, accountID, sub.ID); err != nil {
			slog.ErrorContext(ctx, "stripe revoke entitlement failed", "sub_id", sub.ID, "err", err)
		}
	}
}

func (s *Server) handlePaymentFailed(ctx context.Context, inv *stripe.Invoice) {
	// Находим подписку
	if inv.Subscription == nil || inv.Subscription.ID == "" {
		return
	}
	accountID, err := s.svc.StripeSubscriptionAccount(ctx, inv.Subscription.ID)
	if errors.Is(err, service.ErrNotFound) {
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "stripe invoice lookup failed", "sub_id", inv.Subscription.ID, "err", err)
		return
	}

	// Ставим past_due
	if err := s.svc.MarkStripePastDue(ctx, accountID); err != nil {
		slog.ErrorContext(ctx, "stripe mark past_due failed", "account_id", accountID, "err", err)
	}
}

func decodeBase64Cert(raw string) ([]byte, error) {
	cleaned := strings.Join(strings.Fields(raw), "")
	if b, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(cleaned)
}

// verifyAppStoreJWS проверяет подпись ES256 и цепочку сертификатов x5c против доверенного корневого CA Apple.
func (s *Server) verifyAppStoreJWS(jws string) (map[string]any, error) {
	parts := strings.Split(strings.TrimSpace(jws), ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, errors.New("invalid JWS format")
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("decode JWS header: %w", err)
	}
	var header struct {
		Alg string   `json:"alg"`
		X5C []string `json:"x5c"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, fmt.Errorf("parse JWS header: %w", err)
	}
	if header.Alg != "ES256" {
		return nil, fmt.Errorf("unsupported JWS alg %q", header.Alg)
	}
	if len(header.X5C) < 2 {
		return nil, errors.New("missing x5c certificate chain")
	}

	certs := make([]*x509.Certificate, 0, len(header.X5C))
	for i, raw := range header.X5C {
		der, err := decodeBase64Cert(raw)
		if err != nil {
			return nil, fmt.Errorf("decode x5c[%d]: %w", i, err)
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, fmt.Errorf("parse x5c[%d]: %w", i, err)
		}
		certs = append(certs, cert)
	}

	roots := s.appStoreRoots()
	if roots == nil {
		return nil, errors.New("apple root CA pool not configured")
	}
	intermediates := x509.NewCertPool()
	for _, c := range certs[1:] {
		intermediates.AddCert(c)
	}
	if _, err := certs[0].Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
		CurrentTime:   time.Now(),
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}); err != nil {
		return nil, fmt.Errorf("verify x5c chain: %w", err)
	}

	pubKey, ok := certs[0].PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return nil, errors.New("leaf certificate key is not ECDSA")
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, fmt.Errorf("decode JWS signature: %w", err)
	}
	if len(sigBytes) != 64 {
		return nil, fmt.Errorf("invalid ES256 signature length %d", len(sigBytes))
	}
	r := new(big.Int).SetBytes(sigBytes[:32])
	sv := new(big.Int).SetBytes(sigBytes[32:])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pubKey, digest[:], r, sv) {
		return nil, errors.New("JWS signature verification failed")
	}

	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("decode JWS payload: %w", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return nil, fmt.Errorf("parse JWS payload: %w", err)
	}
	return claims, nil
}

func (s *Server) isScoreOMRProduct(productID string) bool {
	if productID == "" {
		return false
	}
	bundle := s.appleBundleID()
	return (bundle != "" && strings.HasPrefix(productID, bundle)) ||
		strings.HasPrefix(productID, "net.dieza.scoreomr") ||
		strings.HasPrefix(productID, "com.dieza.scoreomr")
}

func formatAccountUUID(accountID int64) string {
	h := fmt.Sprintf("%032x", accountID)
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

// syncAppStoreHeader проверяет заголовок X-Dieza-AppStore (StoreKit 2 signed transaction JWS)
// и при валидной действующей подписке продлевает право аккаунта.
func (s *Server) syncAppStoreHeader(ctx context.Context, accountID int64, r *http.Request) bool {
	jws := strings.TrimSpace(r.Header.Get("X-Dieza-AppStore"))
	if jws == "" {
		return false
	}
	claims, err := s.verifyAppStoreJWS(jws)
	if err != nil {
		slog.WarnContext(ctx, "appstore header JWS verification failed",
			slog.String("request_id", middleware.GetReqID(ctx)),
			slog.Int64("account_id", accountID),
			slog.String("err", err.Error()),
		)
		return false
	}
	productID, _ := claims["productId"].(string)
	if !s.isScoreOMRProduct(productID) {
		return false
	}
	if revMs, ok := claims["revocationDate"].(float64); ok && revMs > 0 {
		return false
	}
	expMs, _ := claims["expiresDate"].(float64)
	if expMs <= 0 {
		return false
	}
	expiresAt := time.UnixMilli(int64(expMs))
	if !expiresAt.After(time.Now()) {
		return false
	}
	if tok, ok := claims["appAccountToken"].(string); ok && tok != "" {
		if !strings.EqualFold(tok, formatAccountUUID(accountID)) {
			slog.WarnContext(ctx, "appstore header appAccountToken mismatch",
				slog.String("request_id", middleware.GetReqID(ctx)),
				slog.Int64("account_id", accountID),
			)
			return false
		}
	}
	originalTxID, _ := claims["originalTransactionId"].(string)
	if s.svc != nil && originalTxID != "" {
		if err := s.svc.LinkAppStoreReceipt(ctx, accountID, originalTxID); err != nil {
			slog.WarnContext(ctx, "appstore header link receipt rejected",
				slog.String("request_id", middleware.GetReqID(ctx)),
				slog.Int64("account_id", accountID),
				slog.String("err", err.Error()),
			)
			return false
		}
		if err := s.svc.GrantEntitlement(ctx, accountID, "appstore", originalTxID, expiresAt, "App Store transaction"); err != nil {
			slog.ErrorContext(ctx, "appstore header grant entitlement failed",
				slog.String("request_id", middleware.GetReqID(ctx)),
				slog.Int64("account_id", accountID),
				slog.String("err", err.Error()),
			)
		}
	}
	return true
}

func (s *Server) handleAppStoreNotify(w http.ResponseWriter, r *http.Request) {
	// Apple App Store Server Notifications v2
	// https://developer.apple.com/documentation/appstoreservernotifications
	ctx := r.Context()
	reqID := middleware.GetReqID(ctx)

	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}

	var notification struct {
		SignedPayload string `json:"signedPayload"`
	}
	if err := json.Unmarshal(payload, &notification); err != nil || strings.TrimSpace(notification.SignedPayload) == "" {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}

	decoded, err := s.verifyAppStoreJWS(notification.SignedPayload)
	if err != nil {
		slog.WarnContext(ctx, "appstore notify JWS verification failed",
			slog.String("request_id", reqID),
			slog.String("err", err.Error()),
		)
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	// Обрабатываем notificationType
	notifType, _ := decoded["notificationType"].(string)
	_ = decoded["subtype"] // subtype not used yet
	data, _ := decoded["data"].(map[string]interface{})
	if bundleID, _ := data["bundleId"].(string); bundleID != "" && !s.isScoreOMRProduct(bundleID) {
		w.WriteHeader(http.StatusOK)
		return
	}

	// Извлекаем и верифицируем signedTransactionInfo JWS.
	txInfo, _ := data["signedTransactionInfo"].(string)
	if strings.TrimSpace(txInfo) == "" {
		http.Error(w, "missing signedTransactionInfo", http.StatusBadRequest)
		return
	}
	txInfoDecoded, err := s.verifyAppStoreJWS(txInfo)
	if err != nil {
		slog.WarnContext(ctx, "appstore notify transaction JWS verification failed",
			slog.String("request_id", reqID),
			slog.String("err", err.Error()),
		)
		http.Error(w, "invalid transaction signature", http.StatusUnauthorized)
		return
	}

	originalTransactionID, _ := txInfoDecoded["originalTransactionId"].(string)
	productID, _ := txInfoDecoded["productId"].(string)
	expiresDateMs, _ := txInfoDecoded["expiresDate"].(float64)
	_ = decoded["environment"] // environment: "Sandbox" или "Production"

	if originalTransactionID == "" || productID == "" {
		w.WriteHeader(http.StatusOK)
		return
	}

	// Обрабатываем только наш продукт
	if !s.isScoreOMRProduct(productID) {
		w.WriteHeader(http.StatusOK)
		return
	}

	switch notifType {
	case "SUBSCRIBED", "RENEWAL", "DID_CHANGE_RENEWAL_PREF", "DID_RENEW":
		// Активная подписка
		if expiresDateMs > 0 {
			expiresAt := time.UnixMilli(int64(expiresDateMs))
			if err := s.svc.GrantAppStoreEntitlementByReceipt(ctx, originalTransactionID, expiresAt); err != nil {
				slog.ErrorContext(ctx, "appstore notify grant failed", "type", notifType, "err", err)
			}
		}
	case "DID_CHANGE_RENEWAL_STATUS", "EXPIRED", "CANCEL", "REVOKE", "GRACE_PERIOD_EXPIRED":
		// Подписка отменена/истекла
		if err := s.svc.RevokeAppStoreEntitlement(ctx, originalTransactionID); err != nil {
			slog.ErrorContext(ctx, "appstore notify revoke failed", "type", notifType, "err", err)
		}
	}

	w.WriteHeader(http.StatusOK)
}

// verifyAppStoreReceipt верифицирует чек App Store (для /api/me и при входе из приложения)
func (s *Server) verifyAppStoreReceipt(ctx context.Context, receiptData string) (*db.Account, error) {
	// Отправляем чек на verifyReceipt Apple
	// В production: https://buy.itunes.apple.com/verifyReceipt
	// В sandbox: https://sandbox.itunes.apple.com/verifyReceipt
	type verifyReq struct {
		ReceiptData string `json:"receipt-data"`
		Password    string `json:"password,omitempty"` // shared secret
	}
	type verifyResp struct {
		Status            int                      `json:"status"`
		Receipt           map[string]interface{}   `json:"receipt"`
		LatestReceiptInfo []map[string]interface{} `json:"latest_receipt_info"`
	}

	client := &http.Client{Timeout: 15 * time.Second}
	for _, url := range []string{"https://buy.itunes.apple.com/verifyReceipt", "https://sandbox.itunes.apple.com/verifyReceipt"} {
		reqBody, _ := json.Marshal(verifyReq{ReceiptData: receiptData, Password: s.appStoreSharedSecret()})
		resp, err := client.Post(url, "application/json", strings.NewReader(string(reqBody)))
		if err != nil {
			continue
		}
		var vResp verifyResp
		_ = json.NewDecoder(resp.Body).Decode(&vResp) // decode failure leaves Status=0; checked against LatestReceiptInfo below
		resp.Body.Close()

		if vResp.Status != 0 {
			continue
		}

		// Находим последнюю транзакцию подписки
		var latestExpires int64
		var originalTxID string
		for _, tx := range vResp.LatestReceiptInfo {
			if pid, _ := tx["product_id"].(string); s.isScoreOMRProduct(pid) {
				if expMs, ok := tx["expires_date_ms"].(string); ok {
					var ms int64
					fmt.Sscanf(expMs, "%d", &ms)
					if ms > latestExpires {
						latestExpires = ms
					}
				}
				if oid, ok := tx["original_transaction_id"].(string); ok {
					originalTxID = oid
				}
			}
		}

		if latestExpires > 0 && originalTxID != "" {
			expiresAt := time.UnixMilli(latestExpires)
			// Находим аккаунт по original_transaction_id или создаём связь
			accountID, err := s.svc.AppStoreReceiptAccount(ctx, originalTxID)
			if errors.Is(err, service.ErrNotFound) {
				// Не нашли — возможно пользователь входит впервые с этим чеком
				// Нужно привязать к текущему аккаунту (из контекста)
				return nil, fmt.Errorf("receipt not linked to account")
			}
			if err != nil {
				return nil, fmt.Errorf("find receipt account: %w", err)
			}

			// Обновляем право
			if err := s.svc.GrantEntitlement(ctx, accountID, "appstore", originalTxID, expiresAt, "App Store receipt"); err != nil {
				slog.ErrorContext(ctx, "appstore receipt grant failed", "original_tx_id", originalTxID, "err", err)
			}

			return s.svc.AccountByID(ctx, accountID)
		}
	}

	return nil, fmt.Errorf("no valid subscription found")
}
