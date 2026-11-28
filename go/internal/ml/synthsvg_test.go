package ml

import (
	"bytes"
	"context"
	"image"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"dieza-omr/internal/testutil"
)

func TestSynthSVGExistingMusicXML(t *testing.T) {
	for _, name := range []string{"verovio", "resvg"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("integration requires %s: %v", name, err)
		}
	}
	source := "../../../corpus/verified/reference-candidates/viskov-kheruvimskaya.musicxml"
	out := filepath.Join(t.TempDir(), "dataset")
	gen := func(out string) TrainingTile {
		t.Helper()
		if err := GenerateSyntheticPage(context.Background(), source, out, 1, 42); err != nil {
			t.Fatal(err)
		}
		pair := TrainingPair{filepath.Join(out, "tile.png"), filepath.Join(out, "tile_label.png")}
		tile, err := pair.Load()
		if err != nil {
			t.Fatal(err)
		}
		return tile
	}
	a := gen(out)
	b := gen(filepath.Join(t.TempDir(), "repeat"))
	if a.Width != b.Width || a.Height != b.Height || !bytes.Equal(a.Gray, b.Gray) || !bytes.Equal(a.Labels, b.Labels) {
		t.Fatal("same source, page and seed did not produce identical pixels")
	}
	summary, err := InspectTrainingData(out)
	if err != nil || summary.Pairs != 1 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	for _, id := range []uint8{ClassBG, ClassStaff, ClassHeadBlack, ClassHeadHalf, ClassHeadWhole, ClassStem, ClassBeam, ClassFlag, ClassRestQuarter, ClassClefG, ClassClefF, ClassKeyFlat, ClassBarline, ClassDot, ClassTimesig, ClassText} {
		if summary.ClassPixels[id] == 0 {
			t.Errorf("no %s pixels", ClassNames[id])
		}
	}
	for i, id := range a.Labels {
		if (id == ClassBG) != (a.Gray[i] == 255) {
			t.Fatalf("ink/label mismatch at pixel %d (gray=%d, class=%d)", i, a.Gray[i], id)
		}
	}
}

func TestSynthSVGCoordinatesAndOverlap(t *testing.T) {
	resvg, err := exec.LookPath("resvg")
	if err != nil {
		t.Skipf("integration requires resvg: %v", err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="20" height="20" viewBox="0 0 20 20">
 <defs><g id="E0A3-page"><rect width="4" height="4"/></g></defs>
 <g class="staff" transform="translate(2 3)"><path d="M0 2H12" stroke="black" stroke-width="2"/>
 <g class="layer"><g class="beam"><polygon points="0,8 4,8 4,10 0,10"/>
 <g class="note"><g class="notehead"><use xlink:href="#E0A3-page" transform="translate(4 0)"/></g></g></g></g>
 <g class="ledgerLines above"><path d="M0 6H12" stroke="black" stroke-width="2" /></g>
 </g></svg>`)
	tile, err := rasterSyntheticSVG(context.Background(), resvg, svg)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		x, y int
		id   uint8
	}{
		{0, 0, ClassBG}, {3, 4, ClassStaff}, {7, 3, ClassHeadHalf}, {7, 4, ClassHeadHalf}, {3, 8, ClassLedger}, {3, 11, ClassBeam},
	} {
		if got := tile.Labels[p.y*tile.Width+p.x]; got != p.id {
			t.Errorf("pixel (%d,%d)=%s, want %s", p.x, p.y, ClassNames[got], ClassNames[p.id])
		}
	}
}

func TestSynthMissingRasterizerDoesNotWrite(t *testing.T) {
	bin := t.TempDir()
	// Dependency detection must fail before running this placeholder.
	if err := os.WriteFile(filepath.Join(bin, "verovio"+testutil.ExeSuffix()), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	out := filepath.Join(t.TempDir(), "dataset")
	err := GenerateSyntheticPage(context.Background(), "unused.musicxml", out, 1, 42)
	if err == nil || !strings.Contains(err.Error(), "requires resvg CLI") {
		t.Fatalf("expected resvg diagnostic, got %v", err)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		t.Fatalf("unexpected output state: %v", err)
	}
}

type synthWithoutMask struct{}

func (synthWithoutMask) XML(*rand.Rand) string { return "" }
func (synthWithoutMask) LabelMap(image.Image, SynthParams) ([]uint8, int, int) {
	return nil, 0, 0
}

func TestLegacySynthRefusesMissingMask(t *testing.T) {
	g := SynthImageGenerator{RenderFn: func(string, SynthParams) (image.Image, error) {
		return image.NewGray(image.Rect(0, 0, 512, 512)), nil
	}}
	gray, labels, ok := g.GenerateTile(synthWithoutMask{}, SynthParams{Resolution: 1}, rand.New(rand.NewSource(42)))
	if ok || gray != nil || labels != nil {
		t.Fatal("accepted a render without an independent mask")
	}
}
