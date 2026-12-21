#!/usr/bin/env python3
"""Draws every NeighborDoor app icon from one master picture of the wordmark.

Run after the logo changes: python3 mobile/tool/make_icons.py  (needs Pillow).
The pictures it writes are committed; the build only copies them (patch_android.py).

Master: tool/brand/wordmark.png, the black two-line "Neighbor / Door" on a clear background.
Brand colour: MINT, also in tool/android_res/values/*.xml and lib/ui/brand.dart.
"""
import os

from PIL import Image, ImageDraw

MINT = (0x2A, 0xFA, 0xC0, 255)
INK = (0, 0, 0, 255)
WHITE = (255, 255, 255, 255)

ROOT = os.path.dirname(os.path.abspath(__file__))
RES = os.path.join(ROOT, "android_res")
WEB = os.path.join(ROOT, "..", "..", "web")
DENSITIES = {"mdpi": 1, "hdpi": 1.5, "xhdpi": 2, "xxhdpi": 3, "xxxhdpi": 4}
SCALE = 4  # shapes are drawn 4x larger and reduced, which gives smooth edges

# Width of the wordmark as a share of the picture's width.
# Adaptive icons are 108 dp and a launcher may show only the middle 66 dp circle,
# so the wordmark (642 x 375) must fit inside that circle: 58 dp wide.
ADAPTIVE = 58 / 108
SQUARE = 0.76
ROUND = 0.72


def wordmark(width, colour):
    mask = Image.open(os.path.join(ROOT, "brand", "wordmark.png")).getchannel("A")
    mask = mask.resize((width, round(mask.height * width / mask.width)), Image.LANCZOS)
    out = Image.new("RGBA", mask.size, colour[:3] + (0,))
    out.putalpha(mask)
    return out


def place(canvas, share, colour=INK):
    mark = wordmark(round(canvas.width * share), colour)
    at = ((canvas.width - mark.width) // 2, (canvas.height - mark.height) // 2)
    canvas.alpha_composite(mark, at)
    return canvas


def shape(size, draw_shape):
    big = Image.new("RGBA", (size * SCALE, size * SCALE), (0, 0, 0, 0))
    draw_shape(ImageDraw.Draw(big), size * SCALE)
    return big.resize((size, size), Image.LANCZOS)


def rounded(size, inset=0.04, radius=0.22):
    def draw(d, n):
        d.rounded_rectangle([n * inset, n * inset, n * (1 - inset) - 1, n * (1 - inset) - 1], n * radius, fill=MINT)
    return shape(size, draw)


def circle(size, inset=0.02):
    def draw(d, n):
        d.ellipse([n * inset, n * inset, n * (1 - inset) - 1, n * (1 - inset) - 1], fill=MINT)
    return shape(size, draw)


def save(image, *path):
    image.save(os.path.join(*path), optimize=True)


def main():
    for name, k in DENSITIES.items():
        folder = os.path.join(RES, "mipmap-" + name)
        os.makedirs(folder, exist_ok=True)
        legacy, adaptive = round(48 * k), round(108 * k)
        clear = lambda: Image.new("RGBA", (adaptive, adaptive), (0, 0, 0, 0))
        save(place(clear(), ADAPTIVE), folder, "ic_launcher_foreground.png")
        save(place(clear(), ADAPTIVE, WHITE), folder, "ic_launcher_monochrome.png")
        save(place(rounded(legacy), SQUARE * 0.92), folder, "ic_launcher.png")
        save(place(circle(legacy), ROUND * 0.96), folder, "ic_launcher_round.png")
    # website: notification picture and the picture of shared links
    save(place(rounded(192, inset=0, radius=0.2), SQUARE), WEB, "icon-192.png")


if __name__ == "__main__":
    main()
