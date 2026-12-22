# Launcher icon: a round badge split by a centre line tilted 22.5 degrees from
# vertical (DIV), the copper dome droid on the left and a satellite dish sending
# green signal arcs on the right. The droid's eye (a round lens in a square
# housing) sits on the centre line and is cut by it, as if the dish overlapped
# the dome.
#   python3 draw.py            icon-256/100/80.png (rounded tile) in this folder
#   python3 draw.py --square   icon-store-256.png (store icon: square, opaque)
# An optional directory argument changes where the files are written.
from PIL import Image, ImageChops, ImageDraw, ImageFilter
import math, os, sys
SQUARE = "--square" in sys.argv
OUT = next((a for a in sys.argv[1:] if not a.startswith("--")), ".")
S = 4
N = 256 * S
def P(v): return int(round(v * S))
def layer(): return Image.new('RGBA', (N, N), (0, 0, 0, 0))
def comp(base, top, mask=None):
    if mask is not None:
        top = Image.composite(top, layer(), mask)
    return Image.alpha_composite(base, top)

C, CR = 128, 106            # badge centre and radius
DIV = 112.5                 # centre line angle, degrees counterclockwise from horizontal
DX, DY = math.cos(math.radians(DIV)), -math.sin(math.radians(DIV))  # its direction on screen (y down)
img = layer()
d = ImageDraw.Draw(img)
if SQUARE:
    d.rectangle([0, 0, N - 1, N - 1], fill=(10, 18, 32, 255))
else:
    d.rounded_rectangle([0, 0, N - 1, N - 1], radius=P(44), fill=(10, 18, 32, 255))

# masks: the badge circle, and its two halves either side of the centre line
circ = Image.new('L', (N, N), 0)
ImageDraw.Draw(circ).ellipse([P(C - CR), P(C - CR), P(C + CR), P(C + CR)], fill=255)
def half(side):  # side -1: left of the line, +1: right of it
    L = 400
    nx, ny = -DY * side, DX * side  # normal pointing into that half
    a = (C + L * DX, C + L * DY)
    b = (C - L * DX, C - L * DY)
    m = Image.new('L', (N, N), 0)
    ImageDraw.Draw(m).polygon([(P(x), P(y)) for x, y in
                               (a, b, (b[0] + L * nx, b[1] + L * ny), (a[0] + L * nx, a[1] + L * ny))], fill=255)
    return m
left, right = half(-1), half(1)
lmask = ImageChops.multiply(circ, left)
rmask = ImageChops.multiply(circ, right)

# badge halves: warm navy behind the droid, deep teal behind the dish
bg = layer(); ImageDraw.Draw(bg).rectangle([0, 0, N, N], fill=(22, 30, 50, 255))
img = comp(img, bg, lmask)
bg = layer(); ImageDraw.Draw(bg).rectangle([0, 0, N, N], fill=(6, 40, 50, 255))
img = comp(img, bg, rmask)

# ------------------------------------------------ left: half the dome droid
cx, base_y, R = C, 172, 80
bot = layer()
b = ImageDraw.Draw(bot)
b.pieslice([P(cx - R), P(base_y - R), P(cx + R), P(base_y + R)], 180, 360, fill=(176, 98, 40, 255))
dmask = Image.new('L', (N, N), 0)
ImageDraw.Draw(dmask).pieslice([P(cx - R), P(base_y - R), P(cx + R), P(base_y + R)], 180, 360, fill=255)
hl = layer()
h = ImageDraw.Draw(hl)
h.ellipse([P(cx - R + 10), P(base_y - R + 8), P(cx + 10), P(base_y - 6)], fill=(222, 140, 66, 255))
h.ellipse([P(cx - R + 22), P(base_y - R + 16), P(cx - 14), P(base_y - 32)], fill=(240, 172, 98, 255))
bot = comp(bot, hl, dmask)
b = ImageDraw.Draw(bot)
b.arc([P(cx - 60), P(base_y - 60), P(cx + 60), P(base_y + 60)], 200, 340, fill=(110, 56, 20, 255), width=P(3))
# eye: a round cyan lens in a square housing, centred on the dome. It is part of
# the droid half, so the centre line cuts it as if the dish overlapped the dome.
ex, ey, EH, ER = cx, base_y - 44, 19, 12   # centre, housing half-size, lens radius
g = layer()
ImageDraw.Draw(g).ellipse([P(ex - ER - 6), P(ey - ER - 6), P(ex + ER + 6), P(ey + ER + 6)], fill=(0, 220, 255, 200))
bot = Image.alpha_composite(bot, g.filter(ImageFilter.GaussianBlur(P(8))))
b = ImageDraw.Draw(bot)
b.rounded_rectangle([P(ex - EH), P(ey - EH), P(ex + EH), P(ey + EH)], radius=P(6), fill=(8, 22, 34, 255), outline=(110, 56, 20, 255), width=P(2))
b.ellipse([P(ex - ER - 2), P(ey - ER - 2), P(ex + ER + 2), P(ey + ER + 2)], fill=(0, 90, 120, 255))   # lens rim
b.ellipse([P(ex - ER), P(ey - ER), P(ex + ER), P(ey + ER)], fill=(0, 230, 255, 255))
b.ellipse([P(ex - 5), P(ey - 5), P(ex + 5), P(ey + 5)], fill=(0, 150, 200, 255))                     # pupil
b.ellipse([P(ex - 8), P(ey - 9), P(ex - 2), P(ey - 3)], fill=(220, 252, 255, 255))                   # highlight
for rx in (cx - 58, cx - 26):
    ry = base_y - 16
    b.ellipse([P(rx - 4), P(ry - 4), P(rx + 4), P(ry + 4)], fill=(70, 34, 12, 255))
    b.ellipse([P(rx - 3), P(ry - 3), P(rx + 1), P(ry + 1)], fill=(236, 170, 100, 255))
# base band with amber trim
b.rounded_rectangle([P(cx - R - 8), P(base_y), P(cx + R + 8), P(base_y + 18)], radius=P(7), fill=(34, 42, 58, 255))
b.rectangle([P(cx - R - 4), P(base_y + 3), P(cx + R + 4), P(base_y + 6)], fill=(255, 176, 0, 255))
img = comp(img, bot, lmask)

# ------------------------------------------------ right: satellite dish
# Drawn upright around a pivot, then tilted so it points up and to the right.
px, py, TILT = 164, 148, 32
Z = 1.25  # dish scale
def Q(x, y): return (P(px + x * Z), P(py + y * Z))
dish = layer()
k = ImageDraw.Draw(dish)
k.chord([*Q(-40, -34), *Q(40, 2)], 0, 180, fill=(196, 204, 218, 255))   # bowl
k.chord([*Q(-40, -34), *Q(40, 2)], 0, 90, fill=(150, 160, 176, 255))    # shaded side
k.ellipse([*Q(-40, -20), *Q(40, -12)], fill=(120, 130, 148, 255))       # rim opening
k.line([*Q(-30, -15), *Q(0, -46)], fill=(150, 158, 172, 255), width=P(3))  # feed struts
k.line([*Q(30, -15), *Q(0, -46)], fill=(150, 158, 172, 255), width=P(3))
k.ellipse([*Q(-6, -52), *Q(6, -40)], fill=(255, 176, 0, 255))           # feed horn
dish = dish.rotate(-TILT, resample=Image.BICUBIC, center=(P(px), P(py)))
# signal arcs from the feed, along the dish's axis
fx = px + 46 * Z * math.sin(math.radians(TILT))
fy = py - 46 * Z * math.cos(math.radians(TILT))
waves = layer()
wd = ImageDraw.Draw(waves)
mid = -90 + TILT
for r, a in [(12, 255), (22, 220), (32, 170)]:
    wd.arc([P(fx - r), P(fy - r), P(fx + r), P(fy + r)], mid - 32, mid + 32, fill=(60, 235, 110, a), width=P(5))
wglow = waves.filter(ImageFilter.GaussianBlur(P(5)))
# pedestal (not tilted)
ped = layer()
q = ImageDraw.Draw(ped)
q.rectangle([P(px - 4), P(py - 6), P(px + 4), P(base_y + 2)], fill=(110, 120, 138, 255))
q.polygon([(P(px - 22), P(base_y + 18)), (P(px + 22), P(base_y + 18)), (P(px + 10), P(base_y)), (P(px - 10), P(base_y))], fill=(34, 42, 58, 255))
q.rectangle([P(px - 20), P(base_y + 3), P(px + 20), P(base_y + 6)], fill=(255, 176, 0, 255))
right_art = Image.alpha_composite(Image.alpha_composite(ped, dish), wglow)
right_art = Image.alpha_composite(right_art, waves)
img = comp(img, right_art, rmask)

# ------------------------------------------------ divider and rim
d = ImageDraw.Draw(img)
d.line([P(C + (CR - 6) * DX), P(C + (CR - 6) * DY), P(C - (CR - 6) * DX), P(C - (CR - 6) * DY)], fill=(255, 176, 0, 255), width=P(3))
d.ellipse([P(C - CR), P(C - CR), P(C + CR), P(C + CR)], outline=(0, 170, 210, 255), width=P(5))

out = img.resize((256, 256), Image.LANCZOS)
os.makedirs(OUT, exist_ok=True)
if SQUARE:
    out.convert('RGB').save(os.path.join(OUT, 'icon-store-256.png'))
else:
    out.save(os.path.join(OUT, 'icon-256.png'))
    out.resize((100, 100), Image.LANCZOS).save(os.path.join(OUT, 'icon-100.png'))
    out.resize((80, 80), Image.LANCZOS).save(os.path.join(OUT, 'icon-80.png'))
