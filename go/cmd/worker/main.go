// Command worker запускает обработчик задач распознавания для Dieza OMR.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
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
		log.Fatalf("load config: %v", err)
	}

	// Подключение к БД
	database, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect to database: %v", err)
	}
	defer database.Close()

	log.Printf("worker connected to database, polling for tasks...")

	// Контекст с отменой
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Обработка сигнала остановки
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Создание и запуск worker
	workerID := defaultWorkerID()
	w := worker.New(database, workerID, cfg.StoragePath)

	go w.Run(ctx)

	// Ожидание сигнала
	<-quit
	log.Println("shutting down worker...")
	cancel()

	log.Println("worker stopped")
}
