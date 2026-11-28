// Package dbtest готовит изолированную схему в dieza_omr_test для
// интеграционных тестов и удаляет её после прогона.
package dbtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dieza-omr/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"

	"net/url"
)

// Open подключается к OMR_TEST_DATABASE_URL, создаёт одноразовую схему,
// применяет миграции и возвращает пул, смотрящий в эту схему.
// Без переменной тест пропускается.
func Open(t *testing.T) *db.DB {
	t.Helper()
	raw := os.Getenv("OMR_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("set OMR_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgres" && u.Scheme != "postgresql" || u.Path != "/dieza_omr_test" || u.Query().Has("dbname") || u.Query().Has("service") {
		t.Fatalf("OMR_TEST_DATABASE_URL must be a PostgreSQL URL for dieza_omr_test, got %q", u.Redacted())
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil || cfg.ConnConfig.Database != "dieza_omr_test" {
		t.Fatal("invalid test database configuration")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := db.Connect(raw)
	if err != nil {
		t.Fatalf("cannot connect to dieza_omr_test: %v", err)
	}
	t.Cleanup(admin.Close)
	var dbName string
	if err := admin.Pool().QueryRow(ctx, `SELECT current_database()`).Scan(&dbName); err != nil || dbName != "dieza_omr_test" {
		t.Fatal("refusing to migrate outside dieza_omr_test")
	}

	schema := fmt.Sprintf("omr_dbtest_%x", randomBytes(t, 16))
	if _, err := admin.Pool().Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Pool().Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("clean test schema: %v", err)
		}
	})

	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	d, err := db.Connect(u.String())
	if err != nil {
		t.Fatal("cannot connect to isolated test schema")
	}
	t.Cleanup(d.Close)

	var active string
	if err := d.Pool().QueryRow(ctx, `SELECT current_schema()`).Scan(&active); err != nil || active != schema {
		t.Fatal("refusing to migrate outside the disposable test schema")
	}
	files, err := filepath.Glob(filepath.Join(repoRoot(), "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("find migrations: %v", err)
	}
	for _, path := range files {
		sql, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Pool().Exec(ctx, string(sql)); err != nil {
			t.Fatalf("migration %s: %v", path, err)
		}
	}
	return d
}

// Account создаёт аккаунт с заданным dieza_uid.
func Account(t *testing.T, d *db.DB, uid int64) *db.Account {
	t.Helper()
	a, err := d.CreateAccount(context.Background(), uid, "dbtest")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Score вставляет запись score с указанным путём источника и возвращает её id.
func Score(t *testing.T, d *db.DB, accountID int64, title, sourcePath string) string {
	t.Helper()
	digest := sha256.Sum256([]byte(sourcePath))
	var id string
	if err := d.Pool().QueryRow(context.Background(),
		`INSERT INTO score (account_id, title, source_path, source_sha256, page_count, train_consent)
		 VALUES ($1, $2, $3, $4, 1, false) RETURNING id`,
		accountID, title, sourcePath, digest[:]).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func repoRoot() string { return "../../.." }

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}
