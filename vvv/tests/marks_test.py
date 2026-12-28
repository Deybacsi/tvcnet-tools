#!/usr/bin/env python3
"""A VVV linklistája, könyvjelzői és kezdőoldala a freeTVC-ben.

A TVCnet fájltárolója egy ideiglenes mappa (FREETVC_TVCNET_FLASH; a freeTVC
helyi kiegészítése kell hozzá). Használat: tests/marks_test.py [--preset NÉV]
"""
import argparse
import functools
import http.server
import os
import pathlib
import re
import subprocess
import sys
import tempfile
import threading

import parse_test as pt

HERE = pathlib.Path(__file__).resolve().parent
DOWN, UP, NEXT, OPEN, ESC, DEL = 0x18, 0x05, 0x04, 0x0D, 0x1B, 0x08
SYM = {m[2]: int(m[1], 16) for m in re.finditer(r"al\s+\$([0-9a-fA-F]+)\s+\.(\S+)", (HERE.parent / "vvv.sym").read_text())}


TVC = {c: chr(0x80 + i) for i, c in enumerate("ÁÉÍÓÖŐÚÜŰ")} | {c: chr(0x90 + i) for i, c in enumerate("áéíóöőúüű")}
SEEDS = [line.split(" ", 1) for line in (HERE.parent / "pages" / "konyvjelzok.txt").read_text(encoding="utf-8").splitlines()]
# az alap könyvjelzők, ahogy az első induláskor bekerülnek
DEFAULTS = "".join(f"B:{u} {''.join(TVC.get(c, c) for c in n)}\n" for u, n in SEEDS) + "V:1\n"


class Quiet(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *_):
        pass


class Step:
    def __init__(self, tmp, i):
        self.mem = pt.Memory((tmp / f"{i}.mem").read_bytes())
        self.vram = (tmp / f"{i}.vram").read_bytes()
        self.rows, self.links = pt.decode(self.mem, self.mem, SYM)
        self.url = self.string("Url_Base")
        self.text = "\n".join(pt.text(r) for r in self.rows)
        cfg = tmp / f"{i}.cfg"
        self.ram = self.string("Config_text")

    def string(self, name):
        b = self.mem.blob
        return b[SYM[name]:b.index(0, SYM[name])].decode("latin-1")


def run(preset, flash, tmp, steps):
    got = SYM["Console_GetKey"] + 2
    # "zzz": egy 40 ms-os leütés elveszhet, ha a vonal miatt épp tiltott a megszakítás; a kód úgyis felülíródik
    lines = [f"break {SYM['vv_wait']:04x}", f'autostart "{HERE.parent / "vvv.cas"}"']
    for i, keys in enumerate(steps):
        if keys:
            lines += ["delete", f"break {got:04x}"]
            for k in keys:
                lines += ['keybuf "zzz"', "x", f"r c=${k:02x}"]
            lines += ["delete", f"break {SYM['vv_wait']:04x}", "x"]
        lines += [f'bsave "{tmp / f"{i}.mem"}" 0000 0ffff', f'bsave "{tmp / f"{i}.vram"}" VID0:0 3bff']
    (tmp / "m").write_text("\n".join(lines + ["quit"]) + "\n")
    out = subprocess.run([pt.FREETVC, "--preset", preset, "--tvcnet", "ch13", "--tvcnet-loopback", "--frames", "20000",  "--moncommands", tmp / "m"],
                         capture_output=True, text=True, timeout=55, env={**os.environ, "FREETVC_TVCNET_FLASH": str(flash)})
    try:
        return [Step(tmp, i) for i in range(len(steps))]
    except FileNotFoundError as e:
        raise SystemExit(f"a program nem jutott el idáig: {e}\n{(out.stdout + out.stderr)[-700:]}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--preset", default="64k-1.2")
    preset = ap.parse_args().preset
    bad = 0

    def check(name, ok, detail=""):
        nonlocal bad
        bad += not ok
        print(f"{name}: {'rendben' if ok else 'HIBA ' + str(detail)}")

    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        www, flash = tmp / "www", tmp / "flash"
        www.mkdir()
        flash.mkdir()
        for p in (pt.VVV / "spec" / "examples").iterdir():
            (www / p.name).write_bytes(p.read_bytes())
        (www / "nev.8tml").write_text("---\n8tml: 1\ntitle: *A* [x](y) <b>B</b> &lt; C\\D\ncase: mixed\n---\nszoveg\n")
        (www / "sok.8tml").write_text("---\n8tml: 1\n---\n" + "".join(f"[l{i}](styles.8tml?{i})\n" for i in range(60)))
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Quiet, directory=str(www)))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        base = f"http://127.0.0.1:{server.server_port}"
        typed = lambda s: [ord("c")] + [ord(c) for c in s] + [OPEN]
        cfg = flash / "VVV.CFG"

        s = run(preset, flash, tmp, [
            typed(base + "/index.8tml"),            # 0
            [ord("l"), DOWN, DOWN, ESC],            # 1: a lista bezárva, ugyanaz a kép
            [ord("l"), DOWN, DOWN, OPEN],           # 2: a harmadik link
            [ord("k")],                             # 3: könyvjelző
            [ord("k")],                             # 4: már megvan
            typed(base + "/nev.8tml") + [ord("K")], # 5: különleges jelek a névben
            [ord("h")],                             # 6: kezdőlap
            [ord("k")],                             # 7: a kezdőlap nem jelölhető
            [NEXT] * 4 + [OPEN],                     # 8: az első könyvjelző megnyitva
            [ord("i"), ord("s"), ESC],              # 9: kezdőoldal
            [ord("h"), DEL],                        # 10: nincs kijelölve semmi
            [NEXT] * 4 + [DEL],                      # 11: az első könyvjelző törölve
            typed(base + "/sok.8tml"),              # 12
            [ord("l")] + [DOWN] * 45 + [UP] * 5 + [OPEN],  # 13: a 41. link, lapozva
            typed(base + "/nincs.8tml") + [ord("k")],      # 14: hibaoldal nem jelölhető
        ])
        styles, name = base + "/styles.8tml", "Pixel's plot - how I made it"
        check("lista bezarasa", s[1].vram == s[0].vram and s[1].url == s[0].url, "más a kép")
        check("link a listabol", s[2].url == styles, s[2].url)
        check("konyvjelzo", s[3].ram == DEFAULTS + f"B:{styles} {name}\n", s[3].ram)
        check("masodszor nem", s[4].ram == s[3].ram, s[4].ram)
        check("nev jelekkel", s[5].ram.endswith("*A* [x](y) <b>B</b> &lt; C\\D\n"), s[5].ram)
        check("kezdolapon", [u for u, _ in s[6].links][-2:] == [styles, base + "/nev.8tml"], s[6].links)
        check("a nev valtozatlan", "*A* (x)(y) <b>B</b> &lt; C\\D" in s[6].text, s[6].text)
        check("kezdolap nem jelolheto", s[7].ram == s[6].ram)
        check("konyvjelzo megnyitasa", s[8].url == styles, s[8].url)
        check("kezdooldal", s[9].ram.endswith(f"H:{styles}\n"), s[9].ram)
        check("adatlap utan ugyanaz", s[9].vram[:23 * 640] == s[8].vram[:23 * 640], "más a kép")
        check("kijeloles nelkul nem torol", s[10].ram == s[9].ram, s[10].ram)
        check("torles", s[11].ram == s[9].ram.replace(f"B:{styles} {name}\n", "") and s[11].url == "", s[11].ram)
        check("lapozas a listaban", s[13].url == styles + "?40", s[13].url)
        check("hibaoldal nem jelolheto", s[14].ram == s[13].ram, s[14].ram)
        check("a fajl", cfg.exists() and cfg.read_bytes().decode("latin-1") == s[14].ram, cfg.exists() and cfg.read_bytes())

        s = run(preset, flash, tmp, [[], [ord("i"), ord("a"), ESC], [ord("h")]])
        check("ujrainditas: kezdooldal", s[0].url == styles, s[0].url)
        check("ujrainditas: konyvjelzo", base + "/nev.8tml" in [u for u, _ in s[2].links], s[2].links)
        check("beepitett kezdolap", "H:" not in cfg.read_text("latin-1"), cfg.read_text("latin-1"))

        many = "V:1\n" + "".join(f"B:http://pelda.hu/oldal{i:02}.8tml {i}. oldal\n" for i in range(31))
        cfg.write_text(many)
        s = run(preset, flash, tmp, [[], typed(styles) + [ord("k")], typed(base + "/index.8tml") + [ord("k")], typed(base + "/diary.8tml") + [ord("k")],
                                     typed(base + "/guestbook.8tml") + [ord("k")]])
        check("sok konyvjelzo", len(s[0].links) == 31 and s[0].ram == many, (len(s[0].links), len(s[0].ram)))
        check("betelt", len(s[4].ram) < 1536 and s[4].ram.startswith(many) and s[4].ram == cfg.read_text("latin-1"), len(s[4].ram))
        # egy 0.2-es beállítás: az alap könyvjelzők egyszer bekerülnek, a meglévő nem kettőződik
        old = "B:http://t8wn.com/ Regi nev\n"
        cfg.write_text(old)
        s = run(preset, flash, tmp, [[], [NEXT, DEL]])
        want = old + DEFAULTS.split("\n", 1)[1]
        check("regi beallitas", s[0].ram == want, s[0].ram)
        check("alap torolheto", s[1].ram == want[len(old):] == cfg.read_text("latin-1"), s[1].ram)
        s = run(preset, flash, tmp, [[]])
        check("nem jon vissza", s[0].ram == want[len(old):], s[0].ram)
        cfg.unlink()
        flash.rmdir()
        s = run(preset, tmp / "nincs", tmp, [typed(styles) + [ord("k")], [ord("h")]])
        check("tarolo nelkul", styles in [u for u, _ in s[1].links], s[1].links)
        server.shutdown()
    print(f"{preset}: {bad} hiba")
    return bad != 0


if __name__ == "__main__":
    sys.exit(main())
