#!/bin/sh
# End-to-end conformance of the Engine hook's analyzer client against the Go analyzer service.
# Run on a build host as root (it needs a private mount namespace for /media/UNTITLED):
#   sh tools/ui-mod/test_analyzer_conformance.sh <path to engine_ui_hook.c from lane/analyzer-choice>
# The client code is extracted from the given hook source (from "struct oa_perf {" up to
# "static void oa_emit(") and compiled unchanged into tools/ui-mod/test_analyzer_client.c; the Go
# test pkg/webui TestHookClientConformance then drives it. Needs gcc and Go.
set -eu
HOOK=${1:?usage: test_analyzer_conformance.sh <engine_ui_hook.c>}
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
OUT=$(mktemp -d /var/tmp/analyzer-conf.XXXXXX)
trap 'rm -rf "$OUT"' EXIT
# The client now has a forward declaration of oa_emit before the response parser. Stop at
# the function definition so the complete parser, including v1.1 streaming support, is extracted.
awk '/^struct oa_perf \{/{on=1} /^static void oa_emit\(void \*o, int signal, void \*arg\) \{/{on=0} on' "$HOOK" > "$OUT/hook_client.inc"
grep -q 'oa_bgx_request' "$OUT/hook_client.inc" || { echo "no analyzer client in $HOOK" >&2; exit 1; }
gcc -O1 -Wall -D_GNU_SOURCE -DENGINE_UI_HOOK_TEST -DHOOK_CLIENT_INC='"hook_client.inc"' -I"$OUT" \
    -o "$OUT/test_analyzer_client" "$ROOT/tools/ui-mod/test_analyzer_client.c"
cd "$ROOT"
ENGINEX_HOOK_HARNESS="$OUT/test_analyzer_client" unshare -m \
    go test -count=1 -v -run TestHookClientConformance ./pkg/webui/
