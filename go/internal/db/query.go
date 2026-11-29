package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"

	batis "github.com/gobatis/gobatis"
	"github.com/gobatis/gobatis/logger"
)

// Param — именованный параметр запроса: в SQL он пишется как #{name} и уходит на сервер связанным ($n).
type Param = batis.NameValue

// P создаёт именованный параметр. Нетипизированный nil превращается в nil-указатель:
// gobatis не умеет связывать «пустой» reflect.Value, а в БД оба варианта уходят как NULL.
func P(name string, value any) Param {
	if value == nil {
		value = (*string)(nil)
	}
	return batis.Param(name, value)
}

// runner — общий интерфейс для обычной сессии и транзакции.
type runner interface {
	session(ctx context.Context) *batis.DB
	// execute выполняет оператор без выборки; число строк — RowsAffected для DB
	// и число строк RETURNING для Tx (tx.Exec в gobatis коммитит транзакцию, см. Tx.execute).
	execute(ctx context.Context, sql string, params []Param) (int64, error)
}

func (d *DB) session(ctx context.Context) *batis.DB { return d.b.WithContext(ctx) }

func (d *DB) execute(ctx context.Context, sql string, params []Param) (int64, error) {
	r := d.b.WithContext(ctx).Exec(sql, params...)
	if isMalformedKey(r.Error) {
		return 0, nil
	}
	if r.Error != nil {
		return 0, r.Error
	}
	n, err := r.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return n, nil
}

// Tx — транзакция. Записи внутри неё идут через Query (а не Exec): Exec в gobatis сам делает Commit.
type Tx struct{ b *batis.DB }

func (t *Tx) session(ctx context.Context) *batis.DB { return t.b.WithContext(ctx) }

func (t *Tx) execute(ctx context.Context, sql string, params []Param) (int64, error) {
	var sink []struct{}
	r := t.b.WithContext(ctx).Query(sql, params...).Scan(&sink)
	if isMalformedKey(r.Error) {
		return 0, nil
	}
	if r.Error != nil {
		return 0, r.Error
	}
	return int64(len(sink)), nil
}

// InTx выполняет fn в транзакции: Commit при nil, иначе Rollback. Паника тоже откатывает транзакцию.
func (d *DB) InTx(ctx context.Context, fn func(tx *Tx) error) (err error) {
	tx := d.b.WithContext(ctx).Begin()
	if tx.Error != nil {
		return fmt.Errorf("begin transaction: %w", tx.Error)
	}
	done := false
	defer func() {
		if done {
			return
		}
		if rb := tx.Rollback(); rb.Error != nil {
			slog.Error("rollback transaction", "err", rb.Error)
		}
	}()
	if err = fn(&Tx{b: tx}); err != nil {
		return err
	}
	done = true
	if c := tx.Commit(); c.Error != nil {
		return fmt.Errorf("commit transaction: %w", c.Error)
	}
	return nil
}

// Exec выполняет оператор и возвращает RowsAffected (в Tx — число строк RETURNING).
func (d *DB) Exec(ctx context.Context, sql string, params ...Param) (int64, error) {
	return d.execute(ctx, sql, params)
}

// Exec выполняет оператор внутри транзакции; возвращает число строк RETURNING.
func (t *Tx) Exec(ctx context.Context, sql string, params ...Param) (int64, error) {
	return t.execute(ctx, sql, params)
}

// ExecScript выполняет многооператорный SQL-скрипт без параметров (миграции тестовой схемы).
func (d *DB) ExecScript(ctx context.Context, script string) error {
	if _, err := d.b.DB().ExecContext(ctx, script); err != nil {
		return err
	}
	return nil
}

// queryAll сканирует все строки в []T (T — структура с тегами db:"column").
func queryAll[T any](ctx context.Context, r runner, sql string, params ...Param) ([]T, error) {
	var out []T
	err := r.session(ctx).Query(sql, params...).Scan(&out).Error
	if isMalformedKey(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// isMalformedKey: SQLSTATE 22P02 (invalid_text_representation) — на практике некорректный UUID из URL.
// Такой ключ не соответствует ни одной строке, поэтому чтение даёт пустой результат (→ ErrNotFound),
// а запись — 0 затронутых строк, а не ошибку сервера.
func isMalformedKey(err error) bool {
	var st interface{ SQLState() string }
	return errors.As(err, &st) && st.SQLState() == "22P02"
}

// queryOne возвращает первую строку или ErrNotFound.
func queryOne[T any](ctx context.Context, r runner, sql string, params ...Param) (*T, error) {
	rows, err := queryAll[T](ctx, r, sql, params...)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// Query — экспортируемый вариант queryAll для тестовых помощников.
func Query[T any](ctx context.Context, d *DB, sql string, params ...Param) ([]T, error) {
	return queryAll[T](ctx, d, sql, params...)
}

// Scalar читает колонку v первой строки (запрос обязан назвать колонку v); ErrNotFound при пустом результате.
func Scalar[T any](ctx context.Context, d *DB, sql string, params ...Param) (T, error) {
	return scalar[T](ctx, d, sql, params...)
}

// ScalarTx — Scalar внутри транзакции.
func ScalarTx[T any](ctx context.Context, tx *Tx, sql string, params ...Param) (T, error) {
	return scalar[T](ctx, tx, sql, params...)
}

func scalar[T any](ctx context.Context, r runner, sql string, params ...Param) (T, error) {
	type row struct {
		V T `db:"v"`
	}
	var zero T
	got, err := queryOne[row](ctx, r, sql, params...)
	if err != nil {
		return zero, err
	}
	return got.V, nil
}

// quietLogger не печатает значения параметров (в них бывают токены и промокоды):
// ошибки возвращаются вызывающему, а не пишутся в stdout.
type quietLogger struct{ explain logger.Logger }

func newQuietLogger() logger.Logger { return quietLogger{explain: logger.Default} }

func (quietLogger) Debugf(string, ...any) {}
func (quietLogger) Infof(string, ...any)  {}
func (quietLogger) Warnf(string, ...any)  {}
func (quietLogger) Errorf(format string, a ...any) {
	slog.Error(fmt.Sprintf(format, a...))
}
func (quietLogger) Trace(string, string, bool, error, *logger.SQLTrace) {}
func (q quietLogger) Explain(rv reflect.Value, escaper string) (string, error) {
	return q.explain.Explain(rv, escaper)
}
