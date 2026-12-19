#!/bin/sh
# EngineX Gen-1 Turbo Real-Deck Stability & Thermal Stress Test
# Tests 1608, 1704, and 1800 MHz (default 2 hours per clock = 7200 s) with active
# playback and an automated browse + layer-switch loop.
#
# Usage:
#   sh turbo-stress.sh [--duration-sec 7200] [--clocks "1608 1704 1800"] \
#       [--log-dir /data/enginex/logs/turbo-stress] [--sample-sec 5] [--dry-run]
#
# Safety:
# - Never writes voltages or modifies DTB directly; requires Turbo DTB already booted
#   for 1704 / 1800 MHz (skips clocks not present in scaling_available_frequencies).
# - Enforces an 80 C thermal cap warning / throttle record and aborts immediately
#   if temperature reaches 88 C (emergency cutoff).
# - Always restores original scaling_min_freq, scaling_max_freq, and governor on exit.
# - POSIX sh (BusyBox ash compatible on Gen-1 decks).
set -u
export LC_ALL=C

DURATION=7200
CLOCKS="1608 1704 1800"
LOG_DIR="${ENGINEX_TURBO_LOG_DIR:-/data/enginex/logs/turbo-stress}"
SAMPLE_SEC=5
DRY_RUN=0
SYS="${ENGINEX_SYS_ROOT:-/sys}"
PROC="${ENGINEX_PROC_ROOT:-/proc}"
API_URL="${ENGINEX_API_URL:-http://127.0.0.1:8080}"
TEMP_GUARD_MC=80000
TEMP_ABORT_MC=88000

while [ "$#" -gt 0 ]; do
    case "$1" in
        --duration-sec) DURATION=${2:?}; shift 2 ;;
        --clocks) CLOCKS=${2:?}; shift 2 ;;
        --log-dir) LOG_DIR=${2:?}; shift 2 ;;
        --sample-sec) SAMPLE_SEC=${2:?}; shift 2 ;;
        --dry-run) DRY_RUN=1; shift ;;
        -h|--help)
            sed -n '2,18p' "$0"
            exit 0
            ;;
        *) echo "turbo-stress: unknown option: $1" >&2; exit 2 ;;
    esac
done

case $DURATION in ''|*[!0-9]*) echo "turbo-stress: invalid --duration-sec" >&2; exit 2 ;; esac
case $SAMPLE_SEC in ''|*[!0-9]*|0) echo "turbo-stress: invalid --sample-sec" >&2; exit 2 ;; esac

mkdir -p "$LOG_DIR" || { echo "turbo-stress: cannot create $LOG_DIR" >&2; exit 1; }
STAMP=$(date +%Y%m%d-%H%M%S 2>/dev/null || echo run)
RUN_DIR="$LOG_DIR/$STAMP"
mkdir -p "$RUN_DIR" || exit 1
SUMMARY="$RUN_DIR/summary.txt"

read_val() {
    [ -r "$1" ] && IFS= read -r "$2" < "$1" 2>/dev/null && return 0
    eval "$2="
    return 1
}

hottest_temp_mc() {
    hot=0
    for z in "$SYS"/class/thermal/thermal_zone*/temp; do
        read_val "$z" t || continue
        case $t in ''|*[!0-9]*) continue ;; esac
        [ "$t" -gt "$hot" ] && hot=$t
    done
    printf '%s\n' "$hot"
}

engine_pid() {
    for p in "$PROC"/[0-9]*; do
        [ -r "$p/comm" ] || continue
        read_val "$p/comm" c || continue
        if [ "$c" = "Engine" ]; then
            printf '%s\n' "${p##*/}"
            return 0
        fi
    done
    return 1
}

read_xruns() {
    if [ "$DRY_RUN" = 1 ]; then
        printf '0\n'
        return 0
    fi
    if command -v curl >/dev/null 2>&1; then
        raw=$(curl -sf --max-time 2 "$API_URL/v1/enginex/audio-xruns" 2>/dev/null || true)
        cnt=$(printf '%s\n' "$raw" | sed -n 's/.*"xruns"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p' | head -n 1)
        case $cnt in ''|*[!0-9]*) printf '0\n' ;; *) printf '%s\n' "$cnt" ;; esac
        return 0
    fi
    printf '0\n'
}

read_throttles() {
    total=0
    for c in "$SYS"/class/thermal/cooling_device*/cur_state; do
        read_val "$c" v || continue
        case $v in ''|*[!0-9]*) continue ;; esac
        total=$((total + v))
    done
    printf '%s\n' "$total"
}

# Save original cpufreq state for restoration
CPU0="$SYS/devices/system/cpu/cpu0/cpufreq"
ORIG_GOV=
ORIG_MIN=
ORIG_MAX=
read_val "$CPU0/scaling_governor" ORIG_GOV || :
read_val "$CPU0/scaling_min_freq" ORIG_MIN || :
read_val "$CPU0/scaling_max_freq" ORIG_MAX || :

restore_clocks() {
    [ "$DRY_RUN" = 1 ] && return 0
    for cpu in 0 1 2 3; do
        d="$SYS/devices/system/cpu/cpu$cpu/cpufreq"
        [ -d "$d" ] || continue
        [ -z "$ORIG_GOV" ] || printf '%s\n' "$ORIG_GOV" > "$d/scaling_governor" 2>/dev/null || :
        [ -z "$ORIG_MAX" ] || printf '%s\n' "$ORIG_MAX" > "$d/scaling_max_freq" 2>/dev/null || :
        [ -z "$ORIG_MIN" ] || printf '%s\n' "$ORIG_MIN" > "$d/scaling_min_freq" 2>/dev/null || :
    done
}
trap restore_clocks EXIT INT TERM

set_target_clock() {
    khz=$1
    [ "$DRY_RUN" = 1 ] && return 0
    for cpu in 0 1 2 3; do
        d="$SYS/devices/system/cpu/cpu$cpu/cpufreq"
        [ -d "$d" ] || continue
        printf '%s\n' performance > "$d/scaling_governor" 2>/dev/null || :
        printf '%s\n' "$khz" > "$d/scaling_max_freq" 2>/dev/null || :
        printf '%s\n' "$khz" > "$d/scaling_min_freq" 2>/dev/null || :
    done
}

# Trigger a lightweight browse / layer-switch UI pulse via local API (when available).
ui_stress_pulse() {
    [ "$DRY_RUN" = 1 ] && return 0
    step=$1
    if command -v curl >/dev/null 2>&1; then
        # Read-only status poll + UI busy hint to exercise browse/layer loop safely without altering audio
        curl -sf --max-time 2 "$API_URL/v1/enginex/ui" >/dev/null 2>&1 || :
        if [ $((step % 2)) -eq 0 ]; then
            curl -sf --max-time 2 -X POST "$API_URL/v1/enginex/ui-busy?kind=browse" >/dev/null 2>&1 || :
        else
            curl -sf --max-time 2 -X POST "$API_URL/v1/enginex/ui-busy?kind=layer" >/dev/null 2>&1 || :
        fi
    fi
}

avail=
read_val "$CPU0/scaling_available_frequencies" avail || :
{
    printf 'EngineX Gen-1 Turbo Stress Test (%s)\n' "$STAMP"
    printf 'Duration per clock: %s s | Sample interval: %s s | Available freqs: %s\n' "$DURATION" "$SAMPLE_SEC" "${avail:-unknown}"
    printf 'Thermal guard: %s mC | Emergency abort: %s mC\n' "$TEMP_GUARD_MC" "$TEMP_ABORT_MC"
    printf '\n'
} | tee "$SUMMARY"

overall_rc=0
for mhz in $CLOCKS; do
    khz=$((mhz * 1000))
    csv="$RUN_DIR/clock-${mhz}mhz.csv"
    printf 'ts_epoch,elapsed_s,target_khz,cur_khz,max_khz,temp_mc,throttle_state,xruns_delta,engine_pid\n' > "$csv"

    if [ -n "$avail" ]; then
        case " $avail " in
            *" $khz "*) ;;
            *)
                printf 'CLOCK %4s MHz: SKIP (not in scaling_available_frequencies)\n' "$mhz" | tee -a "$SUMMARY"
                continue
                ;;
        esac
    fi

    echo "==> Testing ${mhz} MHz (${khz} kHz) for ${DURATION} s ..."
    set_target_clock "$khz"
    start_pid=$(engine_pid || echo "")
    start_xruns=$(read_xruns)
    max_temp=0
    throttle_events=0
    over_guard=0
    crashed=0
    aborted_temp=0
    elapsed=0
    step=0

    while [ "$elapsed" -lt "$DURATION" ]; do
        now_epoch=$(date +%s 2>/dev/null || echo "$elapsed")
        cur_khz=0
        max_khz=0
        read_val "$CPU0/scaling_cur_freq" cur_khz || :
        read_val "$CPU0/scaling_max_freq" max_khz || :
        temp_mc=$(hottest_temp_mc)
        thr=$(read_throttles)
        cur_xruns=$(read_xruns)
        dx=$((cur_xruns - start_xruns))
        [ "$dx" -ge 0 ] || dx=0
        cur_pid=$(engine_pid || echo "")

        [ "$temp_mc" -gt "$max_temp" ] && max_temp=$temp_mc
        [ "$thr" -gt 0 ] && throttle_events=$((throttle_events + 1))
        if [ "$temp_mc" -ge "$TEMP_GUARD_MC" ]; then
            over_guard=$((over_guard + 1))
        fi

        printf '%s,%s,%s,%s,%s,%s,%s,%s,%s\n' \
            "$now_epoch" "$elapsed" "$khz" "$cur_khz" "$max_khz" "$temp_mc" "$thr" "$dx" "${cur_pid:-none}" >> "$csv"

        if [ -n "$start_pid" ] && [ "$cur_pid" != "$start_pid" ]; then
            crashed=1
            break
        fi
        if [ "$temp_mc" -ge "$TEMP_ABORT_MC" ]; then
            aborted_temp=1
            # Drop immediately to 1608 MHz safety cap
            set_target_clock 1608000
            break
        fi

        ui_stress_pulse "$step"
        step=$((step + 1))
        rem=$((DURATION - elapsed))
        slp=$SAMPLE_SEC
        [ "$rem" -lt "$slp" ] && slp=$rem
        [ "$DRY_RUN" = 1 ] || sleep "$slp"
        elapsed=$((elapsed + slp))
    done

    end_xruns=$(read_xruns)
    xrun_delta=$((end_xruns - start_xruns))
    [ "$xrun_delta" -ge 0 ] || xrun_delta=0
    max_c=$((max_temp / 1000))
    status="PASS"
    reason=""
    if [ "$crashed" = 1 ]; then
        status="FAIL"; reason="engine-crash"
    elif [ "$aborted_temp" = 1 ]; then
        status="FAIL"; reason="thermal-abort(${max_c}C)"
    elif [ "$xrun_delta" -gt 0 ]; then
        status="FAIL"; reason="audio-xruns(${xrun_delta})"
    fi
    [ "$status" = "PASS" ] || overall_rc=1

    printf 'CLOCK %4s MHz: %s (elapsed=%ss max_temp=%sC throttle_samples=%s over_80C=%s xruns=%s%s)\n' \
        "$mhz" "$status" "$elapsed" "$max_c" "$throttle_events" "$over_guard" "$xrun_delta" \
        "${reason:+ reason=$reason}" | tee -a "$SUMMARY"
done

restore_clocks
printf '\nFull CSV logs: %s\n' "$RUN_DIR" | tee -a "$SUMMARY"
exit "$overall_rc"
