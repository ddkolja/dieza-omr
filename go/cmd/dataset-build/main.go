// Command dataset-build — собирает синтетический обучающий набор из MusicXML
// и записывает его в каталог piece/sample (PostgreSQL).
//
//	dataset-build -sources dir1,dir2 -data /path/to/out [-per-source N] [-val 0.1] [-limit N]
//
// Требует OMR_DATABASE_URL, verovio и resvg в PATH. Для каждого источника
// заводится piece (origin=synthetic) и по страницам — sample kind=page_seg
// с записанным seed для воспроизводимости.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dieza-omr/internal/db"
	"dieza-omr/internal/ml"
)

func main() {
	sources := flag.String("sources", "", "каталоги с MusicXML-источниками, через запятую")
	data := flag.String("data", "", "каталог вывода пар")
	perSource := flag.Int("per-source", 2, "максимум страниц на источник")
	valShare := flag.Float64("val", 0.1, "доля источников в val")
	limit := flag.Int("limit", 0, "максимум источников (0 = все)")
	docType := flag.String("doc-type", "choir", "doc_type для piece (choir, vocal_score, piano...)")
	flag.Parse()
	if *sources == "" || *data == "" {
		log.Fatal("нужны -sources и -data")
	}
	databaseURL := os.Getenv("OMR_DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("OMR_DATABASE_URL не задан")
	}
	ctx := context.Background()
	pool, err := db.Connect(databaseURL)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer pool.Close()

	var items []string
	for _, dir := range strings.Split(*sources, ",") {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		found, err := findMusicXML(dir)
		if err != nil {
			log.Fatalf("%s: %v", dir, err)
		}
		items = append(items, found...)
	}
	if *limit > 0 && len(items) > *limit {
		items = items[:*limit]
	}
	log.Printf("источников: %d", len(items))

	if err := os.MkdirAll(*data, 0755); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	built, failed := 0, 0
	for _, src := range items {
		// имя источника неуникально (ref.musicxml) — берём путь относительно корня набора
		title := strings.TrimSuffix(strings.TrimPrefix(src, commonPrefix(items)), filepath.Ext(src))
		title = strings.TrimLeft(title, "/")
		// детерминированное распределение по хешу источника
		split := "train"
		if uint64(sha1Byte(src)) < uint64(*valShare*100) {
			split = "val"
		}
		var pieceID int64
		err := pool.Pool().QueryRow(ctx, `INSERT INTO piece
			(title, doc_type, origin, license, truth_path, truth_level, split)
			VALUES ($1, $2, 'synthetic', 'owns', $3, 'pseudo', $4)
			ON CONFLICT (title, origin) DO UPDATE SET truth_path = EXCLUDED.truth_path
			RETURNING id`, title, *docType, src, split).Scan(&pieceID)
		if err != nil {
			log.Fatalf("piece %s: %v", title, err)
		}
		for page := 1; page <= *perSource; page++ {
			seed := time.Now().UnixNano()
			out := filepath.Join(*data, fmt.Sprintf("piece%d_p%d_%d", pieceID, page, seed%1000000))
			if err := ml.GenerateSyntheticPage(ctx, src, out, page, seed); err != nil {
				if page == 1 {
					failed++
					log.Printf("skip %s: %v", title, err)
				}
				break // страницы кончились
			}
			sha, err := fileSHA(filepath.Join(out, "tile.png"))
			if err != nil {
				log.Fatalf("sha %s: %v", out, err)
			}
			render, _ := json.Marshal(map[string]any{"seed": seed, "page": page, "tool": "verovio+resvg"})
			if _, err := pool.Pool().Exec(ctx, `INSERT INTO sample
				(piece_id, kind, image_path, render, sha256)
				VALUES ($1, 'page_seg', $2, $3, decode($4,'hex'))
				ON CONFLICT (sha256) DO NOTHING`,
				pieceID, out, string(render), sha); err != nil {
				log.Fatalf("sample %s: %v", out, err)
			}
			built++
		}
	}
	log.Printf("готово: пар %d, источников с ошибками %d", built, failed)
}

// sha1Byte — байт из sha256 пути (не криптография, просто детерминизм).
func sha1Byte(s string) byte {
	h := sha256.Sum256([]byte(s))
	return h[0]
}

// commonPrefix — самый длинный общий каталог-префикс списка путей.
func commonPrefix(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	pref := paths[0]
	for _, p := range paths[1:] {
		for !strings.HasPrefix(p, pref) {
			if len(pref) == 0 {
				return ""
			}
			pref = pref[:len(pref)-1]
		}
	}
	if i := strings.LastIndex(pref, "/"); i >= 0 {
		return pref[:i+1]
	}
	return ""
}

func findMusicXML(dir string) ([]string, error) {
	var out []string
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".musicxml" || ext == ".xml" || ext == ".mxl" {
			out = append(out, path)
		}
		return nil
	})
	return out, err
}

func fileSHA(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum), nil
}
