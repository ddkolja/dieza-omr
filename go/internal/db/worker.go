package db

import (
	"context"
	"fmt"
)

// ScoreSource — исходник партитуры для воркера.
type ScoreSource struct {
	SourcePath string `db:"source_path"`
	Title      string `db:"title"`
}

// GetScoreSource возвращает путь и название партитуры (без проверки владельца: вызывает только воркер);
// ErrNotFound, если записи нет.
func (d *DB) GetScoreSource(ctx context.Context, scoreID string) (*ScoreSource, error) {
	return queryOne[ScoreSource](ctx, d, `SELECT source_path, title FROM score WHERE id = #{id}`, P("id", scoreID))
}

// GetScoreAuthors возвращает композитора и автора слов партитуры; ErrNotFound, если записи нет.
func (d *DB) GetScoreAuthors(ctx context.Context, scoreID string) (composer, lyricist *string, err error) {
	type row struct {
		Composer *string `db:"composer"`
		Lyricist *string `db:"lyricist"`
	}
	r, err := queryOne[row](ctx, d, `SELECT composer, lyricist FROM score WHERE id = #{id}`, P("id", scoreID))
	if err != nil {
		return nil, nil, err
	}
	return r.Composer, r.Lyricist, nil
}

// FillScorePassport записывает распознанные композитора, автора слов и темп только в пустые поля партитуры.
func (d *DB) FillScorePassport(ctx context.Context, scoreID, composer, lyricist, tempo string) error {
	if _, err := d.Exec(ctx, `
		UPDATE score SET
		  composer = COALESCE(NULLIF(composer, ''), NULLIF(#{composer}, '')),
		  lyricist = COALESCE(NULLIF(lyricist, ''), NULLIF(#{lyricist}, '')),
		  tempo    = COALESCE(NULLIF(tempo, ''),    NULLIF(#{tempo}, ''))
		WHERE id = #{id}`,
		P("id", scoreID), P("composer", composer), P("lyricist", lyricist), P("tempo", tempo)); err != nil {
		return fmt.Errorf("fill score passport: %w", err)
	}
	return nil
}

// SetRunPassport сохраняет паспорт, распознанный движком (JSON).
func (d *DB) SetRunPassport(ctx context.Context, runID int64, passportJSON string) error {
	if _, err := d.Exec(ctx, `UPDATE run SET passport = #{passport}::jsonb WHERE id = #{id}`, P("id", runID), P("passport", passportJSON)); err != nil {
		return fmt.Errorf("set run passport: %w", err)
	}
	return nil
}

// SetRunProgress записывает прогресс запуска в процентах.
func (d *DB) SetRunProgress(ctx context.Context, runID int64, progress int) error {
	if _, err := d.Exec(ctx, `UPDATE run SET progress = #{progress} WHERE id = #{id}`, P("id", runID), P("progress", progress)); err != nil {
		return fmt.Errorf("set run progress: %w", err)
	}
	return nil
}

// AddExport регистрирует файл результата запуска (sha256 — hex).
func (d *DB) AddExport(ctx context.Context, runID int64, kind, path, sha256Hex string) error {
	if _, err := d.Exec(ctx,
		`INSERT INTO export (run_id, kind, path, sha256) VALUES (#{run}, #{kind}, #{path}, decode(#{sha}, 'hex'))`,
		P("run", runID), P("kind", kind), P("path", path), P("sha", sha256Hex)); err != nil {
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
	BadMeasures  int
	Notes        int
	Seconds      float32
	WarningsJSON string
}

// SavePageStatus создаёт или обновляет состояние страницы запуска.
func (d *DB) SavePageStatus(ctx context.Context, p PageStatus) error {
	if _, err := d.Exec(ctx, `
		INSERT INTO run_page (run_id, page, status, measures, bad_measures, notes, seconds, warnings)
		VALUES (#{run}, #{page}, #{status}, #{measures}, #{bad}, #{notes}, #{seconds}, #{warnings}::jsonb)
		ON CONFLICT (run_id, page) DO UPDATE SET
		  status = EXCLUDED.status,
		  measures = EXCLUDED.measures,
		  bad_measures = EXCLUDED.bad_measures,
		  notes = EXCLUDED.notes,
		  seconds = EXCLUDED.seconds,
		  warnings = EXCLUDED.warnings`,
		P("run", p.RunID), P("page", p.Page), P("status", p.Status), P("measures", p.Measures),
		P("bad", p.BadMeasures), P("notes", p.Notes), P("seconds", p.Seconds), P("warnings", p.WarningsJSON)); err != nil {
		return fmt.Errorf("save page status: %w", err)
	}
	return nil
}
