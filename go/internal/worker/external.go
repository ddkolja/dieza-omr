package worker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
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
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	outPath := filepath.Join(outDir, "score.musicxml")
	input, err := inputWithExtension(sourcePath, runDir)
	if err != nil {
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	log.Printf("run %d (%s): запуск внешнего движка на %s", run.ID, engine, filepath.Base(input))
	if err := engines.Run(ctx, engine, input, outPath); err != nil {
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return fmt.Errorf("external %s: %w", engine, err)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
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
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	if _, err := w.db.Pool().Exec(ctx,
		`INSERT INTO export (run_id, kind, path, sha256) VALUES ($1, 'musicxml', $2, decode($3, 'hex'))`,
		run.ID, outPath, hash); err != nil {
		w.db.CompleteRun(ctx, run.ID, "error", ptr(err.Error()))
		return err
	}
	w.db.CompleteRun(ctx, run.ID, "done", nil)
	log.Printf("run %d (%s) completed in %s: %d measures, %d notes", run.ID, engine, time.Since(started).Round(time.Millisecond), measures, notes)
	return nil
}

// sniffExt определяет расширение по первым байтам: источники лежат в хранилище под именем-хешем без расширения,
// а внешние движки выбирают способ чтения по расширению.
func sniffExt(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("%PDF")):
		return ".pdf"
	case bytes.HasPrefix(head, []byte("\x89PNG")):
		return ".png"
	case bytes.HasPrefix(head, []byte("\xff\xd8\xff")):
		return ".jpg"
	case bytes.HasPrefix(head, []byte("II*\x00")), bytes.HasPrefix(head, []byte("MM\x00*")):
		return ".tif"
	case bytes.HasPrefix(head, []byte("RIFF")) && len(head) >= 12 && string(head[8:12]) == "WEBP":
		return ".webp"
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return ".zip"
	}
	return ""
}

// inputWithExtension возвращает путь к источнику с правильным расширением (ссылка в каталоге запуска).
func inputWithExtension(sourcePath, runDir string) (string, error) {
	f, err := os.Open(sourcePath)
	if err != nil {
		return "", err
	}
	head := make([]byte, 16)
	n, _ := io.ReadFull(f, head)
	f.Close()
	ext := sniffExt(head[:n])
	if ext == "" {
		return "", fmt.Errorf("неизвестный формат файла %s", filepath.Base(sourcePath))
	}
	if strings.EqualFold(filepath.Ext(sourcePath), ext) {
		return sourcePath, nil
	}
	link := filepath.Join(runDir, "input"+ext)
	_ = os.Remove(link)
	if err := os.Symlink(sourcePath, link); err != nil {
		return "", err
	}
	return link, nil
}
