package db

import (
	"context"
	"fmt"

	"github.com/go-juicedev/juice"
)

// RunRef — запуск и его партитура.
type RunRef struct {
	ScoreID string `column:"score_id"`
	Status  string `column:"status"`
}

// GetRunRef возвращает партитуру и статус запуска, если он принадлежит живой партитуре аккаунта; иначе ErrNotFound.
func (d *DB) GetRunRef(ctx context.Context, accountID, runID int64) (*RunRef, error) {
	ref, err := juice.QueryContext[RunRef](ctx, d.j.Engine(), "edits.run_ref", juice.H{"run": runID, "account": accountID})
	if err != nil {
		return nil, err
	}
	return &ref, nil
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
	ID     int64  `column:"id"`
	Status string `column:"status"`
}

// LatestActiveRun возвращает последний запуск партитуры аккаунта в очереди, в работе или на подтверждении;
// ErrNotFound, если такого нет.
func (d *DB) LatestActiveRun(ctx context.Context, accountID int64, scoreID string) (*ActiveRun, error) {
	run, err := juice.QueryContext[ActiveRun](ctx, d.j.Engine(), "edits.latest_active_run", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// LatestRunIDInStatus возвращает последний запуск партитуры аккаунта с указанным статусом; ErrNotFound, если такого нет.
func (d *DB) LatestRunIDInStatus(ctx context.Context, accountID int64, scoreID, status string) (int64, error) {
	row, err := juice.QueryContext[scalarRow[int64]](ctx, d.j.Engine(), "edits.latest_run_id_in_status", juice.H{
		"score":   scoreID,
		"account": accountID,
		"status":  status,
	})
	if err != nil {
		return 0, err
	}
	return row.V, nil
}

// ResumeRun возвращает в очередь последний прерванный (error/canceled) запуск партитуры аккаунта;
// ErrNotFound, если прерванных запусков нет или партитура чужая.
func (d *DB) ResumeRun(ctx context.Context, accountID int64, scoreID string) error {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "edits.resume_run", juice.H{"score": scoreID, "account": accountID})
	if err != nil {
		return fmt.Errorf("resume run: %w", err)
	}
	n, err := res.RowsAffected()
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
	res, err := juice.ExecContext(ctx, d.j.Engine(), "edits.cancel_run", juice.H{"run": runID, "reason": reason})
	if err != nil {
		return false, fmt.Errorf("cancel run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("cancel run: %w", err)
	}
	return n > 0, nil
}

// ConfirmRun сохраняет подтверждённый паспорт (JSON) и возвращает запуск в очередь;
// ErrNotFound, если запуск уже не ждёт подтверждения.
func (d *DB) ConfirmRun(ctx context.Context, runID int64, passportJSON string) error {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "edits.confirm_run", juice.H{"run": runID, "passport": passportJSON})
	if err != nil {
		return fmt.Errorf("confirm run: %w", err)
	}
	n, err := res.RowsAffected()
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
	RunID int64   `column:"run_id"`
	Path  *string `column:"path"`
}

// SavedScoreSource возвращает файл сохранённого результата партитуры аккаунта; ErrNotFound, если его нет.
func (d *DB) SavedScoreSource(ctx context.Context, accountID int64, scoreID string) (*SourceRef, error) {
	ref, err := juice.QueryContext[SourceRef](ctx, d.j.Engine(), "edits.saved_score_source", juice.H{
		"score":   scoreID,
		"account": accountID,
	})
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// LatestExportSource возвращает index-й (0-based, по id) файл результата последнего запуска партитуры аккаунта;
// ErrNotFound, если его нет.
func (d *DB) LatestExportSource(ctx context.Context, accountID int64, scoreID string, index int) (*SourceRef, error) {
	if index < 0 {
		return nil, ErrNotFound
	}
	ref, err := juice.QueryContext[SourceRef](ctx, d.j.Engine(), "edits.latest_export_source", juice.H{
		"score":   scoreID,
		"account": accountID,
		"index":   index,
	})
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// LatestEditSource возвращает файл правки последнего запуска партитуры аккаунта; ErrNotFound, если её нет.
func (d *DB) LatestEditSource(ctx context.Context, accountID int64, scoreID, editID string) (*SourceRef, error) {
	ref, err := juice.QueryContext[SourceRef](ctx, d.j.Engine(), "edits.latest_edit_source", juice.H{
		"score":   scoreID,
		"account": accountID,
		"edit":    editID,
	})
	if err != nil {
		return nil, err
	}
	return &ref, nil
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
		if _, err := juice.QueryContext[scalarRow[int64]](ctx, tx.tx, "edits.lock_run", juice.H{"run": e.RunID}); err != nil {
			return fmt.Errorf("lock run %d: %w", e.RunID, err)
		}
		got, err := juice.QueryContext[scalarRow[int]](ctx, tx.tx, "edits.insert_pitch_edit", juice.H{
			"id":      e.ID,
			"run":     e.RunID,
			"source":  e.Source,
			"src_sha": Bytea(e.SourceSHA256[:]).Hex(),
			"sha":     Bytea(e.SHA256[:]).Hex(),
			"path":    e.Path,
			"change":  e.ChangeJSON,
			"note":    e.NoteID,
			"pitch":   e.PitchJSON,
		})
		if err != nil {
			return fmt.Errorf("insert edit: %w", err)
		}
		number = got.V
		return nil
	})
	return number, err
}
