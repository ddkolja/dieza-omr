package api

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"dieza-omr/internal/db"
	"dieza-omr/internal/filestore"
	"dieza-omr/internal/knowledge"
	"dieza-omr/internal/media"
	"dieza-omr/internal/service"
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

// enqueueHeaderOCR запускает OCR шапки, если есть свободный слот (максимум 2
// одновременно); при переполнении очереди OCR пропускается с записью в лог.
// Nil-канал (нулевой Server{}) означает пропуск.
func (s *Server) enqueueHeaderOCR(scoreID, path string, isPDF bool) {
	select {
	case s.ocrSem <- struct{}{}:
		go func() {
			defer func() { <-s.ocrSem }()
			s.ocrScoreHeader(context.Background(), scoreID, path, isPDF)
		}()
	default:
		slog.Warn("passport header ocr queue full, skipped", "score_id", scoreID)
	}
}

// ocrScoreHeader читает шапку первой страницы (название, композитор, автор слов)
// и обновляет score. Вызывается асинхронно после загрузки; ошибки не мешают загрузке.
func (s *Server) ocrScoreHeader(ctx context.Context, scoreID, sourcePath string, isPDF bool) {
	slog.InfoContext(ctx, "passport header ocr started", "score_id", scoreID, "pdf", isPDF)
	defer func() {
		if rec := recover(); rec != nil {
			slog.ErrorContext(ctx, "passport header ocr recovered from panic", "score_id", scoreID, "panic", rec)
		}
	}()
	work, err := os.MkdirTemp("", "omr-passport-")
	if err != nil {
		slog.WarnContext(ctx, "passport mkdir temp failed", "score_id", scoreID, "err", err)
		return
	}
	defer os.RemoveAll(work)

	if !isPDF {
		isPDF = filestore.IsPDFByMagic(sourcePath)
	}
	imgPath := sourcePath
	if isPDF {
		page := filepath.Join(work, "p1.png")
		if err := media.RenderPDFPage(ctx, sourcePath, 1, page, 200, false); err != nil {
			slog.WarnContext(ctx, "passport pdf render failed", "score_id", scoreID, "err", err)
			return
		}
		imgPath = page
	}

	img, _, err := media.DecodeImage(imgPath)
	if err != nil {
		slog.WarnContext(ctx, "passport decode image failed", "score_id", scoreID, "err", err)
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
		slog.WarnContext(ctx, "passport crop create failed", "score_id", scoreID, "err", err)
		return
	}
	if err := png.Encode(cf, top); err != nil {
		slog.WarnContext(ctx, "passport crop encode failed", "score_id", scoreID, "err", err)
		// Best-effort close on PNG encode error.
		_ = cf.Close()
		return
	}
	if err := cf.Close(); err != nil {
		slog.WarnContext(ctx, "passport crop close failed", "score_id", scoreID, "err", err)
		return
	}

	out, err := exec.CommandContext(ctx, "tesseract", crop, "stdout", "-l", "rus+eng", "--psm", "6").Output()
	if err != nil {
		slog.WarnContext(ctx, "passport tesseract failed", "score_id", scoreID, "err", err)
		return
	}
	composer, lyricist, tempo := parseHeaderOCR(string(out))
	slog.InfoContext(ctx, "passport header ocr parsed", "score_id", scoreID, "composer", composer, "lyricist", lyricist, "tempo", tempo)
	if composer == "" && lyricist == "" && tempo == "" {
		return
	}
	if err := s.svc.SetScoreHeader(ctx, scoreID, composer, lyricist, tempo); err != nil {
		slog.WarnContext(ctx, "passport save header failed", "score_id", scoreID, "err", err)
	}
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

	err := s.svc.PatchScore(r.Context(), account.ID, scoreID, db.ScorePatch{
		Title: body.Title, Composer: body.Composer, Lyricist: body.Lyricist, Tempo: body.Tempo,
	})
	if errors.Is(err, service.ErrNotFound) {
		http.Error(w, "score not found", http.StatusNotFound)
		return
	}
	if err != nil {
		s.respondInternalError(w, r, "internal error", "patch score failed", err, slog.String("score_id", scoreID))
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}
