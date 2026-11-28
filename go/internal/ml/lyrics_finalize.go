package ml

// Перенос dieza_ml/lyrics.py:finalize_syllabic/piece_language — склейка слогов в слова по
// всему произведению (а не по странице) и финальная расстановка MusicXML syllabic, плюс
// словарная сверка (_near/_near_lat/_respell/_resyllable/_realign). Вызывается ПЕРВЫМ шагом
// сборки (как в Python assemble(): finalize_syllabic(results) до settle_rehearsal/
// close_open_slurs/build_measures) — см. go/internal/dieza/service.go (Assemble) и
// go/internal/dieza/pipeline.go (RunPages, настоящий путь продакшена).
//
// difflib.SequenceMatcher (_realign) заменён на посимвольное выравнивание по Левенштейну с
// предпочтением equal/replace над delete+insert при равной стоимости — для коротких слогов
// (singing-syllable length) даёт те же границы кусков, что и difflib в типичном случае
// «потеряна одна буква», который этот код чинит.

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// lyricRepairLangs — lyrics.REPAIR: языки с полным словарём словоформ (церковнославянский,
// литургическая латынь через свои словари, и языки со слабым словоизменением) — для них
// словарная сверка безопасна; для русского (богатое словоизменение) включается только
// отдельная ветка ниже (_near/_respell по общей базе words-rus/words-lat).
var lyricRepairLangs = map[string]bool{"chu": true, "eng": true, "ita": true, "spa": true, "fra": true, "por": true}

type lyricSpan struct {
	Objs []*Obj
	Text string
	Lang string // язык строки, к которой принадлежит слово
}

// pieceLanguage — lyrics.piece_language (ветка LANG!='auto' не перенесена — задание всегда
// работает в режиме 'auto', см. LangState). seqs — те же группы по ключу (staff,where,verse),
// что строит FinalizeSyllabic (nil допустим — тогда язык ищется напрямую по res.Lyrics).
func pieceLanguage(results []*Result, seqsByOrder map[lyricKey][]*Obj) string {
	detCount := map[string]int{}
	var detOrder []string
	for _, r := range results {
		if r.LyricDetected != "" {
			if _, ok := detCount[r.LyricDetected]; !ok {
				detOrder = append(detOrder, r.LyricDetected)
			}
			detCount[r.LyricDetected]++
		}
	}
	if len(detOrder) > 0 {
		best := detOrder[0]
		for _, d := range detOrder[1:] {
			if detCount[d] > detCount[best] {
				best = d
			}
		}
		return best
	}
	var texts []string
	if seqsByOrder != nil {
		for _, objs := range seqsByOrder {
			for _, o := range objs {
				texts = append(texts, o.LyricText)
			}
		}
	} else {
		for _, r := range results {
			for _, o := range r.Lyrics {
				texts = append(texts, o.LyricText)
			}
		}
	}
	if len(texts) < 8 {
		for _, r := range results {
			if r.LyricDetected != "" {
				return r.LyricDetected
			}
		}
		return ""
	}
	script := scriptOf(strings.Join(texts, " "))
	toks := make([]string, len(texts))
	for i, t := range texts {
		toks[i] = strings.ReplaceAll(cleanWordRe.ReplaceAllString(strings.ToLower(t), ""), "ё", "е")
	}
	lang := pickLanguage(toks, script, false)
	if lang == "" && seqsByOrder != nil {
		var joined []string
		for _, objs := range seqsByOrder {
			cur := ""
			for _, o := range objs {
				cur += strings.ReplaceAll(cleanWordRe.ReplaceAllString(strings.ToLower(o.LyricText), ""), "ё", "е")
				if !o.LyricHyphAfter {
					joined = append(joined, cur)
					cur = ""
				}
			}
		}
		lang = pickLanguage(joined, script, false)
	}
	if lang != "" {
		return lang
	}
	return LyricDefaultLang[script]
}

// lyricKey — lyrics.py: o.key = (k_, where, verse) — слоги с одинаковым ключом на ЛЮБОЙ
// странице произведения образуют одну непрерывную певческую строку (тот же голос поёт тот же
// куплет на каждой странице хора).
type lyricKey struct {
	Staff int
	Where string
	Verse int
}

type lyricOrder struct {
	Page int
	Sys  int
	X    float64
}

func (a lyricOrder) less(b lyricOrder) bool {
	if a.Page != b.Page {
		return a.Page < b.Page
	}
	if a.Sys != b.Sys {
		return a.Sys < b.Sys
	}
	return a.X < b.X
}

// FinalizeSyllabic — lyrics.finalize_syllabic(results): вызывается ОДИН раз на весь прогон
// (across все страницы), первым шагом сборки.
func FinalizeSyllabic(results []*Result) {
	words := map[string]bool{}
	for w := range WordsDB() {
		words[w] = true
	}
	type seqItem struct {
		order lyricOrder
		obj   *Obj
	}
	seqs := map[lyricKey][]seqItem{}
	for pi, res := range results {
		for _, o := range res.Lyrics {
			k := lyricKey{o.LyricKeyStaff, o.LyricWhere, o.LyricVerse}
			seqs[k] = append(seqs[k], seqItem{lyricOrder{pi, o.LyricOrderSys, o.LyricOrderX}, o})
		}
	}
	top := 0
	for _, v := range seqs {
		if len(v) > top {
			top = len(v)
		}
	}
	if top >= 20 {
		junkMin := 3
		if f := int(0.05 * float64(top)); f > junkMin {
			junkMin = f
		}
		bad := map[*Obj]bool{}
		for k, v := range seqs {
			if len(v) <= junkMin {
				for _, it := range v {
					bad[it.obj] = true
				}
				delete(seqs, k)
			}
		}
		if len(bad) > 0 {
			for _, res := range results {
				var kept []*Obj
				for _, o := range res.Lyrics {
					if !bad[o] {
						kept = append(kept, o)
					}
				}
				res.Lyrics = kept
				for _, lst := range res.Chords {
					for _, c := range lst {
						if len(c.Syll) == 0 {
							continue
						}
						var keptS []*Obj
						for _, o := range c.Syll {
							if !bad[o] {
								keptS = append(keptS, o)
							}
						}
						c.Syll = keptS
					}
				}
			}
		}
	}

	seqsByOrder := map[lyricKey][]*Obj{}
	for k, v := range seqs {
		sort.Slice(v, func(i, j int) bool { return v[i].order.less(v[j].order) })
		objs := make([]*Obj, len(v))
		for i, it := range v {
			objs[i] = it.obj
		}
		seqsByOrder[k] = objs
	}

	lang := pieceLanguage(results, seqsByOrder)
	for _, res := range results {
		res.LyricLanguage = lang
	}
	// язык каждой строки (staff, where, verse) — по большинству её слогов: строки одного
	// произведения бывают на разных языках, и словарная сверка каждой идёт по её словарю.
	seqLang := make(map[lyricKey]string, len(seqsByOrder))
	for k, objs := range seqsByOrder {
		cnt := map[string]int{}
		for _, o := range objs {
			if o.LyricLang != "" {
				cnt[o.LyricLang]++
			}
		}
		seqLang[k] = dominantLang(cnt, lang)
	}
	langsUsed := map[string]bool{}
	for _, lg := range seqLang {
		langsUsed[lg] = true
	}
	for lg := range langsUsed {
		if lg != "" && lg != "rus" {
			for w := range Vocab(lg) {
				words[w] = true
			}
		}
	}

	var spans []lyricSpan
	for seqKey, objs := range seqsByOrder {
		n := len(objs)
		if n == 0 {
			continue
		}
		lang := seqLang[seqKey]
		txt := make([]string, n)
		for i, o := range objs {
			txt[i] = o.LyricText
		}
		bareRe := regexp.MustCompile(`[,.;:!?'’ ]`)
		bare := make([]string, n)
		for i, t := range txt {
			bare[i] = strings.ReplaceAll(strings.ToLower(bareRe.ReplaceAllString(t, "")), "ё", "е")
		}
		punct := make([]bool, n)
		for i, t := range txt {
			tr := strings.TrimRight(t, " ")
			punct[i] = tr != "" && strings.ContainsRune(",.;:!?", []rune(tr)[len([]rune(tr))-1])
		}
		forced := make([]bool, n)
		for i := 0; i < n; i++ {
			forced[i] = i+1 < n && !punct[i] && (objs[i].LyricHyphAfter || objs[i+1].LyricHyphBefore)
		}
		if lang != "" && lang != "rus" && lang != "lat" {
			V := Vocab(lang)
			i := 0
			for i < n-1 {
				if !forced[i] {
					i++
					continue
				}
				j := i
				for j < n-1 && forced[j] {
					j++
				}
				chain := strings.Join(bare[i:j+1], "")
				_, inV := V[chain]
				if !inV && !words[chain] {
					for k := i; k < j; k++ {
						a, b := bare[k], bare[k+1]
						_, aIn := V[a]
						_, bIn := V[b]
						_, abIn := V[a+b]
						if len([]rune(a)) >= 2 && len([]rune(b)) >= 2 && aIn && bIn && !abIn &&
							maxI(Rank(lang, a), Rank(lang, b)) < 3000 {
							forced[k] = false
						}
					}
				}
				i = j + 1
			}
		}
		score := func(a, b int) float64 {
			w := strings.Join(bare[a:b], "")
			optional := false
			for i := a; i < b-1; i++ {
				if !forced[i] {
					optional = true
					break
				}
			}
			if words[w] {
				return 1.0*float64(b-a) + 0.5
			}
			if b-a >= 2 && len([]rune(w)) >= 5 && Near(w) != "" {
				return 1.0*float64(b-a) + 0.2
			}
			if optional {
				return -2.0
			}
			return 0.0
		}
		best := make([]float64, n+1)
		back := make([]int, n+1)
		for i := 1; i <= n; i++ {
			best[i] = -1e18
		}
		for b := 1; b <= n; b++ {
			lo := b - 8
			if lo < 0 {
				lo = 0
			}
			for a := lo; a < b; a++ {
				skip := false
				for i := a; i < b-1; i++ {
					if punct[i] {
						skip = true
						break
					}
				}
				if skip {
					continue
				}
				if a > 0 && forced[a-1] {
					continue
				}
				v := best[a] + score(a, b)
				if v > best[b] {
					best[b] = v
					back[b] = a
				}
			}
			if best[b] <= -1e18 {
				best[b] = best[b-1] - 1.0
				back[b] = b - 1
			}
		}
		b := n
		for b > 0 {
			a := back[b]
			spanObjs := append([]*Obj(nil), objs[a:b]...)
			spans = append(spans, lyricSpan{spanObjs, strings.Join(bare[a:b], ""), lang})
			for i := a; i < b; i++ {
				first := i == a && !(i == 0 && objs[i].LyricHyphBefore)
				last := i == b-1 && !(i == n-1 && objs[i].LyricHyphAfter)
				objs[i].LyricSyllabic = syllabicOf(!first, !last)
			}
			b = a
		}
	}

	// словарная сверка идёт отдельно по каждому языку произведения
	var langOrder []string
	for lg := range langsUsed {
		langOrder = append(langOrder, lg)
	}
	sort.Strings(langOrder)
	for _, lg := range langOrder {
		var group []lyricSpan
		for _, sp := range spans {
			if sp.Lang == lg {
				group = append(group, sp)
			}
		}
		repairSpans(group, lg, words)
	}
	// внутри слова капитель может быть только у первого слога (восходящий штрих t/l — не
	// заглавная T/L).
	for _, sp := range spans {
		for _, o := range sp.Objs[1:] {
			r := []rune(o.LyricText)
			if len(r) > 0 && unicode.IsUpper(r[0]) && !isAllUpper(r) {
				o.LyricText = strings.ToLower(string(r[0])) + string(r[1:])
			}
		}
	}
}

// repairSpans — словарная сверка слов одного языка: исправление по базе слов, пересборка слогов,
// "I" в английском. spans — только слова строк языка lang.
func repairSpans(spans []lyricSpan, lang string, words map[string]bool) {
	// словарная сверка: только для текста на языке, который знает словарь (большинство слов
	// уже найдены как напечатаны).
	var real []string
	for _, sp := range spans {
		if len([]rune(sp.Text)) >= 3 {
			real = append(real, sp.Text)
		}
	}
	seen := map[string]int{}
	for _, sp := range spans {
		if words[sp.Text] {
			seen[sp.Text]++
		}
	}
	switch {
	case lyricRepairLangs[lang]:
		V := Vocab(lang)
		seenL := map[string]int{}
		for _, sp := range spans {
			if _, ok := V[sp.Text]; ok {
				seenL[sp.Text]++
			}
		}
		for _, sp := range spans {
			w := sp.Text
			if w == "" {
				continue
			}
			_, inV := V[w]
			if inV || words[w] || len([]rune(w)) < 4 {
				continue
			}
			hasSpace := false
			for _, o := range sp.Objs {
				if strings.Contains(strings.TrimSpace(o.LyricText), " ") {
					hasSpace = true
					break
				}
			}
			if hasSpace {
				continue
			}
			if fix := NearLat(w, seenL, lang); fix != "" {
				realign(sp.Objs, fix)
			}
		}
	case (lang == "" || lang == "lat") && len(real) > 0 && realKnownFrac(real, words) >= 0.25:
		for _, sp := range spans {
			w := sp.Text
			if w == "" || words[w] || strings.Contains(w, " ") || cyrRe.MatchString(w) {
				continue
			}
			if fix := Near(w); fix != "" {
				respell(sp.Objs, fix)
			} else if fix2 := NearLat(w, seen, "lat"); fix2 != "" {
				resyllable(sp.Objs, fix2)
			}
		}
	}

	if lang == "eng" {
		for _, sp := range spans {
			for _, o := range sp.Objs {
				o.LyricText = capitalizeStandaloneI(o.LyricText)
			}
		}
	}
}

func realKnownFrac(real []string, words map[string]bool) float64 {
	n := 0
	for _, w := range real {
		if words[w] {
			n++
		}
	}
	return float64(n) / float64(len(real))
}

// isAllUpper — str.isupper() из Python: хотя бы одна "кейсовая" буква, и все кейсовые буквы
// — в верхнем регистре.
func isAllUpper(rs []rune) bool {
	hasCased := false
	for _, r := range rs {
		if unicode.IsLower(r) {
			return false
		}
		if unicode.IsUpper(r) {
			hasCased = true
		}
	}
	return hasCased
}

// capitalizeStandaloneI — lyrics.py: re.sub(r"(?<![A-Za-z'])i(?![A-Za-z])", 'I', text) — Go
// regexp (RE2) не умеет lookaround, поэтому вручную: одиночная буква 'i', не прилегающая к
// другой латинской букве ни слева (включая апостроф), ни справа.
func capitalizeStandaloneI(s string) string {
	r := []rune(s)
	isLatinLetter := func(c rune) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
	for i, c := range r {
		if c != 'i' {
			continue
		}
		leftOK := i == 0 || !(isLatinLetter(r[i-1]) || r[i-1] == '\'')
		rightOK := i == len(r)-1 || !isLatinLetter(r[i+1])
		if leftOK && rightOK {
			r[i] = 'I'
		}
	}
	return string(r)
}

var trailingPunctRe = regexp.MustCompile(`[,.;:!?'’]*$`)

// respell — lyrics._respell: записывает буквы target обратно в слоги, сохраняя их разбивку,
// регистр и пунктуацию.
func respell(objs []*Obj, target string) {
	tr := []rune(target)
	ti := 0
	for _, o := range objs {
		var out []rune
		for _, ch := range o.LyricText {
			if unicodeIsAlpha(ch) {
				var t rune = ch
				if ti < len(tr) {
					t = tr[ti]
					ti++
				}
				if unicodeIsUpper(ch) {
					t = []rune(strings.ToUpper(string(t)))[0]
				}
				out = append(out, t)
			} else {
				out = append(out, ch)
			}
		}
		o.LyricText = string(out)
	}
}

// resyllable — lyrics._resyllable: кладёт исправленное слово обратно по слогам, когда число
// слогов совпадает со splitом.
func resyllable(objs []*Obj, target string) {
	var sy []string
	if len(objs) > 1 {
		sy = SylLat(target)
	} else {
		sy = []string{target}
	}
	if len(sy) != len(objs) {
		total := 0
		for _, o := range objs {
			for _, ch := range o.LyricText {
				if unicodeIsAlpha(ch) {
					total++
				}
			}
		}
		if total == len([]rune(target)) {
			respell(objs, target)
		}
		return
	}
	for i, o := range objs {
		old := o.LyricText
		tail := trailingPunctRe.FindString(old)
		cap_ := len([]rune(old)) > 0 && unicodeIsUpper([]rune(old)[0]) && i == 0
		t := sy[i]
		if cap_ {
			tr := []rune(t)
			if len(tr) > 0 {
				t = strings.ToUpper(string(tr[0])) + string(tr[1:])
			}
		}
		o.LyricText = t + tail
	}
}

func unicodeIsAlpha(r rune) bool {
	return unicode.IsLetter(r)
}
func unicodeIsUpper(r rune) bool {
	return unicode.IsUpper(r)
}

// ------------------------------------------------------------------ _realign (diff-based)

type diffOp struct {
	Tag            string // "equal"|"replace"|"delete"|"insert"
	A0, A1, B0, B1 int
}

// diffOpcodes — приближение difflib.SequenceMatcher.get_opcodes() через посимвольное
// выравнивание по Левенштейну (equal предпочитается replace/delete+insert при равной
// стоимости) — для коротких слов на расстоянии 1-2 правки совпадает с difflib.
func diffOpcodes(a, b []rune) []diffOp {
	n, m := len(a), len(b)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := 0; i <= n; i++ {
		dp[i][0] = i
	}
	for j := 0; j <= m; j++ {
		dp[0][j] = j
	}
	for i := 1; i <= n; i++ {
		for j := 1; j <= m; j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1]
			} else {
				del := dp[i-1][j] + 1
				ins := dp[i][j-1] + 1
				sub := dp[i-1][j-1] + 1
				dp[i][j] = minI(minI(del, ins), sub)
			}
		}
	}
	type cop struct{ tag byte }
	var ops []cop
	i, j := n, m
	for i > 0 || j > 0 {
		switch {
		case i > 0 && j > 0 && a[i-1] == b[j-1] && dp[i][j] == dp[i-1][j-1]:
			ops = append(ops, cop{'e'})
			i--
			j--
		case i > 0 && j > 0 && dp[i][j] == dp[i-1][j-1]+1:
			ops = append(ops, cop{'r'})
			i--
			j--
		case i > 0 && dp[i][j] == dp[i-1][j]+1:
			ops = append(ops, cop{'d'})
			i--
		default:
			ops = append(ops, cop{'i'})
			j--
		}
	}
	for l, r := 0, len(ops)-1; l < r; l, r = l+1, r-1 {
		ops[l], ops[r] = ops[r], ops[l]
	}
	tagName := map[byte]string{'e': "equal", 'r': "replace", 'd': "delete", 'i': "insert"}
	var out []diffOp
	ai, bi := 0, 0
	curTag, curA0, curB0 := "", 0, 0
	flush := func(a1, b1 int) {
		if curTag != "" {
			out = append(out, diffOp{curTag, curA0, a1, curB0, b1})
		}
	}
	for _, o := range ops {
		tag := tagName[o.tag]
		if tag != curTag {
			flush(ai, bi)
			curTag, curA0, curB0 = tag, ai, bi
		}
		switch o.tag {
		case 'e', 'r':
			ai++
			bi++
		case 'd':
			ai++
		default:
			bi++
		}
	}
	flush(ai, bi)
	return out
}

func diffMapIndex(ops []diffOp, srcLen, targetLen, i int) int {
	for _, op := range ops {
		if (op.A0 <= i && i < op.A1) || (i == op.A1 && op.Tag == "equal" && op.A1 == srcLen) {
			if op.Tag != "delete" {
				d := i - op.A0
				maxD := op.B1 - op.B0
				if d > maxD {
					d = maxD
				}
				return op.B0 + d
			}
			return op.B0
		}
		if i == op.A0 {
			return op.B0
		}
	}
	return targetLen
}

// realign — lyrics._realign: кладёт исправленное слово обратно по слогам, сохраняя
// напечатанные точки разбивки (with-out остаётся with-out при потере буквы: ith-out ->
// with-out).
func realign(objs []*Obj, target string) {
	var srcR []rune
	for _, o := range objs {
		for _, ch := range o.LyricText {
			if unicodeIsAlpha(ch) {
				srcR = append(srcR, []rune(strings.ToLower(string(ch)))[0])
			}
		}
	}
	var cuts []int
	n := 0
	for _, o := range objs[:len(objs)-1] {
		for _, ch := range o.LyricText {
			if unicodeIsAlpha(ch) {
				n++
			}
		}
		cuts = append(cuts, n)
	}
	targetR := []rune(target)
	ops := diffOpcodes(srcR, targetR)
	tc := make([]int, len(cuts))
	for i, c := range cuts {
		tc[i] = diffMapIndex(ops, len(srcR), len(targetR), c)
	}
	for i, a := range tc {
		if !(0 < a && a < len(targetR)) {
			return
		}
		if i > 0 && tc[i-1] >= a {
			return
		}
	}
	bounds := append([]int{0}, tc...)
	bounds = append(bounds, len(targetR))
	for i, o := range objs {
		piece := string(targetR[bounds[i]:bounds[i+1]])
		old := o.LyricText
		tail := trailingPunctRe.FindString(old)
		cap_ := len([]rune(old)) > 0 && unicodeIsUpper([]rune(old)[0]) && i == 0
		if cap_ {
			pr := []rune(piece)
			if len(pr) > 0 {
				piece = strings.ToUpper(string(pr[0])) + string(pr[1:])
			}
		}
		o.LyricText = piece + tail
	}
}
