package db_test

import (
	"context"
	"os"
	"testing"
	"time"

	"dieza-omr/internal/db"

	"github.com/go-juicedev/juice"
)

// juiceAccount — пилотная структура для проверки сканирования juice (тег column).
type juiceAccount struct {
	ID          int64      `column:"id"`
	DiezaUID    int64      `column:"dieza_uid"`
	DisplayName *string    `column:"display_name"`
	IsAdmin     bool       `column:"is_admin"`
	CreatedAt   time.Time  `column:"created_at"`
	DeletedAt   *time.Time `column:"deleted_at"`
}

// TestJuiceSpike — W0: доказать, что juice работает с нашим PostgreSQL и мапперами.
func TestJuiceSpike(t *testing.T) {
	dsn := os.Getenv("OMR_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("OMR_TEST_DATABASE_URL не задан")
	}
	// Конфиг juice читает OMR_DATABASE_URL через provider=env.
	t.Setenv("OMR_DATABASE_URL", dsn)

	d, err := db.Connect(dsn)
	if err != nil {
		t.Fatalf("open juice: %v", err)
	}
	defer d.Close()

	ctx := context.Background()
	base := int64(900000) + time.Now().UnixNano()%100000
	uid, uid2, uid3 := base, base+1, base+2
	if err := d.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	// create + RETURNING
	acc, err := juice.QueryContext[juiceAccount](ctx, d.Engine(), "account.create", juice.H{
		"uid":  uid,
		"name": "spike juice",
	})
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	if acc.ID == 0 || acc.DiezaUID != uid || acc.DisplayName == nil || *acc.DisplayName != "spike juice" {
		t.Fatalf("unexpected account: %+v", acc)
	}

	// find по uid (динамическое условие <if>)
	byUID, err := juice.QueryContext[juiceAccount](ctx, d.Engine(), "account.find", juice.H{"id": nil, "uid": uid})
	if err != nil {
		t.Fatalf("find by uid: %v", err)
	}
	if byUID.ID != acc.ID {
		t.Fatalf("find by uid: got id %d, want %d", byUID.ID, acc.ID)
	}

	// find по id
	byID, err := juice.QueryContext[juiceAccount](ctx, d.Engine(), "account.find", juice.H{"id": acc.ID, "uid": nil})
	if err != nil {
		t.Fatalf("find by id: %v", err)
	}
	if byID.DiezaUID != uid {
		t.Fatalf("find by id: got uid %d", byID.DiezaUID)
	}

	// update
	if _, err := juice.ExecContext(ctx, d.Engine(), "account.set_dieza_uid", juice.H{
		"id":  acc.ID,
		"uid": uid2,
	}); err != nil {
		t.Fatalf("set dieza uid: %v", err)
	}
	updated, err := juice.QueryContext[juiceAccount](ctx, d.Engine(), "account.find", juice.H{"id": acc.ID, "uid": nil})
	if err != nil || updated.DiezaUID != uid2 {
		t.Fatalf("after update: %+v, err=%v", updated, err)
	}

	// враждебное значение не должно исполняться как SQL
	hostile := `x', chr(77)); INSERT INTO victim (v) VALUES (chr(80)); --`
	h, err := juice.QueryContext[juiceAccount](ctx, d.Engine(), "account.create", juice.H{
		"uid":  uid3,
		"name": hostile,
	})
	if err != nil {
		t.Fatalf("create hostile: %v", err)
	}
	got, err := juice.QueryContext[juiceAccount](ctx, d.Engine(), "account.find", juice.H{"id": nil, "uid": uid3})
	if err != nil {
		t.Fatalf("find hostile: %v", err)
	}
	if got.DisplayName == nil || *got.DisplayName != hostile {
		t.Fatalf("hostile value not preserved: %v", got.DisplayName)
	}
	if h.ID != got.ID {
		t.Fatalf("hostile ids differ: %d vs %d", h.ID, got.ID)
	}
}
