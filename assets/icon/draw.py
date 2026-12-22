from PIL import Image, ImageDraw, ImageFilter
import math, sys
SQUARE = "--square" in sys.argv   # store icon: no rounded corners, no border
S = 4                      # supersample
N = 256 * S
def P(v): return int(v * S)

img = Image.new('RGBA', (N, N), (0, 0, 0, 0))
d = ImageDraw.Draw(img)

# background: rounded dark tile
if SQUARE:
    d.rectangle([0, 0, N - 1, N - 1], fill=(10, 18, 32, 255))
else:
    d.rounded_rectangle([0, 0, N - 1, N - 1], radius=P(44), fill=(10, 18, 32, 255))
# faint vignette ring for depth
ring = Image.new('RGBA', (N, N), (0, 0, 0, 0))
rd = ImageDraw.Draw(ring)
if not SQUARE: rd.rounded_rectangle([P(6), P(6), N - P(6), N - P(6)], radius=P(40), outline=(0, 90, 120, 90), width=P(3))
img = Image.alpha_composite(img, ring)
d = ImageDraw.Draw(img)

cx, base_y, R = 128, 176, 74   # dome centre x, base line y, radius

# ground shadow
sh = Image.new('RGBA', (N, N), (0, 0, 0, 0))
ImageDraw.Draw(sh).ellipse([P(cx - 84), P(base_y + 14), P(cx + 84), P(base_y + 34)], fill=(0, 0, 0, 150))
sh = sh.filter(ImageFilter.GaussianBlur(P(5)))
img = Image.alpha_composite(img, sh)
d = ImageDraw.Draw(img)

# dome: stacked chords give simple cel shading (light from upper left)
dome = Image.new('RGBA', (N, N), (0, 0, 0, 0))
dd = ImageDraw.Draw(dome)
dd.pieslice([P(cx - R), P(base_y - R), P(cx + R), P(base_y + R)], 180, 360, fill=(176, 98, 40, 255))
# shadow side (right/bottom) and highlight (upper left) as offset ellipses clipped to dome
mask = Image.new('L', (N, N), 0)
ImageDraw.Draw(mask).pieslice([P(cx - R), P(base_y - R), P(cx + R), P(base_y + R)], 180, 360, fill=255)
hl = Image.new('RGBA', (N, N), (0, 0, 0, 0))
ImageDraw.Draw(hl).ellipse([P(cx - R + 10), P(base_y - R + 8), P(cx + 22), P(base_y - 6)], fill=(222, 140, 66, 255))
ImageDraw.Draw(hl).ellipse([P(cx - R + 22), P(base_y - R + 16), P(cx - 6), P(base_y - 30)], fill=(240, 172, 98, 255))
shd = Image.new('RGBA', (N, N), (0, 0, 0, 0))
ImageDraw.Draw(shd).ellipse([P(cx - 30), P(base_y - R - 40), P(cx + R + 50), P(base_y + 60)], fill=(0, 0, 0, 0))
dome = Image.alpha_composite(dome, Image.composite(hl, Image.new('RGBA', (N, N), (0, 0, 0, 0)), mask))
# rim shadow on the right side
rim = Image.new('RGBA', (N, N), (0, 0, 0, 0))
rdw = ImageDraw.Draw(rim)
rdw.pieslice([P(cx - R), P(base_y - R), P(cx + R), P(base_y + R)], 180, 360, fill=(0, 0, 0, 0))
for i in range(14):
    a = 0.30 * (1 - i / 14)
    rdw.arc([P(cx - R + i), P(base_y - R + i), P(cx + R - i), P(base_y + R - i)], 292, 360, fill=(60, 24, 4, int(255 * a)), width=P(1.5))
dome = Image.alpha_composite(dome, rim)
dome.putalpha(Image.eval(mask, lambda v: v))
img = Image.alpha_composite(img, dome)
d = ImageDraw.Draw(img)

# panel seam arcs (copper-dark)
d.arc([P(cx - 56), P(base_y - 56), P(cx + 56), P(base_y + 56)], 200, 340, fill=(110, 56, 20, 255), width=P(3))

# base band with amber trim
d.rounded_rectangle([P(cx - R - 8), P(base_y), P(cx + R + 8), P(base_y + 20)], radius=P(8), fill=(34, 42, 58, 255))
d.rectangle([P(cx - R - 4), P(base_y + 3), P(cx + R + 4), P(base_y + 6)], fill=(255, 176, 0, 255))

# visor slit with glow
glow = Image.new('RGBA', (N, N), (0, 0, 0, 0))
ImageDraw.Draw(glow).rounded_rectangle([P(cx - 46), P(base_y - 52), P(cx + 46), P(base_y - 34)], radius=P(9), fill=(0, 220, 255, 200))
glow = glow.filter(ImageFilter.GaussianBlur(P(8)))
img = Image.alpha_composite(img, glow)
d = ImageDraw.Draw(img)
d.rounded_rectangle([P(cx - 42), P(base_y - 50), P(cx + 42), P(base_y - 36)], radius=P(7), fill=(8, 22, 34, 255))
d.rounded_rectangle([P(cx - 38), P(base_y - 47), P(cx + 38), P(base_y - 39)], radius=P(4), fill=(0, 230, 255, 255))
d.rounded_rectangle([P(cx - 30), P(base_y - 46), P(cx + 6), P(base_y - 43)], radius=P(2), fill=(190, 250, 255, 255))

# rivets
for rx, ry in [(cx - 52, base_y - 16), (cx, base_y - 16), (cx + 52, base_y - 16)]:
    d.ellipse([P(rx - 4), P(ry - 4), P(rx + 4), P(ry + 4)], fill=(70, 34, 12, 255))
    d.ellipse([P(rx - 3), P(ry - 3), P(rx + 1), P(ry + 1)], fill=(236, 170, 100, 255))

# antenna + broadcasting orb
top = base_y - R
d.rectangle([P(cx - 2), P(top - 26), P(cx + 2), P(top + 2)], fill=(150, 158, 172, 255))
ox, oy = cx, top - 32
og = Image.new('RGBA', (N, N), (0, 0, 0, 0))
ImageDraw.Draw(og).ellipse([P(ox - 14), P(oy - 14), P(ox + 14), P(oy + 14)], fill=(0, 220, 255, 170))
og = og.filter(ImageFilter.GaussianBlur(P(6)))
img = Image.alpha_composite(img, og)
d = ImageDraw.Draw(img)
d.ellipse([P(ox - 8), P(oy - 8), P(ox + 8), P(oy + 8)], fill=(0, 220, 255, 255))
d.ellipse([P(ox - 4), P(oy - 5), P(ox), P(oy - 1)], fill=(220, 252, 255, 255))
for r, w, a in [(22, 4, 255), (36, 4, 190)]:
    d.arc([P(ox - r), P(oy - r), P(ox + r), P(oy + r)], 215, 325, fill=(0, 220, 255, a), width=P(w))

out = img.resize((256, 256), Image.LANCZOS)
if SQUARE:
    out.convert('RGB').save('icon-store-256.png')
else:
    out.save('icon-256.png')
    out.resize((100, 100), Image.LANCZOS).save('icon-100.png')
    out.resize((80, 80), Image.LANCZOS).save('icon-80.png')
