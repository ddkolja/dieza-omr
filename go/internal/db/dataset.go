package db

import (
	"context"
	"fmt"
)

// NewSyntheticPiece — произведение для синтетического набора (origin='synthetic', license='owns', truth_level='pseudo').
type NewSyntheticPiece struct {
	Title     string
	DocType   string
	TruthPath string
	Split     string // train | val | test
}

// UpsertSyntheticPiece создаёт произведение или обновляет путь эталона у существующего (ключ — название и origin);
// возвращает id.
func (d *DB) UpsertSyntheticPiece(ctx context.Context, p NewSyntheticPiece) (int64, error) {
	id, err := Scalar[int64](ctx, d, `
		INSERT INTO piece (title, doc_type, origin, license, truth_path, truth_level, split)
		VALUES (#{title}, #{doc_type}, 'synthetic', 'owns', #{truth}, 'pseudo', #{split})
		ON CONFLICT (title, origin) DO UPDATE SET truth_path = EXCLUDED.truth_path
		RETURNING id AS v`,
		P("title", p.Title), P("doc_type", p.DocType), P("truth", p.TruthPath), P("split", p.Split))
	if err != nil {
		return 0, fmt.Errorf("upsert piece %q: %w", p.Title, err)
	}
	return id, nil
}

// AddPageSegSample добавляет обучающую картинку страницы; сообщает, была ли запись создана
// (картинка с таким sha256 уже есть — не ошибка). renderJSON — параметры отрисовки (JSON), sha256Hex — хеш картинки.
func (d *DB) AddPageSegSample(ctx context.Context, pieceID int64, imagePath, renderJSON, sha256Hex string) (bool, error) {
	n, err := d.Exec(ctx, `
		INSERT INTO sample (piece_id, kind, image_path, render, sha256)
		VALUES (#{piece}, 'page_seg', #{path}, #{render}::jsonb, decode(#{sha}, 'hex'))
		ON CONFLICT (sha256) DO NOTHING`,
		P("piece", pieceID), P("path", imagePath), P("render", renderJSON), P("sha", sha256Hex))
	if err != nil {
		return false, fmt.Errorf("add sample %s: %w", imagePath, err)
	}
	return n > 0, nil
}

// ListSourcePaths возвращает различные пути источников всех партитур по возрастанию.
func (d *DB) ListSourcePaths(ctx context.Context) ([]string, error) {
	rows, err := queryAll[struct {
		Path string `db:"source_path"`
	}](ctx, d, `SELECT DISTINCT source_path FROM score ORDER BY source_path`)
	if err != nil {
		return nil, fmt.Errorf("list source paths: %w", err)
	}
	paths := make([]string, len(rows))
	for i, r := range rows {
		paths[i] = r.Path
	}
	return paths, nil
}
