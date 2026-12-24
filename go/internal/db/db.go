// Package db подключается к PostgreSQL и предоставляет доступ к данным.
package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/go-juicedev/juice"
)

// DB — доступ к данным: единственный слой, который знает о SQL и движке запросов (juice поверх pgx/stdlib).
type DB struct {
	j          *Juice
	openAccess atomic.Bool // временный режим «распознавание открыто всем» (OMR_OPEN_ACCESS=1)
}

// SetOpenAccess включает или выключает режим, при котором право на распознавание есть у любого аккаунта.
// Данные о правах (entitlement) режим не меняет: после выключения всё работает как раньше.
func (d *DB) SetOpenAccess(on bool) { d.openAccess.Store(on) }

// Connect открывает пул соединений и проверяет, что база отвечает.
func Connect(databaseURL string) (*DB, error) {
	j, err := openJuice(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := j.Ping(ctx); err != nil {
		// Best-effort close on failed initial ping.
		_ = j.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	return &DB{j: j}, nil
}

// Ping проверяет, что база отвечает.
func (d *DB) Ping(ctx context.Context) error {
	return d.j.Ping(ctx)
}

func (d *DB) Close() {
	if err := d.j.Close(); err != nil {
		slog.Error("close database", "err", err)
	}
}

// Engine отдаёт движок juice (тесты мапперов).
func (d *DB) Engine() *juice.Engine { return d.j.Engine() }

// Account представляет пользователя.
type Account struct {
	ID          int64      `column:"id"`
	DiezaUID    int64      `column:"dieza_uid"`
	DisplayName *string    `column:"display_name"`
	IsAdmin     bool       `column:"is_admin"`
	CreatedAt   time.Time  `column:"created_at"`
	DeletedAt   *time.Time `column:"deleted_at"`
}

// GetAccountByDiezaUID находит пользователя по ID единого входа; ErrNotFound, если его нет.
func (d *DB) GetAccountByDiezaUID(ctx context.Context, diezaUID int64) (*Account, error) {
	account, err := juice.QueryContext[Account](ctx, d.j.Engine(), "account.find", juice.H{"id": nil, "uid": diezaUID})
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// GetAccountByID находит пользователя по ID аккаунта; ErrNotFound, если его нет.
func (d *DB) GetAccountByID(ctx context.Context, accountID int64) (*Account, error) {
	account, err := juice.QueryContext[Account](ctx, d.j.Engine(), "account.find", juice.H{"id": accountID, "uid": nil})
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// CreateAccount создаёт нового пользователя.
func (d *DB) CreateAccount(ctx context.Context, diezaUID int64, displayName string) (*Account, error) {
	account, err := juice.QueryContext[Account](ctx, d.j.Engine(), "account.create", juice.H{"uid": diezaUID, "name": displayName})
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// GetAccountByAPIToken находит аккаунт по sha256 токена приложения (hex); ErrNotFound, если токена нет.
func (d *DB) GetAccountByAPIToken(ctx context.Context, tokenHashHex string) (*Account, error) {
	account, err := juice.QueryContext[Account](ctx, d.j.Engine(), "account.by_api_token", juice.H{"hash": tokenHashHex})
	if isMalformedKey(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// TouchAPIToken отмечает время последнего использования токена.
func (d *DB) TouchAPIToken(ctx context.Context, tokenHashHex string) error {
	_, err := juice.ExecContext(ctx, d.j.Engine(), "account.touch_api_token", juice.H{"hash": tokenHashHex})
	return err
}

// GetAccountByIdentity находит аккаунт по ключу входа (provider, subject); ErrNotFound, если его нет.
func (d *DB) GetAccountByIdentity(ctx context.Context, provider, subject string) (*Account, error) {
	account, err := juice.QueryContext[Account](ctx, d.j.Engine(), "account.find_identity",
		juice.H{"provider": provider, "subject": subject})
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// ListIdentityProviders возвращает уникальные провайдеры входа аккаунта в алфавитном порядке.
func (d *DB) ListIdentityProviders(ctx context.Context, accountID int64) ([]string, error) {
	rows, err := juice.QueryListContext[struct {
		Provider string `column:"provider"`
	}](ctx, d.j.Engine(), "account.list_identity_providers", juice.H{"accountID": accountID})
	if err != nil {
		return nil, fmt.Errorf("list identity providers: %w", err)
	}
	providers := make([]string, len(rows))
	for i, r := range rows {
		providers[i] = r.Provider
	}
	return providers, nil
}

// GetAccountByVerifiedEmail находит аккаунт, у которого есть идентичность с этой подтверждённой почтой
// (email приводится вызывающим к нижнему регистру); ErrNotFound, если такого нет.
func (d *DB) GetAccountByVerifiedEmail(ctx context.Context, email string) (*Account, error) {
	account, err := juice.QueryContext[Account](ctx, d.j.Engine(), "account.find_identity_email", juice.H{"email": email})
	if err != nil {
		return nil, err
	}
	return &account, nil
}

// BindIdentity привязывает ключ входа к существующему аккаунту. false — ключ или пара
// (аккаунт, провайдер) уже заняты; вызывающий перечитывает аккаунт через GetAccountByIdentity.
func (d *DB) BindIdentity(ctx context.Context, accountID int64, provider, subject string) (bool, error) {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "account.bind_identity",
		juice.H{"account": accountID, "provider": provider, "subject": subject})
	if err != nil {
		return false, fmt.Errorf("bind identity %s: %w", provider, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("bind identity %s: %w", provider, err)
	}
	return n > 0, nil
}

// UpdateIdentity записывает почту и признак её подтверждения у идентичности и обновляет last_login.
// Пустой email не затирает сохранённую почту и email_verified (access-токен без email не должен их обнулять).
func (d *DB) UpdateIdentity(ctx context.Context, provider, subject, email string, verified bool) error {
	_, err := juice.ExecContext(ctx, d.j.Engine(), "account.update_identity",
		juice.H{"provider": provider, "subject": subject, "email": email, "verified": verified})
	return err
}

func isUniqueViolation(err error) bool {
	var st interface{ SQLState() string }
	return errors.As(err, &st) && st.SQLState() == "23505"
}

// ReleaseDeletedDiezaUID очищает dieza_uid у мягко удалённого аккаунта, чтобы повторный вход не падал по UNIQUE(dieza_uid).
func (d *DB) ReleaseDeletedDiezaUID(ctx context.Context, diezaUID int64) (bool, error) {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "account.release_deleted_uid", juice.H{"uid": diezaUID})
	if err != nil {
		return false, fmt.Errorf("release deleted dieza_uid: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("release deleted dieza_uid rows: %w", err)
	}
	return n > 0, nil
}

// DeleteAccount мягко удаляет аккаунт и его партитуры, отменяет активные запуски и очищает ключи входа.
func (d *DB) DeleteAccount(ctx context.Context, accountID int64) error {
	return d.InTx(ctx, func(tx *Tx) error {
		if _, err := juice.ExecContext(ctx, tx.tx, "account.cancel_account_runs", juice.H{"account": accountID}); err != nil {
			return fmt.Errorf("cancel account runs: %w", err)
		}
		if _, err := juice.ExecContext(ctx, tx.tx, "account.soft_delete_account_scores", juice.H{"account": accountID}); err != nil {
			return fmt.Errorf("delete account scores: %w", err)
		}
		if _, err := juice.ExecContext(ctx, tx.tx, "account.delete_api_tokens", juice.H{"account": accountID}); err != nil {
			return fmt.Errorf("delete account tokens: %w", err)
		}
		if _, err := juice.ExecContext(ctx, tx.tx, "account.delete_identities", juice.H{"account": accountID}); err != nil {
			return fmt.Errorf("delete account identities: %w", err)
		}
		res, err := juice.ExecContext(ctx, tx.tx, "account.soft_delete", juice.H{"id": accountID})
		if err != nil {
			return fmt.Errorf("soft delete account: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("soft delete account rows: %w", err)
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// CreateAccountWithIdentity создаёт аккаунт и привязывает к нему ключ входа в одной транзакции.
// diezaUID передаётся только для единого входа dieza.net; для Apple/Telegram — nil.
// При гонке (ключ уже занят) транзакция откатывается вместе с созданным аккаунтом и
// возвращается ErrIdentityTaken — вызывающий перечитывает аккаунт через GetAccountByIdentity.
// При конфликте по UNIQUE(dieza_uid) возвращается ErrDiezaUIDTaken.
func (d *DB) CreateAccountWithIdentity(ctx context.Context, provider, subject string, diezaUID *int64, displayName string) (*Account, error) {
	var created *Account
	err := d.InTx(ctx, func(tx *Tx) error {
		account, err := juice.QueryContext[Account](ctx, tx.tx, "account.create",
			juice.H{"uid": diezaUID, "name": displayName})
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("create account: %w: %w", ErrDiezaUIDTaken, err)
			}
			return fmt.Errorf("create account: %w", err)
		}
		res, err := juice.ExecContext(ctx, tx.tx, "account.bind_identity",
			juice.H{"account": account.ID, "provider": provider, "subject": subject})
		if err != nil {
			return fmt.Errorf("bind identity %s: %w", provider, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("bind identity %s: %w", provider, err)
		}
		if n == 0 {
			return ErrIdentityTaken
		}
		created = &account
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// Score представляет загруженную партитуру.
type Score struct {
	ID           string     `column:"id"`
	AccountID    int64      `column:"account_id"`
	Title        string     `column:"title"`
	SourcePath   string     `column:"source_path"`
	SourceSHA256 Bytea      `column:"source_sha256"`
	PageCount    int        `column:"page_count"`
	TrainConsent bool       `column:"train_consent"`
	CreatedAt    time.Time  `column:"created_at"`
	DeletedAt    *time.Time `column:"deleted_at"`
	Composer     *string    `column:"composer" json:"-"`
	Lyricist     *string    `column:"lyricist" json:"-"`
	Tempo        *string    `column:"tempo" json:"-"`
}

// ListScores возвращает партитуры пользователя (nil, если их нет).
func (d *DB) ListScores(ctx context.Context, accountID int64, limit, offset int) ([]*Score, error) {
	rows, err := juice.QueryListContext[Score](ctx, d.j.Engine(), "scores.list", juice.H{
		"account": accountID,
		"limit":   limit,
		"offset":  offset,
	})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	scores := make([]*Score, len(rows))
	for i := range rows {
		scores[i] = &rows[i]
	}
	return scores, nil
}

// Run представляет запуск распознавания.
type Run struct {
	ID            int64      `column:"id"`
	ScoreID       string     `column:"score_id"`
	Status        string     `column:"status"`
	Pages         IntArray   `column:"pages"`
	EngineVersion string     `column:"engine_version"`
	Engine        string     `column:"engine"`
	ModelSetID    *int64     `column:"model_set_id"`
	Progress      int16      `column:"progress"`
	Error         *string    `column:"error"`
	LockedBy      *string    `column:"locked_by"`
	LockedAt      *time.Time `column:"locked_at"`
	QueuedAt      time.Time  `column:"queued_at"`
	StartedAt     *time.Time `column:"started_at"`
	FinishedAt    *time.Time `column:"finished_at"`
}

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
	run, err := juice.QueryContext[Run](ctx, d.j.Engine(), "runs.enqueue", juice.H{
		"score":    scoreID,
		"pages":    IntArray(pages).Literal(),
		"version":  engineVersion,
		"engine":   engine,
		"passport": passport,
	})
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// GetRunOverrides возвращает ручные переопределения запуска (nil, если не заданы); ErrNotFound, если запуска нет.
func (d *DB) GetRunOverrides(ctx context.Context, runID int64) (*Overrides, error) {
	type row struct {
		Passport JSONText `column:"passport_confirmed"`
	}
	r, err := juice.QueryContext[row](ctx, d.j.Engine(), "runs.overrides", juice.H{"id": runID})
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

// RunLockTTL — сколько минут задача может висеть в running без обновления прогресса, прежде чем
// считается брошенной упавшим worker и возвращается в очередь при следующем dequeue.
// Блокировка обновляется (locked_at = now()) при каждом сохранении прогресса (SetRunProgress),
// поэтому TTL короткий: одна страница распознаётся около минуты.
const RunLockTTL = 5 * time.Minute

// ReclaimStaleRuns возвращает в очередь running-задачи, чей locked_at старше olderThan,
// и отдаёт число возвращённых задач. Задачи без locked_at не трогаются.
func (d *DB) ReclaimStaleRuns(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := juice.ExecContext(ctx, d.j.Engine(), "runs.reclaim_stale", juice.H{"cutoff": olderThan.UTC()})
	if err != nil {
		return 0, fmt.Errorf("reclaim stale runs: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("reclaim stale runs: %w", err)
	}
	return n, nil
}

// DequeueRun берёт задачу из очереди (для worker); ErrNotFound, если очередь пуста.
// Прежде чем брать queued-задачу, возвращает в очередь брошенные running-задачи (старше RunLockTTL).
func (d *DB) DequeueRun(ctx context.Context, workerID string) (*Run, error) {
	if _, err := d.ReclaimStaleRuns(ctx, time.Now().Add(-RunLockTTL)); err != nil {
		return nil, err
	}
	run, err := juice.QueryContext[Run](ctx, d.j.Engine(), "runs.dequeue", juice.H{"worker": workerID})
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// CompleteRun отмечает задачу как выполненную.
func (d *DB) CompleteRun(ctx context.Context, runID int64, status string, errMsg *string) error {
	_, err := juice.ExecContext(ctx, d.j.Engine(), "runs.complete", juice.H{"id": runID, "status": status, "err": errMsg})
	return err
}
