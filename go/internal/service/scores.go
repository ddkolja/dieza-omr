package service

import (
	"context"
	"errors"
	"fmt"

	"dieza-omr/internal/db"
)

// ScoreCard — карточка партитуры аккаунта (ErrNotFound, если партитуры нет или она чужая).
func (s *Service) ScoreCard(ctx context.Context, accountID int64, scoreID string) (*db.ScoreCard, error) {
	card, err := s.db.GetScoreCard(ctx, accountID, scoreID)
	if err != nil {
		return nil, mapNotFound(err, "score card")
	}
	return card, nil
}

// ListScores возвращает партитуры пользователя (nil, если их нет).
func (s *Service) ListScores(ctx context.Context, accountID int64, limit, offset int) ([]*db.Score, error) {
	scores, err := s.db.ListScores(ctx, accountID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list scores: %w", err)
	}
	return scores, nil
}

// ScoreSourcePath возвращает путь исходника партитуры аккаунта.
func (s *Service) ScoreSourcePath(ctx context.Context, accountID int64, scoreID string) (string, error) {
	path, err := s.db.GetScoreSourcePath(ctx, accountID, scoreID)
	if err != nil {
		return "", mapNotFound(err, "score source path")
	}
	return path, nil
}

// ScorePageCount возвращает число страниц партитуры аккаунта.
func (s *Service) ScorePageCount(ctx context.Context, accountID int64, scoreID string) (int, error) {
	pages, err := s.db.GetScorePageCount(ctx, accountID, scoreID)
	if err != nil {
		return 0, mapNotFound(err, "score page count")
	}
	return pages, nil
}

// DeleteScore помечает партитуру аккаунта удалённой.
func (s *Service) DeleteScore(ctx context.Context, accountID int64, scoreID string) error {
	if err := s.db.DeleteScore(ctx, accountID, scoreID); err != nil {
		return mapNotFound(err, "delete score")
	}
	return nil
}

// CreateScore создаёт запись партитуры.
func (s *Service) CreateScore(ctx context.Context, n db.NewScore) (*db.Score, error) {
	score, err := s.db.CreateScore(ctx, n)
	if err != nil {
		return nil, fmt.Errorf("create score: %w", err)
	}
	return score, nil
}

// PatchScore меняет паспорт партитуры аккаунта; ErrNotFound, если её нет или она удалена.
func (s *Service) PatchScore(ctx context.Context, accountID int64, scoreID string, p db.ScorePatch) error {
	if err := s.db.PatchScore(ctx, accountID, scoreID, p); err != nil {
		return mapNotFound(err, "patch score")
	}
	return nil
}

// SetScoreHeader записывает авторов и темп, распознанные по шапке.
func (s *Service) SetScoreHeader(ctx context.Context, scoreID, composer, lyricist, tempo string) error {
	if err := s.db.SetScoreHeader(ctx, scoreID, composer, lyricist, tempo); err != nil {
		return fmt.Errorf("set score header: %w", err)
	}
	return nil
}

// FindScoreIDByHash ищет живую партитуру аккаунта по sha256 файла (hex).
func (s *Service) FindScoreIDByHash(ctx context.Context, accountID int64, sha256Hex string) (string, error) {
	id, err := s.db.FindScoreIDByHash(ctx, accountID, sha256Hex)
	if err != nil {
		return "", mapNotFound(err, "find score by hash")
	}
	return id, nil
}

// ScorePassportState возвращает путь источника и пуст ли паспорт партитуры.
func (s *Service) ScorePassportState(ctx context.Context, scoreID string) (*db.ScorePassportState, error) {
	state, err := s.db.GetScorePassportState(ctx, scoreID)
	if err != nil {
		return nil, mapNotFound(err, "score passport state")
	}
	return state, nil
}

// LatestMusicXMLExport возвращает полный MusicXML последнего завершённого запуска партитуры аккаунта.
func (s *Service) LatestMusicXMLExport(ctx context.Context, accountID int64, scoreID string) (string, error) {
	path, err := s.db.LatestMusicXMLExportPath(ctx, accountID, scoreID)
	if err != nil {
		return "", mapNotFound(err, "latest musicxml export")
	}
	return path, nil
}

// ExportPathByID возвращает путь экспорта runID/exportID, если партитура принадлежит аккаунту.
func (s *Service) ExportPathByID(ctx context.Context, accountID int64, runID, exportID int) (string, error) {
	path, err := s.db.ExportPath(ctx, accountID, runID, exportID)
	if err != nil {
		return "", mapNotFound(err, "export path")
	}
	return path, nil
}

// ScoreExportPathByIndex возвращает index-й экспорт последнего запуска партитуры аккаунта.
func (s *Service) ScoreExportPathByIndex(ctx context.Context, accountID int64, scoreID string, index int) (string, error) {
	path, err := s.db.ScoreExportPathByIndex(ctx, accountID, scoreID, index)
	if err != nil {
		return "", mapNotFound(err, "score export path by index")
	}
	return path, nil
}

// ScoreRunExportPathByIndex возвращает index-й экспорт указанного запуска партитуры аккаунта.
func (s *Service) ScoreRunExportPathByIndex(ctx context.Context, accountID int64, scoreID string, runID int64, index int) (string, error) {
	path, err := s.db.ScoreRunExportPathByIndex(ctx, accountID, scoreID, runID, index)
	if err != nil {
		return "", mapNotFound(err, "score run export path by index")
	}
	return path, nil
}

// RepointScoreSource заменяет source_path у всех партитур с путём oldPath (для домиграции хранилища).
func (s *Service) RepointScoreSource(ctx context.Context, oldPath, newPath string) error {
	if err := s.db.RepointScoreSource(ctx, oldPath, newPath); err != nil {
		return fmt.Errorf("repoint score source: %w", err)
	}
	return nil
}

// mapNotFound переводит ошибку репозитория в доменную: «нет строки» → ErrNotFound.
func mapNotFound(err error, op string) error {
	if errors.Is(err, db.ErrNotFound) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", op, err)
}
