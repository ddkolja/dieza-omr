# ov2.py page ttop btop x0 x1 scale -> c.png  (grid from robust linear staff fit)
import sys, numpy as np
from PIL import Image, ImageDraw, ImageFont
p,tt,bt,x0,x1=map(int,sys.argv[1:6]); sc=float(sys.argv[6])
A=np.array(Image.open(f"p-{p}.png").convert("L"))<128
NT=['C7','B6','A6','G6','F6','E6','D6','C6','B5','A5','G5','F5','E5','D5','C5','B4','A4','G4','F4','E4','D4','C4','B3','A3','G3','F3','E3','D3','C3']
NB=['E5','D5','C5','B4','A4','G4','F4','E4','D4','C4','B3','A3','G3','F3','E3','D3','C3','B2','A2','G2','F2','E2','D2','C2','B1','A1','G1','F1','E1']
def fitstaff(top):
    pts=[]
    for x in range(260,2300,20):
        prof=A[top-40:top+130,x:x+16].mean(1); pk=[]
        for i in range(1,len(prof)-1):
            if prof[i]>=0.55 and prof[i]>=prof[i-1] and prof[i]>=prof[i+1]:
                if pk and i-pk[-1]<7:
                    if prof[i]>prof[pk[-1]]: pk[-1]=i
                else: pk.append(i)
        for a in range(len(pk)-4):
            s=np.array(pk[a:a+5]); d=np.diff(s)
            if 17<=d.min() and d.max()<=25 and d.max()-d.min()<=4 and abs(s[0]-40)<25:
                pts.append((x+8,top-40+s[0],(s[4]-s[0])/4)); break
    P=np.array(pts)
    def fit(xs,ys):
        c=np.polyfit(xs,ys,1)
        for _ in range(3):
            r=ys-np.polyval(c,xs); k=np.abs(r)<2.5*max(np.std(r),0.5); c=np.polyfit(xs[k],ys[k],1)
        return c
    return fit(P[:,0],P[:,1]),fit(P[:,0],P[:,2])
Y0,Y1=tt-160,bt+230
img=Image.open(f"p-{p}.png").convert("RGB").crop((x0,Y0,x1,Y1))
img=img.resize((int(img.width*sc),int(img.height*sc)),Image.LANCZOS)
d=ImageDraw.Draw(img); f=ImageFont.truetype("/System/Library/Fonts/Helvetica.ttc",14)
for top,names in ((tt,NT),(bt,NB)):
    ct,cg=fitstaff(top)
    for xs in range(x0,x1,30):
        l0=np.polyval(ct,xs); g=np.polyval(cg,xs)
        for k in range(-10,19):
            i=11+k
            if not(0<=i<len(names)) or (0<=k<=8 and k%2==0): continue
            y=(l0+g*k/2-Y0)*sc; n=names[i]
            col=(0,170,0) if n[0]=='C' else ((220,0,0) if k%2==0 else (0,120,255))
            d.line([((xs-x0)*sc,y),((min(xs+30,x1)-x0)*sc-2,y)],fill=col,width=1)
            if ((xs-x0)//30)%6==0: d.text(((xs-x0)*sc+2,y-8),n,fill=col,font=f)
img.save('c.png')
