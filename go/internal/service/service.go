// Package service — бизнес-логика между HTTP-слоем и слоем данных.
//
// Правила слоя:
//   - здесь живут сценарии (найти или создать, проверить право, оркестрация нескольких запросов);
//   - ошибки данных (db.ErrNotFound) преобразуются в доменные ошибки сервиса (ErrNotFound и т.п.);
//   - HTTP-коды и разбор запроса — в internal/api, SQL — в internal/db.
package service

import (
	"context"
	"errors"
	"fmt"

	"dieza-omr/internal/db"
)

// Доменные ошибки сервиса: их проверяет транспорт (errors.Is), а не db.ErrNotFound.
var (
	ErrNotFound  = errors.New("service: not found")
	ErrForbidden = errors.New("service: forbidden")
	ErrConflict  = errors.New("service: conflict")
	ErrInvalid   = errors.New("service: invalid input")
)

// Service — сервисы домена поверх слоя данных.
type Service struct {
	db *db.DB
}

// New собирает сервисы на существующем подключении к БД.
func New(database *db.DB) *Service {
	return &Service{db: database}
}

// Ping проверяет доступность базы.
func (s *Service) Ping(ctx context.Context) error {
	if err := s.db.Ping(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}
