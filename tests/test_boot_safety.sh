#!/bin/bash
# Boot state machine with fake Engine/systemd; no host service or media changes.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
export ENGINEX_MIGRATION=${ENGINEX_MIGRATION:-$ROOT/rootfs-overlay/usr/libexec/enginex-migration}
GUARD=${BOOT_GUARD_TEST_TARGET:-$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard}
W=$(mktemp -d "$ROOT/tests/.tmp.boot-safety.XXXXXX")
pids=()
cleanup() { for p in "${pids[@]}"; do kill "$p" 2>/dev/null || :; done; wait 2>/dev/null || :; rm -rf "$W"; }
trap cleanup EXIT
mkdir -p "$W/bin"
export BOOT_TEST_LOG=$W/systemctl.log ENGINEX_ENGINE_GUARDIAN=$W/bin/guardian
export BOOT_TEST_RB_BRIDGE_LOG=$W/rb-bridge.log ENGINEX_RB_BRIDGE=$W/bin/rb-bridge ENGINEX_STREAM_SYNC=$W/bin/forbidden
export ENGINEX_PERF_TUNE=/bin/true
export ENGINEX_BOOT_TIMEOUT=2 ENGINEX_BOOT_POLL_INTERVAL=.1 ENGINEX_UI_HOOK=/nonexistent/test-only-hook.so
cat > "$W/bin/systemctl" <<'SH'
#!/bin/sh
echo "$*" >> "$BOOT_TEST_LOG"
[ "$1" != is-system-running ] || echo running
SH
cat > "$W/bin/guardian" <<'SH'
#!/bin/sh
exit 0
SH
cat > "$W/bin/rb-bridge" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$BOOT_TEST_RB_BRIDGE_LOG"
SH
cat > "$W/bin/engine" <<'SH'
#!/bin/sh
printf '%s\n' "${LD_PRELOAD-unset}" > "$ENGINEX_UI_DIR/observed-preload"
printf '%s|%s\n' "${T-unset}" "${P-unset}" > "$ENGINEX_UI_DIR/observed-stand-in-env"
case ${BOOT_TEST_MODE:-hang} in
    fail) exit 17 ;;
    mux) exit 7 ;;
    intentional) echo UpdateFromUrl > "$ENGINEX_QUIT_REASON_FILE"; exit 143 ;;
    stock) exit 0 ;;
    ready) cp "$ENGINEX_UI_DIR/boot-token" "$ENGINEX_UI_DIR/boot-ready" ;;
esac
sleep 30 &
child=$!
trap 'kill "$child" 2>/dev/null; exit 0' TERM INT HUP
wait "$child"
SH
chmod +x "$W/bin/"*
cat > "$W/bin/forbidden" <<'SH'
#!/bin/sh
printf '%s\n' "$0 $*" >> "$BOOT_TEST_FORBIDDEN_LOG"
exit 99
SH
chmod +x "$W/bin/forbidden"
for tool in pkill killall reboot az01-update mount umount; do ln -s forbidden "$W/bin/$tool"; done
export BOOT_TEST_FORBIDDEN_LOG=$W/forbidden.log
export PATH=$W/bin:$PATH
# The guard's own mark must stay inside the test root: the build host is not a deck.
host_mark=/run/enginex-engine-guard.pre
host_mark_before=$(stat -c %Y "$host_mark" 2>/dev/null || echo absent)
fail() { echo "FAIL $*" >&2; exit 1; }
has_file() { for _ in {1..70}; do [ ! -e "$1" ] || return 0; sleep .1; done; fail "missing $1"; }
has_text() { for _ in {1..70}; do grep -q -- "$1" "$2" 2>/dev/null && return 0; sleep .1; done; fail "missing $1 in $2"; }
fixture() {
    export ENGINEX_UI_DIR=$W/$1 ENGINEX_ENGINE_DATA_DIR=$W/$1-data ENGINEX_STREAMING_ACCOUNTS=$W/$1-accounts.json
    export ENGINEX_QUIT_REASON_FILE=$W/$1-reason
    export ENGINEX_PRIMARY_UI_DIR=$ENGINEX_UI_DIR ENGINEX_LEGACY_UI_DIR=$W/$1-legacy
    export ENGINEX_ASSIGNMENT_DIR=$W/$1-assignments ENGINEX_ASSIGNMENT_PATCHED=$W/$1-patched
    export ENGINEX_CUSTOM=$W/$1-custom
    export ENGINEX_STATE_DIR=$W/$1-state ENGINEX_PLANCK_STATE=$W/$1-planck.json
    export ENGINEX_GUARD_PRE_MARK=$W/$1-pre-mark
    mkdir -p "$ENGINEX_UI_DIR"
    : > "$BOOT_TEST_LOG"
}
launch() { sh "$GUARD" launch "$W/bin/engine" > "$W/engine.log" 2>&1 & pids+=("$!"); }
watch() { sh "$GUARD" watch > "$W/watch.log" 2>&1 & pids+=("$!"); }

fixture hung
sh "$GUARD" pre
launch; has_file "$ENGINEX_UI_DIR/boot-token"; watch
has_file "$ENGINEX_UI_DIR/safe-mode"
grep -q '^ui-ready-timeout$' "$ENGINEX_UI_DIR/boot-stage" || fail 'hang stage missing'
has_text 'restart --no-block engine.service' "$BOOT_TEST_LOG"
# #451: the guardian's restart is said in the log, so stream-sync keeps the moments before it.
grep -q 'engine-ui-guard: no main view 2 s after the start: Engine restarts in safe mode' "$W/watch.log" || fail '#451: the guardian restart must be logged'
BOOT_TEST_MODE=stock sh "$GUARD" launch "$W/bin/engine"
[ "$(cat "$ENGINEX_UI_DIR/observed-preload")" = unset ] || fail 'fallback inherited LD_PRELOAD'
[ -e "$ENGINEX_UI_DIR/mods-quarantined" ] || fail 'mods not quarantined'
SERVICE_RESULT=success sh "$GUARD" stop; sh "$GUARD" pre; sh "$GUARD" post
[ -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'clean stop/pre/post cleared persistent fallback'
echo 'PASS hang timeout, stock environment, quarantine and fallback persistence'

fixture healthy
sh "$GUARD" pre
BOOT_TEST_MODE=ready launch
has_file "$ENGINEX_UI_DIR/boot-ready"
# Once the UI is ready the watch forks nothing but its sleep: it ran cut, cat (three times)
# and rm every second of a session, more CPU than any of our daemons.
mkdir "$W/counted"
for tool in cat cut rm; do
    printf '#!/bin/sh\necho %s >> "$BOOT_TEST_FORK_LOG"\nexec %s "$@"\n' "$tool" "$(command -v "$tool")" > "$W/counted/$tool"
done
chmod +x "$W/counted/"*
PATH=$W/counted:$PATH BOOT_TEST_FORK_LOG=$W/forks.log sh "$GUARD" watch > "$W/watch.log" 2>&1 & pids+=("$!")
sleep 1
: > "$W/forks.log"
sleep 2
[ ! -s "$W/forks.log" ] || fail "the ready watch still forks: $(sort "$W/forks.log" | uniq -c | tr '\n' ' ')"
grep -q '^ui-ready$' "$ENGINEX_UI_DIR/boot-stage" || fail 'ready stage not recorded'
[ ! -e "$ENGINEX_UI_DIR/boot-count" ] || fail 'ready boot kept its failure count'
[ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'normal UI-ready boot fell back'
echo 'PASS normal boot never falls back; the ready watch forks nothing'

fixture progress
# Work done every second against a limit of 5 s (2 s left a busy machine less than a second to come round in time).
export ENGINEX_BOOT_TIMEOUT=5
sh "$GUARD" pre; launch
has_file "$ENGINEX_UI_DIR/boot-token"; watch
for step in 1 2 3 4 5 6 7 8; do
    sh "$GUARD" progress media-heal "$step"
    sleep 1
    [ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'genuine completed progress triggered fallback'
done
has_file "$ENGINEX_UI_DIR/safe-mode"
# The restart follows a moment later: without waiting for it, it lands in the log of the next case ("ui-packs off restarted Engine").
has_text 'restart --no-block engine.service' "$BOOT_TEST_LOG"
export ENGINEX_BOOT_TIMEOUT=2
echo 'PASS completed work extends deadline; stalled progress times out'

# ui-packs switched off in hook-disable.conf: the stock interface never acknowledges the
# attempt, so a timeout would force safe mode about three minutes after every start.
fixture packs-off
mkdir -p "$ENGINEX_CUSTOM"
printf 'stems\nui-packs             # stock interface\n' > "$ENGINEX_CUSTOM/hook-disable.conf"
sh "$GUARD" pre; launch
has_file "$ENGINEX_UI_DIR/boot-token"; watch
sleep 3.5
[ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'ui-packs off fell back to safe mode'
! grep -q 'restart' "$BOOT_TEST_LOG" || fail 'ui-packs off restarted Engine'
fixture packs-commented
mkdir -p "$ENGINEX_CUSTOM"
printf '# ui-packs           # stock interface\n' > "$ENGINEX_CUSTOM/hook-disable.conf"
sh "$GUARD" pre; launch
has_file "$ENGINEX_UI_DIR/boot-token"; watch
has_file "$ENGINEX_UI_DIR/safe-mode"
has_text 'restart --no-block engine.service' "$BOOT_TEST_LOG"
echo 'PASS ui-packs off never times out; a commented ui-packs line still does'

fixture crashes
sh "$GUARD" pre
echo UpdateFromUrl > "$ENGINEX_QUIT_REASON_FILE"
for n in 1 2 3; do
    if BOOT_TEST_MODE=fail sh "$GUARD" launch "$W/bin/engine" > "$W/crash.log" 2>&1; then fail 'fake crash lost exit status'; fi
    [ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'fallback before three failed attempts'
done
grep -q 'engine-ui-guard: Engine exited with status 17' "$W/crash.log" || fail '#451: an Engine exit must be logged with its status'
BOOT_TEST_MODE=stock sh "$GUARD" launch "$W/bin/engine"
[ -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'internal vendor retries escaped crash threshold'
[ "$(cat "$ENGINEX_UI_DIR/observed-preload")" = unset ] || fail 'crash fallback still preloaded hook'
echo 'PASS three crashes in five minutes force next attempt to stock'

fixture intentional
sh "$GUARD" pre
for mode in mux intentional; do
    if BOOT_TEST_MODE=$mode sh "$GUARD" launch "$W/bin/engine" > "$W/intentional.log" 2>&1; then fail 'intentional nonzero exit code was lost'; fi
    case $mode in mux) want='status 7 (USB mode)' ;; *) want='signal 15, quit reason UpdateFromUrl' ;; esac
    grep -q "engine-ui-guard: Engine exited with $want" "$W/intentional.log" || fail "#451: the $mode exit must be logged as: $want"
    [ ! -e "$ENGINEX_UI_DIR/last-crash" ] && [ ! -e "$ENGINEX_UI_DIR/boot-token" ] || fail 'intentional handoff counted as crash or left watchdog armed'
    sh "$GUARD" pre
    [ "$(cat "$ENGINEX_UI_DIR/boot-count")" = 1 ] || fail 'intentional handoff raised boot count'
done
ENGINEX_BOOT_TIMEOUT=invalid ENGINEX_BOOT_CRASH_WINDOW=0 ENGINEX_BOOT_CRASH_LIMIT=999999999999999999999 BOOT_TEST_MODE=stock sh "$GUARD" launch "$W/bin/engine"
echo 'PASS intentional USB/update handoffs and invalid environment do not prevent boot'

# #514: a theme that hangs or crashes Engine costs the Mods, not EngineX. The step is taken once: a start that fails again
# without Mods still ends in the stock Engine, and so does every case where the Mods were not in the interface.
mod_theme() { mkdir -p "$ENGINEX_UI_DIR/mods-overlay/Skins"; printf 'Item {}\n' > "$ENGINEX_UI_DIR/mods-overlay/Skins/Theme.qml"; }
fixture mods-hang
mod_theme
sh "$GUARD" pre; launch
has_file "$ENGINEX_UI_DIR/boot-token"; watch
has_file "$ENGINEX_UI_DIR/mods-quarantined"
has_text 'restart --no-block engine.service' "$BOOT_TEST_LOG"
[ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail '#514: a theme that hangs the interface sent the deck to the stock Engine'
[ ! -e "$ENGINEX_UI_DIR/mods-overlay" ] || fail '#514: the theme is still in the interface'
grep -q 'engine-ui-guard: no main view 2 s after the start: Engine restarts without Mods' "$W/watch.log" || fail '#514: the restart without Mods must be logged'
SERVICE_RESULT=success sh "$GUARD" stop; sh "$GUARD" pre
: > "$BOOT_TEST_LOG"
launch
has_file "$ENGINEX_UI_DIR/safe-mode"
has_text 'restart --no-block engine.service' "$BOOT_TEST_LOG"
grep -q '^ui-ready-timeout$' "$ENGINEX_UI_DIR/boot-stage" || fail '#514: the second timeout is not the ordinary one'
echo 'PASS #514 a hanging theme is switched off first; a second hang still ends in stock'

fixture mods-crash
mod_theme
sh "$GUARD" pre
for round in 1 2; do
    for n in 1 2 3; do
        if BOOT_TEST_MODE=fail sh "$GUARD" launch "$W/bin/engine" > "$W/mods-crash.log" 2>&1; then fail 'fake crash lost exit status'; fi
        [ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail "#514: stock fallback in round $round after $n crashes"
        [ "$round" = 2 ] || [ ! -e "$ENGINEX_UI_DIR/mods-quarantined" ] || fail "#514: Mods switched off after only $n crashes"
    done
done
[ -e "$ENGINEX_UI_DIR/mods-quarantined" ] || fail '#514: three crashes with a theme did not switch it off'
BOOT_TEST_MODE=stock sh "$GUARD" launch "$W/bin/engine" > /dev/null 2>&1
[ -e "$ENGINEX_UI_DIR/safe-mode" ] && [ "$(cat "$ENGINEX_UI_DIR/observed-preload")" = unset ] || fail '#514: crashes without Mods no longer reach the stock Engine'
echo 'PASS #514 three crashes switch the Mods off, three more end in stock'

# Run a copy of the installed guard with no real framebuffer. A private
# /run, dummy player and real launch path exercise gating and one-shot logic.
(
    fixture error-page
    mkdir -p "$W/cards/bin"
    cp "$GUARD" "$W/cards/bin/engine-ui-guard"
    printf 'stills\n' > "$W/cards/boot-error.mp4"
    export ENGINEX_PRODUCT_CODE_FILE=$W/cards/board BOOT_CARD_LOG=$W/cards/shown
    export ENGINEX_GUARD_RUN_DIR=$W/cards/run BOOT_TEST_MODE=stock
    printf 'jc11s\0' > "$ENGINEX_PRODUCT_CODE_FILE"
    printf 'boot_film=0\nlang=es\nlang=zh-Hans\n' > "$ENGINEX_UI_DIR/settings.conf"
    cat > "$W/cards/bin/enginex-bootvid" <<'SH'
#!/bin/sh
[ -s "$2" ] && [ "$1" = boot-error ] && [ -z "${LD_PRELOAD:-}" ] || exit 2
printf '%s %s\n' "$3" "$4" >> "$BOOT_CARD_LOG"
exit 9
SH
    chmod +x "$W/cards/bin/enginex-bootvid"
    card_launch() { sh "$W/cards/bin/engine-ui-guard" launch "$W/bin/engine"; }
    # A still-film preference and a quarantined mod are not boot errors.
    touch "$ENGINEX_UI_DIR/mods-quarantined"
    card_launch
    [ ! -e "$BOOT_CARD_LOG" ] || fail 'reported a working interface as a boot error'
    printf 'ui-ready-timeout\n' > "$ENGINEX_UI_DIR/safe-mode"
    sh "$W/cards/bin/engine-ui-guard" pre
    sleep .2
    [ ! -e "$BOOT_CARD_LOG" ] && [ ! -e "$ENGINEX_GUARD_RUN_DIR/boot-error-shown" ] ||
        fail 'ExecStartPre consumed the one-shot card before ExecStart'
    sh "$W/cards/bin/engine-ui-guard" service "$W/bin/engine"
    has_text '^zh-Hans E01$' "$BOOT_CARD_LOG"
    card_launch
    [ "$(cat "$ENGINEX_UI_DIR/observed-preload")" = unset ] || fail 'display changed stock launch'
    export ENGINEX_GUARD_RUN_DIR=$W/cards/run2
    mkdir -p "$ENGINEX_GUARD_RUN_DIR"
    printf 'crash-loop\n' > "$ENGINEX_GUARD_RUN_DIR/safe-mode"
    printf 'lang=es\n' > "$ENGINEX_UI_DIR/settings.conf"
    card_launch
    has_text '^es E02$' "$BOOT_CARD_LOG"
    export ENGINEX_GUARD_RUN_DIR=$W/cards/run3
    printf 'unexpected\n' > "$ENGINEX_UI_DIR/safe-mode"
    card_launch
    sleep .2
    printf 'previous-fallback\n' > "$ENGINEX_UI_DIR/safe-mode"
    printf 'JP24\n' > "$ENGINEX_PRODUCT_CODE_FILE"
    card_launch
    sleep .2
    [ "$(wc -l < "$BOOT_CARD_LOG")" = 2 ] || fail 'duplicate, unknown or other-model card'
    printf 'JC11S\n' > "$ENGINEX_PRODUCT_CODE_FILE"
    printf 'lang=unknown\n' > "$ENGINEX_UI_DIR/settings.conf"
    sh "$W/cards/bin/engine-ui-guard" stock-card
    has_text '^en E03$' "$BOOT_CARD_LOG"
    card_launch
    [ "$(wc -l < "$BOOT_CARD_LOG")" = 3 ] || fail 'unexpected number of cards'
    echo 'PASS JC11S: one independent diagnostic page per stock fallback boot'
)


# After an update the screens of the DJ's Mods are still those made for the interface before it. The guard has them made again before
# Engine reads them, and only then: an ordinary start runs nothing for it. What cannot be made ready stays out of this start.
fixture mods-fit
cat > "$W/bin/mods-overlay" <<'EOF'
#!/bin/sh
echo "$@" >> "$MODS_FIT_LOG"
[ "${MODS_FIT:-ok}" = ok ] || exit 1
mkdir -p "$ENGINEX_UI_DIR/mods-overlay/Skins"
echo "Item { objectName: \"$(cat "$ENGINEX_UI_DIR/.pack-id")\" }" > "$ENGINEX_UI_DIR/mods-overlay/Skins/Theme.qml"
cat "$ENGINEX_UI_DIR/.pack-id" > "$ENGINEX_UI_DIR/.mods-pack-id"
EOF
chmod +x "$W/bin/mods-overlay"
export ENGINEX_MODS_OVERLAY=$W/bin/mods-overlay MODS_FIT_LOG=$W/mods-fit.log
fit_theme=$ENGINEX_UI_DIR/mods-overlay/Skins/Theme.qml
fit_runs() { : > "$MODS_FIT_LOG"; sh "$GUARD" pre > "$W/mods-fit.out" 2>&1; [ "$(wc -l < "$MODS_FIT_LOG")" -eq "$1" ] || fail "Mods' screens made $(wc -l < "$MODS_FIT_LOG") times, not $1: $2"; }
echo pack-1 > "$ENGINEX_UI_DIR/.pack-id"
fit_runs 0 'a unit that never had a Mod'
printf '{\n  "mods": {\n    "theme": {\n      "enabled": false\n    }\n  }\n}\n' > "$ENGINEX_UI_DIR/mods-state.json"
fit_runs 0 'a Mod that is switched off'
printf '{\n  "mods": {\n    "theme": {\n      "enabled": true\n    }\n  }\n}\n' > "$ENGINEX_UI_DIR/mods-state.json"
fit_runs 1 'the first start with a new interface'
grep -q 'pack-1' "$fit_theme" || fail 'the theme is not the one for this interface'
grep -q -- "--ui-dir $ENGINEX_UI_DIR" "$MODS_FIT_LOG" || fail 'the interface folder is not named'
want_1=$(cat "$ENGINEX_UI_DIR/.qml-cache-id" 2>/dev/null)
fit_runs 0 'an ordinary start'
echo pack-2 > "$ENGINEX_UI_DIR/.pack-id"
fit_runs 1 'after an update'
grep -q 'pack-2' "$fit_theme" || fail 'the theme is still the one for the interface before'
[ "$want_1" != "$(cat "$ENGINEX_UI_DIR/.qml-cache-id" 2>/dev/null)" ] || fail "Qt's cache does not know that the screens are others"
echo pack-3 > "$ENGINEX_UI_DIR/.pack-id"
MODS_FIT=fails fit_runs 1 'a Mod that cannot be made ready'
[ ! -e "$ENGINEX_UI_DIR/mods-overlay" ] || fail 'Engine would start with the screens of the interface before'
grep -q "the Mods' screens could not be made" "$W/mods-fit.out" || fail 'the log does not say why the Mods are missing'
[ ! -e "$ENGINEX_UI_DIR/mods-quarantined" ] || fail 'a failed update of the screens must not switch the Mods off for good'
fit_runs 1 'the start after that'
# A unit whose interface lies in a second folder: the screens of the first one are for the interface before as well.
export ENGINEX_PRIMARY_UI_DIR=$W/mods-fit-primary; mkdir -p "$ENGINEX_PRIMARY_UI_DIR/mods-overlay/Skins" "$ENGINEX_UI_DIR/active/Skins"
echo 'Item { objectName: "pack-0" }' > "$ENGINEX_PRIMARY_UI_DIR/mods-overlay/Skins/Theme.qml"
echo pack-3b > "$ENGINEX_UI_DIR/.pack-id"
MODS_FIT=fails fit_runs 1 'a Mod that cannot be made ready, in two folders'
[ ! -e "$ENGINEX_PRIMARY_UI_DIR/mods-overlay" ] && ! grep -qs pack-0 "$ENGINEX_UI_DIR/active/Skins/Theme.qml" || fail 'the screens of the interface before came from the other folder'
export ENGINEX_PRIMARY_UI_DIR=$ENGINEX_UI_DIR
echo pack-4 > "$ENGINEX_UI_DIR/.pack-id"
: > "$ENGINEX_UI_DIR/mods-quarantined"; fit_runs 0 'Mods in quarantine'; rm "$ENGINEX_UI_DIR/mods-quarantined"
: > "$ENGINEX_UI_DIR/safe-mode"; fit_runs 0 'the stock interface'
unset ENGINEX_MODS_OVERLAY MODS_FIT_LOG
echo "PASS the Mods' screens are made for the installed interface before Engine starts"

for kind in script-only performance no-marker explicit; do
    fixture "mods-$kind"
    mod_theme
    reason=crash-loop
    case $kind in
    script-only) rm -r "$ENGINEX_UI_DIR/mods-overlay/Skins"; echo '{}' > "$ENGINEX_UI_DIR/mods-overlay/manifest.json" ;;
    performance) echo performance_mode=ultra > "$ENGINEX_UI_DIR/settings.conf" ;;
    no-marker) ln -s "$W/nowhere/marker" "$ENGINEX_UI_DIR/mods-quarantined" ;;
    explicit) reason=previous-fallback ;;
    esac
    sh "$GUARD" fallback "$reason" 2>/dev/null
    [ -e "$ENGINEX_UI_DIR/safe-mode" ] || fail "#514: $kind must go to the stock Engine at once"
done
echo 'PASS #514 no extra start without a theme in use, when the quarantine cannot be written, or on an explicit fallback'

# #514: Qt's loader can run for ever when interface files change over a bytecode cache made with other files. The cache goes
# whenever the Mods' files, the language or the pack are not those it was made with, and stays in every other case.
unset ENGINEX_GUARD_RUN_DIR
fixture cache514
qc=$ENGINEX_UI_DIR/qml-cache; theme=$ENGINEX_UI_DIR/mods-overlay/Skins/Theme.qml; kbd=$ENGINEX_UI_DIR/mods-keyboard-overlay/ru_RU
bc=$ENGINEX_UI_DIR/packs/en/.pack.bin
mkdir -p "$ENGINEX_UI_DIR/packs/en"
printf 'pack-a\n' > "$ENGINEX_UI_DIR/.pack-id"; printf 'lang=en\n' > "$ENGINEX_UI_DIR/settings.conf"
start514() { # a healthy start with the present files: the cache is filled and sealed; $1 is run while Engine is up
    sh "$GUARD" pre
    BOOT_TEST_MODE=ready launch; e514=$!
    has_file "$ENGINEX_UI_DIR/boot-ready"; mkdir -p "$qc"; printf '%0200d' 0 > "$qc/unit.qmlc"; echo index > "$bc"
    [ "${2:-}" != early ] || eval "$1"
    watch; w514=$!
    has_text "^$(cat "$ENGINEX_UI_DIR/.qml-cache-id" 2>/dev/null || cat "$ENGINEX_UI_DIR/.pack-id")\$" "$qc/.warm"
    [ "${2:-}" = early ] || eval "${1:-:}"
    kill "$e514" "$w514"; wait "$e514" "$w514" 2>/dev/null || :
    SERVICE_RESULT=success sh "$GUARD" stop
}
next514() { # keep|purge|all <what>: what the next start does with the cache (all: the index of the pack too)
    sh "$GUARD" pre
    case $1 in
    keep) [ -f "$qc/unit.qmlc" ] || fail "#514: $2 cleared a good cache" ;;
    *) [ ! -e "$qc" ] || fail "#514: $2 started over a cache made with other files" ;;
    esac
    case $1 in all) [ ! -e "$bc" ] ;; *) [ -e "$bc" ] ;; esac || fail "#514: $2: wrong handling of the pack index"
    SERVICE_RESULT=success sh "$GUARD" stop
}
start514; [ "$(cat "$qc/.warm")" = pack-a ] || fail '#514: without Mods the seal is the pack alone'
next514 keep 'an ordinary start'
mkdir -p "${theme%/*}"; echo 'Item { x: 1 }' > "$theme"; echo '{"generated":"1"}' > "$ENGINEX_UI_DIR/mods-overlay/manifest.json"
next514 purge 'a theme switched on'
start514; next514 keep 'the same theme'
echo '{"generated":"2"}' > "$ENGINEX_UI_DIR/mods-overlay/manifest.json"; next514 keep 'a rebuilt overlay with the same files'
touch -r "$theme" "$W/then"; echo 'Item { x: 2 }' > "$theme"; touch -r "$W/then" "$theme"
next514 purge 'an updated theme (same size and time)'
start514; echo 'Item {}' > "${theme%/*}/More.qml"; next514 purge 'a theme with one file more'
start514; mv "${theme%/*}/More.qml" "${theme%/*}/Moved.qml"; next514 purge 'a theme with a renamed file'
start514; : > "$ENGINEX_UI_DIR/mods-quarantined"; next514 purge 'Mods in quarantine'
rm "$ENGINEX_UI_DIR/mods-quarantined"; start514; rm -r "$ENGINEX_UI_DIR/mods-overlay"; next514 purge 'a theme switched off'
start514; mkdir -p "$kbd"; echo 'KeyboardLayout {}' > "$kbd/main.qml"; next514 purge 'a keyboard Mod switched on'
start514; next514 keep 'the same keyboard Mod'; rm -r "$ENGINEX_UI_DIR/mods-keyboard-overlay"
start514; printf 'lang=zh-Hans\n' > "$ENGINEX_UI_DIR/settings.conf"; next514 purge 'another language'
start514; next514 keep 'the same language'; printf 'lang=en\n' > "$ENGINEX_UI_DIR/settings.conf"
start514; printf 'pack-b\n' > "$ENGINEX_UI_DIR/.pack-id"; next514 all 'another pack'
start514; mkdir -p "$ENGINEX_UI_DIR/mods-overlay"; echo '{}' > "$ENGINEX_UI_DIR/mods-overlay/manifest.json"
next514 keep 'a Mod without interface files'; rm -r "$ENGINEX_UI_DIR/mods-overlay"
echo 'PASS #514 the bytecode cache goes with changed Mod files, language or pack, and only then'

# The console changes the theme while Engine is up, before or after the cache is sealed: the seal names the files Engine started with.
for when in early late; do
    mkdir -p "${theme%/*}"; echo 'Item { x: 1 }' > "$theme"
    start514 'echo "Item { x: 3 }" > "$theme"' "$when"; next514 purge "a theme changed while Engine was up ($when)"
    rm -r "$ENGINEX_UI_DIR/mods-overlay"
done
start514
mkdir -p "${theme%/*}"; echo 'Item { x: 1 }' > "$theme"
BOOT_TEST_MODE=stock sh "$GUARD" launch "$W/bin/engine" > /dev/null 2>&1
[ ! -e "$qc" ] || fail '#514: Engine started again by the vendor loop, without pre, over a cache made with other files'
echo 'PASS #514 a theme changed under a running Engine, and a start without pre'

# /data takes no more data: the name goes to the run-time folder, the start goes on and the old cache still goes.
start514
export ENGINEX_GUARD_RUN_DIR=$W/run-guard-514
rm -f "$ENGINEX_UI_DIR/.qml-cache-id"; mkdir -p "$ENGINEX_UI_DIR/.qml-cache-id/full"; echo 'Item { x: 4 }' > "$theme"
next514 purge 'a theme change on a full /data'
grep -q '^pack-b+mods-' "$ENGINEX_GUARD_RUN_DIR/.qml-cache-id" || fail '#514: no name kept on a full /data'
rm -r "$ENGINEX_UI_DIR/.qml-cache-id"
unset ENGINEX_GUARD_RUN_DIR
echo 'PASS #514 a full /data'

# #451: a restart or shutdown (systemd's SIGTERM to the launcher) is logged apart from a crash.
fixture stopped451
sh "$GUARD" pre
sh "$GUARD" launch "$W/bin/engine" > "$W/stopped451.log" 2>&1 &
stopped_pid=$!
has_file "$ENGINEX_UI_DIR/observed-preload"
kill -TERM "$stopped_pid"; wait "$stopped_pid" || :
grep -q 'engine-ui-guard: Engine stopped by its service (restart or shutdown)' "$W/stopped451.log" || fail '#451: a service stop must be logged'
! grep -q 'Engine exited with' "$W/stopped451.log" || fail '#451: a service stop logged as an exit'
[ "$(cat "$ENGINEX_UI_DIR/observed-stand-in-env")" = 'unset|unset' ] || fail '#451: Engine inherited the guard stand-in variables'
echo 'PASS #451 every Engine exit and service stop leaves one log line'

fixture inherited
BOOT_TEST_MODE=stock sh "$GUARD" service "$W/bin/engine" > "$W/service.log" 2>&1
[ "$(cat "$ENGINEX_UI_DIR/observed-preload")" = "$ENGINEX_UI_HOOK" ] || fail 'normal vendor helpers lost the updater hook'
[ -s "$ENGINEX_UI_DIR/boot-token" ] || fail 'vendor launcher not protected before preload'
sh "$GUARD" fallback previous-fallback
BOOT_TEST_MODE=stock sh "$GUARD" service "$W/bin/engine"
[ "$(cat "$ENGINEX_UI_DIR/observed-preload")" = unset ] || fail 'stock vendor launcher inherited hook'
echo 'PASS vendor updater inheritance and hook-free fallback launcher'
export ENGINEX_DEBLOAT=$W/bin/forbidden-runtime
printf '#!/bin/sh\nexit 99\n' > "$ENGINEX_DEBLOAT"
chmod +x "$ENGINEX_DEBLOAT"
sh "$GUARD" runtime || fail 'fallback called EngineX runtime tuning'
rm "$ENGINEX_UI_DIR/safe-mode"
if sh "$GUARD" runtime; then fail 'normal start lost its runtime preparation'; fi
rm "$ENGINEX_DEBLOAT"
unset ENGINEX_DEBLOAT

fixture runtime-broken
export ENGINEX_DEBLOAT=$W/bin/broken-runtime
printf '#!/bin/sh\nexit 99\n' > "$ENGINEX_DEBLOAT"
chmod +x "$ENGINEX_DEBLOAT"
for n in 1 2 3; do
    sh "$GUARD" pre
    if sh "$GUARD" runtime; then fail 'a broken runtime step was not reported'; fi
    SERVICE_RESULT=exit-code sh "$GUARD" stop
    [ ! -e "$ENGINEX_UI_DIR/safe-mode" ] || fail "stock fallback after only $n failed starts"
done
sh "$GUARD" pre
[ -e "$ENGINEX_UI_DIR/safe-mode" ] || fail 'a runtime step that fails at every start never reaches the stock fallback'
sh "$GUARD" runtime || fail 'the stock fallback still ran the broken runtime step'
rm "$ENGINEX_DEBLOAT"
unset ENGINEX_DEBLOAT
echo 'PASS a runtime step that fails at every start falls back to stock on the fourth start'

fixture expired
echo 2 > "$ENGINEX_UI_DIR/boot-failures"
echo $(( $(date +%s) - 301 )) > "$ENGINEX_UI_DIR/boot-window"
touch "$ENGINEX_UI_DIR/last-crash"
sh "$GUARD" pre
[ ! -e "$ENGINEX_UI_DIR/safe-mode" ] && [ "$(cat "$ENGINEX_UI_DIR/boot-count")" = 2 ] || fail 'old crashes did not expire'
sh "$GUARD" post
token=$(cat "$ENGINEX_UI_DIR/boot-token")
if sh "$GUARD" ready stale-attempt; then fail 'stale ready acknowledgement accepted'; fi
[ ! -e "$ENGINEX_UI_DIR/boot-ready" ] || fail 'stale attempt became ready'
sh "$GUARD" ready "$token"
echo 'PASS crash-window expiry and stale readiness rejection'

fixture primary-alias
export ENGINEX_PRIMARY_UI_DIR=$W/primary-ui
mkdir -p "$ENGINEX_PRIMARY_UI_DIR/mods-overlay" "$ENGINEX_UI_DIR/mods-overlay"
sh "$GUARD" fallback previous-fallback
for ui in "$ENGINEX_PRIMARY_UI_DIR" "$ENGINEX_UI_DIR"; do
    [ -e "$ui/mods-quarantined" ] && [ ! -e "$ui/mods-overlay" ] || fail 'redirected compatibility UI was not quarantined'
done
echo 'PASS compatibility UI paths stay inside the test root'
if grep -Eq 'erase-data|FactoryReset|reboot' "$BOOT_TEST_LOG"; then fail 'destructive action'; fi
[ "$(stat -c %Y "$host_mark" 2>/dev/null || echo absent)" = "$host_mark_before" ] || fail 'the test wrote the host mark /run/enginex-engine-guard.pre'
[ ! -e "$BOOT_TEST_FORBIDDEN_LOG" ] || fail 'test attempted host process or mount control'
[ -s "$BOOT_TEST_RB_BRIDGE_LOG" ] || fail 'rb-bridge stand-in was not called (ENGINEX_RB_BRIDGE ignored)'
while IFS= read -r call; do
    case $call in
        "--prune-rgb-overviews $W/"*"/Engine Library/Database2") ;;
        *) fail "rb-bridge call escaped test root: $call" ;;
    esac
done < "$BOOT_TEST_RB_BRIDGE_LOG"
echo 'PASS rb-bridge calls stayed inside the test root and stream-sync stayed unused'

# #353: ENOSPC after begin_attempt wrote boot-token must still let boot-ready succeed via ENGINEX_GUARD_RUN_DIR,
# while genuine hangs still reach safe-mode via ENGINEX_GUARD_RUN_DIR when /data refuses writes.
fixture ready-rundir-fallback
export ENGINEX_GUARD_RUN_DIR=$W/run-guard-ready
sh "$GUARD" pre
BOOT_TEST_MODE=hang launch
has_file "$ENGINEX_UI_DIR/boot-token"
token=$(cat "$ENGINEX_UI_DIR/boot-token")
# Block writes to $ENGINEX_UI_DIR/{boot-ready,boot-stage} even when running as UID 0 root.
rm -f "$ENGINEX_UI_DIR/boot-ready" "$ENGINEX_UI_DIR/boot-stage"
mkdir -p "$ENGINEX_UI_DIR/boot-ready/full" "$ENGINEX_UI_DIR/boot-stage/full"
sh "$GUARD" ready "$token"
watch
has_file "$ENGINEX_GUARD_RUN_DIR/boot-stage"
grep -q '^ui-ready$' "$ENGINEX_GUARD_RUN_DIR/boot-stage" || fail 'run_ui ui-ready stage missing'
sleep 2.5
[ ! -e "$ENGINEX_UI_DIR/safe-mode" ] && [ ! -e "$ENGINEX_GUARD_RUN_DIR/safe-mode" ] || fail 'run_ui boot-ready still timed out'
echo 'PASS run_ui boot-ready fallback keeps EngineX up when /data cannot write boot-ready'

fixture hang-rundir-fallback
export ENGINEX_GUARD_RUN_DIR=$W/run-guard-hang
: > "$W/not-a-dir"
export ENGINEX_UI_DIR=$W/not-a-dir/ui
sh "$GUARD" pre
BOOT_TEST_MODE=hang sh "$GUARD" service "$W/bin/engine" > "$W/hang-rundir.log" 2>&1 &
pids+=("$!")
has_file "$ENGINEX_GUARD_RUN_DIR/boot-token"
watch
has_file "$ENGINEX_GUARD_RUN_DIR/safe-mode"
grep -q '^ui-ready-timeout$' "$ENGINEX_GUARD_RUN_DIR/boot-stage" || fail 'run_ui hang stage missing'
echo 'PASS genuine hang still falls back via ENGINEX_GUARD_RUN_DIR when /data is unwritable'
