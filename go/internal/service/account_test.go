package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"dieza-omr/internal/dbtest"
)

type stubIdentityProviderLister struct {
	providers []string
	err       error
	gotID     int64
}

func (s *stubIdentityProviderLister) ListIdentityProviders(_ context.Context, accountID int64) ([]string, error) {
	s.gotID = accountID
	if s.err != nil {
		return nil, s.err
	}
	return s.providers, nil
}

func TestIdentityProviders(t *testing.T) {
	ctx := context.Background()

	if _, err := (*Service)(nil).IdentityProviders(ctx, 1); err == nil {
		t.Fatal("expected error on nil Service")
	}
	if _, err := New(nil).IdentityProviders(ctx, 1); err == nil {
		t.Fatal("expected error on nil db")
	}

	t.Run("invalid account id", func(t *testing.T) {
		for _, id := range []int64{0, -1} {
			_, err := identityProviders(ctx, &stubIdentityProviderLister{}, id)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("id=%d: err=%v, want ErrInvalid", id, err)
			}
		}
	})

	t.Run("nil slice normalized to empty non-nil slice", func(t *testing.T) {
		stub := &stubIdentityProviderLister{}
		got, err := identityProviders(ctx, stub, 42)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("got %#v, want non-nil empty slice", got)
		}
		if stub.gotID != 42 {
			t.Fatalf("got accountID=%d, want 42", stub.gotID)
		}
	})

	t.Run("returns providers from lister", func(t *testing.T) {
		stub := &stubIdentityProviderLister{providers: []string{"apple", "sso"}}
		got, err := identityProviders(ctx, stub, 7)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !slices.Equal(got, []string{"apple", "sso"}) {
			t.Fatalf("got %v, want [apple sso]", got)
		}
	})

	t.Run("wraps db error", func(t *testing.T) {
		wantErr := errors.New("db down")
		stub := &stubIdentityProviderLister{err: wantErr}
		_, err := identityProviders(ctx, stub, 7)
		if !errors.Is(err, wantErr) {
			t.Fatalf("err=%v, want wrapping %v", err, wantErr)
		}
	})
}

func TestIdentityProvidersIntegration(t *testing.T) {
	d := dbtest.Open(t)
	svc := New(d)
	ctx := context.Background()

	acc, err := d.CreateAccountWithIdentity(ctx, "sso", "sub-svc-1", nil, "Тест")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.BindIdentity(ctx, acc.ID, "apple", "ap-svc-1"); err != nil || !ok {
		t.Fatalf("bind apple: ok=%v err=%v", ok, err)
	}

	got, err := svc.IdentityProviders(ctx, acc.ID)
	if err != nil {
		t.Fatalf("IdentityProviders: %v", err)
	}
	if !slices.Equal(got, []string{"apple", "sso"}) {
		t.Fatalf("got %v, want [apple sso]", got)
	}

	noIdentAcc, err := d.CreateAccount(ctx, 9701, "Empty")
	if err != nil {
		t.Fatal(err)
	}
	empty, err := svc.IdentityProviders(ctx, noIdentAcc.ID)
	if err != nil {
		t.Fatalf("empty IdentityProviders: %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("want non-nil empty slice, got %#v", empty)
	}
}
