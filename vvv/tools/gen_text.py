#!/usr/bin/env python3
"""A beépített oldalak: pages/*.8tml -> unit/pages.tru, a TVC karakterkódjaival."""
import pathlib

HERE = pathlib.Path(__file__).resolve().parent.parent
LETTERS = {c: 0x80 + i for i, c in enumerate("ÁÉÍÓÖŐÚÜŰ")} | {c: 0x90 + i for i, c in enumerate("áéíóöőúüű")}
NAMES = {"kezdolap1": "homeHead", "kezdolap2": "homeKeys", "hiba": "errorHead"}


def encode(text):
    out = []
    for c in text:
        code = LETTERS.get(c, ord(c))
        if code > 0xFF:
            raise SystemExit(f"nincs a TVC-n: {c!r}")
        out.append(code)
    return out + [0]


def bookmarks():
    """Az alap könyvjelzők: cím 0 név 0 ... 0"""
    out = []
    for line in (HERE / "pages" / "konyvjelzok.txt").read_text(encoding="utf-8").splitlines():
        url, name = line.split(" ", 1)
        out += encode(url) + encode(name)
    return out + [0]


def main():
    out = ["// Generált fájl: tools/gen_text.py, a pages/ mappából.", "Unit Pages;", "", "var"]
    texts = {name: encode((HERE / "pages" / f"{stem}.8tml").read_text(encoding="utf-8")) for stem, name in NAMES.items()}
    texts["bookmarks"] = bookmarks()
    for name, data in texts.items():
        body = ",\n".join("\t\t" + ", ".join(map(str, data[k:k + 24])) for k in range(0, len(data), 24))
        out.append(f"\t{name} : array[{len(data)}] of byte = (\n{body});")
    (HERE / "unit" / "pages.tru").write_text("\n".join(out) + "\n\nend.\n", encoding="utf-8")


if __name__ == "__main__":
    main()
