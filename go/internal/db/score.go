package db

import (
	"context"
	"fmt"

	"github.com/go-juicedev/juice"
)

// FindScoreIDByHash ищет живую партитуру аккаунта по sha256 файла (hex); ErrNotFound, если её нет.
func (d *DB) FindScoreIDByHash(ctx context.Context, accountID int64, sha256Hex string) (string, error) {
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "scores.find_id_by_hash", juice.H{
		"sha":     sha256Hex,
		"account": accountID,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// ScorePassportState — путь источника и признак «паспорт ещё не заполнен».
type ScorePassportState struct {
	PassportEmpty bool   `column:"passport_empty"`
	SourcePath    string `column:"source_path"`
}

// GetScorePassportState возвращает путь источника и пуст ли паспорт (авторы и темп не распознаны).
func (d *DB) GetScorePassportState(ctx context.Context, scoreID string) (*ScorePassportState, error) {
	state, err := juice.QueryContext[ScorePassportState](ctx, d.j.Engine(), "scores.passport_state", juice.H{"id": scoreID})
	if err != nil {
		return nil, err
	}
	return &state, nil
}

// NewScore — данные для создания партитуры.
type NewScore struct {
	AccountID    int64
	Title        string
	SourcePath   string
	SHA256Hex    string
	PageCount    int
	TrainConsent bool
}

// CreateScore создаёт запись партитуры.
func (d *DB) CreateScore(ctx context.Context, n NewScore) (*Score, error) {
	score, err := juice.QueryContext[Score](ctx, d.j.Engine(), "scores.create", juice.H{
		"account": n.AccountID,
		"title":   n.Title,
		"path":    n.SourcePath,
		"sha":     n.SHA256Hex,
		"pages":   n.PageCount,
		"consent": n.TrainConsent,
	})
	if err != nil {
		return nil, err
	}
	return &score, nil
}

// SetScoreHeader записывает распознанные по шапке авторов и темп; пустая строка → NULL.
func (d *DB) SetScoreHeader(ctx context.Context, scoreID, composer, lyricist, tempo string) error {
	_, err := juice.ExecContext(ctx, d.j.Engine(), "scores.set_header", juice.H{
		"id":       scoreID,
		"composer": composer,
		"lyricist": lyricist,
		"tempo":    tempo,
	})
	return err
}

// ScorePatch — поля паспорта, которые нужно изменить (nil = не трогать; для авторов и темпа "" очищает поле).
type ScorePatch struct {
	Title    *string
	Composer *string
	Lyricist *string
	Tempo    *string
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PatchScore одним оператором меняет поля партитуры аккаунта; ErrNotFound, если её нет или она удалена.
func (d *DB) PatchScore(ctx context.Context, accountID int64, scoreID string, p ScorePatch) error {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "scores.patch", juice.H{
		"id":           scoreID,
		"account":      accountID,
		"has_title":    p.Title != nil,
		"title":        deref(p.Title),
		"has_composer": p.Composer != nil,
		"composer":     deref(p.Composer),
		"has_lyricist": p.Lyricist != nil,
		"lyricist":     deref(p.Lyricist),
		"has_tempo":    p.Tempo != nil,
		"tempo":        deref(p.Tempo),
	})
	if err != nil {
		return fmt.Errorf("patch score: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("patch score: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ExportPath возвращает путь экспорта runID/exportID, если партитура принадлежит аккаунту; ErrNotFound иначе.
func (d *DB) ExportPath(ctx context.Context, accountID int64, runID, exportID int) (string, error) {
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "scores.export_path", juice.H{
		"run":     runID,
		"export":  exportID,
		"account": accountID,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// ScoreExportPathByIndex возвращает index-й (0-based, по e.id) экспорт последнего запуска партитуры аккаунта;
// ErrNotFound, если его нет или index < 0.
func (d *DB) ScoreExportPathByIndex(ctx context.Context, accountID int64, scoreID string, index int) (string, error) {
	return d.scoreExportPathByIndex(ctx, accountID, scoreID, nil, index)
}

// ScoreRunExportPathByIndex возвращает index-й (0-based, по e.id) экспорт указанного запуска партитуры аккаунта;
// ErrNotFound, если запуска/экспорта нет, партитура чужая или index < 0.
func (d *DB) ScoreRunExportPathByIndex(ctx context.Context, accountID int64, scoreID string, runID int64, index int) (string, error) {
	if runID <= 0 {
		return "", ErrNotFound
	}
	return d.scoreExportPathByIndex(ctx, accountID, scoreID, runID, index)
}

func (d *DB) scoreExportPathByIndex(ctx context.Context, accountID int64, scoreID string, runID any, index int) (string, error) {
	if index < 0 {
		return "", ErrNotFound
	}
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "scores.export_path_by_index", juice.H{
		"score":   scoreID,
		"account": accountID,
		"run_id":  runID,
		"index":   index,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// LatestMusicXMLExportPath возвращает полный экспорт MusicXML последнего завершённого запуска; ErrNotFound, если его нет.
// Запись воркера kind=musicxml — объединённая партитура; запуск выбирается по давности, а не по id экспорта.
func (d *DB) LatestMusicXMLExportPath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "scores.latest_musicxml", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// RepointScoreSource заменяет source_path у всех партитур с путём oldPath (файл в хранилище может быть
// привязан к нескольким партитурам разных аккаунтов).
func (d *DB) RepointScoreSource(ctx context.Context, oldPath, newPath string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "scores.repoint_source", juice.H{"new": newPath, "old": oldPath}); err != nil {
		return fmt.Errorf("repoint score source: %w", err)
	}
	return nil
}
