import sys, os
from PIL import Image, ImageDraw, ImageFont
def icon(size, bg=True):
    S = size*4
    im = Image.new('RGBA', (S,S), (0,0,0,0))
    d = ImageDraw.Draw(im)
    if bg: d.rounded_rectangle([0,0,S-1,S-1], radius=S//5, fill=(11,16,32,255))
    # antenna
    w = S//28
    d.line([(S*0.36,S*0.12),(S*0.5,S*0.27)], fill=(255,204,0,255), width=w)
    d.line([(S*0.64,S*0.12),(S*0.5,S*0.27)], fill=(255,204,0,255), width=w)
    # tv body
    d.rounded_rectangle([S*0.14,S*0.27,S*0.86,S*0.80], radius=S//14, fill=(47,107,255,255))
    d.rounded_rectangle([S*0.20,S*0.33,S*0.80,S*0.74], radius=S//24, fill=(255,255,255,255))
    # play triangle
    d.polygon([(S*0.44,S*0.42),(S*0.44,S*0.65),(S*0.62,S*0.535)], fill=(47,107,255,255))
    # feet
    d.line([(S*0.32,S*0.80),(S*0.27,S*0.88)], fill=(255,204,0,255), width=w)
    d.line([(S*0.68,S*0.80),(S*0.73,S*0.88)], fill=(255,204,0,255), width=w)
    return im.resize((size,size), Image.LANCZOS)
out = sys.argv[1]
os.makedirs(out, exist_ok=True)
for s in (192, 512): icon(s).save(f'{out}/icon-{s}.png')
icon(1024).save(f'{out}/icon-1024.png')
# Android TV banner 320x180
b = Image.new('RGBA',(640,360),(11,16,32,255)); bi = icon(220, bg=False); b.paste(bi,(24,70),bi)
d = ImageDraw.Draw(b)
try: f = ImageFont.truetype('/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf', 68)
except Exception: f = ImageFont.load_default()
d.text((262,138),'Home TV',font=f,fill=(255,255,255,255))
b.resize((320,180),Image.LANCZOS).save(f'{out}/banner.png')
