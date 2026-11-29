package service

import (
	"context"
	"fmt"

	"dieza-omr/internal/db"
)

// UpsertSyntheticPiece создаёт или обновляет синтетическое произведение; возвращает id.
func (s *Service) UpsertSyntheticPiece(ctx context.Context, p db.NewSyntheticPiece) (int64, error) {
	id, err := s.db.UpsertSyntheticPiece(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("upsert synthetic piece: %w", err)
	}
	return id, nil
}

// AddPageSegSample добавляет обучающую картинку страницы; false — если такая уже есть.
func (s *Service) AddPageSegSample(ctx context.Context, pieceID int64, imagePath, renderJSON, sha256Hex string) (bool, error) {
	added, err := s.db.AddPageSegSample(ctx, pieceID, imagePath, renderJSON, sha256Hex)
	if err != nil {
		return false, fmt.Errorf("add page seg sample: %w", err)
	}
	return added, nil
}

// SourcePaths возвращает различные пути источников всех партитур.
func (s *Service) SourcePaths(ctx context.Context) ([]string, error) {
	paths, err := s.db.ListSourcePaths(ctx)
	if err != nil {
		return nil, fmt.Errorf("list source paths: %w", err)
	}
	return paths, nil
}

// Audit пишет событие в журнал аудита.
func (s *Service) Audit(ctx context.Context, accountID int64, action, targetType, targetID string, details any) error {
	if err := s.db.Audit(ctx, accountID, action, targetType, targetID, details); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}
