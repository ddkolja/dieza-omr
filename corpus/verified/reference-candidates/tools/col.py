# col.py page x ylo yhi : staff lines (from clean col nearby) and ink runs in 8px column at x (runs>=6)
import sys, numpy as np
from PIL import Image
p,x,y0,y1=map(int,sys.argv[1:5]); xl=int(sys.argv[5]) if len(sys.argv)>5 else x-40
A=np.array(Image.open(f"p-{p}.png").convert("L"))<128
def runs(c,mn):
    r=[];i=0
    while i<len(c):
        if c[i]:
            s=i
            while i<len(c) and c[i]: i+=1
            if i-s>=mn: r.append((y0+s,y0+i-1))
        i+=1
    return r
lc=A[y0:y1,xl-3:xl+3].mean(1)>0.6
L=[(a+b)/2 for a,b in runs(lc,2)]
print('lines',[round(v) for v in L])
c=A[y0:y1,x-4:x+4].mean(1)>0.5
print('runs ',runs(c,3))
