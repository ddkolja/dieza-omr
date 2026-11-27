# m2.py page staff_top clef x [x...]
# local staff lines from nearby clean columns; head runs (thick) at x-5,x,x+5 -> pitch names
import sys
import numpy as np
from PIL import Image
p, top, clef = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
HOL = clef.endswith('o'); clef = clef[0]
A = np.array(Image.open(f"p-{p}.png").convert("L")) < 128
NT = ['C7','B6','A6','G6','F6','E6','D6','C6','B5','A5','G5','F5','E5','D5','C5','B4','A4','G4','F4','E4','D4','C4','B3','A3','G3','F3','E3','D3','C3']
NB = ['E5','D5','C5','B4','A4','G4','F4','E4','D4','C4','B3','A3','G3','F3','E3','D3','C3','B2','A2','G2','F2','E2','D2','C2','B1','A1','G1','F1','E1']
names = NT if clef == 't' else NB
def runs(c):
    r = []; i = 0
    while i < len(c):
        if c[i]:
            s = i
            while i < len(c) and c[i]: i += 1
            r.append((s, i - 1))
        i += 1
    return r
def lines_at(x):
    y0 = top - 30
    c = A[y0:top + 120, x - 2:x + 3].mean(1) > 0.6
    rr = [(y0 + a + y0 + b) / 2 for a, b in runs(c) if b - a <= 6]
    for i in range(len(rr) - 4):
        s = np.array(rr[i:i+5]); d = np.diff(s)
        if d.min() >= 17 and d.max() <= 25 and d.max() - d.min() <= 3: return s
    return None
for xs in sys.argv[4:]:
    x = int(xs)
    Ls = []
    for off in range(8, 90, 3):
        for sg in (-1, 1):
            L = lines_at(x + sg * off)
            if L is not None: Ls.append(L)
        if len(Ls) >= 6: break
    if not Ls: print(x, 'nolines'); continue
    L = np.median(np.array(Ls), 0); g = (L[4] - L[0]) / 4
    found = {}
    for dx in (-6, -3, 0, 3, 6):
        c = A[int(L[0] - 5*g):int(L[4] + 5*g), x + dx - 1:x + dx + 2].mean(1) > 0.5
        if HOL:
            idx_ = np.nonzero(c)[0]
            for a_, b_ in zip(idx_[:-1], idx_[1:]):
                if 1 < b_ - a_ <= 0.5 * g: c[a_:b_] = True
        for a, b in runs(c):
            h = b - a + 1
            if h < 0.55 * g: continue
            n = max(1, int(round(h / g)))
            for k in range(n):
                cy = L[0] - 5*g + a + (k + 0.5) * h / n
                st = (cy - L[0]) / (g / 2)
                found.setdefault(int(round(st)), []).append(st - round(st))
    out = []
    for k in sorted(found):
        if len(found[k]) < 2: continue
        idx = 11 + k
        out.append(f"{names[idx] if 0 <= idx < len(names) else '?'}({np.mean(found[k]):+.1f}x{len(found[k])})")
    print(x, ' '.join(out))
