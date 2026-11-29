package service

import (
	"context"

	"dieza-omr/internal/db"
)

// AddPitchEdit сохраняет правку высоты ноты и возвращает её номер в запуске.
func (s *Service) AddPitchEdit(ctx context.Context, e db.NewPitchEdit) (int, error) {
	number, err := s.db.AddPitchEdit(ctx, e)
	if err != nil {
		return 0, mapNotFound(err, "add pitch edit")
	}
	return number, nil
}
