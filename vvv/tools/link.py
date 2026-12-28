#!/usr/bin/env python3
"""Szerkesztő: a TRSE által kiadott assembly egy részét az U3-ba (C000h) teszi.

A TRSE a TVC-re egyetlen összefüggő programot fordít a 19EFh-tól, ahol a képernyő
és az oldal memóriája (8000h) előtt csak 25 KB hely van. Ez a szkript a megadott
egységek változóit és eljárásait a program végére rakja, C000h-ra fordítva (DISP),
és egy kis rutint tesz a program elejére, ami indításkor az U3-ba másolja őket.
Így a program egyetlen CAS fájl marad, amit a ROM LOAD-ja (NanoSD-ről is) betölt.

A futás alatt a 3. lapon a ROM helyett az U3 van. A megszakítás és az RST 30h
magának belapozza a ROM-ot, és a 0003h alapján visszaállít, de az RST 30h
funkciókódját már a ROM olvassa ki a hívó mögül: RST 30h az U3-ban nem állhat.

Ellenőrzés: áthelyezés nélkül a sjasmplus kimenete byte-ra a TRSE-é kell legyen.

Használat: link.py PROGRAM(.asm nélkül) EGYSÉG,EGYSÉG,...
"""
import os
import pathlib
import re
import subprocess
import sys

SJASMPLUS = os.environ.get("SJASMPLUS", pathlib.Path.home() / "freeTVC/.tools/sjasmplus-1.24.0-build/sjasmplus")
ORG, HIGH, LOW_END = 0x19EF, 0xC000, 0x7D00     # 7D00h: a sorpufferek eleje
PROC = "; ***********  Defining procedure : "


def clean(lines):
    """Az OrgAsm nyelvtanából a sjasmplus-é: equ az első oszlopban, rövid db sorok."""
    out = []
    for s in lines:
        if re.match(r"\s*CPU\s", s) or re.match(r"\s*end\s*$", s):
            continue
        m = re.match(r"\s+(\w+)\s+equ\s+(.*)$", s, re.I)
        if m:
            s = f"{m[1]} equ {m[2]}"
        m = re.match(r'^(\w+:)?\s*db\s+"([^"]{100,})"(.*)$', s)
        if m:
            if m[1]:
                out.append(m[1])
            out += [f'\tdb "{m[2][k:k + 100]}"' for k in range(0, len(m[2]), 100)]
            if m[3].strip(" ,"):
                out.append("\tdb " + m[3].strip(" ,"))
            continue
        out.append(s)
    return out


def assemble(text, stem):
    src = stem.with_suffix(".link.asm")
    src.write_text(text)
    raw, sym = stem.with_suffix(".link.bin"), stem.with_suffix(".link.sym")
    r = subprocess.run([SJASMPLUS, "--nologo", f"--raw={raw}", f"--sym={sym}", src], capture_output=True, text=True)
    if r.returncode:
        raise SystemExit("link.py: " + "\n".join((r.stdout + r.stderr).splitlines()[:12]))
    data, table = raw.read_bytes(), sym.read_text()
    for p in (src, raw, sym):
        p.unlink()
    return data, {m[1]: int(m[2], 16) for m in re.finditer(r"^(\S+): EQU 0x([0-9A-F]+)", table, re.M)}


def split(lines, units):
    """(alsó, felső) sorok: a felsőbe a megadott egységek változói és eljárásai kerülnek."""
    wanted = lambda name: name.split("_")[0].lower() in units
    first = next(i for i, s in enumerate(lines) if PROC in s)
    main = lines.index("block1:")
    low, high = [], []
    target = low
    for s in lines[:first]:
        m = re.match(r"(\w+):", s)
        if m:
            target = high if wanted(m[1]) else low
        elif not re.match(r"\s*(db|dw|ds)\b", s, re.I):
            target = low            # equ, megjegyzés: maradhat alul
        target.append(s)
    chunk, name = [], None
    for s in lines[first:main] + [PROC]:
        if PROC in s:
            if chunk:
                (high if wanted(name) else low).extend(chunk)
            chunk, name = [], s.split(PROC)[1].strip()
        chunk.append(s)
    return low + lines[main:], high


def main():
    stem = pathlib.Path(sys.argv[1])
    units = set(sys.argv[2].lower().split(","))
    lines = clean(stem.with_suffix(".asm").read_text(errors="replace").split("\n"))
    plain, _ = assemble("\n".join(lines), stem)
    if plain != stem.with_suffix(".bin").read_bytes():
        raise SystemExit("link.py: a sjasmplus mást fordít, mint a TRSE")
    low, high = split(lines, units)
    if any(re.match(r"\s*rst\s", s, re.I) for s in high):
        raise SystemExit("link.py: RST 30h az U3-ba kerülne")
    jump = next(i for i, s in enumerate(low) if s.strip() == "jp block1")
    low[jump] = "\tjp u3_start"
    text = "\n".join(low + [
        "u3_start:", "\tld a,$B0", "\tld ($0003),a", "\tout ($02),a",
        "\tld hl,u3_load", "\tld de,$C000", "\tld bc,u3_end-$C000", "\tldir", "\tjp block1",
        "u3_low_end:", "u3_load:", "\tDISP $C000"] + high + ["u3_end:", "\tENT", ""])
    data, sym = assemble(text, stem)
    low_end, high_end = sym["u3_low_end"], sym["u3_end"]
    if low_end > LOW_END or high_end > 0xFFF0:
        raise SystemExit(f"link.py: nem fér el: alul {low_end:04X}h (határ {LOW_END:04X}h), felül {high_end:04X}h")
    size = 128 + 16 + len(data)
    head = bytearray(144)
    head[0] = 0x11
    head[2:5] = bytes([size // 128 & 255, size // 128 >> 8, size % 128])
    head[129:133] = bytes([1, len(data) & 255, len(data) >> 8, 0xFF])
    stem.with_suffix(".cas").write_bytes(bytes(head) + data)
    stem.with_suffix(".sym").write_text("".join(f"al  ${v:x} .{k}\n" for k, v in sorted(sym.items(), key=lambda x: x[1]) if v < 0x10000))
    print(f"{stem.name}: rendben ({size} byte); alul {low_end:04X}h-ig, {LOW_END - low_end} byte szabad; "
          f"felül {high_end:04X}h-ig, {0xFFF0 - high_end} byte szabad")


if __name__ == "__main__":
    main()
