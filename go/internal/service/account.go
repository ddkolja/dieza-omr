package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"dieza-omr/internal/db"
)

// AccountByIdentity находит аккаунт по ключу входа (provider, subject) или создаёт его
// при первом входе. diezaUID передаётся только для единого входа dieza.net (nil для
// Apple/Telegram). Одновременные первые входы одного человека дают один аккаунт:
// проигравший гонку перечитывает уже созданный.
func (s *Service) AccountByIdentity(ctx context.Context, provider, subject, displayName string, diezaUID *int64) (*db.Account, error) {
	account, err := s.db.GetAccountByIdentity(ctx, provider, subject)
	if err == nil {
		return account, nil
	}
	if !errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("account by identity %s: %w", provider, err)
	}

	account, err = s.db.CreateAccountWithIdentity(ctx, provider, subject, diezaUID, displayName)
	if errors.Is(err, db.ErrIdentityTaken) {
		// Ключ привязал параллельный вход — отдаём его аккаунт.
		account, err = s.db.GetAccountByIdentity(ctx, provider, subject)
	}
	if err != nil {
		return nil, fmt.Errorf("create account by identity %s: %w", provider, err)
	}
	return account, nil
}

// AccountCreate создаёт аккаунт (используется импортом/синхронизацией).
func (s *Service) AccountCreate(ctx context.Context, diezaUID int64, displayName string) (*db.Account, error) {
	account, err := s.db.CreateAccount(ctx, diezaUID, displayName)
	if err != nil {
		return nil, fmt.Errorf("create account: %w", err)
	}
	return account, nil
}

// AccountByID возвращает аккаунт по внутреннему id; ErrNotFound, если его нет.
func (s *Service) AccountByID(ctx context.Context, accountID int64) (*db.Account, error) {
	account, err := s.db.GetAccountByID(ctx, accountID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account by id: %w", err)
	}
	return account, nil
}

// SearchAccounts ищет аккаунты по подстроке для админки.
func (s *Service) SearchAccounts(ctx context.Context, query string, limit int) ([]db.AccountMatch, error) {
	matches, err := s.db.SearchAccounts(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("search accounts: %w", err)
	}
	return matches, nil
}

// AddSupportMessage сохраняет обращение в поддержку.
func (s *Service) AddSupportMessage(ctx context.Context, contact, message string) error {
	if err := s.db.AddSupportMessage(ctx, contact, message); err != nil {
		return fmt.Errorf("add support message: %w", err)
	}
	return nil
}

// AccountByAPIToken находит аккаунт по sha256-хешу токена (hex) и отмечает его использование.
func (s *Service) AccountByAPIToken(ctx context.Context, tokenHashHex string) (*db.Account, error) {
	account, err := s.db.GetAccountByAPIToken(ctx, tokenHashHex)
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account by api token: %w", err)
	}
	// Отметка last_used не должна задерживать запрос.
	go func() {
		if err := s.db.TouchAPIToken(context.Background(), tokenHashHex); err != nil {
			slog.Warn("touch api token", "err", err)
		}
	}()
	return account, nil
}
