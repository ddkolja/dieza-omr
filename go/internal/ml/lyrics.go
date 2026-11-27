package ml

import (
	"math"
	"sort"
	"strings"
)

// Перенос БАЗОВОЙ части dieza_ml/lyrics.py (1209 строк) — привязка слогов к нотным
// колонкам, без зависимости от OCR: _columns -> Columns, _syllabify -> Syllabify,
// _split_wide -> SplitWide, _align -> AlignSyllables. Это ровно тот объём, который
// владелец попросил перенести в первую очередь (см. задачу 6/9 плана), если lyrics.py
// целиком не укладывается в разумный объём работы.
//
// НЕ перенесено (следующая задача, если владелец решит её выделить):
//   - весь OCR-конвейер поиска текстовых строк под/над станами: _words, _text_lines,
//     _grow, _line_boxes, attach_lyrics (их оркестратор) — требуют компонентного анализа
//     страницы (CID['text']) и tesseract в режиме построчного чтения (psm 4), которого
//     здесь пока нет;
//   - определение языка текста: _script, _ngram_scores, _pick_language, set_language,
//     LANGS/PROBE/DEFAULT — требуют словарных данных (models/lex/*.txt.gz, ngrams.json.gz),
//     которые не скопированы в .local-data/py-spec;
//   - словарное сближение слов после OCR: _words_db/_near/_lev/_lex_path/_vocab/_top/_rank/
//     _deletes/_candidates/_plain/_near_lat/_syl_lat/_resyllable/_respell/_realign —
//     зависят от тех же словарных файлов;
//   - piece_language, finalize_syllabic (итоговая расстановка syllabic=begin/middle/end/
//     single по месту в MusicXML) — используют весь конвейер выше;
//   - page_header (заголовок страницы: название/композитор/автор слов по положению текстового
//     блока на странице) — это отдельная функция той же lyrics.py, НЕ часть этой задачи по
//     плану (который относит шапку к passport.py), но фактически в Python-спецификации шапка
//     читается здесь; описано отдельно в passport.go / go/internal/api/passport.go;
//   - find_marks (шаблонное сопоставление динамических глифов p/pp/mf/sfz по PNG-шаблонам
//     dynamics-templates.npz) — несмотря на расположение в lyrics.py, это не текст под нотами,
//     а скорее продолжение marks.py; требует переноса/конвертации .npz весов.
//
// Результат этой задачи ПОКА НЕ ПОДКЛЮЧЁН к конвейеру (аналогично другим ещё не
// подключённым модулям плана, например Directions из curves.go до задачи 6/9): настоящий
// вызывающий код появится вместе с портом attach_lyrics.

// Syllable — один слог (или ещё не разбитое слово) текста под нотами, с координатами на
// странице и флагами печатного дефиса сразу до/после него (dieza_ml/lyrics.py: словарь
// с ключами text/x0/x1/dash_before/dash_after, здесь — структура).
type Syllable struct {
	Text       string
	X0, X1     float64
	DashBefore bool
	DashAfter  bool
}

// Alignment — одна сопоставленная пара: группа из 1-2 слогов -> нотная колонка
// (dieza_ml/lyrics.py:_align, элемент возвращаемого списка).
type Alignment struct {
	Syllables []Syllable
	Col       []*Chord
}

// Columns — dieza_ml/lyrics.py:_columns: аккорды страницы, сгруппированные в нотные
// колонки по x-близости (< 1 интерлиньяж) или по совпадению x штиля (< 0.3 интерлиньяж) —
// второе ловит колонку из двух голосов с общим штилем, но слегка разными головками по x.
func Columns(chords []*Chord) [][]*Chord {
	srt := append([]*Chord(nil), chords...)
	sort.SliceStable(srt, func(i, j int) bool { return srt[i].X < srt[j].X })
	var cols [][]*Chord
	for _, c := range srt {
		if len(cols) > 0 {
			last := cols[len(cols)-1]
			lastC := last[len(last)-1]
			near := c.X-lastC.X < 1.0*IL
			stemNear := false
			if !near && c.StemX != nil {
				for _, o := range last {
					if o.StemX != nil && math.Abs(*o.StemX-*c.StemX) < 0.3*IL {
						stemNear = true
						break
					}
				}
			}
			if near || stemNear {
				cols[len(cols)-1] = append(last, c)
				continue
			}
		}
		cols = append(cols, []*Chord{c})
	}
	return cols
}

// syllableVowels — гласные, по которым _syllabify ищет границы слогов (латиница,
// расширенная латиница романских/прибалтийских языков, кириллица).
const syllableVowels = "aeiouyäöüõáéíóúàèìòùâêîôûаеёиоуыэюяАЕЁИОУЫЭЮЯAEIOUY"

var syllableDiphthongs = map[string]bool{
	"ae": true, "oe": true, "au": true, "eu": true, "ei": true, "ai": true, "oi": true, "ui": true,
}

func isSyllableVowel(r rune) bool { return strings.ContainsRune(syllableVowels, r) }

// Syllabify — dieza_ml/lyrics.py:_syllabify: разбивка слова на слоги по группам гласных
// (один согласный уходит к следующему слогу, кластер режется перед последним согласным).
// Работает достаточно хорошо для латиницы, итальянского, русского, эстонского певческого
// текста (комментарий Python-оригинала). Индексация — по рунам (code points), как в Python
// (где str — последовательность code points), а не по байтам.
func Syllabify(word string) []string {
	r := []rune(word)
	n := len(r)
	var vs []int
	for i := 0; i < n; i++ {
		if !isSyllableVowel(r[i]) {
			continue
		}
		if i > 0 && isSyllableVowel(r[i-1]) {
			pair := strings.ToLower(string(r[i-1 : i+1]))
			if syllableDiphthongs[pair] {
				continue
			}
		}
		vs = append(vs, i)
	}
	if len(vs) <= 1 {
		return []string{word}
	}
	var cuts []int
	for idx := 0; idx < len(vs)-1; idx++ {
		a, b := vs[idx], vs[idx+1]
		cons := b - a - 1
		for a+1 < b && isSyllableVowel(r[a+1]) { // остаток группы гласных
			a++
			cons = b - a - 1
		}
		var cut int
		if cons <= 1 {
			cut = a + 1
		} else {
			tail := ""
			if b-2 >= 0 {
				tail = strings.ToLower(string(r[b-2 : b]))
			}
			switch tail {
			case "qu", "ch", "th", "ph", "gn":
				cut = b - 2
			default:
				cut = b - 1
			}
		}
		cuts = append(cuts, cut)
	}
	var out []string
	prev := 0
	for _, c := range cuts {
		out = append(out, string(r[prev:c]))
		prev = c
	}
	out = append(out, string(r[prev:]))
	res := out[:0]
	for _, w := range out {
		if w != "" {
			res = append(res, w)
		}
	}
	return res
}

// colX — средняя x-координата аккордов колонки (np.mean(c['x'] for c in col)).
func colX(col []*Chord) float64 {
	sum := 0.0
	for _, c := range col {
		sum += c.X
	}
	return sum / float64(len(col))
}

// SplitWide — dieza_ml/lyrics.py:_split_wide: одна OCR-рамка над несколькими нотами
// ('nisunt' под двумя нотами) режется на столько слогов, сколько нот под ней, когда слово
// делится ровно на такое число слогов — рамка растягивается по этим нотам.
func SplitWide(sylls []Syllable, cols [][]*Chord) []Syllable {
	if len(cols) == 0 {
		return sylls
	}
	cx := make([]float64, len(cols))
	for i, col := range cols {
		cx[i] = colX(col)
	}
	var out []Syllable
	for _, s := range sylls {
		var inside []float64
		for _, x := range cx {
			if s.X0-0.2*IL <= x && x <= s.X1+0.2*IL {
				inside = append(inside, x)
			}
		}
		coreR := []rune(strings.TrimRight(s.Text, ",.;:!?"))
		core := string(coreR)
		if len(inside) >= 2 && !strings.Contains(core, " ") && len(coreR) >= 4 {
			parts := Syllabify(core)
			if len(parts) == len(inside) {
				wordR := []rune(s.Text)
				suffix := string(wordR[len(coreR):])
				parts[len(parts)-1] += suffix
				w := (s.X1 - s.X0) / float64(len(parts))
				for i, ptxt := range parts {
					piece := s
					piece.Text = ptxt
					piece.X0 = s.X0 + float64(i)*w
					piece.X1 = s.X0 + float64(i+1)*w
					if i == 0 {
						piece.DashBefore = s.DashBefore
					} else {
						piece.DashBefore = true
					}
					if i == len(parts)-1 {
						piece.DashAfter = s.DashAfter
					} else {
						piece.DashAfter = true
					}
					out = append(out, piece)
				}
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

type alignMove struct {
	kind string // "take" | "skipcol" | "skipsyl"
	k    int
}

// AlignSyllables — dieza_ml/lyrics.py:_align: монотонное сопоставление групп слогов
// (1-2 слога) нотным колонкам, минимизирующее сумму |dx| (с штрафом 0.6 за группу из двух
// слогов и 3 за пропуск слога) — классическое ДП выравнивания двух последовательностей.
func AlignSyllables(sylls []Syllable, cols [][]*Chord) []Alignment {
	n, m := len(sylls), len(cols)
	cx := make([]float64, m)
	for i, col := range cols {
		cx[i] = colX(col)
	}
	const inf = 1e9
	dp := make([][]float64, n+1)
	back := make([][]alignMove, n+1)
	for i := range dp {
		dp[i] = make([]float64, m+1)
		back[i] = make([]alignMove, m+1)
		for j := range dp[i] {
			dp[i][j] = inf
		}
	}
	for j := 0; j <= m; j++ {
		dp[0][j] = 0
	}
	for i := 0; i <= n; i++ {
		for j := 1; j <= m; j++ {
			best := dp[i][j-1]
			arg := alignMove{kind: "skipcol"}
			for _, k := range [2]int{1, 2} {
				if i-k < 0 {
					continue
				}
				grp := sylls[i-k : i]
				if k == 2 && (grp[0].DashAfter || grp[1].X0-grp[0].X1 > 1.2*IL) {
					continue
				}
				gx := (grp[0].X0 + grp[len(grp)-1].X1) / 2
				d := math.Abs(gx-cx[j-1]) / IL
				if d > 2.0 {
					continue
				}
				extra := 0.0
				if k == 2 {
					extra = 0.6
				}
				v := dp[i-k][j-1] + d + extra
				if v < best {
					best = v
					arg = alignMove{kind: "take", k: k}
				}
			}
			if i >= 1 && dp[i-1][j]+3 < best {
				best = dp[i-1][j] + 3
				arg = alignMove{kind: "skipsyl"}
			}
			dp[i][j] = best
			back[i][j] = arg
		}
	}
	var out []Alignment
	i, j := n, m
	for i > 0 && j > 0 {
		a := back[i][j]
		switch a.kind {
		case "take":
			out = append(out, Alignment{
				Syllables: append([]Syllable(nil), sylls[i-a.k:i]...),
				Col:       cols[j-1],
			})
			i -= a.k
			j--
		case "skipsyl":
			i--
		default:
			j--
		}
	}
	for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
		out[l], out[r] = out[r], out[l]
	}
	return out
}
