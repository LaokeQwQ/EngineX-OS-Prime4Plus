#!/bin/sh
# Smoke test of cfx_bench: runs a short grid on the harness test effect and on the registry (stubs or real effects), checks the CSV.
set -u
BIN=${BIN:?set BIN}
T=$(mktemp -d /tmp/cfx-tbench-XXXXXX)
trap 'rm -rf "$T"' EXIT
fail=0; n=0
ok() { n=$((n+1)); if [ "$1" != 0 ]; then echo "FAIL: $2"; fail=$((fail+1)); fi; }
"$BIN/cfx_bench" --effect _test --quick --blocks 20 --warm 4 --passes 2 --csv "$T/b.csv" > "$T/b.out" 2>&1; ok $? "bench _test run"
grep -q "^_test" "$T/b.out"; ok $? "bench summary row missing"
head -1 "$T/b.csv" | grep -q "^effect,input,color,param,hold,time,feedback,avg_us,p99_us,worst_us"; ok $? "csv header"
[ "$(wc -l < "$T/b.csv")" = 7 ]; ok $? "csv rows: expected 6 settings (3 colours x noise+music), got $(($(wc -l < "$T/b.csv")-1))"
"$BIN/cfx_bench" --effect all --quick --blocks 8 --warm 2 --passes 1 --input noise --rate 44100 --block 128 > "$T/all.out" 2>&1; ok $? "bench all effects"
[ "$(grep -c '%' "$T/all.out")" -ge 12 ]; ok $? "bench rows for the 12 registry effects"
"$BIN/cfx_bench" --effect _test --quick --blocks 8 --warm 2 --passes 1 --limit 0.0000001 >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 1 ]; ok $? "--limit exceeded must exit 1 (got $r)"
"$BIN/cfx_bench" --blocks 1 >/dev/null 2>&1 && r=0 || r=$?; [ "$r" = 2 ]; ok $? "bad option exit code $r"
echo "test_bench.sh: $((n-fail))/$n checks passed"
[ $fail -eq 0 ]
