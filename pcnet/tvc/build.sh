#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Lefordítja a PCnet TVC programot TRSE-vel: pcnet.ras -> pcnet.cas (és .bin).
# A pcnet.cas TVC-n (NanoSD-ről vagy magnóról) LOAD-dal betölthető, RUN-nal indítható.
#
# A TRSE Z80 utólagos optimalizálója (a TRSE beállításokban a "post_optimize")
# egy ekkora programnál összeomolhat: a sorait egy QVector-ban tartja, és az
# előző sorra mutató pointere a vektor átméretezése után érvénytelen lesz
# (source/Compiler/optimiser/postoptimizerz80.cpp, prevLine). Hogy éppen
# összeomlik-e, a kód hosszán múlik, egy új megjegyzés is eldöntheti. Ezért a
# PCnet nélküle fordul: a TRSE beállítások egy ideiglenes másolatával, amiben
# post_optimize = 0. Az eredeti beállításokhoz a szkript nem nyúl.
#
# Használat: pcnet/tvc/build.sh
#   TRSE=<a trse program>              alapból ~/trse-src/TRSE/trse
#   TRSE_SETTINGS=<a TRSE trse.ini-je>  alapból ~/.local/share/TRSE/trse.ini
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
trse=${TRSE:-$HOME/trse-src/TRSE/trse}
settings=${TRSE_SETTINGS:-$HOME/.local/share/TRSE/trse.ini}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [[ ! -f $settings ]]; then
    echo "build.sh: nincs meg a TRSE beállítás fájl: $settings (TRSE_SETTINGS=...)" >&2
    exit 1
fi
grep -v '^post_optimize' "$settings" >"$tmp/trse.ini" || true
echo "post_optimize = 0" >>"$tmp/trse.ini"

rm -f "$here/pcnet.bin" "$here/pcnet.cas"
# A TRSE a unitokat a futtatás mappájához képest keresi, ezért innen fut.
log=$(cd "$here" && QT_QPA_PLATFORM=offscreen "$trse" -cli op=project settings="$tmp/trse.ini" \
    project="$here/pcnet.trse" input_file="$here/pcnet.ras" 2>&1) || true
if [[ -f "$here/pcnet.bin" && -f "$here/pcnet.cas" ]] && ! grep -q -i "error" <<<"$log"; then
    echo "pcnet: rendben ($(stat -c %s "$here/pcnet.cas") byte)"
else
    echo "pcnet: HIBA"
    echo "$log"
    exit 1
fi
