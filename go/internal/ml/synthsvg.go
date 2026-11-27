package ml

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// GenerateSyntheticPage engraves one MusicXML page and writes one paired dataset
// into a new output directory. It requires Verovio and resvg on PATH.
func GenerateSyntheticPage(ctx context.Context, source, output string, page int, seed int64) error {
	if page < 1 {
		return fmt.Errorf("page must be positive")
	}
	if _, err := os.Lstat(output); err == nil {
		return fmt.Errorf("output directory %q already exists; choose a new directory", output)
	} else if !os.IsNotExist(err) {
		return err
	}
	verovio, err := exec.LookPath("verovio")
	if err != nil {
		return fmt.Errorf("synthetic data requires Verovio CLI (verovio on PATH): %w", err)
	}
	resvg, err := exec.LookPath("resvg")
	if err != nil {
		return fmt.Errorf("synthetic data requires resvg CLI (transparent SVG-to-PNG rasterizer, resvg on PATH): %w", err)
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return err
	}
	rng := rand.New(rand.NewSource(seed))
	// Keep the coordinate system fixed across raster passes, varying engraving
	// parameters before (and only before) the page is rendered.
	svg, err := synthCommand(ctx, nil, verovio, "-f", "xml", "-p", strconv.Itoa(page), "-s", "100", "-x", strconv.Itoa(1+rng.Intn(2147483646)),
		"--spacing-staff", strconv.Itoa(10+rng.Intn(5)), "--font", "Leipzig", "--header", "none", "--footer", "none", "--smufl-text-font", "none", "-o", "-", source)
	if err != nil {
		return err
	}
	tile, err := rasterSyntheticSVG(ctx, resvg, svg)
	if err != nil {
		return err
	}
	if err := os.Mkdir(output, 0755); err != nil {
		return err
	}
	var created []string
	written := false
	defer func() {
		if !written {
			// Remove only the files created by this invocation in its new directory.
			for _, path := range created {
				_ = os.Remove(path)
			}
			_ = os.Remove(output)
		}
	}()
	for i, name := range []string{"tile.png", "tile_label.png"} {
		pix := tile.Gray
		if i == 1 {
			pix = tile.Labels
		}
		path := filepath.Join(output, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		created = append(created, path)
		err = png.Encode(f, &image.Gray{Pix: pix, Stride: tile.Width, Rect: image.Rect(0, 0, tile.Width, tile.Height)})
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	written = true
	return nil
}

func synthCommand(ctx context.Context, input []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func rasterSyntheticSVG(ctx context.Context, resvg string, svg []byte) (TrainingTile, error) {
	draws, err := synthSVGDraws(svg)
	if err != nil {
		return TrainingTile{}, fmt.Errorf("Verovio SVG: %w", err)
	}
	render := func(svg []byte) (image.Image, error) {
		data, err := synthCommand(ctx, svg, resvg, "-", "-c")
		if err != nil {
			return nil, err
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("resvg output: %w", err)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxTrainingPixels/cfg.Height {
			return nil, fmt.Errorf("resvg output dimensions %dx%d out of range", cfg.Width, cfg.Height)
		}
		return png.Decode(bytes.NewReader(data))
	}
	original, err := render(svg)
	if err != nil {
		return TrainingTile{}, err
	}
	bounds := original.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	tile := TrainingTile{w, h, make([]uint8, w*h), make([]uint8, w*h)}
	coverage := make([]uint8, w*h)
	var present [NClasses]bool
	for _, d := range draws {
		present[d.class] = true
	}
	// Highest coverage wins. Equal coverage prefers known symbols to Other,
	// then higher class ID (e.g. noteheads over staff lines).
	for step := 0; step < NClasses-1; step++ {
		id := uint8(step)
		if step == 0 {
			id = ClassOther
		}
		if !present[id] {
			continue
		}
		mask, err := render(isolateSynthClass(svg, draws, id))
		if err != nil {
			return TrainingTile{}, fmt.Errorf("rasterize %s mask: %w", ClassNames[id], err)
		}
		if mask.Bounds() != bounds {
			return TrainingTile{}, fmt.Errorf("%s mask size differs from engraving", ClassNames[id])
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				_, _, _, a := mask.At(x, y).RGBA()
				i := y*w + x
				if alpha := uint8(a >> 8); alpha > 0 && alpha >= coverage[i] {
					coverage[i], tile.Labels[i] = alpha, id
				}
			}
		}
	}
	known := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := original.At(x, y).RGBA()
			i := y*w + x
			if (a > 0) != (coverage[i] > 0) {
				return TrainingTile{}, fmt.Errorf("engraving/mask coverage differs at (%d,%d)", x, y)
			}
			// RGBA returns premultiplied channels; composite onto white.
			tile.Gray[i] = uint8((299*r+587*g+114*b)/1000/257 + 255 - (a >> 8))
			known = known || (tile.Labels[i] != ClassBG && tile.Labels[i] != ClassOther)
		}
	}
	if !known {
		return TrainingTile{}, fmt.Errorf("engraving contains no supported notation pixels")
	}
	return tile, nil
}

// Hide draw leaves, not entire semantic groups (a beam can contain notes and
// stems). Preserve defs, styles, text layout, viewport, z-order and transforms.
func isolateSynthClass(svg []byte, draws []synthDraw, id uint8) []byte {
	var out bytes.Buffer
	last := 0
	for _, d := range draws {
		if d.class == id {
			continue
		}
		out.Write(svg[last:d.offset])
		out.WriteString(` display="none"`)
		last = d.offset
	}
	out.Write(svg[last:])
	return out.Bytes()
}

type synthDraw struct {
	offset int
	class  uint8
}
type synthSVGFrame struct {
	class string
	skip  bool
}

func synthSVGDraws(svg []byte) ([]synthDraw, error) {
	dec := xml.NewDecoder(bytes.NewReader(svg))
	var stack []synthSVGFrame
	var draws []synthDraw
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) == 0 && t.Name.Local != "svg" {
				return nil, fmt.Errorf("expected svg root")
			}
			frame := synthSVGFrame{class: synthAttr(t, "class")}
			if len(stack) > 0 {
				frame.skip = stack[len(stack)-1].skip
			}
			if !frame.skip {
				switch t.Name.Local {
				case "defs", "style", "desc", "title", "metadata":
					frame.skip = true
				case "svg", "g":
				case "path", "use", "rect", "polygon", "polyline", "ellipse", "circle", "text", "line":
					for _, a := range t.Attr {
						if a.Name.Local == "display" {
							return nil, fmt.Errorf("unsupported explicit display on %s", t.Name.Local)
						}
					}
					href := synthAttr(t, "href")
					if t.Name.Local == "use" && !strings.HasPrefix(href, "#") {
						return nil, fmt.Errorf("expected local glyph reference, got %q", href)
					}
					offset := int(dec.InputOffset()) - 1 // before > or />
					if svg[offset-1] == '/' {
						offset--
					}
					draws = append(draws, synthDraw{offset, synthClass(t.Name.Local, href, stack)})
					frame.skip = true // tspans belong to their parent text run
				default:
					return nil, fmt.Errorf("unsupported element <%s>", t.Name.Local)
				}
			}
			stack = append(stack, frame)
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	if len(draws) == 0 {
		return nil, fmt.Errorf("no SVG drawing elements")
	}
	return draws, nil
}

func synthAttr(t xml.StartElement, name string) string {
	for _, a := range t.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func synthClass(tag, href string, stack []synthSVGFrame) uint8 {
	glyph, _, _ := strings.Cut(strings.TrimPrefix(href, "#"), "-")
	if tag == "text" {
		return ClassText
	}
	for i := len(stack) - 1; i >= 0; i-- {
		for _, class := range strings.Fields(stack[i].class) {
			switch class {
			case "keyAccid", "keySig":
				switch glyph {
				case "E260":
					return ClassKeyFlat
				case "E262":
					return ClassKeySharp
				}
				return ClassOther
			case "accid":
				switch glyph {
				case "E260", "E264":
					return ClassFlat
				case "E261":
					return ClassNatural
				case "E262", "E263":
					return ClassSharp
				}
				return ClassOther
			case "notehead":
				switch glyph {
				case "E0A4":
					return ClassHeadBlack
				case "E0A3":
					return ClassHeadHalf
				case "E0A2", "E0A0":
					return ClassHeadWhole
				}
				return ClassOther
			case "clef":
				switch glyph {
				case "E050", "E051", "E052", "E053", "E054", "E055", "E056", "E057":
					return ClassClefG
				case "E062", "E063", "E064", "E065", "E066":
					return ClassClefF
				}
				return ClassOther
			case "rest", "mRest":
				switch glyph {
				case "E4E1", "E4E2", "E4E3", "E4E4":
					return ClassRestLong
				case "E4E5":
					return ClassRestQuarter
				case "E4E6", "E4E7", "E4E8", "E4E9", "E4EA", "E4EB", "E4EC":
					return ClassRestShort
				}
				return ClassOther
			case "meterSig", "meterSigGrp":
				return ClassTimesig
			case "ledgerLines", "ledgerLinesAbove", "ledgerLinesBelow":
				return ClassLedger
			case "staff":
				if i == len(stack)-1 && tag == "path" {
					return ClassStaff
				}
			case "stem":
				if i == len(stack)-1 && tag == "path" {
					return ClassStem
				}
			case "beam":
				if i == len(stack)-1 && tag == "polygon" {
					return ClassBeam
				}
			case "flag":
				return ClassFlag
			case "barLine":
				return ClassBarline
			case "dots":
				return ClassDot
			case "dynam", "tempo", "label", "labelAbbr", "syl", "dir", "fing", "reh", "mNum":
				return ClassText
			}
		}
	}
	return ClassOther
}
