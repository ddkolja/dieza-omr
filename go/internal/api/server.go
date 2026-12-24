// Package api реализует HTTP API для Dieza OMR.
package api

import (
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"dieza-omr/internal/auth"
	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/service"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
)

type Server struct {
	cfg             *config.Config
	svc             *service.Service
	accountSvc      accountLookup         // опциональная подмена в unit-тестах без БД
	identitySvc     identityAccountLookup // опциональная подмена в unit-тестах без БД
	appStoreRootCAs *x509.CertPool        // опциональная подмена корневого CA Apple в тестах JWS
	router          *chi.Mux
	oidc            *auth.Client // nil в режиме legacy
	userInfoSeen    userInfoSeen // ограниченный кэш sub, для которых /userinfo уже запрашивался по Bearer
	// oidcLegacy проверяет только Bearer-токены прежнего SSO на время миграции; nil, если не задан OMR_SSO_LEGACY_ISSUER.
	oidcLegacy *auth.Client

	// Кэш ключей Apple: разобранные ключи, время загрузки и мьютекс (одновременные
	// входы не должны гонять map — иначе fatal error: concurrent map read and map write).
	appleKeys        []appleKey
	appleKeysFetched time.Time
	appleJWKSMu      sync.Mutex

	previewMu      sync.Mutex
	previewFlights map[string]*previewFlight

	// ocrSem ограничивает число одновременно идущих OCR шапки (максимум 2).
	ocrSem chan struct{}

	maxUploadBytes int64
	uploadSvc      uploadService
}

type previewFlight struct {
	done chan struct{}
	err  error
}

func New(cfg *config.Config, database *db.DB) *Server {
	s := &Server{
		cfg:        cfg,
		svc:        service.New(database),
		router:     chi.NewRouter(),
		oidc:       newOIDCClient(cfg),
		oidcLegacy: newLegacyOIDCClient(cfg),
		ocrSem:     make(chan struct{}, 2),
	}
	s.setupRoutes()
	return s
}

func (s *Server) setupRoutes() {
	// Middleware
	s.router.Use(middleware.RequestID)
	s.router.Use(middleware.RealIP)
	s.router.Use(requestLogger)
	s.router.Use(middleware.Recoverer)
	s.router.Use(cors.Handler(cors.Options{
		AllowedOrigins:   s.allowedCORSOrigins(),
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Dieza-AppStore"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Routes
	s.router.Get("/health", s.handleHealth)
	s.router.Get("/", s.handleIndex)
	s.router.Handle("/static/*", noCache(http.StripPrefix("/static/", http.FileServer(http.Dir(s.staticDir())))))

	// Auth routes
	s.router.Get("/auth/login", s.handleAuthLogin)
	s.router.Get("/auth/callback", s.handleAuthCallback)
	s.router.Get("/auth/app", s.handleAuthApp)
	s.router.Get("/auth/telegram", s.handleAuthTelegram)
	s.router.Get("/auth/apple", s.handleAuthAppleLogin)
	s.router.Post("/auth/apple", s.handleAuthApple)
	s.router.Post("/api/auth/apple", s.handleAPIAuthApple)
	s.router.Get("/auth/logout", s.handleAuthLogout)

	// Страницы без входа
	s.router.Get("/privacy", s.handlePrivacy)
	s.router.Get("/support", s.handleSupport)
	s.router.Post("/api/support", s.handleSupportPost)

	// Admin
	s.router.Get("/admin/access", s.withAuthPage(s.handleAdminAccess))
	s.router.Post("/admin/access/grant", s.withAuthPage(s.handleAdminGrant))
	s.router.Post("/admin/access/promo", s.withAuthPage(s.handleAdminPromo))
	s.router.Post("/admin/access/promo-toggle", s.withAuthPage(s.handleAdminPromoToggle))

	// Подписка и доступ
	s.router.Get("/api/me", s.withAuth(s.handleAPIMe))
	s.router.Delete("/api/me", s.withAuth(s.handleDeleteMe))
	s.router.Get("/subscribe", s.withAuthPage(s.handleSubscribe))
	s.router.Get("/promo", s.withAuthPage(s.handlePromo))
	s.router.Post("/promo", s.withAuthPage(s.handlePromoPost))

	// Billing
	s.router.Post("/billing/checkout", s.withAuth(s.handleBillingCheckout))
	s.router.Post("/api/stripe/webhook", s.handleStripeWebhook)
	s.router.Post("/api/appstore/notify", s.handleAppStoreNotify)

	// === UI-совместимые маршруты (ui.js) ===
	s.router.Get("/api/jobs", s.withAuth(s.handleListJobs))
	s.router.Get("/api/engines", s.withAuth(s.handleEngines))
	s.router.Post("/api/jobs", s.withAuth(s.handleUploadScore))
	s.router.Get("/api/jobs/{id}", s.withAuth(s.handleGetRun))
	s.router.Post("/api/jobs/{id}/start", s.withAuth(s.handleRecognize))
	s.router.Post("/api/jobs/{id}/resume", s.withAuth(s.handleResume))
	s.router.Post("/api/jobs/{id}/cancel", s.withAuth(s.handleCancel))
	s.router.Post("/api/jobs/{id}/passport", s.withAuth(s.handlePassportSave))
	s.router.Post("/api/jobs/{id}/save", s.withAuth(s.handleSaveResult))
	s.router.Delete("/api/jobs/{id}", s.withAuth(s.handleDeleteScore))
	s.router.Delete("/api/jobs/{id}/saved", s.withAuth(s.handleDeleteSaved))
	s.router.Delete("/api/jobs/{id}/result", s.withAuth(s.handleDeleteResult))
	s.router.Get("/api/jobs/{id}/preview/{page}", s.withAuth(s.handlePreview))
	s.router.Get("/api/jobs/{id}/review/{index}", s.withAuth(s.handleReviewInfo))
	s.router.Get("/api/jobs/{id}/review/{key}/{page}.svg", s.withAuth(s.handleReviewSVG))
	s.router.Get("/api/jobs/{id}/download/{index}", s.withAuth(s.handleDownload))
	s.router.Get("/api/jobs/{id}/files/{fileId}", s.withAuth(s.handleFileDownload))
	s.router.Get("/api/jobs/{id}/nometer/{format}", s.withAuth(s.handleNoMeterDownload))
	s.router.Get("/api/jobs/{id}/edits", s.withAuth(s.handleListEdits))
	s.router.Get("/api/jobs/{id}/score", s.withAuth(s.handleReadScore))
	s.router.Post("/api/jobs/{id}/edits", s.withAuth(s.handleSaveEdit))
	s.router.Get("/api/jobs/{id}/edits/{editId}/download/{format}", s.withAuth(s.handleEditDownload))
	s.router.Get("/api/jobs/{id}/edits/{editId}/review", s.withAuth(s.handleEditReview))
	s.router.Get("/api/jobs/{id}/saved", s.withAuth(s.handleSaved))
	s.router.Get("/api/jobs/{id}/saved/download/{format}", s.withAuth(s.handleSavedDownload))
	s.router.Get("/api/jobs/{id}/saved/review", s.withAuth(s.handleSavedReview))

	// New API routes
	s.router.Get("/api/v1/me", s.withAuth(s.handleMe))
	s.router.Get("/api/v1/scores", s.withAuth(s.handleListScores))
	s.router.Post("/api/v1/scores", s.withAuth(s.handleUploadScore))
	s.router.Get("/api/v1/scores/{id}", s.withAuth(s.handleGetScore))
	s.router.Post("/api/v1/scores/{id}/recognize", s.withAuth(s.handleRecognize))
	s.router.Get("/api/v1/runs/{id}", s.withAuth(s.handleGetRun))
	s.router.Get("/api/v1/runs/{id}/exports/{exportId}", s.withAuth(s.handleDownloadExport))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

// handleHealth проверяет работоспособность API и базы данных.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if err := s.svc.Ping(ctx); err != nil {
		http.Error(w, "database unhealthy", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"service": "dieza-omr",
		"version": "0.1.0",
	})
}

// handleIndex - главная страница.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "Cookie")
	acc, err := s.accountFromRequest(r)
	if err != nil {
		if isUnauthenticatedErr(err) {
			if !errors.Is(err, http.ErrNoCookie) {
				slog.WarnContext(r.Context(), "index unauthenticated",
					slog.String("request_id", middleware.GetReqID(r.Context())),
					slog.String("path", requestPath(r)),
					slog.String("err", err.Error()),
				)
			}
			s.oidcLoginOrPage(w, r)
			return
		}
		slog.ErrorContext(r.Context(), "index auth failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	if acc == nil {
		s.oidcLoginOrPage(w, r)
		return
	}
	http.ServeFile(w, r, s.staticDir()+"/index.html")
}

// oidcLoginOrPage: в режиме единого входа (auth.dieza.net) своей страницы
// логина у OMR нет — сразу начинаем OIDC-флоу (редирект на issuer). Страница
// входа остаётся только для legacy-режима.
func (s *Server) oidcLoginOrPage(w http.ResponseWriter, r *http.Request) {
	if s.oidc != nil {
		s.handleOIDCLogin(w, r)
		return
	}
	s.renderLogin(w, r)
}

// getAccountFromRequest извлекает account ID из запроса.
func (s *Server) getAccountFromRequest(r *http.Request) (int64, error) {
	cookie, err := r.Cookie(CookieName)
	if err == nil && cookie.Value != "" {
		accID, err := s.fromCookie(cookie.Value)
		if err == nil {
			return accID, nil
		}
	}

	sidCookie, err := r.Cookie("sid")
	if err == nil && sidCookie.Value != "" {
		uid := s.diezaSID(sidCookie.Value)
		if uid > 0 {
			return uid, nil
		}
	}

	return 0, fmt.Errorf("not authenticated")
}

// handleMe возвращает информацию о текущем пользователе.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"id":           account.ID,
		"display_name": account.DisplayName,
		"is_admin":     account.IsAdmin,
	})
}

// handleListScores возвращает список партитур пользователя.
func (s *Server) handleListScores(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()

	scores, err := s.svc.ListScores(ctx, account.ID, 100, 0)
	if err != nil {
		s.respondInternalError(w, r, "internal error", "list scores failed", err, slog.Int64("account_id", account.ID))
		return
	}

	if scores == nil {
		scores = []*db.Score{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"scores": scores,
	})
}

// handleGetScore возвращает информацию о партитуре.
func (s *Server) handleGetScore(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	ctx := r.Context()
	idParam := chi.URLParam(r, "id")

	job, err := s.jobResponse(ctx, account, idParam)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(job)
}

// noCache заставляет браузер перепроверять статику при каждом открытии (по Last-Modified): без этого Safari
// держал старые ui.css/ui.js, и исправления интерфейса не доходили до пользователей.
func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) logError(r *http.Request, msg string, err error, attrs ...any) {
	base := []any{
		slog.String("request_id", middleware.GetReqID(r.Context())),
		slog.String("path", requestPath(r)),
		slog.String("err", err.Error()),
	}
	slog.ErrorContext(r.Context(), msg, append(base, attrs...)...)
}

func (s *Server) respondInternalError(w http.ResponseWriter, r *http.Request, clientMsg, logMsg string, err error, attrs ...any) {
	s.logError(r, logMsg, err, attrs...)
	http.Error(w, clientMsg, http.StatusInternalServerError)
}

func (s *Server) writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	if status != 0 && status != http.StatusOK {
		w.WriteHeader(status)
	}
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.WarnContext(r.Context(), "encode json response failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.String("path", requestPath(r)),
			slog.String("err", err.Error()),
		)
	}
}
