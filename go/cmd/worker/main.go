// Command worker запускает обработчик задач распознавания для Dieza OMR.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"dieza-omr/internal/config"
	"dieza-omr/internal/db"
	"dieza-omr/internal/worker"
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

	log.Printf("worker connected to database, polling for tasks...")

	// Контекст с отменой
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Обработка сигнала остановки
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Создание и запуск worker
	workerID := "worker-1"
	w := worker.New(database, workerID, cfg.StoragePath)

	go w.Run(ctx)

	// Ожидание сигнала
	<-quit
	log.Println("shutting down worker...")
	cancel()

	log.Println("worker stopped")
}
