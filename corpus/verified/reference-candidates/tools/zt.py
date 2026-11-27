# zt.py page x0 x1 staff_top_line_y spacing clef scale  -> z.png with pitch ticks every half-step
import sys
from PIL import Image, ImageDraw
p,x0,x1=map(int,sys.argv[1:4]); ty=float(sys.argv[4]); g=float(sys.argv[5]); clef=sys.argv[6]; sc=float(sys.argv[7])
NT=['C7','B6','A6','G6','F6','E6','D6','C6','B5','A5','G5','F5','E5','D5','C5','B4','A4','G4','F4','E4','D4','C4','B3','A3','G3','F3','E3']
NB=['E5','D5','C5','B4','A4','G4','F4','E4','D4','C4','B3','A3','G3','F3','E3','D3','C3','B2','A2','G2','F2','E2','D2','C2','B1','A1','G1']
names=NT if clef=='t' else NB
y0=int(ty-5*g); y1=int(ty+9*g)
im=Image.open(f'p-{p}.png').convert('RGB').crop((x0,y0,x1,y1)); im=im.resize((int(im.width*sc),int(im.height*sc)),Image.LANCZOS)
d=ImageDraw.Draw(im)
for k in range(-9,18):
    i=11+k
    if not(0<=i<len(names)): continue
    yy=(ty+k*g/2-y0)*sc
    col=(255,0,0) if k%2==0 else (0,120,255)
    d.line([(0,yy),(30,yy)],fill=col,width=2); d.text((32,yy-6),names[i],fill=col)
    d.line([(im.width-30,yy),(im.width,yy)],fill=col,width=2)
im.save('z.png')
