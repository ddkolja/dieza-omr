package dieza

// Перенос dieza_ml/pipeline.py: build_measures, split_by_x, repair_rhythm, align_rhythm,
// mark_pickup, full_measure_rests, resolve_ambiguous. Подключает parts.go/pagekeys.go
// (StaffClefs/PartMaps/PartLabels/ChordalStaves/TwoVoiceRatio, HeaderEnd/SystemKey/PieceKeys)
// к сборке тактов напрямую из ml.Result — без промежуточного Sheet (тот путь — для старого
// движка, читающего .omr-проекты; см. ml_adapter.go/run.go/events.go: buildScore).
//
// Время (меняющийся размер посередине системы, res['meters']) перенесено задачей 4/9
// (timesig.go/carry ниже); подписи аккордов (res['directions'] — marks.py) ещё не
// перенесены (задача 6/9 плана): Dirs остаются пустыми. Там, где чтение размера по
// глифам не нашло явного значения, InferMeters по-прежнему определяет его по длительностям,
// как и в Python при отсутствии явного time_sig/time_symbol.

import "dieza-omr/internal/ml"

// ------------------------------------------------------------------ run (pipeline.run)

// RunPages — pipeline.run: от списка ml.Result (по странице) до MusicXML. Полный ML-путь
// без .omr-проекта (конвейер старого движка — Run/RunSheets — остаётся отдельно для чтения
// .omr; см. run.go).
// Отладочные переключатели (только для cmd/dieza-page): пропустить стадии подгонки ритма.
var DebugSkipRepair, DebugSkipAlign bool

func RunPages(results []*ml.Result, outPath, title string) (*RunReport, error) {
	ml.FinalizeSyllabic(results)
	ml.CloseOpenSlurs(results)
	ml.SettleRehearsal(results)
	pages := make([]*PageInfo, len(results))
	for i, r := range results {
		pages[i] = &PageInfo{Res: r, StaffLabels: staffLabelsOf(r), Lyrics: lyricRefsOf(r)}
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
	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	// Сначала согласование по вертикалям (голоса, чей такт сошёлся, задают карту x → начало),
	// затем минимальная правка длительностей. Обратный порядок: repair, не зная о соседних
	// голосах, «чинит» сумму любой правдоподобной заменой и закрепляет ошибку до того, как
	// align успевает исправить её по остальным голосам.
	if !DebugSkipAlign {
		AlignRhythm(measures)
	}
	if !DebugSkipRepair {
		RepairRhythm(measures)
	}

	singleSet := map[int]bool{}
	for _, k := range single {
		singleSet[k] = true
	}
	twoVoiceSet := map[int]bool{}
	for k, v := range ratio {
		if v >= 0.3 {
			twoVoiceSet[k] = true
		}
	}
	var header *Header
	if len(results) > 0 {
		// lyrics.page_header возвращает map (title/composer/lyricist/subtitle) — переносим
		// в Header, как Python assemble()/run(): head = dict(results[0].get('header') or {},
		// time_symbol=results[0].get('time_symbol'), ...). Поля title/composer/lyricist
		// ExportMusicXML кладёт в <identification>/<credit-words> (musicxml.go:889,1456).
		// Без этого OCR'нутый заголовок читался, но тут же выбрасывался — на экспорт всегда
		// уходил только переданный DB title.
		//
		// КРИТИЧНО: Python строит header=dict(..., time_symbol=...) ВСЕГДА, когда results
		// не пуст — независимо от того, нашёлся ли page_header. header.TimeSymbol — это
		// единственный источник символа "C"/"cut" для самого первого такта партитуры, когда
		// его собственный такт не нёс явного совпадения в res['meters'] (musicxml.go:1033-1038,
		// `sym = header.TimeSymbol` при `no == 0` и отсутствии mm.TimeSig/mm.TimeSymbol=="glyph").
		// Раньше header оставался nil, если results[0].Header==nil (нет распознанного
		// титульного блока) — тогда ExportMusicXML получал header=nil -> TimeSymbol="" -> общий
		// такт "C" печатался как голое <time><beats>4</beats><beat-type>4</beat-type></time>
		// вместо <time symbol="common">, хотя symbols.py/symbols_extract.go уже определили
		// res.TimeSymbol="common" по странице (жалоба владельца: "C" читается как цифровое 4/4).
		header = &Header{TimeSymbol: results[0].TimeSymbol}
		if results[0].Header != nil {
			if s, ok := results[0].Header["title"].(string); ok {
				header.Title = s
			}
			if s, ok := results[0].Header["composer"].(string); ok {
				header.Composer = s
			}
			if s, ok := results[0].Header["lyricist"].(string); ok {
				header.Lyricist = s
			}
			if s, ok := results[0].Header["subtitle"].(string); ok {
				header.Subtitle = s
			}
			// lyrics.page_header также строит позиционированные строки заголовка
			// (header['lines'], каждая с ролью title/composer/lyricist/subtitle и
			// координатами как на скане — dieza_engine/score.py:_defaults_and_credits
			// рисует ИМЕННО их как <credit>, не только <identification>). Раньше сюда
			// доходили только скалярные title/composer/lyricist/subtitle строки, а
			// header.Lines оставался пустым -> defaultsAndCredits откатывался на
			// единственную строку-заголовок (musicxml.go:265-267), и композитор/автор
			// слов попадали в <identification>, но никогда не появлялись как видимый
			// <credit> на странице (жалоба владельца: "нет имён композитора и автора").
			if rawLines, ok := results[0].Header["lines"].([]map[string]any); ok {
				for _, rl := range rawLines {
					hl := HeaderLine{}
					if s, ok := rl["text"].(string); ok {
						hl.Text = s
					}
					if s, ok := rl["align"].(string); ok {
						hl.Align = s
					}
					if b, ok := rl["bold"].(bool); ok {
						hl.Bold = b
					}
					if f, ok := rl["size_sp"].(float64); ok {
						hl.SizeSp = f
					}
					if f, ok := rl["top_sp"].(float64); ok {
						hl.TopSp = f
					}
					if s, ok := rl["role"].(string); ok {
						hl.Role = s
					}
					header.Lines = append(header.Lines, hl)
				}
			}
			if rawPage, ok := results[0].Header["page"].(map[string]float64); ok {
				header.Page = &HeaderPage{
					WSp: rawPage["w_sp"], HSp: rawPage["h_sp"], IlMM: rawPage["il_mm"],
					LeftSp: rawPage["left_sp"], RightSp: rawPage["right_sp"],
				}
			}
		}
	}
	if err := ExportMusicXML(measures, outPath, title, false, singleSet, twoVoiceSet, header, "original"); err != nil {
		return nil, err
	}

	bad := 0
	var mismatches []map[string]any
	for i, m := range measures {
		for key, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			s := RF(0)
			for _, e := range evs {
				s = rfAdd(s, e.Dur)
			}
			if m.Meter == nil || s.Cmp(m.Meter) != 0 {
				bad++
				mismatches = append(mismatches, map[string]any{
					"measure": i + 1, "staff": key[0] + 1, "voice": key[1],
					"length": s.RatString(), "meter": ratStr(m.Meter),
				})
			}
		}
	}
	if len(mismatches) > 60 {
		mismatches = mismatches[:60]
	}
	var systems int
	for _, l := range log {
		_ = l
		systems++
	}
	return &RunReport{
		Sheets: len(results), Systems: systems, Measures: len(measures),
		DurationMismatch: bad, Mismatches: mismatches,
	}, nil
}
