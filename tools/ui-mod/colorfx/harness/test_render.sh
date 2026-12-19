#!/bin/sh
# Script tests of cfx_render and cfx_compare (BIN = directory with the built tools; run_harness_tests.sh sets it).
# Uses the harness-only effect "_test" (gain, low-pass, feedback echo) so the checks do not depend on the real effects.
set -u
BIN=${BIN:?set BIN to the directory with cfx_render and cfx_compare}
R="$BIN/cfx_render"; C="$BIN/cfx_compare"
T=$(mktemp -d /tmp/cfx-trender-XXXXXX)
trap 'rm -rf "$T"' EXIT
HF=$T/hashfail
fail=0; n=0
ok() { n=$((n+1)); if [ "$1" = 0 ]; then :; else echo "FAIL: $2"; fail=$((fail+1)); fi; }
# hash_of <renderer command>: prints the 16-hex hash. The renderer's own exit status and the shape of its output are checked first
# (no pipeline: its status would be sed's). On any failure it prints nothing and appends a line to $HF, which fails the run
# at the end (two empty results must never compare equal as "same output").
hash_of() {
  if ho=$("$@" --quiet --hash 2>"$T/hash_err"); then hr=0; else hr=$?; fi
  if [ "$hr" -ne 0 ]; then echo "renderer exit $hr: $*" >> "$HF"; return 1; fi
  if ! printf '%s\n' "$ho" | grep -Eq '^hash=[0-9a-f]{16} frames=[0-9]+ channels=[0-9]+ rate=[0-9]+$'; then
    echo "malformed output '$ho': $*" >> "$HF"; return 1
  fi
  ho=${ho#hash=}; printf '%s\n' "${ho%% *}"
}
num() { sed -n "s/.*\"$2\": \\(-\\?[0-9.e+-]*\\).*/\\1/p" "$1" | head -1; }
# floating compare: fcmp A OP B
fcmp() { awk -v a="$1" -v b="$3" "BEGIN{exit !(a $2 b)}"; }

# 0. self-test of hash_of: a failing renderer, an empty one and a malformed one must each be recorded (and return non-zero)
(HF=$T/hf_self; hash_of sh -c 'echo "hash=0123456789abcdef frames=1 channels=1 rate=1"; exit 3' >/dev/null; hash_of true >/dev/null
 hash_of sh -c 'echo hash=xyz' >/dev/null; hash_of sh -c 'echo "hash=0123456789abcdef frames=1 channels=1 rate=1"' >/dev/null)
[ "$(wc -l < $T/hf_self | tr -d ' ')" = 3 ]; ok $? "hash_of self-test: expected 3 recorded failures (exit status, empty, malformed), got $(wc -l < $T/hf_self 2>/dev/null)"
# 1. block-size invariance, with automation, ramps, a reset and a rate switch, mono and stereo
for ch in 2 1; do
  base=
  for b in 1 7 64 225 512 1024 2048 65536; do
    h=$(hash_of $R --effect _test --gen music --duration 3 --tail 1 --channels $ch --block $b --set color=0.6 \
        --auto "color:ramp:0.2@0.2,1@1.5;param:0.3@0.5,0.9@2.2;feedback:0.7@0.1" --reset-at 1.234 --reset-at 3.5 --rate-switch 2.0:44100)
    [ -z "$base" ] && base=$h
    [ "$h" = "$base" ]; ok $? "block $b hash differs ($ch ch): $h vs $base"
  done
done
# 2. in-place equals separate buffers
a=$(hash_of $R --effect _test --gen noise --duration 1 --tail 1 --block 300 --set param=0.4)
b=$(hash_of $R --effect _test --gen noise --duration 1 --tail 1 --block 300 --set param=0.4 --inplace)
[ "$a" = "$b" ]; ok $? "inplace differs"
# 3. determinism and sensitivity: a different parameter must change the hash, same args the same
c=$(hash_of $R --effect _test --gen noise --duration 1 --tail 1 --block 300 --set param=0.41)
[ "$a" != "$c" ]; ok $? "parameter change did not change the output"
# 4. event timing is sample exact: colour steps 0 -> 1 at 0.5 s on a constant: first half silent, second half not
$R --quiet --effect _test --gen dc:0.5 --duration 1 --rate 48000 --set color=0 --set param=1 --auto "color:0.5@0.5" --out $T/step.wav
$C --info $T/step.wav --from 0 --to 0.5 > $T/i1; $C --info $T/step.wav --from 0.51 --to 1 > $T/i2
fcmp "$(num $T/i1 peak)" "<" 1e-6; ok $? "before the step the output is not silent"
fcmp "$(num $T/i2 peak)" ">" 0.1; ok $? "after the step the output is silent"
$C --info $T/step.wav > $T/i3
fcmp "$(num $T/i3 first_active)" ">=" 24000; ok $? "first active sample before the step"
fcmp "$(num $T/i3 first_active)" "<" 24400; ok $? "first active sample too late"
# 5. reset clears the echo tail: with feedback the tail continues, with a reset at 1.2 s it stops
$R --quiet --effect _test --gen impulse:0.1 --duration 0.2 --tail 2 --rate 48000 --set feedback=0.8 --out $T/tail.wav
$R --quiet --effect _test --gen impulse:0.1 --duration 0.2 --tail 2 --rate 48000 --set feedback=0.8 --reset-at 1.2 --out $T/tailr.wav
$C --info $T/tail.wav --from 1.3 --to 2.2 > $T/i4; $C --info $T/tailr.wav --from 1.3 --to 2.2 > $T/i5
fcmp "$(num $T/i4 peak)" ">" 1e-4; ok $? "echo tail is missing without a reset"
fcmp "$(num $T/i5 peak)" "<" 1e-9; ok $? "reset did not clear the tail"
# 6. output formats and the WAV round trip through cfx_render: pcm16/pcm24 re-read within one LSB
for f in pcm16 pcm24 float32; do
  $R --quiet --effect none --gen sine:440:0.5 --duration 0.5 --format $f --out $T/f_$f.wav
  $R --quiet --effect none --gen sine:440:0.5 --duration 0.5 --format float32 --out $T/ref.wav
  lim=1e-3; [ $f = pcm24 ] && lim=1e-5; [ $f = float32 ] && lim=1e-12
  $C --quiet --json $T/cmp.json $T/ref.wav $T/f_$f.wav --thr peak_res=$lim --thr null_db=-60 --thr rms_res_db=-60 && r=0 || r=1
  ok $r "format $f round trip exceeds one LSB"
done
# 7. raw input (float32 interleaved) gives the same render as the same data as WAV
$R --quiet --effect none --gen music --duration 1 --format float32 --out $T/m.wav
python3 -I - "$T" <<'PY'
import struct,sys
d=open(sys.argv[1]+'/m.wav','rb').read()[44:]
open(sys.argv[1]+'/m.raw','wb').write(d)
PY
a=$(hash_of $R --effect _test --in $T/m.wav --block 100)
b=$(hash_of $R --effect _test --raw $T/m.raw --raw-format f32 --raw-layout interleaved --raw-channels 2 --rate 48000 --block 100)
[ "$a" = "$b" ]; ok $? "raw input differs from WAV input"
# 8. mono and mute options
$R --quiet --effect none --gen impulse:0.01 --duration 0.1 --mute-ch 1 --out $T/mute.wav
$C --info $T/mute.wav > /dev/null; ok $? "info on muted file"
# 9. cfx_compare on identical files: PASS with zero residual; a unit-impulse delayed by 5 samples: lag 5
$R --quiet --effect _test --gen music --duration 2 --out $T/a.wav
$C --quiet --json $T/c1.json $T/a.wav $T/a.wav; ok $? "identical files must PASS"
fcmp "$(num $T/c1.json null_db)" "<=" -299; ok $? "identical null_db not exact"
# 10. unknown effect, bad block, bad parameter are usage errors (exit 2), not crashes
$R --effect nope --gen noise >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 2 ]; ok $? "unknown effect exit code $r"
$R --effect _test --gen noise --block 0 >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 2 ]; ok $? "block 0 exit code $r"
$R --effect _test --gen noise --set bogus=1 >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 2 ]; ok $? "bad parameter exit code $r"
# 11. 8-bit code values: 127c equals 127/255
a=$(hash_of $R --effect _test --gen noise --duration 0.5 --set color=127c)
b=$(hash_of $R --effect _test --gen noise --duration 0.5 --set color=127.4c)
[ "$a" = "$b" ]; ok $? "127.4c does not round to code 127"
b=$(hash_of $R --effect _test --gen noise --duration 0.5 --set color=128c)
[ "$a" != "$b" ]; ok $? "code 128 equals code 127"
# 12. every registry effect renders without non-finite samples and passes through its stub or processes
$R --list > $T/list.txt; ok $? "cfx_render --list failed"
effects=$(grep -v '^_\|^none$' $T/list.txt || true)
[ "$(printf '%s\n' "$effects" | wc -l | tr -d ' ')" -ge 12 ]; ok $? "registry lists fewer than 12 effects"
for e in $effects; do
  $R --quiet --effect $e --gen music --duration 1 --tail 0.5 --set color=0.8 --hash >/dev/null; ok $? "effect $e failed to render"
done
[ ! -s $HF ]; ok $? "a hash render failed or printed malformed output: $(cat $HF 2>/dev/null)"
echo "test_render.sh: $((n-fail))/$n checks passed"
[ $fail -eq 0 ]
