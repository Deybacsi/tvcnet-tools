#!/usr/bin/env python3
"""A VVV 6x10-es betűkészletének előállítása: unit/font6.tru.

Forrás: az X11 "misc-fixed" 6x10-es betűkészlete, Latin-2 változat (a fájl saját
szerzői jogi sora: "Public domain terminal emulator font. Share and enjoy.").

Egy karakter 10 byte, soronként egy; a 6 képpont a byte alsó 6 bitjében van
(b5 a bal szélső). A 128 karakter kiosztása:
  1-18    Á É Í Ó Ö Ő Ú Ü Ű á é í ó ö ő ú ü ű (a TVC sorrendje: 80h-88h, 90h-98h)
  19, 20  elválasztó vonal, felsoroláspont
  32-126  ASCII
"""
import gzip
import pathlib
import struct

SRC = "/usr/share/fonts/X11/misc/6x10-ISO8859-2.pcf.gz"
OUT = pathlib.Path(__file__).resolve().parent.parent / "unit" / "font6.tru"
ACCENTS = "ÁÉÍÓÖŐÚÜŰáéíóöőúüű"
HEIGHT = 10


def read_pcf(path):
    data = gzip.open(path).read()
    tables = {}
    for i in range(struct.unpack("<I", data[4:8])[0]):
        kind, _, _, offset = struct.unpack("<IIII", data[8 + i * 16:24 + i * 16])
        tables[kind] = offset
    at = tables[8]                      # a képek
    fmt = struct.unpack("<I", data[at:at + 4])[0]
    end = ">" if fmt & 4 else "<"
    count = struct.unpack(end + "I", data[at + 4:at + 8])[0]
    offsets = struct.unpack(f"{end}{count}I", data[at + 8:at + 8 + 4 * count])
    base = at + 8 + 4 * count + 16
    pad = 1 << (fmt & 3)
    at = tables[32]                     # karakterkód -> kép sorszáma
    enc = ">" if struct.unpack("<I", data[at:at + 4])[0] & 4 else "<"
    first, *_ = struct.unpack(enc + "5h", data[at + 4:at + 14])

    def glyph(code):
        n = struct.unpack(enc + "H", data[at + 14 + 2 * (code - first):at + 16 + 2 * (code - first)])[0]
        rows = []
        for y in range(HEIGHT):
            p = base + offsets[n] + y * pad
            cell = data[p:p + pad]
            if bool(fmt & 4) != bool(fmt & 8):      # byte- és bitsorrend eltér
                cell = cell[::-1]
            byte = cell[0]
            if not fmt & 8:
                byte = int(f"{byte:08b}"[::-1], 2)
            rows.append(byte >> 2)
        return rows

    return glyph


def main():
    glyph = read_pcf(SRC)
    font = [[0] * HEIGHT for _ in range(128)]
    for i, ch in enumerate(ACCENTS):
        font[i + 1] = glyph(ch.encode("iso8859-2")[0])
    font[19] = [0, 0, 0, 0, 0, 63, 0, 0, 0, 0]
    font[20] = [0, 0, 0, 12, 30, 30, 12, 0, 0, 0]
    for code in range(32, 127):
        font[code] = glyph(code)
    font[96] = glyph(96)
    lines = ["\t\t" + ", ".join(f"${b:02X}" for b in g) for g in font]
    OUT.write_text(
        "// Generált fájl: tools/gen_font.py. A betűk forrása és a kiosztás leírása ott van.\n"
        "Unit Font6;\n\nvar\n\tglyphs : array[1280] of byte = (\n" + ",\n".join(lines) + ");\n\nend.\n",
        encoding="utf-8")
    print(OUT)


if __name__ == "__main__":
    main()
