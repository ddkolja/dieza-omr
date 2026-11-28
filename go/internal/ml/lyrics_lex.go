package ml

// Перенос словарной части dieza_ml/lyrics.py: _words_db/_near/_lev(marks.levenshtein)/
// _lex_path/_vocab/_top/_rank/_deletes/_candidates/_plain/_near_lat/_syl_lat — используются
// как детектором языка (_pick_language), так и FinalizeSyllabic (словарная сверка после OCR).
//
// Пути словарей конфигурируются через OMR_LEX_DIR (каталог models/ целиком: models/lex/*.txt.gz
// и models/words-*.txt.gz лежат рядом, как в Python LEX=models/lex и _words_db=models/words-*).
// Когда переменная не задана (как на этой машине для разработки) или файла нет — все функции
// этого файла молча возвращают пустые множества/nil, то есть словарная сверка выключается, но
// не падает (ровно то поведение, которое попросил владелец для отсутствующего ngrams.json.gz,
// применённое последовательно и к остальным словарным файлам).

import (
	"bufio"
	"compress/gzip"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// lexModelsDir — OMR_LEX_DIR: корень models/ (НЕ models/lex — lex является подкаталогом,
// как и в Python: LEX = parents[2]/'models'/'lex', _words_db читает parents[2]/'models'/<name>).
//
// Если переменная не задана, каталог ищется рядом с моделью (OMR_MODEL_PATH лежит в том же
// models/) и затем как ./models и ../models от рабочего каталога: без словарей определение
// русского/церковнославянского текста держится на случайной разнице уверенности OCR, поэтому
// молчаливое отключение — не безопасное значение по умолчанию.
func lexModelsDir() string {
	if d := os.Getenv("OMR_LEX_DIR"); d != "" {
		return d
	}
	var cands []string
	if mp := os.Getenv("OMR_MODEL_PATH"); mp != "" {
		cands = append(cands, filepath.Dir(mp))
	}
	cands = append(cands, "models", filepath.Join("..", "models"))
	for _, d := range cands {
		if st, err := os.Stat(filepath.Join(d, "lex")); err == nil && st.IsDir() {
			return d
		}
	}
	return ""
}

// openGzipLines — открывает models/<rel>.txt.gz и построчно отдаёт содержимое; "", false,
// когда каталог не задан или файла нет (тихий no-op, как и везде в этом файле).
func openGzipLines(path string) ([]string, bool) {
	if path == "" {
		return nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	var out []string
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out, true
}

// ------------------------------------------------------------------ _words_db

var (
	wordsDBOnce sync.Once
	wordsDB     map[string]bool
)

// WordsDB — lyrics._words_db: объединение models/words-rus.txt.gz и models/words-lat.txt.gz
// (первое слово в каждой строке — целая форма, частотный хвост не нужен для членства).
func WordsDB() map[string]bool {
	wordsDBOnce.Do(func() {
		wordsDB = map[string]bool{}
		dir := lexModelsDir()
		if dir == "" {
			return
		}
		for _, name := range [2]string{"words-rus.txt.gz", "words-lat.txt.gz"} {
			lines, ok := openGzipLines(filepath.Join(dir, name))
			if !ok {
				continue
			}
			for _, l := range lines {
				l = strings.TrimSpace(l)
				if l == "" {
					continue
				}
				if f := strings.Fields(l); len(f) > 0 {
					wordsDB[f[0]] = true
				}
			}
		}
	})
	return wordsDB
}

var (
	byLenOnce sync.Once
	byLen     map[int][]string
)

var cyrRe = regexp.MustCompile(`[а-яё]`)

// Near — lyrics._near: единственное слово словаря той же длины, ближайшее к w (OCR путает
// t/d, c/e, n/u ...), или "" когда рядом ничего нет или выбор неоднозначен.
func Near(w string) string {
	byLenOnce.Do(func() {
		byLen = map[int][]string{}
		for x := range WordsDB() {
			byLen[len([]rune(x))] = append(byLen[len([]rune(x))], x)
		}
	})
	wr := []rune(w)
	if len(wr) < 4 {
		return ""
	}
	isCyr := cyrRe.MatchString(strings.ToLower(w))
	dmin := len(wr)/5 + 2
	best, tie := "", false
	for _, x := range byLen[len(wr)] {
		if cyrRe.MatchString(strings.ToLower(x)) != isCyr {
			continue
		}
		xr := []rune(x)
		d := 0
		for i := range wr {
			if wr[i] != xr[i] {
				d++
			}
		}
		if d < dmin {
			best, dmin, tie = x, d, false
		} else if d == dmin {
			tie = true
		}
	}
	if tie {
		return ""
	}
	return best
}

// ------------------------------------------------------------------ _vocab / _top / _rank

type lexCaches struct {
	mu    sync.Mutex
	vocab map[string]map[string]int
	top   map[string]map[string]bool
	rank  map[string]map[string]int
	del   map[string]map[string][]string
}

var lex = &lexCaches{
	vocab: map[string]map[string]int{},
	top:   map[string]map[string]bool{},
	rank:  map[string]map[string]int{},
	del:   map[string]map[string][]string{},
}

// lexPath — lyrics._lex_path: models/lex/<lang>.txt.gz, иначе models/words-<lang>.txt.gz.
func lexPath(lang string) string {
	dir := lexModelsDir()
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, "lex", lang+".txt.gz")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	p2 := filepath.Join(dir, "words-"+lang+".txt.gz")
	if _, err := os.Stat(p2); err == nil {
		return p2
	}
	return ""
}

// Vocab — lyrics._vocab: слово -> частота (models/lex/<lang>.txt.gz, самые частые первыми).
func Vocab(lang string) map[string]int {
	lex.mu.Lock()
	defer lex.mu.Unlock()
	if v, ok := lex.vocab[lang]; ok {
		return v
	}
	d := map[string]int{}
	if p := lexPath(lang); p != "" {
		if lines, ok := openGzipLines(p); ok {
			for _, l := range lines {
				parts := strings.Fields(l)
				if len(parts) == 0 {
					continue
				}
				n := 1
				if len(parts) > 1 {
					if v, err := strconv.Atoi(parts[1]); err == nil {
						n = v
					}
				}
				d[parts[0]] = n
			}
		}
	}
	lex.vocab[lang] = d
	return d
}

// Top — lyrics._top: n самых частых слов (хватает, чтобы различать языки, не загружая весь словарь).
func Top(lang string, n int) map[string]bool {
	lex.mu.Lock()
	defer lex.mu.Unlock()
	if t, ok := lex.top[lang]; ok {
		return t
	}
	out := map[string]bool{}
	if p := lexPath(lang); p != "" {
		if lines, ok := openGzipLines(p); ok {
			for i, l := range lines {
				if i >= n {
					break
				}
				l = strings.TrimSpace(l)
				if l == "" {
					continue
				}
				if f := strings.Fields(l); len(f) > 0 {
					out[f[0]] = true
				}
			}
		}
	}
	lex.top[lang] = out
	return out
}

// Rank — lyrics._rank: позиция w в частотном списке (0 = самое частое).
func Rank(lang, w string) int {
	lex.mu.Lock()
	r, ok := lex.rank[lang]
	lex.mu.Unlock()
	if !ok {
		r = map[string]int{}
		// детерминированный порядок частотного списка: читаем файл заново по строкам,
		// а не map(Vocab) (у map нет порядка) — как Python enumerate(_vocab(lang)) по
		// порядку вставки dict (которая сохраняет порядок чтения файла).
		if p := lexPath(lang); p != "" {
			if lines, ok2 := openGzipLines(p); ok2 {
				i := 0
				for _, l := range lines {
					parts := strings.Fields(l)
					if len(parts) == 0 {
						continue
					}
					if _, seen := r[parts[0]]; !seen {
						r[parts[0]] = i
						i++
					}
				}
			}
		}
		lex.mu.Lock()
		lex.rank[lang] = r
		lex.mu.Unlock()
	}
	if v, ok := r[w]; ok {
		return v
	}
	return 1000000000
}

// deletesOf — lyrics._deletes: все варианты w с одной удалённой буквой.
func deletesOf(w string) map[string]bool {
	r := []rune(w)
	out := map[string]bool{}
	for i := range r {
		out[string(r[:i])+string(r[i+1:])] = true
	}
	return out
}

// Candidates — lyrics._candidates: слова словаря в пределах двух правок от w, через индекс
// одно-буквенных удалений (быстро даже на 100k слов).
func Candidates(w, lang string) map[string]bool {
	lex.mu.Lock()
	idx, ok := lex.del[lang]
	lex.mu.Unlock()
	if !ok {
		idx = map[string][]string{}
		for x := range Vocab(lang) {
			if len([]rune(x)) < 3 {
				continue
			}
			keys := deletesOf(x)
			keys[x] = true
			for k := range keys {
				idx[k] = append(idx[k], x)
			}
		}
		lex.mu.Lock()
		lex.del[lang] = idx
		lex.mu.Unlock()
	}
	out := map[string]bool{}
	keys := deletesOf(w)
	keys[w] = true
	for k := range keys {
		for _, x := range idx[k] {
			out[x] = true
		}
	}
	return out
}

// plainLatin — lyrics._plain: без диакритики (Dóminus -> Dominus для латинского словаря).
func plainLatin(w string) string {
	var sb strings.Builder
	for _, r := range w {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// NearLat — lyrics._near_lat: ближайшее слово словаря, допуская пропущенные/лишние буквы;
// единственное или "". seen — счётчик слов, которые этот фрагмент уже явно показал (решает
// равенство: sanctus чаще santus).
func NearLat(w string, seen map[string]int, lang string) string {
	V := Vocab(lang)
	wr := []rune(w)
	if len(wr) < 2 || len(V) == 0 {
		return ""
	}
	if len(wr) <= 3 {
		if seen == nil {
			seen = map[string]int{}
		}
		type cand struct {
			w string
			n int
		}
		var cs []cand
		for x, n := range seen {
			if _, inV := V[x]; len([]rune(x)) == len(wr) && levenshtein(w, x) == 1 && inV {
				cs = append(cs, cand{x, n})
			}
		}
		if len(cs) == 0 {
			return ""
		}
		// sort by -n (чаще встреченное — первым)
		for i := 1; i < len(cs); i++ {
			for j := i; j > 0 && cs[j].n > cs[j-1].n; j-- {
				cs[j], cs[j-1] = cs[j-1], cs[j]
			}
		}
		if len(cs) == 1 || cs[0].n >= 2*cs[1].n {
			return cs[0].w
		}
		return ""
	}
	lim := int(0.3*float64(len(wr)) + 0.5)
	if lim < 1 {
		lim = 1
	}
	if lim > 2 {
		lim = 2
	}
	top := 1
	for _, v := range V {
		if v > top {
			top = v
		}
	}
	if seen == nil {
		seen = map[string]int{}
	}
	type scored struct {
		lev  int
		negS float64
		w    string
	}
	var out []scored
	for x := range Candidates(w, lang) {
		negS := -(float64(V[x])/float64(top)*1e6 + 10*float64(seen[x]))
		out = append(out, scored{levenshtein(w, x), negS, x})
	}
	if len(out) == 0 {
		return ""
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && (out[j].lev < out[j-1].lev ||
			(out[j].lev == out[j-1].lev && (out[j].negS < out[j-1].negS ||
				(out[j].negS == out[j-1].negS && out[j].w < out[j-1].w)))); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if out[0].lev > lim {
		return ""
	}
	if len(out) > 1 && out[1].lev == out[0].lev && -out[1].negS*2 > -out[0].negS {
		return ""
	}
	return out[0].w
}

// ------------------------------------------------------------------ _syl_lat

var latVowels = map[rune]bool{'a': true, 'e': true, 'i': true, 'o': true, 'u': true, 'y': true,
	'á': true, 'é': true, 'í': true, 'ó': true, 'ú': true}

func isMuteLiquid(c0, c1 string) bool {
	liquid := c1 == "l" || c1 == "r"
	mute := map[string]bool{"b": true, "c": true, "d": true, "g": true, "p": true, "t": true, "f": true}[c0]
	return liquid && mute
}

// SylLat — lyrics._syl_lat: латинские слоги — согласная между гласными открывает следующий
// слог, два согласных режутся (кроме mute+liquid и qu/ch/ph/th/gu); ae, oe, au — один гласный.
func SylLat(word string) []string {
	wl := strings.ToLower(word)
	var units []string
	i := 0
	rs := []rune(wl)
	for i < len(rs) {
		two := ""
		if i+2 <= len(rs) {
			two = string(rs[i : i+2])
		}
		switch two {
		case "ae", "oe", "au", "qu", "ch", "ph", "th":
			units = append(units, two)
			i += 2
			continue
		case "gu":
			if i+2 < len(rs) { // не "gu" в конце слова
				units = append(units, two)
				i += 2
				continue
			}
		}
		units = append(units, string(rs[i]))
		i++
	}
	isV := make([]bool, len(units))
	for k, u := range units {
		last := []rune(u)[len([]rune(u))-1]
		isV[k] = latVowels[last] && u != "qu" && u != "gu"
	}
	var vs []int
	for k, v := range isV {
		if v {
			vs = append(vs, k)
		}
	}
	if len(vs) <= 1 {
		return []string{word}
	}
	var cuts []int
	for idx := 0; idx < len(vs)-1; idx++ {
		a, b := vs[idx], vs[idx+1]
		cons := units[a+1 : b]
		switch {
		case len(cons) <= 1:
			cuts = append(cuts, a+1)
		case len(cons) == 2 && isMuteLiquid(cons[0], cons[1]):
			cuts = append(cuts, a+1)
		default:
			cuts = append(cuts, a+1+len(cons)-1)
		}
	}
	var out []string
	prev := 0
	for _, c := range cuts {
		out = append(out, strings.Join(units[prev:c], ""))
		prev = c
	}
	out = append(out, strings.Join(units[prev:], ""))
	return out
}
