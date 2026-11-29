// Package db подключается к PostgreSQL и предоставляет доступ к данным.
package db

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	batis "github.com/gobatis/gobatis"
	"github.com/gobatis/gobatis/driver/postgres"
)

// DB — доступ к данным: единственный слой, который знает о SQL и движке запросов (gobatis поверх pgx/stdlib).
type DB struct {
	b          *batis.DB
	openAccess atomic.Bool // временный режим «распознавание открыто всем» (OMR_OPEN_ACCESS=1)
}

// SetOpenAccess включает или выключает режим, при котором право на распознавание есть у любого аккаунта.
// Данные о правах (entitlement) режим не меняет: после выключения всё работает как раньше.
func (d *DB) SetOpenAccess(on bool) { d.openAccess.Store(on) }

// Connect открывает пул соединений и проверяет, что база отвечает.
func Connect(databaseURL string) (*DB, error) {
	b, err := batis.Open(postgres.Open(databaseURL))
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	b.Logger = newQuietLogger()
	// MinConns в database/sql нет — держим 2 простаивающих соединения.
	sqlDB := b.DB()
	sqlDB.SetMaxOpenConns(20)
	sqlDB.SetMaxIdleConns(2)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = b.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return &DB{b: b}, nil
}

// Ping проверяет, что база отвечает.
func (d *DB) Ping(ctx context.Context) error {
	if err := d.b.DB().PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

func (d *DB) Close() {
	if err := d.b.Close(); err != nil {
		slog.Error("close database", "err", err)
	}
}

// Account представляет пользователя.
type Account struct {
	ID          int64      `db:"id"`
	DiezaUID    int64      `db:"dieza_uid"`
	DisplayName *string    `db:"display_name"`
	IsAdmin     bool       `db:"is_admin"`
	CreatedAt   time.Time  `db:"created_at"`
	DeletedAt   *time.Time `db:"deleted_at"`
}

const accountColumns = `id, dieza_uid, display_name, is_admin, created_at, deleted_at`

// GetAccountByDiezaUID находит пользователя по ID единого входа; ErrNotFound, если его нет.
func (d *DB) GetAccountByDiezaUID(ctx context.Context, diezaUID int64) (*Account, error) {
	return queryOne[Account](ctx, d,
		`SELECT `+accountColumns+` FROM account WHERE dieza_uid = #{uid} AND deleted_at IS NULL`,
		P("uid", diezaUID))
}

// GetAccountByID находит пользователя по ID аккаунта; ErrNotFound, если его нет.
func (d *DB) GetAccountByID(ctx context.Context, accountID int64) (*Account, error) {
	return queryOne[Account](ctx, d,
		`SELECT `+accountColumns+` FROM account WHERE id = #{id} AND deleted_at IS NULL`,
		P("id", accountID))
}

// CreateAccount создаёт нового пользователя.
func (d *DB) CreateAccount(ctx context.Context, diezaUID int64, displayName string) (*Account, error) {
	return queryOne[Account](ctx, d,
		`INSERT INTO account (dieza_uid, display_name) VALUES (#{uid}, #{name}) RETURNING `+accountColumns,
		P("uid", diezaUID), P("name", displayName))
}

// GetAccountByAPIToken находит аккаунт по sha256 токена приложения (hex); ErrNotFound, если токена нет.
func (d *DB) GetAccountByAPIToken(ctx context.Context, tokenHashHex string) (*Account, error) {
	return queryOne[Account](ctx, d,
		`SELECT a.id, a.dieza_uid, a.display_name, a.is_admin, a.created_at, a.deleted_at
		 FROM api_token t
		 JOIN account a ON a.id = t.account_id
		 WHERE t.token_hash = decode(#{hash}, 'hex') AND a.deleted_at IS NULL`,
		P("hash", tokenHashHex))
}

// TouchAPIToken отмечает время последнего использования токена.
func (d *DB) TouchAPIToken(ctx context.Context, tokenHashHex string) error {
	_, err := d.Exec(ctx, `UPDATE api_token SET last_used = now() WHERE token_hash = decode(#{hash}, 'hex')`, P("hash", tokenHashHex))
	return err
}

// SetAccountDiezaUID записывает внешний идентификатор аккаунта (вход через Apple).
func (d *DB) SetAccountDiezaUID(ctx context.Context, accountID, diezaUID int64) error {
	_, err := d.Exec(ctx, `UPDATE account SET dieza_uid = #{uid} WHERE id = #{id}`, P("id", accountID), P("uid", diezaUID))
	return err
}

// Score представляет загруженную партитуру.
type Score struct {
	ID           string     `db:"id"`
	AccountID    int64      `db:"account_id"`
	Title        string     `db:"title"`
	SourcePath   string     `db:"source_path"`
	SourceSHA256 Bytea      `db:"source_sha256"`
	PageCount    int        `db:"page_count"`
	TrainConsent bool       `db:"train_consent"`
	CreatedAt    time.Time  `db:"created_at"`
	DeletedAt    *time.Time `db:"deleted_at"`
}

// ListScores возвращает партитуры пользователя (nil, если их нет).
func (d *DB) ListScores(ctx context.Context, accountID int64, limit, offset int) ([]*Score, error) {
	rows, err := queryAll[Score](ctx, d,
		`SELECT id, account_id, title, source_path, source_sha256, page_count, train_consent, created_at, deleted_at
		 FROM score
		 WHERE account_id = #{account} AND deleted_at IS NULL
		 ORDER BY created_at DESC
		 LIMIT #{limit} OFFSET #{offset}`,
		P("account", accountID), P("limit", limit), P("offset", offset))
	if err != nil {
		return nil, err
	}
	var scores []*Score
	for i := range rows {
		scores = append(scores, &rows[i])
	}
	return scores, nil
}

// Run представляет запуск распознавания.
type Run struct {
	ID            int64      `db:"id"`
	ScoreID       string     `db:"score_id"`
	Status        string     `db:"status"`
	Pages         IntArray   `db:"pages"`
	EngineVersion string     `db:"engine_version"`
	Engine        string     `db:"engine"`
	ModelSetID    *int64     `db:"model_set_id"`
	Progress      int16      `db:"progress"`
	Error         *string    `db:"error"`
	LockedBy      *string    `db:"locked_by"`
	LockedAt      *time.Time `db:"locked_at"`
	QueuedAt      time.Time  `db:"queued_at"`
	StartedAt     *time.Time `db:"started_at"`
	FinishedAt    *time.Time `db:"finished_at"`
}

const runColumns = `id, score_id, status, pages, engine_version, engine, model_set_id, progress, error, locked_by, locked_at, queued_at, started_at, finished_at`

// Overrides — ручные переопределения паспорта партитуры (nil поле = как распозналось).
type Overrides struct {
	Time *string `json:"time,omitempty"` // размер, "3/4"
	Key  *int    `json:"key,omitempty"`  // знаки ключа, -7..7
	Clef *string `json:"clef,omitempty"` // G2, F4...
}

// EnqueueRun добавляет задачу в очередь; overrides пишутся в passport_confirmed.
func (d *DB) EnqueueRun(ctx context.Context, scoreID string, pages []int, engineVersion, engine string, overrides *Overrides) (*Run, error) {
	var passport *string // nil → NULL
	if overrides != nil && (overrides.Time != nil || overrides.Key != nil || overrides.Clef != nil) {
		raw, err := MarshalJSONParam(overrides)
		if err != nil {
			return nil, err
		}
		passport = &raw
	}
	return queryOne[Run](ctx, d,
		`INSERT INTO run (score_id, status, pages, engine_version, engine, passport_confirmed)
		 VALUES (#{score}, 'queued', #{pages}::int4[], #{version}, #{engine}, #{passport}::jsonb)
		 RETURNING `+runColumns,
		P("score", scoreID), P("pages", IntArray(pages).Literal()), P("version", engineVersion), P("engine", engine), P("passport", passport))
}

// GetRunOverrides возвращает ручные переопределения запуска (nil, если не заданы); ErrNotFound, если запуска нет.
func (d *DB) GetRunOverrides(ctx context.Context, runID int64) (*Overrides, error) {
	type row struct {
		Passport JSONText `db:"passport_confirmed"`
	}
	r, err := queryOne[row](ctx, d, `SELECT passport_confirmed FROM run WHERE id = #{id}`, P("id", runID))
	if err != nil {
		return nil, err
	}
	if r.Passport.Empty() {
		return nil, nil
	}
	var o Overrides
	if err := r.Passport.Unmarshal(&o); err != nil {
		return nil, fmt.Errorf("decode passport_confirmed of run %d: %w", runID, err)
	}
	return &o, nil
}

// DequeueRun берёт задачу из очереди (для worker); ErrNotFound, если очередь пуста.
func (d *DB) DequeueRun(ctx context.Context, workerID string) (*Run, error) {
	return queryOne[Run](ctx, d,
		`UPDATE run
		 SET status = 'running', locked_by = #{worker}, locked_at = now(), started_at = now()
		 WHERE id = (
		   SELECT id FROM run WHERE status = 'queued' ORDER BY queued_at LIMIT 1 FOR UPDATE SKIP LOCKED
		 )
		 RETURNING `+runColumns,
		P("worker", workerID))
}

// CompleteRun отмечает задачу как выполненную.
func (d *DB) CompleteRun(ctx context.Context, runID int64, status string, errMsg *string) error {
	_, err := d.Exec(ctx,
		`UPDATE run SET status = #{status}, error = #{err}, finished_at = now(), locked_by = NULL WHERE id = #{id}`,
		P("id", runID), P("status", status), P("err", errMsg))
	return err
}
