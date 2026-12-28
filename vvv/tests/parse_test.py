#!/usr/bin/env python3
"""A TVC-s 8TML parser összevetése a referencia megjelenítővel (c64-vvv/tools/tml).

A közös tesztkészlet (t8wn.com/tests/8tml/cases) minden oldalát a freeTVC-ben
futó tests/parse_test.cas dolgozza fel, a kész sorokat karakterenként, színnel,
inverzzel és a linkek helyével együtt hasonlítja a referencia soraihoz.

Használat: tests/parse_test.py [--preset NÉV] [--time] [NÉV.8tml ...]
Az űrlapokat a VVV még nem ismeri, ezért a referencia is ismeretlen blokként kapja.
"""
import argparse
import os
import pathlib
import random
import re
import subprocess
import sys
import tempfile

HOME = pathlib.Path.home()
HERE = pathlib.Path(__file__).resolve().parent
VVV = pathlib.Path(os.environ.get("C64_VVV", HOME / "c64-vvv"))
CASES = pathlib.Path(os.environ.get("CASES_8TML", HOME / "t8wn.com/tests/8tml/cases"))
FREETVC = os.environ.get("FREETVC", HOME / "freeTVC/build/gcc-release/src/freetvc-headless")
sys.path.insert(0, str(VVV / "tools"))
from tml import parser, render, style  # noqa: E402
from tml.machines import MACHINES  # noqa: E402

SPECIAL = {19: "-", 20: "*"}


class Renderer(render.Renderer):
    """A referencia, a cellákon a link sorszámával."""

    def cells(self, runs, role):
        out = super().cells(runs, role)
        owners = []
        for r in runs:
            owners += [r.link] * (1 if r.text == parser.BREAK else len(r.text))
        for cell, link in zip(out, owners):
            cell.link = link
        return out


def quiet(*_):
    pass


def sheets(path):
    """Az oldal stíluslapjai byte-ként: site, page."""
    out = []
    for kind in ("site", "page"):
        p = path.with_name(f"{path.name[:-5]}.{kind}.8ss")
        out.append(p.read_bytes() if p.exists() else b"")
    return out


def cut_lines(data):
    """A specifikáció szerint a kliens a 255 karakternél hosszabb sort levághatja; a VVV ezt teszi."""
    lines = data.replace(b"\r\n", b"\n").replace(b"\r", b"\n").split(b"\n")
    return b"\n".join(x[:255] for x in lines)


def reference(data, site, page):
    doc = parser.parse(cut_lines(data))
    sources = [[(k, v) for _, k, v in style.parse_8ss(s.decode("utf-8", "replace"), quiet)] for s in (site, page)]
    sources.append([(k, v) for _, k, v in doc.header_entries])
    r = Renderer(doc, style.resolve(sources, "tvc"), MACHINES["tvc"])
    rows, spans = [], {}
    for y, row in enumerate(r.render()):
        cells = []
        for x, c in enumerate(row[:40]):
            ch = " " if c.ch == parser.NBSP else c.ch
            color = style.COLORS.index(c.color or "lightgrey")
            cells.append((ch, c.rev, None if ch == " " and not c.rev else color))
        while cells and cells[-1][:2] == (" ", False):
            cells.pop()
        for x, c in enumerate(row[:len(cells)]):
            if getattr(c, "link", None) is not None:
                first, _ = spans.get(c.link, ((y, x), None))
                spans[c.link] = (first, (y, x))
        rows.append(cells)
    links = [(lk.url[:250], spans.get(i)) for i, lk in enumerate(doc.links)]
    return doc, rows, links


class Memory:
    def __init__(self, blob, base=0):
        self.blob, self.base = blob, base

    def byte(self, a):
        return self.blob[a - self.base]

    def word(self, a):
        return self.byte(a) | self.byte(a + 1) << 8


def decode(low, high, sym):
    """A TVC memóriájából a sorok és a linkek."""
    end = low.word(sym["Pool_RecEnd"])
    rows, a = [], 0x8000
    while a < end:
        start = a
        n = high.byte(a)
        if n == 0xFF:
            a += high.byte(a + 1) + 3
        else:
            codes = [high.byte(a + 1 + i) for i in range(n)]
            k = high.byte(a + 1 + n)
            runs = [(high.byte(a + 2 + n + 2 * i), high.byte(a + 3 + n + 2 * i)) for i in range(k)]
            cells = []
            for x, code in enumerate(codes):
                color = next((c for col, c in reversed(runs) if col <= x), None)
                ch = code & 0x7F
                ch = SPECIAL.get(ch, chr(ch))
                rev = code > 0x7F
                cells.append((ch, rev, None if ch == " " and not rev else color))
            if runs and runs[0][0] != 0:
                raise ValueError(f"{len(rows)}. sor: az első színszakasz nem a 0. oszlopon kezdődik")
            rows.append(cells)
            a += n + 2 * k + 3
        if high.byte(a - 1) != a - start:
            raise ValueError(f"hibás bejegyzésméret: {start:04X}")
    links = []
    for i in range(low.byte(sym["Focus_Count"])):
        p = low.word(sym["Focus_Url"] + 2 * i)
        url = ""
        while high.byte(p):
            url += chr(high.byte(p))
            p += 1
        first = low.word(sym["Focus_FirstRow"] + 2 * i)
        span = None if first == 0xFFFF else ((first, low.byte(sym["Focus_FirstCol"] + i)),
                                            (first + low.byte(sym["Focus_Rows"] + i), low.byte(sym["Focus_LastCol"] + i)))
        links.append((url, span))
    return rows, links


def run(cases, preset, tmp):
    sym = {m[2]: int(m[1], 16) for m in re.finditer(r"al\s+\$([0-9a-fA-F]+)\s+\.(\S+)", (HERE / "parse_test.sym").read_text())}
    lines = [f"break {sym['pt_next']:04x}", f'autostart "{HERE / "parse_test.cas"}"', f"break {sym['pt_done']:04x}"]
    for i, (_, data, site, page) in enumerate(cases):
        for name, blob, addr in (("raw", data, 0x8000), ("site", site, 0x6800), ("page", page, 0x7400)):
            if blob:
                (tmp / f"{i}.{name}").write_bytes(blob)
                lines.append(f'bload "{tmp / f"{i}.{name}"}" {addr:04x}')
        for var, blob in (("rawLen", data), ("siteLen", site), ("pageLen", page)):
            lines.append(f"> {sym[var]:04x} ${len(blob) & 255:02x} ${len(blob) >> 8:02x}")
        lines += ["sw reset", "x", "sw", f'bsave "{tmp / f"{i}.low"}" 0000 7fff', f'bsave "{tmp / f"{i}.high"}" 8000 0bfff', "x"]
    lines.append("quit")
    (tmp / "run.mon").write_text("\n".join(lines) + "\n")
    out = subprocess.run([FREETVC, "--preset", preset, "--frames", "6000", "--moncommands", tmp / "run.mon"],
                         capture_output=True, text=True, timeout=55)
    log = out.stdout + out.stderr
    times = [int(t) for t in re.findall(r"#(\d+) T \(", log)]
    return sym, times, log


PIECES = """*|**|<b>|<i>|<rev>|</>|</b>|<br>|<red>|<yellow>|</red>|<center>|</center>|<nope>|&lt;|&nbsp;|&#65;|&#7;|&bad;|&|<|>|[|]|(|)|
[a link](x.8tml)|[](empty.8tml)|[two words](/a/b.8tml)|[**b** l](  s.8tml )|[no](|\\|\\*|\\\\| |  |   |    |word|Words|a|I|longerword|
veryveryveryveryverylongwordthatneverendsatallreally|1234|x*y|.|,|!|#|-|+|`|:::|é|\t""".replace("\n", "").split("|")
STARTS = ["", "", "", "", "# ", "## ", "#### ", "#", "* ", "- ", "  ", "   ", " ", "1. ", "7. ", "99. ", "009. ", "> ", ">", "  * ", "<center>", "<CENTER>  "]
LINES = ["", "", "", "---", " ---", "```", ":::", ":::art x", "- ", "*", "# ", "text\\", "end<br>", "1984. x", ">"]


def fuzz(seed, count):
    """Véletlen oldalak a nyelv darabjaiból."""
    rnd = random.Random(seed)
    colors = style.COLORS + ["reverse", "upper", "center", "junk"]
    keys = sorted(style.STYLE_KEYS) + ["tvc.text", "tvc.h1", "c64.text", "nokey"]
    sheet = lambda: "\n".join(f"{rnd.choice(keys)}: {' '.join(rnd.sample(colors, rnd.randint(1, 2)))}" for _ in range(rnd.randint(0, 6))).encode()
    out = []
    for i in range(count):
        head = ["---", "8tml: 1", rnd.choice(["case: mixed", "case: upper", "title: x"])] + sheet().decode().split("\n") + ["---"]
        body = []
        for _ in range(rnd.randint(1, 30)):
            if rnd.random() < 0.3:
                body.append(rnd.choice(LINES))
            else:
                glue = rnd.choice(["", " ", " "])
                body.append(rnd.choice(STARTS) + glue.join(rnd.choice(PIECES) for _ in range(rnd.randint(1, 14))))
        out.append((f"fuzz-{seed}-{i}", "\n".join(head + body).encode("utf-8"), sheet(), sheet()))
    return out


def big():
    """Oldalak, amelyek nem férnek el a poolban: az eleje jó kell legyen, a vége lemarad."""
    head = b"---\n8tml: 1\n---\n"
    link = b"* [l](a/b.8tml) x\n"
    return [("tele: rovid sorok", head + b"- a\n" * 3900, b"", b""), ("tele: bekezdesek", head + b"a\n\n" * 5200, b"", b""),
            ("tele: linkek", head + link * 900, b"", b""), ("tele: sima szoveg", b"ab\n" * 5400, b"", b""),
            ("egy 14 KB-os bekezdes", head + b"one *two* three four [five](x.8tml) six seven\n" * 310, b"", b""),
            ("14 KB, bekezdesek", head + (b"Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do\neiusmod tempor "
                                          b"incididunt ut labore et **dolore** magna aliqua.\n\n") * 100, b"", b"")]


def text(cells):
    return "".join(ch for ch, _, _ in cells)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--preset", default="64k-1.2")
    ap.add_argument("--time", action="store_true")
    ap.add_argument("--fuzz", nargs=2, type=int, metavar=("MAG", "DB"), help="véletlen oldalak")
    ap.add_argument("--big", action="store_true", help="a memóriánál nagyobb oldalak")
    ap.add_argument("--keep", type=pathlib.Path, help="ide menti a hibás oldalakat")
    ap.add_argument("files", nargs="*", type=pathlib.Path)
    args = ap.parse_args()
    cases = []
    if args.fuzz:
        cases = fuzz(*args.fuzz)
    if args.big:
        cases = big()
    for path in [] if args.fuzz or args.big else args.files or sorted(CASES.glob("*.8tml")):
        data = re.sub(rb"(?mi)^(:::\s*)form\b", rb"\1xorm", path.read_bytes())
        cases.append((path.name, data, *sheets(path)))
    bad = good = 0
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        sym, times, log = run(cases, args.preset, tmp)
        for i, (name, data, site, page) in enumerate(cases):
            if not (tmp / f"{i}.high").exists():
                print(f"{name}: a program nem jutott el idáig")
                print(log[-700:])
                bad += 1
                break
            low, high = Memory((tmp / f"{i}.low").read_bytes()), Memory((tmp / f"{i}.high").read_bytes(), 0x8000)
            doc, want, want_links = reference(data, site, page)
            problems = []
            try:
                got, got_links = decode(low, high, sym)
                if low.byte(sym["Pool_Full"]):
                    print(f"{name}: tele, {len(got)} / {len(want)} sor fért el, {low.word(sym['Pool_RecEnd']) - 0x8000} byte")
                    want = want[:len(got)]
                    got_links = [x for x in got_links if x[1] and x[1][1][0] < len(got) - 1]
                    want_links = want_links[:len(got_links)]
                for y in range(max(len(want), len(got))):
                    w = want[y] if y < len(want) else None
                    g = got[y] if y < len(got) else None
                    if w != g:
                        problems.append(f"{y}. sor\n    kell:   {text(w) if w is not None else None!r}\n    kapott: {text(g) if g is not None else None!r}")
                        if w and g and text(w) == text(g):
                            problems[-1] += "\n    eltérés: " + str([(x, a[1:], b[1:]) for x, (a, b) in enumerate(zip(w, g)) if a != b][:5])
                if got_links != want_links:
                    problems.append(f"linkek\n    kell:   {want_links}\n    kapott: {got_links}")
                if low.byte(sym["Parse_Is8tml"]) != int(doc.is_8tml):
                    problems.append("Is8tml")
                if low.word(sym["Pool_RowCount"]) != len(got):
                    problems.append("RowCount")
            except (ValueError, IndexError) as e:
                problems.append(f"hibás pool: {e}")
            if problems:
                bad += 1
                if args.keep:
                    (args.keep / f"{name}.8tml").write_bytes(data)
                    (args.keep / f"{name}.site.8ss").write_bytes(site)
                    (args.keep / f"{name}.page.8ss").write_bytes(page)
                print(f"{name}: {len(problems)} eltérés")
                for p in problems[:4]:
                    print("  " + p)
            else:
                good += 1
            if args.time and i < len(times):
                print(f"{name}: {len(data)} byte, {len(want)} sor, {times[i] / 3125:.0f} ms")
        total = sum(len(c[1]) for c in cases[:len(times)])
        print(f"{args.preset}: {good} / {len(cases)} oldal egyezik; {total} byte, {sum(times) / 3125000:.2f} s, "
              f"{total / (sum(times) / 3125000) / 1024:.1f} KB/s" if times else log[-500:])
    return good != len(cases)


if __name__ == "__main__":
    sys.exit(main())
