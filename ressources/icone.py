# Dessine icone.ico (même dessin que internal/panneau/page/icone.svg). Usage : python3 icone.py icone.ico
import sys
from PIL import Image, ImageDraw
def dessin(n):
    k = 8; s = n * k / 64; im = Image.new("RGBA", (n * k, n * k)); d = ImageDraw.Draw(im); q = lambda *a: [v * s for v in a]
    d.rounded_rectangle(q(0, 0, 64, 64), 14 * s, fill="#17443a")
    d.ellipse(q(15, 12, 49, 46), fill="#f0c567"); d.rectangle(q(15, 29, 49, 53), fill="#f0c567")
    d.pieslice(q(18, 17, 46, 45), 180, 360, fill="#2d7a66"); d.rectangle(q(18, 31, 46, 53), fill="#2d7a66")
    d.rectangle(q(31, 12, 33, 53), fill="#f0c567")
    return im.resize((n, n), Image.LANCZOS)
t = [16, 20, 24, 32, 40, 48, 64, 128, 256]
im = [dessin(n) for n in t]
im[-1].save(sys.argv[1], sizes=[(n, n) for n in t], append_images=im[:-1])
