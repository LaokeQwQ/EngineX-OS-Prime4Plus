#!/bin/sh
# Negative and positive tests of run_xarch.sh and listen_pack.sh (the "wrong command's exit status" and "accepts empty output" findings).
# BIN = directory with the built cfx_render (run_harness_tests.sh sets it). run_xarch.sh is driven through its XARCH_NATIVE_BIN /
# XARCH_ARM_BIN hooks with small wrapper renderers, so no armhf compiler is needed. Must run under /bin/sh (dash).
set -u
BIN=${BIN:?set BIN to the directory with the built harness tools}
HERE=$(cd "$(dirname "$0")" && pwd)
R="$BIN/cfx_render"
T=$(mktemp -d /tmp/cfx-txarch-XXXXXX)
trap 'rm -rf "$T"' EXIT
fail=0; n=0
ok() { n=$((n+1)); if [ "$1" != 0 ]; then echo "FAIL: $2"; fail=$((fail+1)); fi; }

# wrap NAME BODY: a fake renderer; "$REAL" is the real cfx_render, "$@" its arguments.
wrap() { printf '#!/bin/sh\nREAL=%s\n%s\n' "$R" "$2" > "$T/$1"; chmod +x "$T/$1"; }
wrap real 'exec "$REAL" "$@"'
# fails (exit 7) after printing a plausible hash: the status must still be honoured
wrap failprint '"$REAL" "$@"; exit 7'
wrap failsilent 'echo "boom" >&2; exit 7'
wrap empty 'exit 0'
wrap malformed_short 'echo "hash=abc123 frames=1 channels=1 rate=1"'
wrap malformed_upper 'echo "hash=0123456789ABCDEF frames=1 channels=1 rate=1"'
wrap malformed_long 'echo "hash=0123456789abcdef0 frames=1 channels=1 rate=1"'
wrap malformed_text 'echo "error: something"'
wrap two_lines '"$REAL" "$@"; echo "hash=0123456789abcdef frames=1 channels=1 rate=1"'
wrap fixed 'echo "hash=0123456789abcdef frames=1 channels=1 rate=1"'
wrap other 'echo "hash=fedcba9876543210 frames=1 channels=1 rate=1"'
# fails only for effect "echo" (second renderer) but succeeds for others
wrap failecho 'for a in "$@"; do [ "$a" = echo ] && exit 9; done; exec "$REAL" "$@"'

# xa NATIVE ARM [effects...]: runs run_xarch.sh, output to $T/xa.out, status in $rc
xa() {
  nb=$1; ab=$2; shift 2
  XARCH_NATIVE_BIN="$T/$nb" XARCH_ARM_BIN="$T/$ab" OUT="$T/xo" sh "$HERE/run_xarch.sh" "$@" > "$T/xa.out" 2>&1 && rc=0 || rc=$?
}

# positive: the same real renderer on both sides agrees, exit 0
xa real real _test none; [ $rc = 0 ]; ok $? "positive case: exit $rc"
grep -q '^9 of 9\|^6 of 6' "$T/xa.out"; ok $? "positive case: summary line missing"
# (two effects x three scenarios = 6)
# 1. unknown effect name: both renderers print an error and exit 2: must fail and name the effect and scenario
xa real real nosuchfx; [ $rc != 0 ]; ok $? "unknown effect accepted (exit $rc)"
grep -q 'nosuchfx S1' "$T/xa.out" && grep -q 'exit status 2' "$T/xa.out"; ok $? "unknown effect: message does not name effect, scenario and status"
grep -q '0 of 3' "$T/xa.out"; ok $? "unknown effect: summary still claims agreement"
# 2. renderer fails on one architecture only (status 7, even after printing a good hash)
xa real failprint _test; [ $rc != 0 ]; ok $? "armhf-only failure accepted (exit $rc)"
grep -q '_test S1: armhf renderer exit status 7' "$T/xa.out"; ok $? "armhf-only failure: message"
xa failsilent real _test; [ $rc != 0 ]; ok $? "native-only failure accepted (exit $rc)"
grep -q '_test S1: native renderer exit status 7' "$T/xa.out"; ok $? "native-only failure: message"
xa failecho real _test echo; [ $rc != 0 ]; ok $? "failure on one effect accepted (exit $rc)"
grep -q 'echo S1: native renderer exit status 9' "$T/xa.out"; ok $? "per-effect failure: message"
# XARCH_SOFT must not hide a renderer failure
XARCH_SOFT=1 xa real failprint _test; [ $rc != 0 ]; ok $? "XARCH_SOFT hid a renderer failure"
# 3. empty output with status 0, on both sides: equal EMPTY outputs must not count as agreement
xa empty empty _test; [ $rc != 0 ]; ok $? "equal empty outputs accepted (exit $rc)"
grep -q 'printed no output' "$T/xa.out"; ok $? "empty output: message"
xa empty real _test; [ $rc != 0 ]; ok $? "empty native output accepted"
xa real empty _test; [ $rc != 0 ]; ok $? "empty armhf output accepted"
# 4. malformed hash lines, equal on both sides (width, case, text, extra line)
for m in malformed_short malformed_upper malformed_long malformed_text two_lines; do
  xa $m $m _test; [ $rc != 0 ]; ok $? "$m accepted (exit $rc)"
  grep -q 'malformed output\|more than one line' "$T/xa.out"; ok $? "$m: message"
done
# 5. real hash difference: exit 1; XARCH_SOFT=1 makes only a pure difference non-fatal
xa fixed other _test; [ $rc = 1 ]; ok $? "hash difference exit $rc"
grep -q '_test S1: native=hash=0123456789abcdef' "$T/xa.out"; ok $? "hash difference: message"
XARCH_SOFT=1 xa fixed other _test; [ $rc = 0 ]; ok $? "XARCH_SOFT with a pure difference exit $rc"
xa fixed fixed _test; [ $rc = 0 ]; ok $? "identical well-formed lines rejected (exit $rc)"
# 6. a failing --list (no effect names given) must stop the run, not render nothing and agree
wrap nolist 'case " $* " in *" --list "*) echo oops >&2; exit 5;; esac; exec "$REAL" "$@"'
xa nolist real; [ $rc != 0 ]; ok $? "failing --list accepted (exit $rc)"
wrap emptylist 'case " $* " in *" --list "*) exit 0;; esac; exec "$REAL" "$@"'
xa emptylist real; [ $rc != 0 ]; ok $? "empty --list accepted (exit $rc)"

# listen_pack.sh: a failing or empty --list, and a renderer that "succeeds" without writing files
CFX_RENDER_BIN="$T/nolist" sh "$HERE/listen_pack.sh" "$T/p1" > "$T/lp.out" 2>&1 && rc=0 || rc=$?; [ $rc != 0 ]; ok $? "listen_pack: failing --list accepted"
CFX_RENDER_BIN="$T/emptylist" sh "$HERE/listen_pack.sh" "$T/p2" > "$T/lp.out" 2>&1 && rc=0 || rc=$?; [ $rc != 0 ]; ok $? "listen_pack: empty --list accepted"
CFX_RENDER_BIN="$T/empty" sh "$HERE/listen_pack.sh" "$T/p3" _test > "$T/lp.out" 2>&1 && rc=0 || rc=$?; [ $rc != 0 ]; ok $? "listen_pack: renderer without output files accepted"
CFX_RENDER_BIN="$T/failsilent" sh "$HERE/listen_pack.sh" "$T/p4" _test > "$T/lp.out" 2>&1 && rc=0 || rc=$?; [ $rc != 0 ]; ok $? "listen_pack: failing renderer accepted"
CFX_RENDER_BIN="$T/real" sh "$HERE/listen_pack.sh" "$T/p5" _test > "$T/lp.out" 2>&1 && rc=0 || rc=$?; [ $rc = 0 ] && [ -s "$T/p5/_test-sweep.wav" ]; ok $? "listen_pack positive case (exit $rc)"

echo "test_xarch.sh: $((n-fail))/$n checks passed"
[ $fail -eq 0 ]
