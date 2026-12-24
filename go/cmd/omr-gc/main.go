// Command omr-gc удаляет осиротевшие файлы в OMR_STORAGE_PATH (soft-deleted партитуры,
// старые временные загрузки и каталоги удалённых запусков).
//
// Запуск: OMR_DATABASE_URL=... [OMR_STORAGE_PATH=...] go run ./cmd/omr-gc [-dry-run] [-min-age=1h]
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/filestore"
)

func main() {
	dry := flag.Bool("dry-run", false, "показать план очистки без удаления файлов")
	minAge := flag.Duration("min-age", time.Hour, "минимальный возраст файла перед удалением")
	flag.Parse()

	if err := run(*dry, *minAge); err != nil {
		slog.Error("storage gc failed", "err", err)
		os.Exit(1)
	}
}

func run(dry bool, minAge time.Duration) error {
	dsn := os.Getenv("OMR_DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("OMR_DATABASE_URL не задан")
	}
	storagePath := os.Getenv("OMR_STORAGE_PATH")
	if storagePath == "" {
		storagePath = "/var/lib/dieza-omr"
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	d, err := db.Connect(dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer d.Close()

	livePaths, err := d.ListLiveSourcePaths(ctx)
	if err != nil {
		return err
	}
	liveRuns, err := d.ListLiveRunIDs(ctx)
	if err != nil {
		return err
	}

	liveSourceSet := make(map[string]struct{}, len(livePaths))
	for _, p := range livePaths {
		liveSourceSet[p] = struct{}{}
	}
	liveRunSet := make(map[int64]struct{}, len(liveRuns))
	for _, id := range liveRuns {
		liveRunSet[id] = struct{}{}
	}

	slog.Info("starting storage gc",
		"storage_path", storagePath,
		"live_sources", len(liveSourceSet),
		"live_runs", len(liveRunSet),
		"dry_run", dry,
		"min_age", minAge.String(),
	)

	rep, err := filestore.GC(ctx, storagePath, liveSourceSet, liveRunSet, filestore.GCOptions{
		DryRun: dry,
		MinAge: minAge,
		Logger: slog.Default(),
	})
	if err != nil {
		return err
	}
	if rep.Errors > 0 {
		return fmt.Errorf("storage gc finished with %d errors", rep.Errors)
	}
	return nil
}
