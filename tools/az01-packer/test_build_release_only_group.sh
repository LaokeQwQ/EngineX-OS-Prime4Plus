#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
mkdir -p "$TMP/bin" "$TMP/fw" "$TMP/qrc"
printf 'stock\n' > "$TMP/fw/SC5000-5.3.0-Update.img"
cp "$TMP/fw/SC5000-5.3.0-Update.img" "$TMP/fw/SC5000M-5.3.0-Update.img"
cp "$TMP/fw/SC5000-5.3.0-Update.img" "$TMP/fw/PRIMEGO-5.3.0-Update.img"
printf 'stock-prime4\n' > "$TMP/fw/PRIME4-5.3.0-Update.img"
cp "$TMP/fw/PRIME4-5.3.0-Update.img" "$TMP/fw/PRIME2-5.3.0-Update.img"
cp "$TMP/fw/PRIME4-5.3.0-Update.img" "$TMP/fw/MIXSTREAMPRO-5.3.0-Update.img"
printf 'stock-sc6000\n' > "$TMP/fw/SC6000-5.3.0-Update.img"
cp "$TMP/fw/SC6000-5.3.0-Update.img" "$TMP/fw/SC6000M-5.3.0-Update.img"
printf 'fsck\n' > "$TMP/fsck.hfsplus"
printf 'pages\n' > "$TMP/page-history.tar.xz"  # the screens of the released versions: a public build stops without them
export PAGE_HISTORY="$TMP/page-history.tar.xz"
chmod +x "$TMP/fsck.hfsplus"
cat > "$TMP/bin/go" <<'MOCK'
#!/usr/bin/env bash
set -eu
if [[ $* == *'build '* ]]; then
    out=
    while (($#)); do [[ $1 == -o ]] && { out=$2; shift 2; continue; }; shift; done
    : > "$out"
fi
MOCK
cat > "$TMP/bin/python3" <<'MOCK'
#!/usr/bin/env bash
set -eu
args=("$@")
last=${args[${#args[@]}-1]}
case " $* " in
    *build_packs.py*)
        for ((i=0; i<${#args[@]}; i++)); do if [[ ${args[i]} == --out ]]; then out=${args[i+1]}; fi; done
        mkdir -p "$out"
        printf 'packs\n' | gzip -c > "$out.tar.gz" ;;
    *' splash_tool.py '*|*'az01_packer.py '*)
        case " $* " in
            *' --png '*) for ((i=0; i<${#args[@]}; i++)); do if [[ ${args[i]} == --png ]]; then : > "${args[i+1]}"; fi; done ;;
            *' --bin '*) for ((i=0; i<${#args[@]}; i++)); do if [[ ${args[i]} == --bin ]]; then : > "${args[i+1]}"; fi; done ;;
            *' --output '*) for ((i=0; i<${#args[@]}; i++)); do if [[ ${args[i]} == --output ]]; then : > "${args[i+1]}"; fi; done ;;
            *) [[ $last == *.bin ]] && printf 'splash\n' > "$last" || printf '{}\n' ;;
        esac ;;
esac
MOCK
cat > "$TMP/bin/readelf" <<'MOCK'
#!/bin/sh
case "${1:-}" in
    -h) printf '  Class: ELF32\n  Machine: ARM\n' ;;
    -l) ;;
esac
MOCK
cat > "$TMP/bin/modinfo" <<'MOCK'
#!/bin/sh
if [ "${1:-}" = -F ] && [ "${2:-}" = name ]; then printf 'hfsplusx\n'; else printf '6.18.57-az01 SMP\n'; fi
MOCK
cat > "$TMP/bin/sh" <<'MOCK'
#!/usr/bin/env bash
set -eu
if [[ ${1:-} == tools/az01-packer/check-hfsplusx.sh ]]; then exit 0; fi
if [[ ${1:-} == tools/aacenc/build.sh ]]; then : > "$OUT"; exit 0; fi  # the SHOUTcast encoder front end
if [[ ${1:-} == tools/avdec/build.sh ]]; then : > "$OUT"; exit 0; fi  # the streaming audio decoder front end
if [[ ${1:-} == tools/dvs/build.sh ]]; then : > "$OUT"; exit 0; fi  # the DVS timecode decoder daemon
if [[ ${1:-} == tools/bootvid/build.sh ]]; then : > "$OUT"; exit 0; fi  # the static H.264 start-up video player
if [[ ${1:-} == tools/ui-mod/build.sh ]]; then printf 'fresh-ui-hook\n' > "$OUT"; printf 'ui-hook\n' >> "$HOOK_BUILD_LOG"; exit 0; fi
if [[ ${1:-} == tools/edisksd-hook/build.sh ]]; then printf 'fresh-edisksd-hook\n' > "$OUT"; printf 'edisksd-hook\n' >> "$HOOK_BUILD_LOG"; exit 0; fi
exec /bin/sh "$@"
MOCK
chmod +x "$TMP/bin"/*
none() { [[ -z $(find "$1" -maxdepth 1 -type f -name "$2") ]] || { echo "unexpected $2 in ${1##*/}" >&2; exit 1; }; }
OUT="$TMP/out"
export HOOK_BUILD_LOG="$TMP/hook-builds.log"
: > "$HOOK_BUILD_LOG"
(
    cd "$ROOT"
    PATH="$TMP/bin:$PATH" HOOK_BUILD_LOG="$HOOK_BUILD_LOG" QRC="$TMP/qrc" HFSPLUSX_KO="$TMP/fsck.hfsplus" APFS_FUSE="$TMP/fsck.hfsplus" ONLY_GROUP=SC5000 \
        /bin/sh tools/az01-packer/build-release.sh 5.3.0.5 "$TMP/fw" none "$TMP/fsck.hfsplus" "$OUT"
)
grep -qx 'ui-hook' "$HOOK_BUILD_LOG" || { echo "ONLY_GROUP=SC5000 did not rebuild libengine-ui-hook.so" >&2; exit 1; }
grep -qx 'edisksd-hook' "$HOOK_BUILD_LOG" || { echo "ONLY_GROUP=SC5000 did not rebuild libedisksd-hook.so" >&2; exit 1; }
mapfile -t images < <(find "$OUT" -maxdepth 1 -type f -name '*-Update.img' -printf '%f\n' | sort)
[[ ${#images[@]} -eq 3 ]] || { printf 'expected three SC5000 images, found %s\n' "${#images[@]}" >&2; exit 1; }
for image in "${images[@]}"; do [[ $image == SC5000-* || $image == Denon-SC5000-* || $image == SC5000M-* || $image == Denon-SC5000M-* || $image == PRIMEGO-* || $image == Denon-PRIME-GO-* ]] || { echo "unexpected image: $image" >&2; exit 1; }; done
none "$OUT" '*SC6000*'
none "$OUT" '*PRIME4*'
none "$OUT" '*Data-Bundle.tar.gz'
printf 'ONLY_GROUP=SC5000 emits only the SC5000 group images\n'

OUT_P4="$TMP/out-prime4"
(
    cd "$ROOT"
    PATH="$TMP/bin:$PATH" QRC="$TMP/qrc" HFSPLUSX_KO="$TMP/fsck.hfsplus" APFS_FUSE="$TMP/fsck.hfsplus" ONLY_GROUP=PRIME4 \
        /bin/sh tools/az01-packer/build-release.sh 5.3.0.5 "$TMP/fw" none "$TMP/fsck.hfsplus" "$OUT_P4"
)
mapfile -t p4_images < <(find "$OUT_P4" -maxdepth 1 -type f -name '*-Update.img' -printf '%f\n' | sort)
[[ ${#p4_images[@]} -eq 3 ]] || { printf 'expected three PRIME4 images, found %s\n' "${#p4_images[@]}" >&2; exit 1; }
for image in "${p4_images[@]}"; do [[ $image == PRIME4-* || $image == PRIME2-* || $image == MIXSTREAMPRO-* ]] || { echo "unexpected PRIME4 image: $image" >&2; exit 1; }; done
none "$OUT_P4" '*SC5000*'
none "$OUT_P4" '*SC6000*'
none "$OUT_P4" '*PRIMEGO*'
none "$OUT_P4" '*Data-Bundle.tar.gz'
printf 'ONLY_GROUP=PRIME4 emits only the PRIME4 group images\n'

OUT_S6="$TMP/out-sc6000"
(
    cd "$ROOT"
    PATH="$TMP/bin:$PATH" QRC="$TMP/qrc" HFSPLUSX_KO="$TMP/fsck.hfsplus" APFS_FUSE="$TMP/fsck.hfsplus" ONLY_GROUP=SC6000 \
        /bin/sh tools/az01-packer/build-release.sh 5.3.0.5 "$TMP/fw" none "$TMP/fsck.hfsplus" "$OUT_S6"
)
mapfile -t s6_images < <(find "$OUT_S6" -maxdepth 1 -type f -name '*-Update.img' -printf '%f\n' | sort)
[[ ${#s6_images[@]} -eq 2 ]] || { printf 'expected two SC6000 images, found %s\n' "${#s6_images[@]}" >&2; exit 1; }
for image in "${s6_images[@]}"; do [[ $image == SC6000-* || $image == SC6000M-* ]] || { echo "unexpected SC6000 image: $image" >&2; exit 1; }; done
none "$OUT_S6" '*SC5000*'
none "$OUT_S6" '*PRIME*'
none "$OUT_S6" '*Data-Bundle.tar.gz'
printf 'ONLY_GROUP=SC6000 emits only the SC6000 group images\n'

# Each group produces one of each helper, not just the first SC5000 variant.
for helper in ui-hook edisksd-hook; do
    [[ $(grep -cFx "$helper" "$HOOK_BUILD_LOG") == 3 ]] || { echo "missing or duplicate $helper build" >&2; exit 1; }
done

set +e
(
    cd "$ROOT"
    PATH="$TMP/bin:$PATH" QRC="$TMP/qrc" HFSPLUSX_KO="$TMP/fsck.hfsplus" APFS_FUSE="$TMP/fsck.hfsplus" ONLY_GROUP=SC9000 \
        /bin/sh tools/az01-packer/build-release.sh 5.3.0.5 "$TMP/fw" none "$TMP/fsck.hfsplus" "$TMP/out-bad"
) >/dev/null 2>&1
bad_rc=$?
set -e
[[ $bad_rc -eq 2 ]] || { printf 'expected invalid ONLY_GROUP to exit 2, got %s\n' "$bad_rc" >&2; exit 1; }
printf 'invalid ONLY_GROUP rejected with exit 2\n'

set +e
(
    cd "$ROOT"
    PATH="$TMP/bin:$PATH" QRC="$TMP/qrc" HFSPLUSX_KO="$TMP/fsck.hfsplus" APFS_FUSE="$TMP/fsck.hfsplus" ONLY_GROUP=SC5000 PAGE_HISTORY="$TMP/none" \
        /bin/sh tools/az01-packer/build-release.sh 5.3.0.5 "$TMP/fw" none "$TMP/fsck.hfsplus" "$TMP/out-nopages"
) >/dev/null 2>&1
rc=$?
set -e
[[ $rc -ne 0 && ! -e "$TMP/out-nopages/SHA256SUMS.txt" ]] || { printf 'a public build without the screens of the released versions went through\n' >&2; exit 1; }
printf 'a public build without the screens of the released versions stops\n'
