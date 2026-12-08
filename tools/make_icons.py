#!/usr/bin/env python3
"""Draws the Tablet Monitor icon (a monitor with a tablet and a pointer) and writes it for every platform:
res/mipmap-*/ic_launcher.png (Android), helpers/icons/tablet-monitor.png + .ico + .icns.
Needs Pillow:  python3 tools/make_icons.py"""
import os
from PIL import Image, ImageDraw

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def draw(S=1024):
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    k = S / 1024
    bg = Image.new("RGBA", (S, S))
    d = ImageDraw.Draw(bg)
    for y in range(S):
        t = y / S
        d.line([(0, y), (S, y)], fill=(int(0x1E + (0x0B - 0x1E) * t), int(0x88 + (0x3D - 0x88) * t),
                                       int(0xE5 + (0x91 - 0xE5) * t), 255))
    mask = Image.new("L", (S, S), 0)
    ImageDraw.Draw(mask).rounded_rectangle([40 * k, 40 * k, S - 40 * k, S - 40 * k], 220 * k, fill=255)
    img.paste(bg, (0, 0), mask)
    d = ImageDraw.Draw(img)
    r = lambda *v: [x * k for x in v]
    dark = (20, 30, 48, 255)
    d.rounded_rectangle(r(150, 250, 640, 600), 36 * k, fill=dark)                 # monitor
    d.rounded_rectangle(r(180, 280, 610, 570), 18 * k, fill=(79, 195, 247, 255))
    d.rectangle(r(360, 600, 430, 680), fill=dark)
    d.rounded_rectangle(r(280, 670, 510, 710), 18 * k, fill=dark)
    d.rounded_rectangle(r(540, 380, 900, 800), 44 * k, fill=(255, 255, 255, 255))  # tablet
    d.rounded_rectangle(r(570, 420, 870, 740), 16 * k, fill=(255, 183, 77, 255))
    d.ellipse(r(705, 755, 735, 785), fill=(190, 200, 210, 255))
    cx, cy = 680, 520                                                              # pointer
    outer = [(0, 0), (0, 150), (38, 112), (66, 172), (92, 160), (64, 102), (112, 102)]
    inner = [(12, 28), (12, 120), (40, 92), (70, 154), (78, 150), (50, 88), (86, 88)]
    d.polygon([((cx + x) * k, (cy + y) * k) for x, y in outer], fill=dark)
    d.polygon([((cx + x) * k, (cy + y) * k) for x, y in inner], fill=(255, 255, 255, 255))
    return img


def main():
    img = draw()
    for name, px in [("mdpi", 48), ("hdpi", 72), ("xhdpi", 96), ("xxhdpi", 144), ("xxxhdpi", 192)]:
        p = os.path.join(ROOT, "res", "mipmap-" + name)
        os.makedirs(p, exist_ok=True)
        img.resize((px, px), Image.LANCZOS).save(os.path.join(p, "ic_launcher.png"))
    out = os.path.join(ROOT, "helpers", "icons")
    os.makedirs(out, exist_ok=True)
    img.resize((256, 256), Image.LANCZOS).save(os.path.join(out, "tablet-monitor.png"))
    img.resize((512, 512), Image.LANCZOS).save(os.path.join(out, "tablet-monitor-512.png"))
    img.save(os.path.join(out, "tablet-monitor.ico"), sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
    img.save(os.path.join(out, "AppIcon.icns"))
    print("icons written")


if __name__ == "__main__":
    main()
