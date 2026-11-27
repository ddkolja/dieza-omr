package ml

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

// buildTimesigStaffFromTile — строит один MLStaff и минимальный ml.Result напрямую из
// РЕАЛЬНОЙ разметки (ground-truth классы из SVG, без ONNX): рамка стана, тактовые черты
// и глифы timesig берутся из фактических компонент (CompsOf), как и в Extract. StavesFrom
// (FindStaves, staff.go) здесь не используется: его допуски на шаг линий (6..18px)
// откалиброваны для normalize_page-конвейера (интерлайн приводится к TARGET_IL=20 перед
// ONNX-сегментацией) и слишком узки для "сырого" рендера Verovio без этой нормализации —
// это не относится к задаче 4/9 (чтение размера), поэтому стан собирается напрямую из
// bounding box класса staff, а не через поиск станов.
func buildTimesigStaffFromTile(t *testing.T, cls *Grid8) (*MLStaff, *Result) {
	t.Helper()
	minX, maxX, minY, maxY := cls.W, -1, cls.H, -1
	for y := 0; y < cls.H; y++ {
		for x := 0; x < cls.W; x++ {
			if cls.At(y, x) == ClassStaff {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < 0 {
		t.Fatalf("на синтетической странице не нашлось ни одного пикселя стана (ClassStaff)")
	}
	st := &MLStaff{ID: 1, System: 0, Left: minX, Right: maxX,
		Line: &StaffLine{Xmin: minX, Xmax: maxX, TopA: 0, TopB: float64(minY), BotA: 0, BotB: float64(maxY)}}

	barCs, _ := CompsOf(cls, []uint8{ClassBarline}, 20)
	var bars []float64
	for _, c := range barCs {
		bars = append(bars, float64(c.X0+c.X1)/2)
	}
	tsCs, _ := CompsOf(cls, []uint8{ClassTimesig}, 30)
	var tsObjs []*Obj
	for _, c := range tsCs {
		tsObjs = append(tsObjs, NewObj("time", float64(c.Y0), float64(c.X0), float64(c.Y1), float64(c.X1)))
	}
	headCs, _ := CompsOf(cls, []uint8{ClassHeadBlack, ClassHeadHalf, ClassHeadWhole}, 20)
	var chords []*Chord
	for _, c := range headCs {
		chords = append(chords, &Chord{X: float64(c.X0+c.X1) / 2})
	}

	res := &Result{
		Staves:  []*MLStaff{st},
		Systems: [][]*MLStaff{{st}},
		Bars:    map[int][]float64{st.ID: bars},
		Timesig: map[int][]*Obj{st.ID: tsObjs},
		Chords:  map[int][]*Chord{st.ID: chords},
		Sysbars: map[int][]SysBar{},
		Repeats: map[int][]Repeat{},
		Voltas:  map[int][]Volta{},
		Rests:   map[int][]*Obj{},
		Keys:    map[int][]*Obj{},
		Clefs:   map[int][]*Obj{},
		Meters:  map[int][]Meter{},
	}
	return st, res
}

// TestReadTimeSignaturesSynthetic — "проверенный эталон" (не подогнанный вручную):
// рендерим реальную партитуру через Verovio+resvg (data/timesig_fixture.musicxml: 4
// такта, явные смены размера 4/4 -> 3/4 -> (без смены) -> 2/4), классы — напрямую из
// SVG-разметки synthsvg.go (без ONNX), и проверяем, что ReadTimeSignatures читает все
// три объявленных размера по шрифтовым шаблонам (models/timesig-templates.npz, Leipzig)
// в правильном порядке по x.
func TestReadTimeSignaturesSynthetic(t *testing.T) {
	for _, name := range []string{"verovio", "resvg"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("integration requires %s: %v", name, err)
		}
	}
	out := filepath.Join(t.TempDir(), "dataset")
	if err := GenerateSyntheticPage(context.Background(), "data/timesig_fixture.musicxml", out, 1, 7); err != nil {
		t.Fatal(err)
	}
	pair := TrainingPair{ImagePath: filepath.Join(out, "tile.png"), MaskPath: filepath.Join(out, "tile_label.png")}
	tile, err := pair.Load()
	if err != nil {
		t.Fatal(err)
	}

	cls := &Grid8{W: tile.Width, H: tile.Height, Pix: tile.Labels}
	gray := &Grid8{W: tile.Width, H: tile.Height, Pix: tile.Gray}
	_, res := buildTimesigStaffFromTile(t, cls)
	if len(res.Timesig[1]) == 0 {
		t.Fatalf("на странице нет пикселей класса timesig — фикстура сломана")
	}

	ReadTimeSignatures(gray, cls, res)
	found := res.Meters[0]
	want := [][2]int{{4, 4}, {3, 4}, {2, 4}}
	if len(found) != len(want) {
		t.Fatalf("res.Meters[0] = %+v, ожидал %d чтений размера (%v)", found, len(want), want)
	}
	for i, w := range want {
		if found[i].Sig != w {
			t.Errorf("чтение %d: sig=%v (x=%.1f), ожидал %v", i, found[i].Sig, found[i].X, w)
		}
	}
	for i := 1; i < len(found); i++ {
		if found[i].X <= found[i-1].X {
			t.Errorf("чтения размера не по возрастанию x: found[%d].X=%.1f <= found[%d].X=%.1f", i, found[i].X, i-1, found[i-1].X)
		}
	}
}
