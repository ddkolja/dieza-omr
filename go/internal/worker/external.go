package worker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/engines"
)

// processExternal запускает внешний движок (py-old, scanscore, audiveris, musvit) на исходном файле
// и публикует его MusicXML как результат запуска.
func (w *Worker) processExternal(ctx context.Context, run *db.Run, engine, sourcePath, runDir string) error {
	started := time.Now()
	outDir := filepath.Join(runDir, "combined")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	outPath := filepath.Join(outDir, "score.musicxml")
	w.logRun(run.ID).Info("starting external engine", "engine", engine, "source", filepath.Base(sourcePath))
	if err := engines.Run(ctx, engine, sourcePath, outPath); err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return fmt.Errorf("external %s: %w", engine, err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	xml := string(data)
	measures := strings.Count(xml, "<measure ")
	notes := strings.Count(xml, "<note>") + strings.Count(xml, "<note ")
	page := 1
	if len(run.Pages) > 0 {
		page = run.Pages[0]
	}
	if err := w.savePageStatus(ctx, run.ID, page, "done", measures, 0, notes,
		float32(time.Since(started).Seconds()), []string{"движок " + engine + ": результат целиком, без разбивки по страницам"}); err != nil {
		return err
	}
	hash, err := fileSHA256(outPath)
	if err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	if err := w.db.AddExport(ctx, run.ID, "musicxml", outPath, hash); err != nil {
		w.complete(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	w.complete(ctx, run.ID, "done", nil)
	w.logRun(run.ID).Info("external engine completed",
		"engine", engine,
		"duration_ms", time.Since(started).Round(time.Millisecond).Milliseconds(),
		"measures", measures,
		"notes", notes,
	)
	return nil
}
