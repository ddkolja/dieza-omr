package dieza

import (
	"testing"

	"dieza-omr/internal/ml"
)

// mkMLStaff — минимальный горизонтальный стан (интерлайн 20px) для синтетических тестов
// pipeline.go.
func mkMLStaff(id, left, right int) *ml.MLStaff {
	line := &ml.StaffLine{Xmin: left, Xmax: right, TopA: 0, TopB: 0, BotA: 0, BotB: 4 * ml.IL}
	return &ml.MLStaff{ID: id, Line: line, Left: left, Right: right}
}

var objIDSeq = 10000

func nextObjID() int { objIDSeq++; return objIDSeq }

// mkQuarter — штилевая четвертная нота (одна головка, без штиля-направления — как
// нераспознанное направление штиля в одноголосной музыке).
func mkQuarter(x float64, staff int) *ml.Chord {
	up := true
	sx := x
	h := &ml.Obj{ID: nextObjID(), Kind: "head", Hk: "black", Pitch: 2.0, X0: x - 5, X1: x + 5,
		Y0: -5, Y1: 5, Cx: x, Cy: 0, W: 10, H: 10, Staff: staff}
	return &ml.Chord{X: x, StemX: &sx, Up: &up, Heads: []*ml.Obj{h}, Alters: map[int]string{}}
}

// mkHalf — штилевая половинная нота (для теста repair_rhythm нужна в другом месте).
func mkHalfNote(x float64, staff int) *ml.Chord {
	up := true
	sx := x
	h := &ml.Obj{ID: nextObjID(), Kind: "head", Hk: "half", Pitch: 2.0, X0: x - 5, X1: x + 5,
		Y0: -5, Y1: 5, Cx: x, Cy: 0, W: 10, H: 10, Staff: staff}
	return &ml.Chord{X: x, StemX: &sx, Up: &up, Heads: []*ml.Obj{h}, Void: true, Alters: map[int]string{}}
}

// buildTwoBarResult — одна страница, одна система, два стана (TREBLE/BASS по умолчанию),
// по 8 штилевых четвертей на стан, тактовая черта ровно посередине (x=200): два такта
// 4/4 по 4 четверти.
func buildTwoBarResult() *ml.Result {
	s1 := mkMLStaff(1, 0, 400)
	s2 := mkMLStaff(2, 0, 400)
	system := []*ml.MLStaff{s1, s2}
	xs := []float64{40, 80, 120, 160, 240, 280, 320, 360}
	chords := map[int][]*ml.Chord{1: {}, 2: {}}
	for _, st := range []int{1, 2} {
		for _, x := range xs {
			chords[st] = append(chords[st], mkQuarter(x, st))
		}
	}
	return &ml.Result{
		Staves:  system,
		Systems: [][]*ml.MLStaff{system},
		Sysbars: map[int][]ml.SysBar{0: {{X: 200, N: 2}}},
		Repeats: map[int][]ml.Repeat{},
		Voltas:  map[int][]ml.Volta{},
		Chords:  chords,
		Rests:   map[int][]*ml.Obj{},
		Bars:    map[int][]float64{},
		Keys:    map[int][]*ml.Obj{},
		Clefs:   map[int][]*ml.Obj{},
		Timesig: map[int][]*ml.Obj{},
	}
}

// TestBuildMeasuresFromPagesInvariants — паритет инвариантами (план задачи 1/9): сумма
// длительностей такта = размеру, число голосов/станов стабильно.
func TestBuildMeasuresFromPagesInvariants(t *testing.T) {
	pages := []*PageInfo{{Res: buildTwoBarResult()}}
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
	if len(measures) != 2 {
		t.Fatalf("ожидал 2 такта (тактовая черта ровно посередине), получил %d", len(measures))
	}
	if len(log) != 1 {
		t.Fatalf("ожидал одну запись лога (одна система), получил %d", len(log))
	}
	if log[0].Measures != 2 {
		t.Fatalf("log.Measures=%d, ожидал 2", log[0].Measures)
	}

	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	RepairRhythm(measures)
	AlignRhythm(measures)

	if len(measures) != 2 {
		t.Fatalf("после split/infer получил %d тактов, ожидал 2", len(measures))
	}
	for i, m := range measures {
		if m.Meter == nil {
			t.Fatalf("такт %d: размер не определён", i)
		}
		if m.Meter.RatString() != "1" { // 4/4 сокращается к 1 (big.Rat)
			t.Fatalf("такт %d: размер=%s, ожидал 4/4 (\"1\")", i, m.Meter.RatString())
		}
		nonEmpty := 0
		for key, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			nonEmpty++
			sum := RF(0)
			for _, e := range evs {
				sum = rfAdd(sum, e.Dur)
			}
			if sum.Cmp(m.Meter) != 0 {
				t.Fatalf("такт %d голос %v: сумма длительностей=%s, размер=%s", i, key, sum.RatString(), m.Meter.RatString())
			}
		}
		if nonEmpty == 0 {
			t.Fatalf("такт %d: нет ни одного заполненного голоса", i)
		}
	}
}

// TestRepairRhythmFixesWrongDuration — repair_rhythm: четверть, читанная как половинная
// (лишний штиль/флаг), правится минимальной ценой до суммы = размеру такта.
func TestRepairRhythmFixesWrongDuration(t *testing.T) {
	notes := []Note{{Step: "C", Octave: 4}}
	e1 := &Event{X: 0, Dur: RF(1, 4), Base: RF(1, 4), Notes: notes}
	e2 := &Event{X: 10, Dur: RF(1, 4), Base: RF(1, 4), Notes: notes}
	e3 := &Event{X: 20, Dur: RF(1, 4), Base: RF(1, 4), Notes: notes}
	e4 := &Event{X: 30, Dur: RF(1, 2), Base: RF(1, 2), Notes: notes} // должна быть 1/4
	m := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{{0, 1}: {e1, e2, e3, e4}}}

	fixed := RepairRhythm([]*Measure{m})
	if fixed == 0 {
		t.Fatalf("repair_rhythm не внёс ни одной правки")
	}
	sum := RF(0)
	for _, e := range m.Voices[[2]int{0, 1}] {
		sum = rfAdd(sum, e.Dur)
	}
	if sum.Cmp(m.Meter) != 0 {
		t.Fatalf("после repair_rhythm сумма=%s, ожидал размер такта=%s", sum.RatString(), m.Meter.RatString())
	}
}

// TestMarkPickupDetectsAnacrusis — mark_pickup: короткий первый такт, где все поющие
// голоса согласны о длине, становится затактом с этой длиной как «размером».
func TestMarkPickupDetectsAnacrusis(t *testing.T) {
	notes := []Note{{Step: "C", Octave: 4}}
	first := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{
		{0, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}},
	}}
	second := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{
		{0, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}, {X: 10, Dur: RF(3, 4), Notes: notes}},
	}}
	MarkPickup([]*Measure{first, second})
	if !first.Pickup {
		t.Fatalf("затакт не распознан")
	}
	if first.Meter.Cmp(RF(1, 4)) != 0 {
		t.Fatalf("размер затакта=%s, ожидал 1/4", first.Meter.RatString())
	}
}

// TestFullMeasureRestsFillsBar — одиночная пауза в такте растягивается на весь такт.
func TestFullMeasureRestsFillsBar(t *testing.T) {
	m := &Measure{Meter: RF(3, 4), Voices: map[[2]int][]*Event{
		{0, 1}: {{X: 0, Dur: RF(1, 4), Base: RF(1, 4)}},
	}}
	FullMeasureRests([]*Measure{m})
	e := m.Voices[[2]int{0, 1}][0]
	if e.Dur.Cmp(RF(3, 4)) != 0 {
		t.Fatalf("пауза не растянута на весь такт: dur=%s", e.Dur.RatString())
	}
}

// TestBuildMeasuresRepeatsVoltasInvariant — паритет инвариантами (план задачи 3/9,
// bars.py/pipeline.py): репризы (forward/backward) и вольта (ending) на известном
// входе ложатся на ПРАВИЛЬНЫЕ такты по их левому/правому краю, а число тактов не
// меняется от одного их присутствия (bars.go только помечает уже найденные тактовые
// черты, не создаёт новых). Та же сетка такта (две четверти по 4 ноты, черта на x=200),
// что в TestBuildMeasuresFromPagesInvariants, плюс:
//   - forward-реприза у левого края такта 0 (x=0 ~ hx)
//   - backward-реприза у правого края такта 0 / левого края такта 1 (x=200)
//   - закрытая вольта №1 над тактом 1 (x0=200..x1=400, closed)
func TestBuildMeasuresRepeatsVoltasInvariant(t *testing.T) {
	res := buildTwoBarResult()
	res.Repeats[0] = []ml.Repeat{
		{X: 0, Kind: "forward"},
		{X: 200, Kind: "backward"},
	}
	res.Voltas[0] = []ml.Volta{
		{X0: 200, X1: 400, Closed: true},
	}
	pages := []*PageInfo{{Res: res}}
	maps := PartMaps(pages)
	ratio := TwoVoiceRatio(pages, maps)
	chordal := ChordalStaves(pages, maps)
	var single []int
	for k, v := range ratio {
		if v < 0.08 {
			single = append(single, k)
		}
	}

	measures, _ := BuildMeasuresFromPages(pages, single, chordal, nil)
	if len(measures) != 2 {
		t.Fatalf("репризы/вольта не должны менять число тактов: ожидал 2, получил %d", len(measures))
	}
	m0, m1 := measures[0], measures[1]

	if m0.BarLeft != "forward" {
		t.Fatalf("такт 0: BarLeft=%q, ожидал \"forward\" (реприза у левого края)", m0.BarLeft)
	}
	if m0.BarRight != "backward" {
		t.Fatalf("такт 0: BarRight=%q, ожидал \"backward\" (реприза у правого края)", m0.BarRight)
	}
	if m1.BarLeft != "" {
		t.Fatalf("такт 1: BarLeft=%q, ожидал пусто (forward-реприза относится только к такту 0)", m1.BarLeft)
	}
	if m1.BarRight != "" {
		t.Fatalf("такт 1: BarRight=%q, ожидал пусто (backward-реприза относится только к такту 0)", m1.BarRight)
	}

	if m0.EndingStart != "" || m0.EndingStop != nil {
		t.Fatalf("такт 0: вольта не покрывает этот такт, EndingStart/Stop должны быть пусты, получил start=%q stop=%v",
			m0.EndingStart, m0.EndingStop)
	}
	if m1.EndingStart != "1" {
		t.Fatalf("такт 1: EndingStart=%q, ожидал \"1\" (первая вольта у левого края такта 1)", m1.EndingStart)
	}
	if m1.EndingStop == nil || (*m1.EndingStop)[0] != 1 || (*m1.EndingStop)[1] != "stop" {
		t.Fatalf("такт 1: EndingStop=%v, ожидал (1, \"stop\") (закрытая вольта)", m1.EndingStop)
	}
}

// buildMeterChangeResult — та же геометрия, что у buildTwoBarResult (система 0..400,
// черта на x=200), но смена размера после черты: такт 0 — 4 четверти (4/4), такт 1 —
// только 3 четверти (3/4), и res.Meters[0] несёт явное чтение (timesig.go, задача 4/9)
// смены размера сразу после черты x=200.
func buildMeterChangeResult() *ml.Result {
	s1 := mkMLStaff(1, 0, 400)
	s2 := mkMLStaff(2, 0, 400)
	system := []*ml.MLStaff{s1, s2}
	xs1 := []float64{40, 80, 120, 160}
	xs2 := []float64{240, 280, 320}
	chords := map[int][]*ml.Chord{1: {}, 2: {}}
	for _, st := range []int{1, 2} {
		for _, x := range xs1 {
			chords[st] = append(chords[st], mkQuarter(x, st))
		}
		for _, x := range xs2 {
			chords[st] = append(chords[st], mkQuarter(x, st))
		}
	}
	return &ml.Result{
		Staves:  system,
		Systems: [][]*ml.MLStaff{system},
		Sysbars: map[int][]ml.SysBar{0: {{X: 200, N: 2}}},
		Repeats: map[int][]ml.Repeat{},
		Voltas:  map[int][]ml.Volta{},
		Chords:  chords,
		Rests:   map[int][]*ml.Obj{},
		Bars:    map[int][]float64{},
		Keys:    map[int][]*ml.Obj{},
		Clefs:   map[int][]*ml.Obj{},
		Timesig: map[int][]*ml.Obj{},
		Meters:  map[int][]ml.Meter{0: {{X: 201, Sig: [2]int{3, 4}, Sym: ""}}},
	}
}

// TestBuildMeasuresMetersInvariant — паритет инвариантами (план задачи 4/9, timesig.py):
// чтение размера после тактовой черты (res.Meters) ставится на такт, который начинается
// этой чертой, не трогая предыдущий; после полной сборки (SplitByX/InferMeters/
// SplitMeasures/...) сумма длительностей каждого голоса такта равна ПРОЧИТАННОМУ размеру
// (а не выведенному по умолчанию), что и есть требуемый инвариант «размер согласован с
// суммой длительностей такта».
func TestBuildMeasuresMetersInvariant(t *testing.T) {
	res := buildMeterChangeResult()
	pages := []*PageInfo{{Res: res}}
	maps := PartMaps(pages)
	ratio := TwoVoiceRatio(pages, maps)
	chordal := ChordalStaves(pages, maps)
	var single []int
	for k, v := range ratio {
		if v < 0.08 {
			single = append(single, k)
		}
	}

	measures, _ := BuildMeasuresFromPages(pages, single, chordal, nil)
	if len(measures) != 2 {
		t.Fatalf("ожидал 2 такта, получил %d", len(measures))
	}
	m0, m1 := measures[0], measures[1]
	if m0.TimeSig != nil {
		t.Fatalf("такт 0: TimeSig=%v, ожидал nil (явного чтения до него не было)", *m0.TimeSig)
	}
	if m1.TimeSig == nil || *m1.TimeSig != [2]int{3, 4} {
		t.Fatalf("такт 1: TimeSig=%v, ожидал [3 4] (смена размера сразу после черты x=200)", m1.TimeSig)
	}

	measures = SplitByX(measures)
	meters := InferMeters(measures, "")
	measures = SplitMeasures(measures, meters)
	MarkPickup(measures)
	FullMeasureRests(measures)
	RepairRhythm(measures)
	AlignRhythm(measures)

	if len(measures) != 2 {
		t.Fatalf("после split/infer получил %d тактов, ожидал 2", len(measures))
	}
	wantMeter := []string{"1", "3/4"} // 4/4 сокращается к 1 (big.Rat), 3/4 — к себе
	for i, m := range measures {
		if m.Meter == nil {
			t.Fatalf("такт %d: размер не определён", i)
		}
		if m.Meter.RatString() != wantMeter[i] {
			t.Fatalf("такт %d: InferMeters дал размер=%s, ожидал %s (из явного чтения timesig)", i, m.Meter.RatString(), wantMeter[i])
		}
		nonEmpty := 0
		for key, evs := range m.Voices {
			if len(evs) == 0 {
				continue
			}
			nonEmpty++
			sum := RF(0)
			for _, e := range evs {
				sum = rfAdd(sum, e.Dur)
			}
			if sum.Cmp(m.Meter) != 0 {
				t.Fatalf("такт %d голос %v: сумма длительностей=%s, размер=%s", i, key, sum.RatString(), m.Meter.RatString())
			}
		}
		if nonEmpty == 0 {
			t.Fatalf("такт %d: нет ни одного заполненного голоса", i)
		}
	}
}

// TestBuildMeasuresMetersCarryAcrossSystems — carry (timesig.py build_measures: "time
// signature printed after the last barline of a system: it opens the next one"):
// система 1 читает смену размера на 3/4 у своего самого последнего такта (без черты
// после неё — такт обрывается границей системы); следующая система, у которой СВОИХ
// чтений размера нет, получает этот размер по carry на первый такт.
func TestBuildMeasuresMetersCarryAcrossSystems(t *testing.T) {
	s1 := mkMLStaff(1, 0, 200)
	system1 := []*ml.MLStaff{s1}
	s2 := mkMLStaff(2, 0, 120)
	s2.System = 1
	system2 := []*ml.MLStaff{s2}

	chords := map[int][]*ml.Chord{
		1: {mkQuarter(40, 1), mkQuarter(80, 1), mkQuarter(120, 1), mkQuarter(160, 1)}, // 4/4
		2: {mkQuarter(20, 2), mkQuarter(60, 2), mkQuarter(100, 2)},                   // 3/4 (унаследован carry'ом)
	}
	res := &ml.Result{
		Staves:  append(append([]*ml.MLStaff{}, system1...), system2...),
		Systems: [][]*ml.MLStaff{system1, system2},
		Sysbars: map[int][]ml.SysBar{0: {}, 1: {}},
		Repeats: map[int][]ml.Repeat{},
		Voltas:  map[int][]ml.Volta{},
		Chords:  chords,
		Rests:   map[int][]*ml.Obj{},
		Bars:    map[int][]float64{},
		Keys:    map[int][]*ml.Obj{},
		Clefs:   map[int][]*ml.Obj{},
		Timesig: map[int][]*ml.Obj{},
		// смена размера на 3/4 рядом с правым краем системы 0 (x=199, в пределах
		// 1.5*IL=30 от её правого края 200) — ни одного такта внутри системы 0 она не
		// меняет (нет черты после неё), но становится carry для системы 1.
		Meters: map[int][]ml.Meter{0: {{X: 199, Sig: [2]int{3, 4}, Sym: ""}}},
	}

	pages := []*PageInfo{{Res: res}}
	maps := PartMaps(pages)
	ratio := TwoVoiceRatio(pages, maps)
	chordal := ChordalStaves(pages, maps)
	var single []int
	for k, v := range ratio {
		if v < 0.08 {
			single = append(single, k)
		}
	}

	measures, _ := BuildMeasuresFromPages(pages, single, chordal, nil)
	if len(measures) != 2 {
		t.Fatalf("ожидал 2 такта (по одному на систему, без тактовых черт внутри систем), получил %d", len(measures))
	}
	m0, m1 := measures[0], measures[1]
	if m0.System != 0 || m1.System != 1 {
		t.Fatalf("ожидал такты по одному на системы 0 и 1, получил System=%d,%d", m0.System, m1.System)
	}
	if m0.TimeSig != nil {
		t.Fatalf("такт системы 0: TimeSig=%v, ожидал nil (чтение 3/4 относится к НАЧАЛУ следующей системы, не к этому такту)", *m0.TimeSig)
	}
	if m1.TimeSig == nil || *m1.TimeSig != [2]int{3, 4} {
		t.Fatalf("такт системы 1: TimeSig=%v, ожидал [3 4] (carry от конца системы 0)", m1.TimeSig)
	}
}

// TestMarkPickupToleratesOutlierVoice — один голос с лишней нотой (например, ложная голова
// из обозначения темпа) не отменяет затакт, если остальные голоса согласны о длине.
func TestMarkPickupToleratesOutlierVoice(t *testing.T) {
	notes := []Note{{Step: "C", Octave: 4}}
	first := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{
		{0, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}, {X: 5, Dur: RF(1, 4), Notes: notes}},
		{1, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}},
		{2, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}},
		{3, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}},
	}}
	full := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{
		{0, 1}: {{X: 0, Dur: RF(1), Notes: notes}},
	}}
	MarkPickup([]*Measure{first, full})
	if !first.Pickup || first.Meter.Cmp(RF(1, 4)) != 0 {
		t.Fatalf("затакт с голосом-выбросом не распознан: pickup=%v meter=%s", first.Pickup, first.Meter.RatString())
	}
}

// TestMarkPickupRejectsSplitVoices — голоса разошлись поровну: затакт не объявляется.
func TestMarkPickupRejectsSplitVoices(t *testing.T) {
	notes := []Note{{Step: "C", Octave: 4}}
	first := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{
		{0, 1}: {{X: 0, Dur: RF(1, 4), Notes: notes}},
		{1, 1}: {{X: 0, Dur: RF(1, 2), Notes: notes}},
	}}
	full := &Measure{Meter: RF(1), Voices: map[[2]int][]*Event{{0, 1}: {{X: 0, Dur: RF(1), Notes: notes}}}}
	MarkPickup([]*Measure{first, full})
	if first.Pickup {
		t.Fatalf("затакт объявлен при расхождении голосов")
	}
}
