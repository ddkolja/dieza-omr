package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"github.com/stripe/stripe-go/v78"
	"github.com/stripe/stripe-go/v78/checkout/session"
	"github.com/stripe/stripe-go/v78/webhook"
)

func (s *Server) handleBillingCheckout(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)

	// Проверяем есть ли уже активная подписка
	entitled, _ := s.db.Entitled(r.Context(), account.ID)
	if entitled {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	stripe.Key = os.Getenv("STRIPE_SECRET_KEY")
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
		log.Printf("stripe checkout: %v", err)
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
	webhookSecret := os.Getenv("STRIPE_WEBHOOK_SECRET")
	if webhookSecret == "" {
		http.Error(w, "webhook secret not configured", http.StatusInternalServerError)
		return
	}

	event, err := webhook.ConstructEvent(payload, sigHeader, webhookSecret)
	if err != nil {
		log.Printf("stripe webhook verify: %v", err)
		http.Error(w, "invalid signature", http.StatusBadRequest)
		return
	}

	ctx := r.Context()

	switch event.Type {
	case "checkout.session.completed":
		var sess stripe.CheckoutSession
		if err := json.Unmarshal(event.Data.Raw, &sess); err != nil {
			log.Printf("webhook parse: %v", err)
		} else {
			s.handleCheckoutCompleted(ctx, &sess)
		}
	case "customer.subscription.updated", "customer.subscription.deleted":
		var sub stripe.Subscription
		if err := json.Unmarshal(event.Data.Raw, &sub); err != nil {
			log.Printf("webhook parse sub: %v", err)
		} else {
			s.handleSubscriptionChanged(ctx, &sub)
		}
	case "invoice.payment_failed":
		var inv stripe.Invoice
		if err := json.Unmarshal(event.Data.Raw, &inv); err != nil {
			log.Printf("webhook parse inv: %v", err)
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

	// Сохраняем mapping account -> stripe subscription
	_, _ = s.db.Pool().Exec(ctx, `
		INSERT INTO stripe_subscription (account_id, stripe_subscription_id, status, current_period_end)
		VALUES ($1, $2, 'active', to_timestamp($3))
		ON CONFLICT (account_id) DO UPDATE SET
			stripe_subscription_id = EXCLUDED.stripe_subscription_id,
			status = EXCLUDED.status,
			current_period_end = EXCLUDED.current_period_end,
			updated_at = now()
	`, accountID, subID, sess.Subscription.CurrentPeriodEnd)
}

func (s *Server) handleSubscriptionChanged(ctx context.Context, sub *stripe.Subscription) {
	// Находим аккаунт по subscription ID
	var accountID int64
	err := s.db.Pool().QueryRow(ctx,
		`SELECT account_id FROM stripe_subscription WHERE stripe_subscription_id = $1`,
		sub.ID).Scan(&accountID)
	if err != nil {
		return
	}

	status := string(sub.Status)
	currentPeriodEnd := time.Unix(sub.CurrentPeriodEnd, 0)

	_, _ = s.db.Pool().Exec(ctx, `
		UPDATE stripe_subscription SET status = $2, current_period_end = $3, updated_at = now()
		WHERE account_id = $1
	`, accountID, status, currentPeriodEnd)

	// Если статус active — выдаём право
	if status == "active" || status == "trialing" {
		_, _ = s.db.Pool().Exec(ctx, `
			INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
			VALUES ($1, 'stripe', $2, now(), $3, 'Stripe subscription')
			ON CONFLICT (account_id, source, external_id) DO UPDATE SET
				valid_until = EXCLUDED.valid_until
		`, accountID, sub.ID, currentPeriodEnd)
	} else if status == "canceled" || status == "past_due" {
		// Убираем право
		_, _ = s.db.Pool().Exec(ctx, `
			DELETE FROM entitlement WHERE account_id = $1 AND source = 'stripe' AND external_id = $2
		`, accountID, sub.ID)
	}
}

func (s *Server) handlePaymentFailed(ctx context.Context, inv *stripe.Invoice) {
	// Находим подписку
	if inv.Subscription == nil || inv.Subscription.ID == "" {
		return
	}
	var accountID int64
	err := s.db.Pool().QueryRow(ctx,
		`SELECT account_id FROM stripe_subscription WHERE stripe_subscription_id = $1`,
		inv.Subscription.ID).Scan(&accountID)
	if err != nil {
		return
	}

	// Ставим past_due
	_, _ = s.db.Pool().Exec(ctx, `
		UPDATE stripe_subscription SET status = 'past_due', updated_at = now() WHERE account_id = $1
	`, accountID)
}

func (s *Server) handleAppStoreNotify(w http.ResponseWriter, r *http.Request) {
	// Apple App Store Server Notifications v2
	// https://developer.apple.com/documentation/appstoreservernotifications
	payload, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "read error", http.StatusBadRequest)
		return
	}

	var notification struct {
		SignedPayload string `json:"signedPayload"`
	}
	if err := json.Unmarshal(payload, &notification); err != nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}

	// В production нужно верифицировать signedPayload через JWS (как у Apple)
	// Для простоты парсим как есть (в dev)
	var decoded map[string]interface{}
	// signedPayload это JWS — 3 части через точку
	parts := strings.Split(notification.SignedPayload, ".")
	if len(parts) != 3 {
		log.Printf("appstore: invalid JWS format")
		w.WriteHeader(http.StatusOK) // всё равно 200 чтобы Apple не ретраил
		return
	}
	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		log.Printf("appstore: decode error: %v", err)
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := json.Unmarshal(claimsBytes, &decoded); err != nil {
		log.Printf("appstore: parse error: %v", err)
		w.WriteHeader(http.StatusOK)
		return
	}

	// Обрабатываем notificationType
	notifType, _ := decoded["notificationType"].(string)
	_ = decoded["subtype"] // subtype not used yet
	data, _ := decoded["data"].(map[string]interface{})

	// Извлекаем transactionInfo
	txInfo, _ := data["signedTransactionInfo"].(string)
	if txInfo == "" {
		w.WriteHeader(http.StatusOK)
		return
	}

	// Парсим transaction info
	txParts := strings.Split(txInfo, ".")
	if len(txParts) != 3 {
		w.WriteHeader(http.StatusOK)
		return
	}
	txClaimsBytes, _ := base64.RawURLEncoding.DecodeString(txParts[1])
	var txInfoDecoded map[string]interface{}
	json.Unmarshal(txClaimsBytes, &txInfoDecoded)

	originalTransactionID, _ := txInfoDecoded["originalTransactionId"].(string)
	productID, _ := txInfoDecoded["productId"].(string)
	expiresDateMs, _ := txInfoDecoded["expiresDate"].(float64)
	_ = decoded["environment"] // environment: "Sandbox" или "Production"

	if originalTransactionID == "" || productID == "" {
		w.WriteHeader(http.StatusOK)
		return
	}

	// Обрабатываем только наш продукт
	if !strings.HasPrefix(productID, "com.dieza.scoreomr") {
		w.WriteHeader(http.StatusOK)
		return
	}

	ctx := r.Context()

	switch notifType {
	case "SUBSCRIBED", "RENEWAL", "DID_CHANGE_RENEWAL_PREF":
		// Активная подписка
		if expiresDateMs > 0 {
			expiresAt := time.UnixMilli(int64(expiresDateMs))
			_, _ = s.db.Pool().Exec(ctx, `
				INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
				SELECT a.id, 'appstore', $1, now(), $2, 'App Store subscription'
				FROM account a
				JOIN appstore_receipt ar ON ar.account_id = a.id
				WHERE ar.original_transaction_id = $1
				ON CONFLICT (account_id, source, external_id) DO UPDATE SET
					valid_until = EXCLUDED.valid_until
			`, originalTransactionID, expiresAt)
		}
	case "DID_CHANGE_RENEWAL_STATUS", "EXPIRED", "CANCEL", "GRACE_PERIOD_EXPIRED":
		// Подписка отменена/истекла
		_, _ = s.db.Pool().Exec(ctx, `
			DELETE FROM entitlement WHERE source = 'appstore' AND external_id = $1
		`, originalTransactionID)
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
		reqBody, _ := json.Marshal(verifyReq{ReceiptData: receiptData, Password: os.Getenv("APPSTORE_SHARED_SECRET")})
		resp, err := client.Post(url, "application/json", strings.NewReader(string(reqBody)))
		if err != nil {
			continue
		}
		var vResp verifyResp
		json.NewDecoder(resp.Body).Decode(&vResp)
		resp.Body.Close()

		if vResp.Status != 0 {
			continue
		}

		// Находим последнюю транзакцию подписки
		var latestExpires int64
		var originalTxID string
		for _, tx := range vResp.LatestReceiptInfo {
			if pid, _ := tx["product_id"].(string); strings.HasPrefix(pid, "com.dieza.scoreomr") {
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
			var accountID int64
			err := s.db.Pool().QueryRow(ctx, `
				SELECT account_id FROM appstore_receipt WHERE original_transaction_id = $1
			`, originalTxID).Scan(&accountID)

			if err != nil {
				// Не нашли — возможно пользователь входит впервые с этим чеком
				// Нужно привязать к текущему аккаунту (из контекста)
				return nil, fmt.Errorf("receipt not linked to account")
			}

			// Обновляем право
			_, _ = s.db.Pool().Exec(ctx, `
				INSERT INTO entitlement (account_id, source, external_id, valid_from, valid_until, note)
				VALUES ($1, 'appstore', $2, now(), $3, 'App Store receipt')
				ON CONFLICT (account_id, source, external_id) DO UPDATE SET
					valid_until = EXCLUDED.valid_until
			`, accountID, originalTxID, expiresAt)

			return s.db.GetAccountByID(ctx, accountID)
		}
	}

	return nil, fmt.Errorf("no valid subscription found")
}
