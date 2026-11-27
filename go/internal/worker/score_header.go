package worker

import (
	"context"
	"fmt"
	"log"
	"strings"

	"dieza-omr/internal/ml"
)

// fillScorePassport записывает распознанные композитора, автора слов и темп в партитуру, если поля пусты:
// после распознавания они показываются в панели и их можно исправить и распознать заново.
func (w *Worker) fillScorePassport(ctx context.Context, scoreID string, p map[string]any) {
	str := func(k string) string { s, _ := p[k].(string); return strings.TrimSpace(s) }
	tempo := str("tempo")
	bpm := 0
	switch v := p["bpm"].(type) {
	case int:
		bpm = v
	case *int:
		if v != nil {
			bpm = *v
		}
	case float64:
		bpm = int(v)
	}
	if tempo != "" && bpm > 0 {
		tempo += fmt.Sprintf(" ♩=%d", bpm)
	}
	if _, err := w.db.Pool().Exec(ctx,
		`UPDATE score SET
		   composer = COALESCE(NULLIF(composer, ''), NULLIF($2, '')),
		   lyricist = COALESCE(NULLIF(lyricist, ''), NULLIF($3, '')),
		   tempo    = COALESCE(NULLIF(tempo, ''),    NULLIF($4, ''))
		 WHERE id = $1`, scoreID, str("composer"), str("lyricist"), tempo); err != nil {
		log.Printf("score %s: save recognised passport: %v", scoreID, err)
	}
}

// applyScoreHeader переносит значения полей «Композитор» и «Автор слов» из партитуры в шапку результата:
// то, что видит и поправил пользователь, попадает в MusicXML (и в видимые надписи страницы).
func (w *Worker) applyScoreHeader(ctx context.Context, scoreID string, results []*ml.Result) {
	if len(results) == 0 {
		return
	}
	var composer, lyricist *string
	if err := w.db.Pool().QueryRow(ctx, `SELECT composer, lyricist FROM score WHERE id = $1`, scoreID).Scan(&composer, &lyricist); err != nil {
		return
	}
	r := results[0]
	if r.Header == nil {
		r.Header = map[string]any{}
	}
	setRole := func(role, text, align string) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		r.Header[role] = text
		lines, _ := r.Header["lines"].([]map[string]any)
		for _, l := range lines {
			if l["role"] == role {
				l["text"] = text
				r.Header["lines"] = lines
				return
			}
		}
		top, size := 5.8, 4.1
		for _, l := range lines {
			if l["role"] == "title" {
				if v, ok := l["top_sp"].(float64); ok {
					top = v
				}
				if v, ok := l["size_sp"].(float64); ok {
					size = v
				}
			}
		}
		lines = append(lines, map[string]any{"text": text, "align": align, "bold": false, "size_sp": 2.0,
			"top_sp": top + size + 1, "role": role})
		r.Header["lines"] = lines
	}
	if composer != nil {
		setRole("composer", *composer, "right")
	}
	if lyricist != nil {
		setRole("lyricist", *lyricist, "left")
	}
}
