#!/bin/sh
# Renders the listening pack on the harness music signal: for every effect (or the ones named), 48 kHz, 8 s, 32-bit float stereo WAV.
#   sh harness/listen_pack.sh OUTDIR [effect ...]          e.g.  sh harness/listen_pack.sh /tmp/pack echo
# Files per effect: <effect>-centre.wav (colour 0.5), -min (0), -max (1), -sweep (colour 0 -> 1 -> 0 over the clip, 4 s per leg),
# -sweep-slow (one slow leg 0 -> 1 through the centre over the whole clip), -param-min and -param-max (param 0 and 1, colour 0.8).
# Plus music-dry.wav and README.md. Set CFX_COMMIT to the commit being rendered (it goes into the README). Builds cfx_render with gcc
# into a temp directory: run it on a build host, never on the Mac.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
[ $# -ge 1 ] || { echo "usage: listen_pack.sh OUTDIR [effect ...]" >&2; exit 2; }
out=$1; shift
mkdir -p "$out"
tmp=$(mktemp -d /tmp/cfx-pack-XXXXXX)
trap 'rm -rf "$tmp"' EXIT
[ -n "${CFX_RENDER_BIN:-}" ] || CC=${CC:-gcc} OUT="$tmp" sh "$here/build.sh" cfx_render >/dev/null
R="$tmp/cfx_render"
[ -z "${CFX_RENDER_BIN:-}" ] || R=$CFX_RENDER_BIN   # test hook: use this renderer instead of the built one
if [ $# -gt 0 ]; then
    effects="$*"
else
    # no pipeline: the status of "R --list | grep" would be grep's
    "$R" --list > "$tmp/list.txt" || { echo "listen_pack: '$R --list' failed" >&2; exit 1; }
    effects=$(grep -v '^_\|^none$' "$tmp/list.txt" || true)
    [ -n "$effects" ] || { echo "listen_pack: the renderer lists no effects" >&2; exit 1; }
fi
commit=${CFX_COMMIT:-unknown}
COMMON="--rate 48000 --channels 2 --gen music --duration 8 --block 512 --format float32 --quiet"
$R --effect none $COMMON --out "$out/music-dry.wav"
[ -s "$out/music-dry.wav" ] || { echo "listen_pack: music-dry.wav is missing or empty" >&2; exit 1; }
{
cat <<MD
# ColorFX listening pack

Source: harness commit \`$commit\`. All files: 48 kHz, 8 s, 32-bit float stereo WAV (so no file is clipped: several effects have no output limiter and go above 0 dBFS at their extremes, for example Echo and Dub Echo at min or max, Filter and Sweep at max with high resonance, Reverb at max: turn the volume down before playing the min, max and param files; the effects' true levels are kept), rendered by \`harness/listen_pack.sh\` from the
deterministic \`cfx_music\` signal (124 BPM house/techno, peak -3 dBFS, RMS -14 dBFS, a sparse breakdown from about 3.9 s to 6.8 s so
tails and gates are audible). Block size 512; every other control stays at its default (0.5, hold off).

- \`music-dry.wav\`: the unprocessed signal.

| file | what it is | parameters |
| --- | --- | --- |
MD
for e in $effects; do
cat <<MD
| \`$e-centre.wav\` | $e at the neutral centre | color 0.5 |
| \`$e-min.wav\` | $e at the minimum colour | color 0 |
| \`$e-max.wav\` | $e at the maximum colour | color 1 |
| \`$e-sweep.wav\` | colour swept 0 -> 1 -> 0 over the clip (4 s per leg), crossing the centre at 2 s and 6 s | color ramp 0@0, 1@4, 0@8 |
| \`$e-sweep-slow.wav\` | one slow leg through the centre | color ramp 0@0, 1@8 |
| \`$e-param-min.wav\` | second control at the minimum | color 0.8, param 0 |
| \`$e-param-max.wav\` | second control at the maximum | color 0.8, param 1 |
MD
done
} > "$out/README.md"
for e in $effects; do
    $R --effect "$e" $COMMON --set color=0.5 --out "$out/$e-centre.wav"
    $R --effect "$e" $COMMON --set color=0 --out "$out/$e-min.wav"
    $R --effect "$e" $COMMON --set color=1 --out "$out/$e-max.wav"
    $R --effect "$e" $COMMON --auto "color:ramp:0@0,1@4,0@8" --out "$out/$e-sweep.wav"
    $R --effect "$e" $COMMON --auto "color:ramp:0@0,1@8" --out "$out/$e-sweep-slow.wav"
    $R --effect "$e" $COMMON --set color=0.8 --set param=0 --out "$out/$e-param-min.wav"
    $R --effect "$e" $COMMON --set color=0.8 --set param=1 --out "$out/$e-param-max.wav"
    for f in centre min max sweep sweep-slow param-min param-max; do
        [ -s "$out/$e-$f.wav" ] || { echo "listen_pack: $e-$f.wav is missing or empty" >&2; exit 1; }
    done
    echo "rendered $e"
done
n=$(ls "$out" | wc -l | tr -d ' ')
echo "pack: $out ($n files)"
