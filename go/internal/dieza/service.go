package dieza

import (
	"archive/zip"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"dieza-omr/internal/ml"
)

// Перенос dieza_ml/service.py: analyse_page, fill_heads, recover_void_heads,
// split_stacked_systems, join_split_systems, assemble. Работает напрямую на ml.Result/
// ml.Grid8 — тех же типах, что и step 1 (pipeline.go), без промежуточного Sheet старого
// движка.
//
// Не перенесено в этой задаче (отдельные пункты плана 4-9): read_time_signatures (timesig.py),
// attach_lyrics/finalize_syllabic/page_header (lyrics.py), find_curves/attach_curves/
// close_open_slurs (curves.py), find_marks/find_rehearsal/find_fermatas/find_words/
// find_staff_labels/find_chord_symbols/settle_rehearsal (marks.py), infer.normalize_page()
// (масштабирование страницы под целевой интерлайн — движок рендерит сразу в фиксированном
// 300dpi, см. коммит «рендер 300 dpi вместо 150»), и app.dieza_ml.passport (текстовое резюме
// для UI). find_system_bars/find_repeats/find_voltas перенесены в internal/ml/bars.go (сессия
// bars.py) и используются здесь без изменений; engine_pre.barlines.repair() перенесён в
// internal/ml/barlines_repair.go (ml.RepairBarlines) — вызывается в worker.go ДО сегментации
// (на исходном сером изображении), а его отчёт о найденных межстанных чертах подключается
// постфактум через InjectGapBarlines (analyse_page, строки rep['barlines'] в конце функции).

// ------------------------------------------------------------------ analyse_page

// AnalysePageStats — stats dict analyse_page: staves/systems/chords страницы.
type AnalysePageStats struct {
	Staves, Systems, Chords int
}

// AnalysePage — service.analyse_page: пост-обработка уже извлечённого результата
// сегментации (gray/cls — те же сетки, из которых worker.go строит ml.Result через
// ml.PredictONNX + ml.Extract). Выполняет split_stacked_systems/join_split_systems/
// fill_heads/recover_void_heads, find_system_bars/find_repeats/find_voltas (bars.go),
// lyrics.attach_lyrics (текст под нотами -> Chord.Syll), read_time_signatures (timesig.go),
// find_curves/attach_curves (curves.go: лиги/завязки -> Chord.SlurStart/SlurStop/TieHeads/
// TieStopHeads, клинья -> res.Directions), lyrics.find_marks (динамика p/pp/mf/sfz...) и
// marks.py: find_fermatas, find_rehearsal, find_staff_labels, find_words,
// find_chord_symbols, и для первой страницы прогона — lyrics.page_header (res.Header).
// lang — состояние детекции языка текста ОДНОГО прогона (создаётся вызывающим кодом перед
// первой страницей, см. ml.LangState). settle_rehearsal/finalize_syllabic — отдельно (across
// страниц, см. RunPages/Assemble, как close_open_slurs). find_words/find_chord_symbols пока
// не исключают занятые lyrics text_boxes из своего поиска (тот же
// deferred-паттерн, что у curve_mask в curves.go).
func AnalysePage(gray, cls *ml.Grid8, r *ml.Result, lang *ml.LangState, firstPage bool) AnalysePageStats {
	SplitStackedSystems(cls, r)
	JoinSplitSystems(r)
	FillHeads(gray, r)
	RecoverVoidHeads(gray, cls, r)
	ml.FindSystemBars(gray, r)
	ml.FindRepeats(gray, cls, r)
	ml.FindVoltas(gray, r)
	// lyrics.attach_lyrics: ТОЧНО тут в Python analyse_page (service.py:374-381) — после
	// find_system_bars/find_repeats/find_voltas, до read_time_signatures.
	ml.AttachLyrics(gray, cls, r, lang)
	ml.ReadTimeSignatures(gray, cls, r)
	slurs, hairpins := ml.FindCurves(gray, cls, r)
	ml.AttachCurves(r, slurs, hairpins)
	// lyrics.find_marks: после attach_curves, перед find_rehearsal (service.py:394-395).
	ml.FindMarks(gray, cls, r)
	ml.FindRehearsal(gray, r)
	ml.FindFermatas(gray, r)
	ml.FindAccents(gray, r)
	ml.FindWords(gray, cls, r)
	ml.FindStaffLabels(gray, r)
	ml.FindChordSymbols(gray, r)
	if firstPage {
		// lyrics.page_header: только для открывающей страницы прогона (service.py:401-402:
		// `if header: r['header'] = page_header(g, r, f)`).
		r.Header = ml.PageHeader(gray, r)
	}
	chords := 0
	for _, v := range r.Chords {
		chords += len(v)
	}
	return AnalysePageStats{Staves: len(r.Staves), Systems: len(r.Systems), Chords: chords}
}

// ------------------------------------------------------------------ gap-barlines (engine_pre.barlines.repair)

// InjectGapBarlines — analyse_page (service.py), последний шаг (строки `for b in rep['barlines']`):
// тактовая черта, которую ml.RepairBarlines нашёл и перерисовала только в разрыве между
// станами (Mensurstrich/рваный скан), могла всё равно не завестись в Sysbars через
// find_system_bars (стык систем, слабый штрих после перерисовки). Добавляет такую черту
// как дополнительную sysbar-запись напрямую — если её середина попадает в вертикальный
// диапазон системы и она не совпадает с уже отбракованным fake_bars или с выровненным
// штилем (аккорд, а не черта). scale — коэффициент normalize_page (f); в текущем конвейере
// (без масштабирования страницы) всегда 1.0.
func InjectGapBarlines(r *ml.Result, rep ml.RepairReport, scale float64) {
	for _, b := range rep.Barlines {
		x := float64(b.X) * scale
		ymid := (float64(b.Y0) + float64(b.Y1)) / 2 * scale
		for _, system := range r.Systems {
			sid := system[0].System
			top := system[0].LineY(0, x)
			bot := system[len(system)-1].LineY(4, x)
			if !(top-ml.IL <= ymid && ymid <= bot+ml.IL) {
				continue
			}
			fake := false
			for _, fx := range r.FakeBars[sid] {
				if math.Abs(x-fx) < ml.IL {
					fake = true
					break
				}
			}
			if fake {
				continue
			}
			aligned := false
			for _, st := range system {
				for _, c := range r.Chords[st.ID] {
					for _, h := range c.Heads {
						if h.X0-0.6*ml.IL < x && x < h.X1+0.6*ml.IL {
							aligned = true
						}
					}
				}
			}
			if aligned {
				continue
			}
			r.Sysbars[sid] = append(r.Sysbars[sid], ml.SysBar{X: x, N: len(system)})
		}
	}
}

// ------------------------------------------------------------------ assemble

// AssembleResult — service.assemble: measures/warnings/systems/unmetered. passport.build
// (app.dieza_ml.passport — текстовое резюме для UI) не перенесён, в Warnings не включён.
type AssembleResult struct {
	Measures  int
	Warnings  []string
	Systems   []SystemLog
	Unmetered bool
}

// Assemble — service.assemble: страницы -> score.musicxml + score.mxl в outDir. Основа
// сборки (build_measures/split_by_x/infer_meters/mark_pickup/full_measure_rests/
// repair_rhythm/align_rhythm) — та же, что у RunPages (pipeline.go, задача 1/9); Assemble
// добавляет запись .mxl (как Python assemble, а не только .musicxml, который использует
// RunPages/worker.go) и текстовые предупреждения о ритме.
func Assemble(pages []*PageInfo, outDir, title, layout string) (*AssembleResult, error) {
	results := make([]*ml.Result, len(pages))
	for i, p := range pages {
		results[i] = p.Res
	}
	// lyrics.finalize_syllabic: ПЕРВЫЙ шаг assemble() в Python (service.py:434), до
	// settle_rehearsal/close_open_slurs/build_measures — склеивает слоги в слова по всему
	// произведению (across страниц), пока Chord.Syll ещё указывает на те же *ml.Obj, что и
	// res.Lyrics (BuildMeasuresFromPages/mlChordToChord читают Chord.Syll уже после этого).
	ml.FinalizeSyllabic(results)
	ml.CloseOpenSlurs(results)
	ml.SettleRehearsal(results)
	for _, p := range pages {
		p.StaffLabels = staffLabelsOf(p.Res)
		p.Lyrics = lyricRefsOf(p.Res)
	}
	maps := PartMaps(pages)
	ratio := TwoVoiceRatio(pages, maps)
	chordal := ChordalStaves(pages, maps)
	var single []int
	for k, v := range ratio {
		if v < 0.08 {
			single = append(single, k)
		}
	}

	measures, log := BuildMeasuresFromPages(pages, single, chordal, nil)
	if len(measures) == 0 {
		return nil, fmt.Errorf("на выбранных страницах не найдено нот")
	}
	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	// порядок как в RunPages: сначала выравнивание по голосам, потом минимальная правка сумм
	fixed := AlignRhythm(measures)
	fixed += RepairRhythm(measures)

	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, err
	}
	xmlPath := filepath.Join(outDir, "score.musicxml")
	singleSet := map[int]bool{}
	for _, k := range single {
		singleSet[k] = true
	}
	twoVoiceSet := map[int]bool{}
	for k, v := range ratio {
		if v >= 0.3 && !intIn(chordal, k) {
			twoVoiceSet[k] = true
		}
	}
	if err := ExportMusicXML(measures, xmlPath, title, false, singleSet, twoVoiceSet, nil, layout); err != nil {
		return nil, err
	}
	mxlPath := filepath.Join(outDir, "score.mxl")
	if err := writeMXL(xmlPath, mxlPath); err != nil {
		return nil, err
	}
	if err := os.Remove(xmlPath); err != nil {
		return nil, err
	}

	badMeasures := map[int]bool{}
	for i, m := range measures {
		for _, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			s := RF(0)
			for _, e := range evs {
				s = rfAdd(s, e.Dur)
			}
			if m.Meter == nil || s.Cmp(m.Meter) != 0 {
				badMeasures[i+1] = true
			}
		}
	}
	var warnings []string
	if len(badMeasures) > 0 {
		var nums []int
		for n := range badMeasures {
			nums = append(nums, n)
		}
		sort.Ints(nums)
		shown := nums
		if len(shown) > 40 {
			shown = shown[:40]
		}
		strs := make([]string, len(shown))
		for i, n := range shown {
			strs[i] = strconv.Itoa(n)
		}
		warnings = append(warnings, fmt.Sprintf("Тактов с неточным ритмом: %d. Номера: %s", len(badMeasures), strings.Join(strs, ", ")))
	}
	if fixed > 0 {
		warnings = append(warnings, fmt.Sprintf("Движок выровнял длительностей по размеру: %d.", fixed))
	}
	unmetered := true
	for _, p := range pages {
		if len(p.Res.Meters) > 0 || p.Res.TimeSymbol != "" {
			unmetered = false
			break
		}
	}
	return &AssembleResult{Measures: len(measures), Warnings: warnings, Systems: log, Unmetered: unmetered}, nil
}

// writeMXL — зеркало assemble()'s zipfile.ZipFile: mimetype без сжатия первым файлом,
// затем META-INF/container.xml и сам score.musicxml.
func writeMXL(xmlPath, mxlPath string) error {
	xmlData, err := os.ReadFile(xmlPath)
	if err != nil {
		return err
	}
	out, err := os.Create(mxlPath)
	if err != nil {
		return err
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	mw, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err := mw.Write([]byte("application/vnd.recordare.musicxml")); err != nil {
		return err
	}
	cw, err := zw.Create("META-INF/container.xml")
	if err != nil {
		return err
	}
	container := `<?xml version="1.0" encoding="UTF-8"?><container><rootfiles>` +
		`<rootfile full-path="score.musicxml" media-type="application/vnd.recordare.musicxml+xml"/>` +
		`</rootfiles></container>`
	if _, err := cw.Write([]byte(container)); err != nil {
		return err
	}
	xw, err := zw.Create("score.musicxml")
	if err != nil {
		return err
	}
	if _, err := xw.Write(xmlData); err != nil {
		return err
	}
	return zw.Close()
}
