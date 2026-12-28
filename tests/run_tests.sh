#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# TRSE-vel lefordítja a tesztprogramokat, lefuttatja őket a freeTVC
# emulátorban emulált TVCnet-tel, aztán ellenőrzi, mit írtak a memóriába.
#
# Ami kell hozzá:
#   - TRSE TVC célgéppel (TRSE=<a trse program>, alapból ~/trse-src/TRSE/trse)
#   - a freeTVC headless futtatója TVCnet-tel fordítva
#     (FREETVC=<freetvc-headless>, alapból ~/freeTVC/build/gcc-release/src/freetvc-headless)
#   - sjasmplus az L0 összehasonlításhoz (SJASMPLUS=..., lásd compare_l0.sh)
#
# Minden tesztprogram a 'test_done' címkén álló végtelen ciklusban áll meg. A
# futtató a programot a 19EFh-ra tölti (itt vannak a TRSE TVC programok),
# 1A03h-n indítja, a 'test_done'-nál megállítja, és elmenti a 7000h-7FFFh
# eredményterületet.
#
# Használat: tests/run_tests.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
trse=${TRSE:-$HOME/trse-src/TRSE/trse}
headless=${FREETVC:-$HOME/freeTVC/build/gcc-release/src/freetvc-headless}
work=$(mktemp -d)
# Csak az elindított háttérfolyamatokat állítja le (a 'kill 0' az egész folyamatcsoportot leölné).
trap 'for p in ${http:-} ${echo:-} ${emu:-}; do kill "$p" 2>/dev/null || true; done; rm -rf "$work"' EXIT
failed=0

# A net.ras ezekre a portokra kapcsolódik (HTTP és TCP echo), a listen.ras a
# 6465-ösön, a PCnet a 6464-esen vár, a freeTVC monitora a 6591-esen figyel:
# szabadnak kell lenniük.
for port in 8765 8766 6464 6465 6591; do
    if python3 -I -c 'import socket, sys; socket.create_connection(("127.0.0.1", int(sys.argv[1])), 1)' "$port" 2>/dev/null; then
        echo "run_tests.sh: a $port port foglalt" >&2
        exit 1
    fi
done

# Lefordítja a tests/<név>.ras-t tests/<név>.bin-né (a TRSE a unitokat a
# futtatás mappájához képest keresi, ezért a tests/ mappából fut).
build() {
    local rc=0
    rm -f "$here/$1.bin"
    (cd "$here" && QT_QPA_PLATFORM=offscreen "$trse" -cli op=project project="$here/tests.trse" \
        input_file="$here/$1.ras" >"$work/$1.trse.log" 2>&1) || rc=$?
    if [[ $rc -ne 0 || ! -f "$here/$1.bin" ]] || grep -q -i "error" "$work/$1.trse.log"; then
        echo "$1: a TRSE fordítás nem sikerült:"
        cat "$work/$1.trse.log"
        exit 1
    fi
}

# Lefuttatja a tests/<név>.bin-t a 'test_done' ciklusig, és a 7000h-7FFFh-t <work>/<név>.mem néven menti
run() {
    local done_addr
    done_addr=$(sed -n 's/^al  \$\([0-9a-fA-F]*\) \.test_done$/\1/p' "$here/$1.sym")
    printf 'bload "%s" 19ef\nbreak %s\ng 1a03\nbsave "%s" 7000 7fff\nquit\n' \
        "$here/$1.bin" "$done_addr" "$work/$1.mem" >"$work/$1.mon"
    timeout 300 "$headless" --snapshot "${snapshot:-$work/boot.tvcs}" --tvcnet ch13 --tvcnet-loopback \
        --moncommands "$work/$1.mon" >"$work/$1.out" 2>&1 || { cat "$work/$1.out"; exit 1; }
}

check() {
    if [[ $2 == ok ]]; then
        echo "$1: rendben"
    else
        echo "$1: HIBA $2"
        failed=1
    fi
}

# A pillanatkép a 400. képkockánál készül: ekkor a gép már a BASIC-ben vár,
# az operációs rendszer megszakításkezelője a helyén van, és be van kapcsolva.
# (Korábban, a ROM indulása közben még nincs kész a megszakításkezelő.)
"$headless" --preset 64k+-2.2 --frames 400 --save-snapshot "$work/boot.tvcs" >/dev/null 2>&1

# --- PING és ECHO mindhárom sebességgel -----------------------------------
build ping_echo
"$here/compare_l0.sh" "$here/ping_echo.bin" || failed=1
run ping_echo
for speed in 0 1 2; do
    result=$(python3 -I - "$work/ping_echo.mem" "$speed" <<'EOF'
import sys
mem = open(sys.argv[1], "rb").read()
s = int(sys.argv[2])
r = mem[s * 8:s * 8 + 8]
want = bytes([0, 5]) + r[2:3] + bytes([0, 254, 1]) + r[6:7] + bytes([0xA5])  # 5: az INFO parancsos protokoll
print("ok" if r == want else "kapott " + r.hex(" ") + " (PING állapot, verzió, ismétlés, ECHO állapot, hossz, egyezik, ismétlés, A5)")
EOF
)
    check "PING és ECHO, $speed. sebesség" "$result"
done
int_off=$(python3 -I -c 'import sys; print(open(sys.argv[1], "rb").read()[0x18])' "$work/ping_echo.mem")
if [[ $int_off == 0 ]]; then
    check "Megszakítás a végén is tiltva" ok
else
    check "Megszakítás a végén is tiltva" "$int_off"
fi

# --- STATUS, GET, NEXT, OPEN, SEND, CLOSE, TERM ----------------------------
mkdir "$work/www"
python3 -I -c "open('$work/www/hello.txt','w').write(''.join('Line %03d of the TVCnet test body.\n' % i for i in range(20)))"
python3 -I -m http.server 8765 --bind 127.0.0.1 --directory "$work/www" >/dev/null 2>&1 &
http=$!
python3 -I "$here/echo_server.py" 8766 &
echo=$!
sleep 0.5

build net
run net
python3 -I - "$work/net.mem" "$work/www/hello.txt" <<'EOF' || failed=1
import sys
mem = open(sys.argv[1], "rb").read()
body = open(sys.argv[2], "rb").read()
r = mem[:0x40]
word = lambda i: r[i] | r[i + 1] << 8
bad = False

def check(name, ok, detail):
    global bad
    print(f"{name}: {'rendben' if ok else 'HIBA ' + detail}")
    bad |= not ok

check("PING", r[0] == 0, f"{r[0]:02X}")
check("STATUS", r[1] == 0 and r[2] == 1, f"állapot {r[1]:02X}, WifiOn {r[2]}, JobState {r[3]:02X}")
for s in range(3):
    check(f"GetToMem, {s}. sebesség", r[4 + s] == 0 and word(8 + s * 2) == 256,
          f"állapot {r[4 + s]:02X}, {word(8 + s * 2)} byte")
check("GetToMem tartalma", mem[0x400:0x500] == body[:256], mem[0x400:0x420].hex(" "))
check("ReadByte a fájl végéig", r[0x10] == 4 and word(0x11) == len(body) and r[0x13] == sum(body) & 0xFF,
      f"ReadStatus {r[0x10]:02X}, {word(0x11)} byte (kell {len(body)}), összeg {r[0x13]:02X} (kell {sum(body) & 0xFF:02X})")
check("HTTP 404", r[0x14] == 0 and r[0x15] == 0x45 and word(0x16) == 404,
      f"GET {r[0x14]:02X}, NEXT {r[0x15]:02X}, HttpStatus {word(0x16)}")
text = b"TCP teszt 1234"
check("TCP echo", r[0x18] == 0 and r[0x19] == 0 and r[0x1B] == len(text) and mem[0x500:0x500 + len(text)] == text
      and r[0x1C] == 0,
      f"OPEN {r[0x18]:02X}, SEND {r[0x19]:02X}, olvasás {r[0x1A]:02X}, {r[0x1B]} byte, CLOSE {r[0x1C]:02X}")
out = mem[0x600:0x600 + r[0x21]]
check("TERM: AT", r[0x20] == 0 and b"OK" in out, f"állapot {r[0x20]:02X}, kiírás {out!r}")
check("Megszakítás a végén is bekapcsolva", r[0x22] == 1, f"{r[0x22]}")
check("WIFI", r[0x23] == 0, f"{r[0x23]:02X}")
sys.exit(1 if bad else 0)
EOF

# --- LISTEN: a TVC a szerver, egy Python kliens kapcsolódik hozzá ---------
build listen
python3 -I "$here/listen_client.py" 6465 "$work/listen.client" &
client=$!
run listen
wait $client || true
python3 -I - "$work/listen.mem" "$work/listen.client" <<'EOF' || failed=1
import sys
mem = open(sys.argv[1], "rb").read()
client = dict(line.rstrip("\n").split("=", 1) for line in open(sys.argv[2]) if "=" in line)
r = mem[:16]
bad = False

def check(name, ok, detail):
    global bad
    print(f"{name}: {'rendben' if ok else 'HIBA ' + detail}")
    bad |= not ok

check("LISTEN: PING, legalább 3-as protokoll", r[0] == 0 and r[1] >= 3, f"állapot {r[0]:02X}, verzió {r[1]}")
check("LISTEN indul", r[2] == 0, f"{r[2]:02X}")
check("LISTEN: a kliens adata megjött", r[3] == 3 and r[4] == 9 and mem[0x100:0x109] == b"hello TVC",
      f"állapot {r[3]:02X}, {r[4]} byte, {mem[0x100:0x109]!r}")
check("LISTEN: a TVC válasza a kliensnél", r[5] == 0 and client.get("answer") == "TVC:hello TVC",
      f"SEND {r[5]:02X}, kliens: {client!r}")
check("LISTEN: a második kliens nem jut be", client.get("second") in ("elutasitva", "bontva"), f"{client!r}")
check("LISTEN: a kliens bontása LAST", r[6] == 4, f"{r[6]:02X}")
sys.exit(1 if bad else 0)
EOF

# --- NanoSD: a kártya egy mappa a PC-n ----------------------------------------
# A NanoSD indításkor menüt mutat: az 500. képkockánál egy ESC kilép belőle a
# BASIC-be, a pillanatkép a 900.-nál készül.
mkdir -p "$work/sd/GAMES"
echo hello >"$work/sd/README.TXT"
"$headless" --preset 64k+-2.2 --nanosd --nanosd-sd "$work/sd" --key ESC@500:10 --frames 900 \
    --save-snapshot "$work/boot_nanosd.tvcs" >/dev/null 2>&1
build nanosd
snapshot="$work/boot_nanosd.tvcs" run nanosd
python3 -I - "$work/nanosd.mem" "$work/sd" <<'EOF' || failed=1
import pathlib, sys
mem = open(sys.argv[1], "rb").read()
sd = pathlib.Path(sys.argv[2])
r = mem[:0x40]
bad = False

def check(name, ok, detail):
    global bad
    print(f"{name}: {'rendben' if ok else 'HIBA ' + detail}")
    bad |= not ok

data = bytes((i * 3 + 1) & 0xFF for i in range(200))
check("NanoSD: felismerés", r[0] == 0 and r[1] == 0x40 and r[2] == 1, f"{r[0]:02X}, port {r[1]:02X}, SD {r[2]}")
check("NanoSD: Pwd", r[3] == 0 and mem[0x100:0x102] == b"/\0", f"{r[3]:02X} {mem[0x100:0x110]!r}")
check("NanoSD: MkDir, ChDir", r[4] == 0 and r[5] == 0, f"{r[4]:02X} {r[5]:02X}")
check("NanoSD: írás", r[6:12] == bytes(6), r[6:12].hex(" "))
check("NanoSD: visszaolvasás", r[0x0C] == 0 and r[0x0D:0x11] == bytes([200, 0, 0, 0]) and r[0x11:0x13] == bytes([200, 0])
      and r[0x13] == 1 and r[0x14] == 0, r[0x0C:0x15].hex(" "))
f = sd / "TESZT" / "ADAT.BIN"
check("NanoSD: a fájl a kártyán", f.exists() and f.read_bytes() == data, f"{f.exists()}")
check("NanoSD: .CAS nyersen írva, fejléc nélkül olvasva", r[0x15:0x19] == bytes(4) and r[0x19:0x1B] == bytes([36, 0])
      and r[0x1B] == 1, r[0x15:0x1C].hex(" "))
names = sorted(mem[0x400 + 17 * i:0x400 + 17 * i + 12].decode("latin-1").strip() for i in range(r[0x1C]))
check("NanoSD: lista", names == ["ADAT.BIN", "PROG.CAS"], f"{names}")
check("NanoSD: Delete, MkDir/RmDir, nem üres RmDir hiba", r[0x1D] == 0 and r[0x1E] == 0 and r[0x1F] == 0
      and r[0x20] == 0x96 and r[0x21] == 0, r[0x1D:0x22].hex(" "))
cas = bytearray(164)
cas[0], cas[2], cas[4], cas[0x81], cas[0x82] = 0x11, 1, 36, 1, 20
cas[0x90:0xA4] = bytes(range(0x40, 0x54))
prog = sd / "TESZT" / "PROG.CAS"
check("NanoSD: a .CAS a kártyán byte-ra pontosan", prog.exists() and prog.read_bytes() == bytes(cas),
      f"{prog.read_bytes()[:8].hex(' ') if prog.exists() else 'nincs'}")
check("NanoSD: a kártya végállapota", not (sd / "TESZT" / "TORLES.BIN").exists() and not (sd / "TESZT" / "URES").exists(),
      f"{sorted(str(p.relative_to(sd)) for p in sd.rglob('*'))}")
sys.exit(1 if bad else 0)
EOF

# --- TVCflash: a TVCnet saját fájltárolója ------------------------------------
# A freeTVC a FREETVC_TVCNET_FLASH mappát adja a TVCnet flash-éül (ehhez a
# freeTVC-ben helyi, nem commitolt kiegészítés kell: host_tape.cpp FolderFiles,
# és a 4-es protokollú firmware). Előre benne: README.TXT.
mkdir -p "$work/flash"
printf 'hello\n' >"$work/flash/README.TXT"
build tvcflash
FREETVC_TVCNET_FLASH="$work/flash" run tvcflash
python3 -I - "$work/tvcflash.mem" "$work/flash" <<'EOF' || failed=1
import pathlib, sys
mem = open(sys.argv[1], "rb").read()
flash = pathlib.Path(sys.argv[2])
r = mem[:0x40]
bad = False

def check(name, ok, detail):
    global bad
    print(f"TVCflash: {name}: {'rendben' if ok else 'HIBA ' + detail}")
    bad |= not ok

data = bytes(((i & 255) * 7 + 3) & 255 for i in range(300))
check("felismerés", r[0] == 0 and r[1] == 1, r[0:2].hex(" "))
check("írás két darabban", r[2:6] == bytes(4), r[2:6].hex(" "))
check("visszaolvasás", r[6] == 0 and r[7:11] == bytes([44, 1, 0, 0]) and r[11:13] == bytes([44, 1]) and r[13] == 1,
      r[6:14].hex(" "))
f = flash / "ADAT.BIN"
check("a fájl a tárolóban", f.exists() and f.read_bytes() == data, str(f.exists()))
names = [mem[0x400 + 17 * i:0x400 + 17 * i + 12].decode("latin-1").strip() for i in range(r[0x0E])]
check("lista", names == ["ADAT.BIN", "README.TXT", "TORLES.BIN"], str(names))
check("törlés, hiányzó fájl, rossz név", r[0x0F] == 0 and r[0x10] == 0x82 and r[0x11] == 0x82 and r[0x12] == 0x41,
      r[0x0F:0x13].hex(" "))
check("Pwd, ChDir", r[0x13] == 0 and r[0x14] == 0 and r[0x15] == 0x8D, r[0x13:0x16].hex(" "))
check("lapozott lista (22 fájl)", r[0x16] == 0 and r[0x17] == 22, r[0x16:0x18].hex(" "))
check("a tároló végállapota", not (flash / "TORLES.BIN").exists() and len(list(flash.iterdir())) == 22,
      str(sorted(p.name for p in flash.iterdir())))
sys.exit(1 if bad else 0)
EOF

# --- Card256: a TVC256k++ tárolói, és a NanoSD a névtáblából -------------------
# A NanoSD a 0., a TVC256k++ a 3. slotban: a magnó átirányítást a TVC256k++
# veszi el, így a NanoSD::Detect() csak a névtáblából találhatja meg. A pendrive
# és a kártya flash-e egy-egy mappa (a flash-t a freeTVC littlefs képpé
# csomagolja); a pillanatkép után is meg kell adni őket.
mkdir -p "$work/c256usb" "$work/c256sd" "$work/c256flash/games"
printf 'hello\n' >"$work/c256usb/README.TXT"
printf 'a' >"$work/c256flash/one.cas"
printf 'b' >"$work/c256flash/two.bin"
printf 'c' >"$work/c256flash/games/x.bin"
"$headless" --preset 64k+-2.2 --nanosd 0 --nanosd-sd "$work/c256sd" --card256 3 --card256-usb "$work/c256usb" \
    --card256-flash "$work/c256flash" --key ESC@500:10 --frames 900 --save-snapshot "$work/boot_c256.tvcs" >/dev/null 2>&1
build card256
done_addr=$(sed -n 's/^al  \$\([0-9a-fA-F]*\) \.test_done$/\1/p' "$here/card256.sym")
printf 'bload "%s" 19ef\nbreak %s\ng 1a03\nbsave "%s" 7000 7fff\nquit\n' \
    "$here/card256.bin" "$done_addr" "$work/card256.mem" >"$work/card256.mon"
timeout 300 "$headless" --snapshot "$work/boot_c256.tvcs" --card256-usb "$work/c256usb" \
    --card256-flash "$work/c256flash" --moncommands "$work/card256.mon" >"$work/card256.out" 2>&1 \
    || { cat "$work/card256.out"; exit 1; }
python3 -I - "$work/card256.mem" "$work/c256usb" <<'EOF' || failed=1
import pathlib, sys
mem = open(sys.argv[1], "rb").read()
usb = pathlib.Path(sys.argv[2])
r = mem[:0x40]
bad = False

def check(name, ok, detail):
    global bad
    print(f"Card256: {name}: {'rendben' if ok else 'HIBA ' + detail}")
    bad |= not ok

data = bytes(((i & 255) * 5 + 1) & 255 for i in range(300))
check("felismerés (3. slot, pendrive, flash)", r[0:4] == bytes([0, 0x40, 1, 1]), r[0:4].hex(" "))
check("Pwd, MkDir, ChDir", r[4:7] == bytes(3) and mem[0x100:0x102] == b"/\0", r[4:7].hex(" "))
check("írás két darabban", r[7:11] == bytes(4), r[7:11].hex(" "))
check("visszaolvasás", r[0x0B] == 0 and r[0x0C:0x10] == bytes([44, 1, 0, 0]) and r[0x10:0x12] == bytes([44, 1])
      and r[0x12] == 1 and r[0x13] == 0, r[0x0B:0x14].hex(" "))
f = usb / "TESZT" / "ADAT.BIN"
check("a fájl a pendrive-on", f.exists() and f.read_bytes() == data, str(f.exists()))
cas = bytearray(164)
cas[0], cas[2], cas[4], cas[0x81], cas[0x82] = 0x11, 1, 36, 1, 20
cas[0x90:0xA4] = bytes(range(0x40, 0x54))
prog = usb / "TESZT" / "PROG.CAS"
check(".CAS a saját fejlécével, byte-ra pontosan", prog.exists() and prog.read_bytes() == bytes(cas)
      and r[0x14:0x17] == bytes(3), r[0x14:0x17].hex(" "))
check(".CAS olvasás fejléc nélkül", r[0x17] == 0 and r[0x18:0x1A] == bytes([36, 0]) and r[0x1A] == 1, r[0x17:0x1B].hex(" "))
names = sorted(mem[0x400 + 17 * i:0x400 + 17 * i + 12].decode("latin-1").strip() for i in range(r[0x1B]))
check("lista", names == ["ADAT.BIN", "PROG.CAS", "TORLES.BIN"], str(names))
check("Delete, MkDir/RmDir, nem üres RmDir hiba, ChDir ..", r[0x1C:0x20] == bytes([0, 0, 0, 0x87]) and r[0x20] == 0,
      r[0x1C:0x21].hex(" "))
check("a kártya flash-e (3 bejegyzés)", r[0x21] == 3, str(r[0x21]))
check("NanoSD a névtáblából (10h)", r[0x22] == 0 and r[0x23] == 0x10, r[0x22:0x24].hex(" "))
check("hiányzó fájl", r[0x24] == 0x84, f"{r[0x24]:02X}")
sys.exit(1 if bad else 0)
EOF

# --- PCnet: a TVC program és egy Python kliens, végig a protokollon ---------
# A PCnet TVC (pcnet/tvc/pcnet.ras) a 6464-es porton vár (LISTEN), a
# pcnet_client.py kapcsolódik hozzá, és minden műveletet kipróbál. A kliens a
# freeTVC szöveges monitorán (6591-es port) képernyőképet készít, a végén ESC-et
# üt le a TVC-n, és kilépteti az emulátort. A képernyőképek: tests/out/.
# A kártya: egy mappa 70 fájllal (a lapozott listához), egy 40000 byte-os
# fájl (a helyi másoláshoz túl nagy) és egy 200000 byte-os (64 KB fölött a
# képernyő KB-ban írja a méretét).
pcnet_dir=$(cd "$here/../pcnet/tvc" && pwd)
TRSE=$trse "$pcnet_dir/build.sh"
mkdir -p "$work/pcsd/SOK" "$here/out"
for i in $(seq -w 0 69); do echo "fajl $i" >"$work/pcsd/SOK/F$i.TXT"; done
python3 -I -c 'import sys; open(sys.argv[1], "wb").write(bytes(i & 255 for i in range(40000)))' "$work/pcsd/NAGY.BIN"
python3 -I -c 'import sys; open(sys.argv[1], "wb").write(bytes(200000))' "$work/pcsd/HUGE.BIN"
"$headless" --preset 64k+-2.2 --nanosd --nanosd-sd "$work/pcsd" --key ESC@500:10 --frames 900 \
    --save-snapshot "$work/boot_pcnet.tvcs" >/dev/null 2>&1
printf 'bload "%s" 19ef\ng 1a03\n' "$pcnet_dir/pcnet.bin" >"$work/pcnet.mon"
timeout 300 "$headless" --snapshot "$work/boot_pcnet.tvcs" --tvcnet ch13 --tvcnet-loopback \
    --remote-monitor --monitor-port 6591 --moncommands "$work/pcnet.mon" >"$work/pcnet.out" 2>&1 &
emu=$!
python3 -I "$here/pcnet_client.py" 6464 6591 "$work/pcsd" "$here/out" || failed=1
wait $emu || { echo "pcnet: a freeTVC hibával állt le:"; cat "$work/pcnet.out"; failed=1; }

# --- PCnet Go kliens: a pcnet/pc a freeTVC-ben futó PCnet TVC ellen ----------
# Fordítás, go vet és a Go unit tesztek, aztán egy második freeTVC a PCnet
# TVC-vel, saját kártya mappával. A pcnet_go_test.py a parancssori
# alparancsokat futtatja (minden alparancs új kapcsolat), és a kártya mappáját
# ellenőrzi; utána a TUI tesztje fut (go test, szimulált képernyő, a képernyők
# szövege: tests/out/pcnet_tui_*.txt). A végén a monitoron kilépteti a freeTVC-t.
# A Go helye: GO (alapból go); a GOTOOLCHAIN=local nem tölt le másik Go-t.
gomod=$(cd "$here/../pcnet/pc" && pwd)
export GOTOOLCHAIN=local
go=${GO:-go}
if ! (cd "$gomod" && "$go" build -o "$work/pcnet" . && "$go" vet ./... && "$go" test -count=1 ./...) >"$work/go.log" 2>&1; then
    echo "PCnet Go: a fordítás vagy a unit tesztek nem sikerültek:"
    cat "$work/go.log"
    exit 1
fi
echo "PCnet Go: fordítás, go vet, unit tesztek: rendben"
mkdir -p "$work/gosd/SOK"
for i in $(seq -w 0 69); do echo "fajl $i" >"$work/gosd/SOK/F$i.TXT"; done
python3 -I -c 'import sys; open(sys.argv[1], "wb").write(bytes(i & 255 for i in range(40000)))' "$work/gosd/NAGY.BIN"
"$headless" --preset 64k+-2.2 --nanosd --nanosd-sd "$work/gosd" --key ESC@500:10 --frames 900 \
    --save-snapshot "$work/boot_pcnet_go.tvcs" >/dev/null 2>&1
timeout 900 "$headless" --snapshot "$work/boot_pcnet_go.tvcs" --tvcnet ch13 --tvcnet-loopback \
    --remote-monitor --monitor-port 6591 --moncommands "$work/pcnet.mon" >"$work/pcnet_go.out" 2>&1 &
emu=$!
GO=$go python3 -I "$here/pcnet_go_test.py" "$work/pcnet" 6464 6591 "$work/gosd" "$work" "$here/out" "$gomod" || failed=1
wait $emu || { echo "PCnet Go: a freeTVC hibával állt le:"; cat "$work/pcnet_go.out"; failed=1; }

exit $failed
