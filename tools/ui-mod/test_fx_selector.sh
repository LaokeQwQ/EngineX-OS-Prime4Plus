#!/bin/bash
# Native DSP checks. For this task run through remote-build on the build host.
set -euo pipefail
repo=$(cd "$(dirname "$0")/../.." && pwd)
work=${OUT_DIR:-$repo/out/fx-tests}
mkdir -p "$work"
# Keep per-test logs, but also show the failing assertion or sanitizer trace
# on CI before its temporary directory is removed.
run_logged() {
    local log=$1 rc
    shift
    "$@" > "$log" 2>&1 || {
        rc=$?
        cat "$log" >&2
        return "$rc"
    }
}
for test in test_pioneer_selector test_dsp_smooth test_fx_ms test_ms_lazy test_jet_flanger; do
    for sanitizer in plain asan tsan; do
        flags=(-std=c11 -O1 -g -Wall -Wextra -Werror -pthread)
        case "$sanitizer" in
            asan) flags+=(-fsanitize=address,undefined -fno-sanitize-recover=undefined) ;;
            tsan) flags+=(-fsanitize=thread) ;;
        esac
        "${CC:-gcc}" "${flags[@]}" "$repo/tools/ui-mod/$test.c" -lm -o "$work/$test-$sanitizer"
        run_logged "$work/$test-$sanitizer.log" "$work/$test-$sanitizer"
        echo "$test $sanitizer PASS"
    done
done

arm_run=()
native_arch=$(uname -m)
case "$native_arch" in
    arm*) ;;
    *)
        if command -v qemu-arm >/dev/null 2>&1; then
            arm_run=(qemu-arm -L /usr/arm-linux-gnueabihf)
        else
            export QEMU_LD_PREFIX=/usr/arm-linux-gnueabihf
        fi
        ;;
esac
run_armhf() {
    if [ "${#arm_run[@]}" -gt 0 ]; then
        "${arm_run[@]}" "$@"
    else
        "$@"
    fi
}

arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
    "$repo/tools/ui-mod/test_flanger_scope.c" -ldl -lpthread -lm -o "$work/test_flanger_scope"
run_logged "$work/test_flanger_scope.log" run_armhf "$work/test_flanger_scope"
echo "test_flanger_scope armhf PASS"
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
    "$repo/tools/ui-mod/test_px_phase_bands.c" -ldl -lpthread -lm -o "$work/test_px_phase_bands"
run_logged "$work/test_px_phase_bands.log" run_armhf "$work/test_px_phase_bands"
echo "test_px_phase_bands armhf PASS"
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
    "$repo/tools/ui-mod/test_px_stock_controls.c" -ldl -lpthread -lm -o "$work/test_px_stock_controls"
# PX_ENGINES="<5.4.0 Engine> <5.4.0-sclive4 Engine>": also proves the offsets in the two stock Engines (a release does).
run_logged "$work/test_px_stock_controls.log" run_armhf "$work/test_px_stock_controls" ${PX_ENGINES:-}
echo "test_px_stock_controls armhf PASS"
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror "$repo/tools/ui-mod/test_color_fx_hook.c" -ldl -lpthread -lm -o "$work/test_color_fx_hook"
run_logged "$work/test_color_fx_hook.log" run_armhf "$work/test_color_fx_hook"
echo "test_color_fx_hook armhf PASS"
arm-linux-gnueabihf-gcc -O2 -mfpu=neon-vfpv4 -Wall -Wextra -Werror "$repo/tools/ui-mod/test_reverb_time.c" -o "$work/test_reverb_time" -lm
run_logged "$work/test_reverb_time.log" run_armhf "$work/test_reverb_time"
echo "test_reverb_time armhf PASS"
if [ "$native_arch" = aarch64 ]; then native_arch=AZ04; fi
for arch in "$native_arch" armhf; do
    compiler=${CC:-gcc}; if [ "$arch" = armhf ]; then compiler=arm-linux-gnueabihf-gcc; fi
    "$compiler" -O2 "$repo/tools/ui-mod/test_ms_master_hook.c" -ldl -lpthread -lm -o "$work/test_ms_master_hook-$arch"
    if [ "$arch" = armhf ]; then
        run_logged "$work/test_ms_master_hook-$arch.log" run_armhf "$work/test_ms_master_hook-$arch"
    else
        run_logged "$work/test_ms_master_hook-$arch.log" "$work/test_ms_master_hook-$arch"
    fi
    echo "test_ms_master_hook $arch PASS"
    for contract in fast off; do
        define=(); if [ "$contract" = off ]; then define=(-DGOLDEN_FP_OFF); fi
        # Keep the fixed references and additionally compare all five modes
        # against an independently built, pinned upstream copy in release CI.
        runner=()
        if [ "$arch" = armhf ]; then runner=(run_armhf); fi
        flags=(-std=gnu11 -U_FORTIFY_SOURCE -O2 -ffp-contract="$contract")
        base="$work/test_px_off_golden-$arch-$contract"
        if [ -n "${PX_REFERENCE_DIR:-}" ]; then
            if [ "$arch" = AZ04 ] && [ "$contract" = fast ] &&
               "$compiler" --version | grep -Fq '(Ubuntu 14.2.0-4ubuntu2~24.04.2) 14.2.0'; then
                define+=(-DPX_UBUNTU_GCC_14_2_AARCH64)
            fi
            "$compiler" "${flags[@]}" -DPX_HEADER_BASELINE "$PX_REFERENCE_DIR/test_px_off_golden.c" -lm -o "$base-upstream"
            run_logged "$base-upstream.log" "${runner[@]}" "$base-upstream"
        fi
        "$compiler" "${flags[@]}" "${define[@]}" "$repo/tools/ui-mod/test_px_off_golden.c" -lm -o "$base"
        run_logged "$base.log" "${runner[@]}" "$base"
        if [ -n "${PX_REFERENCE_DIR:-}" ]; then
            diff -u "$base-upstream.log" "$base.log"
            echo "PX matches upstream $arch $contract"
        fi
        echo "test_px_off_golden $arch $contract PASS"
    done
done
