// Package db подключается к PostgreSQL и предоставляет доступ к данным.
package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type DB struct {
	pool *pgxpool.Pool
}

func Connect(databaseURL string) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}

	cfg.MaxConns = 20
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}

	// Проверка подключения
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return &DB{pool: pool}, nil
}

func (d *DB) Close() {
	d.pool.Close()
}

func (d *DB) Pool() *pgxpool.Pool {
	return d.pool
}

// Account представляет пользователя.
type Account struct {
	ID          int64
	DiezaUID    int64
	DisplayName *string
	IsAdmin     bool
	CreatedAt   time.Time
	DeletedAt   *time.Time
}

// GetAccountByDiezaUID находит пользователя по ID единого входа.
func (d *DB) GetAccountByDiezaUID(ctx context.Context, diezaUID int64) (*Account, error) {
	var a Account
	err := d.pool.QueryRow(ctx,
		`SELECT id, dieza_uid, display_name, is_admin, created_at, deleted_at
		 FROM account WHERE dieza_uid = $1 AND deleted_at IS NULL`,
		diezaUID).Scan(&a.ID, &a.DiezaUID, &a.DisplayName, &a.IsAdmin, &a.CreatedAt, &a.DeletedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// GetAccountByID находит пользователя по ID аккаунта.
func (d *DB) GetAccountByID(ctx context.Context, accountID int64) (*Account, error) {
	var a Account
	err := d.pool.QueryRow(ctx,
		`SELECT id, dieza_uid, display_name, is_admin, created_at, deleted_at
		 FROM account WHERE id = $1 AND deleted_at IS NULL`,
		accountID).Scan(&a.ID, &a.DiezaUID, &a.DisplayName, &a.IsAdmin, &a.CreatedAt, &a.DeletedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// CreateAccount создаёт нового пользователя.
func (d *DB) CreateAccount(ctx context.Context, diezaUID int64, displayName string) (*Account, error) {
	var a Account
	err := d.pool.QueryRow(ctx,
		`INSERT INTO account (dieza_uid, display_name)
		 VALUES ($1, $2)
		 RETURNING id, dieza_uid, display_name, is_admin, created_at, deleted_at`,
		diezaUID, displayName).Scan(&a.ID, &a.DiezaUID, &a.DisplayName, &a.IsAdmin, &a.CreatedAt, &a.DeletedAt)
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// Score представляет загруженную партитуру.
type Score struct {
	ID           string
	AccountID    int64
	Title        string
	SourcePath   string
	SourceSHA256 []byte
	PageCount    int
	TrainConsent bool
	CreatedAt    time.Time
	DeletedAt    *time.Time
}

// ListScores возвращает партитуры пользователя.
func (d *DB) ListScores(ctx context.Context, accountID int64, limit, offset int) ([]*Score, error) {
	rows, err := d.pool.Query(ctx,
		`SELECT id, account_id, title, source_path, source_sha256, page_count, train_consent, created_at, deleted_at
		 FROM score
		 WHERE account_id = $1 AND deleted_at IS NULL
		 ORDER BY created_at DESC
		 LIMIT $2 OFFSET $3`,
		accountID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var scores []*Score
	for rows.Next() {
		s := &Score{}
		if err := rows.Scan(&s.ID, &s.AccountID, &s.Title, &s.SourcePath, &s.SourceSHA256, &s.PageCount, &s.TrainConsent, &s.CreatedAt, &s.DeletedAt); err != nil {
			return nil, err
		}
		scores = append(scores, s)
	}
	return scores, nil
}

// Run представляет запуск распознавания.
type Run struct {
	ID            int64
	ScoreID       string
	Status        string
	Pages         []int
	EngineVersion string
	Engine        string
	ModelSetID    *int64
	Progress      int16
	Error         *string
	LockedBy      *string
	LockedAt      *time.Time
	QueuedAt      time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
}

// Overrides — ручные переопределения паспорта партитуры (nil поле = как распозналось).
type Overrides struct {
	Time *string `json:"time,omitempty"` // размер, "3/4"
	Key  *int    `json:"key,omitempty"`  // знаки ключа, -7..7
	Clef *string `json:"clef,omitempty"` // G2, F4...
}

// EnqueueRun добавляет задачу в очередь; overrides пишутся в passport_confirmed.
func (d *DB) EnqueueRun(ctx context.Context, scoreID string, pages []int, engineVersion, engine string, overrides *Overrides) (*Run, error) {
	var passport any
	if overrides != nil && (overrides.Time != nil || overrides.Key != nil || overrides.Clef != nil) {
		passport = overrides
	}
	var r Run
	err := d.pool.QueryRow(ctx,
		`INSERT INTO run (score_id, status, pages, engine_version, engine, passport_confirmed)
		 VALUES ($1, 'queued', $2, $3, $4, $5)
		 RETURNING id, score_id, status, pages, engine_version, engine, model_set_id, progress, error, locked_by, locked_at, queued_at, started_at, finished_at`,
		scoreID, pages, engineVersion, engine, passport).Scan(&r.ID, &r.ScoreID, &r.Status, &r.Pages, &r.EngineVersion, &r.Engine, &r.ModelSetID, &r.Progress, &r.Error, &r.LockedBy, &r.LockedAt, &r.QueuedAt, &r.StartedAt, &r.FinishedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// GetRunOverrides возвращает ручные переопределения запуска.
func (d *DB) GetRunOverrides(ctx context.Context, runID int64) (*Overrides, error) {
	var raw []byte
	err := d.pool.QueryRow(ctx,
		`SELECT passport_confirmed FROM run WHERE id = $1`, runID).Scan(&raw)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var o Overrides
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	return &o, nil
}

// DequeueRun берёт задачу из очереди (для worker).
func (d *DB) DequeueRun(ctx context.Context, workerID string) (*Run, error) {
	var r Run
	err := d.pool.QueryRow(ctx,
		`UPDATE run
		 SET status = 'running', locked_by = $1, locked_at = now(), started_at = now()
		 WHERE id = (
		   SELECT id FROM run WHERE status = 'queued' ORDER BY queued_at LIMIT 1 FOR UPDATE SKIP LOCKED
		 )
		 RETURNING id, score_id, status, pages, engine_version, engine, model_set_id, progress, error, locked_by, locked_at, queued_at, started_at, finished_at`,
		workerID).Scan(&r.ID, &r.ScoreID, &r.Status, &r.Pages, &r.EngineVersion, &r.Engine, &r.ModelSetID, &r.Progress, &r.Error, &r.LockedBy, &r.LockedAt, &r.QueuedAt, &r.StartedAt, &r.FinishedAt)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// CompleteRun отмечает задачу как выполненную.
func (d *DB) CompleteRun(ctx context.Context, runID int64, status string, errMsg *string) error {
	_, err := d.pool.Exec(ctx,
		`UPDATE run SET status = $2, error = $3, finished_at = now(), locked_by = NULL
		 WHERE id = $1`,
		runID, status, errMsg)
	return err
}
