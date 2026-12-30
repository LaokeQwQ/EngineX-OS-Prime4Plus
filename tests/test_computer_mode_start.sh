#!/bin/bash
# #571: "Start in Computer Mode" in engine-ui-guard, with stand-ins for the panel, the drive service, systemd and planck-remote-screen.
# Several starts of one unit are played one after the other: `boot` empties /run and /tmp, as switching it off does.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
export ENGINEX_MIGRATION=${ENGINEX_MIGRATION:-$ROOT/rootfs-overlay/usr/libexec/enginex-migration}
GUARD=${BOOT_GUARD_TEST_TARGET:-$ROOT/rootfs-overlay/etc/enginex/engine-ui-guard}
W=$(mktemp -d "${TMPDIR:-/tmp}/cm571.XXXXXX")
pids=()
cleanup() { for p in "${pids[@]:-}"; do [ -z "$p" ] || kill "$p" 2>/dev/null || :; done; wait 2>/dev/null || :; rm -rf "$W"; }
trap cleanup EXIT
fail() { echo "FAIL $*" >&2; [ ! -s "$W/log" ] || tail -n 20 "$W/log" >&2; exit 1; }
B=$W/bin R=$W/run U=$W/data/enginex/ui
mkdir -p "$B" "$W/af"
stand_in() { cat > "$B/$1"; chmod +x "$B/$1"; }
stand_in systemctl <<'SH'
#!/bin/sh
echo "$*" >> "$T_CALLS.systemctl"
[ "$1" != is-system-running ] || echo running
SH
stand_in pidof <<'SH'
#!/bin/sh
cat "$T_CALLS.pid" 2>/dev/null
SH
# The panel: what it says lies in T_PANEL; a run that listens says it and stays until it is ended.
stand_in amidi <<'SH'
#!/bin/sh
echo "$*" >> "$T_CALLS.amidi"
if [ -n "${T_HANGS:-}" ]; then trap '' TERM; while :; do sleep .1; done; fi
case " $* " in *" -d "*) ;; *) exit 0 ;; esac
if [ -n "${T_MIDI_HANDOFF:-}" ]; then
    exec 9> "$T_CALLS.midi-port"
    if [ "${T_MIDI_EARLY:-0}" = 1 ]; then
        flock -n 9 || exit 1
        case $T_MIDI_HANDOFF in
            slow) trap 'sleep .25 9>&-; exit 0' TERM ;;
            hung) trap '' TERM ;;
        esac
        echo "$$" > "$T_CALLS.early-pid"
        while :; do sleep .05 9>&-; done
    fi
    if [ "$T_MIDI_HANDOFF" = transient ] && [ ! -e "$T_CALLS.midi-busy" ]; then
        : > "$T_CALLS.midi-busy"
        exit 1
    fi
    if ! flock -n 9; then
        : > "$T_CALLS.midi-busy"
        exit 1
    fi
fi
trap 'echo closed >> "$T_CALLS.amidi"; exit 0' TERM
cat "$T_PANEL" 2>/dev/null
while :; do sleep .1; done
SH
# The drive service: T_MOUNTS is /proc/self/mounts, T_BUSY names a drive that does not let go.
stand_in busctl <<'SH'
#!/bin/sh
case " $* " in
*" tree "*) printf '%s\n' / /io/github/inmusicdev/edisksd /io/github/inmusicdev/edisksd/dev/sda1 /io/github/inmusicdev/edisksd/dev/mmcblk1p1 ;;
*" Unmount "*)
    for a in "$@"; do case $a in /io/*) dev=${a##*/} ;; esac; done
    echo "unmount $dev" >> "$T_CALLS.busctl"
    [ "$dev" != "${T_BUSY:-}" ] || exit 1
    grep -v "^/dev/$dev " "$T_MOUNTS" > "$T_MOUNTS.new" || :
    mv "$T_MOUNTS.new" "$T_MOUNTS" ;;
esac
SH
stand_in planck-remote-screen < /dev/null
stand_in az01-usbmux-switch <<'SH'
#!/bin/sh
echo "$*" >> "$T_CALLS.mux"
SH
stand_in rb-bridge <<'SH'
#!/bin/sh
exit 0
SH
stand_in guardian <<'SH'
#!/bin/sh
exit 0
SH
stand_in engine <<'SH'
#!/bin/sh
echo engine >> "$T_CALLS.engine"
[ "${T_CRASH:-}" != 1 ] || exit 17
cp "$ENGINEX_UI_DIR/boot-token" "$ENGINEX_UI_DIR/boot-ready"
echo "${T_REASON:-Poweroff}" > "$ENGINEX_QUIT_REASON_FILE"
SH
export PATH=$B:$PATH T_CALLS=$W/calls T_PANEL=$W/panel T_MOUNTS=$W/mounts
export ENGINEX_UI_DIR=$U ENGINEX_PRIMARY_UI_DIR=$U ENGINEX_LEGACY_UI_DIR=$W/legacy ENGINEX_GUARD_RUN_DIR=$R/guard ENGINEX_GUARD_PRE_MARK=$R/pre-mark
export ENGINEX_COMPUTER_MODE_RUN=$R/enginex/computer-mode ENGINEX_COMPUTER_MODE_PROGRAM=$B/planck-remote-screen ENGINEX_COMPUTER_MODE_LISTEN=10
export ENGINEX_COMPUTER_MODE_TRY=2 ENGINEX_COMPUTER_MODE_GONE=2 ENGINEX_BOOTVID_STOP_FILE=$R/bootvid.stop
export ENGINEX_PRODUCT_CODE_FILE=$W/board ENGINEX_ASSIGNMENT_DIR=$W/af ENGINEX_ASSIGNMENT_PATCHED=$R/patched ENGINEX_SOUND_PATH=$W/snd
export ENGINEX_PROC_MOUNTS=$T_MOUNTS ENGINEX_SYS_ROOT=$W/sys ENGINEX_QUIT_REASON_FILE=$W/reason ENGINEX_CUSTOM=$W/data/enginex
export ENGINEX_ENGINE_DATA_DIR=$W/engine-data ENGINEX_STATE_DIR=$W/engine-data/State ENGINEX_STREAMING_ACCOUNTS=$W/accounts.json ENGINEX_ENGINE_GUARDIAN=$B/guardian
export ENGINEX_RB_BRIDGE=$B/rb-bridge ENGINEX_STREAM_SYNC=$B/rb-bridge ENGINEX_PERF_TUNE=/bin/true ENGINEX_UI_HOOK=/nonexistent/test-only-hook.so ENGINEX_BOOT_TIMEOUT=2 ENGINEX_BOOT_POLL_INTERVAL=.1
set_file=$W/data/enginex/start-computer-mode try=$W/data/enginex/.start-computer-mode-try
mkdir -p "$U" "$W/snd" "$W/sys/class/block/sda1" "$W/sys/class/block/mmcblk1p1" "$W/sys/class/block/mmcblk0p3"
: > "$W/snd/platform-ff190000.serial"
for b in NH10 JC11; do mkdir -p "$W/af/$b"; done
# The two shapes there are: one goodbye, or one of its own for Computer Mode (the first). The names and numbers are the official files'.
cat > "$W/af/NH10/NH10_Controller_Device.qml" <<'QML'
    function queryAbsoluteControls() {
        Midi.sendSysEx("F0 00 01 3F 7F 59 04 00 00 F7")
    }

    function sendInitializationMessage() {
        Midi.sendSysEx("F0 00 01 3F 7F 59 60 00 04 04 01 01 05 F7")
    }
    Component.onCompleted: {
        Midi.sendSysEx("F0 7E 00 06 01 F7")
    }

    Component.onDestruction: {
        Midi.sendNoteOff(0, 118)
    }
QML
cat > "$W/af/JC11/JC11_Controller_Device.qml" <<'QML'
    function sendInitializationMessage() {
        Midi.sendSysEx("F0 00 02 0B 7f 08 60 00 04 04 01 01 03 F7")
    }
    Component.onDestruction: {
        if (Planck.quitReason() === QuitReasons.ControllerMode) {
            Midi.sendNoteOn(0, 117, 1) // Dim all LEDs
        } else {
            Midi.sendNoteOff(0, 117) // Turn all LEDs off
        }
    }
QML
for b in NH10:16 JC11:7; do cat > "$W/af/${b%:*}/${b%:*}_Controller_Assignments.qml" <<QML
    GlobalConfig {
        id: globalConfig
        midiChannel: 15
    }

    Shift {
        note: 3
    }

    View {
        note: ${b#*:}
        holdAction: Action.ToggleControlCenter
    }

    Back {
        note: 6
    }
QML
done
board() { printf '%s\0' "$1" > "$W/board"; }
# boot: the unit was off. start: what systemd does with engine.service until Engine (or not) runs. over: the service ends.
boot() { rm -rf "$R" "$W/reason" "$T_CALLS".*; mkdir -p "$R"; : > "$T_PANEL"; : > "$T_MOUNTS"; : > "$W/log"; }
start() {
    sh "$GUARD" pre >> "$W/log" 2>&1
    sh "$GUARD" service true >> "$W/log" 2>&1
    sh "$GUARD" post >> "$W/log" 2>&1
    rm -f "$W/reason" # the official script, at the top of its loop
    rc=0; sh "$GUARD" launch "$B/engine" >> "$W/log" 2>&1 || rc=$?
}
over() { sh "$GUARD" stop >> "$W/log" 2>&1; }
in_computer_mode() { [ "$rc" = 1 ] && [ "$(cat "$W/reason" 2>/dev/null)" = ControllerMode ] && [ ! -e "$T_CALLS.engine" ]; }
in_engine() { [ "$rc" = 0 ] && [ -e "$T_CALLS.engine" ] && [ "$(cat "$W/reason")" = Poweroff ]; }
state_of_ui() { (cd "$U" && for f in $(ls -A | sort); do printf '%s=' "$f"; [ -d "$f" ] || cat "$f"; echo; done); }
want() { local what=$1; shift; "$@" || fail "$what"; }
no() { ! "$@"; }

board NH10
boot; start; over
want 'off by default' in_engine
want 'nothing asked, nothing said' no grep -q 'Computer Mode' "$W/log"
want 'nothing asked, nothing done' no test -e "$T_CALLS.amidi"
# A unit without the VIEW choice has no listener pid. The cleanup hooks are
# guarded and leave /run untouched when service/launch run normally.
want 'no-choice listener stop is guarded' grep -q '\[ -e "\$cm_listener_pid_file" \] || return 0' "$GUARD"
want 'no-choice listener discard is guarded' grep -q 'computer-mode-panel.pid}" \] || return 0' "$GUARD"
want 'no-choice cleanup leaves no panel files' sh -c '[ ! -d "$1" ] || [ -z "$(find "$1" -maxdepth 1 -name "computer-mode-panel*" -print -quit)" ]' sh "$R/enginex"
echo 'PASS off by default'

# next: once, taken back before anything else
echo next > "$set_file"
boot; start
want 'next goes into Computer Mode' in_computer_mode
want 'next is taken back' no test -e "$set_file"
want 'the start film ends' test -e "$R/bootvid.stop"
printf '%s\n' "-p hw:$W/snd/platform-ff190000.serial -S F0 00 01 3F 7F 59 60 00 04 04 01 01 05 F7" "-p hw:$W/snd/platform-ff190000.serial -S 80 76 00" > "$W/want"
want 'the panel hears its greeting and its goodbye' cmp -s "$W/want" "$T_CALLS.amidi"
want 'no attempt is counted' no test -e "$U/boot-token"
# Exit: remote-screen.sh restarts engine.service
over; rm -f "$W/reason"; start
want 'Exit brings the DJ software' in_engine
want 'the ports are turned back' grep -qx internal "$T_CALLS.mux"
over; rm -f "$T_CALLS.engine"; start
want 'a later restart too' in_engine
over; boot; start; over
want 'and the next power-on' in_engine
echo 'PASS next start only: once, Exit, power-on'

# always: every power-on, once each
echo always > "$set_file"
for round in 1 2; do
    boot; start; want "always, round $round" in_computer_mode
    over; rm -f "$W/reason"; start; want "Exit, round $round" in_engine
    want 'the note of a cut start is gone' no test -e "$try"
    over
done
# switched off within the first minute: the DJ software this once, then Computer Mode again
boot; start; want 'always' in_computer_mode
boot; start; want 'a start that was cut short gives the DJ software' in_engine
want 'and says so' grep -q 'switched off within its first minute the last time' "$W/log"
over; boot; start; want 'always is still on' in_computer_mode
# it stays up for its minute: a power cut then changes nothing
echo 4711 > "$T_CALLS.pid"
sh "$GUARD" watch > "$W/watch" 2>&1 & pids+=("$!")
for _ in {1..80}; do [ -e "$try" ] || break; sleep .1; done
want 'after its minute the note goes' no test -e "$try"
want 'the watchdog leaves it alone' no test -s "$T_CALLS.systemctl"
want 'no safe mode' no test -e "$U/safe-mode"
kill "${pids[-1]}"; wait "${pids[-1]}" 2>/dev/null || :
boot; start; want 'power cut after the minute: Computer Mode again' in_computer_mode
echo 'PASS always: once per power-on, never stuck'

# an update chosen after Exit goes its way: the reason reaches the official script, and the updated unit starts in Computer Mode again
rm -f "$try"; boot; start; want 'always' in_computer_mode; over; rm -f "$W/reason"
T_REASON=UpdateFromUrl start
[ "$rc" = 0 ] && grep -qx UpdateFromUrl "$W/reason" || fail 'an update after Exit'
over; want 'the update is still asked for' grep -qx UpdateFromUrl "$W/reason"
want 'and no crash is counted' no test -e "$U/last-crash"
boot; start; want 'always, after the update' in_computer_mode; over
echo 'PASS an update after Exit'

# planck-remote-screen that crashes: the official script starts it again for ever, `watch` ends that. Also when it never runs.
for how in crash never; do
    rm -f "$try"; boot; start; want 'always' in_computer_mode
    if [ $how = crash ]; then (for i in 1 2 3 4 5 6 7 8 9; do echo "$i" > "$T_CALLS.pid"; sleep .5; done) & pids+=("$!"); fi
    sh "$GUARD" watch > "$W/watch" 2>&1 & pids+=("$!")
    for _ in {1..80}; do ! grep -q 'restart --no-block engine.service' "$T_CALLS.systemctl" 2>/dev/null || break; sleep .1; done
    want "$how: the DJ software is started" grep -q 'restart --no-block engine.service' "$T_CALLS.systemctl"
    want "$how: and it is said" grep -q 'its program does not stay up' "$W/watch"
    want "$how: no safe mode" no test -e "$U/safe-mode"
    kill "${pids[-1]}"; wait "${pids[-1]}" 2>/dev/null || :
    over; rm -f "$W/reason"; start; want "$how: Engine runs" in_engine; over
done
echo 'PASS a Computer Mode that does not stay up ends in the DJ software'

# what the session before has left is neither used up nor cleared, and the watchdog does not take it for a hanging start
rm -f "$try"; echo always > "$set_file"
printf 'cut-token\n' > "$U/boot-token"; : > "$U/running-sentinel"; echo 1 > "$U/boot-failures"; date +%s > "$U/boot-window"; echo 2 > "$U/boot-count"
before=$(state_of_ui)
boot; start; want 'always' in_computer_mode
echo 4711 > "$T_CALLS.pid"
sh "$GUARD" watch > "$W/watch" 2>&1 & pids+=("$!")
sleep 4 # twice the time an Engine gets here
kill "${pids[-1]}"; wait "${pids[-1]}" 2>/dev/null || :
over
[ "$(state_of_ui)" = "$before" ] || fail "crash evidence changed: $before -> $(state_of_ui)"
rm -f "$W/reason"; start; want 'Engine' in_engine
[ "$(cat "$U/boot-failures")" = 2 ] || fail 'the power cut of the session before was not counted by the first start of Engine'
over
echo 'PASS safe mode: evidence untouched, no watchdog'

# not in safe mode, and next is taken back all the same
: > "$U/safe-mode"; echo next > "$set_file"; rm -f "$try"
boot; sh "$GUARD" pre >> "$W/log" 2>&1
want 'safe mode stays the official Engine' no test -e "$ENGINEX_COMPUTER_MODE_RUN"
want 'and next is taken back' no test -e "$set_file"
rm -f "$U/safe-mode" "$U/mods-quarantined"

# models without it, a system without the program, a word nobody knows
for b in JP24 RMZ2; do echo always > "$set_file"; board $b; boot; start; want "$b ignores it" in_engine; over; done
board NH10; mv "$B/planck-remote-screen" "$W/away"; boot; start; want 'without the program' in_engine; over; mv "$W/away" "$B/planck-remote-screen"
echo sometimes > "$set_file"; boot; start; want 'an unknown word' in_engine; over
for damage in 'always\nand more' 'button\n\0\0\0\001' 'next\nnext' 'alwaysalways' '' '\0\0\0\0\0\0\0' '\n'; do
    printf "$damage" > "$set_file"; boot; start; want "a damaged file ($damage)" in_engine; over
done
printf always > "$set_file"; rm -f "$try"; boot; start; want 'the word without an end of line' in_computer_mode; over; rm -f "$W/reason" "$try"
echo 'PASS safe mode, models without it, unknown words, damaged files'

# drives: all off first, through the drive service; the unit's own memory stays; one that does not let go means no Computer Mode
echo always > "$set_file"; boot
printf '%s\n' 'tmpfs /media tmpfs rw 0 0' '/dev/mmcblk0p3 /media/az01-internal ext4 rw 0 0' '/dev/sda1 /media/MY\040STICK vfat rw 0 0' '/dev/mmcblk1p1 /media/SD exfat rw 0 0' > "$T_MOUNTS"
start; want 'with drives' in_computer_mode
want 'the drives are off' no grep -q 'STICK\|/media/SD' "$T_MOUNTS"
want 'the own memory stays' grep -q az01-internal "$T_MOUNTS"
want 'and is not asked for' no grep -q mmcblk0 "$T_CALLS.busctl"
over; rm -f "$W/reason"; start; over
boot; printf '%s\n' '/dev/sda1 /run/enginex-hfs-views/view-1/backing hfsplus rw 0 0' 'tmpfs /media/HFS tmpfs ro 0 0' > "$T_MOUNTS"
sed 's/^\([^#]*\)+ 20))/\1+ 1))/' "$GUARD" > "$W/guard-quick"; cmp -s "$GUARD" "$W/guard-quick" && fail 'the time limit was not found'
T_BUSY=sda1 sh "$W/guard-quick" pre >> "$W/log" 2>&1
want 'a drive that stays: no Computer Mode' no test -e "$ENGINEX_COMPUTER_MODE_RUN"
want 'and that is not a cut start' no test -e "$try"
want 'said' grep -q 'a drive cannot be taken off' "$W/log"
want 'the DJ software starts in this same start' test -e "$ENGINEX_GUARD_PRE_MARK"
sh "$GUARD" launch "$B/engine" >> "$W/log" 2>&1; want 'Engine' test -e "$T_CALLS.engine"; over
echo 'PASS drives'

# button: VIEW pressed or let go during the start; other buttons, knobs and VIEW's number elsewhere are not it
echo button > "$set_file"
for b in NH10:'9F 10 7F' NH10:'8F 10 00' JC11:'9F 07 7F'; do
    board "${b%%:*}"; boot; printf '\nF0 7E 00 06 02 F7\nBF 10 40\n%s\n' "${b#*:}" > "$T_PANEL"
    start; want "VIEW: $b" in_computer_mode
    want 'the port is closed before anyone else needs it' [ "$(sed -n 2p "$T_CALLS.amidi")" = closed ]
    want 'said' grep -q 'VIEW pressed' "$W/log"
    over; rm -f "$W/reason"; : > "$T_PANEL"; start; want 'Exit' in_engine; over
done
want 'the choice stays' grep -qx button "$set_file"
grep -q -- '-S 90 75 01$' "$T_CALLS.amidi" || fail 'PRIME 4: its own goodbye for Computer Mode'
board NH10; boot; printf '\n9F 03 7F\n90 10 7F\nBF 10 7F\n9F 11 7F\n' > "$T_PANEL"; start; want 'other buttons' in_engine
want 'what the panel said is in the log' grep -q 'VIEW not pressed (9F 10); buttons the control panel spoke of: 9F 03 7F,90 10 7F,9F 11 7F' "$W/log"
want 'the port is closed' grep -qx closed "$T_CALLS.amidi"
over; rm -f "$W/snd/platform-ff190000.serial"; boot; start; want 'no panel port' in_engine; over
echo 'PASS button'
# A Gen-2 activation can start the panel listener while the stock Engine still
# owns the port.  The first VIEW event must survive into pre, even if the panel
# is silent by then; cm_button consumes the saved stream and ends the listener.
echo button > "$set_file"
board NH10; boot; : > "$W/snd/platform-ff190000.serial"; printf '9F 10 7F\n' > "$T_PANEL"
sh "$GUARD" panel-listen >> "$W/log" 2>&1 & pids+=("$!")
for _ in {1..50}; do [ -e "$R/enginex/computer-mode-panel-hit" ] && break; sleep .1; done
want 'the early listener saw VIEW' test -e "$R/enginex/computer-mode-panel-hit"
: > "$T_PANEL"
start; want 'an early VIEW enters Computer Mode' in_computer_mode
want 'the early listener port is closed' no pgrep -f "$B/amidi" > /dev/null
want 'the early listener timing is logged' grep -q 'listened from second .* to second .* after power-on; VIEW heard at second ' "$W/log"
want 'the early listener files are gone' sh -c '[ ! -d "$1" ] || [ -z "$(find "$1" -maxdepth 1 -name "computer-mode-panel*" -print -quit)" ]' sh "$R/enginex"
over; rm -f "$W/reason"
echo 'PASS early listener'
# A busy panel port must not shorten the ordinary three-second listener. The
# early listener has already spent time retrying, but pre still opens its own
# full window when no press was heard.
echo button > "$set_file"
board NH10; boot; : > "$W/snd/platform-ff190000.serial"; : > "$T_PANEL"
sh "$GUARD" panel-listen >> "$W/log" 2>&1 & pids+=("$!"); sleep 2
start; want 'a busy early port keeps the full listener' test "$(grep -o -- ' -d' "$T_CALLS.amidi" | wc -l)" -ge 2
over; rm -f "$W/reason"
echo 'PASS busy port keeps full window'

# A RawMIDI port is exclusive and the kernel releases it even on SIGKILL.
# flock models that lifetime without access to real MIDI hardware.
handoff_fail=0
for mode in slow hung transient; do
    echo button > "$set_file"
    board NH10; boot; : > "$W/snd/platform-ff190000.serial"
    printf '9F 10 7F\n' > "$T_PANEL"
    export T_MIDI_HANDOFF=$mode
    early_pid=
    if [ "$mode" != transient ]; then
        T_MIDI_EARLY=1 sh "$GUARD" panel-listen >> "$W/log" 2>&1 & listener=$!
        for _ in {1..50}; do [ -s "$T_CALLS.early-pid" ] && break; sleep .05; done
        if [ ! -s "$T_CALLS.early-pid" ]; then
            kill "$listener" 2>/dev/null || :; wait "$listener" 2>/dev/null || :
            fail 'early listener did not start'
        fi
        read -r early_pid < "$T_CALLS.early-pid"
        want 'fixture early reader holds the MIDI port' no flock -n "$T_CALLS.midi-port" true
    fi
    start
    leaked=0
    if [ -n "$early_pid" ] && kill -0 "$early_pid" 2>/dev/null; then
        if [ "$mode" = hung ]; then
            echo 'FAIL hung early MIDI reader survived the handoff'; handoff_fail=1; leaked=1
        fi
        kill -KILL "$early_pid" 2>/dev/null || :
    fi
    if [ -n "$early_pid" ]; then wait "$listener" 2>/dev/null || :; fi
    if ! in_computer_mode; then
        echo "FAIL $mode MIDI handoff lost the VIEW press"; handoff_fail=1
    elif [ "$leaked" = 0 ]; then
        echo "PASS $mode MIDI handoff heard VIEW"
    fi
    if [ "$mode" = transient ]; then want 'ordinary reader initially found the port busy' test -e "$T_CALLS.midi-busy"; fi
    if [ "$handoff_fail" = 0 ]; then want 'MIDI port is available after handoff' flock -n "$T_CALLS.midi-port" true; fi
    unset T_MIDI_HANDOFF
    over; rm -f "$W/reason"
done
[ "$handoff_fail" = 0 ] || fail 'slow, hung and briefly busy MIDI handoffs must keep the VIEW window'

# If pre never arrives, the listener expires and removes its run files by
# itself. This covers a failed activation or a refused engine restart.
echo button > "$set_file"
board NH10; boot; : > "$W/snd/platform-ff190000.serial"; : > "$T_PANEL"
ENGINEX_COMPUTER_MODE_PANEL_MAX=1 sh "$GUARD" panel-listen >> "$W/log" 2>&1 & timeout_pid=$!; pids+=("$timeout_pid")
for _ in {1..30}; do ! kill -0 "$timeout_pid" 2>/dev/null && break; sleep .1; done
want 'listener expires without pre' sh -c '! kill -0 "$1" 2>/dev/null' sh "$timeout_pid"
want 'expired listener leaves no files' sh -c '[ ! -d "$1" ] || [ -z "$(find "$1" -maxdepth 1 -name "computer-mode-panel*" -print -quit)" ]' sh "$R/enginex"
echo 'PASS listener timeout'
# a panel whose port hangs holds nothing up, neither the button's three seconds nor the way in
: > "$W/snd/platform-ff190000.serial"
for word in button always; do
    rm -f "$try"; echo $word > "$set_file"; boot; from=$SECONDS
    T_HANGS=1 start
    [ $((SECONDS - from)) -le 12 ] || fail "$word: a hanging panel took $((SECONDS - from)) s"
    if [ $word = button ]; then want 'a hanging panel: Engine' in_engine; else want 'a hanging panel: Computer Mode' in_computer_mode; fi
    over
    want "$word: nothing of it is left" no pgrep -f "$B/amidi" > /dev/null
done
echo 'PASS a control panel that hangs'
[ ! -e /run/enginex/computer-mode ] || fail 'the test wrote to the host'
want 'Gen-2 activation has an out-of-service early listener' grep -q 'enginex-computer-mode-panel.service' "$ROOT/tools/az01-packer/build-data-bundle.py"
want 'activation gates the listener on button' grep -q 'computer_mode_panel=1' "$ROOT/tools/az01-packer/build-data-bundle.py"
want 'safe mode never starts the listener' grep -q 'if \[ "\$#" = 0 \] && ! safe_mode' "$ROOT/tools/az01-packer/build-data-bundle.py"
echo 'PASS all'
