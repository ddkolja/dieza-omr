package dieza

import "testing"

// TestItemDurIgnoresRestDurOverride — dur(obj,'r') внутри _voice_split (score.py:78-80) всегда
// возвращает REST_DUR.get(obj.shape) (или 0) и НЕ смотрит на dur_override — в отличие от
// _events (score.py:172), где override имеет приоритет. itemDur обслуживает только ход часов
// голоса внутри voiceSplit, поэтому должен повторять dur(), а не events().
func TestItemDurIgnoresRestDurOverride(t *testing.T) {
	r := &Sym{Shape: "QUARTER_REST", Attrs: map[string]any{"dur_override": "1/2"}}
	it := item{kind: "r", rest: r}
	got := itemDur(it)
	want := RestDur["QUARTER_REST"] // 1/4
	if got == nil || got.Cmp(want) != 0 {
		t.Fatalf("itemDur с dur_override = %v, хотел номинальную длительность по форме %v (override не должен учитываться в voice_split)", got, want)
	}
}

// TestItemDurUnknownRestShapeIsNilNotOverride — для неизвестной формы паузы без REST_DUR-записи
// dur() в Python возвращает F(0) (эквивалентно nil здесь, т.к. adv монотонно растёт от 0);
// override по-прежнему не должен подхватываться.
func TestItemDurUnknownRestShapeIsNilNotOverride(t *testing.T) {
	r := &Sym{Shape: "SOME_UNKNOWN_SHAPE", Attrs: map[string]any{"dur_override": "3/8"}}
	it := item{kind: "r", rest: r}
	if got := itemDur(it); got != nil {
		t.Fatalf("itemDur(неизвестная форма, с override) = %v, хотел nil (override не используется в voice_split)", got)
	}
}

// TestEventsRestDurOverrideWinsOverShape — _events (score.py:172): для паузы
// `dur_override` (если задан и парсится) ИМЕЕТ ПРИОРИТЕТ над номинальной длительностью
// по форме. До фикса events() в Go сначала смотрел RestDur[shape] и только для
// неизвестных форм — override, что давало другую длительность для паузы с известной
// формой И override одновременно.
func TestEventsRestDurOverrideWinsOverShape(t *testing.T) {
	staff := &Staff{Lines: [5][]StaffPoint{
		{{X: 0, Y: 0}}, {{X: 0, Y: 10}}, {{X: 0, Y: 20}}, {{X: 0, Y: 30}}, {{X: 0, Y: 40}},
	}}
	ctx := &StaffContext{Clef: "TREBLE"}
	r := &Sym{ID: 1, Shape: "QUARTER_REST", CX: 5, Attrs: map[string]any{"dur_override": "1/2"}}
	items := []item{{kind: "r", rest: r, X: r.CX}}
	evs := events(items, staff, ctx, map[[2]any]int{}, nil, 0)
	if len(evs) != 1 {
		t.Fatalf("events() вернул %d событий, хотел 1", len(evs))
	}
	want := RF(1, 2)
	if evs[0].Dur.Cmp(want) != 0 {
		t.Fatalf("Dur паузы с известной формой QUARTER_REST и dur_override=1/2 = %v, хотел %v (override должен победить форму)", evs[0].Dur, want)
	}
}

// TestEventsRestFallsBackToShapeWhenOverrideUnparseable — пустой/неразбираемый
// dur_override не должен ломать паузу: падаем на RestDur[shape], как делает
// Python `getattr(obj,'dur_override',None) or REST_DUR.get(obj.shape)` для "falsy" override.
func TestEventsRestFallsBackToShapeWhenOverrideUnparseable(t *testing.T) {
	staff := &Staff{Lines: [5][]StaffPoint{
		{{X: 0, Y: 0}}, {{X: 0, Y: 10}}, {{X: 0, Y: 20}}, {{X: 0, Y: 30}}, {{X: 0, Y: 40}},
	}}
	ctx := &StaffContext{Clef: "TREBLE"}
	r := &Sym{ID: 1, Shape: "QUARTER_REST", CX: 5, Attrs: map[string]any{"dur_override": ""}}
	items := []item{{kind: "r", rest: r, X: r.CX}}
	evs := events(items, staff, ctx, map[[2]any]int{}, nil, 0)
	if len(evs) != 1 {
		t.Fatalf("events() вернул %d событий, хотел 1", len(evs))
	}
	want := RestDur["QUARTER_REST"]
	if evs[0].Dur.Cmp(want) != 0 {
		t.Fatalf("Dur с неразбираемым override = %v, хотел номинальную %v", evs[0].Dur, want)
	}
}

// slurTestChord — аккорд без штиля (целая нота, Up==nil) с началом лиги «вниз».
func slurTestChord() (*Chord, *Sym) {
	h := &Sym{ID: 1, CX: 5, CY: 20}
	return &Chord{X: 5, Heads: []*Sym{h}, Alters: map[int]string{}, SlurStart: []string{"below"}}, h
}

// TestEventsSlurKeptOnChordOfSingleVoice — лига на целой ноте без штиля в двухголосном стане: аккорд
// лежит ровно в одном голосе (первом), а раньше начало лиги «вниз» оставлялось только у второго
// голоса и пропадало («Сосна», бас, такт 13: лига с целой ноты на такт 14).
func TestEventsSlurKeptOnChordOfSingleVoice(t *testing.T) {
	staff := &Staff{Lines: [5][]StaffPoint{
		{{X: 0, Y: 0}}, {{X: 0, Y: 10}}, {{X: 0, Y: 20}}, {{X: 0, Y: 30}}, {{X: 0, Y: 40}},
	}}
	ctx := &StaffContext{Clef: "TREBLE"}
	for _, voice := range []int{1, 2} {
		c, h := slurTestChord()
		evs := events([]item{{kind: "c", chord: c, heads: []*Sym{h}, X: c.X}}, staff, ctx, map[[2]any]int{}, nil, voice)
		if len(evs) != 1 || len(evs[0].SlurStart) != 1 {
			t.Fatalf("голос %d: аккорд лежит только в нём, начало лиги должно сохраниться: %+v", voice, evs)
		}
	}
}

// TestEventsSlurOfSharedChordGoesToOneVoice — аккорд, лежащий в обоих голосах, по-прежнему отдаёт
// лигу только одному из них (по направлению), иначе она задвоится.
func TestEventsSlurOfSharedChordGoesToOneVoice(t *testing.T) {
	staff := &Staff{Lines: [5][]StaffPoint{
		{{X: 0, Y: 0}}, {{X: 0, Y: 10}}, {{X: 0, Y: 20}}, {{X: 0, Y: 30}}, {{X: 0, Y: 40}},
	}}
	ctx := &StaffContext{Clef: "TREBLE"}
	got := map[int]int{}
	for _, voice := range []int{1, 2} {
		c, h := slurTestChord()
		evs := events([]item{{kind: "c", chord: c, heads: []*Sym{h}, X: c.X, shared: true}}, staff, ctx, map[[2]any]int{}, nil, voice)
		got[voice] = len(evs[0].SlurStart)
	}
	if got[1] != 0 || got[2] != 1 {
		t.Fatalf("лига «вниз» общего аккорда: голос 1 получил %d, голос 2 получил %d, хотел 0 и 1", got[1], got[2])
	}
}

// TestEventsSlurOfSplitChordGoesByPlacement — аккорд из двух целых нот (бас-divisi, D3 и D2) делится на два
// события по голосам; лига «над» уходит верхнему голосу, «под» — нижнему, а не обоим («Ныне отпущаеши», такт 9).
func TestEventsSlurOfSplitChordGoesByPlacement(t *testing.T) {
	staff := &Staff{Lines: [5][]StaffPoint{
		{{X: 0, Y: 0}}, {{X: 0, Y: 10}}, {{X: 0, Y: 20}}, {{X: 0, Y: 30}}, {{X: 0, Y: 40}},
	}}
	ctx := &StaffContext{Clef: "TREBLE"}
	upper := &Sym{ID: 1, CX: 5, CY: 10}
	lower := &Sym{ID: 2, CX: 5, CY: 40}
	for voice, want := range map[int][]string{1: {"above"}, 2: {"below"}} {
		c := &Chord{X: 5, Heads: []*Sym{upper, lower}, Alters: map[int]string{}, SlurStart: []string{"above", "below"}}
		heads := []*Sym{upper}
		if voice == 2 {
			heads = []*Sym{lower}
		}
		evs := events([]item{{kind: "c", chord: c, heads: heads, X: c.X}}, staff, ctx, map[[2]any]int{}, nil, voice)
		if len(evs) != 1 || len(evs[0].SlurStart) != 1 || evs[0].SlurStart[0] != want[0] {
			t.Fatalf("голос %d: ждали лигу %v, получили %+v", voice, want, evs)
		}
	}
}
