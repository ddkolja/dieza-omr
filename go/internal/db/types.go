package db

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Типы-посредники для PostgreSQL-специфики поверх juice (результаты spike — docs/GOBATIS-MIGRATION.md, раздел 3).
//
// Чтение: драйвер отдаёт bytea/jsonb/int4[] как string, поэтому эти типы реализуют sql.Scanner.
// Запись: срезы и []byte не передаются напрямую — значение уходит строкой с явным кастом:
// `#{p}::int4[]`, `#{p}::jsonb`, `decode(#{p}, 'hex')` (см. IntArray.Param, JSONParam, HexParam).

// ErrNotFound возвращается, когда запрос по ключу не дал строк.
// Это встроенная ошибка database/sql (juice возвращает её из QueryContext без строк),
// поэтому отдельного собственного значения не заводим.
var ErrNotFound = sql.ErrNoRows

// ErrIdentityTaken — ключ входа (provider, subject) уже привязан к другому аккаунту.
var ErrIdentityTaken = errors.New("identity already bound")

// ErrDiezaUIDTaken — dieza_uid уже занят строкой в account (активной или удалённой).
var ErrDiezaUIDTaken = errors.New("dieza_uid already exists")

// IntArray — колонка int4[] как []int. Пустой и NULL-массив читаются как nil/пустой срез.
type IntArray []int

// Scan читает текстовый литерал массива вида {1,2,3}.
func (a *IntArray) Scan(src any) error {
	var s string
	switch v := src.(type) {
	case nil:
		*a = nil
		return nil
	case string:
		s = v
	case []byte:
		s = string(v)
	default:
		return fmt.Errorf("db.IntArray: unsupported scan type %T", src)
	}
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '{' || s[len(s)-1] != '}' {
		return fmt.Errorf("db.IntArray: malformed array literal %q", s)
	}
	body := s[1 : len(s)-1]
	out := make([]int, 0, strings.Count(body, ",")+1)
	if body != "" {
		for _, part := range strings.Split(body, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				return fmt.Errorf("db.IntArray: element %q: %w", part, err)
			}
			out = append(out, n)
		}
	}
	*a = out
	return nil
}

// Literal возвращает текстовый литерал PostgreSQL для передачи параметром с кастом ::int4[].
func (a IntArray) Literal() string {
	parts := make([]string, len(a))
	for i, v := range a {
		parts[i] = strconv.Itoa(v)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// Bytea — колонка bytea как []byte.
type Bytea []byte

// Scan принимает сырые байты, которые драйвер отдаёт как string или []byte.
func (b *Bytea) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*b = nil
	case string:
		*b = []byte(v)
	case []byte:
		*b = append((*b)[:0:0], v...)
	default:
		return fmt.Errorf("db.Bytea: unsupported scan type %T", src)
	}
	return nil
}

// Hex возвращает hex-строку для параметра `decode(#{p}, 'hex')`.
func (b Bytea) Hex() string { return fmt.Sprintf("%x", []byte(b)) }

// JSONText — колонка jsonb как текст JSON (NULL читается как пустая строка).
type JSONText string

// Scan принимает jsonb, который драйвер отдаёт как string или []byte.
func (j *JSONText) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*j = ""
	case string:
		*j = JSONText(v)
	case []byte:
		*j = JSONText(v)
	default:
		return fmt.Errorf("db.JSONText: unsupported scan type %T", src)
	}
	return nil
}

// Value нужен, чтобы тип можно было передавать как параметр: строка + каст ::jsonb в SQL.
func (j JSONText) Value() (driver.Value, error) {
	if j == "" {
		return nil, nil
	}
	return string(j), nil
}

// Unmarshal разбирает JSON в v. Пустое значение (NULL) — ошибка вызывающей стороны, её проверяют по Empty.
func (j JSONText) Unmarshal(v any) error { return json.Unmarshal([]byte(j), v) }

// Empty сообщает, что в колонке был NULL.
func (j JSONText) Empty() bool { return j == "" }

// MarshalJSONParam кодирует значение в JSON-строку для параметра `#{p}::jsonb`.
// nil-указатель и nil-интерфейс дают пустую строку: передавайте её через NullString.
func MarshalJSONParam(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("marshal json param: %w", err)
	}
	return string(b), nil
}
