// Command worker запускает обработчик задач распознавания для Dieza OMR.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/ml"
	"dieza-omr/internal/worker"
)

// defaultWorkerID различает экземпляры worker: "<hostname>-<pid>", а без hostname — "worker-<pid>".
func defaultWorkerID() string {
	pid := os.Getpid()
	host, err := os.Hostname()
	if err != nil || host == "" {
		return fmt.Sprintf("worker-%d", pid)
	}
	return fmt.Sprintf("%s-%d", host, pid)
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

	workerID := defaultWorkerID()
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
