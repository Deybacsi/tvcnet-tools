# SPDX-License-Identifier: GPL-3.0-or-later
"""A PCnet Go kliensének (pcnet/pc) tesztje a freeTVC-ben futó PCnet TVC ellen.

A parancssori alparancsokat futtatja (minden alparancs egy új kapcsolat), és
az eredményt a kártya mappájában (a freeTVC NanoSD emulációja egy PC-s
mappát használ kártyaként) és a letöltött fájlokban ellenőrzi. Utána a TUI
tesztjét futtatja (go test, tcell szimulált képernyő), a végén a freeTVC
szöveges monitorán kilépteti az emulátort.

Használat:
  python3 pcnet_go_test.py <pcnet program> <PCnet port> <monitor port> <SD mappa>
                           <munkamappa> <képernyő mappa> <a Go modul mappája>

Minden ellenőrzés egy sor: "PCnet Go: <név>: rendben" vagy "... HIBA <részletek>".
A kilépési kód 0, ha minden rendben volt.
"""
import os
import pathlib
import random
import socket
import subprocess
import sys
import time

bad = False


def check(name, ok, detail=""):
    global bad
    print(f"PCnet Go: {name}: {'rendben' if ok else 'HIBA ' + str(detail)}", flush=True)
    bad |= not ok


def cas_header(full_size):
    """A .CAS fejléc a teljes méretből (mint a PC kliensben és a TVC-n)."""
    h = bytearray(128)
    h[0] = 0x11
    h[2] = (full_size // 128) & 0xFF
    h[3] = (full_size // 128) >> 8
    h[4] = full_size % 128
    return bytes(h)


def main():
    global bad
    pcnet, port, mon_port = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
    sd, work, shots, gomod = (pathlib.Path(a) for a in sys.argv[4:8])
    local = work / "gopc"
    local.mkdir(parents=True, exist_ok=True)
    rnd = random.Random(4321)

    def run(*args):
        """Egy alparancs: (kilépési kód, kimenet, hibakimenet). A bemenet nem
        terminál, ezért a kliens nem kérdez (felülírás csak -f-fel)."""
        env = {k: v for k, v in os.environ.items() if k != "PCNET_HOST"}
        p = subprocess.run([pcnet, "--host", f"127.0.0.1:{port}", *args], cwd=local, env=env,
                           stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=300)
        return p.returncode, p.stdout, p.stderr

    def card(rel):
        f = sd / rel
        return f.read_bytes() if f.is_file() else None

    # Megvárjuk, hogy a PCnet TVC elinduljon és a TVCnet figyeljen.
    deadline = time.time() + 60
    while True:
        try:
            socket.create_connection(("127.0.0.1", port), timeout=2).close()
            break
        except OSError:
            if time.time() > deadline:
                check("a PCnet TVC elindult", False, "nem figyel a port")
                return 1
            time.sleep(0.2)
    # A próbakapcsolat bontása után a TVC újra LISTEN-t küld; a kliens addig újrapróbál.

    try:
        # --- ls -------------------------------------------------------------
        rc, out, err = run("ls", "/")
        check("ls /", rc == 0 and "SOK/" in out and "40000  NAGY.BIN" in out, f"{rc} {out!r} {err!r}")
        rc, out, err = run("ls", "/SOK")
        check("ls lapozva (70 bejegyzés)", rc == 0 and len(out.splitlines()) == 70, f"{rc} {len(out.splitlines())} {err!r}")

        # --- put ------------------------------------------------------------
        rc, out, err = run("mkdir", "/go")
        check("mkdir (kisbetűvel)", rc == 0 and (sd / "GO").is_dir(), f"{rc} {err!r}")
        data = bytes(rnd.randrange(256) for _ in range(5000))
        (local / "adat.bin").write_bytes(data)
        rc, out, err = run("put", "adat.bin", "/GO/")
        check("put bináris", rc == 0 and card("GO/ADAT.BIN") == data, f"{rc} {err!r}")

        payload = bytes(rnd.randrange(256) for _ in range(3000))
        prog_head = bytes([0, 1]) + len(payload).to_bytes(2, "little") + bytes([0xFF]) + bytes(11)
        cas = cas_header(128 + 16 + len(payload)) + prog_head + payload
        (local / "prog.cas").write_bytes(cas)
        rc, out, err = run("put", "prog.cas", "/GO")
        check("put .CAS byte-ra pontosan", rc == 0 and card("GO/PROG.CAS") == cas, f"{rc} {err!r}")

        (local / "hosszu nev.txt").write_bytes(b"egy\n")
        (local / "hosszu nevek.txt").write_bytes(b"ketto\n")
        (local / "README").write_bytes(b"olvass el\n")
        rc, out, err = run("put", "hosszu nev.txt", "/GO/")
        check("put hosszú névvel: javaslat", rc == 0 and "-> HOSSZUNE.TXT" in out and card("GO/HOSSZUNE.TXT") == b"egy\n",
              f"{rc} {out!r} {err!r}")
        rc, out, err = run("put", "hosszu nevek.txt", "README", "/GO/")
        check("put ütköző rövid névvel: ~1, kiterjesztés nélkül: .BIN",
              rc == 0 and card("GO/HOSSZU~1.TXT") == b"ketto\n" and card("GO/README.BIN") == b"olvass el\n",
              f"{rc} {out!r} {err!r}")
        rc, out, err = run("put", "adat.bin", "/GO/UJNEV.DAT")
        check("put új névre", rc == 0 and card("GO/UJNEV.DAT") == data, f"{rc} {err!r}")
        rc, out, err = run("put", "adat.bin", "/GO/NOEXT")
        check("put kiterjesztés nélküli célnévre: hiba", rc == 1 and card("GO/NOEXT") is None and card("GO/NOEXT.CAS") is None,
              f"{rc} {err!r}")

        # --- felülírás ---------------------------------------------------------
        (local / "uj").mkdir(exist_ok=True)
        data2 = bytes(rnd.randrange(256) for _ in range(1500))
        (local / "uj" / "ADAT.BIN").write_bytes(data2)
        rc, out, err = run("put", "uj/ADAT.BIN", "/GO/")
        check("put létező célra -f nélkül: kihagyva, kód 1", rc == 1 and "kihagyva" in out and card("GO/ADAT.BIN") == data,
              f"{rc} {out!r} {err!r}")
        rc, out, err = run("-f", "put", "uj/ADAT.BIN", "/GO/")
        check("put -f: felülírva", rc == 0 and card("GO/ADAT.BIN") == data2, f"{rc} {err!r}")

        # --- get ------------------------------------------------------------------
        (local / "dl").mkdir(exist_ok=True)
        rc, out, err = run("get", "/GO/PROG.CAS", "dl/")
        check("get .CAS: a fejléc újraépítve", rc == 0 and (local / "dl" / "PROG.CAS").read_bytes() == cas, f"{rc} {err!r}")
        rc, out, err = run("get", "/GO/ADAT.BIN", "dl/masik.bin")
        check("get új névre", rc == 0 and (local / "dl" / "masik.bin").read_bytes() == data2, f"{rc} {err!r}")
        (local / "dl" / "masik.bin").write_bytes(b"helyi")
        rc, out, err = run("get", "/GO/ADAT.BIN", "dl/masik.bin")
        check("get létező helyi fájlra -f nélkül: kihagyva", rc == 1 and (local / "dl" / "masik.bin").read_bytes() == b"helyi",
              f"{rc} {err!r}")
        leftovers = [p.name for p in (local / "dl").iterdir() if p.name.startswith(".pcnet-")]
        check("get: nem maradt ideiglenes fájl", leftovers == [], leftovers)
        rc, out, err = run("get", "/GO/NINCS.BIN", "dl/")
        check("get nem létező fájl: hiba", rc == 1 and "nincs ilyen" in err, f"{rc} {err!r}")

        # --- cp, mv a kártyán ---------------------------------------------------------
        rc, out, err = run("cp", "/GO/ADAT.BIN", "/GO/MASOLAT.BIN")
        check("cp a TVC-n", rc == 0 and card("GO/MASOLAT.BIN") == data2 and "PC másolja" not in out, f"{rc} {out!r} {err!r}")
        rc, out, err = run("cp", "/NAGY.BIN", "/GO/NAGY2.BIN")
        check("cp TOO_BIG után a PC-n (40000 byte)", rc == 0 and "PC másolja" in out and card("GO/NAGY2.BIN") == card("NAGY.BIN"),
              f"{rc} {out!r} {err!r}")
        rc, out, err = run("cp", "/GO/PROG.CAS", "/GO/PROG2.CAS")
        check("cp .CAS", rc == 0 and card("GO/PROG2.CAS") == cas, f"{rc} {err!r}")
        rc, out, err = run("mv", "/GO/MASOLAT.BIN", "/GO/ATNEV.BIN")
        check("mv: átnevezés", rc == 0 and card("GO/MASOLAT.BIN") is None and card("GO/ATNEV.BIN") == data2, f"{rc} {err!r}")
        rc, out, err = run("mkdir", "/GO/SUB")
        rc2, out, err2 = run("mv", "/GO/ATNEV.BIN", "/GO/SUB")
        check("mv könyvtárba", rc == 0 and rc2 == 0 and card("GO/ATNEV.BIN") is None and card("GO/SUB/ATNEV.BIN") == data2,
              f"{rc} {rc2} {err!r} {err2!r}")
        rc, out, err = run("mv", "/GO/NAGY2.BIN", "/GO/SUB/NAGY3.BIN")
        check("mv TOO_BIG", rc == 0 and card("GO/NAGY2.BIN") is None and card("GO/SUB/NAGY3.BIN") == card("NAGY.BIN"),
              f"{rc} {err!r}")

        # --- könyvtárak: put -r, get -r, cp -r, mv -r, rm -r --------------------------
        tree = local / "Könyvtár"
        (tree / "alkönyvtár").mkdir(parents=True, exist_ok=True)
        (tree / "első.txt").write_bytes(b"1\n")
        (tree / "alkönyvtár" / "fájl.txt").write_bytes(b"2\n")
        rc, out, err = run("put", "Könyvtár", "/GO/")
        check("put könyvtár -r nélkül: hiba", rc == 1 and card("GO/KONYVTAR/ELSO.TXT") is None, f"{rc} {err!r}")
        rc, out, err = run("put", "-r", "Könyvtár", "/GO/")
        check("put -r", rc == 0 and card("GO/KONYVTAR/ELSO.TXT") == b"1\n" and card("GO/KONYVTAR/ALKONYVT/FAJL.TXT") == b"2\n",
              f"{rc} {out!r} {err!r}")
        rc, out, err = run("get", "-r", "/GO/KONYVTAR", "dl/kt")
        check("get -r", rc == 0 and (local / "dl/kt/ELSO.TXT").read_bytes() == b"1\n"
              and (local / "dl/kt/ALKONYVT/FAJL.TXT").read_bytes() == b"2\n", f"{rc} {err!r}")
        rc, out, err = run("cp", "-r", "/GO/KONYVTAR", "/GO/KT2")
        check("cp -r", rc == 0 and card("GO/KT2/ALKONYVT/FAJL.TXT") == b"2\n" and card("GO/KONYVTAR/ELSO.TXT") == b"1\n",
              f"{rc} {err!r}")
        rc, out, err = run("mv", "-r", "/GO/KT2", "/GO/KT3")
        check("mv -r", rc == 0 and not (sd / "GO/KT2").exists() and card("GO/KT3/ALKONYVT/FAJL.TXT") == b"2\n", f"{rc} {err!r}")
        rc, out, err = run("cp", "-r", "/GO/KT3", "/GO/KT3/BENT")
        check("cp -r önmagán belülre: hiba", rc == 1 and not (sd / "GO/KT3/BENT").exists(), f"{rc} {err!r}")
        rc, out, err = run("rm", "/GO/KT3")
        check("rm könyvtárra -r nélkül: hiba", rc == 1 and (sd / "GO/KT3").is_dir(), f"{rc} {err!r}")
        rc, out, err = run("rm", "-r", "/GO/KT3")
        check("rm -r", rc == 0 and not (sd / "GO/KT3").exists(), f"{rc} {err!r}")

        # --- rm, rmdir, hibák ---------------------------------------------------------
        rc, out, err = run("rmdir", "/GO/SUB")
        check("rmdir nem üres könyvtárra: hiba", rc == 1 and (sd / "GO/SUB").is_dir(), f"{rc} {err!r}")
        rc, out, err = run("rm", "/GO/SUB/ATNEV.BIN", "/GO/SUB/NAGY3.BIN")
        rc2, out, err2 = run("rmdir", "/GO/SUB")
        check("rm több fájl, rmdir", rc == 0 and rc2 == 0 and not (sd / "GO/SUB").exists(), f"{rc} {rc2} {err!r} {err2!r}")
        rc, out, err = run("rm", "/GO/NINCS.BIN")
        check("rm nem létező: hiba, egyszer kiírva", rc == 1 and err.count("nincs ilyen") == 1, f"{rc} {err!r}")
        rc, out, err = run("mkdir", "/TULHOSSZUNEV")
        check("mkdir hibás névvel: hiba", rc == 1 and not (sd / "TULHOSSZUNEV").exists(), f"{rc} {err!r}")
        rc, out, err = run("cp", "/GO/ADAT.BIN")
        check("hibás parancssor: kód 2", rc == 2, f"{rc} {err!r}")
        rc, out, err = run("nincsilyen")
        check("ismeretlen alparancs: kód 2", rc == 2, f"{rc} {err!r}")

        # Az alparancsok visszaállítják a TVC aktuális könyvtárát: a gyökérben maradt.
        rc, out, err = run("ls")
        check("a TVC aktuális könyvtára megmaradt", rc == 0 and "GO/" in out and "SOK/" in out, f"{rc} {out!r}")

        files = sorted(str(p.relative_to(sd)) for p in sd.rglob("*") if not str(p.relative_to(sd)).startswith("SOK"))
        want = sorted(["GO", "GO/ADAT.BIN", "GO/HOSSZUNE.TXT", "GO/HOSSZU~1.TXT", "GO/KONYVTAR", "GO/KONYVTAR/ALKONYVT",
                       "GO/KONYVTAR/ALKONYVT/FAJL.TXT", "GO/KONYVTAR/ELSO.TXT", "GO/PROG.CAS", "GO/PROG2.CAS",
                       "GO/README.BIN", "GO/UJNEV.DAT", "NAGY.BIN"])
        check("a kártya végállapota", files == want, files)

        # --- TUI ------------------------------------------------------------------------
        env = dict(os.environ, PCNET_TEST_ADDR=f"127.0.0.1:{port}", PCNET_TEST_SD=str(sd),
                   PCNET_TEST_OUT=str(shots), GOTOOLCHAIN="local")
        p = subprocess.run([os.environ.get("GO", "go"), "test", "-count=1", "-run", "TestFreeTVC", "./internal/tui"],
                           cwd=gomod, env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=600)
        check("TUI (go test, szimulált képernyő)", p.returncode == 0, p.stdout + p.stderr)
    finally:
        # A freeTVC kiléptetése a szöveges monitoron.
        try:
            mon = socket.create_connection(("127.0.0.1", mon_port), timeout=10)
            mon.sendall(b"quit\n")
            mon.close()
        except OSError as e:
            check("a freeTVC kiléptetése", False, repr(e))
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
