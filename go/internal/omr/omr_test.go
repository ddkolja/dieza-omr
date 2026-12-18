package omr

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func drawRect(b *Bin, x0, y0, x1, y1 int) {
	for y := max(0, y0); y <= min(b.H-1, y1); y++ {
		for x := max(0, x0); x <= min(b.W-1, x1); x++ {
			b.Pix[y*b.W+x] = true
		}
	}
}

// makeSyntheticScorePage creates a synthetic binary page with staves, system-joining
// left barlines, internal barlines, double final barline, and a false note-stem.
func makeSyntheticScorePage(w, h, interline, lineThick int, staffTops []int, systemGroups [][]int, barXs []int, slope float64) *Bin {
	b := &Bin{W: w, H: h, Pix: make([]bool, w*h)}
	left, right := 80, w-80
	for _, yTop := range staffTops {
		for l := 0; l < 5; l++ {
			baseY := float64(yTop + l*interline)
			for x := left; x <= right; x++ {
				yc := int(math.Round(baseY + slope*float64(x)))
				for dy := 0; dy < lineThick; dy++ {
					yy := yc + dy
					if yy >= 0 && yy < h {
						b.Pix[yy*w+x] = true
					}
				}
			}
		}
	}
	for _, grp := range systemGroups {
		if len(grp) > 1 {
			topY := int(math.Round(float64(staffTops[grp[0]])))
			botY := int(math.Round(float64(staffTops[grp[len(grp)-1]]+4*interline))) + lineThick - 1
			drawRect(b, left, topY, left+2, botY)
		}
		topY := int(math.Round(float64(staffTops[grp[0]])))
		botY := int(math.Round(float64(staffTops[grp[len(grp)-1]]+4*interline))) + lineThick - 1
		for _, bx := range barXs {
			drawRect(b, bx, topY, bx+1, botY)
		}
	}
	return b
}

func TestBinAt(t *testing.T) {
	b := &Bin{W: 3, H: 2, Pix: []bool{
		true, false, true,
		false, true, false,
	}}
	tests := []struct {
		x, y int
		want bool
	}{
		{0, 0, true},
		{1, 0, false},
		{2, 0, true},
		{1, 1, true},
		{-1, 0, false},
		{0, -1, false},
		{3, 0, false},
		{0, 2, false},
	}
	for _, tc := range tests {
		if got := b.At(tc.x, tc.y); got != tc.want {
			t.Errorf("At(%d,%d) = %v, want %v", tc.x, tc.y, got, tc.want)
		}
	}
}

func TestGrayWithOffsetBounds(t *testing.T) {
	rect := image.Rect(10, 20, 14, 23)
	img := image.NewRGBA(rect)
	img.Set(10, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	img.Set(11, 20, color.RGBA{R: 0, G: 0, B: 0, A: 255})
	img.Set(12, 21, color.RGBA{R: 200, G: 100, B: 50, A: 255})

	pix, w, h := Gray(img)
	if w != 4 || h != 3 || len(pix) != 12 {
		t.Fatalf("Gray dims = %dx%d len=%d, want 4x3 len=12", w, h, len(pix))
	}
	if pix[0] != 255 {
		t.Errorf("white pixel = %d, want 255", pix[0])
	}
	if pix[1] != 0 {
		t.Errorf("black pixel = %d, want 0", pix[1])
	}
	want := uint8((299*200 + 587*100 + 114*50) / 1000)
	if diff := int(pix[1*w+2]) - int(want); diff < -1 || diff > 1 {
		t.Errorf("colored pixel = %d, want ~%d", pix[1*w+2], want)
	}
}

func TestBinarizeAndSqrt(t *testing.T) {
	t.Run("uniform white yields no ink", func(t *testing.T) {
		w, h := 32, 32
		gray := make([]uint8, w*h)
		for i := range gray {
			gray[i] = 240
		}
		bin := Binarize(gray, w, h, 15)
		for i, px := range bin.Pix {
			if px {
				t.Fatalf("pixel %d unexpectedly marked ink on uniform white", i)
			}
		}
	})

	t.Run("thin line and block on white background", func(t *testing.T) {
		w, h := 64, 64
		gray := make([]uint8, w*h)
		for i := range gray {
			gray[i] = 245
		}
		for x := 8; x < 56; x++ {
			gray[20*w+x] = 20
			gray[21*w+x] = 20
		}
		for y := 30; y < 50; y++ {
			for x := 25; x < 40; x++ {
				gray[y*w+x] = 15
			}
		}
		bin := Binarize(gray, w, h, 21)
		if !bin.At(30, 20) || !bin.At(32, 40) {
			t.Fatal("expected dark line and block pixels to be binarized as ink")
		}
		if bin.At(2, 2) || bin.At(60, 60) {
			t.Fatal("expected background corners to remain white")
		}
	})

	if got := sqrt(-5); got != 0 {
		t.Errorf("sqrt(-5) = %v, want 0", got)
	}
	if got := sqrt(0); got != 0 {
		t.Errorf("sqrt(0) = %v, want 0", got)
	}
	if got := sqrt(144); math.Abs(got-12) > 1e-9 {
		t.Errorf("sqrt(144) = %v, want 12", got)
	}
}

func TestComputeScale(t *testing.T) {
	b := makeSyntheticScorePage(600, 240, 12, 2, []int{60}, [][]int{{0}}, nil, 0)
	sc := ComputeScale(b)
	if sc.Line != 2 {
		t.Errorf("Line = %d, want 2", sc.Line)
	}
	if sc.Interline != 12 {
		t.Errorf("Interline = %d, want 12", sc.Interline)
	}

	empty := &Bin{W: 40, H: 40, Pix: make([]bool, 40*40)}
	scEmpty := ComputeScale(empty)
	if scEmpty.Line != 1 || scEmpty.Interline != 4 {
		t.Errorf("empty ComputeScale = %+v, want {Line:1 Interline:4}", scEmpty)
	}
}

func TestStaffYAt(t *testing.T) {
	empty := &Staff{Slope: 0.1}
	if got := empty.YAt(0, 50); got != 0 {
		t.Errorf("empty YAt = %v, want 0", got)
	}

	st := &Staff{
		Slope: 0.25,
		Lines: [5][]Pt{
			{{X: 100, Y: 50}, {X: 200, Y: 70}, {X: 300, Y: 90}},
		},
	}
	tests := []struct {
		x    int
		want float64
	}{
		{80, 45},   // left extrapolation: 50 + 0.25*(80-100)
		{100, 50},  // exact first vertex
		{150, 60},  // midpoint between (100,50) and (200,70)
		{250, 80},  // midpoint between (200,70) and (300,90)
		{340, 100}, // right extrapolation: 90 + 0.25*(340-300)
	}
	for _, tc := range tests {
		if got := st.YAt(0, tc.x); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("YAt(0,%d) = %v, want %v", tc.x, got, tc.want)
		}
	}
}

func TestLongestRunAndExtent(t *testing.T) {
	if got := longestRun(nil, 32); len(got) != 0 {
		t.Errorf("longestRun(nil) = %v, want empty", got)
	}
	pts := []Pt{
		{X: 16, Y: 10}, {X: 48, Y: 10}, // short run: span 32
		{X: 144, Y: 10}, {X: 176, Y: 10}, {X: 240, Y: 10}, {X: 272, Y: 10}, // gap 64 <= 67.2, span 128
	}
	got := longestRun(pts, 32)
	if len(got) != 4 || got[0].X != 144 || got[3].X != 272 {
		t.Errorf("longestRun = %+v, want 4 pts starting at 144", got)
	}

	st := &Staff{
		Lines: [5][]Pt{
			{},
			{{X: 96, Y: 10}, {X: 500, Y: 10}},
			{{X: 80, Y: 20}, {X: 480, Y: 20}},
		},
	}
	l, r := extent(st)
	if l != 80 || r != 500 {
		t.Errorf("extent = (%d,%d), want (80,500)", l, r)
	}
}

func TestEstimateSkewAndFindStaves(t *testing.T) {
	const w, h = 1200, 560
	staffTops := []int{60, 160, 310, 410}
	b := makeSyntheticScorePage(w, h, 12, 2, staffTops, [][]int{{0, 1}, {2, 3}}, []int{300, 600, 900}, 0)
	sc := ComputeScale(b)
	staves := FindStaves(b, sc)
	if len(staves) != 4 {
		t.Fatalf("FindStaves found %d staves, want 4", len(staves))
	}
	for i, st := range staves {
		y0 := st.YAt(0, 600)
		want := float64(staffTops[i])
		if math.Abs(y0-want) > 2.5 {
			t.Errorf("staff %d YAt(0,600) = %.2f, want ~%.2f", i, y0, want)
		}
		if st.Left > 120 || st.Right < w-130 {
			t.Errorf("staff %d extent = [%d,%d], expected ~[80,%d]", i, st.Left, st.Right, w-80)
		}
	}

	// Slanted single-staff test for EstimateSkew
	slanted := makeSyntheticScorePage(1000, 220, 12, 2, []int{80}, [][]int{{0}}, nil, 0.005)
	m := longRuns(slanted, 60)
	gotSlope := EstimateSkew(m, slanted.W, slanted.H)
	if math.Abs(gotSlope-0.005) > 0.001 {
		t.Errorf("EstimateSkew = %.5f, want ~0.005", gotSlope)
	}
}

func TestGroupSystemsAndFindBarlines(t *testing.T) {
	const w, h = 1200, 580
	staffTops := []int{60, 160, 320, 420}
	barXs := []int{350, 700, 1118}
	b := makeSyntheticScorePage(w, h, 12, 2, staffTops, [][]int{{0, 1}, {2, 3}}, barXs, 0)
	// Add a double final barline close to 1118 to exercise adjacent barline merging
	drawRect(b, 1122, staffTops[0], 1124, staffTops[1]+4*12)
	// Add a false vertical line (note stem) only in staff 0, NOT spanning the inter-staff gap
	drawRect(b, 500, staffTops[0], 502, staffTops[0]+4*12)

	sc := ComputeScale(b)
	staves := FindStaves(b, sc)
	if len(staves) != 4 {
		t.Fatalf("FindStaves found %d staves, want 4", len(staves))
	}

	// Reverse order to verify GroupSystems sorts top-to-bottom before grouping
	shuffled := []Staff{staves[3], staves[2], staves[1], staves[0]}
	systems := GroupSystems(b, shuffled, sc)
	if len(systems) != 2 {
		t.Fatalf("GroupSystems returned %d systems, want 2", len(systems))
	}
	if len(systems[0].Staves) != 2 || len(systems[1].Staves) != 2 {
		t.Fatalf("unexpected system staff counts: %+v", systems)
	}

	// Empty system is a safe no-op
	emptySys := System{}
	FindBarlines(b, shuffled, &emptySys, sc)
	if len(emptySys.Barlines) != 0 {
		t.Errorf("empty system barlines = %v, want none", emptySys.Barlines)
	}

	FindBarlines(b, shuffled, &systems[0], sc)
	if len(systems[0].Barlines) < 3 {
		t.Fatalf("expected >= 3 barlines (left + internals + final), got %v", systems[0].Barlines)
	}
	for _, bx := range systems[0].Barlines {
		if abs(bx-500) <= 5 {
			t.Errorf("note stem at x=500 falsely detected as barline: %v", systems[0].Barlines)
		}
	}

	// Single-staff system exercises the len(sys.Staves)==1 branch of FindBarlines
	single := makeSyntheticScorePage(900, 200, 12, 2, []int{60}, [][]int{{0}}, []int{80, 400, 818}, 0)
	scSingle := ComputeScale(single)
	stSingle := FindStaves(single, scSingle)
	if len(stSingle) != 1 {
		t.Fatalf("single FindStaves = %d, want 1", len(stSingle))
	}
	singleSys := GroupSystems(single, stSingle, scSingle)
	FindBarlines(single, stSingle, &singleSys[0], scSingle)
	if len(singleSys[0].Barlines) != 3 {
		t.Errorf("single-staff barlines = %v, want 3 barlines (~80, 400, 818)", singleSys[0].Barlines)
	}

	if got := InkFraction(b, 350, 100, 100); got != 0 {
		t.Errorf("InkFraction with empty interval = %v, want 0", got)
	}
	if got := InkFraction(b, 350, float64(staffTops[0]), float64(staffTops[1])); got < 0.9 {
		t.Errorf("InkFraction on barline = %v, want >= 0.9", got)
	}
}
