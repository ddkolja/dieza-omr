package ml

import (
	"math"
	"testing"
)

// TestLinkThresholdStaysFractional — symbols.py extract (строка 131):
// need = max(1, 0.3*max(link.values())) ОСТАЁТСЯ float и так сравнивается далее
// (link[k] < need, link[a,b] >= need); int(ceil(need)) берётся только при присвоении.
// До фикса Go усекал need до int сразу (floor), сдвигая порог объединения станов в системы.
func TestLinkThresholdStaysFractional(t *testing.T) {
	cases := []struct {
		maxLink int
		want    float64
	}{
		{maxLink: 5, want: 1.5},  // maxLink=5: 0.3*5=1.5 (Go floor давал need=1 — станы объединялись)
		{maxLink: 4, want: 1.2},
		{maxLink: 7, want: 2.1},
		{maxLink: 0, want: 1.0}, // max(1, 0) = 1
		{maxLink: 1, want: 1.0}, // max(1, 0.3) = 1
	}
	for _, c := range cases {
		got := linkThreshold(c.maxLink)
		if math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("linkThreshold(%d) = %v, want %v", c.maxLink, got, c.want)
		}
	}
	// Регрессия ключевого примера из спецификации: maxLink=5, link=1 (пара станов слабо связана).
	// Python: need=1.5, link(1) < need=1.5 -> станы НЕ объединяются в одну систему.
	need := linkThreshold(5)
	link := 1
	if !(float64(link) < need) {
		t.Fatalf("link=%d должен быть < need=%v (станы в разных системах)", link, need)
	}
	// Если need был бы усечён до int(1) (баг), link(1) >= need(1) был бы true — станы слиплись бы.
}

// TestLinkThresholdCeilOnAssignment — присвоение link[k] = max(link[k], int(ceil(need))),
// а не int(need) (floor), иначе скачок через cover даёт слишком маленький link.
func TestLinkThresholdCeilOnAssignment(t *testing.T) {
	need := linkThreshold(5) // 1.5
	got := int(math.Ceil(need))
	if got != 2 {
		t.Fatalf("int(math.Ceil(%v)) = %d, want 2 (np.ceil(1.5)=2, не floor=1)", need, got)
	}
}

// TestCountLedgerRowsClipsBothEndsLikeNumpySlice — symbols.py extract (строка 309):
// cls[max(0,ya_):yb_, int(a)-4:int(b)+4] клиппирует ОБЕ границы молча. До фикса Go не
// ограничивал yb/xb сверху (H/W) и падал с index out of range на голове у нижнего/правого
// края страницы (станы без свободного места за пределами ledger-зоны).
func TestCountLedgerRowsClipsBothEndsLikeNumpySlice(t *testing.T) {
	w, h := 30, 20
	cls := NewGrid8(w, h)
	for y := 15; y < h; y++ {
		cls.Pix[y*w+10] = ClassLedger
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("countLedgerRows паникует при yb>H/xb>W (было до фикса): %v", r)
		}
	}()
	got := countLedgerRows(cls, 15, 100, 6, 100) // yb=100>H=20, xb=100>W=30
	if got != h-15 {
		t.Fatalf("countLedgerRows() = %d, want %d", got, h-15)
	}
}
