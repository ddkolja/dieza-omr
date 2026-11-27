// Package dieza — адаптер от ML-результата к Sheet для dieza-движка.
//
// Конвейер: grayscale uint8 → U-Net predict → extract symbols → Sheet → run.go.
package dieza

import (
	"dieza-omr/internal/ml"
	"fmt"
	"sort"
)

// ResultFromImage — полный пайплайн от grayscale-изображения до Sheet:
// cls (class prediction) + extract symbols → Sheet.
func ResultFromImage(cls *ml.Grid8, gray []uint8, w, h int) []*Sheet {

	res := ml.Extract(cls, nil, gray)
	return resultToSheet(res, w, h, gray)
}

// minFloat64, maxFloat64 — вспомогательные.
func minFloat64(a, b float64) float64 { if a < b { return a }; return b }
func maxFloat64(a, b float64) float64 { if a > b { return a }; return b }

// resultToSheet конвертирует *ml.Result в []*Sheet, ожидаемый dieza-движком.
func resultToSheet(res *ml.Result, imgW, imgH int, gray []uint8) []*Sheet {
	if len(res.Staves) == 0 {
		return nil
	}

	const interline = ml.TargetIL

	sheet := &Sheet{
		Number:    1,
		Width:     imgW,
		Height:    imgH,
		Interline: interline,
		Staves:    make([]*Staff, 0, len(res.Staves)),
		StaffByID: map[int]*Staff{},
		Systems:   make([][]int, 0, len(res.Systems)),
		Syms:      map[int]*Sym{},
		SymsList:  []*Sym{},
		Stacks:    [][][2]int{},
		HeadW:     1.3 * interline,
		HeadH:     1.05 * interline,
		LineT:     5.0,
	}

	// Binary grid (чернила = < 128).
	if gray != nil {
		binary := make([][]bool, imgH)
		for y := 0; y < imgH; y++ {
			binary[y] = make([]bool, imgW)
			for x := 0; x < imgW; x++ {
				binary[y][x] = gray[y*imgW+x] < 128
			}
		}
		sheet.Binary = NewGrid(binary)
	}

	// --- Staves: MLStaff → Staff ---
	staffIDMap := map[int]int{} // ml staff ID → sheet staff ID
	nextStaffID := 1

	for _, mls := range res.Staves {
		s := &Staff{
			ID:            nextStaffID,
			Left:          mls.Left,
			Right:         mls.Right,
			System:        mls.System,
			IndexInSystem: mls.IndexInSystem,
		}

		// Строим точки линий (10 точек по ширине стана).
		const nPoints = 10
		for line := 0; line < 5; line++ {
			for px := 0; px < nPoints; px++ {
				x := float64(mls.Left) + float64(mls.Right-mls.Left)*float64(px)/(nPoints-1)
				x = maxFloat64(x, float64(mls.Left))
				x = minFloat64(x, float64(mls.Right))
				y := mls.LineY(line, x)
				s.Lines[line] = append(s.Lines[line], StaffPoint{X: x, Y: y})
			}
		}

		sheet.Staves = append(sheet.Staves, s)
		sheet.StaffByID[s.ID] = s
		staffIDMap[mls.ID] = s.ID
		nextStaffID++
	}

	// --- Systems ---
	for _, sysML := range res.Systems {
		var ids []int
		for _, stML := range sysML {
			if s, ok := staffIDMap[stML.ID]; ok {
				ids = append(ids, s)
			}
		}
		if len(ids) > 0 {
			sheet.Systems = append(sheet.Systems, ids)
		}
	}

	// --- Stacks (баровые спаны) из Result.Bars ---
	for _, sys := range res.Systems {
		if len(sys) == 0 {
			continue
		}
		var barPositions []float64
		for _, st := range sys {
			for _, bx := range res.Bars[st.ID] {
				barPositions = append(barPositions, bx)
			}
		}
		barPositions = uniqueSorted(barPositions)
		if len(barPositions) < 2 {
			barPositions = []float64{float64(sys[0].Left), float64(sys[0].Right)}
		}

		var stacks [][2]int
		for i := 0; i+1 < len(barPositions); i++ {
			stacks = append(stacks, [2]int{int(barPositions[i]), int(barPositions[i+1])})
		}
		sheet.Stacks = append(sheet.Stacks, stacks)
	}

	// --- Symbols ---
	symID := 1000

	// Группируем chords по системам.
	sysStaffs := make(map[int][]*ml.MLStaff)
	for _, sys := range res.Systems {
		for _, st := range sys {
			sysStaffs[st.System] = append(sysStaffs[st.System], st)
		}
	}

	for _, sys := range res.Systems {
		for _, st := range sys {
			sheetID := staffIDMap[st.ID]
			if sheetID == 0 {
				continue
			}
			chords := res.Chords[st.ID]

			// ML Hk → shape движка (верхний регистр: BuildChords ищет "WHOLE"/"VOID").
			headShape := map[string]string{"black": "BLACK", "half": "HALF", "whole": "WHOLE"}

			for _, chord := range chords {
				nHeads := len(chord.Heads)
				if nHeads == 0 {
					continue
				}

				// heads
				var headIDs []int
				for _, head := range chord.Heads {
					shape := headShape[head.Hk]
					if shape == "" {
						shape = "BLACK"
					}
					s := &Sym{
						ID:    symID,
						Kind:  "head",
						Shape: shape,
						X:     head.X0,
						Y:     head.Y0,
						W:     head.W,
						H:     head.H,
						CX:    head.Cx,
						CY:    head.Cy,
						Staff: sheetID,
					}
					// Та же поправка, что и в pipeline.go:mlObjToSym — step=0 (средняя линия стана)
					// валиден и не должен считаться "не задано".
					pitch := head.Pitch
					s.Pitch = &pitch
					sheet.Syms[s.ID] = s
					sheet.SymsList = append(sheet.SymsList, s)
					headIDs = append(headIDs, s.ID)
					symID++
				}

				// stem + head-stem relations
				var stemID int
				if chord.StemX != nil && *chord.StemX >= 0 {
					var tip float64
					if chord.Tip != nil {
						tip = *chord.Tip
					} else if len(chord.Heads) > 0 {
						tip = chord.Heads[0].Cy - interline
					}
					var headCy float64
					if len(chord.Heads) > 0 {
						headCy = chord.Heads[0].Cy
					}
					s := &Sym{
						ID:    symID,
						Kind:  "stem",
						Shape: "stem",
						X:     *chord.StemX - 0.25*interline,
						Y:     tip,
						W:     0.5 * interline,
						H:     maxFloat64(0, headCy-tip),
						CX:    *chord.StemX,
						CY:    (tip + headCy) / 2,
						Staff: sheetID,
					}
					sheet.Syms[s.ID] = s
					sheet.SymsList = append(sheet.SymsList, s)
					stemID = s.ID
					symID++

					// направление: tip выше головок = стебель вверх = стебель справа от головок.
					side := "RIGHT"
					if tip >= headCy {
						side = "LEFT"
					}
					for _, hid := range headIDs {
						sheet.Rel = append(sheet.Rel, Rel{
							Kind: "head-stem", Src: hid, Tgt: stemID,
							Attrs: map[string]any{"head-side": side},
						})
					}
				}

				// flags + flag-stem relations (shape FLAG_N определяет длительность)
				if chord.Flags > 0 && stemID != 0 {
					var stemX, tip float64
					if chord.StemX != nil {
						stemX = *chord.StemX
					} else {
						stemX = chord.Heads[0].Cx
					}
					if chord.Tip != nil {
						tip = *chord.Tip
					} else if len(chord.Heads) > 0 {
						tip = chord.Heads[0].Cy
					}
					fs := &Sym{
						ID:    symID,
						Kind:  "flag",
						Shape: fmt.Sprintf("FLAG_%d", chord.Flags),
						X:     stemX,
						Y:     tip,
						W:     0.5 * interline,
						H:     float64(chord.Flags) * 1.5 * interline,
						CX:    stemX + 0.25*interline,
						CY:    tip + float64(chord.Flags)*0.75*interline,
						Staff: sheetID,
					}
					sheet.Syms[fs.ID] = fs
					sheet.SymsList = append(sheet.SymsList, fs)
					symID++
					sheet.Rel = append(sheet.Rel, Rel{Kind: "flag-stem", Src: fs.ID, Tgt: stemID})
				}

				// dots + augmentation relations (dot → head)
				if chord.Dots > 0 {
					for _, head := range chord.Heads {
						if !chord.DotHeads[head.ID] {
							continue
						}
						ds := &Sym{
							ID:    symID,
							Kind:  "augmentation-dot",
							Shape: "dot",
							X:     head.X1,
							Y:     head.Y0,
							W:     0.5 * interline,
							H:     0.5 * interline,
							CX:    head.X1 + 0.25*interline,
							CY:    head.Cy,
							Staff: sheetID,
						}
						sheet.Syms[ds.ID] = ds
						sheet.SymsList = append(sheet.SymsList, ds)
						symID++
						for i, hid := range headIDs {
							if head.ID == chord.Heads[i].ID {
								sheet.Rel = append(sheet.Rel, Rel{Kind: "augmentation", Src: ds.ID, Tgt: hid})
							}
						}
					}
				}

				// accidentals + alter-head relations (alter → head)
				for headID, alter := range chord.Alters {
					for i, head := range chord.Heads {
						if head.ID == headID {
							as := &Sym{
								ID:    symID,
								Kind:  "alter",
								Shape: alter,
								X:     head.X0 - 1.0*interline,
								Y:     head.Y0,
								W:     0.6 * interline,
								H:     head.H,
								CX:    head.X0 - 0.7*interline,
								CY:    head.Cy,
								Staff: sheetID,
							}
							sheet.Syms[as.ID] = as
							sheet.SymsList = append(sheet.SymsList, as)
							symID++
							sheet.Rel = append(sheet.Rel, Rel{Kind: "alter-head", Src: as.ID, Tgt: headIDs[i]})
							break
						}
					}
				}
			}

			// rests
			for _, rest := range res.Rests[st.ID] {
				s := &Sym{
					ID:    symID,
					Kind:  "rest",
					Shape: rest.Shape,
					X:     rest.X0,
					Y:     rest.Y0,
					W:     rest.W,
					H:     rest.H,
					CX:    rest.Cx,
					CY:    rest.Cy,
					Staff: sheetID,
				}
				if rest.Dots > 0 {
					s.Attrs = map[string]any{"dots": rest.Dots}
				}
				sheet.Syms[s.ID] = s
				sheet.SymsList = append(sheet.SymsList, s)
				symID++

				// dots for rest
				if rest.Dots > 0 {
					dot := &Sym{
						ID:    symID,
						Kind:  "augmentation-dot",
						Shape: "dot",
						X:     rest.X1,
						Y:     rest.Y0,
						W:     0.5 * interline,
						H:     0.5 * interline,
						CX:    rest.X1 + 0.25*interline,
						CY:    rest.Cy,
						Staff: sheetID,
					}
					sheet.Syms[dot.ID] = dot
					sheet.SymsList = append(sheet.SymsList, dot)
					symID++
				}
			}

			// key signatures
			for _, key := range res.Keys[st.ID] {
				s := &Sym{
					ID:    symID,
					Kind:  "key",
					Shape: "key",
					X:     key.X0,
					Y:     key.Y0,
					W:     key.W,
					H:     key.H,
					CX:    key.Cx,
					CY:    key.Cy,
					Staff: sheetID,
					Attrs: map[string]any{"sign": key.Sign},
				}
				sheet.Syms[s.ID] = s
				sheet.SymsList = append(sheet.SymsList, s)
				symID++
			}

			// clefs
			for _, clef := range res.Clefs[st.ID] {
				s := &Sym{
					ID:    symID,
					Kind:  "clef",
					Shape: "clef",
					X:     clef.X0,
					Y:     clef.Y0,
					W:     clef.W,
					H:     clef.H,
					CX:    clef.Cx,
					CY:    clef.Cy,
					Staff: sheetID,
					Attrs: map[string]any{"kind": clef.Kindc},
				}
				sheet.Syms[s.ID] = s
				sheet.SymsList = append(sheet.SymsList, s)
				symID++
			}

			// time signatures
			for _, ts := range res.Timesig[st.ID] {
				s := &Sym{
					ID:    symID,
					Kind:  "time-pair",
					Shape: "time-pair",
					X:     ts.X0,
					Y:     ts.Y0,
					W:     ts.W,
					H:     ts.H,
					CX:    ts.Cx,
					CY:    ts.Cy,
					Staff: sheetID,
				}
				sheet.Syms[s.ID] = s
				sheet.SymsList = append(sheet.SymsList, s)
				symID++
			}

			// barlines (staff-barline)
			for _, bx := range res.Bars[st.ID] {
				s := &Sym{
					ID:    symID,
					Kind:  "staff-barline",
					Shape: "barline",
					X:     bx - 0.5,
					Y:     float64(st.Left) - 50,
					W:     1.0,
					H:     float64(st.Right - st.Left) + 100,
					CX:    bx,
					CY:    float64(st.Left + (st.Right-st.Left)/2),
					Staff: sheetID,
				}
				sheet.Syms[s.ID] = s
				sheet.SymsList = append(sheet.SymsList, s)
				symID++
			}
		}
	}

	return []*Sheet{sheet}
}

// uniqueSorted убирает дубли и сортирует float64.
func uniqueSorted(xs []float64) []float64 {
	if len(xs) == 0 {
		return nil
	}
	sort.Float64s(xs)
	out := []float64{xs[0]}
	for i := 1; i < len(xs); i++ {
		if xs[i] != xs[i-1] {
			out = append(out, xs[i])
		}
	}
	return out
}
