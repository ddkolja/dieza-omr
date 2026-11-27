package dieza

import (
	"archive/zip"
	"testing"

	"dieza-omr/internal/ml"
)

// fillGray — заливка прямоугольника [y0,y1)x[x0,x1) значением v на сетке.
func fillGray(g *ml.Grid8, y0, x0, y1, x1 int, v uint8) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if y >= 0 && y < g.H && x >= 0 && x < g.W {
				g.Pix[y*g.W+x] = v
			}
		}
	}
}

func mkBlackHead(x, y float64, staff int) *ml.Chord {
	h := &ml.Obj{ID: nextObjID(), Kind: "head", Hk: "black", Pitch: 0,
		X0: x - 2, X1: x + 2, Y0: y - 2, Y1: y + 2, Cx: x, Cy: y, W: 4, H: 4, Staff: staff}
	return &ml.Chord{X: x, Heads: []*ml.Obj{h}, Alters: map[int]string{}}
}

// ------------------------------------------------------------------ FillHeads

// TestFillHeadsBelowThreshold — меньше 10 чёрных головок: страница ничего не решает,
// fill_heads не трогает аккорды.
func TestFillHeadsBelowThreshold(t *testing.T) {
	gn := ml.NewGrid8(50, 50)
	for i := range gn.Pix {
		gn.Pix[i] = 255
	}
	sx := 10.0
	c := &ml.Chord{X: 10, StemX: &sx, Void: true, Alters: map[int]string{},
		Heads: []*ml.Obj{{ID: nextObjID(), X0: 8, X1: 12, Y0: 8, Y1: 12, Cx: 10, Cy: 10, Hk: "half"}}}
	r := &ml.Result{Chords: map[int][]*ml.Chord{1: {c}}}
	FillHeads(gn, r)
	if !c.Void {
		t.Fatalf("с < 10 чёрными головками fill_heads не должен менять аккорд")
	}
}

// TestFillHeadsPromotesSolidVoidHead — пустая (по сети) головка без отверстия внутри —
// чётвертная, страница решает сама; настоящая пустая головка с отверстием остаётся
// пустой (подтверждает, что страница действительно показывает, как выглядит отверстие).
func TestFillHeadsPromotesSolidVoidHead(t *testing.T) {
	gn := ml.NewGrid8(400, 400)
	for i := range gn.Pix {
		gn.Pix[i] = 255 // бумага
	}
	chords := map[int][]*ml.Chord{1: {}}
	// 10 обычных чёрных головок (порог len(blacks) >= 10, и медиана чернил = 0).
	for i := 0; i < 10; i++ {
		x, y := float64(10+i*10), 300.0
		fillGray(gn, int(y)-2, int(x)-2, int(y)+2, int(x)+2, 0)
		chords[1] = append(chords[1], mkBlackHead(x, y, 1))
	}
	// настоящая пустая головка: кольцо чернил вокруг явного отверстия — показывает, как
	// на этой странице выглядит хорошо пропечатанная половинная (голова x0..x1=50..64,
	// y0..y1=50..64 — кольцо ровно по границе, отверстие внутри).
	fillGray(gn, 50, 50, 64, 64, 0)
	fillGray(gn, 53, 53, 61, 61, 255)
	sxHollow := 57.0
	hollowHead := &ml.Obj{ID: nextObjID(), X0: 50, X1: 64, Y0: 50, Y1: 64, Cx: 57, Cy: 57, W: 14, H: 14, Hk: "half"}
	hollowChord := &ml.Chord{X: 57, StemX: &sxHollow, Void: true, Alters: map[int]string{}, Heads: []*ml.Obj{hollowHead}}
	chords[1] = append(chords[1], hollowChord)
	// пустая (void) головка без отверстия — полностью залита чернилами.
	fillGray(gn, 100, 100, 114, 114, 0)
	sxSolid := 207.0
	solidHead := &ml.Obj{ID: nextObjID(), X0: 100, X1: 114, Y0: 100, Y1: 114, Cx: 107, Cy: 107, W: 14, H: 14, Hk: "half"}
	solidChord := &ml.Chord{X: 207, StemX: &sxSolid, Void: true, Alters: map[int]string{}, Heads: []*ml.Obj{solidHead}}
	chords[1] = append(chords[1], solidChord)

	r := &ml.Result{Chords: chords}
	FillHeads(gn, r)

	if !hollowChord.Void {
		t.Fatalf("настоящая пустая головка (с отверстием) не должна становиться чёрной")
	}
	if solidChord.Void {
		t.Fatalf("залитая чернилами 'пустая' головка должна стать чёрной (fill_heads)")
	}
	if solidHead.Hk != "black" {
		t.Fatalf("hk головки должен стать 'black', получил %q", solidHead.Hk)
	}
}

// ------------------------------------------------------------------ RecoverVoidHeads

// buildRecoverFixture — стан 0..80 (interline=IL=20), 10 чёрных головок (порог),
// свободный штиль (вне used) с чернильным кольцом вокруг отверстия на позиции k=2
// (yc=60) слева от штиля (ветка up=True): все проверки recover_void_heads проходят.
func buildRecoverFixture() (*ml.Grid8, *ml.Grid8, *ml.Result) {
	gn := ml.NewGrid8(400, 400)
	for i := range gn.Pix {
		gn.Pix[i] = 255
	}
	cls := ml.NewGrid8(400, 400) // весь ClassBG — без текста

	line := &ml.StaffLine{Xmin: 0, Xmax: 400, TopA: 0, TopB: 0, BotA: 0, BotB: 4 * ml.IL}
	st := &ml.MLStaff{ID: 1, Line: line, Left: 0, Right: 400}

	chords := map[int][]*ml.Chord{1: {}}
	for i := 0; i < 10; i++ {
		x, y := float64(300+i*8), 300.0
		fillGray(gn, int(y)-2, int(x)-2, int(y)+2, int(x)+2, 0)
		chords[1] = append(chords[1], mkBlackHead(x, y, 1))
	}

	// кольцо чернил вокруг отверстия (половинная нота без своей головки): по расчёту
	// геометрии recover_void_heads для стана interline=20, стан слева у штиля x=200,
	// y1(низ штиля)=70 — голова приходится на yc=60,cx=187.6.
	fillGray(gn, 46, 176, 75, 199, 0)
	fillGray(gn, 53, 183, 68, 192, 255)

	stem := &ml.Obj{ID: nextObjID(), Kind: "stem", X0: 199, X1: 201, Y0: 10, Y1: 70, Cx: 200, Cy: 40}

	r := &ml.Result{
		Staves:  []*ml.MLStaff{st},
		Systems: [][]*ml.MLStaff{{st}},
		Chords:  chords,
		Stems:   []*ml.Obj{stem},
	}
	return gn, cls, r
}

// TestRecoverVoidHeadsNoDuplicate — recover_void_heads находит пропущенную половинную
// на свободном штиле один раз; повторный вызов не создаёт дубля (штиль уже занят
// восстановленным аккордом).
func TestRecoverVoidHeadsNoDuplicate(t *testing.T) {
	gn, cls, r := buildRecoverFixture()

	before := 0
	for _, lst := range r.Chords {
		before += len(lst)
	}

	found := RecoverVoidHeads(gn, cls, r)
	if found != 1 {
		t.Fatalf("первый вызов: найдено %d, ожидал 1 восстановленную половинную", found)
	}
	after := 0
	for _, lst := range r.Chords {
		after += len(lst)
	}
	if after != before+1 {
		t.Fatalf("после первого вызова число аккордов=%d, ожидал %d", after, before+1)
	}

	found2 := RecoverVoidHeads(gn, cls, r)
	if found2 != 0 {
		t.Fatalf("повторный вызов нашёл %d новых половинных — дубль на том же штиле", found2)
	}
	after2 := 0
	for _, lst := range r.Chords {
		after2 += len(lst)
	}
	if after2 != after {
		t.Fatalf("повторный вызов изменил число аккордов: %d -> %d (ожидал без изменений)", after, after2)
	}
}

// ------------------------------------------------------------------ SplitStackedSystems / JoinSplitSystems

// mkMLStaffAtY — горизонтальный стан (как mkMLStaff) со сдвигом по Y (для нескольких
// станов, расположенных друг под другом на одной «стопке»).
func mkMLStaffAtY(id, left, right, topY int) *ml.MLStaff {
	line := &ml.StaffLine{Xmin: left, Xmax: right, TopA: 0, TopB: float64(topY), BotA: 0, BotB: float64(topY) + 4*ml.IL}
	return &ml.MLStaff{ID: id, Line: line, Left: left, Right: right}
}

// TestSplitStackedSystemsInvariant — восемь станов рукописи без общей скобки, текст под
// станами повторяется с периодом 2 (хор на двух строках текста под каждой парой станов):
// split_stacked_systems режет «систему» на 4 системы по 2 стана, не теряя и не
// размножая станы.
func TestSplitStackedSystemsInvariant(t *testing.T) {
	const n = 8
	cls := ml.NewGrid8(400, n*120)
	system := make([]*ml.MLStaff, n)
	for i := 0; i < n; i++ {
		system[i] = mkMLStaffAtY(i+1, 0, 400, i*120)
	}
	// текст под гэпами 0,2,4,6 (внутри пары станов), ничего под 1,3,5 (между парами).
	for i := 0; i < n-1; i++ {
		if i%2 != 0 {
			continue
		}
		y0 := i*120 + 83
		y1 := i*120 + 117
		for y := y0; y < y1; y++ {
			for x := 0; x < 400; x++ {
				cls.Pix[y*cls.W+x] = ml.ClassText
			}
		}
	}
	r := &ml.Result{
		Systems: [][]*ml.MLStaff{system},
		Bars:    map[int][]float64{},
		Sysbars: map[int][]ml.SysBar{},
		Clefs:   map[int][]*ml.Obj{},
	}

	changed := SplitStackedSystems(cls, r)
	if !changed {
		t.Fatalf("ожидал, что split_stacked_systems разрежет систему из %d станов", n)
	}
	total := 0
	for _, sy := range r.Systems {
		total += len(sy)
	}
	if total != n {
		t.Fatalf("после split общее число станов=%d, ожидал %d (ни один стан не должен теряться/размножаться)", total, n)
	}
	if len(r.Systems) != 4 {
		t.Fatalf("ожидал 4 системы по 2 стана (период 2), получил %d систем", len(r.Systems))
	}
	for i, sy := range r.Systems {
		if len(sy) != 2 {
			t.Fatalf("система %d: %d станов, ожидал 2", i, len(sy))
		}
	}
}

// TestJoinSplitSystemsInvariant — два стана с совпадающими тактовыми чертами, напечатанные
// близко друг к другу без общей скобки, join_split_systems объединяет в одну систему;
// третья система, стоящая далеко, остаётся отдельной. Общее число станов не меняется.
func TestJoinSplitSystemsInvariant(t *testing.T) {
	// Join склеивает только ГРУППЫ станов (≥2 каждая) — одинокие строки (мелодия,
	// унисонный хор) остаются сами собой; значит, каждая система здесь уже двустанная.
	a1, a2 := mkMLStaffAtY(1, 0, 400, 0), mkMLStaffAtY(2, 0, 400, 100)
	b1, b2 := mkMLStaffAtY(3, 0, 400, 220), mkMLStaffAtY(4, 0, 400, 320)
	c1, c2 := mkMLStaffAtY(5, 0, 400, 600), mkMLStaffAtY(6, 0, 400, 700)

	bars := map[int][]float64{
		1: {100, 200, 300},
		3: {101, 201, 299}, // те же тактовые черты (с точностью до 1.2*IL), системы A и B рядом
		5: {},              // система C далеко — тактовые черты не важны, зазор сам отсекает
	}
	r := &ml.Result{
		Systems: [][]*ml.MLStaff{{a1, a2}, {b1, b2}, {c1, c2}},
		Bars:    bars,
		Sysbars: map[int][]ml.SysBar{},
	}
	for si, sy := range r.Systems {
		for k, st := range sy {
			st.System, st.IndexInSystem = si, k
		}
	}

	totalBefore := 0
	for _, sy := range r.Systems {
		totalBefore += len(sy)
	}

	changed := JoinSplitSystems(r)
	if !changed {
		t.Fatalf("ожидал объединение двух близких групп станов с совпадающими тактовыми чертами")
	}
	totalAfter := 0
	for _, sy := range r.Systems {
		totalAfter += len(sy)
	}
	if totalAfter != totalBefore {
		t.Fatalf("join_split_systems изменил общее число станов: %d -> %d", totalBefore, totalAfter)
	}
	if len(r.Systems) != 2 {
		t.Fatalf("ожидал 2 системы (объединённые A+B + далёкая C), получил %d", len(r.Systems))
	}
	if len(r.Systems[0]) != 4 {
		t.Fatalf("первая система должна содержать 4 объединённых стана (A+B), получил %d", len(r.Systems[0]))
	}
	if len(r.Systems[1]) != 2 {
		t.Fatalf("вторая (далёкая) система должна остаться парой C, получил %d", len(r.Systems[1]))
	}
}

// ------------------------------------------------------------------ Assemble

// TestAssembleWritesMXL — assemble() на синтетической двутактовой странице (как
// TestBuildMeasuresFromPagesInvariants) пишет валидный score.mxl с записью score.musicxml.
func TestAssembleWritesMXL(t *testing.T) {
	pages := []*PageInfo{{Res: buildTwoBarResult()}}
	dir := t.TempDir()

	res, err := Assemble(pages, dir, "Test Score", "original")
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	if res.Measures == 0 {
		t.Fatalf("assemble вернул 0 тактов")
	}

	mxlPath := dir + "/score.mxl"
	zr, err := zip.OpenReader(mxlPath)
	if err != nil {
		t.Fatalf("score.mxl не открывается как zip: %v", err)
	}
	defer zr.Close()
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"mimetype", "META-INF/container.xml", "score.musicxml"} {
		if !names[want] {
			t.Fatalf("score.mxl не содержит %q", want)
		}
	}
}
