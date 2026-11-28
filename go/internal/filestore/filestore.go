// Package filestore раскладывает исходники в content-addressed хранилище:
// sources/<h[:2]>/<h[2:4]>/<sha256><ext>. Расширение нужно внешним движкам,
// которые выбирают способ чтения по имени файла.
package filestore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

const sniffLen = 16

// SniffExt определяет расширение по первым байтам файла.
func SniffExt(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("%PDF")):
		return ".pdf"
	case bytes.HasPrefix(head, []byte("\x89PNG")):
		return ".png"
	case bytes.HasPrefix(head, []byte("\xff\xd8\xff")):
		return ".jpg"
	case bytes.HasPrefix(head, []byte("II*\x00")), bytes.HasPrefix(head, []byte("MM\x00*")):
		return ".tif"
	case bytes.HasPrefix(head, []byte("RIFF")) && len(head) >= 12 && string(head[8:12]) == "WEBP":
		return ".webp"
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return ".zip"
	}
	return ""
}

// Path возвращает путь хранения для источника.
func Path(root, sha256Hex, ext string) string {
	if len(sha256Hex) < 4 {
		return filepath.Join(root, "sources", sha256Hex+ext)
	}
	return filepath.Join(root, "sources", sha256Hex[:2], sha256Hex[2:4], sha256Hex+ext)
}

// ExtFor возвращает расширение для сохраняемого файла: .omr распознаётся по
// имени (это zip с каталогами sheet#N), остальные — по сигнатуре.
func ExtFor(filename string, head []byte) string {
	if strings.EqualFold(filepath.Ext(filename), ".omr") {
		return ".omr"
	}
	return SniffExt(head)
}

// EnsureFile домигрирует файл старого формата (<sha256> без расширения) в
// <sha256><ext> и возвращает рабочий путь. Идемпотентна.
func EnsureFile(path string) (string, error) {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); ext != "" && len(base) > len(ext) {
		return path, nil // уже <sha256><ext>
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	head := make([]byte, sniffLen)
	n, _ := io.ReadFull(f, head)
	f.Close()
	ext := SniffExt(head[:n])
	if ext == "" {
		return "", fmt.Errorf("неизвестный формат файла %s", base)
	}
	target := path + ext
	if _, err := os.Stat(target); err == nil {
		return target, nil // уже мигрирован ранее
	}
	if err := os.Rename(path, target); err != nil {
		return "", fmt.Errorf("переименование %s: %w", base, err)
	}
	return target, nil
}

// execer — минимальная зависимость от БД, чтобы домиграцию можно было
// тестировать без PostgreSQL.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Ensure домигрирует файл и обновляет source_path у всех записей с тем же
// путём: один файл в хранилище может быть привязан к нескольким score разных
// аккаунтов.
func Ensure(ctx context.Context, db execer, storedPath string) (string, error) {
	next, err := EnsureFile(storedPath)
	if err != nil || next == storedPath {
		return next, err
	}
	if _, err := db.Exec(ctx,
		`UPDATE score SET source_path = $1 WHERE source_path = $2`, next, storedPath); err != nil {
		return "", fmt.Errorf("update source_path: %w", err)
	}
	return next, nil
}
