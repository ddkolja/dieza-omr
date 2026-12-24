// Command api запускает HTTP API для Dieza OMR.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"dieza-omr/internal/api"
	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/ml"
)

func main() {
	// Загрузка конфигурации
	cfg, err := config.Load()
	if err != nil {
		slog.Error("load config", "err", err)
		os.Exit(1)
	}

	// Подключение к БД
	database, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		slog.Error("connect to database", "err", err)
		os.Exit(1)
	}
	defer database.Close()

	dbHost, dbName := safeDatabaseTarget(cfg.DatabaseURL)
	slog.Info("connected to database", "host", dbHost, "db", dbName)

	// Временное открытие распознавания всем аккаунтам; закрыть — убрать переменную и перезапустить api.
	if cfg.OpenAccess {
		database.SetOpenAccess(true)
		slog.Warn("OMR_OPEN_ACCESS=true — recognition is open to every account")
	}

	// Создание API сервера
	server := api.New(cfg, database)

	// HTTP сервер
	httpServer := newHTTPServer(":"+cfg.Port, server)

	// Запуск в горутине
	go func() {
		slog.Info("api server listening", "port", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("listen failed", "err", err)
			os.Exit(1)
		}
	}()

	// Ожидание сигнала остановки
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	slog.Info("shutting down api server")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		slog.Error("shutdown failed", "err", err)
		os.Exit(1)
	}
	if err := ml.Close(); err != nil {
		slog.Warn("close onnx runtime", "err", err)
	}

	slog.Info("server stopped")
}

// newHTTPServer — параметры HTTP-сервера API. Заголовки читаются быстро,
// а тело/ответ живут дольше: загрузка до 100 МБ и verovio могут идти минуты.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Minute,
		WriteTimeout:      3 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}
}

// safeDatabaseTarget извлекает из DSN только безопасные для логов host и имя БД,
// не раскрывая учётные данные, query-параметры и не паникуя на коротких/невалидных строках.
func safeDatabaseTarget(dsn string) (host, dbName string) {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		return "", ""
	}
	return u.Host, strings.Trim(u.Path, "/")
}
