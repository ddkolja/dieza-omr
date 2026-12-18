// Command dieza-page — отладочный прогон страниц PDF через ту же цепочку, что worker, без БД.
//
//	dieza-page in.pdf out_prefix pages...
//
// Пишет out_prefix.full.musicxml, .noalign, .norepair, .neither — результаты с отключёнными стадиями
// подгонки ритма (repair_rhythm / align_rhythm), чтобы увидеть, какая из них портит длительности.
package main

import (
	"context"
	"fmt"
	"image/png"
	"log"
	"os"
	"os/exec"
	"sort"
	"strconv"

	"dieza-omr/internal/dieza"
	"dieza-omr/internal/ml"
)

func main() {
	if len(os.Args) < 4 {
		log.Fatal("usage: dieza-page in.pdf out_prefix pages...")
	}
	pdf, prefix := os.Args[1], os.Args[2]
	var results []*ml.Result
	lang := &ml.LangState{}
	for i, ps := range os.Args[3:] {
		page, _ := strconv.Atoi(ps)
		png1 := fmt.Sprintf("%s.p%d", prefix, page)
		if out, err := exec.Command("pdftoppm", "-gray", "-png", "-singlefile", "-f", ps, "-l", ps, "-r", "300", pdf, png1).CombinedOutput(); err != nil {
			log.Fatalf("pdftoppm: %v %s", err, out)
		}
		f, err := os.Open(png1 + ".png")
		if err != nil {
			log.Fatal(err)
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		b := img.Bounds()
		w, h := b.Dx(), b.Dy()
		gray := make([]uint8, w*h)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				gray[y*w+x] = uint8((299*r + 587*g + 114*bl) / 1000 >> 8)
			}
		}
		gray, w, h, _, il := ml.NormalizePage(gray, w, h)
		log.Printf("page %d: interline %.2f -> %dx%d", page, il, w, h)
		gray, rep := ml.RepairBarlines(gray, w, h)
		cls, _, err := ml.PredictONNX(context.Background(), gray, h, w)
		if err != nil {
			log.Fatal(err)
		}
		clsGrid := ml.NewGrid8(w, h)
		clsGrid.Pix = cls
		res := ml.Extract(clsGrid, nil, gray)
		if os.Getenv("DUMP_CHORDS") != "" && i == 0 {
			bc := ml.Bincount(clsGrid)
			fmt.Printf("CLS hist: %v\nBeamValid px=%d\n", bc, res.BeamValid.Count())
			bm := ml.Isin(clsGrid, []uint8{ml.ClassBeam})
			cs, _ := ml.Components(bm)
			big := 0
			for _, c := range cs {
				if c.Cnt >= 30 {
					big++
					if big <= 12 {
						fmt.Printf("BEAMCOMP y=%d..%d x=%d..%d cnt=%d\n", c.Y0, c.Y1, c.X0, c.X1, c.Cnt)
					}
				}
			}
			fmt.Printf("beam comps total=%d big=%d\n", len(cs), big)
		}
		if os.Getenv("DUMP_CHORDS") != "" && i == 0 && len(res.Staves) > 0 {
			for _, st := range res.Systems[0][:1] {
				cs := append([]*ml.Chord{}, res.Chords[st.ID]...)
				sort.Slice(cs, func(a, b int) bool { return cs[a].X < cs[b].X })
				for _, c := range cs {
					sx, tip, up := -1.0, -1.0, 0
					if c.StemX != nil {
						sx = *c.StemX
					}
					if c.Tip != nil {
						tip = *c.Tip
					}
					if c.Up != nil && *c.Up {
						up = 1
					}
					bw := 0
					if res.BeamValid != nil && sx >= 0 {
						for yy := 0; yy < h; yy++ {
							for xx := int(sx) - 6; xx <= int(sx)+6; xx++ {
								if xx >= 0 && xx < w && res.BeamValid.At(yy, xx) && yy > int(tip)-60 && yy < int(tip)+60 {
									bw++
								}
							}
						}
					}
					fmt.Printf("CH x=%.0f stem=%.0f tip=%.0f up=%d beams=%d flags=%d heads=%d beampx=%d\n", c.X, sx, tip, up, c.Beams, c.Flags, len(c.Heads), bw)
				}
			}
		}
		grayGrid := ml.NewGrid8(w, h)
		grayGrid.Pix = gray
		dieza.AnalysePage(grayGrid, clsGrid, res, lang, i == 0)
		dieza.InjectGapBarlines(res, rep, 1.0)
		log.Printf("page %d lyrics: detected=%q script=%q langs=%v probe=%v", page, lang.Detected, lang.Script, res.LyricLangs, lang.Probe)
		if os.Getenv("DUMP_HEADER") != "" && i == 0 {
			fmt.Printf("HEADER %v\n", res.Header)
			for _, st := range res.Systems[0] {
				for _, d := range res.Directions[st.ID] {
					fmt.Printf("DIR staff%d %+v\n", st.ID, d)
				}
			}
		}
		results = append(results, res)
		os.Remove(png1 + ".png")
	}
	for _, v := range []struct {
		name          string
		repair, align bool
	}{{"full", true, true}, {"noalign", true, false}, {"norepair", false, true}, {"neither", false, false}} {
		dieza.DebugSkipRepair, dieza.DebugSkipAlign = !v.repair, !v.align
		if _, err := dieza.RunPages(results, prefix+"."+v.name+".musicxml", "Сосна"); err != nil {
			log.Fatal(err)
		}
	}
}
