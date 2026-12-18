// Package knowledge — перенос dieza_ml/knowledge.py: база знаний движка (app/knowledge/*.json
// в Python; здесь — go:embed копия тех же файлов, побайтово идентичных, см. data/*.json):
// словесные обозначения (темп, характер, динамика), инструменты и голоса хора, размеры,
// ключи/тональности. Загружается один раз (как Python lru_cache), отвечает на вопросы,
// которые задают шаги распознавания (это слово — темп? какую партию называет подпись? какой
// диапазон у тенора?).
//
// Используется go/internal/ml/marks.go (задача 6/9 плана: TERMS для find_words, instrument_of_label
// для find_staff_labels) и в будущем go/internal/dieza (passport.py: тональность/темп в шапке).
package knowledge

import (
	"embed"
	"encoding/json"
	"log/slog"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

//go:embed data/*.json
var dataFS embed.FS

func load(name string, out any) bool {
	b, err := dataFS.ReadFile("data/" + name + ".json")
	if err != nil {
		slog.Error("knowledge: read embedded data failed", "name", name, "err", err)
		return false
	}
	if err := json.Unmarshal(b, out); err != nil {
		slog.Error("knowledge: decode embedded data failed", "name", name, "err", err)
		return false
	}
	return true
}

// ------------------------------------------------------------------ terms.json

// Term — словесное обозначение (knowledge.py: словарь из terms.json["terms"]).
type Term struct {
	T   string   `json:"t"`
	V   []string `json:"v,omitempty"`
	Cat string   `json:"cat"`
	Bpm []int    `json:"bpm,omitempty"` // [lo, hi] или отсутствует
	Vel *int     `json:"vel,omitempty"`
}

type termsFile struct {
	Terms []*Term `json:"terms"`
}

var (
	termsOnce  sync.Once
	termsData  []*Term
	termIdxMap map[string]*Term
	termFormsL []string
)

func loadTerms() {
	termsOnce.Do(func() {
		var f termsFile
		load("terms", &f)
		termsData = f.Terms
		termIdxMap = map[string]*Term{}
		for _, t := range termsData {
			forms := append([]string{t.T}, t.V...)
			for _, form := range forms {
				if _, ok := termIdxMap[form]; !ok { // setdefault: первое вхождение выигрывает
					termIdxMap[form] = t
				}
			}
		}
		for form := range termIdxMap {
			termFormsL = append(termFormsL, form)
		}
		sort.Strings(termFormsL) // детерминированный порядок (Python: порядок вставки dict, здесь неважен для потребителей)
	})
}

// TermIndex — knowledge.term_index: каждая письменная форма каждого термина -> его запись.
func TermIndex() map[string]*Term {
	loadTerms()
	return termIdxMap
}

// TermForms — knowledge.term_forms.
func TermForms() []string {
	loadTerms()
	return termFormsL
}

// TermEntry — knowledge.term_entry.
func TermEntry(form string) *Term {
	loadTerms()
	return termIdxMap[form]
}

var tempoCats = map[string]bool{"tempo": true, "tempo_change": true, "tempo_mod": true}

// TempoCat — true, если cat — один из TEMPO_CATS.
func TempoCat(cat string) bool { return tempoCats[cat] }

// TempoBPM — knowledge.tempo_bpm: темп четвертей для проигрывания (середина обычного
// диапазона), или nil.
func TempoBPM(e *Term) *int {
	if e == nil || len(e.Bpm) != 2 {
		return nil
	}
	v := int(math.Round(float64(e.Bpm[0]+e.Bpm[1]) / 2))
	return &v
}

// ------------------------------------------------------------------ fold / _lev

// Fold — knowledge.fold: нижний регистр без диакритики и шумной пунктуации
// ('Più mosso' -> 'piu mosso').
func Fold(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "ß", "ss")
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, s)
	if err != nil {
		out = s
	}
	out = wsRe.ReplaceAllString(out, " ")
	return strings.TrimSpace(out)
}

var wsRe = regexp.MustCompile(`\s+`)

// ------------------------------------------------------------------ _PITCH / midi_of

var pitchRe = regexp.MustCompile(`^([A-Ga-g])([#♯b♭]?)(-?\d)$`)

var pitchBase = map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}

// MidiOf — knowledge.midi_of: 'B♭3' -> 58, 'C#4' -> 61; nil когда строка не разбирается.
func MidiOf(name string) *int {
	m := pitchRe.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return nil
	}
	step := strings.ToUpper(m[1])[0]
	acc := m[2]
	octv, err := strconv.Atoi(m[3])
	if err != nil {
		return nil
	}
	base := pitchBase[step]
	alt := 0
	if acc == "#" || acc == "♯" {
		alt = 1
	} else if acc == "b" || acc == "♭" {
		alt = -1
	}
	v := 12*(octv+1) + base + alt
	return &v
}

// ------------------------------------------------------------------ instruments.json

// Instrument — элемент instruments.json["items"] (knowledge.py: словарь).
type Instrument struct {
	ID      string   `json:"id"`
	Group   string   `json:"group"`
	Order   int      `json:"order"`
	Names   []string `json:"names"`
	Range   []string `json:"range,omitempty"`
	Comfort []string `json:"comfort,omitempty"`
	Clefs   []string `json:"clefs,omitempty"`
	Staves  int      `json:"staves,omitempty"`
}

type instrumentsFile struct {
	Items []*Instrument `json:"items"`
}

var (
	instrOnce sync.Once
	instrList []*Instrument
	nameIdx   []nameEntry
)

type nameEntry struct {
	folded string
	it     *Instrument
}

func loadInstruments() {
	instrOnce.Do(func() {
		var f instrumentsFile
		load("instruments", &f)
		instrList = f.Items
		for _, it := range instrList {
			for _, n := range it.Names {
				nameIdx = append(nameIdx, nameEntry{strings.TrimRight(Fold(n), "."), it})
			}
		}
	})
}

// Instruments — knowledge.instruments.
func Instruments() []*Instrument {
	loadInstruments()
	return instrList
}

// nonWordDashRe — knowledge.py's re.sub(r'[^\w\s.\-]', ...): Python's \w is Unicode-aware
// by default (letters/digits/underscore of any script), Go's \w in RE2 is ASCII-only, so the
// equivalent needs \p{L}\p{N} explicitly.
var nonWordDashRe = regexp.MustCompile(`[^\p{L}\p{N}_\s.\-]`)

// InstrumentOfLabel — knowledge.instrument_of_label: инструмент или голос, который называет
// подпись партии ('TENOR SOLO.', 'Accomp', 'Сопр.'), с min_score=0.75 по умолчанию; nil, если
// ничего не подошло.
func InstrumentOfLabel(text string, minScore float64) *Instrument {
	loadInstruments()
	t := strings.Trim(Fold(nonWordDashRe.ReplaceAllString(text, " ")), " .-")
	if len([]rune(t)) < 1 {
		return nil
	}
	var best *Instrument
	bestScore := -1.0
	for _, e := range nameIdx {
		if e.folded == "" {
			continue
		}
		var sc float64
		if t == e.folded {
			sc = 1.0
		} else {
			sc = seqMatchRatio(t, e.folded)
		}
		if sc < minScore && len(e.folded) >= 3 && strings.HasPrefix(t, e.folded+" ") {
			sc = 0.9
		}
		if best == nil || sc > bestScore {
			best, bestScore = e.it, sc
		}
	}
	if best != nil && bestScore >= minScore {
		return best
	}
	return nil
}

// VocalRange — knowledge.vocal_range: (lo, hi) MIDI или (nil, nil), если инструмент
// неизвестен или у него нет диапазона.
func VocalRange(partID string) (*int, *int) {
	loadInstruments()
	for _, it := range instrList {
		if it.ID == partID {
			if len(it.Range) != 2 {
				return nil, nil
			}
			return MidiOf(it.Range[0]), MidiOf(it.Range[1])
		}
	}
	return nil, nil
}

// ------------------------------------------------------------------ meters.json

type meterEntry struct {
	Sig        string `json:"sig"`
	BeamGroups []int  `json:"beam_groups,omitempty"`
}

type metersFile struct {
	BeatTypes []int        `json:"beat_types"`
	Common    []meterEntry `json:"common"`
}

var (
	metersOnce sync.Once
	metersData metersFile
)

func loadMeters() {
	metersOnce.Do(func() { load("meters", &metersData) })
}

// KnownMeter — knowledge.known_meter: true, если размер есть в базе знаний (или это
// n/2^k со здравым n).
func KnownMeter(beats, beatType int) bool {
	loadMeters()
	sig := strconv.Itoa(beats) + "/" + strconv.Itoa(beatType)
	for _, m := range metersData.Common {
		if m.Sig == sig {
			return true
		}
	}
	for _, bt := range metersData.BeatTypes {
		if bt == beatType {
			return beats >= 1 && beats <= 32
		}
	}
	return false
}

// BeamGroups — knowledge.beam_groups.
func BeamGroups(beats, beatType int) []int {
	loadMeters()
	sig := strconv.Itoa(beats) + "/" + strconv.Itoa(beatType)
	for _, m := range metersData.Common {
		if m.Sig == sig {
			return m.BeamGroups
		}
	}
	return nil
}

// ------------------------------------------------------------------ clefs_keys.json (keys)

type keyEntry struct {
	Fifths int    `json:"fifths"`
	Major  string `json:"major"`
	Minor  string `json:"minor"`
}

type clefsKeysFile struct {
	Keys []keyEntry `json:"keys"`
}

var (
	keysOnce sync.Once
	keysData clefsKeysFile
)

func loadKeys() {
	keysOnce.Do(func() { load("clefs_keys", &keysData) })
}

// KeyByFifths — clefs_keys.json["keys"], запись с данным числом знаков при ключе (circle
// of fifths), или nil.
func KeyByFifths(fifths int) (major, minor string, ok bool) {
	loadKeys()
	for _, k := range keysData.Keys {
		if k.Fifths == fifths {
			return k.Major, k.Minor, true
		}
	}
	return "", "", false
}

// ------------------------------------------------------------------ ru_name

var soloVoiceIDs = map[string]bool{
	"soprano": true, "mezzo": true, "alto": true, "tenor": true, "baritone": true, "bass": true,
}

var cyrRe = regexp.MustCompile(`[а-яё]`)

// RuName — knowledge.ru_name: название партии по-русски; сольный голос сохраняет тип
// голоса ("Тенор соло").
func RuName(itemID, label string) *string {
	loadInstruments()
	var it *Instrument
	for _, i := range instrList {
		if i.ID == itemID {
			it = i
			break
		}
	}
	if it == nil {
		return nil
	}
	if itemID == "solo_voice" {
		for _, w := range strings.Fields(strings.ReplaceAll(Fold(label), ".", " ")) {
			v := InstrumentOfLabel(w, 0.85)
			if v != nil && soloVoiceIDs[v.ID] {
				base := RuName(v.ID, "")
				if base != nil {
					s := *base + " соло"
					return &s
				}
			}
		}
		s := "Соло"
		return &s
	}
	for _, n := range it.Names {
		low := strings.ToLower(n)
		if cyrRe.MatchString(low) && !strings.HasSuffix(n, ".") {
			return &n
		}
	}
	if len(it.Names) > 0 {
		return &it.Names[0]
	}
	return nil
}
