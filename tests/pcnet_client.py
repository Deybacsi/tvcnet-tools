# SPDX-License-Identifier: GPL-3.0-or-later
"""PCnet tesztkliens: a PCnet TVC programot próbálja ki végig, a PC oldaláról.

A freeTVC-ben futó PCnet TVC programhoz kapcsolódik (az emulált TVCnet LISTEN
portjára), és a docs/PCNET_PROTOKOLL.md minden műveletét kipróbálja. Az
eredményt az SD kártya mappájában is ellenőrzi (a freeTVC NanoSD emulációja
egy PC-s mappát használ kártyaként).

A freeTVC szöveges monitorán (--remote-monitor) képernyőképet készít átvitel
közben és a végén, a legvégén pedig kilépteti az emulátort.

Használat:
  python3 pcnet_client.py <PCnet port> <monitor port> <SD mappa> <képernyőkép mappa>

Minden ellenőrzés egy sor: "<név>: rendben" vagy "<név>: HIBA <részletek>".
A kilépési kód 0, ha minden rendben volt.
"""
import binascii
import pathlib
import random
import re
import socket
import sys
import time

# Műveletek (a kérés OP mezője)
HELLO, BYE, DRIVE = 0x01, 0x02, 0x03
PWD, CD, LIST, MKDIR, RMDIR, DELETE = 0x10, 0x11, 0x12, 0x13, 0x14, 0x15
READ_OPEN, READ, READ_CLOSE = 0x20, 0x21, 0x22
WRITE_OPEN, WRITE, WRITE_CLOSE = 0x30, 0x31, 0x32
COPY = 0x40

# Állapotkódok (a válasz ST mezője)
OK, NOT_FOUND, EXISTS, NO_SD, TOO_BIG, IO_ERROR = 0, 1, 2, 3, 4, 5
BAD_REQUEST, NOT_OPEN, BAD_NAME, ABORTED = 6, 7, 8, 9


def crc16(data):
    """CRC-16/XMODEM (polinom 1021h, kezdőérték 0), mint a TVC-n."""
    return binascii.crc_hqx(data, 0)


def text(s):
    """Szöveg a protokollban: hossz byte + a karakterek."""
    b = s.encode("latin-1")
    return bytes([len(b)]) + b


def cas_header(full_size):
    """A .CAS fájl 128 byte-os fejléce a teljes fájlméretből (a fejléccel együtt):
    00h = 11h, 02h-03h = a teljes 128 byte-os rekordok száma, 04h = a maradék."""
    h = bytearray(128)
    h[0] = 0x11
    h[2] = (full_size // 128) & 0xFF
    h[3] = (full_size // 128) >> 8
    h[4] = full_size % 128
    return bytes(h)


class ProtocolError(Exception):
    pass


class Pcnet:
    """Egy kapcsolat a PCnet TVC-hez. Egyszerre egy kérés van úton."""

    def __init__(self, port, wait=60.0):
        # A TVC program előbb elindul, aztán kezd figyelni: addig próbálkozunk.
        deadline = time.time() + wait
        while True:
            try:
                self.sock = socket.create_connection(("127.0.0.1", port), timeout=2)
                break
            except OSError:
                if time.time() > deadline:
                    raise
                time.sleep(0.1)
        self.sock.settimeout(120)
        self.seq = 0
        self.maxmsg = 0

    def recv_exact(self, n):
        data = b""
        while len(data) < n:
            chunk = self.sock.recv(n - len(data))
            if not chunk:
                raise ProtocolError("a TVC bontotta a kapcsolatot")
            data += chunk
        return data

    def raw_reply(self):
        """Egy válasz: (OP, SEQ, ST, adat)."""
        head = self.recv_exact(2)
        length = head[0] | head[1] << 8
        body = self.recv_exact(length)
        if length < 3:
            raise ProtocolError(f"túl rövid válasz: {body.hex(' ')}")
        return body[0], body[1], body[2], body[3:]

    def request(self, op, data=b""):
        """Egy kérés és a válasza: (állapot, adat)."""
        self.seq = (self.seq + 1) & 0xFF
        body = bytes([op, self.seq]) + data
        self.sock.sendall(bytes([len(body) & 0xFF, len(body) >> 8]) + body)
        rop, rseq, st, rdata = self.raw_reply()
        if rop != op | 0x80 or rseq != self.seq:
            raise ProtocolError(f"rossz válasz: OP {rop:02X} SEQ {rseq} (kérés: {op:02X}, {self.seq})")
        return st, rdata

    def hello(self):
        st, d = self.request(HELLO, bytes([1]))
        if st != OK:
            return st, None
        # 2-es verzió: verzió, MAXMSG, program, másolás max, meghajtók
        info = {"version": d[0], "maxmsg": d[1] | d[2] << 8}
        pos = 3
        n = d[pos]
        info["program"] = d[pos + 1:pos + 1 + n].decode("latin-1")
        pos += 1 + n
        info["copymax"] = d[pos] | d[pos + 1] << 8
        pos += 2
        drives = []
        count = d[pos]
        pos += 1
        for _ in range(count):
            kind, flags = d[pos], d[pos + 1]
            pos += 2
            n = d[pos]
            name = d[pos + 1:pos + 1 + n].decode("latin-1")
            pos += 1 + n
            n = d[pos]
            about = d[pos + 1:pos + 1 + n].decode("latin-1")
            pos += 1 + n
            drives.append((kind, flags, name, about))
        info["drives"] = drives
        info["rest"] = d[pos:]
        self.maxmsg = info["maxmsg"]
        return st, info

    def upload(self, name, data, overwrite=False, after_first=None):
        """Feltöltés: WRITE_OPEN, WRITE-ok, WRITE_CLOSE. (állapot, CRC egyezik-e)."""
        st, _ = self.request(WRITE_OPEN, text(name) + bytes([1 if overwrite else 0]) + len(data).to_bytes(4, "little"))
        if st != OK:
            return st, False
        step = self.maxmsg - 2
        for i in range(0, len(data), step):
            st, _ = self.request(WRITE, data[i:i + step])
            if st != OK:
                return st, False
            if i == 0 and after_first:
                after_first()
        st, d = self.request(WRITE_CLOSE)
        return st, st == OK and len(d) == 2 and (d[0] | d[1] << 8) == crc16(data)

    def download(self, name):
        """Letöltés: (állapot, méret a READ_OPEN szerint, adat, CRC egyezik-e)."""
        st, d = self.request(READ_OPEN, text(name))
        if st != OK:
            return st, 0, b"", False
        size = int.from_bytes(d[:4], "little")
        data = b""
        while True:
            st, d = self.request(READ)
            if st != OK:
                return st, size, data, False
            if not d:
                break
            data += d
        st, d = self.request(READ_CLOSE)
        return st, size, data, st == OK and len(d) == 2 and (d[0] | d[1] << 8) == crc16(data)

    def list_dir(self):
        """Az aktuális könyvtár: (állapot, [(név, típus, méret)], a lapok mérete)."""
        entries, pages, mode = [], [], 0
        while True:
            st, d = self.request(LIST, bytes([mode]))
            if st != OK:
                return st, entries, pages
            count = d[0]
            pages.append(count)
            for k in range(count):
                e = d[1 + 17 * k:18 + 17 * k]
                entries.append((e[:12].decode("latin-1").strip(), e[12], int.from_bytes(e[13:17], "little")))
            if d[1 + 17 * count] == 0:
                return st, entries, pages
            mode = 1

    def close(self):
        self.sock.close()


class Monitor:
    """A freeTVC szöveges monitora (TCP). Egy parancs megállítja a gépet."""

    def __init__(self, port):
        self.sock = socket.create_connection(("127.0.0.1", port), timeout=10)

    def cmd(self, line, wait_prompt=True):
        self.sock.sendall(line.encode() + b"\n")
        if not wait_prompt:
            return ""
        out = b""
        self.sock.settimeout(10)
        # A válasz a "(C:$xxxx) " prompttal ér véget; a megállás jelentése előtte jöhet.
        while not re.search(rb"\(C:\$[0-9A-F]{4}\) $", out):
            try:
                chunk = self.sock.recv(4096)
            except socket.timeout:
                break
            if not chunk:
                break
            out += chunk
        return out.decode("latin-1", "replace")

    def screenshot(self, path):
        """Képernyőkép (a gép közben áll), utána fut tovább. A TVC előbb válaszol,
        csak utána rajzolja a képernyőt, ezért előtte kicsit várunk."""
        time.sleep(1)
        self.cmd(f'scrsh "{path}"')
        self.cmd("x", wait_prompt=False)

    def close(self):
        self.sock.close()


def main():
    port, mon_port = int(sys.argv[1]), int(sys.argv[2])
    sd, shots = pathlib.Path(sys.argv[3]), pathlib.Path(sys.argv[4])
    shots.mkdir(parents=True, exist_ok=True)
    bad = False

    def check(name, ok, detail=""):
        nonlocal bad
        print(f"PCnet: {name}: {'rendben' if ok else 'HIBA ' + str(detail)}", flush=True)
        bad |= not ok

    rnd = random.Random(1234)
    monitor = None
    try:
        pc = Pcnet(port)
        monitor = Monitor(mon_port)

        # --- HELLO ------------------------------------------------------------
        st, info = pc.hello()
        # Egy meghajtó: NanoSD (0), írható + könyvtárak + .CAS fejléc levágás (7), SD van (80h)
        check("HELLO", st == OK and info["version"] == 2 and info["maxmsg"] == 1024
              and len(info["drives"]) == 1 and info["drives"][0][:3] == (0, 0x87, "NanoSD")
              and info["drives"][0][3].startswith("NanoSD") and info["copymax"] > 7000 and info["rest"] == b"",
              f"{st} {info}")
        print(f"PCnet: HELLO adatai: {info}", flush=True)
        monitor.screenshot(shots / "pcnet_csatlakozva.png")

        # --- DRIVE: a NanoSD van, a TVC256k++ USB-je (1) nincs ------------------
        st, _ = pc.request(DRIVE, bytes([0]))
        check("DRIVE NanoSD", st == OK, st)
        st, _ = pc.request(DRIVE, bytes([1]))
        check("DRIVE nem létező: NOT_FOUND", st == NOT_FOUND, st)
        st, _ = pc.request(DRIVE, b"")
        check("DRIVE adat nélkül: BAD_REQUEST", st == 6, st)
        pc.request(DRIVE, bytes([0]))

        # --- PWD, MKDIR, CD ---------------------------------------------------
        st, d = pc.request(PWD)
        check("PWD a gyökérben", st == OK and d == text("/"), f"{st} {d!r}")
        st, _ = pc.request(MKDIR, text("pcnet"))
        check("MKDIR (kisbetűvel is)", st == OK and (sd / "PCNET").is_dir(), st)
        st, _ = pc.request(MKDIR, text("PCNET"))
        check("MKDIR, ha már van: EXISTS", st == EXISTS, st)
        st, _ = pc.request(CD, text("PCNET"))
        st2, d = pc.request(PWD)
        check("CD és PWD", st == OK and st2 == OK and d == text("/PCNET/"), f"{st} {st2} {d!r}")
        st, _ = pc.request(CD, text("NINCS"))
        check("CD nem létező könyvtárba: NOT_FOUND", st == NOT_FOUND, st)

        # --- Feltöltés: egy .CAS byte-ra pontosan ------------------------------
        # 128 byte UPM fejléc, 16 byte programfejléc, 3000 byte program
        payload = bytes(rnd.randrange(256) for _ in range(3000))
        prog_head = bytes([0, 1]) + len(payload).to_bytes(2, "little") + bytes([0xFF]) + bytes(11)
        cas = cas_header(128 + 16 + len(payload)) + prog_head + payload
        shot_transfer = shots / "pcnet_atvitel.png"
        st, crc_ok = pc.upload("PROG.CAS", cas, after_first=lambda: monitor.screenshot(shot_transfer))
        f = sd / "PCNET" / "PROG.CAS"
        check(".CAS feltöltés, CRC", st == OK and crc_ok, f"{st} {crc_ok}")
        check(".CAS a kártyán byte-ra pontosan", f.exists() and f.read_bytes() == cas,
              f"{f.stat().st_size if f.exists() else 'nincs'} byte, kell {len(cas)}")

        st, _ = pc.request(WRITE_OPEN, text("PROG.CAS") + bytes([0]) + (10).to_bytes(4, "little"))
        check("Feltöltés felülírás nélkül: EXISTS", st == EXISTS, st)

        # Felülírás rövidebb tartalommal: ha a TVC nem törölne előbb, a NanoSD
        # a régi végéhez fűzné.
        cas2 = cas_header(128 + 16 + 500) + prog_head[:2] + (500).to_bytes(2, "little") + prog_head[4:] + payload[:500]
        st, crc_ok = pc.upload("PROG.CAS", cas2, overwrite=True)
        check("Felülírás", st == OK and crc_ok and f.read_bytes() == cas2,
              f"{st} {crc_ok} {f.stat().st_size} byte, kell {len(cas2)}")

        # Egy nagyobb bináris fájl, ami nem 64 és nem MAXMSG többszöröse
        data = bytes(rnd.randrange(256) for _ in range(5000))
        st, crc_ok = pc.upload("ADAT.BIN", data)
        check("Bináris feltöltés (5000 byte)", st == OK and crc_ok and (sd / "PCNET" / "ADAT.BIN").read_bytes() == data,
              f"{st} {crc_ok}")
        st, crc_ok = pc.upload("URES.BIN", b"")
        check("Üres fájl feltöltése", st == OK and crc_ok and (sd / "PCNET" / "URES.BIN").read_bytes() == b"",
              f"{st} {crc_ok}")

        # --- Letöltés ---------------------------------------------------------
        st, size, got, crc_ok = pc.download("ADAT.BIN")
        check("Letöltés, CRC", st == OK and size == 5000 and got == data and crc_ok, f"{st} {size} {len(got)} {crc_ok}")
        # A .CAS fejlécét a NanoSD levágja; a PC újraépíti.
        st, size, got, crc_ok = pc.download("PROG.CAS")
        check(".CAS letöltés (fejléc nélkül jön)", st == OK and size == len(cas2) - 128 and got == cas2[128:] and crc_ok,
              f"{st} {size} {len(got)} {crc_ok}")
        check(".CAS fejléc újraépítve egyezik", cas_header(len(got) + 128) + got == cas2, "")
        st, size, got, crc_ok = pc.download("NINCS.BIN")
        check("Letöltés: nincs ilyen fájl", st == NOT_FOUND, st)
        # 64 KB fölötti fájl: a képernyőn KB-ban áll a mérete; csak megnyitjuk és lezárjuk.
        st, d = pc.request(READ_OPEN, text("/HUGE.BIN"))
        monitor.screenshot(shots / "pcnet_letoltes.png")
        st2, d2 = pc.request(READ_CLOSE)
        check("64 KB fölötti fájl megnyitása", st == OK and int.from_bytes(d, "little") == 200000
              and st2 == OK and d2 == bytes(2), f"{st} {d!r} {st2} {d2!r}")

        # --- Hibás kérések ------------------------------------------------------
        st, _ = pc.request(READ)
        check("READ nyitott fájl nélkül: NOT_OPEN", st == NOT_OPEN, st)
        st, _ = pc.request(WRITE, b"abc")
        check("WRITE nyitott fájl nélkül: NOT_OPEN", st == NOT_OPEN, st)
        st, _ = pc.request(0x7F)
        check("Ismeretlen művelet: BAD_REQUEST", st == BAD_REQUEST, st)
        st, _ = pc.request(CD, b"\x09AB")
        check("A szöveg hossza több, mint az adat: BAD_REQUEST", st == BAD_REQUEST, st)
        for name in ("TULHOSSZUNEV", "A.BCDE", "A.B.C", "A B", "A*", ".BIN", "/1/2/3/4/5/6/7/8/9"):
            st, _ = pc.request(CD, text(name))
            check(f"Hibás név ({name}): BAD_NAME", st == BAD_NAME, st)
        st, _ = pc.request(WRITE_OPEN, text("NOPONT") + bytes([0]) + bytes(4))
        check("Feltöltés pont nélküli névre: BAD_NAME", st == BAD_NAME, st)

        # --- Másolás a kártyán belül -------------------------------------------
        st, _ = pc.request(COPY, text("ADAT.BIN") + text("MASOLAT.BIN") + bytes([0]))
        check("COPY", st == OK and (sd / "PCNET" / "MASOLAT.BIN").read_bytes() == data, st)
        st, _ = pc.request(COPY, text("ADAT.BIN") + text("MASOLAT.BIN") + bytes([0]))
        check("COPY felülírás nélkül: EXISTS", st == EXISTS, st)
        st, _ = pc.request(COPY, text("PROG.CAS") + text("MASOLAT.BIN") + bytes([1]))
        check("COPY felülírással (.CAS fejléccel)", st == OK and (sd / "PCNET" / "MASOLAT.BIN").read_bytes() == cas2, st)
        st, _ = pc.request(COPY, text("PROG.CAS") + text("PROG2.CAS") + bytes([0]))
        check("COPY .CAS -> .CAS", st == OK and (sd / "PCNET" / "PROG2.CAS").read_bytes() == cas2, st)
        st, _ = pc.request(COPY, text("NINCS.BIN") + text("X.BIN") + bytes([0]))
        check("COPY: nincs forrás", st == NOT_FOUND, st)
        st, _ = pc.request(COPY, text("/NAGY.BIN") + text("X.BIN") + bytes([0]))
        check("COPY: túl nagy", st == TOO_BIG and not (sd / "PCNET" / "X.BIN").exists(), st)

        # --- Lista, lapozva -------------------------------------------------------
        st, entries, pages = pc.list_dir()
        want = {("PROG.CAS", 1, len(cas2) - 128), ("ADAT.BIN", 1, 5000), ("URES.BIN", 1, 0),
                ("MASOLAT.BIN", 1, len(cas2)), ("PROG2.CAS", 1, len(cas2) - 128)}
        check("LIST", st == OK and set(entries) == want, f"{st} {entries}")
        st, _ = pc.request(CD, text("/SOK"))
        st2, entries, pages = pc.list_dir()
        names = sorted(e[0] for e in entries)
        check("LIST lapozva (70 bejegyzés)", st == OK and st2 == OK and names == [f"F{i:02d}.TXT" for i in range(70)]
              and pages == [59, 11], f"{st} {st2} {pages} {names[:3]}...")
        st, _ = pc.request(LIST, bytes([0]))
        st2, _ = pc.request(PWD)    # félbehagyott lista után más parancs
        st3, d = pc.request(LIST, bytes([1]))
        check("LIST félbehagyva, utána folytatás: NOT_OPEN", st == OK and st2 == OK and st3 == NOT_OPEN, f"{st} {st2} {st3}")
        st, _ = pc.request(CD, text("../PCNET"))
        check("CD relatív útvonallal", st == OK, st)

        # --- Törlés -------------------------------------------------------------
        st, _ = pc.request(DELETE, text("MASOLAT.BIN"))
        check("DELETE", st == OK and not (sd / "PCNET" / "MASOLAT.BIN").exists(), st)
        st, _ = pc.request(DELETE, text("MASOLAT.BIN"))
        check("DELETE, ha nincs: NOT_FOUND", st == NOT_FOUND, st)
        st, _ = pc.request(MKDIR, text("ALKONYV"))
        st2, _ = pc.request(RMDIR, text("ALKONYV"))
        check("MKDIR és RMDIR", st == OK and st2 == OK and not (sd / "PCNET" / "ALKONYV").exists(), f"{st} {st2}")
        st, d = pc.request(RMDIR, text("/PCNET"))
        check("RMDIR nem üres könyvtárra: IO_ERROR 96h", st == IO_ERROR and d == bytes([0x96]), f"{st} {d!r}")

        # --- Bontás nyitott fájllal, újrakapcsolódás ----------------------------
        st, _ = pc.request(WRITE_OPEN, text("FELBE.BIN") + bytes([0]) + (100).to_bytes(4, "little"))
        st2, _ = pc.request(WRITE, b"x" * 40)
        pc.close()
        pc = Pcnet(port)
        st3, info = pc.hello()
        check("Bontás írás közben, utána új kapcsolat", st == OK and st2 == OK and st3 == OK
              and (sd / "PCNET" / "FELBE.BIN").read_bytes() == b"x" * 40, f"{st} {st2} {st3}")
        st, d = pc.request(PWD)
        check("Az új kapcsolatban a könyvtár megmaradt", st == OK and d == text("/PCNET/"), f"{st} {d!r}")

        # Egy második kliens nem jut be, amíg az első kapcsolódva van.
        try:
            second = socket.create_connection(("127.0.0.1", port), timeout=2)
            second.settimeout(3)
            try:
                result = "bontva" if second.recv(16) == b"" else "adatot kapott"
            except socket.timeout:
                result = "nyitva maradt"
            second.close()
        except OSError:
            result = "elutasitva"
        check("Második kliens nem jut be", result in ("bontva", "elutasitva"), result)
        st, _ = pc.request(PWD)
        check("Az első kliens közben is működik", st == OK, st)

        # --- Félig küldött üzenet: a TVC kb. 10 s után eldobja --------------------
        pc.sock.sendall(b"\x05")
        time.sleep(15)
        st, _ = pc.request(PWD)
        check("Félbehagyott üzenet eldobva", st == OK, st)

        # --- Túl hosszú üzenet: BAD_REQUEST és bontás ---------------------------
        pc.sock.sendall((2000).to_bytes(2, "little") + bytes([PWD, 1]))
        rop, rseq, st, _ = pc.raw_reply()
        try:
            closed = pc.sock.recv(16) == b""
        except OSError:
            closed = True
        check("Túl hosszú üzenet: BAD_REQUEST, bontás", rop == 0x80 and st == BAD_REQUEST and closed, f"{rop:02X} {st} {closed}")
        pc.close()

        # --- BYE ----------------------------------------------------------------
        pc = Pcnet(port)
        st, _ = pc.hello()
        st2, _ = pc.request(BYE)
        pc.close()
        check("HELLO és BYE egy új kapcsolatban", st == OK and st2 == OK, f"{st} {st2}")
        monitor.screenshot(shots / "pcnet_bye.png")

        # Végállapot a kártyán
        files = sorted(str(p.relative_to(sd)) for p in sd.rglob("*") if not str(p.relative_to(sd)).startswith("SOK/"))
        want_files = sorted(["HUGE.BIN", "NAGY.BIN", "PCNET", "PCNET/ADAT.BIN", "PCNET/FELBE.BIN", "PCNET/PROG.CAS",
                             "PCNET/PROG2.CAS", "PCNET/URES.BIN", "SOK"])
        check("A kártya végállapota", files == want_files, files)

        # --- ESC a TVC-n: a program kilép, a TVCnet nem vár tovább ---------------
        # A monitor keybuf parancsa leüti az ESC-et (a gép közben fut tovább). Egy
        # leütés csak 2 képkocka, és a PCnet két NEXT között nézi a billentyűt,
        # ezért egy leütés elcsúszhat a két lekérdezés között: tízszer ütjük le.
        monitor.cmd('keybuf "' + "\\x1b" * 10 + '"')
        monitor.cmd("x", wait_prompt=False)
        time.sleep(3)
        try:
            late = Pcnet(port, wait=0)
            late.sock.settimeout(3)
            try:
                st, _ = late.hello()
                result = f"valaszolt: {st}"
            except (OSError, ProtocolError):
                result = "nem valaszolt"
            late.close()
        except OSError:
            result = "elutasitva"
        check("ESC: kilépés, a PCnet nem fogad több kapcsolatot", result in ("elutasitva", "nem valaszolt"), result)
    except (OSError, ProtocolError) as e:
        check("kapcsolat", False, repr(e))
    finally:
        if monitor is None:
            try:
                monitor = Monitor(mon_port)
            except OSError:
                monitor = None
        if monitor:
            monitor.cmd(f'scrsh "{shots / "pcnet_vege.png"}"')
            monitor.cmd("quit", wait_prompt=False)
            monitor.close()
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
