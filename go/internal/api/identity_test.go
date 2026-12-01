package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"dieza-omr/internal/config"
)

// TestAppleIdentityBySubject — критерий закрытия P0-2: ключ входа — (provider, subject),
// а не dieza_uid. Два Apple-пользователя (разные sub) получают два аккаунта; повторный
// вход с тем же sub возвращает тот же аккаунт; Apple не занимает dieza_uid.
func TestAppleIdentityBySubject(t *testing.T) {
	s := newTestStack(t)
	srv := New(&config.Config{StoragePath: s.storage}, s.database)
	ctx := context.Background()

	first, err := srv.getOrCreateAccount(ctx, "apple", "001234.aaaa.0001", "Анна", nil)
	if err != nil {
		t.Fatalf("first apple sign-in: %v", err)
	}
	if first.DiezaUID != 0 {
		t.Fatalf("Apple-аккаунт занял dieza_uid=%d", first.DiezaUID)
	}

	second, err := srv.getOrCreateAccount(ctx, "apple", "001234.bbbb.0002", "Борис", nil)
	if err != nil {
		t.Fatalf("second apple sign-in: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("разные Apple-пользователи попали в один аккаунт %d (P0-2)", first.ID)
	}

	again, err := srv.getOrCreateAccount(ctx, "apple", "001234.aaaa.0001", "", nil)
	if err != nil {
		t.Fatalf("repeat apple sign-in: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("повторный вход дал аккаунт %d, ждали %d", again.ID, first.ID)
	}

	// Telegram с тем же числом, что UID dieza.net, — отдельный аккаунт: пространства
	// идентификаторов разных провайдеров не пересекаются.
	uid := int64(777001)
	dz, err := srv.getOrCreateAccount(ctx, "dieza", "777001", "Владелец", &uid)
	if err != nil {
		t.Fatalf("dieza sign-in: %v", err)
	}
	tg, err := srv.getOrCreateAccount(ctx, "telegram", "777001", "Телеграм", nil)
	if err != nil {
		t.Fatalf("telegram sign-in: %v", err)
	}
	if tg.ID == dz.ID {
		t.Fatalf("Telegram id %d совпал с UID dieza.net: один аккаунт %d", uid, dz.ID)
	}
}

func TestAuthLogoutClearsSharedCookies(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	s.handleAuthLogout(rec, httptest.NewRequest(http.MethodGet, "/auth/logout", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	got := map[string]bool{}
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge >= 0 {
			t.Fatalf("cookie %s не удаляется: MaxAge=%d", c.Name, c.MaxAge)
		}
		key := c.Name
		if c.Domain != "" {
			key += "@" + c.Domain
		}
		got[key] = true
	}
	for _, want := range []string{CookieName, "sid@dieza.net", "dn_sso@dieza.net", "sid", "dn_sso"} {
		if !got[want] {
			t.Errorf("нет Set-Cookie на удаление %q (есть %v)", want, got)
		}
	}
}
