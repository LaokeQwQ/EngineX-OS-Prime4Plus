#!/bin/sh
# Cross-architecture check: builds cfx_render natively and for armhf (-ffp-contract=off both), renders a standard scenario set for
# every effect of the registry (plus the harness test effect) and compares the output hashes, printing which effects agree bit for bit.
#   sh harness/run_xarch.sh [effect ...]        (needs gcc and arm-linux-gnueabihf-gcc on the build host)
# Exit 0 only when every scenario of every effect rendered on both architectures with exit status 0, printed exactly one hash line
# and the two lines are identical. Exit 1 on any renderer failure, missing or malformed output, or difference (XARCH_SOFT=1 makes
# a pure hash difference non-fatal; a renderer failure or malformed output is always fatal). The renderer's own exit status is taken
# before any parsing (no pipeline: a pipeline's status would be that of its last command).
# Valid output of cfx_render --quiet --hash (see its printf of "hash=%016llx frames=%zu channels=%u rate=%u"): one line
#   hash=<exactly 16 lowercase hex digits> frames=<digits> channels=<digits> rate=<digits>
# Test hooks: XARCH_NATIVE_BIN / XARCH_ARM_BIN use the given renderer instead of building one (tests/test_xarch.sh).
# Scenarios: S1 48 kHz stereo music, 225-frame blocks, colour ramp through the centre, hold, parameters, a reset, 2 s tail;
#            S2 44.1 kHz mono sweep, 64-frame blocks, steps on colour and param, a rate switch to 48 kHz at 3 s;
#            S3 96 kHz stereo noise, 1000-frame blocks, colour at the minimum, param at the maximum, feedback and time high, a reset in the tail.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
OUT=${OUT:-/tmp/cfx-xarch-$$}
ARM_CC=${ARM_CC:-arm-linux-gnueabihf-gcc}
ARM_EXTRA="-mthumb -march=armv7-a -mfpu=neon -mfloat-abi=hard"
mkdir -p "$OUT"
trap 'rm -rf "$OUT"' EXIT
N=${XARCH_NATIVE_BIN:-}; A=${XARCH_ARM_BIN:-}
if [ -z "$N" ]; then
    CC=${NATIVE_CC:-gcc} EXTRA= OUT="$OUT/native" sh "$here/build.sh" cfx_render >/dev/null
    N="$OUT/native/cfx_render"
fi
if [ -z "$A" ]; then
    CC="$ARM_CC" EXTRA="$ARM_EXTRA" OUT="$OUT/armhf" sh "$here/build.sh" cfx_render >/dev/null
    A="$OUT/armhf/cfx_render"
fi
if [ $# -gt 0 ]; then
    effects="$*"
else
    "$N" --list > "$OUT/list.txt" || { echo "run_xarch: '$N --list' failed" >&2; exit 1; }
    effects=$(grep -v '^none$' "$OUT/list.txt" || true)
    [ -n "$effects" ] || { echo "run_xarch: the renderer lists no effects" >&2; exit 1; }
fi

render_scen() { # render_scen <binary> <effect> <n>: the renderer is the last command, so its status is the function's
    b=$1; e=$2
    case $3 in
    1) "$b" --quiet --hash --effect "$e" --gen music --rate 48000 --channels 2 --duration 8 --tail 2 --block 225 \
           --set color=0.8 --set param=0.7 --set time=0.6 --set feedback=0.6 \
           --auto "color:ramp:0.5@0,0@2,1@5,0.5@7.5; hold:1@3,0@4" --reset-at 6.5 ;;
    2) "$b" --quiet --hash --effect "$e" --gen sweep --rate 44100 --channels 1 --duration 5 --tail 1 --block 64 \
           --auto "color:0.2@0,0.5@1,0.9@2,0.1@4; param:0.3@0.5,0.9@3.5" --rate-switch 3.0:48000 ;;
    3) "$b" --quiet --hash --effect "$e" --gen noise:0.3 --rate 96000 --channels 2 --duration 3 --tail 2 --block 1000 \
           --set color=0 --set param=1 --set time=0.9 --set feedback=0.9 --reset-at 4.2 ;;
    *) echo "run_xarch: unknown scenario $3" >&2; return 2 ;;
    esac
}

# get_line <binary> <effect> <n> <label>: renders, checks the exit status first, then the output; sets LINE (the one valid line)
# and returns 0, or sets WHY and returns 1.
get_line() {
    LINE=; WHY=
    if out=$(render_scen "$1" "$2" "$3" 2>"$OUT/err.txt"); then rc=0; else rc=$?; fi
    if [ "$rc" -ne 0 ]; then
        WHY="$4 renderer exit status $rc ($(head -n 1 "$OUT/err.txt" 2>/dev/null | cut -c1-120))"
        return 1
    fi
    case $out in
    '') WHY="$4 renderer printed no output"; return 1 ;;
    *'
'*) WHY="$4 renderer printed more than one line"; return 1 ;;
    esac
    if ! printf '%s\n' "$out" | grep -Eq '^hash=[0-9a-f]{16} frames=[0-9]+ channels=[0-9]+ rate=[0-9]+$'; then
        WHY="$4 malformed output '$(printf '%s' "$out" | cut -c1-80)'"
        return 1
    fi
    LINE=$out
}

bad=0; broken=0; total=0
: > "$OUT/diffs.txt"
printf '%-12s %-9s %-9s %-9s\n' effect S1 S2 S3
for e in $effects; do
    row=""
    for s in 1 2 3; do
        total=$((total + 1))
        ok=1
        get_line "$N" "$e" $s native || { ok=0; echo "  $e S$s: $WHY" >> "$OUT/diffs.txt"; }
        ln=$LINE
        get_line "$A" "$e" $s armhf || { ok=0; echo "  $e S$s: $WHY" >> "$OUT/diffs.txt"; }
        la=$LINE
        if [ "$ok" = 0 ]; then
            r=ERR; bad=$((bad + 1)); broken=$((broken + 1))
        elif [ "$ln" = "$la" ]; then
            r=MATCH
        else
            r=DIFF; bad=$((bad + 1)); echo "  $e S$s: native=$ln armhf=$la" >> "$OUT/diffs.txt"
        fi
        row="$row $(printf '%-9s' $r)"
    done
    printf '%-12s%s\n' "$e" "$row"
done
echo "$((total - bad)) of $total scenario renders agree bit for bit between native and armhf"
[ ! -s "$OUT/diffs.txt" ] || cat "$OUT/diffs.txt"
if [ "$broken" -ne 0 ]; then echo "run_xarch: FAILED: $broken scenario render(s) failed or printed invalid output"; exit 1; fi
if [ "$bad" -ne 0 ]; then
    echo "run_xarch: FAILED: $bad scenario render(s) differ"
    [ "${XARCH_SOFT:-0}" = 1 ] || exit 1
fi
exit 0
