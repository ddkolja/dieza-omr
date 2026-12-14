package service_test

import (
	"context"
	"sync"
	"testing"

	"dieza-omr/internal/db"
	"dieza-omr/internal/dbtest"
	"dieza-omr/internal/service"
)

func identityEmail(t *testing.T, d *db.DB, provider, subject string) (email string, verified bool) {
	t.Helper()
	ctx := context.Background()
	e, err := db.Scalar[string](ctx, d, `SELECT coalesce(email,'') AS v FROM account_identity WHERE provider=#{p} AND subject=#{s}`, db.P("p", provider), db.P("s", subject))
	if err != nil {
		t.Fatal(err)
	}
	v, err := db.Scalar[bool](ctx, d, `SELECT email_verified AS v FROM account_identity WHERE provider=#{p} AND subject=#{s}`, db.P("p", provider), db.P("s", subject))
	if err != nil {
		t.Fatal(err)
	}
	return e, v
}

func TestAccountByOIDCCreatesAndReuses(t *testing.T) {
	d := dbtest.Open(t)
	svc := service.New(d)
	ctx := context.Background()

	first, err := svc.AccountByOIDC(ctx, "sub-1", "Anna@Example.com", true, "Анна")
	if err != nil || first.DisplayName == nil || *first.DisplayName != "Анна" {
		t.Fatalf("первый вход: %+v %v", first, err)
	}
	if first.DiezaUID != 0 {
		t.Fatalf("SSO-аккаунт не должен занимать dieza_uid: %d", first.DiezaUID)
	}
	if e, v := identityEmail(t, d, "sso", "sub-1"); e != "anna@example.com" || !v {
		t.Fatalf("идентичность: email=%q verified=%v", e, v)
	}
	again, err := svc.AccountByOIDC(ctx, "sub-1", "anna@example.com", true, "")
	if err != nil || again.ID != first.ID {
		t.Fatalf("повторный вход: %+v %v", again, err)
	}
	// смена почты у провайдера обновляет идентичность
	if _, err := svc.AccountByOIDC(ctx, "sub-1", "new@example.com", false, ""); err != nil {
		t.Fatal(err)
	}
	if e, v := identityEmail(t, d, "sso", "sub-1"); e != "new@example.com" || v {
		t.Fatalf("после обновления: email=%q verified=%v", e, v)
	}
	// пустой subject недопустим
	if _, err := svc.AccountByOIDC(ctx, "", "a@b.c", true, "x"); err == nil {
		t.Fatal("пустой subject должен отклоняться")
	}
}

// Bearer-вход приходит с access-токеном без email: пустая почта не должна стирать сохранённую
// (иначе аккаунт теряет подтверждённую почту и склейку по ней при каждом запросе iOS).
func TestAccountByOIDCEmptyEmailPreservesIdentity(t *testing.T) {
	d := dbtest.Open(t)
	svc := service.New(d)
	ctx := context.Background()

	first, err := svc.AccountByOIDC(ctx, "sub-keep", "Keep@Example.com", true, "Кира")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		again, err := svc.AccountByOIDC(ctx, "sub-keep", "", false, "")
		if err != nil || again.ID != first.ID {
			t.Fatalf("вход без почты #%d: %+v %v", i, again, err)
		}
		if e, v := identityEmail(t, d, "sso", "sub-keep"); e != "keep@example.com" || !v {
			t.Fatalf("вход без почты #%d стёр идентичность: email=%q verified=%v", i, e, v)
		}
	}
	// непустая новая почта по-прежнему обновляет идентичность
	if _, err := svc.AccountByOIDC(ctx, "sub-keep", "Other@Example.com", true, ""); err != nil {
		t.Fatal(err)
	}
	if e, v := identityEmail(t, d, "sso", "sub-keep"); e != "other@example.com" || !v {
		t.Fatalf("новая почта не записалась: email=%q verified=%v", e, v)
	}
}

func TestAccountByOIDCLinksByVerifiedEmail(t *testing.T) {
	d := dbtest.Open(t)
	svc := service.New(d)
	ctx := context.Background()

	// существующий аккаунт: вход через Apple с подтверждённой почтой
	old, err := d.CreateAccountWithIdentity(ctx, "apple", "ap-1", nil, "Борис")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateIdentity(ctx, "apple", "ap-1", "boris@example.com", true); err != nil {
		t.Fatal(err)
	}
	got, err := svc.AccountByOIDC(ctx, "sso-boris", "Boris@Example.com", true, "Борис")
	if err != nil || got.ID != old.ID {
		t.Fatalf("подтверждённая почта должна склеить с прежним аккаунтом: %+v %v", got, err)
	}
	// и следующий вход по sso уже находит его напрямую
	again, err := svc.AccountByOIDC(ctx, "sso-boris", "", false, "")
	if err != nil || again.ID != old.ID {
		t.Fatalf("повторный вход после склейки: %+v %v", again, err)
	}
}

func TestAccountByOIDCNoLinkWithoutVerification(t *testing.T) {
	d := dbtest.Open(t)
	svc := service.New(d)
	ctx := context.Background()

	old, _ := d.CreateAccountWithIdentity(ctx, "apple", "ap-2", nil, "Вера")
	if err := d.UpdateIdentity(ctx, "apple", "ap-2", "vera@example.com", true); err != nil {
		t.Fatal(err)
	}
	// SSO не подтвердил почту — склейки нет
	unverified, err := svc.AccountByOIDC(ctx, "sso-vera", "vera@example.com", false, "Вера")
	if err != nil || unverified.ID == old.ID {
		t.Fatalf("неподтверждённая почта не должна склеивать: %+v %v", unverified, err)
	}
	// и наоборот: у старого аккаунта почта НЕ подтверждена — новый подтверждённый вход к нему не липнет
	weak, _ := d.CreateAccountWithIdentity(ctx, "telegram", "tg-1", nil, "Глеб")
	if err := d.UpdateIdentity(ctx, "telegram", "tg-1", "gleb@example.com", false); err != nil {
		t.Fatal(err)
	}
	got, err := svc.AccountByOIDC(ctx, "sso-gleb", "gleb@example.com", true, "Глеб")
	if err != nil || got.ID == weak.ID {
		t.Fatalf("почта старого аккаунта не подтверждена — склейки быть не должно: %+v %v", got, err)
	}
}

func TestAccountByOIDCRace(t *testing.T) {
	d := dbtest.Open(t)
	svc := service.New(d)
	ctx := context.Background()
	const n = 8
	var wg sync.WaitGroup
	var mu sync.Mutex
	ids := map[int64]bool{}
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := svc.AccountByOIDC(ctx, "sso-race", "race@example.com", true, "Гонка")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Errorf("параллельный вход: %v", err)
				return
			}
			ids[a.ID] = true
		}()
	}
	wg.Wait()
	if len(ids) != 1 {
		t.Fatalf("параллельные первые входы создали %d аккаунтов", len(ids))
	}
}
