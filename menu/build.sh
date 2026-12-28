#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Lefordítja a TVCnet menüt TRSE-vel: menu.ras -> menu.cas (és .bin). A
# menu.cas a TVCnet firmware-be kerül (esp32s3/programs/MENU.CAS); a TVC-re a
# firmware BOOT betöltője hozza le.
#
# A PCnet-hez hasonlóan a TRSE utólagos optimalizálója (post_optimize) nélkül
# fordul, mert az a kód hosszától függően összeomolhat, és ilyenkor nem ad ki
# fájlt (lásd pcnet/tvc/build.sh). A TRSE beállításaiból egy ideiglenes
# másolatot használ, az eredetit nem változtatja meg.
#
# Használat: menu/build.sh [test]
#   test: a freeTVC-s teszthez fordít (menu_test.cas): a lista és a programok
#         a http://127.0.0.1:8085/ címről jönnek.
#   TRSE=<a trse program>               alapból ~/trse-src/TRSE/trse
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

name=menu
if [[ ${1:-} == test ]]; then
    name=menu_test
    python3 -I -c 'import sys; s = open(sys.argv[1]).read(); open(sys.argv[2], "w").write(s.replace(chr(34) + "127.0.0.1" + chr(34) + ", 47", chr(34) + "127.0.0.1" + chr(34) + ", 58, " + chr(34) + "8085" + chr(34) + ", 47"))' \
        "$here/menu.ras" "$here/menu_test.ras"
fi
rm -f "$here/$name.bin" "$here/$name.cas"
# A TRSE a unitokat a futtatás mappájához képest keresi, ezért innen fut.
log=$(cd "$here" && QT_QPA_PLATFORM=offscreen "$trse" -cli op=project settings="$tmp/trse.ini" \
    project="$here/menu.trse" input_file="$here/$name.ras" 2>&1) || true
if [[ -f "$here/$name.cas" ]] && ! grep -q -i "error" <<<"$log"; then
    echo "$name: rendben ($(stat -c %s "$here/$name.cas") byte)"
else
    echo "$name: HIBA"
    echo "$log"
    exit 1
fi
