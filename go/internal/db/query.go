package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/go-juicedev/juice"
	sqllib "github.com/go-juicedev/juice/sql"
)

// Param — именованный параметр запроса: в SQL он пишется как #{name} и уходит на сервер связанным ($n).
type Param struct {
	name  string
	value any
}

// P создаёт именованный параметр. Нетипизированный nil превращается в nil-указатель:
// иначе драйвер не может вывести тип параметра, а в БД оба варианта уходят как NULL.
func P(name string, value any) Param {
	if value == nil {
		value = (*string)(nil)
	}
	return Param{name: name, value: value}
}

// paramMap собирает параметры в map для juice.
func paramMap(params []Param) juice.H {
	m := make(juice.H, len(params))
	for _, p := range params {
		m[p.name] = p.value
	}
	return m
}

// scalarRow — обёртка для statement'ов, возвращающих одну колонку v (SELECT ... AS v).
type scalarRow[T any] struct {
	V T `column:"v"`
}

// runner — общий интерфейс для обычной сессии и транзакции.
type runner interface {
	raw(sql string) juice.Runner
	manager() juice.Manager
	// execute выполняет оператор без выборки и возвращает число затронутых строк.
	execute(ctx context.Context, sql string, params []Param) (int64, error)
}

func (d *DB) manager() juice.Manager { return d.j.Engine() }

func (t *Tx) manager() juice.Manager { return t.tx }

// stmtAll выполняет statement из XML-маппера и сканирует все строки.
func stmtAll[T any](ctx context.Context, r runner, id string, params juice.H) ([]T, error) {
	out, err := juice.QueryListContext[T](ctx, r.manager(), id, params)
	if isMalformedKey(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (d *DB) raw(sql string) juice.Runner { return d.j.Raw(sql) }

func (d *DB) execute(ctx context.Context, sql string, params []Param) (int64, error) {
	res, err := d.raw(sql).Update(ctx, paramMap(params))
	if isMalformedKey(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return n, nil
}

// Tx — транзакция поверх juice.
type Tx struct {
	tx *juice.BasicTxManager
}

func (t *Tx) raw(sql string) juice.Runner { return t.tx.Raw(sql) }

func (t *Tx) execute(ctx context.Context, sql string, params []Param) (int64, error) {
	res, err := t.raw(sql).Update(ctx, paramMap(params))
	if isMalformedKey(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("rows affected: %w", err)
	}
	return n, nil
}

// InTx выполняет fn в транзакции: Commit при nil, иначе Rollback. Паника тоже откатывает транзакцию.
func (d *DB) InTx(ctx context.Context, fn func(tx *Tx) error) (err error) {
	txm := d.j.ContextTx(ctx, nil)
	if err := txm.Begin(); err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	done := false
	defer func() {
		if done {
			return
		}
		if rb := txm.Rollback(); rb != nil {
			slog.Error("rollback transaction", "err", rb)
		}
	}()
	if err = fn(&Tx{tx: txm}); err != nil {
		return err
	}
	done = true
	if c := txm.Commit(); c != nil {
		return fmt.Errorf("commit transaction: %w", c)
	}
	return nil
}

// Exec выполняет оператор и возвращает RowsAffected.
func (d *DB) Exec(ctx context.Context, sql string, params ...Param) (int64, error) {
	return d.execute(ctx, sql, params)
}

// Exec выполняет оператор внутри транзакции и возвращает RowsAffected.
func (t *Tx) Exec(ctx context.Context, sql string, params ...Param) (int64, error) {
	return t.execute(ctx, sql, params)
}

// ExecScript выполняет многооператорный SQL-скрипт без параметров (миграции тестовой схемы).
func (d *DB) ExecScript(ctx context.Context, script string) error {
	if _, err := d.j.DB().ExecContext(ctx, script); err != nil {
		return err
	}
	return nil
}

// queryAll сканирует все строки в []T (T — структура с тегами column:"...").
func queryAll[T any](ctx context.Context, r runner, sql string, params ...Param) ([]T, error) {
	rows, err := r.raw(sql).Select(ctx, paramMap(params))
	if err != nil {
		if isMalformedKey(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out, err := sqllib.List[T](rows)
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

func scalar[T any](ctx context.Context, r runner, sql string, params ...Param) (T, error) {
	type row struct {
		V T `column:"v"`
	}
	var zero T
	got, err := queryOne[row](ctx, r, sql, params...)
	if err != nil {
		return zero, err
	}
	return got.V, nil
}
