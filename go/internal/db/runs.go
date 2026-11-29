package db

import (
	"context"
	"fmt"
	"time"
)

// latestRunOrder — «последний запуск партитуры»: по давности постановки, при равенстве — по id.
const latestRunOrder = `ORDER BY queued_at DESC, id DESC LIMIT 1`

// ownedScore — партитура аккаунта, не удалённая (подзапрос-фильтр владения для запросов по score_id).
const ownedScore = `SELECT id FROM score WHERE account_id = #{account} AND deleted_at IS NULL`

// ScoreCard — поля партитуры для карточки работы.
type ScoreCard struct {
	Title      string    `db:"title"`
	SourcePath string    `db:"source_path"`
	PageCount  int       `db:"page_count"`
	CreatedAt  time.Time `db:"created_at"`
	Composer   *string   `db:"composer"`
	Lyricist   *string   `db:"lyricist"`
	Tempo      *string   `db:"tempo"`
}

// GetScoreCard возвращает партитуру аккаунта; ErrNotFound, если её нет, она чужая или удалена.
func (d *DB) GetScoreCard(ctx context.Context, accountID int64, scoreID string) (*ScoreCard, error) {
	return queryOne[ScoreCard](ctx, d,
		`SELECT title, source_path, page_count, created_at, composer, lyricist, tempo
		 FROM score WHERE id = #{score} AND account_id = #{account} AND deleted_at IS NULL`,
		P("score", scoreID), P("account", accountID))
}

// GetScoreSourcePath возвращает путь исходника партитуры аккаунта; ErrNotFound, если доступа нет.
func (d *DB) GetScoreSourcePath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	return Scalar[string](ctx, d,
		`SELECT source_path AS v FROM score WHERE id = #{score} AND account_id = #{account} AND deleted_at IS NULL`,
		P("score", scoreID), P("account", accountID))
}

// GetScorePageCount возвращает число страниц партитуры аккаунта; ErrNotFound, если доступа нет.
func (d *DB) GetScorePageCount(ctx context.Context, accountID int64, scoreID string) (int, error) {
	return Scalar[int](ctx, d,
		`SELECT page_count AS v FROM score WHERE id = #{score} AND account_id = #{account} AND deleted_at IS NULL`,
		P("score", scoreID), P("account", accountID))
}

// DeleteScore помечает партитуру удалённой; ErrNotFound, если её нет, она чужая или уже удалена.
func (d *DB) DeleteScore(ctx context.Context, accountID int64, scoreID string) error {
	n, err := d.Exec(ctx,
		`UPDATE score SET deleted_at = now() WHERE id = #{score} AND account_id = #{account} AND deleted_at IS NULL`,
		P("score", scoreID), P("account", accountID))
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
	ID                int64      `db:"id"`
	Status            string     `db:"status"`
	EngineVersion     string     `db:"engine_version"`
	Engine            string     `db:"engine"`
	Progress          int16      `db:"progress"`
	Error             *string    `db:"error"`
	Pages             IntArray   `db:"pages"`
	Passport          JSONText   `db:"passport"`
	PassportConfirmed JSONText   `db:"passport_confirmed"`
	QueuedAt          time.Time  `db:"queued_at"`
	StartedAt         *time.Time `db:"started_at"`
	FinishedAt        *time.Time `db:"finished_at"`
}

// LatestRun возвращает последний запуск партитуры; ErrNotFound, если запусков не было.
func (d *DB) LatestRun(ctx context.Context, scoreID string) (*RunCard, error) {
	return queryOne[RunCard](ctx, d,
		`SELECT id, status, engine_version, engine, progress, error, pages, passport, passport_confirmed, queued_at, started_at, finished_at
		 FROM run WHERE score_id = #{score} `+latestRunOrder,
		P("score", scoreID))
}

// LatestRunID возвращает id последнего запуска партитуры; ErrNotFound, если запусков не было.
func (d *DB) LatestRunID(ctx context.Context, scoreID string) (int64, error) {
	return Scalar[int64](ctx, d, `SELECT id AS v FROM run WHERE score_id = #{score} `+latestRunOrder, P("score", scoreID))
}

// LatestRunIDForAccount — LatestRunID с проверкой владения партитурой; ErrNotFound, если доступа или запусков нет.
func (d *DB) LatestRunIDForAccount(ctx context.Context, accountID int64, scoreID string) (int64, error) {
	return Scalar[int64](ctx, d,
		`SELECT r.id AS v FROM run r JOIN score s ON s.id = r.score_id
		 WHERE s.id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL
		 ORDER BY r.queued_at DESC, r.id DESC LIMIT 1`,
		P("score", scoreID), P("account", accountID))
}

// CancelActiveRuns отменяет незавершённые запуски партитуры аккаунта (в очереди, в работе, на подтверждении).
func (d *DB) CancelActiveRuns(ctx context.Context, accountID int64, scoreID, reason string) error {
	if _, err := d.Exec(ctx, `
		UPDATE run SET status = 'canceled', error = #{reason}, finished_at = now()
		WHERE score_id = #{score} AND status IN ('queued', 'running', 'confirm')
		  AND score_id IN (`+ownedScore+`)`,
		P("score", scoreID), P("account", accountID), P("reason", reason)); err != nil {
		return fmt.Errorf("cancel active runs: %w", err)
	}
	return nil
}

// RunExport — файл результата запуска.
type RunExport struct {
	ID   int64  `db:"id"`
	Kind string `db:"kind"`
	Path string `db:"path"`
}

// ListRunExports возвращает файлы результата запуска по порядку id.
func (d *DB) ListRunExports(ctx context.Context, runID int64) ([]RunExport, error) {
	return queryAll[RunExport](ctx, d, `SELECT id, kind, path FROM export WHERE run_id = #{run} ORDER BY id`, P("run", runID))
}

// RunExportPathByIndex возвращает index-й (0-based, по id) файл запуска; ErrNotFound, если его нет.
func (d *DB) RunExportPathByIndex(ctx context.Context, runID int64, index int) (string, error) {
	if index < 0 {
		return "", ErrNotFound
	}
	return Scalar[string](ctx, d, `SELECT path AS v FROM export WHERE run_id = #{run} ORDER BY id LIMIT 1 OFFSET #{index}`,
		P("run", runID), P("index", index))
}

// AccountExportPath возвращает путь файла результата, если он принадлежит живой партитуре аккаунта.
func (d *DB) AccountExportPath(ctx context.Context, accountID, exportID int64) (string, error) {
	return Scalar[string](ctx, d, `
		SELECT e.path AS v FROM export e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE e.id = #{export} AND s.account_id = #{account} AND s.deleted_at IS NULL`,
		P("export", exportID), P("account", accountID))
}

// EditBrief — краткие сведения о правке для карточки работы.
type EditBrief struct {
	ID         string     `db:"id"`
	Number     int        `db:"number"`
	FinishedAt *time.Time `db:"finished_at"`
	CreatedAt  time.Time  `db:"created_at"`
}

// ListRunEditsBrief возвращает правки запуска по номеру.
func (d *DB) ListRunEditsBrief(ctx context.Context, runID int64) ([]EditBrief, error) {
	return queryAll[EditBrief](ctx, d, `SELECT id, number, finished_at, created_at FROM edit WHERE run_id = #{run} ORDER BY number`, P("run", runID))
}

// EditRow — правка целиком (без пути к файлу).
type EditRow struct {
	ID           string     `db:"id"`
	Number       int        `db:"number"`
	Source       string     `db:"source"`
	SourceSHA256 Bytea      `db:"source_sha256"`
	SHA256       Bytea      `db:"sha256"`
	Change       string     `db:"change"`
	CreatedAt    time.Time  `db:"created_at"`
	FinishedAt   *time.Time `db:"finished_at"`
}

// ListRunEdits возвращает правки запуска по номеру.
func (d *DB) ListRunEdits(ctx context.Context, runID int64) ([]EditRow, error) {
	return queryAll[EditRow](ctx, d,
		`SELECT id, number, source, source_sha256, sha256, change, created_at, finished_at
		 FROM edit WHERE run_id = #{run} ORDER BY number`, P("run", runID))
}

// RunEditPath возвращает путь файла правки запуска; ErrNotFound, если правки нет или путь пуст.
func (d *DB) RunEditPath(ctx context.Context, runID int64, editID string) (string, error) {
	return nonEmptyPath(Scalar[*string](ctx, d, `SELECT path AS v FROM edit WHERE id = #{edit} AND run_id = #{run}`,
		P("edit", editID), P("run", runID)))
}

// ScoreEditPath возвращает путь файла правки партитуры аккаунта; ErrNotFound, если доступа нет или путь пуст.
func (d *DB) ScoreEditPath(ctx context.Context, accountID int64, scoreID, editID string) (string, error) {
	return nonEmptyPath(Scalar[*string](ctx, d, `
		SELECT e.path AS v FROM edit e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE e.id = #{edit} AND s.account_id = #{account} AND s.deleted_at IS NULL AND s.id::text = #{score}`,
		P("edit", editID), P("account", accountID), P("score", scoreID)))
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
	ExportID      int64      `db:"export_id"`
	SavedAt       time.Time  `db:"saved_at"`
	RunFinishedAt *time.Time `db:"run_finished_at"`
}

// GetSavedResult возвращает сохранённый результат партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) GetSavedResult(ctx context.Context, accountID int64, scoreID string) (*SavedResult, error) {
	return queryOne[SavedResult](ctx, d, `
		SELECT sr.export_id, sr.saved_at, r.finished_at AS run_finished_at
		FROM saved_result sr
		LEFT JOIN export e ON e.id = sr.export_id
		LEFT JOIN run r ON r.id = e.run_id
		WHERE sr.score_id = #{score} AND sr.score_id IN (`+ownedScore+`)`,
		P("score", scoreID), P("account", accountID))
}

// SavedExportPath возвращает путь сохранённого результата партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) SavedExportPath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	return Scalar[string](ctx, d, `
		SELECT e.path AS v FROM saved_result sr
		JOIN export e ON e.id = sr.export_id
		WHERE sr.score_id = #{score} AND sr.score_id IN (`+ownedScore+`)`,
		P("score", scoreID), P("account", accountID))
}

// SaveLatestResult сохраняет последний файл результата партитуры (создаёт или обновляет запись);
// ErrNotFound, если у партитуры аккаунта нет ни одного файла результата.
func (d *DB) SaveLatestResult(ctx context.Context, accountID int64, scoreID string) error {
	n, err := d.Exec(ctx, `
		INSERT INTO saved_result (score_id, export_id, saved_at, finished_at)
		SELECT s.id, e.id, now(), now()
		FROM score s
		JOIN run r ON r.score_id = s.id
		JOIN export e ON e.run_id = r.id
		WHERE s.id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL
		ORDER BY e.id DESC LIMIT 1
		ON CONFLICT (score_id) DO UPDATE SET export_id = EXCLUDED.export_id, saved_at = now(), finished_at = now()`,
		P("score", scoreID), P("account", accountID))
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
	if _, err := d.Exec(ctx, `DELETE FROM saved_result WHERE score_id = #{score} AND score_id IN (`+ownedScore+`)`,
		P("score", scoreID), P("account", accountID)); err != nil {
		return fmt.Errorf("delete saved result: %w", err)
	}
	return nil
}
