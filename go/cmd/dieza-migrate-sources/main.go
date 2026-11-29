// Command dieza-migrate-sources домигрирует источники старого формата
// (<sha256> без расширения) в <sha256><ext> и обновляет score.source_path.
//
// Запуск: OMR_DATABASE_URL=... go run ./cmd/dieza-migrate-sources [-dry-run]
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"dieza-omr/internal/db"
	"dieza-omr/internal/filestore"
)

func main() {
	dry := flag.Bool("dry-run", false, "показать план без переименования файлов")
	flag.Parse()
	if err := run(*dry); err != nil {
		log.Fatal(err)
	}
}

func run(dry bool) error {
	dsn := os.Getenv("OMR_DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("OMR_DATABASE_URL не задан")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	d, err := db.Connect(dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer d.Close()

	paths, err := d.ListSourcePaths(ctx)
	if err != nil {
		return err
	}

	log.Printf("источников в БД: %d, хранилище: %s, dry-run: %v", len(paths), os.Getenv("OMR_STORAGE_PATH"), dry)
	migrated, unchanged, failed := filestore.Migrate(ctx, d, paths, dry, os.Stdout)
	log.Printf("итог: переименовано %d, без изменений %d, ошибок %d", migrated, unchanged, failed)
	if failed > 0 {
		return fmt.Errorf("%d файлов не мигрированы", failed)
	}
	return nil
}
