#!/bin/bash
# Sandbox only, build host (native armhf): every button, knob and fader of a board's own panel in the real 5.4.0 Engine, without
# and with Shift, with a track on two decks, once with the stock QML files and once with the UI pack, EngineX's service and every
# option that touches a button switched on. Engine loads the board's controller file as on a deck (fx-led-sandbox.sh,
# panel_identity.py). PASS: Engine lives to the end both times and the run with the pack has no message that the run with the
# stock files does not have. About three minutes a board.
#   bash tools/az01-packer/panel-sweep.sh <new-private-dir> [board ...]        (default: every board below that the lab has an image of)
# Not JP14: its panel also reports the firmware of the platter motor, which the stand-in does not, and Engine quits to update it.
# Run it before a release and after a change of a file under ControlSurfaceModules/ or airAssignments/, in the build host's
# enginex-run sandbox slot. PANEL_SWEEP_PACKS=<build_packs output> and PANEL_SWEEP_SUITE=<armhf enginex-suite> take what is already
# built (PANEL_SWEEP_SUITE64 and PANEL_SWEEP_HOOK64 the same for the 64-bit boards JP24 and RMZ2); PANEL_SWEEP_SETTINGS=<settings.conf text> sets other options ("" = EngineX as installed).
. "${ENGINEX_MIGRATION:-$(git rev-parse --show-toplevel)/rootfs-overlay/usr/libexec/enginex-migration}"
ENGINEX_LAB=${ENGINEX_LAB:-$legacy_lab}
export ENGINEX_LAB
set -euo pipefail
REPO=$(cd "$(dirname "$0")/../.." && pwd)
W=$(realpath -m "${1:?new private sandbox directory required}")
shift
[ ! -e "$W" ] || { echo "refusing existing $W" >&2; exit 1; }
boards=("$@")
if [ $# = 0 ]; then
    boards=(JC11 JC16 NH08 JP07 JP08 JP11 JP13 JP20 JP21)
    for b in JC11S:PRIME4PLUS JP11S:PRIMEGOPLUS NH08S:MIXSTREAMPROPLUS NH10:MIXSTREAMPROGO JP24:PRIME4G2 RMZ2:SYSTEMONE; do
        [ ! -f "$ENGINEX_LAB/fw-5.4.0-gen2/${b#*:}-5.4.0-Update.img" ] || boards+=("${b%%:*}")
    done
fi
mkdir -p "$W"
packs=${PANEL_SWEEP_PACKS:-}
if [ -z "$packs" ]; then
    packs=$W/packs
    python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$ENGINEX_LAB/5.4.0/qrc" --out "$packs" > "$W/packs.log"
fi
suite32=${PANEL_SWEEP_SUITE:-} suite64=${PANEL_SWEEP_SUITE64:-} hook64=${PANEL_SWEEP_HOOK64:-}
case " ${boards[*]} " in *" JP24 "* | *" RMZ2 "*)
    if [ -z "$suite64" ]; then
        suite64=$W/enginex-suite64
        (cd "$REPO" && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o "$suite64" ./cmd/enginex-suite)
    fi
    if [ -z "$hook64" ]; then
        hook64=$W/libengine-ui-hook64.so
        (cd "$REPO/tools/ui-mod" && CROSS= OUT="$hook64" sh build.sh) > "$W/hook64.log" 2>&1
    fi ;;
esac
if [ -z "$suite32" ] && [ -n "$(printf '%s\n' "${boards[@]}" | grep -vx -e JP24 -e RMZ2)" ]; then
    suite32=$W/enginex-suite
    (cd "$REPO" && GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$suite32" ./cmd/enginex-suite)
fi
everything='beat_jump_pads=1
eq_mode_badges=1
playlist_buttons=1
fine_tempo_mode=1
fine_tempo_range=4
fx_off_on_load=1
fx_knob_step=2
fx_select_timeout_ms=1500
beatfx_hidden=Riser,Crush
hot_cue_parameter_stems=1
jog_invert_left=1
jog_invert_right=1
jog_nudge_curve=cdj
jog_nudge_max=150
led_brightness=50
pitch_bend_beat_jump=1
restore_bpm_on_unsync=1
roll_hide_triplets=1
stems_eq_mode=1
stems_fx=1
swap_loop_order=1
sync_guard_pct=10
upfader_echo=1
crossfader_reverse=1
color_fx_engine=new
pioneer_fx=dub_echo
deck_bar_action=beatjump
'
settings=${PANEL_SWEEP_SETTINGS-$everything}
# What Engine said about QML, without times, lines and numbers. A picture that cannot be opened is a matter of this sandbox.
kinds() {
    grep -aE 'ControlSurfaceModules|airAssignments|AssignmentFiles|Skins/|TypeError|ReferenceError|Error:|is not defined|binding loop|Unable to assign' "$1" \
        | grep -av 'SWEEP\|QML QQuickImage: ' \
        | sed -E 's/ +\[20[0-9-]+T.*//; s/^\[.\] //; s/\.qml:[0-9:]+/.qml/; s/0x[0-9a-f]+/0xN/g; s/[0-9]+(\.[0-9]+)?/N/g' | sort -u || true
}
bad=0
for b in "${boards[@]}"; do
    case "$b" in JC11 | JC11S) card="PRIME 4 Audio" ;; JP08 | JP13 | JP14) card=JP07 ;; JP11S) card=JP11 ;; NH08S) card=NH08 ;; *) card=$b ;; esac
    rootfs= suite=$suite32 hook=
    case "$b" in JP24 | RMZ2) suite=$suite64 hook=$hook64 ;; esac
    for arm in stock pack; do
        (
            if [ "$arm" = stock ]; then export FXLED_STOCK=1; else export FXLED_SUITE=$suite FXLED_SETTINGS=$settings; fi
            FXLED_BOARD=$b FXLED_CARD=$card FXLED_PACKS=$packs FXLED_ROOTFS=$rootfs FXLED_HOOK=$hook FXLED_SECONDS=300 \
                bash "$REPO/tools/az01-packer/fx-led-sandbox.sh" "$W/$b-$arm" "$REPO/tools/az01-packer/panel-sweep-probe.qml" > "$W/$b-$arm.log" 2>&1
        ) || { tail -3 "$W/$b-$arm.log"; }
        rootfs=$W/$b-stock/rootfs.ext2
        kinds "$W/$b-$arm/run/engine.log" > "$W/$b-$arm.kinds" 2>/dev/null
    done
    new=$(comm -13 "$W/$b-stock.kinds" "$W/$b-pack.kinds")
    end=$(grep -alF 'SWEEP DONE|' "$W/$b-stock/run/engine.log" "$W/$b-pack/run/engine.log" 2>/dev/null | wc -l || true)
    sent=$(grep -ac ' OUT ' "$W/$b-pack/run/trace.log" 2>/dev/null || true)
    # A panel Engine did not take gets a handful of identity requests and nothing else.
    if [ "$end" = 2 ] && [ -z "$new" ] && [ "${sent:-0}" -gt 60 ]; then
        echo "PANEL SWEEP PASS|$b|$(wc -l < "$W/$b-stock.kinds") kinds of messages, all of them stock's|panel messages=$sent|$(grep -aoE 'strip mode changes=[0-9]+' "$W/$b-pack/run/engine.log")|"
    else
        bad=1
        echo "PANEL SWEEP FAIL|$b|runs that reached the end=$end of 2|panel messages=${sent:-0}|"
        [ -z "$new" ] || printf '    only with the pack: %s\n' "$new"
    fi
    rm -f "$W/$b-stock/rootfs.ext2" "$W/$b-pack/rootfs.ext2"
done
exit $bad
