#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
#
# Lefordítja a példaprogramokat TRSE-vel. Minden <név>.ras mellé <név>.cas
# kerül: ez TVC-n (vagy emulátorban) LOAD-dal betölthető és RUN-nal indítható.
#
# Használat: examples/build.sh   (TRSE=<a trse program>, alapból ~/trse-src/TRSE/trse)
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
trse=${TRSE:-$HOME/trse-src/TRSE/trse}
failed=0
for ras in "$here"/*.ras; do
    name=$(basename "$ras" .ras)
    rm -f "$here/$name.cas"
    # A TRSE a unitokat a futtatás mappájához képest keresi, ezért innen fut.
    log=$(cd "$here" && QT_QPA_PLATFORM=offscreen "$trse" -cli op=project project="$here/examples.trse" \
        input_file="$ras" 2>&1) || true
    if [[ -f "$here/$name.cas" ]] && ! grep -q -i "error" <<<"$log"; then
        echo "$name: rendben ($(stat -c %s "$here/$name.cas") byte)"
    else
        echo "$name: HIBA"
        echo "$log"
        failed=1
    fi
done
exit $failed
