#!/usr/bin/env python3
"""A rajzoló próba oldalai: a 8TML referencia megjelenítő sorai a VVV sorformájában.

Kimenet: tests/testpages.tru. Egy sor, mint a C64-es VVV pool egységében:
  [n] [n karakter] [k] [k x (oszlop, szín)] [a sor hossza]
A karakter 7. bitje az inverz. A szín a 8TML színneve a C64 sorrendjében (0-15).
Az oldalt egy 0FFh byte zárja.
"""
import dataclasses
import pathlib
import sys

VVV = pathlib.Path.home() / "c64-vvv"
sys.path.insert(0, str(VVV / "tools"))
from tml import parser, style  # noqa: E402
from tml.machines import MACHINES  # noqa: E402
from tml.render import Renderer  # noqa: E402

SITE = VVV / "spec" / "examples"
OUT = pathlib.Path(__file__).resolve().parent.parent / "tests" / "testpages.tru"
SPECIAL = {"─": 19, "●": 20, "\u00a0": 32}


def quiet(*_):
    pass


def pack(row, text):
    cells = []
    for c in row[:40]:
        code = SPECIAL.get(c.ch, ord(c.ch) if len(c.ch) == 1 and 32 <= ord(c.ch) < 127 else 63)
        cells.append((code | (128 if c.rev else 0), style.COLORS.index(c.color or text)))
    while cells and cells[-1][0] == 32:
        cells.pop()
    runs, last = [], None
    for col, (code, color) in enumerate(cells):
        if code != 32 and color != last:        # a szóköznek nincs színe, nem kezd új szakaszt
            runs += [col if runs else 0, color]
            last = color
    out = [len(cells)] + [c for c, _ in cells] + [len(runs) // 2] + runs
    return out + [len(out) + 1]


def page(name):
    doc = parser.parse((SITE / name).read_bytes())
    sheets = [SITE / "site.8ss"] + ([SITE / doc.header["style"]] if "style" in doc.header else [])
    sources = [[(k, v) for _, k, v in style.parse_8ss(p.read_text(), quiet)] for p in sheets]
    sources.append([(k, v) for _, k, v in doc.header_entries])
    values = style.resolve(sources, "tvc")
    machine = dataclasses.replace(MACHINES["tvc"], bullet="●", rule="─")
    r = Renderer(doc, values, machine)
    rows = r.render()
    color = lambda key: next((style.COLORS.index(style.color_name(w)) for w in values[key].split() if style.color_name(w)), 15)
    packed = [b for row in rows for b in pack(row, style.COLORS[color("text")])]
    print(f"{name}: {len(rows)} sor, {len(packed)} byte")
    return len(rows), color("bg"), color("link"), color("border"), packed + [255]


def main():
    text = ["// Generált fájl: tools/gen_page.py. A sorok formája ott van leírva.", "Unit TestPages;", "", "var"]
    for i, name in enumerate(sys.argv[1:] or ["index.8tml", "styles.8tml"], 1):
        rows, bg, link, border, data = page(name)
        text.append(f"\tinfo{i} : array[4] of byte = ({rows}, {bg}, {link}, {border});")
        body = ",\n".join("\t\t" + ", ".join(map(str, data[k:k + 24])) for k in range(0, len(data), 24))
        text.append(f"\tpage{i} : array[{len(data)}] of byte = (\n{body});")
        text.append(f"\tconst SIZE{i} : integer = {len(data)};")
    OUT.write_text("\n".join(text) + "\n\nend.\n", encoding="utf-8")


if __name__ == "__main__":
    main()
