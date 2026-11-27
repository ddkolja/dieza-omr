package dieza

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"sort"
	"strconv"
)

// SYMBOL_TAGS — reader.py: SYMBOL_TAGS.
var symbolTags = map[string]bool{
	"head": true, "stem": true, "flag": true, "augmentation-dot": true, "rest": true,
	"barline": true, "staff-barline": true, "clef": true, "alter": true, "lyric-item": true,
	"slur": true, "dynamics": true, "wedge": true, "articulation": true, "fermata": true,
	"time-whole": true, "time-pair": true, "key": true, "word": true, "sentence": true,
	"ledger": true, "beam": true, "beam-hook": true, "small-beam": true, "head-chord": true,
	"rest-chord": true,
}

// projXML — структура .omr sheet XML (достаточно для чтения детекций).
type projXML struct {
	Picture struct {
		W string `xml:"width,attr"`
		H string `xml:"height,attr"`
	} `xml:"picture"`
	Scale struct {
		Interline struct {
			Main string `xml:"main,attr"`
		} `xml:"interline"`
		BlackHead struct {
			MeanWidth  string `xml:"mean-width,attr"`
			MeanHeight string `xml:"mean-height,attr"`
		} `xml:"black-head"`
		Line struct {
			Max string `xml:"max,attr"`
		} `xml:"line"`
	} `xml:"scale"`
	Pages []pageXML `xml:"page"`
}

type pageXML struct {
	Systems []sysXML `xml:"system"`
}

type sysXML struct {
	Parts  []partXML  `xml:"part"`
	Stacks []stackXML `xml:"stack"`
	Sig    *sigXML    `xml:"sig"`
}

type partXML struct {
	Staves []staffXML `xml:"staff"`
}

type stackXML struct {
	Left  string `xml:"left,attr"`
	Right string `xml:"right,attr"`
}

type staffXML struct {
	ID    string    `xml:"id,attr"`
	Left  string    `xml:"left,attr"`
	Right string    `xml:"right,attr"`
	Lines *linesXML `xml:"lines"`
}

type linesXML struct {
	Line []lineXML `xml:"line"`
}

type lineXML struct {
	Points []pointXML `xml:"point"`
}

type pointXML struct {
	X string `xml:"x,attr"`
	Y string `xml:"y,attr"`
}

type sigXML struct {
	Inters    []intersChild `xml:"inters"`
	Relations struct {
		Items []relationXML `xml:"relation"`
	} `xml:"relations"`
}

type relationXML struct {
	Source string  `xml:"source,attr"`
	Target string  `xml:"target,attr"`
	Child  relNode `xml:",any"`
}

type intersChild struct {
	Nodes []symNode `xml:",any"`
}

type symNode struct {
	XMLName xml.Name
	ID      string       `xml:"id,attr"`
	Shape   string       `xml:"shape,attr"`
	Staff   string       `xml:"staff,attr"`
	Pitch   *float64Attr `xml:"pitch,attr"`
	Grade   string       `xml:"ctx-grade,attr"`
	Grade2  string       `xml:"grade,attr"`
	Value   string       `xml:"value,attr"`
	ValueEl *valueXML    `xml:"value"`
	Bounds  *boundsXML   `xml:"bounds"`
	Median  *medianXML   `xml:"median"`
	Extra   []xml.Attr   `xml:",any,attr"` // все остальные атрибуты (kind, glyph, …)
}

type float64Attr struct {
	Value float64
}

func (f *float64Attr) UnmarshalXMLAttr(a xml.Attr) error {
	v, err := strconv.ParseFloat(a.Value, 64)
	if err != nil {
		return err
	}
	f.Value = v
	return nil
}

type valueXML struct {
	Text string `xml:",chardata"`
}

type boundsXML struct {
	X string `xml:"x,attr"`
	Y string `xml:"y,attr"`
	W string `xml:"w,attr"`
	H string `xml:"h,attr"`
}

type medianXML struct {
	P1 pointXML `xml:"p1"`
	P2 pointXML `xml:"p2"`
}

type relNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
}

func parseFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func parseInt(s string) int {
	v, _ := strconv.ParseInt(s, 10, 64)
	return int(v)
}

// symFromXML — _sym(reader.py:83).
func symFromXML(e *symNode) *Sym {
	if e.Bounds == nil {
		return nil
	}
	s := &Sym{
		Kind:  e.XMLName.Local,
		Shape: e.Shape,
		X:     parseFloat(e.Bounds.X),
		Y:     parseFloat(e.Bounds.Y),
		W:     parseFloat(e.Bounds.W),
		H:     parseFloat(e.Bounds.H),
		Staff: 0,
		Attrs: map[string]any{},
	}
	if e.ID != "" {
		s.ID = parseInt(e.ID)
	}
	if e.Shape == "" {
		s.Shape = e.XMLName.Local
	}
	if e.Staff != "" {
		if v, err := strconv.Atoi(e.Staff); err == nil {
			s.Staff = v
		}
	}
	if e.Pitch != nil {
		s.Pitch = FP(e.Pitch.Value)
	}
	g := e.Grade
	if g == "" {
		g = e.Grade2
	}
	if g != "" {
		s.Grade = parseFloat(g)
	}
	if e.Value != "" {
		s.Attrs["value"] = e.Value
	}
	if e.ValueEl != nil && e.ValueEl.Text != "" {
		s.Attrs["value"] = e.ValueEl.Text
	}
	if s.Kind == "lyric-item" || s.Kind == "word" || s.Kind == "sentence" {
		t, _ := s.Attrs["value"].(string)
		if t == "" && e.ValueEl != nil {
			t = e.ValueEl.Text
		}
		s.Attrs["text"] = t
	}
	if e.Median != nil {
		s.Attrs["median"] = [2][2]float64{
			{parseFloat(e.Median.P1.X), parseFloat(e.Median.P1.Y)},
			{parseFloat(e.Median.P2.X), parseFloat(e.Median.P2.Y)},
		}
	}
	// Python: attrs = все атрибуты, кроме id/shape/staff/pitch (те «вынимаются»)
	popped := map[string]bool{"id": true, "shape": true, "staff": true, "pitch": true}
	for _, a := range e.Extra {
		if !popped[a.Name.Local] {
			s.Attrs[a.Name.Local] = a.Value
		}
	}
	s.CX = s.X + s.W/2
	s.CY = s.Y + s.H/2
	return s
}

// ReadSheet — read_sheet(reader.py:102).
func ReadSheet(z *zip.Reader, name string, number int) (*Sheet, error) {
	data, err := z.Open(name + "/" + name + ".xml")
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(data)
	data.Close()
	if err != nil {
		return nil, err
	}
	var root projXML
	if err := xml.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	// picture: width/height из атрибутов тега picture
	W, H := parseInt(root.Picture.W), parseInt(root.Picture.H)
	il := parseFloat(root.Scale.Interline.Main)
	headW := 1.3 * il
	headH := 1.05 * il
	if root.Scale.BlackHead.MeanWidth != "" {
		headW = parseFloat(root.Scale.BlackHead.MeanWidth)
	}
	if root.Scale.BlackHead.MeanHeight != "" {
		headH = parseFloat(root.Scale.BlackHead.MeanHeight)
	}
	lineT := 5.0
	if root.Scale.Line.Max != "" {
		lineT = parseFloat(root.Scale.Line.Max)
	}
	sh := &Sheet{
		Number: number, Width: W, Height: H, Interline: il,
		Staves: []*Staff{}, Systems: [][]int{}, Stacks: [][][2]int{},
		Syms: map[int]*Sym{}, StaffByID: map[int]*Staff{},
	}
	for _, page := range root.Pages {
		for _, system := range page.Systems {
			si := len(sh.Systems) // индекс системы по всему листу (Python: enumerate(root.iter('system')))
			var ids []int
			for _, part := range system.Parts {
				for _, st := range part.Staves {
					if st.Lines == nil {
						continue
					}
					if len(st.Lines.Line) != 5 {
						continue
					}
					s := &Staff{ID: parseInt(st.ID), Left: parseInt(st.Left), Right: parseInt(st.Right), System: si}
					for li, ln := range st.Lines.Line {
						for _, p := range ln.Points {
							s.Lines[li] = append(s.Lines[li], StaffPoint{parseFloat(p.X), parseFloat(p.Y)})
						}
					}
					sh.Staves = append(sh.Staves, s)
					sh.StaffByID[s.ID] = s
					ids = append(ids, s.ID)
				}
			}
			sh.Systems = append(sh.Systems, ids)
			var stacks [][2]int
			for _, k := range system.Stacks {
				stacks = append(stacks, [2]int{parseInt(k.Left), parseInt(k.Right)})
			}
			sh.Stacks = append(sh.Stacks, stacks)
			if system.Sig == nil {
				continue
			}
			// inters: прямые потомки тега inters
			for _, inter := range system.Sig.Inters {
				for i := range inter.Nodes {
					e := &inter.Nodes[i]
					if !symbolTags[e.XMLName.Local] {
						continue
					}
					s := symFromXML(e)
					if s == nil {
						continue
					}
					s.Attrs["system"] = si
					sh.Syms[s.ID] = s
					sh.SymsList = append(sh.SymsList, s)
				}
			}
			for _, r := range system.Sig.Relations.Items {
				child := r.Child
				attrs := map[string]any{}
				for _, a := range child.Attrs {
					attrs[a.Name.Local] = a.Value
				}
				sh.Rel = append(sh.Rel, Rel{Kind: child.XMLName.Local, Src: parseInt(r.Source), Tgt: parseInt(r.Target), Attrs: attrs})
			}
		}
	}
	// BINARY.png
	if f, err := z.Open(name + "/BINARY.png"); err == nil {
		imgData, _ := io.ReadAll(f)
		f.Close()
		if img, err := png.Decode(bytes.NewReader(imgData)); err == nil {
			sh.Binary = gridFromImage(img)
		}
	}
	if sh.Binary == nil {
		sh.Binary = NewGrid(make([][]bool, H))
		for y := range sh.Binary.Pix {
			sh.Binary.Pix[y] = make([]bool, W)
		}
	}
	sh.HeadW, sh.HeadH, sh.LineT = headW, headH, lineT
	return sh, nil
}

func gridFromImage(img image.Image) *Grid {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	g := &Grid{W: w, H: h, Pix: make([][]bool, h)}
	for y := 0; y < h; y++ {
		row := make([]bool, w)
		for x := 0; x < w; x++ {
			r, gg, bb, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			lum := (299*r + 587*gg + 114*bb) / 1000 // 16-bit → 16-bit luminance
			row[x] = lum < 128*257                  // < 128 в 8-битном эквиваленте
		}
		g.Pix[y] = row
	}
	return g
}

// ReadProject — read_project(reader.py:149): читает sheets из .omr zip по порядку sheet#N.
func ReadProject(path string) ([]*Sheet, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var names []string
	for _, zf := range z.File {
		name := zf.Name
		if len(name) >= 7 && name[:6] == "sheet#" {
			base := name
			if i := indexByte(base, '/'); i >= 0 {
				base = base[:i]
			}
			if !seen[base] {
				seen[base] = true
				names = append(names, base)
			}
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return sheetNum(names[i]) < sheetNum(names[j])
	})
	var out []*Sheet
	for i, n := range names {
		sh, err := ReadSheet(z, n, i+1)
		if err != nil {
			return nil, err
		}
		out = append(out, sh)
	}
	return out, nil
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func sheetNum(name string) int {
	// sheet#0001 → 1
	digits := ""
	for i := 0; i < len(name); i++ {
		if name[i] >= '0' && name[i] <= '9' {
			digits += string(name[i])
		} else if digits != "" {
			break
		}
	}
	n, _ := strconv.Atoi(digits)
	return n
}
