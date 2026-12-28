#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Egy VVV program fordítása TRSE-vel, a TRSE utólagos optimalizálója nélkül
# (az ok: pcnet/tvc/build.sh).
#
# Használat: vvv/build.sh [forrás]     alapból tests/rajz.ras
#   TRSE, TRSE_SETTINGS: mint a menu/build.sh-ban
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
trse=${TRSE:-$HOME/trse-src/TRSE/trse}
settings=${TRSE_SETTINGS:-$HOME/.local/share/TRSE/trse.ini}
src=$(realpath "${1:-$here/tests/rajz.ras}")
base=${src%.ras}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
grep -v '^post_optimize' "$settings" >"$tmp/trse.ini" || true
echo "post_optimize = 0" >>"$tmp/trse.ini"
rm -f "$base.bin" "$base.cas"
# A TRSE a unitokat a futtatás mappájához képest keresi.
log=$(cd "$(dirname "$src")" && QT_QPA_PLATFORM=offscreen timeout 100 "$trse" -cli op=project \
    settings="$tmp/trse.ini" project="$here/vvv.trse" input_file="$src" 2>&1) || true
if [[ -f "$base.cas" ]] && ! grep -q -i "error" <<<"$log"; then
    if [[ $(basename "$base") == vvv ]]; then
        # A böngésző egy része az U3-ba kerül (tools/link.py).
        python3 "$here/tools/link.py" "$base" parse,style,layout,focus,pages,url,history
    else
        echo "$(basename "$base"): rendben ($(stat -c %s "$base.cas") byte)"
    fi
else
    echo "$(basename "$base"): HIBA"
    tail -12 <<<"$log"
    exit 1
fi
