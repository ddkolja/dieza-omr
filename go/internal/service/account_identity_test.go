package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
)

type stubIdentityAccountStore struct {
	byIdentity map[string]*db.Account
	byDiezaUID map[int64]*db.Account
	deletedUID map[int64]*db.Account
	nextID     int64

	createErr      error
	bindErr        error
	bindFalse      bool
	releaseErr     error
	createAttempts int
}

func newStubIdentityAccountStore() *stubIdentityAccountStore {
	return &stubIdentityAccountStore{
		byIdentity: make(map[string]*db.Account),
		byDiezaUID: make(map[int64]*db.Account),
		deletedUID: make(map[int64]*db.Account),
		nextID:     100,
	}
}

func identityKey(provider, subject string) string {
	return provider + "\x00" + subject
}

func (s *stubIdentityAccountStore) GetAccountByIdentity(_ context.Context, provider, subject string) (*db.Account, error) {
	if acc, ok := s.byIdentity[identityKey(provider, subject)]; ok {
		return acc, nil
	}
	return nil, db.ErrNotFound
}

func (s *stubIdentityAccountStore) GetAccountByDiezaUID(_ context.Context, diezaUID int64) (*db.Account, error) {
	if acc, ok := s.byDiezaUID[diezaUID]; ok {
		return acc, nil
	}
	return nil, db.ErrNotFound
}

func (s *stubIdentityAccountStore) BindIdentity(_ context.Context, accountID int64, provider, subject string) (bool, error) {
	if s.bindErr != nil {
		return false, s.bindErr
	}
	if s.bindFalse {
		return false, nil
	}
	for _, acc := range s.byDiezaUID {
		if acc.ID == accountID {
			s.byIdentity[identityKey(provider, subject)] = acc
			return true, nil
		}
	}
	return false, nil
}

func (s *stubIdentityAccountStore) ReleaseDeletedDiezaUID(_ context.Context, diezaUID int64) (bool, error) {
	if s.releaseErr != nil {
		return false, s.releaseErr
	}
	if _, ok := s.deletedUID[diezaUID]; ok {
		delete(s.deletedUID, diezaUID)
		return true, nil
	}
	return false, nil
}

func (s *stubIdentityAccountStore) CreateAccountWithIdentity(_ context.Context, provider, subject string, diezaUID *int64, displayName string) (*db.Account, error) {
	s.createAttempts++
	if s.createErr != nil {
		return nil, s.createErr
	}
	if diezaUID != nil {
		if _, ok := s.byDiezaUID[*diezaUID]; ok {
			return nil, db.ErrDiezaUIDTaken
		}
		if _, ok := s.deletedUID[*diezaUID]; ok {
			return nil, db.ErrDiezaUIDTaken
		}
	}
	if _, ok := s.byIdentity[identityKey(provider, subject)]; ok {
		return nil, db.ErrIdentityTaken
	}
	s.nextID++
	name := displayName
	acc := &db.Account{ID: s.nextID, DisplayName: &name}
	if diezaUID != nil {
		acc.DiezaUID = *diezaUID
		s.byDiezaUID[*diezaUID] = acc
	}
	s.byIdentity[identityKey(provider, subject)] = acc
	return acc, nil
}

func TestAccountByIdentityDiezaUIDCollisionsUnit(t *testing.T) {
	ctx := context.Background()

	t.Run("existing active account with dieza_uid binds identity and returns same account id", func(t *testing.T) {
		store := newStubIdentityAccountStore()
		uid := int64(42)
		existing := &db.Account{ID: 7, DiezaUID: uid}
		store.byDiezaUID[uid] = existing
		// Simulate migration 008: account previously had telegram identity instead of dieza.
		store.byIdentity[identityKey("telegram", "42")] = existing

		got, err := accountByIdentity(ctx, store, "dieza", "42", "Владелец", &uid)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ID != existing.ID {
			t.Fatalf("account.id = %d, want %d (no silent duplicate)", got.ID, existing.ID)
		}
		if store.createAttempts != 0 {
			t.Fatalf("CreateAccountWithIdentity called %d times, want 0", store.createAttempts)
		}
		if store.byIdentity[identityKey("dieza", "42")] != existing {
			t.Fatal("dieza identity was not bound to existing account")
		}
	})

	t.Run("soft-deleted account holding dieza_uid is released and new account created cleanly", func(t *testing.T) {
		store := newStubIdentityAccountStore()
		uid := int64(99)
		store.deletedUID[uid] = &db.Account{ID: 3, DiezaUID: uid}

		got, err := accountByIdentity(ctx, store, "dieza", "99", "Новый", &uid)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ID == 3 || got.DiezaUID != uid {
			t.Fatalf("unexpected created account: %+v", got)
		}
	})

	t.Run("binding error logs provider and subject clearly without silent duplicate", func(t *testing.T) {
		var logBuf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		store := newStubIdentityAccountStore()
		uid := int64(55)
		store.byDiezaUID[uid] = &db.Account{ID: 11, DiezaUID: uid}
		store.bindFalse = true // e.g., account already has a different dieza subject

		_, err := accountByIdentity(ctx, store, "dieza", "55", "Конфликт", &uid)
		if !errors.Is(err, db.ErrIdentityTaken) {
			t.Fatalf("err = %v, want ErrIdentityTaken", err)
		}
		logged := logBuf.String()
		if !strings.Contains(logged, `"provider":"dieza"`) || !strings.Contains(logged, `"subject":"55"`) {
			t.Fatalf("expected provider and subject in error log, got: %s", logged)
		}
	})

	t.Run("rejects empty provider or subject", func(t *testing.T) {
		store := newStubIdentityAccountStore()
		if _, err := accountByIdentity(ctx, store, "", "1", "x", nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("empty provider: err=%v, want ErrInvalid", err)
		}
		if _, err := accountByIdentity(ctx, store, "apple", " ", "x", nil); !errors.Is(err, ErrInvalid) {
			t.Fatalf("empty subject: err=%v, want ErrInvalid", err)
		}
	})
}

func TestAccountByIdentityExistingAccountIntegration(t *testing.T) {
	d := dbtest.Open(t)
	svc := New(d)
	ctx := context.Background()

	// P0-11: существующий аккаунт с dieza_uid (например, после миграции с иной идентичностью) →
	// вход через dieza не падает по UNIQUE(dieza_uid) и не создаёт дубль, а возвращает тот же account.id.
	uid := int64(777123)
	orig, err := d.CreateAccount(ctx, uid, "Существующий")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.BindIdentity(ctx, orig.ID, "telegram", "777123"); err != nil || !ok {
		t.Fatalf("bind telegram: ok=%v err=%v", ok, err)
	}

	got, err := svc.AccountByIdentity(ctx, "dieza", "777123", "Существующий", &uid)
	if err != nil {
		t.Fatalf("AccountByIdentity(dieza): %v", err)
	}
	if got.ID != orig.ID {
		t.Fatalf("got account.id=%d, want %d", got.ID, orig.ID)
	}

	// Повторный вход возвращает тот же аккаунт.
	again, err := svc.AccountByIdentity(ctx, "dieza", "777123", "", &uid)
	if err != nil || again.ID != orig.ID {
		t.Fatalf("repeat login: got=%+v err=%v, want id=%d", again, err, orig.ID)
	}

	// После мягкого удаления повторный вход тем же dieza_uid не падает по UNIQUE(dieza_uid).
	if err := svc.DeleteAccount(ctx, orig.ID); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	recreated, err := svc.AccountByIdentity(ctx, "dieza", "777123", "Возвращённый", &uid)
	if err != nil {
		t.Fatalf("re-login after DeleteAccount: %v", err)
	}
	if recreated.ID == orig.ID {
		t.Fatalf("expected new account id after delete, got same %d", recreated.ID)
	}
}
