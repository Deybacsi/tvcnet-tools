#!/usr/bin/env python3
"""A VVV végigpróbálása a freeTVC-ben, helyi HTTP szerverrel.

A billentyűkódokat a Console::GetKey() visszatérésekor írja be, minden lépés
után megnézi a mostani címet, és a kész sorokat a referencia megjelenítőhöz
hasonlítja. Használat: tests/vvv_test.py [--preset NÉV]
"""
import argparse
import functools
import http.server
import pathlib
import re
import subprocess
import sys
import tempfile
import threading
import time

import parse_test as pt

HERE = pathlib.Path(__file__).resolve().parent
EXAMPLES = pt.VVV / "spec" / "examples"
DOWN, UP, NEXT, PREV, OPEN, ESC, SPACE = 0x18, 0x05, 0x04, 0x13, 0x0D, 0x1B, 0x20


class Handler(http.server.SimpleHTTPRequestHandler):
    seen = []

    def do_GET(self):
        self.seen.append(self.path)
        if self.path.startswith("/slow"):
            time.sleep(20)
            return
        moves = {"/mozog": (302, "/sub/index.8tml"), "/@x": (301, "/@x/"), "/hurok": (302, "/hurok"), "/lanc": (303, "/lanc2"),
                 "/lanc2": (307, "styles.8tml"), "/masik": (302, f"http://localhost:{self.server.server_port}/diary.8tml")}
        path = self.path
        if path in moves:
            self.send_response(moves[path][0])
            self.send_header("Location", moves[path][1])
            self.send_header("Content-Type", "text/html")
            self.end_headers()
            self.wfile.write(b"<html>atiranyitva</html>")
            return
        if path in ("/@x/", "/lap.html"):
            self.send_response(200)
            self.send_header("Content-Type", "Text/HTML; charset=utf-8")
            self.end_headers()
            self.wfile.write(b"<html>" + b"x" * 5000)
            return
        super().do_GET()

    def log_message(self, *_):
        pass


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--preset", default="64k-1.2")
    preset = ap.parse_args().preset
    sym = {m[2]: int(m[1], 16) for m in re.finditer(r"al\s+\$([0-9a-fA-F]+)\s+\.(\S+)", (HERE.parent / "vvv.sym").read_text())}
    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        www = tmp / "www"
        (www / "sub").mkdir(parents=True)
        for p in EXAMPLES.iterdir():
            (www / p.name).write_bytes(p.read_bytes())
        long = "---\n8tml: 1\n---\n" + "".join(f"## Fejezet {i}\nSor a [linkkel](styles.8tml?n={i}) es szoveggel, hogy tordelni kelljen.\n\n" for i in range(60))
        (www / "long.8tml").write_text(long)
        (www / "huge.8tml").write_text("---\n8tml: 1\n---\n" + "Hosszu oldal, ami nem fer el a memoriaban. " * 5 + "\n\n" + ("abc def ghi " * 12 + "\n") * 200)
        (www / "sub" / "index.8tml").write_text("---\n8tml: 1\n---\n[fel](../index.8tml) [post](mailto:a@b.hu) [ures](#) [gyoker](/long.8tml)\n")
        (www / "@x").mkdir()
        (www / "@x" / "index.8tml").write_text("---\n8tml: 1\n---\n[lap](masik.8tml)\n")
        (www / "@x" / "masik.8tml").write_text("---\n8tml: 1\n---\nitt\n")
        (www / "kep.png").write_bytes(b"\x89PNG" + b"0" * 900)
        (www / "plain.txt").write_text("sima szoveg <b>nem</b> jeloles\n" * 3)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), functools.partial(Handler, directory=str(www)))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        base = f"http://127.0.0.1:{server.server_port}"
        typed = lambda s: [ord("c")] + [ord(c) for c in s] + [OPEN]
        # (név, billentyűk, a várt cím, a várt fájl vagy None, a várt TopRow vagy None)
        steps = [
            ("kezdolap", [], "", None, 0),
            ("cim beirasa", typed(base), base, "index.8tml", 0),
            ("elso link", [NEXT, OPEN], base + "/diary.8tml", "diary.8tml", 0),
            ("vissza", [ord("v")], base, "index.8tml", 0),
            ("elore", [ord("E")], base + "/diary.8tml", "diary.8tml", 0),
            ("cim seged nelkul", typed(base[7:] + "/styles.8tml"), base + "/styles.8tml", "styles.8tml", 0),
            ("gorgetes", [DOWN] * 5 + [UP] * 2 + [SPACE], base + "/styles.8tml", "styles.8tml", 26),
            ("link kivalasztva", [NEXT], base + "/styles.8tml", "styles.8tml", None),
            ("utolso link", [OPEN], base + "/index.8tml", "index.8tml", 0),
            ("vissza, gorgetve", [ord("v")], base + "/styles.8tml", "styles.8tml", None),
            ("404", typed(base + "/nincs.8tml"), base + "/nincs.8tml", None, 0),
            ("vissza a 404-rol", [ord("v")], base + "/styles.8tml", "styles.8tml", None),
            ("alkonyvtar", typed(base + "/sub/"), base + "/sub/", "sub/index.8tml", 0),
            ("mailto", [NEXT, NEXT, OPEN], base + "/sub/", "sub/index.8tml", 0),
            ("relativ link fel", [PREV, OPEN], base + "/index.8tml", "index.8tml", 0),
            ("urlap", typed(base + "/guestbook.8tml"), base + "/guestbook.8tml", "guestbook.8tml", 0),
            ("sima szoveg", typed(base + "/plain.txt"), base + "/plain.txt", "plain.txt", 0),
            ("hosszu oldal", typed(base + "/long.8tml"), base + "/long.8tml", "long.8tml", 0),
            ("20 link lefele", [NEXT] * 20, base + "/long.8tml", "long.8tml", None),
            ("link a hosszu oldalrol", [OPEN], base + "/styles.8tml?n=19", "styles.8tml", 0),
            ("vissza a hosszura", [ord("v")], base + "/long.8tml", "long.8tml", None),
            ("oldal alja", [SPACE] * 20, base + "/long.8tml", "long.8tml", None),
            ("frissites", [ord("f")], base + "/long.8tml", "long.8tml", None),
            ("tul nagy oldal", typed(base + "/huge.8tml"), base + "/huge.8tml", "huge.8tml", 0),
            ("megse", [ord("c"), ord("x"), ESC], base + "/huge.8tml", "huge.8tml", 0),
            ("atiranyitas", typed(base + "/mozog"), base + "/sub/index.8tml", "sub/index.8tml", 0),
            ("relativ link utana", [NEXT, OPEN], base + "/index.8tml", "index.8tml", 0),
            ("konyvtar / nelkul", typed(base + "/@x"), base + "/@x/", "@x/index.8tml", 0),
            ("link a konyvtarban", [NEXT, OPEN], base + "/@x/masik.8tml", "@x/masik.8tml", 0),
            ("vissza a konyvtarba", [ord("v")], base + "/@x/", "@x/index.8tml", 0),
            ("lanc", typed(base + "/lanc"), base + "/styles.8tml", "styles.8tml", 0),
            ("masik gep", typed(base + "/masik"), base.replace("127.0.0.1", "localhost") + "/diary.8tml", "diary.8tml", 0),
            ("hurok", typed(base + "/hurok"), base + "/hurok", None, 0),
            ("html", typed(base + "/lap.html"), base + "/lap.html", None, 0),
            ("kep", typed(base + "/kep.png"), base + "/kep.png", None, 0),
            ("nincs ilyen gep", typed("nincs-ilyen.invalid/"), "http://nincs-ilyen.invalid/", None, 0),
            ("zart port", typed("127.0.0.1:1/"), "http://127.0.0.1:1/", None, 0),
            ("ESC letoltes kozben", typed(base + "/slow.8tml"), base + "/slow.8tml", None, 0),
            ("kezdolap ujra", [ord("h")], "", None, 0),
        ]
        got = sym["Console_GetKey"] + 2
        lines = [f"break {sym['vv_wait']:04x}", f'autostart "{HERE.parent / "vvv.cas"}"']
        for i, (name, keys, *_) in enumerate(steps):
            if keys:
                # a GetKey() minden hívásánál megáll; a vv_wait a lépés végén számít
                lines += ["delete", f"break {got:04x}"]
                for k in keys:
                    lines += ['keybuf "zzz"', "x", f"r c=${k:02x}"]
                lines += ["delete", f"break {sym['vv_wait']:04x}"]
                if name.startswith("ESC"):
                    # az első várakozásnál (BUSY) nyomja le, mint egy felhasználó
                    lines += [f"break {sym['TVCnet_Pause20ms']:04x}", "x", "delete", f"break {sym['vv_wait']:04x}", 'keybuf "\\x1b"']
                lines.append("x")
            lines += [f'bsave "{tmp / f"{i}.mem"}" 0000 0ffff', f'scrsh "{tmp / f"{i}.png"}"']
        (tmp / "m").write_text("\n".join(lines + ["quit"]) + "\n")
        out = subprocess.run([pt.FREETVC, "--preset", preset, "--tvcnet", "ch13", "--tvcnet-loopback", "--frames", "30000",  "--moncommands", tmp / "m"],
                             capture_output=True, text=True, timeout=110)
        bad = 0
        tops = []
        for i, (name, _, url, file, top) in enumerate(steps):
            if not (tmp / f"{i}.mem").exists():
                print(f"{name}: a program nem jutott el idáig\n{(out.stdout + out.stderr)[-900:]}")
                bad += 1
                break
            low = high = pt.Memory((tmp / f"{i}.mem").read_bytes())
            blob = low.blob
            addr = blob[sym["Url_Base"]:blob.index(0, sym["Url_Base"])].decode("latin-1")
            toprow = low.word(sym["View_TopRow"])
            tops.append(toprow)
            problems = []
            if addr != url:
                problems.append(f"cím: {addr!r}, kell: {url!r}")
            if top is not None and toprow != top:
                problems.append(f"TopRow: {toprow}, kell: {top}")
            rows, links = pt.decode(low, high, sym)
            if file:
                data = re.sub(rb"(?mi)^(:::\s*)form\b", rb"\1xorm", (www / file).read_bytes())
                site = (www / "site.8ss").read_bytes()
                m = re.search(rb"(?m)^style: (\S+)", data)
                _, want, want_links = pt.reference(data, site, (www / m[1].decode()).read_bytes() if m else b"")
                if low.byte(sym["cut"]):
                    print(f"  ({name}: levágva, {len(rows)} / {len(want)} sor)")
                    # a letöltés egy sor közepén ért véget: az utolsó sor csonka
                    rows = rows[:-1]
                    want, links, want_links = want[:len(rows)], [], []
                if rows != want:
                    y = next((y for y, (a, b) in enumerate(zip(rows, want)) if a != b), min(len(rows), len(want)))
                    problems.append(f"{len(rows)} sor, kell {len(want)}; az első eltérés a {y}. sor: "
                                    f"{pt.text(rows[y]) if y < len(rows) else None!r}, kell: {pt.text(want[y]) if y < len(want) else None!r}")
                if links != want_links:
                    problems.append(f"linkek: {links[:3]}, kell: {want_links[:3]}")
            else:
                print(f"  ({name}: {' | '.join(ascii(pt.text(r))[1:-1] for r in rows if r)[:110]})")
            wanted = {"404": "404", "hurok": "302", "html": "text/html", "kep": "image/png", "nincs ilyen gep": "Nincs ilyen nev", "zart port": "kapcsol", "ESC letoltes kozben": "Megszak\x0ctva"}.get(name)
            if wanted and not any(wanted in pt.text(r) for r in rows):
                problems.append(f"nincs a szövegben: {wanted!r}")
            if problems:
                bad += 1
                (HERE / "out").mkdir(exist_ok=True)
                (HERE / "out" / f"vvv_{i}.png").write_bytes((tmp / f"{i}.png").read_bytes())
            print(f"{name}: {'rendben' if not problems else 'HIBA ' + '; '.join(problems)}")
        for a, b, what in ((7, 9, "styles"), (18, 20, "long"), (21, 22, "frissítés")):
            if len(tops) > b and tops[a] != tops[b]:
                bad += 1
                print(f"görgetési hely ({what}): {tops[a]} helyett {tops[b]}")
        sites = sum(p == "/site.8ss" for p in Handler.seen)
        print(f"{preset}: {len(steps)} lépés, {bad} hiba; a site.8ss {sites}-szer kérve")
        server.shutdown()
    return bad != 0


if __name__ == "__main__":
    sys.exit(main())
