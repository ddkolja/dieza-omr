// Command worker запускает обработчик задач распознавания для Dieza OMR.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/ml"
	"dieza-omr/internal/worker"
)

func formatWorkerID(hostname string, pid int) string {
	host := strings.TrimSpace(hostname)
	if host == "" {
		host = "unknown"
	}
	return fmt.Sprintf("%s-%d", host, pid)
}

func buildWorkerID() string {
	host, _ := os.Hostname() // при ошибке os.Hostname возвращает пустую строку; fallback в formatWorkerID
	return formatWorkerID(host, os.Getpid())
}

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

	workerID := buildWorkerID()
	slog.Info("worker connected to database, polling for tasks", "worker_id", workerID)

	// Контекст с отменой
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Обработка сигнала остановки
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Создание и запуск worker
	w := worker.New(database, workerID, cfg.StoragePath)
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.Run(ctx)
	}()

	// Ожидание сигнала и graceful shutdown
	<-quit
	slog.Info("shutting down worker", "worker_id", workerID)
	cancel()
	<-done

	if err := ml.Close(); err != nil {
		slog.Warn("close onnx runtime", "worker_id", workerID, "err", err)
	}
	slog.Info("worker stopped", "worker_id", workerID)
}
