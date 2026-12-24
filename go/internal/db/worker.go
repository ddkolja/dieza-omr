package db

import (
	"context"
	"fmt"

	"github.com/go-juicedev/juice"
)

// ScoreSource — исходник партитуры для воркера.
type ScoreSource struct {
	SourcePath string `column:"source_path"`
	Title      string `column:"title"`
}

// GetScoreSource возвращает путь и название партитуры (без проверки владельца: вызывает только воркер);
// ErrNotFound, если записи нет.
func (d *DB) GetScoreSource(ctx context.Context, scoreID string) (*ScoreSource, error) {
	src, err := juice.QueryContext[ScoreSource](ctx, d.j.Engine(), "scores.get_source", juice.H{"id": scoreID})
	if err != nil {
		return nil, err
	}
	return &src, nil
}

// GetScoreAuthors возвращает композитора и автора слов партитуры; ErrNotFound, если записи нет.
func (d *DB) GetScoreAuthors(ctx context.Context, scoreID string) (composer, lyricist *string, err error) {
	type row struct {
		Composer *string `column:"composer"`
		Lyricist *string `column:"lyricist"`
	}
	r, err := juice.QueryContext[row](ctx, d.j.Engine(), "scores.get_authors", juice.H{"id": scoreID})
	if err != nil {
		return nil, nil, err
	}
	return r.Composer, r.Lyricist, nil
}

// FillScorePassport записывает распознанные композитора, автора слов и темп только в пустые поля партитуры.
func (d *DB) FillScorePassport(ctx context.Context, scoreID, composer, lyricist, tempo string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "scores.fill_passport", juice.H{
		"id":       scoreID,
		"composer": composer,
		"lyricist": lyricist,
		"tempo":    tempo,
	}); err != nil {
		return fmt.Errorf("fill score passport: %w", err)
	}
	return nil
}

// SetRunPassport сохраняет паспорт, распознанный движком (JSON).
func (d *DB) SetRunPassport(ctx context.Context, runID int64, passportJSON string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "runs.set_passport", juice.H{"id": runID, "passport": passportJSON}); err != nil {
		return fmt.Errorf("set run passport: %w", err)
	}
	return nil
}

// SetRunProgress записывает прогресс запуска в процентах.
func (d *DB) SetRunProgress(ctx context.Context, runID int64, progress int) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "runs.set_progress", juice.H{"id": runID, "progress": progress}); err != nil {
		return fmt.Errorf("set run progress: %w", err)
	}
	return nil
}

// AddExport регистрирует файл результата запуска (sha256 — hex).
func (d *DB) AddExport(ctx context.Context, runID int64, kind, path, sha256Hex string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "runs.add_export", juice.H{
		"run":  runID,
		"kind": kind,
		"path": path,
		"sha":  sha256Hex,
	}); err != nil {
		return fmt.Errorf("add export: %w", err)
	}
	return nil
}

// PageStatus — состояние распознавания страницы.
type PageStatus struct {
	RunID        int64
	Page         int
	Status       string
	Measures     int
	BadMeasures  int // устаревшее поле (всегда 0; оставлено для совместимости с run_page.bad_measures)
	Notes        int
	Seconds      float32
	WarningsJSON string
}

// SavePageStatus создаёт или обновляет состояние страницы запуска.
func (d *DB) SavePageStatus(ctx context.Context, p PageStatus) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "runs.save_page_status", juice.H{
		"run":      p.RunID,
		"page":     p.Page,
		"status":   p.Status,
		"measures": p.Measures,
		"bad":      p.BadMeasures,
		"notes":    p.Notes,
		"seconds":  p.Seconds,
		"warnings": p.WarningsJSON,
	}); err != nil {
		return fmt.Errorf("save page status: %w", err)
	}
	return nil
}
