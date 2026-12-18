package db

import (
	"context"
	"fmt"
	"time"

	"github.com/go-juicedev/juice"
)

// ScoreCard — поля партитуры для карточки работы.
type ScoreCard struct {
	Title      string    `column:"title"`
	SourcePath string    `column:"source_path"`
	PageCount  int       `column:"page_count"`
	CreatedAt  time.Time `column:"created_at"`
	Composer   *string   `column:"composer"`
	Lyricist   *string   `column:"lyricist"`
	Tempo      *string   `column:"tempo"`
}

// GetScoreCard возвращает партитуру аккаунта; ErrNotFound, если её нет, она чужая или удалена.
func (d *DB) GetScoreCard(ctx context.Context, accountID int64, scoreID string) (*ScoreCard, error) {
	card, err := juice.QueryContext[ScoreCard](ctx, d.j.Engine(), "runs.score_card", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return nil, err
	}
	return &card, nil
}

// GetScoreSourcePath возвращает путь исходника партитуры аккаунта; ErrNotFound, если доступа нет.
func (d *DB) GetScoreSourcePath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "runs.score_source_path", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// GetScorePageCount возвращает число страниц партитуры аккаунта; ErrNotFound, если доступа нет.
func (d *DB) GetScorePageCount(ctx context.Context, accountID int64, scoreID string) (int, error) {
	row, err := juice.QueryContext[scalarRow[int]](ctx, d.j.Engine(), "runs.score_page_count", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return 0, err
	}
	return row.V, nil
}

// DeleteScore помечает партитуру удалённой; ErrNotFound, если её нет, она чужая или уже удалена.
func (d *DB) DeleteScore(ctx context.Context, accountID int64, scoreID string) error {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "runs.delete_score", juice.H{"score": scoreID, "account": accountID})
	if err != nil {
		return fmt.Errorf("delete score: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete score: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RunCard — последний запуск партитуры для карточки работы.
type RunCard struct {
	ID                int64      `column:"id"`
	Status            string     `column:"status"`
	EngineVersion     string     `column:"engine_version"`
	Engine            string     `column:"engine"`
	Progress          int16      `column:"progress"`
	Error             *string    `column:"error"`
	Pages             IntArray   `column:"pages"`
	Passport          JSONText   `column:"passport"`
	PassportConfirmed JSONText   `column:"passport_confirmed"`
	QueuedAt          time.Time  `column:"queued_at"`
	StartedAt         *time.Time `column:"started_at"`
	FinishedAt        *time.Time `column:"finished_at"`
}

// LatestRun возвращает последний запуск партитуры; ErrNotFound, если запусков не было.
func (d *DB) LatestRun(ctx context.Context, scoreID string) (*RunCard, error) {
	run, err := juice.QueryContext[RunCard](ctx, d.j.Engine(), "runs.latest_run", juice.H{"score": scoreID})
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// LatestRunID возвращает id последнего запуска партитуры; ErrNotFound, если запусков не было.
func (d *DB) LatestRunID(ctx context.Context, scoreID string) (int64, error) {
	row, err := juice.QueryContext[scalarRow[int64]](ctx, d.j.Engine(), "runs.latest_run_id", juice.H{"score": scoreID})
	if err != nil {
		return 0, err
	}
	return row.V, nil
}

// LatestRunIDForAccount — LatestRunID с проверкой владения партитурой; ErrNotFound, если доступа или запусков нет.
func (d *DB) LatestRunIDForAccount(ctx context.Context, accountID int64, scoreID string) (int64, error) {
	row, err := juice.QueryContext[scalarRow[int64]](ctx, d.j.Engine(), "runs.latest_run_id_for_account", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return 0, err
	}
	return row.V, nil
}

// CancelActiveRuns отменяет незавершённые запуски партитуры аккаунта (в очереди, в работе, на подтверждении).
func (d *DB) CancelActiveRuns(ctx context.Context, accountID int64, scoreID, reason string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "runs.cancel_active_runs", juice.H{
		"score":   scoreID,
		"account": accountID,
		"reason":  reason,
	}); err != nil {
		return fmt.Errorf("cancel active runs: %w", err)
	}
	return nil
}

// RunExport — файл результата запуска.
type RunExport struct {
	ID   int64  `column:"id"`
	Kind string `column:"kind"`
	Path string `column:"path"`
}

// ListRunExports возвращает файлы результата запуска по порядку id.
func (d *DB) ListRunExports(ctx context.Context, runID int64) ([]RunExport, error) {
	return juice.QueryListContext[RunExport](ctx, d.j.Engine(), "runs.list_exports", juice.H{"run": runID})
}

// RunExportPathByIndex возвращает index-й (0-based, по id) файл запуска; ErrNotFound, если его нет.
func (d *DB) RunExportPathByIndex(ctx context.Context, runID int64, index int) (string, error) {
	if index < 0 {
		return "", ErrNotFound
	}
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "runs.export_path_by_index", juice.H{
		"run":   runID,
		"index": index,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// AccountExportPath возвращает путь файла результата, если он принадлежит живой партитуре аккаунта.
func (d *DB) AccountExportPath(ctx context.Context, accountID, exportID int64) (string, error) {
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "runs.account_export_path", juice.H{
		"export":  exportID,
		"account": accountID,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// EditBrief — краткие сведения о правке для карточки работы.
type EditBrief struct {
	ID         string     `column:"id"`
	Number     int        `column:"number"`
	FinishedAt *time.Time `column:"finished_at"`
	CreatedAt  time.Time  `column:"created_at"`
}

// ListRunEditsBrief возвращает правки запуска по номеру.
func (d *DB) ListRunEditsBrief(ctx context.Context, runID int64) ([]EditBrief, error) {
	return juice.QueryListContext[EditBrief](ctx, d.j.Engine(), "runs.list_edits_brief", juice.H{"run": runID})
}

// EditRow — правка целиком (без пути к файлу).
type EditRow struct {
	ID           string     `column:"id"`
	Number       int        `column:"number"`
	Source       string     `column:"source"`
	SourceSHA256 Bytea      `column:"source_sha256"`
	SHA256       Bytea      `column:"sha256"`
	Change       string     `column:"change"`
	CreatedAt    time.Time  `column:"created_at"`
	FinishedAt   *time.Time `column:"finished_at"`
}

// ListRunEdits возвращает правки запуска по номеру.
func (d *DB) ListRunEdits(ctx context.Context, runID int64) ([]EditRow, error) {
	return juice.QueryListContext[EditRow](ctx, d.j.Engine(), "runs.list_edits", juice.H{"run": runID})
}

// RunEditPath возвращает путь файла правки запуска; ErrNotFound, если правки нет или путь пуст.
func (d *DB) RunEditPath(ctx context.Context, runID int64, editID string) (string, error) {
	row, err := juice.QueryContext[scalarRow[*string]](ctx, d.j.Engine(), "runs.run_edit_path", juice.H{
		"edit": editID,
		"run":  runID,
	})
	if err != nil {
		return "", err
	}
	return nonEmptyPath(row.V, nil)
}

// ScoreEditPath возвращает путь файла правки партитуры аккаунта; ErrNotFound, если доступа нет или путь пуст.
func (d *DB) ScoreEditPath(ctx context.Context, accountID int64, scoreID, editID string) (string, error) {
	row, err := juice.QueryContext[scalarRow[*string]](ctx, d.j.Engine(), "runs.score_edit_path", juice.H{
		"edit":    editID,
		"account": accountID,
		"score":   scoreID,
	})
	if err != nil {
		return "", err
	}
	return nonEmptyPath(row.V, nil)
}

func nonEmptyPath(p *string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if p == nil || *p == "" {
		return "", ErrNotFound
	}
	return *p, nil
}

// SavedResult — сохранённый пользователем результат партитуры.
type SavedResult struct {
	ExportID      int64      `column:"export_id"`
	SavedAt       time.Time  `column:"saved_at"`
	RunFinishedAt *time.Time `column:"run_finished_at"`
}

// GetSavedResult возвращает сохранённый результат партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) GetSavedResult(ctx context.Context, accountID int64, scoreID string) (*SavedResult, error) {
	saved, err := juice.QueryContext[SavedResult](ctx, d.j.Engine(), "runs.saved_result", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

// SavedExportPath возвращает путь сохранённого результата партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) SavedExportPath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	row, err := juice.QueryContext[scalarRow[string]](ctx, d.j.Engine(), "runs.saved_export_path", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return "", err
	}
	return row.V, nil
}

// SaveLatestResult сохраняет последний файл результата партитуры (создаёт или обновляет запись);
// ErrNotFound, если у партитуры аккаунта нет ни одного файла результата.
func (d *DB) SaveLatestResult(ctx context.Context, accountID int64, scoreID string) error {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "runs.save_latest_result", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("save result: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteSavedResult удаляет сохранённый результат партитуры аккаунта (отсутствие записи не ошибка).
func (d *DB) DeleteSavedResult(ctx context.Context, accountID int64, scoreID string) error {
	if _, err := juice.ExecContext(ctx, d.j.Engine(), "runs.delete_saved_result", juice.H{
		"score":   scoreID,
		"account": accountID,
	}); err != nil {
		return fmt.Errorf("delete saved result: %w", err)
	}
	return nil
}

// AccountRun — последний запуск партитуры аккаунта вместе с её id.
type AccountRun struct {
	ScoreID           string     `column:"score_id"`
	ID                int64      `column:"id"`
	Status            string     `column:"status"`
	EngineVersion     string     `column:"engine_version"`
	Engine            string     `column:"engine"`
	Progress          int16      `column:"progress"`
	Error             *string    `column:"error"`
	Pages             IntArray   `column:"pages"`
	Passport          JSONText   `column:"passport"`
	PassportConfirmed JSONText   `column:"passport_confirmed"`
	QueuedAt          time.Time  `column:"queued_at"`
	StartedAt         *time.Time `column:"started_at"`
	FinishedAt        *time.Time `column:"finished_at"`
}

// AccountExport — файл результата последнего запуска партитуры аккаунта.
type AccountExport struct {
	RunID int64  `column:"run_id"`
	ID    int64  `column:"id"`
	Kind  string `column:"kind"`
	Path  string `column:"path"`
}

// AccountEdit — правка последнего запуска партитуры аккаунта.
type AccountEdit struct {
	RunID      int64      `column:"run_id"`
	ID         string     `column:"id"`
	Number     int        `column:"number"`
	FinishedAt *time.Time `column:"finished_at"`
	CreatedAt  time.Time  `column:"created_at"`
}

// AccountSaved — сохранённый результат партитуры аккаунта.
type AccountSaved struct {
	ScoreID       string     `column:"score_id"`
	ExportID      int64      `column:"export_id"`
	SavedAt       time.Time  `column:"saved_at"`
	RunFinishedAt *time.Time `column:"run_finished_at"`
}

// JobExtras — данные последних запусков всех неудалённых партитур аккаунта:
// запуски и сохранённые результаты по score id, экспорты и правки по run id.
// Все четыре карты всегда non-nil.
type JobExtras struct {
	Runs    map[string]*RunCard
	Exports map[int64][]RunExport
	Edits   map[int64][]EditBrief
	Saved   map[string]*SavedResult
}

// ListJobExtras возвращает последний запуск каждой неудалённой партитуры аккаунта
// вместе с его экспортами, правками и сохранённым результатом (четыре запроса на аккаунт).
func (d *DB) ListJobExtras(ctx context.Context, accountID int64) (*JobExtras, error) {
	args := juice.H{"account": accountID}
	runs, err := juice.QueryListContext[AccountRun](ctx, d.j.Engine(), "runs.account_latest_runs", args)
	if err != nil {
		return nil, fmt.Errorf("account latest runs: %w", err)
	}
	exports, err := juice.QueryListContext[AccountExport](ctx, d.j.Engine(), "runs.account_exports", args)
	if err != nil {
		return nil, fmt.Errorf("account exports: %w", err)
	}
	edits, err := juice.QueryListContext[AccountEdit](ctx, d.j.Engine(), "runs.account_edits", args)
	if err != nil {
		return nil, fmt.Errorf("account edits: %w", err)
	}
	saved, err := juice.QueryListContext[AccountSaved](ctx, d.j.Engine(), "runs.account_saved", args)
	if err != nil {
		return nil, fmt.Errorf("account saved: %w", err)
	}
	out := &JobExtras{
		Runs:    make(map[string]*RunCard, len(runs)),
		Exports: make(map[int64][]RunExport),
		Edits:   make(map[int64][]EditBrief),
		Saved:   make(map[string]*SavedResult),
	}
	for _, r := range runs {
		out.Runs[r.ScoreID] = &RunCard{
			ID: r.ID, Status: r.Status, EngineVersion: r.EngineVersion, Engine: r.Engine,
			Progress: r.Progress, Error: r.Error, Pages: r.Pages, Passport: r.Passport,
			PassportConfirmed: r.PassportConfirmed, QueuedAt: r.QueuedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		}
	}
	for _, e := range exports {
		out.Exports[e.RunID] = append(out.Exports[e.RunID], RunExport{ID: e.ID, Kind: e.Kind, Path: e.Path})
	}
	for _, ed := range edits {
		out.Edits[ed.RunID] = append(out.Edits[ed.RunID], EditBrief{ID: ed.ID, Number: ed.Number, FinishedAt: ed.FinishedAt, CreatedAt: ed.CreatedAt})
	}
	for _, sr := range saved {
		out.Saved[sr.ScoreID] = &SavedResult{ExportID: sr.ExportID, SavedAt: sr.SavedAt, RunFinishedAt: sr.RunFinishedAt}
	}
	return out, nil
}
