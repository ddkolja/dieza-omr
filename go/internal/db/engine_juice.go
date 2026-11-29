package db

import (
	"bytes"
	"context"
	"database/sql"
	"embed"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/go-juicedev/juice"
	"github.com/go-juicedev/juice/driver"
	sqllib "github.com/go-juicedev/juice/sql"
	_ "github.com/jackc/pgx/v5/stdlib" // database/sql-драйвер pgx
)

// queriesFS — SQL-мапперы и конфиг juice, вкомпилированные в бинарник.
//
//go:embed queries/config.xml queries/mappers/*.xml
var queriesFS embed.FS

const (
	juiceConfigPath = "queries/config.xml"
	dsnPlaceholder  = "${OMR_DATABASE_URL}"
)

func init() {
	// juice выбирает транслятор плейсхолдеров по имени источника, а pgx не встроен:
	// регистрируем тот же PostgreSQL-транслятор под именем драйвера database/sql.
	driver.Register("pgx", &driver.PostgresDriver{})
}

// Juice — слой доступа к БД на juice: подключение, пул, транзакции, bind-параметры.
// Один экземпляр на процесс; пул настраивается в queries/config.xml.
type Juice struct {
	engine *juice.Engine
}

// openJuice собирает движок из вкомпилированных мапперов; DSN подставляется в конфиг в памяти.
func openJuice(dsn string) (*Juice, error) {
	config, err := fs.ReadFile(queriesFS, juiceConfigPath)
	if err != nil {
		return nil, fmt.Errorf("read juice config: %w", err)
	}
	var escaped bytes.Buffer
	if err := xml.EscapeText(&escaped, []byte(dsn)); err != nil {
		return nil, fmt.Errorf("escape dsn: %w", err)
	}
	config = bytes.Replace(config, []byte(dsnPlaceholder), escaped.Bytes(), 1)

	fsys, err := buildQueryFS(config)
	if err != nil {
		return nil, err
	}
	engine, err := juice.NewFromFS(fsys, juiceConfigPath)
	if err != nil {
		return nil, fmt.Errorf("init juice: %w", err)
	}
	engine.Use(notFoundNormalizer{})
	return &Juice{engine: engine}, nil
}

// notFoundNormalizer превращает SQLSTATE 22P02 (некорректный UUID/число из внешнего ключа)
// в «не найдено»: чтение — sql.ErrNoRows, запись — нулевой результат без ошибки.
// Такой ключ не соответствует ни одной строке, поэтому 500 серверу отдавать нечего.
type notFoundNormalizer struct{}

func (notFoundNormalizer) QueryContext(_ *juice.StatementContext, next juice.QueryHandler) juice.QueryHandler {
	return func(ctx context.Context, query string, args ...any) (sqllib.Rows, error) {
		rows, err := next(ctx, query, args...)
		if isMalformedKey(err) {
			return nil, sql.ErrNoRows
		}
		return rows, err
	}
}

func (notFoundNormalizer) ExecContext(_ *juice.StatementContext, next juice.ExecHandler) juice.ExecHandler {
	return func(ctx context.Context, query string, args ...any) (sqllib.Result, error) {
		res, err := next(ctx, query, args...)
		if isMalformedKey(err) {
			return emptyResult{}, nil
		}
		return res, err
	}
}

// emptyResult — результат «0 строк» для нормализованного некорректного ключа.
type emptyResult struct{}

func (emptyResult) LastInsertId() (int64, error) { return 0, nil }
func (emptyResult) RowsAffected() (int64, error) { return 0, nil }

// buildQueryFS собирает FS в памяти: конфиг с подставленным DSN + все мапперы из embed.
func buildQueryFS(config []byte) (fs.FS, error) {
	mem := memFS{juiceConfigPath: config}
	entries, err := fs.ReadDir(queriesFS, "queries/mappers")
	if err != nil {
		return nil, fmt.Errorf("read mappers dir: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := "queries/mappers/" + entry.Name()
		data, err := fs.ReadFile(queriesFS, path)
		if err != nil {
			return nil, fmt.Errorf("read mapper %s: %w", path, err)
		}
		mem[path] = data
	}
	return mem, nil
}

// memFS — минимальная файловая система в памяти (Open + ReadDir для pattern-мапперов).
type memFS map[string][]byte

func (m memFS) Open(name string) (fs.File, error) {
	if data, ok := m[name]; ok {
		return &memFile{name: name, reader: bytes.NewReader(data), size: int64(len(data))}, nil
	}
	if dir, ok := m.dir(name); ok {
		return dir, nil
	}
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// dir строит каталог из ключей memFS (нужен juice: pattern-мапперы читаются через fs.ReadDir).
func (m memFS) dir(name string) (*memDir, bool) {
	prefix := name + "/"
	if name == "." {
		prefix = ""
	}
	seen := make(map[string]int64)
	for path, data := range m {
		if len(path) <= len(prefix) || path[:len(prefix)] != prefix {
			continue
		}
		rest := path[len(prefix):]
		if i := bytes.IndexByte([]byte(rest), '/'); i >= 0 {
			rest = rest[:i]
		}
		seen[rest] = int64(len(data))
	}
	if len(seen) == 0 {
		return nil, false
	}
	out := make([]fs.DirEntry, 0, len(seen))
	for entry, size := range seen {
		out = append(out, memDirEntry{name: entry, size: size})
	}
	return &memDir{name: name, entries: out}, true
}

func (m memFS) ReadDir(name string) ([]fs.DirEntry, error) {
	dir, ok := m.dir(name)
	if !ok {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrNotExist}
	}
	return dir.entries, nil
}

type memDir struct {
	name    string
	entries []fs.DirEntry
}

func (d *memDir) Stat() (fs.FileInfo, error) { return memFileInfo{name: d.name, dir: true}, nil }
func (d *memDir) Read([]byte) (int, error)   { return 0, io.EOF }
func (d *memDir) Close() error               { return nil }
func (d *memDir) ReadDir(int) ([]fs.DirEntry, error) {
	return d.entries, nil
}

type memFile struct {
	name   string
	reader *bytes.Reader
	size   int64
}

func (f *memFile) Stat() (fs.FileInfo, error) { return memFileInfo{name: f.name, size: f.size}, nil }
func (f *memFile) Read(p []byte) (int, error) { return f.reader.Read(p) }
func (f *memFile) Close() error               { return nil }

type memFileInfo struct {
	name string
	size int64
	dir  bool
}

func (i memFileInfo) Name() string       { return i.name }
func (i memFileInfo) Size() int64        { return i.size }
func (i memFileInfo) Mode() fs.FileMode  { return 0o444 }
func (i memFileInfo) ModTime() time.Time { return time.Time{} }
func (i memFileInfo) IsDir() bool        { return i.dir }
func (i memFileInfo) Sys() any           { return nil }

type memDirEntry struct {
	name string
	size int64
}

func (e memDirEntry) Name() string               { return e.name }
func (e memDirEntry) IsDir() bool                { return false }
func (e memDirEntry) Type() fs.FileMode          { return 0o444 }
func (e memDirEntry) Info() (fs.FileInfo, error) { return memFileInfo{name: e.name, size: e.size}, nil }

// Raw возвращает исполнитель для SQL, переданного строкой (переходный режим до переноса в XML).
func (j *Juice) Raw(query string) juice.Runner { return j.engine.Raw(query) }

// DB отдаёт пул database/sql (нужен только для Ping и служебных скриптов).
func (j *Juice) DB() *sql.DB { return j.engine.DB() }

// ContextTx создаёт менеджер транзакции.
func (j *Juice) ContextTx(ctx context.Context, opts *sql.TxOptions) *juice.BasicTxManager {
	return j.engine.ContextTx(ctx, opts)
}

// Close закрывает пул соединений.
func (j *Juice) Close() error { return j.engine.Close() }

// Engine возвращает движок juice (тесты мапперов).
func (j *Juice) Engine() *juice.Engine { return j.engine }

// Ping проверяет, что база отвечает.
func (j *Juice) Ping(ctx context.Context) error {
	if err := j.engine.DB().PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

var _ io.Reader = (*memFile)(nil)
