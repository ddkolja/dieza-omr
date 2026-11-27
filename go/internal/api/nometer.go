package api

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"dieza-omr/internal/db"
	"github.com/go-chi/chi/v5"
)

const (
	musicXMLType = "application/vnd.recordare.musicxml+xml"
	mxlType      = "application/vnd.recordare.musicxml"
)

func (s *Server) handleNoMeterDownload(w http.ResponseWriter, r *http.Request) {
	account := r.Context().Value(ctxKeyAccount).(*db.Account)
	format := chi.URLParam(r, "format")
	if format != "musicxml" && format != "mxl" {
		http.Error(w, "Формат должен быть musicxml или mxl.", http.StatusBadRequest)
		return
	}

	// The worker records the combined score under kind=musicxml. Select by
	// run recency first, not by export ID across runs or by file extension.
	var path string
	err := s.db.Pool().QueryRow(r.Context(), `
		SELECT e.path FROM export e
		JOIN run r ON r.id = e.run_id
		JOIN score s ON s.id = r.score_id
		WHERE s.id = $1 AND s.account_id = $2 AND s.deleted_at IS NULL
		  AND r.status = 'done' AND e.kind = 'musicxml'
		ORDER BY r.queued_at DESC, r.id DESC, e.id DESC LIMIT 1`,
		chi.URLParam(r, "id"), account.ID).Scan(&path)
	if err != nil {
		// Match the job routes' response for an invalid or unknown job ID.
		http.Error(w, "Нет полного экспорта MusicXML.", http.StatusNotFound)
		return
	}

	source, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		http.Error(w, "Файл экспорта не найден.", http.StatusNotFound)
		return
	}
	contentType := musicXMLType
	var data []byte
	if err == nil {
		data, err = hideMeterNotation(source)
	}
	if err == nil && format == "mxl" {
		contentType = mxlType
		data, err = packMXL(data)
	}
	if err != nil {
		log.Printf("no-meter download: %v", err)
		http.Error(w, "Не удалось создать файл без размеров.", http.StatusInternalServerError)
		return
	}

	base := filepath.Base(path)
	filename := strings.TrimSuffix(base, filepath.Ext(base)) + "-nometer." + format
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(data)
}

// hideMeterNotation changes engraving, not rhythm: keep the underlying meter,
// measure boundaries and durations so readers can still count beats and rests.
// Use XML tokens to locate edits, copying the rest byte-for-byte (including the
// DOCTYPE, notes, lyrics, directions and namespaces on unrelated elements).
func hideMeterNotation(source []byte) ([]byte, error) {
	// score.py nometer.strip_meters: последний такт КАЖДОЙ партии сохраняет финальную
	// тактовую черту, даже когда общее правило сделало бы её невидимой — нужен
	// предподсчёт тактов на партию, чтобы знать при обработке последнего такта.
	partMeasureCounts, err := countMeasuresPerPart(source)
	if err != nil {
		return nil, err
	}

	d := xml.NewDecoder(bytes.NewReader(source))
	var out bytes.Buffer
	var stack []xml.Name
	var copied int64
	var seenRoot, rightBarline bool
	partIdx, measureIdx := -1, -1
	curMeasureIsLast := false
	closingBarline := func(style string) string {
		return `<barline location="right"><bar-style>` + style + `</bar-style></barline>`
	}
	const invisibleStyle = "none"
	const finalStyle = "light-heavy"
	curClosingStyle := func() string {
		if curMeasureIsLast {
			return finalStyle
		}
		return invisibleStyle
	}

	for {
		start := d.InputOffset()
		token, err := d.Token()
		if err == io.EOF {
			if !seenRoot {
				return nil, fmt.Errorf("missing score-partwise root")
			}
			out.Write(source[copied:])
			return out.Bytes(), nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if len(stack) == 0 {
				if seenRoot || t.Name != (xml.Name{Local: "score-partwise"}) {
					return nil, fmt.Errorf("expected a single score-partwise document")
				}
				seenRoot = true
			}
			switch {
			case t.Name == (xml.Name{Local: "part"}) && inScorePath(stack, "score-partwise"):
				partIdx++
				measureIdx = -1
			case t.Name == (xml.Name{Local: "measure"}) && inScorePath(stack, "score-partwise", "part"):
				rightBarline = false
				measureIdx++
				curMeasureIsLast = partIdx >= 0 && partIdx < len(partMeasureCounts) &&
					measureIdx == partMeasureCounts[partIdx]-1
				if bytes.HasSuffix(source[start:d.InputOffset()], []byte("/>")) {
					out.Write(source[copied : d.InputOffset()-2])
					out.WriteString(">")
					copied = d.InputOffset()
					if err := d.Skip(); err != nil {
						return nil, err
					}
					out.WriteString(closingBarline(curClosingStyle()) + "</measure>")
					continue
				}
			case t.Name == (xml.Name{Local: "time"}) && inScorePath(stack, "score-partwise", "part", "measure", "attributes"):
				out.Write(source[copied:start])
				attrs := t.Attr[:0]
				for _, a := range t.Attr {
					if a.Name != (xml.Name{Local: "print-object"}) {
						attrs = append(attrs, a)
					}
				}
				t.Attr = append(attrs, xml.Attr{Name: xml.Name{Local: "print-object"}, Value: "no"})
				e := xml.NewEncoder(&out)
				if err := e.EncodeToken(t); err != nil {
					return nil, err
				}
				if err := e.Flush(); err != nil {
					return nil, err
				}
				copied = d.InputOffset()
				if bytes.HasSuffix(source[start:copied], []byte("/>")) {
					out.WriteString("</time>")
				}
			case t.Name == (xml.Name{Local: "barline"}) && inScorePath(stack, "score-partwise", "part", "measure"):
				location := "right"
				for _, a := range t.Attr {
					if a.Name == (xml.Name{Local: "location"}) {
						location = a.Value
					}
				}
				// score.py:nometer — только location="right" попадает под правило; левые
				// барлайны (реприза вперёд и т.п.) никогда не трогаются.
				if location == "right" {
					rightBarline = true
					out.Write(source[copied:start])
					if err := hideOrdinaryBarline(&out, source, d, start, curClosingStyle()); err != nil {
						return nil, err
					}
					copied = d.InputOffset()
					continue // hideOrdinaryBarline consumed the matching end token.
				}
			}
			stack = append(stack, t.Name)
		case xml.EndElement:
			if !rightBarline && inScorePath(stack, "score-partwise", "part", "measure") {
				out.Write(source[copied:start])
				out.WriteString(closingBarline(curClosingStyle()))
				copied = start
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 && len(bytes.TrimSpace(t)) != 0 {
				return nil, fmt.Errorf("unexpected text outside score-partwise")
			}
		}
	}
}

func inScorePath(path []xml.Name, names ...string) bool {
	if len(path) != len(names) {
		return false
	}
	for i, name := range names {
		if path[i] != (xml.Name{Local: name}) {
			return false
		}
	}
	return true
}

// countMeasuresPerPart — предподсчёт числа measure в каждом part по порядку документа.
// Нужен hideMeterNotation, чтобы распознать последний такт партии (score.py:nometer —
// он сохраняет финальную тактовую черту там, даже когда обычное правило её прячет).
func countMeasuresPerPart(source []byte) ([]int, error) {
	d := xml.NewDecoder(bytes.NewReader(source))
	var stack []xml.Name
	var counts []int
	for {
		token, err := d.Token()
		if err == io.EOF {
			return counts, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name == (xml.Name{Local: "part"}) && inScorePath(stack, "score-partwise") {
				counts = append(counts, 0)
			} else if t.Name == (xml.Name{Local: "measure"}) && inScorePath(stack, "score-partwise", "part") && len(counts) > 0 {
				counts[len(counts)-1]++
			}
			stack = append(stack, t.Name)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
}

// d is positioned immediately after the barline's start token. Retain repeats,
// endings and non-regular styles unchanged (score.py:nometer — repeat/ending disqualify
// the conversion entirely); closingStyle is the bar-style text to use when converting an
// ordinary barline ("none", or "light-heavy" for the last measure of its part).
func hideOrdinaryBarline(out *bytes.Buffer, source []byte, d *xml.Decoder, start int64, closingStyle string) error {
	openEnd := d.InputOffset()
	styleStart, styleEnd := openEnd, openEnd
	var style string
	var repeat, ending bool
	for {
		pos := d.InputOffset()
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.StartElement:
			if t.Name == (xml.Name{Local: "bar-style"}) {
				styleStart = pos
				if err := d.DecodeElement(&style, &t); err != nil {
					return err
				}
				styleEnd = d.InputOffset()
			} else {
				repeat = repeat || t.Name == (xml.Name{Local: "repeat"})
				ending = ending || t.Name == (xml.Name{Local: "ending"})
				if err := d.Skip(); err != nil {
					return err
				}
			}
		case xml.EndElement:
			end := d.InputOffset()
			invisibleStyle := `<bar-style>` + closingStyle + `</bar-style>`
			if style = strings.TrimSpace(style); repeat || ending || style != "" && style != "regular" {
				out.Write(source[start:end])
			} else if bytes.HasSuffix(source[start:openEnd], []byte("/>")) {
				out.Write(source[start : openEnd-2])
				out.WriteString(">" + invisibleStyle + "</barline>")
			} else {
				out.Write(source[start:styleStart])
				out.WriteString(invisibleStyle)
				out.Write(source[styleEnd:end])
			}
			return nil
		}
	}
}

func packMXL(score []byte) ([]byte, error) {
	const rootFile = "score.musicxml"
	const container = xml.Header + `<container><rootfiles><rootfile full-path="` + rootFile +
		`" media-type="` + musicXMLType + `"/></rootfiles></container>`
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	// The first entry must be stored uncompressed, without extra fields. Raw
	// mode also puts its size and CRC in the local header (no data descriptor).
	f, err := z.CreateRaw(&zip.FileHeader{
		Name: "mimetype", Method: zip.Store, CRC32: crc32.ChecksumIEEE([]byte(mxlType)),
		CompressedSize64: uint64(len(mxlType)), UncompressedSize64: uint64(len(mxlType)),
	})
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(f, mxlType); err != nil {
		return nil, err
	}
	for _, entry := range []struct {
		name string
		data []byte
	}{{"META-INF/container.xml", []byte(container)}, {rootFile, score}} {
		f, err := z.Create(entry.name)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(entry.data); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
