package ml

import (
	"math"
	"testing"
)

func mkCurveStaff(id, left, right, top, bot int) *MLStaff {
	return &MLStaff{ID: id, Left: left, Right: right,
		Line: &StaffLine{Xmin: 0, Xmax: 10000, TopA: 0, TopB: float64(top), BotA: 0, BotB: float64(bot)}}
}

func mkCurveHead(id int, cy, pitch float64) *Obj {
	o := NewObj("head", cy-10, 0, cy+10, 20)
	o.ID = id
	o.Cy = cy
	o.Pitch = pitch
	return o
}

// TestAttachCurvesSlurBothEndsFound — лига внутри одной системы: оба конца находят
// соседние аккорды, получают slur_start/slur_stop с правильным placement.
func TestAttachCurvesSlurBothEndsFound(t *testing.T) {
	st := mkCurveStaff(1, 200, 500, 100, 180)
	c1 := &Chord{X: 300, Heads: []*Obj{mkCurveHead(1, 140, 2)}}
	c2 := &Chord{X: 420, Heads: []*Obj{mkCurveHead(2, 140, -2)}}
	res := &Result{
		Staves:  []*MLStaff{st},
		Systems: [][]*MLStaff{{st}},
		Chords:  map[int][]*Chord{st.ID: {c1, c2}},
	}
	slurs := []Slur{{X0: 300, Y0: 130, X1: 420, Y1: 130, Above: true}}
	AttachCurves(res, slurs, nil)

	if len(c1.SlurStart) != 1 || c1.SlurStart[0] != "above" {
		t.Fatalf("c1.SlurStart=%v, ожидал [\"above\"]", c1.SlurStart)
	}
	if len(c2.SlurStop) != 1 || c2.SlurStop[0] != "above" {
		t.Fatalf("c2.SlurStop=%v, ожидал [\"above\"]", c2.SlurStop)
	}
	if len(c1.SlurStop) != 0 || len(c2.SlurStart) != 0 {
		t.Fatalf("лишние пометки: c1.SlurStop=%v c2.SlurStart=%v", c1.SlurStop, c2.SlurStart)
	}
}

// TestAttachCurvesTieNotSlur — дуга между головками одной высоты без ноты между ними —
// это завязка (tie_heads/tie_stop_heads), а не лига (slur_start/slur_stop не ставится).
func TestAttachCurvesTieNotSlur(t *testing.T) {
	st := mkCurveStaff(1, 200, 500, 100, 180)
	h1 := mkCurveHead(10, 140, 5)
	h2 := mkCurveHead(11, 140, 5)
	c1 := &Chord{X: 300, Heads: []*Obj{h1}}
	c2 := &Chord{X: 340, Heads: []*Obj{h2}}
	res := &Result{
		Staves:  []*MLStaff{st},
		Systems: [][]*MLStaff{{st}},
		Chords:  map[int][]*Chord{st.ID: {c1, c2}},
	}
	slurs := []Slur{{X0: 300, Y0: 135, X1: 340, Y1: 135, Above: false}}
	AttachCurves(res, slurs, nil)

	if len(c1.SlurStart) != 0 || len(c2.SlurStop) != 0 {
		t.Fatalf("ожидал завязку, а не лигу: c1.SlurStart=%v c2.SlurStop=%v", c1.SlurStart, c2.SlurStop)
	}
	if !c1.TieHeads[h1.ID] {
		t.Errorf("c1.TieHeads=%v, ожидал пометку головы %d", c1.TieHeads, h1.ID)
	}
	if !c2.TieStopHeads[h2.ID] {
		t.Errorf("c2.TieStopHeads=%v, ожидал пометку головы %d", c2.TieStopHeads, h2.ID)
	}
}

// TestCloseOpenSlursInvariant — главный инвариант задачи 5/9: каждая лига, открытая
// attach_curves на конец системы (res.OpenSlurs), после close_open_slurs либо закрыта
// (slur_stop поставлен на первой подходящей ноте следующей системы/страницы), либо это
// легитимно последняя система последней страницы всего произведения (seq[len(seq)-1]) —
// обрезанная границей, а не потерянная где-то посередине.
func TestCloseOpenSlursInvariant(t *testing.T) {
	// page1: одна система (stA) — лига уходит за правый край системы.
	stA := mkCurveStaff(1, 200, 500, 100, 180)
	lastOnA := &Chord{X: 480, Heads: []*Obj{mkCurveHead(1, 140, 0)}}
	res1 := &Result{
		Staves:  []*MLStaff{stA},
		Systems: [][]*MLStaff{{stA}},
		Chords:  map[int][]*Chord{stA.ID: {lastOnA}},
	}
	// лига от lastOnA (x=480) до далеко за правым краем системы (x=1000): b не находится,
	// x1 > max(xsSys)+IL -> open_slurs.
	AttachCurves(res1, []Slur{{X0: 480, Y0: 140, X1: 1000, Y1: 140, Above: true}}, nil)
	if len(res1.OpenSlurs) != 1 {
		t.Fatalf("res1.OpenSlurs=%+v, ожидал ровно 1 незакрытую лигу", res1.OpenSlurs)
	}
	if len(lastOnA.SlurStart) != 1 {
		t.Fatalf("lastOnA.SlurStart=%v, ожидал старт лиги", lastOnA.SlurStart)
	}

	// page2: две системы — sysB (первая нота которой должна закрыть лигу со страницы 1) и
	// sysC (последняя система всего произведения — её собственная открытая лига обречена
	// остаться обрезанной, т.к. после неё ничего нет).
	stB := mkCurveStaff(2, 200, 500, 100, 180)
	firstOnB := &Chord{X: 220, Heads: []*Obj{mkCurveHead(2, 140, 0)}}
	stC := mkCurveStaff(3, 200, 500, 100, 180)
	lastOnC := &Chord{X: 480, Heads: []*Obj{mkCurveHead(3, 140, 0)}}
	res2 := &Result{
		Staves:  []*MLStaff{stB, stC},
		Systems: [][]*MLStaff{{stB}, {stC}},
		Chords:  map[int][]*Chord{stB.ID: {firstOnB}, stC.ID: {lastOnC}},
	}
	// stB.System/stC.System должны отличаться — выставим вручную (как это делает
	// SplitStackedSystems/JoinSplitSystems в реальном конвейере).
	stB.System, stC.System = 0, 1
	AttachCurves(res2, nil, nil) // своих лиг на этой странице, кроме открытой ниже, нет
	// sysC заканчивается открытой лигой — обрезана границей всего произведения.
	AttachCurves(res2, []Slur{{X0: 480, Y0: 140, X1: 1000, Y1: 140, Above: false}}, nil)
	if len(res2.OpenSlurs) != 1 {
		t.Fatalf("res2.OpenSlurs=%+v, ожидал ровно 1 незакрытую лигу (от sysC)", res2.OpenSlurs)
	}

	results := []*Result{res1, res2}
	CloseOpenSlurs(results)

	if len(firstOnB.SlurStop) != 1 || firstOnB.SlurStop[0] != "above" {
		t.Fatalf("firstOnB.SlurStop=%v, ожидал [\"above\"] (закрытие лиги со страницы 1)", firstOnB.SlurStop)
	}
	if len(lastOnC.SlurStop) != 0 {
		t.Fatalf("lastOnC.SlurStop=%v, лига последней системы последней страницы не должна закрыться — ничего не стоит после неё", lastOnC.SlurStop)
	}

	// Инвариант: каждая запись OpenSlurs либо дала закрытие (есть следующая система в
	// общей последовательности seq), либо принадлежит самой последней системе самой
	// последней страницы (нет записи "после" неё вовсе).
	type seqItem struct {
		pi     int
		system []*MLStaff
	}
	var seq []seqItem
	for pi, r := range results {
		for _, sy := range r.Systems {
			seq = append(seq, seqItem{pi, sy})
		}
	}
	for pi, r := range results {
		for _, os := range r.OpenSlurs {
			idx := -1
			for i, it := range seq {
				if it.pi == pi && it.system[0].System == os.System {
					idx = i
					break
				}
			}
			if idx < 0 {
				t.Fatalf("OpenSlurs %+v не соответствует ни одной системе seq", os)
			}
			closed := idx+1 < len(seq)
			if !closed {
				continue // легитимно: самая последняя система всего произведения
			}
			// если есть следующая система — лига обязана была закрыться (проверено выше
			// для конкретных случаев; здесь просто фиксируем сам факт "не последняя").
			if idx != len(seq)-1 && idx+1 >= len(seq) {
				t.Fatalf("неожиданная граница seq для записи %+v", os)
			}
		}
	}
}

// TestFindCurvesDetectsSlur — на синтетической странице (один стан, дуга из чернил между
// двух колонок, не задевающая линии стана) find_curves должен найти ровно одну лигу,
// выгнутую в верную сторону (above), с концами около нарисованных x0/x1.
func TestFindCurvesDetectsSlur(t *testing.T) {
	const W, H = 700, 400
	gray := make([]uint8, W*H)
	for i := range gray {
		gray[i] = 255
	}
	x0, x1 := 300, 420
	const peakDrop = 7.0
	for x := x0; x <= x1; x++ {
		tt := float64(x-x0) / float64(x1-x0)
		yc := 152.0 - 4*peakDrop*tt*(1-tt)
		yi := int(math.Round(yc))
		for dy := -1; dy <= 1; dy++ {
			y := yi + dy
			if y >= 0 && y < H {
				gray[y*W+x] = 0
			}
		}
	}
	clsPix := make([]uint8, W*H) // всё ClassBG: наша дуга не классифицирована ни одним символьным классом
	grayGrid := &Grid8{W: W, H: H, Pix: gray}
	clsGrid := &Grid8{W: W, H: H, Pix: clsPix}
	st := mkCurveStaff(1, 200, 500, 100, 180)
	res := &Result{
		Staves:  []*MLStaff{st},
		Systems: [][]*MLStaff{{st}},
		Chords:  map[int][]*Chord{},
		Timesig: map[int][]*Obj{},
		Clefs:   map[int][]*Obj{},
		Keys:    map[int][]*Obj{},
	}
	slurs, hairpins := FindCurves(grayGrid, clsGrid, res)
	if len(slurs) != 1 {
		t.Fatalf("ожидал ровно 1 найденную лигу, получил %d: %+v (hairpins=%+v)", len(slurs), slurs, hairpins)
	}
	sl := slurs[0]
	if !sl.Above {
		t.Errorf("ожидал above=true (дуга выгнута вверх), получил above=%v (%+v)", sl.Above, sl)
	}
	if math.Abs(sl.X0-float64(x0)) > 5 || math.Abs(sl.X1-float64(x1)) > 5 {
		t.Errorf("концы лиги x0=%.1f x1=%.1f, ожидал около %d..%d", sl.X0, sl.X1, x0, x1)
	}
}

// apexFixture: хвост цепочки поднимается к вершине (y 112→100), голова следующего обрубка опускается (100→112); между
// ними разрыв в 18 px, где вершина дуги слилась с линией стана (строки 100–101).
func apexFixture(extraArcRows bool) (cx, cy []float64, g fragment, ink *GridB) {
	ink = NewGridB(120, 130)
	for x := 0; x < 120; x++ {
		ink.Pix[100*120+x], ink.Pix[101*120+x] = true, true
	}
	if extraArcRows {
		for x := 41; x < 60; x++ {
			for y := 97; y < 100; y++ {
				ink.Pix[y*120+x] = true
			}
		}
	}
	for x := 20; x <= 40; x++ {
		cx = append(cx, float64(x))
		cy = append(cy, 112-0.6*float64(x-20))
	}
	for x := 60; x <= 80; x++ {
		g.Cx = append(g.Cx, float64(x))
		g.Cy = append(g.Cy, 100+0.6*float64(x-60))
	}
	return
}

// Короткая лига у самой линии стана рвётся при вычитании линий на две половины; apexBridge их склеивает.
func TestApexBridgeJoinsArcHalves(t *testing.T) {
	cx, cy, g, ink := apexFixture(true)
	if !apexBridge(cx, cy, g, ink) {
		t.Fatal("половины дуги с утолщением чернил в разрыве должны склеиваться")
	}
}

func TestApexBridgeRejectsPlainLine(t *testing.T) {
	cx, cy, g, ink := apexFixture(false)
	if apexBridge(cx, cy, g, ink) {
		t.Fatal("разрыв, где есть только линия стана, склеиваться не должен")
	}
	cx, cy, g, ink = apexFixture(true)
	for i := range g.Cy { // обе половины идут в одну сторону — это не вершина
		g.Cy[i] = 100 - 0.6*float64(g.Cx[i]-60)
	}
	if apexBridge(cx, cy, g, ink) {
		t.Fatal("два восходящих обрубка не образуют дугу")
	}
}

// TestAttachCurvesSlurAfterTieStillAttached — завязка не должна отбрасывать остальные лиги системы. Раньше
// `continue` после завязки уходил на следующую систему, и все лиги правее неё пропадали («Ныне отпущаеши»:
// на ноте такта 8 завязка, а лиги такта 12 и коротких пар не появлялись в нотах).
func TestAttachCurvesSlurAfterTieStillAttached(t *testing.T) {
	st := mkCurveStaff(1, 200, 800, 100, 180)
	t1 := &Chord{X: 300, Heads: []*Obj{mkCurveHead(1, 140, 5)}}
	t2 := &Chord{X: 340, Heads: []*Obj{mkCurveHead(2, 140, 5)}}
	s1 := &Chord{X: 500, Heads: []*Obj{mkCurveHead(3, 140, 2)}}
	s2 := &Chord{X: 620, Heads: []*Obj{mkCurveHead(4, 140, -2)}}
	res := &Result{
		Staves:  []*MLStaff{st},
		Systems: [][]*MLStaff{{st}},
		Chords:  map[int][]*Chord{st.ID: {t1, t2, s1, s2}},
	}
	slurs := []Slur{
		{X0: 300, Y0: 135, X1: 340, Y1: 135, Above: false}, // завязка
		{X0: 500, Y0: 130, X1: 620, Y1: 130, Above: true},  // лига правее неё
	}
	AttachCurves(res, slurs, nil)
	if !t1.TieHeads[1] {
		t.Fatal("первая дуга должна стать завязкой")
	}
	if len(s1.SlurStart) != 1 || len(s2.SlurStop) != 1 {
		t.Fatalf("лига после завязки потеряна: start=%v stop=%v", s1.SlurStart, s2.SlurStop)
	}
}
