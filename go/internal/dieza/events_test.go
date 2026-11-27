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
