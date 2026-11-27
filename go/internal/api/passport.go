package api

import (
	"context"
	"encoding/json"
	"log"
	"image"
	_ "image/jpeg"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"dieza-omr/internal/db"
	"dieza-omr/internal/knowledge"
)

// tempoWords — формы терминов категории "tempo" из базы знаний (dieza_ml/knowledge.py:
// terms.json), в нижнем регистре, длинные формы первыми (чтобы "andantino" не потерялся за
// более короткой подстрокой "andante"). Раньше parseHeaderOCR сверял строку шапки с
// захардкоженным списком из 21 итальянского слова — теперь использует тот же словарь, что
// и internal/ml/passport_tempo.go (Tempo, перенос dieza_ml/passport.py:_tempo) и marks.go
// (find_words), так что темп распознаётся по единому источнику правды, а не по двум
// рассинхронизированным копиям (ровно та «недостающая структурная логика — словари ...
// темпа», которую просит задача 6/9 плана).
var (
	tempoWordsOnce sync.Once
	tempoWordsList []string
)

func tempoWords() []string {
	tempoWordsOnce.Do(func() {
		for _, form := range knowledge.TermForms() {
			if e := knowledge.TermEntry(form); e != nil && e.Cat == "tempo" {
				tempoWordsList = append(tempoWordsList, strings.ToLower(form))
			}
		}
		sort.Slice(tempoWordsList, func(i, j int) bool { return len(tempoWordsList[i]) > len(tempoWordsList[j]) })
	})
	return tempoWordsList
}

// ocrScoreHeader читает шапку первой страницы (название, композитор, автор слов)
// и обновляет score. Вызывается асинхронно после загрузки; ошибки не мешают загрузке.
func (s *Server) ocrScoreHeader(ctx context.Context, scoreID, sourcePath string, isPDF bool) {
	log.Printf("passport %s: goroutine entered", scoreID)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("passport %s: PANIC: %v", scoreID, r)
		}
	}()
	work, err := os.MkdirTemp("", "omr-passport-")
	if err != nil {
		log.Printf("passport %s: mkdir: %v", scoreID, err)
		return
	}
	defer os.RemoveAll(work)

	log.Printf("passport %s: start (pdf=%v, src=%s)", scoreID, isPDF, sourcePath)
	page := filepath.Join(work, "p1.png")
	if isPDF {
		out := exec.CommandContext(ctx, "pdftoppm", "-png", "-singlefile", "-f", "1", "-l", "1", "-r", "200", sourcePath, strings.TrimSuffix(page, ".png"))
		if err := out.Run(); err != nil {
			log.Printf("passport %s: pdftoppm: %v", scoreID, err)
			return
		}
	} else {
		data, err := os.ReadFile(sourcePath)
		if err != nil {
			return
		}
		if os.WriteFile(page, data, 0644) != nil {
			return
		}
	}

	f, err := os.Open(page)
	if err != nil {
		log.Printf("passport %s: open render: %v", scoreID, err)
		return
	}
	img, _, err := image.Decode(f)
	f.Close()
	if err != nil {
		log.Printf("passport %s: decode: %v", scoreID, err)
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()

	// верхние 28% страницы — зона шапки
	top := image.NewRGBA(image.Rect(0, 0, w, h*28/100))
	for y := 0; y < h*28/100; y++ {
		for x := 0; x < w; x++ {
			top.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	crop := filepath.Join(work, "header.png")
	cf, err := os.Create(crop)
	if err != nil {
		log.Printf("passport %s: crop create: %v", scoreID, err)
		return
	}
	if png.Encode(cf, top) != nil {
		log.Printf("passport %s: crop encode: %v", scoreID, err)
		cf.Close()
		return
	}
	cf.Close()

	out, err := exec.CommandContext(ctx, "tesseract", crop, "stdout", "-l", "rus+eng", "--psm", "6").Output()
	if err != nil {
		log.Printf("passport %s: tesseract: %v", scoreID, err)
		return
	}
	log.Printf("passport %s: raw=%q", scoreID, string(out))
	composer, lyricist, tempo := parseHeaderOCR(string(out))
	log.Printf("passport %s: parsed composer=%q lyricist=%q tempo=%q", scoreID, composer, lyricist, tempo)
	if composer == "" && lyricist == "" && tempo == "" {
		return
	}
	_, _ = s.db.Pool().Exec(ctx,
		`UPDATE score SET composer = NULLIF($2,''), lyricist = NULLIF($3,''), tempo = NULLIF($4,'') WHERE id = $1`,
		scoreID, composer, lyricist, tempo)
}

// parseHeaderOCR достаёт композитора, автора слов и темп из текста шапки.
func parseHeaderOCR(text string) (composer, lyricist, tempo string) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || len(line) > 120 {
			continue
		}
		low := strings.ToLower(line)
		if tempo == "" {
			for _, w := range tempoWords() {
				if strings.Contains(low, w) {
					tempo = line
					break
				}
			}
		}
		// авторы могут быть в одной строке: «Текст М. Лермонтов Музыка С. Танеев»
		musicIdx, lyricIdx := -1, -1
		for _, kw := range []string{"Музыка", "Обработка"} {
			if i := strings.Index(low, strings.ToLower(kw)); i >= 0 && musicIdx < 0 {
				musicIdx = i
			}
		}
		for _, kw := range []string{"Слова", "Текст", "Стихи"} {
			if i := strings.Index(low, strings.ToLower(kw)); i >= 0 && lyricIdx < 0 {
				lyricIdx = i
			}
		}
		if composer == "" && musicIdx >= 0 {
			part := strings.TrimSpace(line[musicIdx:])
			composer = strings.TrimSpace(afterKeyword(part, []string{"Музыка", "Обработка"}))
		}
		if lyricist == "" && lyricIdx >= 0 {
			end := len(line)
			if musicIdx > lyricIdx {
				end = musicIdx
			}
			part := strings.TrimSpace(line[lyricIdx:end])
			lyricist = strings.TrimSpace(afterKeyword(part, []string{"Слова", "Текст", "Стихи"}))
		}
	}
	return composer, lyricist, tempo
}

// afterKeyword берёт часть строки после ключевого слова («Музыка С. Танеев» → «С. Танеев»).
func afterKeyword(line string, keywords []string) string {
	for _, kw := range keywords {
		if i := strings.Index(line, kw); i >= 0 {
			rest := strings.TrimSpace(line[i+len(kw):])
			rest = strings.TrimLeft(rest, ".·:-— ")
			if rest != "" {
				return rest
			}
			// автор на следующей строке не берём: tesseract даёт строки построчно
			return line
		}
	}
	return line
}

// handlePassportSave сохраняет ручные правки паспорта (название, авторы).
func (s *Server) handlePassportSave(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	scoreID := chi.URLParam(r, "id")

	var body struct {
		Title    *string `json:"title"`
		Composer *string `json:"composer"`
		Lyricist *string `json:"lyricist"`
		Tempo    *string `json:"tempo"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	var exists bool
	if err := s.db.Pool().QueryRow(r.Context(),
		`SELECT EXISTS(SELECT 1 FROM score WHERE id = $1 AND account_id = $2 AND deleted_at IS NULL)`,
		scoreID, account.ID).Scan(&exists); err != nil || !exists {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	}
	if body.Title != nil {
		if _, err := s.db.Pool().Exec(r.Context(),
			`UPDATE score SET title = $2 WHERE id = $1`, scoreID, *body.Title); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	if body.Composer != nil {
		if _, err := s.db.Pool().Exec(r.Context(),
			`UPDATE score SET composer = NULLIF($2,'') WHERE id = $1`, scoreID, *body.Composer); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	if body.Lyricist != nil {
		if _, err := s.db.Pool().Exec(r.Context(),
			`UPDATE score SET lyricist = NULLIF($2,'') WHERE id = $1`, scoreID, *body.Lyricist); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	if body.Tempo != nil {
		if _, err := s.db.Pool().Exec(r.Context(),
			`UPDATE score SET tempo = NULLIF($2,'') WHERE id = $1`, scoreID, *body.Tempo); err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]bool{"ok": true})
}
