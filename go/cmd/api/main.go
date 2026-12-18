// Command api запускает HTTP API для Dieza OMR.
package main

import (
	"context"
	"log"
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
)

func main() {
	// Загрузка конфигурации
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	// Подключение к БД
	database, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer database.Close()

	dbHost, dbName := safeDatabaseTarget(cfg.DatabaseURL)
	slog.Info("connected to database", "host", dbHost, "db", dbName)

	// Временное открытие распознавания всем аккаунтам; закрыть — убрать переменную и перезапустить api.
	if os.Getenv("OMR_OPEN_ACCESS") == "1" {
		database.SetOpenAccess(true)
		log.Printf("WARNING: OMR_OPEN_ACCESS=1 — recognition is open to every account")
	}

	// Создание API сервера
	server := api.New(cfg, database)

	// HTTP сервер
	httpServer := newHTTPServer(":"+cfg.Port, server)

	// Запуск в горутине
	go func() {
		log.Printf("api server listening on :%s", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	// Ожидание сигнала остановки
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("shutting down...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Fatalf("shutdown: %v", err)
	}

	log.Println("server stopped")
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
