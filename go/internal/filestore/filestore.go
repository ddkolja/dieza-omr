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

// TargetPath возвращает путь, в который должен быть переименован файл
// старого формата (<sha256> без расширения). rename=false означает, что файл
// уже в нужном виде. На диске ничего не меняет — используется для -dry-run.
func TargetPath(path string) (target string, rename bool, err error) {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); ext != "" && len(base) > len(ext) {
		return path, false, nil // уже <sha256><ext>
	}
	ext, err := detectExt(path)
	if err != nil {
		return "", false, err
	}
	if ext == "" {
		return "", false, fmt.Errorf("неизвестный формат файла %s", base)
	}
	target = path + ext
	if _, err := os.Stat(target); err == nil {
		return target, false, nil // уже мигрирован ранее
	}
	return target, true, nil
}

// detectExt читает первые байты файла и определяет расширение.
func detectExt(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, sniffLen)
	// Short files return ErrUnexpectedEOF; SniffExt handles the partial prefix safely.
	n, _ := io.ReadFull(f, head)
	return SniffExt(head[:n]), nil
}

// IsPDFByMagic определяет, является ли файл PDF по магическим байтам "%PDF-".
func IsPDFByMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [5]byte
	if _, err := io.ReadFull(f, buf[:]); err != nil {
		return false
	}
	return string(buf[:]) == "%PDF-"
}

// CopyFile копирует файл средствами os/io — без внешней утилиты cp.
func CopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		// Best-effort close on copy failure; preserve original copy error.
		_ = out.Close()
		return err
	}
	return out.Close()
}

// EnsureFile домигрирует файл старого формата (<sha256> без расширения) в
// <sha256><ext> и возвращает рабочий путь. Идемпотентна.
func EnsureFile(path string) (string, error) {
	target, rename, err := TargetPath(path)
	if err != nil || !rename {
		return target, err
	}
	if err := os.Rename(path, target); err != nil {
		return "", fmt.Errorf("переименование %s: %w", filepath.Base(path), err)
	}
	return target, nil
}

// Migrate прогоняет пути источников через Ensure. При dry=true только печатает
// план. Возвращает число переименованных, неизменённых и неудачных файлов;
// проход не прерывается на первой ошибке.
func Migrate(ctx context.Context, db SourceRepointer, paths []string, dry bool, out io.Writer) (migrated, unchanged, failed int) {
	for _, path := range paths {
		if ctx.Err() != nil {
			return migrated, unchanged, failed
		}
		if dry {
			target, rename, err := TargetPath(path)
			switch {
			case err != nil:
				failed++
				fmt.Fprintf(out, "ERROR %s: %v\n", path, err)
			case rename:
				migrated++
				fmt.Fprintf(out, "%s -> %s\n", path, target)
			default:
				unchanged++
			}
			continue
		}
		next, err := Ensure(ctx, db, path)
		switch {
		case err != nil:
			failed++
			fmt.Fprintf(out, "ERROR %s: %v\n", path, err)
		case next != path:
			migrated++
			fmt.Fprintf(out, "%s -> %s\n", path, next)
		default:
			unchanged++
		}
	}
	return migrated, unchanged, failed
}

// SourceRepointer — минимальная зависимость от БД, чтобы домиграцию можно было
// тестировать без PostgreSQL и не привязывать пакет к движку запросов.
type SourceRepointer interface {
	// RepointScoreSource заменяет source_path у всех записей с путём oldPath.
	RepointScoreSource(ctx context.Context, oldPath, newPath string) error
}

// Ensure домигрирует файл и обновляет source_path у всех записей с тем же
// путём: один файл в хранилище может быть привязан к нескольким score разных
// аккаунтов.
func Ensure(ctx context.Context, db SourceRepointer, storedPath string) (string, error) {
	next, err := EnsureFile(storedPath)
	if err != nil || next == storedPath {
		return next, err
	}
	if err := db.RepointScoreSource(ctx, storedPath, next); err != nil {
		return "", fmt.Errorf("update source_path: %w", err)
	}
	return next, nil
}
