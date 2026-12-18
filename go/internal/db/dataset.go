package db

import (
	"context"
	"fmt"

	"github.com/go-juicedev/juice"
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
	row, err := juice.QueryContext[scalarRow[int64]](ctx, d.j.Engine(), "dataset.upsert_piece", juice.H{
		"title":    p.Title,
		"doc_type": p.DocType,
		"truth":    p.TruthPath,
		"split":    p.Split,
	})
	if err != nil {
		return 0, fmt.Errorf("upsert piece %q: %w", p.Title, err)
	}
	return row.V, nil
}

// AddPageSegSample добавляет обучающую картинку страницы; сообщает, была ли запись создана
// (картинка с таким sha256 уже есть — не ошибка). renderJSON — параметры отрисовки (JSON), sha256Hex — хеш картинки.
func (d *DB) AddPageSegSample(ctx context.Context, pieceID int64, imagePath, renderJSON, sha256Hex string) (bool, error) {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "dataset.add_sample", juice.H{
		"piece":  pieceID,
		"path":   imagePath,
		"render": renderJSON,
		"sha":    sha256Hex,
	})
	if err != nil {
		return false, fmt.Errorf("add sample %s: %w", imagePath, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("add sample %s: %w", imagePath, err)
	}
	return n > 0, nil
}

// Audit пишет событие в audit_log; details кодируется в JSON (nil → NULL).
func (d *DB) Audit(ctx context.Context, accountID int64, action, targetType, targetID string, details any) error {
	var js *string
	if details != nil {
		raw, err := MarshalJSONParam(details)
		if err != nil {
			return err
		}
		js = &raw
	}
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "dataset.audit", juice.H{
		"account": accountID,
		"action":  action,
		"ttype":   targetType,
		"tid":     targetID,
		"details": js,
	}); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}

// ListSourcePaths возвращает различные пути источников всех партитур по возрастанию.
func (d *DB) ListSourcePaths(ctx context.Context) ([]string, error) {
	rows, err := juice.QueryListContext[struct {
		Path string `column:"source_path"`
	}](ctx, d.j.Engine(), "dataset.list_source_paths", juice.H{})
	if err != nil {
		return nil, fmt.Errorf("list source paths: %w", err)
	}
	paths := make([]string, len(rows))
	for i, r := range rows {
		paths[i] = r.Path
	}
	return paths, nil
}

// SchemaOrphan — запись с нарушенной полиморфной или внешней ссылкой без SQL FK.
type SchemaOrphan struct {
	Kind  string `column:"kind"`
	RowID string `column:"row_id"`
	Ref   string `column:"ref"`
}

// FindSchemaOrphans ищет «сиротские» ссылки, не защищённые внешними ключами БД.
func (d *DB) FindSchemaOrphans(ctx context.Context) ([]SchemaOrphan, error) {
	rows, err := juice.QueryListContext[SchemaOrphan](ctx, d.j.Engine(), "dataset.find_orphans", juice.H{})
	if err != nil {
		return nil, fmt.Errorf("find schema orphans: %w", err)
	}
	return rows, nil
}

// ListLiveSourcePaths возвращает пути источников только не удалённых партитур (для GC хранилища).
func (d *DB) ListLiveSourcePaths(ctx context.Context) ([]string, error) {
	rows, err := juice.QueryListContext[struct {
		Path string `column:"source_path"`
	}](ctx, d.j.Engine(), "dataset.list_live_source_paths", juice.H{})
	if err != nil {
		return nil, fmt.Errorf("list live source paths: %w", err)
	}
	paths := make([]string, len(rows))
	for i, r := range rows {
		paths[i] = r.Path
	}
	return paths, nil
}

// ListLiveRunIDs возвращает id запусков только не удалённых партитур (для GC хранилища).
func (d *DB) ListLiveRunIDs(ctx context.Context) ([]int64, error) {
	rows, err := juice.QueryListContext[scalarRow[int64]](ctx, d.j.Engine(), "dataset.list_live_run_ids", juice.H{})
	if err != nil {
		return nil, fmt.Errorf("list live run ids: %w", err)
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.V
	}
	return ids, nil
}
