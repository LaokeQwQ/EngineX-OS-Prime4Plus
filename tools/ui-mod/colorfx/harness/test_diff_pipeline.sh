#!/bin/sh
# End-to-end test of the differential pipeline on SYNTHETIC data: cfx_render + cfx_compare + cfx_diff.py.
# The reference is our own render of the harness test effect, perturbed: identical -> PASS with zero residual; delayed by 17
# samples -> latency 17 reported; a 0.9 gain error -> the expected -19.1 dB residual; a different parameter -> FAIL; a truncated
# tail -> tail FAIL; reset, automation and rate-switch cases match or fail as designed. Also checks the clean skip without a corpus,
# the COLORFX_REF_DIR route, the stimuli generator and that a wrong expectation makes the driver fail.
set -u
BIN=${BIN:?set BIN to the directory with the built harness tools}
HERE=$(cd "$(dirname "$0")" && pwd)
D="python3 -I $HERE/cfx_diff.py --bin $BIN"
T=$(mktemp -d /tmp/cfx-tdiff-XXXXXX)
trap 'rm -rf "$T"' EXIT
fail=0; n=0
ok() { n=$((n+1)); if [ "$1" != 0 ]; then echo "FAIL: $2"; fail=$((fail+1)); fi; }

$D --make-synthetic $T/corpus >/dev/null; ok $? "make-synthetic"
$D --corpus $T/corpus --out $T/report > $T/run.log 2>&1; rc=$?; ok $rc "synthetic corpus run (see below)"
[ $rc = 0 ] || tail -14 $T/run.log | sed 's/^/  | /'
[ -f $T/report/REPORT.md ] && [ -f $T/report/_test.md ] && [ -f $T/report/_test.json ]; ok $? "report files missing"
# the report carries what the specification demands
python3 -I - $T/report/_test.json <<'PY'
import json,sys
rows=json.load(open(sys.argv[1]))["rows"]
by={}
for r in rows: by.setdefault(r["case"],[]).append(r)
need=["effect","rate","block","corpus","input","result"]
bad=[]
for r in rows:
    for k in need:
        if k not in r: bad.append("row %s lacks %s"%(r["case"],k))
    m=r.get("metrics") or {}
    for k in ("lag_total","rms_res_dbfs","peak_res","tail_res","null_db","gain_db"):
        if k not in m: bad.append("%s lacks metric %s"%(r["case"],k))
def row(c): return by[c][0]
if row("delayed-17")["metrics"]["lag"]!=17: bad.append("delayed-17 lag %s"%row("delayed-17")["metrics"]["lag"])
if abs(row("gain-error")["metrics"]["null_db"]+19.08)>0.1: bad.append("gain-error null %s"%row("gain-error")["metrics"]["null_db"])
if row("identical")["metrics"]["peak_res"]!=0: bad.append("identical peak residual not zero")
if sorted({r["rate"] for r in by["identical"]})!=[44100,48000,96000]: bad.append("identical not run at three rates")
if sorted(r["block"] for r in by["short-blocks"])!=[1,7,64,128,512,1024,2048]: bad.append("short-blocks list")
if not all(r["block_invariant"] for r in by["short-blocks"]): bad.append("block variance")
if row("truncated-tail")["result"]!="FAIL": bad.append("truncated tail must FAIL")
if row("reset-missing-in-ref").get("reset_result")!="FAIL": bad.append("reset must FAIL when the reference has no reset")
if row("reset-matches").get("reset_result")!="PASS": bad.append("matching reset must PASS")
print("\n".join(bad)); sys.exit(1 if bad else 0)
PY
ok $? "report content (see lines above)"
# the same corpus through the environment variable
COLORFX_REF_DIR=$T/corpus $D --out $T/report2 --case identical >/dev/null; ok $? "COLORFX_REF_DIR route"
# no corpus: clean skip, exit 0
env -u COLORFX_REF_DIR python3 -I $HERE/cfx_diff.py --bin $BIN > $T/skip.log 2>&1; ok $? "skip exit code"
grep -q "SKIP" $T/skip.log; ok $? "skip message missing"
# a case that does not match its expectation makes the driver fail (exit 1)
sed 's/"lag": 17/"lag": 18/' $T/corpus/MANIFEST.json > $T/corpus/m2.json
$D --corpus $T/corpus --manifest $T/corpus/m2.json --out $T/report3 --case delayed >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 1 ]; ok $? "wrong expectation exit code $r"
# a missing reference is an ERROR row, not a crash
sed 's#ref/base-48000.wav#ref/nothere.wav#' $T/corpus/MANIFEST.json > $T/corpus/m3.json
$D --corpus $T/corpus --manifest $T/corpus/m3.json --out $T/report4 --case other-parameter >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 1 ]; ok $? "missing reference exit code $r"
# stimuli generator
$D --make-stimuli $T/st --effects filter,echo --rates 48000 >/dev/null; ok $? "make-stimuli"
for f in impulse impulse-L impulse-R noise noise-mono sweep sine1k music burst; do [ -s $T/st/in/$f-48000.wav ]; ok $? "stimulus $f-48000.wav"; done
python3 -I - $T/st/MANIFEST.template.json <<'PY'
import json,sys
m=json.load(open(sys.argv[1])); c=m["cases"]
ids={x["id"] for x in c}
bad=[]
for e in ("filter","echo"):
    for need in ("impulse-centre","impulse-min","impulse-max","noise-centre","sweep-max","noise-short-blocks","mono-noise","xtalk-L","auto-through-centre","reset-silence","reset-active","reset-tail","rate-48000-to-44100","rate-48000-to-96000"):
        if "%s.%s.48000"%(e,need) not in ids: bad.append("missing case %s %s"%(e,need))
sb=[x for x in c if x["id"].startswith("filter.noise-short-blocks")][0]
if sb["blocks"]!=[1,7,64,128,512,1024,2048]: bad.append("short block list")
print("\n".join(bad)); sys.exit(1 if bad else 0)
PY
ok $? "stimuli manifest content"
# the generated stimuli feed straight into a corpus: reference = our own stub render of case 1 -> PASS
$BIN/cfx_render --quiet --effect filter --in $T/st/in/impulse-48000.wav --set color=0.5 --set param=0.5 --out $T/st/ref/filter.impulse-centre.48000.wav --format float32
$D --corpus $T/st --manifest $T/st/MANIFEST.template.json --out $T/report5 --case filter.impulse-centre.48000 >/dev/null; ok $? "stimulus + own reference round trip"
echo "test_diff_pipeline.sh: $((n-fail))/$n checks passed"
[ $fail -eq 0 ]
