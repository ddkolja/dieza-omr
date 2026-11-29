package db

import (
	"context"
	"fmt"
)

// FindScoreIDByHash ищет живую партитуру аккаунта по sha256 файла (hex); ErrNotFound, если её нет.
func (d *DB) FindScoreIDByHash(ctx context.Context, accountID int64, sha256Hex string) (string, error) {
	return Scalar[string](ctx, d,
		`SELECT id AS v FROM score WHERE source_sha256 = decode(#{sha}, 'hex') AND account_id = #{account} AND deleted_at IS NULL`,
		P("sha", sha256Hex), P("account", accountID))
}

// ScorePassportState — путь источника и признак «паспорт ещё не заполнен».
type ScorePassportState struct {
	PassportEmpty bool   `db:"passport_empty"`
	SourcePath    string `db:"source_path"`
}

// GetScorePassportState возвращает путь источника и пуст ли паспорт (авторы и темп не распознаны).
func (d *DB) GetScorePassportState(ctx context.Context, scoreID string) (*ScorePassportState, error) {
	return queryOne[ScorePassportState](ctx, d,
		`SELECT composer IS NULL AND lyricist IS NULL AND tempo IS NULL AS passport_empty, source_path FROM score WHERE id = #{id}`,
		P("id", scoreID))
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
	return queryOne[Score](ctx, d,
		`INSERT INTO score (account_id, title, source_path, source_sha256, page_count, train_consent)
		 VALUES (#{account}, #{title}, #{path}, decode(#{sha}, 'hex'), #{pages}, #{consent})
		 RETURNING id, account_id, title, source_path, source_sha256, page_count, train_consent, created_at, deleted_at`,
		P("account", n.AccountID), P("title", n.Title), P("path", n.SourcePath), P("sha", n.SHA256Hex),
		P("pages", n.PageCount), P("consent", n.TrainConsent))
}

// SetScoreHeader записывает распознанные по шапке авторов и темп; пустая строка → NULL.
func (d *DB) SetScoreHeader(ctx context.Context, scoreID, composer, lyricist, tempo string) error {
	_, err := d.Exec(ctx,
		`UPDATE score SET composer = NULLIF(#{composer},''), lyricist = NULLIF(#{lyricist},''), tempo = NULLIF(#{tempo},'') WHERE id = #{id}`,
		P("id", scoreID), P("composer", composer), P("lyricist", lyricist), P("tempo", tempo))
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
	n, err := d.Exec(ctx, `
		UPDATE score SET
		  title    = CASE WHEN #{has_title}    THEN #{title}                  ELSE title    END,
		  composer = CASE WHEN #{has_composer} THEN NULLIF(#{composer}, '')   ELSE composer END,
		  lyricist = CASE WHEN #{has_lyricist} THEN NULLIF(#{lyricist}, '')   ELSE lyricist END,
		  tempo    = CASE WHEN #{has_tempo}    THEN NULLIF(#{tempo}, '')      ELSE tempo    END
		WHERE id = #{id} AND account_id = #{account} AND deleted_at IS NULL`,
		P("id", scoreID), P("account", accountID),
		P("has_title", p.Title != nil), P("title", deref(p.Title)),
		P("has_composer", p.Composer != nil), P("composer", deref(p.Composer)),
		P("has_lyricist", p.Lyricist != nil), P("lyricist", deref(p.Lyricist)),
		P("has_tempo", p.Tempo != nil), P("tempo", deref(p.Tempo)))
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
	return Scalar[string](ctx, d, `
		SELECT e.path AS v FROM export e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE r.id = #{run} AND e.id = #{export} AND s.account_id = #{account} AND s.deleted_at IS NULL`,
		P("run", runID), P("export", exportID), P("account", accountID))
}

// ScoreExportPathByIndex возвращает index-й (0-based, по id) экспорт партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) ScoreExportPathByIndex(ctx context.Context, accountID int64, scoreID string, index int) (string, error) {
	return Scalar[string](ctx, d, `
		SELECT e.path AS v FROM export e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE s.id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL
		ORDER BY e.id LIMIT 1 OFFSET #{index}`,
		P("score", scoreID), P("account", accountID), P("index", index))
}

// LatestMusicXMLExportPath возвращает полный экспорт MusicXML последнего завершённого запуска; ErrNotFound, если его нет.
// Запись воркера kind=musicxml — объединённая партитура; запуск выбирается по давности, а не по id экспорта.
func (d *DB) LatestMusicXMLExportPath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	return Scalar[string](ctx, d, `
		SELECT e.path AS v FROM export e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE s.id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL
		  AND r.status = 'done' AND e.kind = 'musicxml'
		ORDER BY r.queued_at DESC, r.id DESC, e.id DESC LIMIT 1`,
		P("score", scoreID), P("account", accountID))
}

// RepointScoreSource заменяет source_path у всех партитур с путём oldPath (файл в хранилище может быть
// привязан к нескольким партитурам разных аккаунтов).
func (d *DB) RepointScoreSource(ctx context.Context, oldPath, newPath string) error {
	if _, err := d.Exec(ctx, `UPDATE score SET source_path = #{new} WHERE source_path = #{old}`, P("new", newPath), P("old", oldPath)); err != nil {
		return fmt.Errorf("repoint score source: %w", err)
	}
	return nil
}
