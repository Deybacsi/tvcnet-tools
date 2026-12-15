#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Ellenőrzi, hogy a TRSE unit vonal rutinjai (L0) ugyanazt a gépi kódot adják,
# mint a TVCnet repó eredeti tvcnet.inc-je.
#
# Miért: a vonal rutinjai órajelciklusra vannak időzítve. A TRSE a saját
# assemblerével (OrgAsm) fordítja a unitot, az eredeti sjasmplus-ra készült.
# Ha a kettő ugyanarra a címre ugyanazokat a byte-okat adja, az időzítés is
# ugyanaz.
#
# Hogyan:
#   1. A lefordított TRSE program szimbólumfájljából (.sym) kiolvassa a
#      tn_cmd és a tn_end címke címét.
#   2. A sjasmplus pontosan erre a címre fordítja a tests/ref/tvcnet_l0_ref.inc-t.
#   3. A tn_cmd és a tn_end közötti byte-oknak pontosan egyezniük kell.
#
# Használat: tests/compare_l0.sh <program.bin> [sjasmplus]
#   <program.bin>: egy TRSE-vel fordított program, ami a unitot használja (a
#                  .sym fájlja mellette van); a TRSE TVC programok 19EFh-ra töltődnek.
set -euo pipefail
bin=$(realpath "$1")
sjasmplus=${2:-${SJASMPLUS:-$HOME/freeTVC/.tools/sjasmplus-1.24.0-build/sjasmplus}}
sym=${bin%.bin}.sym
here=$(cd "$(dirname "$0")" && pwd)
load=$((0x19EF))

# A .sym sorai így néznek ki:  al  $1a06 .tn_cmd
addr() { sed -n "s/^al  \\\$\\([0-9a-fA-F]*\\) \\.$1\$/\\1/p" "$sym"; }
start=$((0x$(addr tn_cmd)))
end=$((0x$(addr tn_end)))

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat >"$work/ref.asm" <<EOF
        DEVICE ZXSPECTRUM48
        org $start
        include "$here/ref/tvcnet_l0_ref.inc"
        SAVEBIN "$work/ref.bin", $start, \$ - $start
EOF
"$sjasmplus" --nologo --sym="$work/ref.sym" "$work/ref.asm" >"$work/ref.log" 2>&1 || { cat "$work/ref.log"; exit 1; }

# A referenciának ugyanott kell végződnie, különben más a hosszuk.
ref_end=$((0x$(sed -n 's/^tn_end: EQU 0x0000\([0-9A-F]*\)$/\1/p' "$work/ref.sym")))
if [[ $ref_end -ne $end ]]; then
    printf 'L0: HIBA: a tn_end a unitban %04X-nél, a referenciában %04X-nél van\n' "$end" "$ref_end"
    exit 1
fi

dd if="$bin" of="$work/unit.bin" bs=1 skip=$((start - load)) count=$((end - start)) status=none
if cmp -s "$work/unit.bin" "$work/ref.bin"; then
    printf 'L0: rendben, %d byte %04X és %04X között ugyanaz, mint a referencia\n' $((end - start)) "$start" "$end"
else
    printf 'L0: HIBA: eltérnek a byte-ok (eltolás %04X-től, unit, referencia):\n' "$start"
    cmp -l "$work/unit.bin" "$work/ref.bin" | head -20
    exit 1
fi
