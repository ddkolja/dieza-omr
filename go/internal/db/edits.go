package db

import (
	"context"
	"fmt"
)

// activeStatuses — состояния незавершённого запуска.
const activeStatuses = `('queued', 'running', 'confirm')`

// RunRef — запуск и его партитура.
type RunRef struct {
	ScoreID string `db:"score_id"`
	Status  string `db:"status"`
}

// GetRunRef возвращает партитуру и статус запуска, если он принадлежит живой партитуре аккаунта; иначе ErrNotFound.
func (d *DB) GetRunRef(ctx context.Context, accountID, runID int64) (*RunRef, error) {
	return queryOne[RunRef](ctx, d,
		`SELECT r.score_id, r.status FROM run r JOIN score s ON s.id = r.score_id
		 WHERE r.id = #{run} AND s.account_id = #{account} AND s.deleted_at IS NULL`,
		P("run", runID), P("account", accountID))
}

// ScoreIDForRun возвращает партитуру запуска аккаунта; ErrNotFound, если доступа нет.
func (d *DB) ScoreIDForRun(ctx context.Context, accountID, runID int64) (string, error) {
	ref, err := d.GetRunRef(ctx, accountID, runID)
	if err != nil {
		return "", err
	}
	return ref.ScoreID, nil
}

// ActiveRun — последний незавершённый запуск партитуры.
type ActiveRun struct {
	ID     int64  `db:"id"`
	Status string `db:"status"`
}

// LatestActiveRun возвращает последний запуск партитуры аккаунта в очереди, в работе или на подтверждении;
// ErrNotFound, если такого нет.
func (d *DB) LatestActiveRun(ctx context.Context, accountID int64, scoreID string) (*ActiveRun, error) {
	return queryOne[ActiveRun](ctx, d,
		`SELECT r.id, r.status FROM run r JOIN score s ON s.id = r.score_id
		 WHERE s.id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL AND r.status IN `+activeStatuses+`
		 ORDER BY r.queued_at DESC, r.id DESC LIMIT 1`,
		P("score", scoreID), P("account", accountID))
}

// LatestRunIDInStatus возвращает последний запуск партитуры аккаунта с указанным статусом; ErrNotFound, если такого нет.
func (d *DB) LatestRunIDInStatus(ctx context.Context, accountID int64, scoreID, status string) (int64, error) {
	return Scalar[int64](ctx, d,
		`SELECT r.id AS v FROM run r JOIN score s ON s.id = r.score_id
		 WHERE s.id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL AND r.status = #{status}
		 ORDER BY r.queued_at DESC, r.id DESC LIMIT 1`,
		P("score", scoreID), P("account", accountID), P("status", status))
}

// ResumeRun возвращает в очередь последний прерванный (error/canceled) запуск партитуры аккаунта;
// ErrNotFound, если прерванных запусков нет или партитура чужая.
func (d *DB) ResumeRun(ctx context.Context, accountID int64, scoreID string) error {
	n, err := d.Exec(ctx, `
		UPDATE run SET status = 'queued', error = NULL, progress = 0, locked_by = NULL, locked_at = NULL
		WHERE id = (
		  SELECT r.id FROM run r JOIN score s ON s.id = r.score_id
		  WHERE r.score_id = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL
		    AND r.status IN ('error', 'canceled')
		  ORDER BY r.queued_at DESC, r.id DESC LIMIT 1
		)`,
		P("score", scoreID), P("account", accountID))
	if err != nil {
		return fmt.Errorf("resume run: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CancelRun останавливает запуск, если он ещё не завершён; сообщает, был ли запуск остановлен.
func (d *DB) CancelRun(ctx context.Context, runID int64, reason string) (bool, error) {
	n, err := d.Exec(ctx, `
		UPDATE run SET status = 'canceled', error = #{reason}, finished_at = now(), locked_by = NULL
		WHERE id = #{run} AND status IN `+activeStatuses,
		P("run", runID), P("reason", reason))
	if err != nil {
		return false, fmt.Errorf("cancel run: %w", err)
	}
	return n > 0, nil
}

// ConfirmRun сохраняет подтверждённый паспорт (JSON) и возвращает запуск в очередь;
// ErrNotFound, если запуск уже не ждёт подтверждения.
func (d *DB) ConfirmRun(ctx context.Context, runID int64, passportJSON string) error {
	n, err := d.Exec(ctx, `
		UPDATE run SET passport_confirmed = #{passport}::jsonb, status = 'queued', progress = 0, error = NULL, locked_by = NULL, locked_at = NULL
		WHERE id = #{run} AND status = 'confirm'`,
		P("run", runID), P("passport", passportJSON))
	if err != nil {
		return fmt.Errorf("confirm run: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SourceRef — файл-источник для редактора: запуск и путь (путь правки может быть NULL).
type SourceRef struct {
	RunID int64   `db:"run_id"`
	Path  *string `db:"path"`
}

// SavedScoreSource возвращает файл сохранённого результата партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) SavedScoreSource(ctx context.Context, accountID int64, scoreID string) (*SourceRef, error) {
	return queryOne[SourceRef](ctx, d, `
		SELECT e.run_id, e.path FROM saved_result sr JOIN score s ON s.id = sr.score_id
		JOIN export e ON e.id = sr.export_id JOIN run r ON r.id = e.run_id AND r.score_id = s.id
		WHERE s.id::text = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL`,
		P("score", scoreID), P("account", accountID))
}

// latestRunCTE — последний запуск партитуры аккаунта (параметры score, account).
const latestRunCTE = `WITH latest AS (SELECT r.id FROM run r JOIN score s ON s.id = r.score_id
	WHERE s.id::text = #{score} AND s.account_id = #{account} AND s.deleted_at IS NULL ORDER BY r.queued_at DESC, r.id DESC LIMIT 1) `

// LatestExportSource возвращает index-й (0-based, по id) файл результата последнего запуска партитуры аккаунта;
// ErrNotFound, если его нет.
func (d *DB) LatestExportSource(ctx context.Context, accountID int64, scoreID string, index int) (*SourceRef, error) {
	if index < 0 {
		return nil, ErrNotFound
	}
	return queryOne[SourceRef](ctx, d,
		latestRunCTE+`SELECT e.run_id, e.path FROM export e JOIN latest l ON l.id = e.run_id ORDER BY e.id LIMIT 1 OFFSET #{index}`,
		P("score", scoreID), P("account", accountID), P("index", index))
}

// LatestEditSource возвращает файл правки последнего запуска партитуры аккаунта; ErrNotFound, если её нет.
func (d *DB) LatestEditSource(ctx context.Context, accountID int64, scoreID, editID string) (*SourceRef, error) {
	return queryOne[SourceRef](ctx, d,
		latestRunCTE+`SELECT e.run_id, e.path FROM edit e JOIN latest l ON l.id = e.run_id WHERE e.id = #{edit}`,
		P("score", scoreID), P("account", accountID), P("edit", editID))
}

// NewPitchEdit — правка высоты ноты для сохранения.
type NewPitchEdit struct {
	ID           string
	RunID        int64
	Source       string
	SourceSHA256 [32]byte
	SHA256       [32]byte
	Path         string
	ChangeJSON   string
	NoteID       string
	PitchJSON    string
}

// AddPitchEdit присваивает правке следующий номер и публикует её; запуск блокируется на время вставки,
// чтобы параллельные правки не получили один номер. Возвращает номер правки.
func (d *DB) AddPitchEdit(ctx context.Context, e NewPitchEdit) (int, error) {
	var number int
	err := d.InTx(ctx, func(tx *Tx) error {
		if _, err := queryOne[struct {
			ID int64 `db:"id"`
		}](ctx, tx, `SELECT id FROM run WHERE id = #{run} FOR NO KEY UPDATE`, P("run", e.RunID)); err != nil {
			return fmt.Errorf("lock run %d: %w", e.RunID, err)
		}
		n, err := ScalarTx[int](ctx, tx, `
			INSERT INTO edit (id, run_id, source, source_sha256, sha256, path, change, note_id, pitch, number, finished_at)
			VALUES (#{id}, #{run}, #{source}, decode(#{src_sha}, 'hex'), decode(#{sha}, 'hex'), #{path}, #{change}, #{note}, #{pitch},
			        (SELECT COALESCE(MAX(number), 0) + 1 FROM edit WHERE run_id = #{run}),
			        (SELECT finished_at FROM run WHERE id = #{run}))
			RETURNING number AS v`,
			P("id", e.ID), P("run", e.RunID), P("source", e.Source),
			P("src_sha", Bytea(e.SourceSHA256[:]).Hex()), P("sha", Bytea(e.SHA256[:]).Hex()),
			P("path", e.Path), P("change", e.ChangeJSON), P("note", e.NoteID), P("pitch", e.PitchJSON))
		if err != nil {
			return fmt.Errorf("insert edit: %w", err)
		}
		number = n
		return nil
	})
	return number, err
}
