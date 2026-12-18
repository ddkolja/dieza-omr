package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"dieza-omr/internal/db"
)

type identityAccountStore interface {
	GetAccountByIdentity(ctx context.Context, provider, subject string) (*db.Account, error)
	GetAccountByDiezaUID(ctx context.Context, diezaUID int64) (*db.Account, error)
	BindIdentity(ctx context.Context, accountID int64, provider, subject string) (bool, error)
	ReleaseDeletedDiezaUID(ctx context.Context, diezaUID int64) (bool, error)
	CreateAccountWithIdentity(ctx context.Context, provider, subject string, diezaUID *int64, displayName string) (*db.Account, error)
}

// AccountByIdentity находит аккаунт по ключу входа (provider, subject) или создаёт его
// при первом входе. diezaUID передаётся только для единого входа dieza.net (nil для
// Apple/Telegram). Одновременные первые входы одного человека дают один аккаунт:
// проигравший гонку перечитывает уже созданный. При коллизии по UNIQUE(dieza_uid)
// привязывает ключ к существующему активному аккаунту (или освобождает dieza_uid у удалённого)
// вместо 500 и тихих дублей.
func (s *Service) AccountByIdentity(ctx context.Context, provider, subject, displayName string, diezaUID *int64) (*db.Account, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("account by identity %s: database is nil", provider)
	}
	return accountByIdentity(ctx, s.db, provider, subject, displayName, diezaUID)
}

func accountByIdentity(ctx context.Context, store identityAccountStore, provider, subject, displayName string, diezaUID *int64) (*db.Account, error) {
	if strings.TrimSpace(provider) == "" || strings.TrimSpace(subject) == "" {
		return nil, fmt.Errorf("account by identity %s: %w", provider, ErrInvalid)
	}
	account, err := store.GetAccountByIdentity(ctx, provider, subject)
	if err == nil {
		return account, nil
	}
	if !errors.Is(err, db.ErrNotFound) {
		slog.ErrorContext(ctx, "lookup account by identity failed", "provider", provider, "subject", subject, "err", err)
		return nil, fmt.Errorf("account by identity %s/%s: %w", provider, subject, err)
	}

	if diezaUID != nil && *diezaUID > 0 {
		existing, err := store.GetAccountByDiezaUID(ctx, *diezaUID)
		if err == nil && existing != nil {
			bound, bindErr := store.BindIdentity(ctx, existing.ID, provider, subject)
			if bindErr != nil {
				slog.ErrorContext(ctx, "bind identity to existing dieza_uid failed",
					"provider", provider, "subject", subject, "account_id", existing.ID, "err", bindErr)
				return nil, fmt.Errorf("bind identity %s/%s to account %d: %w", provider, subject, existing.ID, bindErr)
			}
			if bound {
				slog.InfoContext(ctx, "bound identity to existing dieza account",
					"provider", provider, "subject", subject, "account_id", existing.ID)
				return existing, nil
			}
			if acc, getErr := store.GetAccountByIdentity(ctx, provider, subject); getErr == nil {
				return acc, nil
			}
			slog.ErrorContext(ctx, "identity conflict on existing dieza account",
				"provider", provider, "subject", subject, "account_id", existing.ID)
			return nil, fmt.Errorf("bind identity %s/%s to account %d: %w", provider, subject, existing.ID, db.ErrIdentityTaken)
		}
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			slog.ErrorContext(ctx, "lookup account by dieza_uid failed",
				"provider", provider, "subject", subject, "dieza_uid", *diezaUID, "err", err)
			return nil, fmt.Errorf("account by dieza_uid %d: %w", *diezaUID, err)
		}
	}

	account, err = store.CreateAccountWithIdentity(ctx, provider, subject, diezaUID, displayName)
	if err == nil {
		return account, nil
	}

	if errors.Is(err, db.ErrIdentityTaken) || errors.Is(err, db.ErrDiezaUIDTaken) {
		if existing, getErr := store.GetAccountByIdentity(ctx, provider, subject); getErr == nil {
			return existing, nil
		}
	}

	if errors.Is(err, db.ErrDiezaUIDTaken) && diezaUID != nil {
		existing, getErr := store.GetAccountByDiezaUID(ctx, *diezaUID)
		if getErr == nil && existing != nil {
			bound, bindErr := store.BindIdentity(ctx, existing.ID, provider, subject)
			if bindErr != nil {
				slog.ErrorContext(ctx, "bind identity after dieza_uid collision failed",
					"provider", provider, "subject", subject, "account_id", existing.ID, "err", bindErr)
				return nil, fmt.Errorf("bind identity %s/%s to account %d: %w", provider, subject, existing.ID, bindErr)
			}
			if bound {
				return existing, nil
			}
			if acc, reErr := store.GetAccountByIdentity(ctx, provider, subject); reErr == nil {
				return acc, nil
			}
			slog.ErrorContext(ctx, "identity conflict after dieza_uid collision",
				"provider", provider, "subject", subject, "account_id", existing.ID)
			return nil, fmt.Errorf("bind identity %s/%s to account %d: %w", provider, subject, existing.ID, db.ErrIdentityTaken)
		}
		if errors.Is(getErr, db.ErrNotFound) {
			released, relErr := store.ReleaseDeletedDiezaUID(ctx, *diezaUID)
			if relErr != nil {
				slog.ErrorContext(ctx, "release deleted dieza_uid failed",
					"provider", provider, "subject", subject, "dieza_uid", *diezaUID, "err", relErr)
				return nil, fmt.Errorf("release deleted dieza_uid %d: %w", *diezaUID, relErr)
			}
			if released {
				account, err = store.CreateAccountWithIdentity(ctx, provider, subject, diezaUID, displayName)
				if err == nil {
					return account, nil
				}
				if errors.Is(err, db.ErrIdentityTaken) || errors.Is(err, db.ErrDiezaUIDTaken) {
					if existing, reErr := store.GetAccountByIdentity(ctx, provider, subject); reErr == nil {
						return existing, nil
					}
					if existing, reErr := store.GetAccountByDiezaUID(ctx, *diezaUID); reErr == nil && existing != nil {
						if bound, bindErr := store.BindIdentity(ctx, existing.ID, provider, subject); bindErr == nil && bound {
							return existing, nil
						}
					}
				}
			}
		}
	}

	slog.ErrorContext(ctx, "create account by identity failed",
		"provider", provider, "subject", subject, "err", err)
	return nil, fmt.Errorf("create account by identity %s/%s: %w", provider, subject, err)
}

// AccountByOIDC находит или создаёт аккаунт по входу через SSO (provider "sso", subject = sub).
// Правила: 1) ключ ('sso', sub) уже есть — тот же аккаунт; 2) почта подтверждена SSO и совпала с
// подтверждённой почтой существующей идентичности — привязываем ключ к тому аккаунту; 3) иначе новый
// аккаунт. По неподтверждённой почте не склеиваем. Непустая почта и признак подтверждения обновляются при каждом входе;
// пустая (Bearer с access-токеном без email) сохранённую не стирает — в том числе если провайдер на самом деле
// отозвал почту: безопаснее оставить прежнюю, чем терять её при каждом запросе.
func (s *Service) AccountByOIDC(ctx context.Context, subject, email string, verified bool, name string) (*db.Account, error) {
	if strings.TrimSpace(subject) == "" {
		return nil, fmt.Errorf("account by oidc: %w", ErrInvalid)
	}
	email = strings.ToLower(strings.TrimSpace(email))
	verified = verified && email != ""

	finish := func(acc *db.Account) (*db.Account, error) {
		if err := s.db.UpdateIdentity(ctx, "sso", subject, email, verified); err != nil {
			return nil, fmt.Errorf("update identity sso: %w", err)
		}
		return acc, nil
	}

	acc, err := s.db.GetAccountByIdentity(ctx, "sso", subject)
	if err == nil {
		return finish(acc)
	}
	if !errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("account by identity sso: %w", err)
	}

	if verified {
		linked, err := s.db.GetAccountByVerifiedEmail(ctx, email)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("account by verified email: %w", err)
		}
		if err == nil {
			bound, err := s.db.BindIdentity(ctx, linked.ID, "sso", subject)
			if err != nil {
				return nil, err
			}
			if bound {
				return finish(linked)
			}
			// ключ заняла параллельная привязка — перечитываем
			if acc, err := s.db.GetAccountByIdentity(ctx, "sso", subject); err == nil {
				return finish(acc)
			}
			// у аккаунта уже есть другая sso-идентичность — создаём отдельный аккаунт
		}
	}

	if name = strings.TrimSpace(name); name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	acc, err = s.db.CreateAccountWithIdentity(ctx, "sso", subject, nil, name)
	if errors.Is(err, db.ErrIdentityTaken) {
		acc, err = s.db.GetAccountByIdentity(ctx, "sso", subject)
	}
	if err != nil {
		return nil, fmt.Errorf("create account by identity sso: %w", err)
	}
	return finish(acc)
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

// DeleteAccount мягко удаляет аккаунт и связанные данные (DELETE /api/me).
func (s *Service) DeleteAccount(ctx context.Context, accountID int64) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("delete account: database is nil")
	}
	if err := s.db.DeleteAccount(ctx, accountID); err != nil {
		return mapNotFound(err, "delete account")
	}
	return nil
}

type identityProviderLister interface {
	ListIdentityProviders(ctx context.Context, accountID int64) ([]string, error)
}

// IdentityProviders возвращает уникальные провайдеры входа аккаунта в алфавитном порядке.
func (s *Service) IdentityProviders(ctx context.Context, accountID int64) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("identity providers: database is nil")
	}
	return identityProviders(ctx, s.db, accountID)
}

func identityProviders(ctx context.Context, lister identityProviderLister, accountID int64) ([]string, error) {
	if accountID <= 0 {
		return nil, fmt.Errorf("identity providers: %w", ErrInvalid)
	}
	providers, err := lister.ListIdentityProviders(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("identity providers: %w", err)
	}
	if providers == nil {
		return []string{}, nil
	}
	return providers, nil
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

const (
	defaultTouchDebounce = time.Minute
	defaultTouchTimeout  = 5 * time.Second
	defaultShutdownGrace = 2 * time.Second
	maxTouchQueue        = 64
	maxTouchCache        = 4096
)

type tokenToucher struct {
	debounce      time.Duration
	timeout       time.Duration
	shutdownGrace time.Duration
	now           func() time.Time
	touch         func(context.Context, string) error

	mu      sync.Mutex
	baseCtx context.Context
	cancel  context.CancelFunc
	seen    map[string]time.Time
	queued  map[string]struct{}
	pending []string
	running bool
	closed  bool
	wg      sync.WaitGroup
}

func newTokenToucher(touchFn func(context.Context, string) error) *tokenToucher {
	ctx, cancel := context.WithCancel(context.Background())
	return &tokenToucher{
		debounce:      defaultTouchDebounce,
		timeout:       defaultTouchTimeout,
		shutdownGrace: defaultShutdownGrace,
		now:           time.Now,
		touch:         touchFn,
		baseCtx:       ctx,
		cancel:        cancel,
		seen:          make(map[string]time.Time),
		queued:        make(map[string]struct{}),
	}
}

// Enqueue ставит обновление last_used в ограниченную очередь с дебаунсом, не блокируя запрос.
func (t *tokenToucher) Enqueue(tokenHashHex string) {
	if t == nil || tokenHashHex == "" {
		return
	}
	now := t.now()

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	if last, ok := t.seen[tokenHashHex]; ok && now.Sub(last) < t.debounce {
		return
	}
	if _, ok := t.queued[tokenHashHex]; ok {
		return
	}
	if len(t.pending) >= maxTouchQueue {
		return
	}
	if len(t.seen) >= maxTouchCache {
		for k, ts := range t.seen {
			if now.Sub(ts) >= t.debounce {
				delete(t.seen, k)
			}
		}
		if len(t.seen) >= maxTouchCache {
			clear(t.seen)
		}
	}
	t.seen[tokenHashHex] = now
	t.queued[tokenHashHex] = struct{}{}
	t.pending = append(t.pending, tokenHashHex)
	if !t.running {
		t.running = true
		t.wg.Add(1)
		go t.drain()
	}
}

func (t *tokenToucher) drain() {
	defer t.wg.Done()
	for {
		t.mu.Lock()
		if len(t.pending) == 0 {
			t.running = false
			t.mu.Unlock()
			return
		}
		hash := t.pending[0]
		copy(t.pending, t.pending[1:])
		t.pending[len(t.pending)-1] = ""
		t.pending = t.pending[:len(t.pending)-1]
		delete(t.queued, hash)
		baseCtx := t.baseCtx
		timeout := t.timeout
		t.mu.Unlock()

		ctx, cancel := context.WithTimeout(baseCtx, timeout)
		if err := t.touch(ctx, hash); err != nil {
			slog.WarnContext(ctx, "touch api token", "err", err)
		}
		cancel()
	}
}

func (t *tokenToucher) Close() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.closed = true
	grace := t.shutdownGrace
	t.mu.Unlock()

	if grace <= 0 {
		grace = defaultShutdownGrace
	}
	done := make(chan struct{})
	go func() {
		t.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		if t.cancel != nil {
			t.cancel()
		}
	case <-time.After(grace):
		if t.cancel != nil {
			t.cancel()
		}
		<-done
	}
}

// AccountByAPIToken находит аккаунт по sha256-хешу токена (hex) и отмечает его использование с дебаунсом.
func (s *Service) AccountByAPIToken(ctx context.Context, tokenHashHex string) (*db.Account, error) {
	account, err := s.db.GetAccountByAPIToken(ctx, tokenHashHex)
	if errors.Is(err, db.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("account by api token: %w", err)
	}
	// Отметка last_used выполняется ограниченным фоновым обработчиком с дебаунсом.
	if s.toucher != nil {
		s.toucher.Enqueue(tokenHashHex)
	}
	return account, nil
}
