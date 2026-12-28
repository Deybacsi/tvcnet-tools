#!/usr/bin/env python3
"""A menü (menu/menu_test.cas) próbája a freeTVC-ben.

A TVCnet helyett egy helyi szerver (8085) adja a listát ugyanolyan formában,
mint a firmware, és a programokat. Képernyőképek: tests/out/menu_*.png.
Használat: tests/menu_test.py [--preset NÉV] (előtte: menu/build.sh test)
"""
import argparse
import http.server
import os
import pathlib
import re
import subprocess
import sys
import tempfile
import threading

HERE = pathlib.Path(__file__).resolve().parent
MENU = HERE.parent / "menu" / "menu_test"
FREETVC = os.environ.get("FREETVC", pathlib.Path.home() / "freeTVC/build/gcc-release/src/freetvc-headless")
DOWN, UP, ENTER, ESC = 0x18, 0x05, 0x0D, 0x1B


def program(mark, size):
    """CAS fájl: egy gépi kódú program, ami a 7000h-ra írja a jelét, és megáll."""
    code = bytes([0x0F, 0x0A, 0, 0xDD]) + b" USR" + bytes([0x96]) + b"6659" + bytes([0x95, 0xFF, 0, 0, 0, 0, 0])
    code += bytes([0x3E, mark, 0x32, 0x00, 0x70, 0x18, 0xFE])
    code = code.ljust(size - 144, b"\0")
    head = bytearray(144)
    head[0] = 0x11
    head[2:5] = bytes([size // 128 & 255, size // 128 >> 8, size % 128])
    head[129:133] = bytes([1, len(code) & 255, len(code) >> 8, 0xFF])
    return bytes(head) + code


class Server(http.server.BaseHTTPRequestHandler):
    files = {}
    asked = []

    def do_GET(self):
        self.asked.append(self.path)
        name = self.path.rsplit("/", 1)[-1]
        if self.path == "/programs":
            body = "TVCnet;v0.5.0;Otthon;-58;2026-12-27 15:42:07\n".encode() + b"".join(
                f"{n:<12};{len(b):05}\n".encode() for n, b in sorted(self.files.items()))
        elif self.path.startswith("/cas/") and name in self.files:
            body = self.files[name]
        elif self.path.startswith("/tape/") and name in self.files:
            body = b"OK\n"
        else:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


def run(preset, keys, name, tmp, frames=6000):
    """Billentyűk a menünek; utána kép és memória. Egy "kép" elem közben is ment egyet."""
    sym = {m[2]: int(m[1], 16) for m in re.finditer(r"al\s+\$([0-9a-fA-F]+)\s+\.(\S+)", MENU.with_suffix(".sym").read_text())}
    got = sym["Console_GetKey"] + 2
    wait = sym["waitKey"]
    lines = [f"break {wait:04x}", f'autostart "{MENU}.cas"']
    n = 0
    for k in keys + ["kep"]:
        if k == "kep":
            n += 1
            lines += [f"until {sym['tick']:04x}"] * 3 + [f'scrsh "{HERE}/out/menu_{name}{n}.png"', f'bsave "{tmp}/{name}{n}.mem" 0000 0ffff', f'bsave "{tmp}/{name}{n}.v" VID0:0 3bff']
        elif k == "fut":
            lines += ["delete", "break store 7000", "x"]
        else:
            lines += ["delete", f"break {got:04x}", 'keybuf "zzz"', "x", f"r c=${k:02x}"]
            if k != ENTER:
                lines += ["delete", f"break {wait:04x}", "x"]
    if keys[-1:] == ["fut"]:
        lines = lines[:-6] + [f'bsave "{tmp}/{name}1.mem" 0000 0ffff']
    (tmp / "m").write_text("\n".join(lines + ["n 2", f'bsave "{tmp}/{name}.vege" 7000 7001', "quit"]) + "\n")
    out = subprocess.run([FREETVC, "--preset", preset, "--tvcnet", "ch13", "--tvcnet-loopback", "--frames", str(frames), "--moncommands", tmp / "m"],
                         capture_output=True, text=True, timeout=50)
    try:
        return sym, [(tmp / f"{name}{i}.mem").read_bytes() for i in range(1, n + 1)] if keys[-1:] != ["fut"] else (tmp / f"{name}.vege").read_bytes()
    except FileNotFoundError:
        raise SystemExit(f"{name}: a menü nem jutott el idáig\n{(out.stdout + out.stderr)[-600:]}")


def press(preset, keys, name, frames):
    """Igazi billentyűnyomások (név, képkocka) a menü indításától; a végén egy kép."""
    args = [a for k, f in keys for a in ("--key", f"{k}@{f}:6")]
    out = HERE / "out" / f"menu_{name}.ppm"
    out.unlink(missing_ok=True)
    subprocess.run([FREETVC, "--preset", preset, "--tvcnet", "ch13", "--tvcnet-loopback", "--autostart", f"{MENU}.cas",
                    *args, "--frames", str(frames), "--screenshot", out], capture_output=True, timeout=50, check=True)
    return out.read_bytes()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--preset", default="64k-1.2")
    preset = ap.parse_args().preset
    (HERE / "out").mkdir(exist_ok=True)
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 8085), Server)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    bad = 0

    def check(name, ok, detail=""):
        nonlocal bad
        bad += not ok
        print(f"{name}: {'rendben' if ok else 'HIBA ' + str(detail)}")

    with tempfile.TemporaryDirectory() as d:
        tmp = pathlib.Path(d)
        names = ["PCNET", "VVV", "BENCH", "TERM"] + [f"JATEK{i:02}" for i in range(1, 18)]
        Server.files = {f"{n}.CAS": program(i + 1, 300 + 900 * i) for i, n in enumerate(names)}
        Server.files["VVV.CAS"] = program(99, 33482)
        order = sorted(Server.files)
        sym, m = run(preset, ["kep"] + [DOWN] * 12 + ["kep", DOWN, DOWN, "kep"] + [UP] * 13 + ["kep", UP, UP, "kep", ord("i"), "kep"], "lista", tmp)
        state = lambda b: (b[sym["sel"]], b[sym["top"]], b[sym["count"]])
        check("lista", state(m[0]) == (0, 0, 21), state(m[0]))
        check("utolso lathato", state(m[1]) == (12, 0, 21), state(m[1]))
        check("gorget lefele", state(m[2]) == (14, 2, 21), state(m[2]))
        check("gorget felfele", state(m[3]) == (1, 1, 21), state(m[3]))
        check("korbe az utolsora", state(m[4]) == (20, 8, 21), state(m[4]))
        v = [(tmp / f"lista{i}.v").read_bytes() for i in range(1, 7)]
        # görgetés után a sorok ugyanazok, mint közvetlenül kirajzolva: a 3. kép 2. sora = az 1. kép 4. sora
        row = lambda b, r: bytes(b[(r * 10 + y) * 64 + x] for y in range(10) for x in range(2, 60))
        check("gorgetett sorok", all(row(v[2], 4 + i) == row(v[0], 6 + i) for i in range(10)))
        _, end = run(preset, [DOWN] * 3 + [ENTER, "fut"], "indit", tmp)
        want = names.index(order[3][:-4]) + 1
        check("inditas", end[0] == want, (end, want))
        Server.files = {"NAGY.CAS": program(1, 33482)}
        list_ = press(preset, [], "gomb_lista", 700)
        sheet = press(preset, [("I", 500)], "gomb_adatlap", 700)
        back = press(preset, [("I", 500), ("SPACE", 700)], "gomb_vissza", 1000)
        check("adatlap", sheet != list_ and sheet != back)
        press(preset, [("ESC", 500)], "gomb_esc", 800)
        Server.asked.clear()
        press(preset, [("RETURN", 500)], "gomb_nagy", 1000)
        # a LOAD itt az emulátorba csatolt menüt tölti újra, az megint kéri a listát
        check("nagy program, LOAD indul", Server.asked == ["/programs", "/tape/NAGY.CAS", "/programs"], Server.asked)
        Server.files = {}
        sym, m = run(preset, ["kep", DOWN, UP], "ures", tmp)
        check("ures lista", state(m[0]) == (0, 0, 0) and state(m[-1]) == (0, 0, 0), state(m[-1]))
        Server.files = {f"P{i:02}.CAS": program(1, 200) for i in range(48)}
        sym, m = run(preset, [UP], "sok", tmp)
        check("48 program", state(m[-1]) == (47, 35, 48), state(m[-1]))
    server.shutdown()
    print(f"{preset}: {bad} hiba")
    return bad != 0


if __name__ == "__main__":
    sys.exit(main())
