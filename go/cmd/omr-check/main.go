// Command omr-check — сверка этапов распознавания с эталонным проектом .omr.
// omr-check page.png reference.omr sheetNo
package main

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"image/png"
	"io"
	"log"
	"math"
	"os"

	"dieza-omr/internal/omr"
)

type refSheet struct {
	Scale struct {
		Interline struct {
			Main int `xml:"main,attr"`
		} `xml:"interline"`
		Line struct {
			Main int `xml:"main,attr"`
		} `xml:"line"`
	} `xml:"scale"`
	Systems []struct {
		Stacks []struct {
			Left  int `xml:"left,attr"`
			Right int `xml:"right,attr"`
		} `xml:"stack"`
		Staves []refStaff `xml:"part>staff"`
	} `xml:"page>system"`
	Staves []refStaff `xml:"-"`
}

type refStaff struct {
	Lines []struct {
		Pts []struct {
			X float64 `xml:"x,attr"`
			Y float64 `xml:"y,attr"`
		} `xml:"point"`
	} `xml:"lines>line"`
}

func main() {
	if len(os.Args) < 4 {
		log.Fatal("usage: omr-check page.png reference.omr sheetNo")
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	img, err := png.Decode(f)
	if err != nil {
		log.Fatal(err)
	}
	gray, w, h := omr.Gray(img)
	bin := omr.Binarize(gray, w, h, 51)
	sc := omr.ComputeScale(bin)
	staves := omr.FindStaves(bin, sc)

	zr, err := zip.OpenReader(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	var ref refSheet
	name := fmt.Sprintf("sheet#%s/sheet#%s.xml", os.Args[3], os.Args[3])
	for _, zf := range zr.File {
		if zf.Name == name {
			rc, _ := zf.Open()
			data, _ := io.ReadAll(rc)
			rc.Close()
			if err := xml.Unmarshal(data, &ref); err != nil {
				log.Fatal(err)
			}
			for _, s := range ref.Systems {
				ref.Staves = append(ref.Staves, s.Staves...)
			}
		}
	}
	fmt.Printf("масштаб: наш интервал=%d линия=%d | эталон интервал=%d линия=%d\n",
		sc.Interline, sc.Line, ref.Scale.Interline.Main, ref.Scale.Line.Main)
	fmt.Printf("станов: наш=%d эталон=%d\n", len(staves), len(ref.Staves))

	// сравнение положения линий: для каждого эталонного стана ближайший наш по первой линии
	var errSum float64
	var errN, matched int
	var maxErr float64
	for _, rs := range ref.Staves {
		if len(rs.Lines) < 5 || len(rs.Lines[0].Pts) == 0 {
			continue
		}
		mx := int(rs.Lines[0].Pts[len(rs.Lines[0].Pts)/2].X)
		ry := rs.Lines[0].Pts[len(rs.Lines[0].Pts)/2].Y
		bi, bd := -1, 1e9
		for i := range staves {
			d := math.Abs(staves[i].YAt(0, mx) - ry)
			if d < bd {
				bi, bd = i, d
			}
		}
		if bi < 0 || bd > float64(sc.Interline) {
			continue
		}
		matched++
		for li := 0; li < 5; li++ {
			for _, p := range rs.Lines[li].Pts {
				e := math.Abs(staves[bi].YAt(li, int(p.X)) - p.Y)
				errSum += e
				errN++
				maxErr = math.Max(maxErr, e)
			}
		}
	}
	compareSystems(bin, staves, sc, &ref)
	if errN > 0 {
		fmt.Printf("совпало станов: %d; средняя ошибка линий %.2f px, наибольшая %.1f px\n",
			matched, errSum/float64(errN), maxErr)
	}
}

func compareSystems(b *omr.Bin, staves []omr.Staff, sc omr.Scale, ref *refSheet) {
	systems := omr.GroupSystems(b, staves, sc)
	for i := range systems {
		omr.FindBarlines(b, staves, &systems[i], sc)
	}
	fmt.Printf("систем: наш=%d эталон=%d\n", len(systems), len(ref.Systems))
	var refN, hit, ourN int
	for _, s := range systems {
		ourN += len(s.Barlines)
	}
	for si, rs := range ref.Systems {
		want := map[int]bool{}
		for _, st := range rs.Stacks {
			for _, v := range []int{st.Left, st.Right} {
				dupe := false
				for k := range want {
					if abs(k-v) <= 8 {
						dupe = true
					}
				}
				if !dupe {
					want[v] = true
				}
			}
		}
		// ближайшая наша система по номеру
		if si >= len(systems) {
			refN += len(want)
			continue
		}
		for x := range want {
			refN++
			for _, ox := range systems[si].Barlines {
				if abs(ox-x) <= 8 {
					hit++
					break
				}
			}
		}
	}
	fmt.Printf("границы тактов: эталон=%d, найдено нами=%d, наших всего=%d\n", refN, hit, ourN)
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}
