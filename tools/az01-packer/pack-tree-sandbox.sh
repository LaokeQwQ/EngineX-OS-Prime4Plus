#!/bin/bash
# What the real official Engine is handed for its screens: every file of every resource tree, with its bytes' sum and time stamp, behind
# the UI hook. For a change of how the packs stand on the disk (pack_delta.py): two sides must give the same list, in every language
# and performance mode, with and without a Mod's file, from the loose files and from the hook's index (.pack.bin).
#
#   pack-tree-sandbox.sh <new work directory> <stock Update.img> <hook A.so> <packs A> <hook B.so> <packs B> [language ...]
#
# packs: a directory as it stands in /data/enginex/ui (en, es, shared ...). Native ARM build host, root; no network, "/" read-only,
# /data in memory. Every start ends where Engine's main() would begin.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
W=$(realpath -m "${1:?new work directory}")
if [ "${2:-}" != --inner ]; then
    [ $# -ge 6 ] || { sed -n 2,13p "$0"; exit 2; }
    [ ! -e "$W" ] || { echo "$W exists" >&2; exit 2; }
    mkdir -p "$W/a" "$W/b" "$W/root" "$W/lists"
    img=$2 hook_a=$3 packs_a=$4 hook_b=$5 packs_b=$6
    shift 6
    printf '%s\n' "${@:-en zh-Hans zh-Hant es}" | tr ' ' '\n' > "$W/languages"
    python3 -I - "$HERE" "$img" "$W/raw" <<'PY'
import sys
sys.path.insert(0, sys.argv[1])
from pathlib import Path
img, out = sys.argv[2:4]
import az0x_packer as az
try:
    rec = [r for r in az.parse_header(open(img, 'rb').read(az.HEADER_SIZE))['records'] if r['name'] == 'rootfs'][0]
except Exception:   # a first-generation image
    import az01_packer
    Path(out).write_bytes(az01_packer.Image(Path(img).read_bytes()).payload('rootfs'))
else:
    with open(img, 'rb') as f:
        f.seek(rec['offset'])
        Path(out).write_bytes(f.read(rec['size']))
PY
    case $(head -c 4 "$W/raw" | od -An -tx1 | tr -d ' ') in
        fd377a58) xz -dc "$W/raw" > "$W/rootfs.ext" ;;
        28b52ffd) zstd -dcq "$W/raw" > "$W/rootfs.ext" ;;
        *) mv "$W/raw" "$W/rootfs.ext" ;;
    esac
    rm -f "$W/raw"
    cross=
    ! file -b "$hook_a" | grep -q '32-bit' || cross=arm-linux-gnueabihf-
    "${cross}gcc" -O2 -Wall -shared -fPIC -o "$W/qrc_list.so" "$HERE/../ui-mod/qrc_list.c" -ldl
    gcc -O2 -w -I"$HERE/../ui-mod" -o "$W/index" "$HERE/../ui-mod/pack_index.c" -ldl -lpthread -lm
    cp "$hook_a" "$W/a/libengine-ui-hook.so"; cp "$hook_b" "$W/b/libengine-ui-hook.so"
    cp -a "$packs_a" "$W/a/packs"; cp -a "$packs_b" "$W/b/packs"
    exec unshare -m -n -p --fork --kill-child bash "$0" "$W" --inner
fi

mount --make-rprivate /
R=$W/root
mount -o loop,ro "$W/rootfs.ext" "$R"
mount -t proc proc "$R/proc"
for d in tmp run dev data; do mount -t tmpfs -o size=700m tmpfs "$R/$d"; done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done
mkdir -p "$R/dev/shm" "$R/data/t" "$R/data/enginex/ui"
cp "$W/qrc_list.so" "$R/data/t/"
UI=$R/data/enginex/ui
mod=Skins/Embedded/Views/BrowseView/Components/TrackList.qml   # a file of the pack; and one the pack does not have
mod2=Skins/Common/Items/QmlWarnings.qml
bad=0 starts=0
start() { # <side> <name of the list>
    rm -f "$R/data/t/list"
    timeout 60 chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin HOME=/tmp QT_QPA_PLATFORM=offscreen QRC_LIST=/data/t/list QRC_LIST_STOP=1 \
        LD_PRELOAD="/data/t/$1/libengine-ui-hook.so /data/t/qrc_list.so" /usr/Engine/Engine > "$W/lists/$2.log" 2>&1 < /dev/null || :
    mv "$R/data/t/list" "$W/lists/$2"
    starts=$((starts + 1))
}
for side in a b; do
    mkdir -p "$R/data/t/$side"; cp "$W/$side/libengine-ui-hook.so" "$R/data/t/$side/"
done
for indexed in loose index; do
    for side in a b; do
        if [ $indexed = index ]; then
            while read -r lang; do
                "$W/index" "$W/$side/packs/$lang"
                [ ! -d "$W/$side/packs/$lang-ultra" ] || "$W/index" "$W/$side/packs/$lang-ultra"
            done < "$W/languages"
        fi
    done
    for side in a b; do
        rm -rf "$UI/packs"; cp -a "$W/$side/packs" "$UI/packs"
        while read -r lang; do
            for mode in standard minimal ultra; do
                printf 'lang=%s\nperformance_mode=%s\n' "$lang" "$mode" > "$UI/settings.conf"
                for with in plain mod; do
                    rm -rf "$UI/mods-overlay"
                    if [ $with = mod ]; then
                        mkdir -p "$UI/mods-overlay/${mod%/*}" "$UI/mods-overlay/${mod2%/*}"
                        echo 'Item { objectName: "a Mod" }' > "$UI/mods-overlay/$mod"
                        echo 'Item { objectName: "a Mod, too" }' > "$UI/mods-overlay/$mod2"
                    fi
                    start "$side" "$side-$lang-$mode-$with-$indexed"
                done
            done
        done < "$W/languages"
    done
done
while read -r lang; do
    for mode in standard minimal ultra; do for with in plain mod; do for indexed in loose index; do
        n=$lang-$mode-$with-$indexed
        files=$(sed -n 's/.*engine-ui-hook: .*packs.*: \([0-9]*\) files.*/\1/p' "$W/lists/b-$n.log" | awk '{s += $1} END {print s + 0}')
        if [ -s "$W/lists/a-$n" ] && [ "$files" -gt 0 ] && cmp -s "$W/lists/a-$n" "$W/lists/b-$n"; then
            echo "same  $n: $(wc -l < "$W/lists/b-$n") files, $files of them ours$(grep -q pack-bin "$W/lists/b-$n.log" && echo ', from the index')"
        else
            echo "DIFFERENT  $n"; bad=1
        fi
    done; done; done
    # The comparison can only mean something when a Mod, the mode and the index change what is seen.
    for pair in "standard-plain-loose standard-mod-loose" "standard-plain-loose minimal-plain-loose" "standard-plain-loose ultra-plain-loose"; do
        set -- $pair
        ! cmp -s "$W/lists/b-$lang-$1" "$W/lists/b-$lang-$2" || { echo "BLIND: $lang $1 and $2 are the same"; bad=1; }
    done
    grep -q pack-bin "$W/lists/b-$lang-standard-plain-index.log" || { echo "BLIND: $lang never came from the index"; bad=1; }
done < "$W/languages"
[ "$(cd "$W/lists" && sha256sum b-*-standard-plain-loose | cut -c1-64 | sort -u | wc -l)" = "$(wc -l < "$W/languages")" ] || { echo "BLIND: two languages gave the same files"; bad=1; }
echo "$starts starts"
exit $bad
