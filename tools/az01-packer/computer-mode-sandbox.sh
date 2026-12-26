#!/usr/bin/env bash
# Straight into Computer Mode at power-on (#571) on a whole unit: gen2-start-sandbox.sh with the image's own systemd as PID 1, the real
# official start scripts (engine, remote-screen.sh), the real Engine and this checkout's engine-ui-guard and boot-activate.sh.
# Stand-ins, because there is no such hardware: planck-remote-screen (says when it is up, ends when told), amidi (writes down what the panel
# is told) and the drive service with one drive that is mounted before our starter runs. Sandbox only, never ships.
# START_CPU=25 gives the times of about a real SC LIVE 4 (see gen2-start-sandbox.sh); then give START_SECONDS=150 too.
#   enginex-run sandbox -- computer-mode-sandbox.sh <prepared work> <case>      (root, ARM build host; about a minute a case)
# Cases (each a boot or two, results in <work>/cm-<case>.txt, exit code 1 with a FAIL in it):
#   off      no setting: how long the DJ software takes (from the start of its service to its screens)
#   always   a drive is in; Computer Mode; Exit brings the DJ software; how long Computer Mode takes
#   cut      Computer Mode, the plug is pulled after a few seconds; the next start is the DJ software, and Computer Mode counts again after it
#   next     Computer Mode, the plug is pulled; the next start is the DJ software, the setting is off
#   crash    planck-remote-screen of the image itself, which cannot run here: the DJ software comes by itself, no safe mode
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd) REPO=$(cd "$(dirname "$0")/../.." && pwd)
if [ "${CM_INSIDE:-}" = 1 ]; then # run by gen2-start-sandbox.sh in the unit's name spaces: $R its root, $D the boot's folder
    sc() { chroot "$R" /usr/bin/env SYSTEMD_IGNORE_CHROOT=1 "$@"; }
    if [ "$CM_CASE" = crash ]; then mount --bind "$D/lower/usr/bin/planck-remote-screen" "$R/usr/bin/planck-remote-screen"
    else mount --bind "$D/../cm-planck" "$R/usr/bin/planck-remote-screen"; fi
    mkdir -p "$R/dev/snd/by-path"; : > "$R/dev/snd/by-path/platform-ff190000.serial"
    mount --bind "$D/../cm-amidi" "$R/usr/bin/amidi"
    if [ "$CM_CASE" = always ]; then
        for _ in $(seq 400); do [ -S "$R/run/dbus/system_bus_socket" ] && break; sleep .05; done
        mkdir -p "$D/drives/STICK/Contents"
        python3 "$HERE/edisksd_fixture.py" "$R" "$D/drives" 18001 STICK > "$D/drives.log" 2>&1 &
        for _ in $(seq 200); do grep -q ready "$D/drives.log" && break; sleep .05; done
        sc busctl --system call io.github.inmusicdev.edisksd /io/github/inmusicdev/edisksd/sda1 io.github.inmusicdev.edisksd.Filesystem Mount 'a{sv}' 0
        grep ' /media/STICK ' "$R/proc/1/mounts"
    fi
    ( for _ in $(seq 1600); do
          a=$(cat "$R/data/enginex/ui/boot-ready" 2>/dev/null) && [ -n "$a" ] && [ "$a" = "$(cat "$R/data/enginex/ui/boot-token" 2>/dev/null)" ] && { sc logger 'SANDBOX main view ready'; break; }
          sleep .05
      done ) &
    : > "$R/tmp/sandbox-go" # on the overlay until systemd mounts /tmp; written again below
    for _ in $(seq 600); do
        [ -e "$R/tmp/sandbox-go" ] || : > "$R/tmp/sandbox-go"
        grep -q 'SANDBOX planck up' "$R/tmp/sandbox-planck" 2>/dev/null && break
        sleep .05
    done
    [ -e "$R/tmp/sandbox-planck" ] || { wait; exit 0; }
    cp "$R/tmp/sandbox-planck" "$D/planck.txt"; cp "$R/tmp/sandbox-amidi" "$D/amidi.txt"
    ls -A "$R/data/enginex/ui" > "$D/ui-in-computer-mode.txt"
    sleep "${CM_STAY:-4}"
    : > "$R/tmp/sandbox-planck-exit"
    wait
    exit 0
fi
W=$(realpath "${1:?prepared work directory required}") CASE=${2:?case required}
OUT=$W/cm-$CASE.txt; : > "$OUT"
BOARD=$(cat "$W/board")
say() { echo "$BOARD $CASE: $*" | tee -a "$OUT"; }
check() { local what=$1; shift; if "$@"; then say "PASS $what"; else say "FAIL $what"; fi; }
no() { ! "$@"; }
cat > "$W/cm-planck" <<'SH'
#!/bin/sh
[ "$1" != --update ] || exit 0
echo "SANDBOX planck up: reason $(cat /tmp/engine-quit-reason), drives: $(grep -c ' /media/[^a]' /proc/self/mounts)" | tee /tmp/sandbox-planck
until [ -e /tmp/sandbox-planck-exit ]; do sleep .05; done
SH
printf '#!/bin/sh\necho "$*" >> /tmp/sandbox-amidi\n' > "$W/cm-amidi"; chmod 0755 "$W/cm-planck" "$W/cm-amidi"
DATA=enginex/start-computer-mode
FILES="$REPO/rootfs-overlay/etc/enginex/engine-ui-guard:bin/engine-ui-guard"
[ "$BOARD" != JP07 ] || FILES=
boot() { # <name> <from> <word or -> [variables...]
    local name=$1 from=$2 word=$3; shift 3
    rm -rf "${W:?}/$name"
    printf '%s\n' "$word" > "$W/cm-word"
    env FROM="$from" START_REPO="$REPO" START_FILES="$FILES" START_DATA="$([ "$word" = - ] || echo "$W/cm-word:$DATA")" START_INSIDE="$HERE/$(basename "$0")" CM_INSIDE=1 CM_CASE="$CASE" \
        START_SECONDS="${START_SECONDS:-80}" "$@" bash "$HERE/gen2-start-sandbox.sh" "$W" boot "$name" > "$W/$name.log" 2>&1
    tail -n 25 "$W/$name.log" | grep -v '^ ' | head -n 4
}
J() { echo "$W/$1/journal.txt"; }
at() { grep -aE "$2" "$(J "$1")" | head -n "${3:-1}" | tail -n 1 | sed -n 's/^\[ *\([0-9.]*\)\].*/\1/p'; }
# The service's own start: the second one on a second-generation unit, where the official Engine starts first.
ours() { [ "$BOARD" = JP07 ] && at "$1" 'systemd\[1\]: Starting (engine.service|Engine)' || at "$1" 'systemd\[1\]: Starting (engine.service|Engine)' 2; }
data_has() { grep -q " \./$2\$" "$W/$1/data.sha256"; }
between() { awk -v a="$1" -v b="$2" 'BEGIN{ if (a == "" || b == "") print "?"; else printf "%.2f", b - a }'; }
screens='engine-ui-hook: .*packs/.*: [0-9]+ files'
ready='SANDBOX main view ready'
case $CASE in
off)
    boot cm-off "" - START_UNTIL="$ready" START_AFTER=1
    check 'the DJ software starts' grep -aqE "$ready" "$(J cm-off)"
    check 'nothing is said about Computer Mode' no grep -aq 'Computer Mode at the start' "$(J cm-off)"
    say "INFO service start to the main view $(between "$(ours cm-off)" "$(at cm-off "$ready")") s" ;;
always)
    boot cm-always "" always START_HOLD=1 START_UNTIL="$ready" START_AFTER=1
    j=$(J cm-always)
    check 'Computer Mode, with the official reason and no drive in' grep -aq 'SANDBOX planck up: reason ControllerMode, drives: 0' "$j"
    check 'the drive was in before, and was taken off by the drive service' grep -q '^unmount STICK' "$W/cm-always/drives.log"
    check 'the panel hears greeting and goodbye' [ "$(grep -Ec '^-p hw:/dev/snd/by-path/platform-ff190000.serial -S (F0( [0-9A-Fa-f]{2})+ F7|[89][0-9A-F]( [0-9A-F]{2}){2})$' "$W/cm-always/amidi.txt")" = 2 ]
    check 'no attempt of Engine is counted meanwhile' no grep -qx 'boot-token' "$W/cm-always/ui-in-computer-mode.txt"
    check 'Exit: the DJ software comes' awk -v a="$(at cm-always 'SANDBOX planck up')" -v b="$(at cm-always "$ready")" 'BEGIN{exit !(a != "" && b > a)}'
    check 'once per power-on' [ "$(grep -ac 'SANDBOX planck up' "$j")" = 1 ]
    check 'no safe mode, no crash' no grep -aqE 'in safe mode|Engine restarts in|crash-loop' "$j"
    say "INFO service start to planck-remote-screen $(between "$(ours cm-always)" "$(at cm-always 'SANDBOX planck up')") s; Exit to the DJ software's main view $(between "$(at cm-always 'Remote Screen App exited')" "$(at cm-always "$ready")") s" ;;
cut | next)
    word=always; [ "$CASE" = cut ] || word=next
    boot "cm-$CASE" "" $word START_UNTIL='SANDBOX planck up' START_AFTER=2
    check 'Computer Mode' grep -aq 'SANDBOX planck up' "$(J "cm-$CASE")"
    boot "cm-$CASE-2" "cm-$CASE" -
    check 'after the pulled plug: the DJ software' grep -aqE "$screens" "$(J "cm-$CASE-2")"
    check 'and no Computer Mode' no grep -aq 'SANDBOX planck up' "$(J "cm-$CASE-2")"
    if [ "$CASE" = next ]; then check 'the setting is off' no data_has cm-next-2 $DATA
    else
        check 'the setting stays' data_has cm-cut-2 $DATA
        boot cm-cut-3 cm-cut-2 - START_UNTIL='SANDBOX planck up' START_AFTER=1
        check 'the start after that is Computer Mode again' grep -aq 'SANDBOX planck up' "$(J cm-cut-3)"
    fi ;;
crash)
    boot cm-crash "" always
    j=$(J cm-crash)
    check 'the official program cannot run here' grep -aq 'Remote Screen App crashed' "$j"
    check 'the DJ software comes by itself' grep -aqE "$screens" "$j"
    check 'and it is said why' grep -aq 'its program does not stay up' "$j"
    check 'no safe mode' no grep -aqE 'in safe mode|crash-loop' "$j"
    say "INFO service start to the DJ software's screens $(between "$(ours cm-crash)" "$(at cm-crash "$screens")") s" ;;
*) echo "unknown case $CASE" >&2; exit 2 ;;
esac
! grep -q FAIL "$OUT"
