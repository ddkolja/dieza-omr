package service

import (
	"context"
	"fmt"

	"dieza-omr/internal/db"
)

// LatestRun возвращает последний запуск партитуры; ErrNotFound, если запусков не было.
func (s *Service) LatestRun(ctx context.Context, scoreID string) (*db.RunCard, error) {
	run, err := s.db.LatestRun(ctx, scoreID)
	if err != nil {
		return nil, mapNotFound(err, "latest run")
	}
	return run, nil
}

// LatestRunID возвращает id последнего запуска партитуры.
func (s *Service) LatestRunID(ctx context.Context, scoreID string) (int64, error) {
	id, err := s.db.LatestRunID(ctx, scoreID)
	if err != nil {
		return 0, mapNotFound(err, "latest run id")
	}
	return id, nil
}

// LatestRunIDForAccount возвращает id последнего запуска с проверкой владения партитурой.
func (s *Service) LatestRunIDForAccount(ctx context.Context, accountID int64, scoreID string) (int64, error) {
	id, err := s.db.LatestRunIDForAccount(ctx, accountID, scoreID)
	if err != nil {
		return 0, mapNotFound(err, "latest run id for account")
	}
	return id, nil
}

// LatestActiveRun возвращает последний незавершённый запуск партитуры аккаунта.
func (s *Service) LatestActiveRun(ctx context.Context, accountID int64, scoreID string) (*db.ActiveRun, error) {
	run, err := s.db.LatestActiveRun(ctx, accountID, scoreID)
	if err != nil {
		return nil, mapNotFound(err, "latest active run")
	}
	return run, nil
}

// LatestRunIDInStatus возвращает последний запуск партитуры аккаунта с указанным статусом.
func (s *Service) LatestRunIDInStatus(ctx context.Context, accountID int64, scoreID, status string) (int64, error) {
	id, err := s.db.LatestRunIDInStatus(ctx, accountID, scoreID, status)
	if err != nil {
		return 0, mapNotFound(err, "latest run in status")
	}
	return id, nil
}

// RunRef возвращает партитуру и статус запуска аккаунта.
func (s *Service) RunRef(ctx context.Context, accountID, runID int64) (*db.RunRef, error) {
	ref, err := s.db.GetRunRef(ctx, accountID, runID)
	if err != nil {
		return nil, mapNotFound(err, "run ref")
	}
	return ref, nil
}

// ScoreIDForRun возвращает партитуру запуска аккаунта.
func (s *Service) ScoreIDForRun(ctx context.Context, accountID, runID int64) (string, error) {
	id, err := s.db.ScoreIDForRun(ctx, accountID, runID)
	if err != nil {
		return "", mapNotFound(err, "score id for run")
	}
	return id, nil
}

// EnqueueRun ставит задачу распознавания в очередь.
func (s *Service) EnqueueRun(ctx context.Context, scoreID string, pages []int, engineVersion, engine string, overrides *db.Overrides) (*db.Run, error) {
	run, err := s.db.EnqueueRun(ctx, scoreID, pages, engineVersion, engine, overrides)
	if err != nil {
		return nil, fmt.Errorf("enqueue run: %w", err)
	}
	return run, nil
}

// CancelRun останавливает незавершённый запуск; false — если он уже завершён.
func (s *Service) CancelRun(ctx context.Context, runID int64, reason string) (bool, error) {
	stopped, err := s.db.CancelRun(ctx, runID, reason)
	if err != nil {
		return false, fmt.Errorf("cancel run: %w", err)
	}
	return stopped, nil
}

// CancelActiveRuns отменяет незавершённые запуски партитуры аккаунта.
func (s *Service) CancelActiveRuns(ctx context.Context, accountID int64, scoreID, reason string) error {
	if err := s.db.CancelActiveRuns(ctx, accountID, scoreID, reason); err != nil {
		return fmt.Errorf("cancel active runs: %w", err)
	}
	return nil
}

// ResumeRun возвращает в очередь последний прерванный запуск партитуры аккаунта.
func (s *Service) ResumeRun(ctx context.Context, accountID int64, scoreID string) error {
	if err := s.db.ResumeRun(ctx, accountID, scoreID); err != nil {
		return mapNotFound(err, "resume run")
	}
	return nil
}

// ConfirmRun сохраняет подтверждённый паспорт и возвращает запуск в очередь.
func (s *Service) ConfirmRun(ctx context.Context, runID int64, passportJSON string) error {
	if err := s.db.ConfirmRun(ctx, runID, passportJSON); err != nil {
		return mapNotFound(err, "confirm run")
	}
	return nil
}

// RunExports возвращает файлы результата запуска по порядку id.
func (s *Service) RunExports(ctx context.Context, runID int64) ([]db.RunExport, error) {
	exports, err := s.db.ListRunExports(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list run exports: %w", err)
	}
	return exports, nil
}

// RunExportPathByIndex возвращает index-й файл результата запуска.
func (s *Service) RunExportPathByIndex(ctx context.Context, runID int64, index int) (string, error) {
	path, err := s.db.RunExportPathByIndex(ctx, runID, index)
	if err != nil {
		return "", mapNotFound(err, "run export path")
	}
	return path, nil
}

// AccountExportPath возвращает путь файла результата, принадлежащего аккаунту.
func (s *Service) AccountExportPath(ctx context.Context, accountID, exportID int64) (string, error) {
	path, err := s.db.AccountExportPath(ctx, accountID, exportID)
	if err != nil {
		return "", mapNotFound(err, "account export path")
	}
	return path, nil
}

// RunEditsBrief возвращает краткие сведения о правках запуска.
func (s *Service) RunEditsBrief(ctx context.Context, runID int64) ([]db.EditBrief, error) {
	edits, err := s.db.ListRunEditsBrief(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list run edits brief: %w", err)
	}
	return edits, nil
}

// RunEdits возвращает правки запуска по номеру.
func (s *Service) RunEdits(ctx context.Context, runID int64) ([]db.EditRow, error) {
	edits, err := s.db.ListRunEdits(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("list run edits: %w", err)
	}
	return edits, nil
}

// RunEditPath возвращает путь файла правки запуска.
func (s *Service) RunEditPath(ctx context.Context, runID int64, editID string) (string, error) {
	path, err := s.db.RunEditPath(ctx, runID, editID)
	if err != nil {
		return "", mapNotFound(err, "run edit path")
	}
	return path, nil
}

// ScoreEditPath возвращает путь файла правки партитуры аккаунта.
func (s *Service) ScoreEditPath(ctx context.Context, accountID int64, scoreID, editID string) (string, error) {
	path, err := s.db.ScoreEditPath(ctx, accountID, scoreID, editID)
	if err != nil {
		return "", mapNotFound(err, "score edit path")
	}
	return path, nil
}

// SavedResult возвращает сохранённый результат партитуры аккаунта.
func (s *Service) SavedResult(ctx context.Context, accountID int64, scoreID string) (*db.SavedResult, error) {
	saved, err := s.db.GetSavedResult(ctx, accountID, scoreID)
	if err != nil {
		return nil, mapNotFound(err, "saved result")
	}
	return saved, nil
}

// SavedExportPath возвращает путь сохранённого результата партитуры аккаунта.
func (s *Service) SavedExportPath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	path, err := s.db.SavedExportPath(ctx, accountID, scoreID)
	if err != nil {
		return "", mapNotFound(err, "saved export path")
	}
	return path, nil
}

// SaveLatestResult сохраняет последний файл результата партитуры аккаунта.
func (s *Service) SaveLatestResult(ctx context.Context, accountID int64, scoreID string) error {
	if err := s.db.SaveLatestResult(ctx, accountID, scoreID); err != nil {
		return mapNotFound(err, "save latest result")
	}
	return nil
}

// DeleteSavedResult удаляет сохранённый результат партитуры аккаунта.
func (s *Service) DeleteSavedResult(ctx context.Context, accountID int64, scoreID string) error {
	if err := s.db.DeleteSavedResult(ctx, accountID, scoreID); err != nil {
		return fmt.Errorf("delete saved result: %w", err)
	}
	return nil
}

// LatestExportSource возвращает index-й файл результата последнего запуска партитуры аккаунта.
func (s *Service) LatestExportSource(ctx context.Context, accountID int64, scoreID string, index int) (*db.SourceRef, error) {
	ref, err := s.db.LatestExportSource(ctx, accountID, scoreID, index)
	if err != nil {
		return nil, mapNotFound(err, "latest export source")
	}
	return ref, nil
}

// LatestEditSource возвращает файл правки последнего запуска партитуры аккаунта.
func (s *Service) LatestEditSource(ctx context.Context, accountID int64, scoreID, editID string) (*db.SourceRef, error) {
	ref, err := s.db.LatestEditSource(ctx, accountID, scoreID, editID)
	if err != nil {
		return nil, mapNotFound(err, "latest edit source")
	}
	return ref, nil
}

// SavedScoreSource возвращает файл сохранённого результата партитуры аккаунта.
func (s *Service) SavedScoreSource(ctx context.Context, accountID int64, scoreID string) (*db.SourceRef, error) {
	ref, err := s.db.SavedScoreSource(ctx, accountID, scoreID)
	if err != nil {
		return nil, mapNotFound(err, "saved score source")
	}
	return ref, nil
}

// DequeueRun берёт задачу из очереди для воркера.
func (s *Service) DequeueRun(ctx context.Context, workerID string) (*db.Run, error) {
	run, err := s.db.DequeueRun(ctx, workerID)
	if err != nil {
		return nil, mapNotFound(err, "dequeue run")
	}
	return run, nil
}

// CompleteRun отмечает задачу выполненной.
func (s *Service) CompleteRun(ctx context.Context, runID int64, status string, errMsg *string) error {
	if err := s.db.CompleteRun(ctx, runID, status, errMsg); err != nil {
		return fmt.Errorf("complete run: %w", err)
	}
	return nil
}

// SetRunPassport сохраняет паспорт, распознанный движком.
func (s *Service) SetRunPassport(ctx context.Context, runID int64, passportJSON string) error {
	if err := s.db.SetRunPassport(ctx, runID, passportJSON); err != nil {
		return fmt.Errorf("set run passport: %w", err)
	}
	return nil
}

// SetRunProgress записывает прогресс запуска.
func (s *Service) SetRunProgress(ctx context.Context, runID int64, progress int) error {
	if err := s.db.SetRunProgress(ctx, runID, progress); err != nil {
		return fmt.Errorf("set run progress: %w", err)
	}
	return nil
}

// AddExport регистрирует файл результата запуска.
func (s *Service) AddExport(ctx context.Context, runID int64, kind, path, sha256Hex string) error {
	if err := s.db.AddExport(ctx, runID, kind, path, sha256Hex); err != nil {
		return fmt.Errorf("add export: %w", err)
	}
	return nil
}

// SavePageStatus сохраняет состояние страницы запуска.
func (s *Service) SavePageStatus(ctx context.Context, p db.PageStatus) error {
	if err := s.db.SavePageStatus(ctx, p); err != nil {
		return fmt.Errorf("save page status: %w", err)
	}
	return nil
}

// ListJobExtras возвращает последний запуск каждой неудалённой партитуры аккаунта
// вместе с его экспортами, правками и сохранённым результатом.
func (s *Service) ListJobExtras(ctx context.Context, accountID int64) (*db.JobExtras, error) {
	extras, err := s.db.ListJobExtras(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("list job extras: %w", err)
	}
	return extras, nil
}
