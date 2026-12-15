# Dibuja los iconos: dos círculos, uno por agente, que comparten una parte.
from PIL import Image, ImageDraw, ImageChops
import os, sys
A, B, F = (15, 107, 120), (168, 51, 106), (251, 252, 254)
def icono(n):
    k = 4 * n; s = k / 108
    im = Image.new('RGB', (k, k), F)
    m = [Image.new('L', (k, k), 0) for _ in 'ab']
    for x, cx in zip(m, (42, 66)): ImageDraw.Draw(x).ellipse([(cx - 22) * s, 32 * s, (cx + 22) * s, 76 * s], fill=255)
    im.paste(A, mask=m[0]); im.paste(B, mask=m[1]); im.paste((34, 42, 61), mask=ImageChops.multiply(*m))
    return im.resize((n, n), Image.LANCZOS)
d = os.path.dirname(os.path.abspath(__file__)) + '/res/'
for c, n in (('mdpi', 48), ('xxhdpi', 144)): icono(n).save(d + f'mipmap-{c}/icono.png')
a = Image.new('L', (288, 288), 0)
for cx in (100, 188): ImageDraw.Draw(a).ellipse([cx - 80, 64, cx + 80, 224], fill=255)
b = Image.new('L', (288, 288), 0); ImageDraw.Draw(b).ellipse([128, 104, 160, 184], fill=255)
w = Image.new('RGBA', (288, 288), (255, 255, 255, 0)); w.putalpha(ImageChops.subtract(a, b)); w.resize((72, 72), Image.LANCZOS).save(d + 'drawable/aviso.png')
