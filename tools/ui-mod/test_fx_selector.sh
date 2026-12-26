#!/bin/bash
# Native DSP checks. For this task run through remote-build on the build host.
set -euo pipefail
repo=$(cd "$(dirname "$0")/../.." && pwd)
work=${OUT_DIR:-$repo/out/fx-tests}
mkdir -p "$work"
for test in test_pioneer_selector test_dsp_smooth test_fx_ms test_ms_lazy test_jet_flanger; do
    for sanitizer in plain asan tsan; do
        flags=(-std=c11 -O1 -g -Wall -Wextra -Werror -pthread)
        case "$sanitizer" in
            asan) flags+=(-fsanitize=address,undefined -fno-sanitize-recover=undefined) ;;
            tsan) flags+=(-fsanitize=thread) ;;
        esac
        gcc "${flags[@]}" "$repo/tools/ui-mod/$test.c" -lm -o "$work/$test-$sanitizer"
        "$work/$test-$sanitizer" > "$work/$test-$sanitizer.log" 2>&1
        echo "$test $sanitizer PASS"
    done
done

arm_run=()
case "$(uname -m)" in
    arm*|aarch64) ;;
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
"$work/test_flanger_scope" > "$work/test_flanger_scope.log" 2>&1
echo "test_flanger_scope armhf PASS"
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
    "$repo/tools/ui-mod/test_px_phase_bands.c" -ldl -lpthread -lm -o "$work/test_px_phase_bands"
"$work/test_px_phase_bands" > "$work/test_px_phase_bands.log" 2>&1
echo "test_px_phase_bands armhf PASS"
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror -Wl,-z,max-page-size=4096 \
    "$repo/tools/ui-mod/test_px_stock_controls.c" -ldl -lpthread -lm -o "$work/test_px_stock_controls"
# PX_ENGINES="<5.4.0 Engine> <5.4.0-sclive4 Engine>": also proves the offsets in the two stock Engines (a release does).
"$work/test_px_stock_controls" ${PX_ENGINES:-} > "$work/test_px_stock_controls.log" 2>&1
echo "test_px_stock_controls armhf PASS"
arm-linux-gnueabihf-gcc -O2 -Wall -Wextra -Werror "$repo/tools/ui-mod/test_color_fx_hook.c" -ldl -lpthread -lm -o "$work/test_color_fx_hook"
run_armhf "$work/test_color_fx_hook" > "$work/test_color_fx_hook.log" 2>&1
echo "test_color_fx_hook armhf PASS"
arm-linux-gnueabihf-gcc -O2 -mfpu=neon-vfpv4 -Wall -Wextra -Werror "$repo/tools/ui-mod/test_reverb_time.c" -o "$work/test_reverb_time" -lm
"$work/test_reverb_time" > "$work/test_reverb_time.log" 2>&1
echo "test_reverb_time armhf PASS"
for arch in AZ04 armhf; do
    compiler=gcc; if [ "$arch" = armhf ]; then compiler=arm-linux-gnueabihf-gcc; fi
    "$compiler" -O2 "$repo/tools/ui-mod/test_ms_master_hook.c" -ldl -lpthread -lm -o "$work/test_ms_master_hook-$arch"
    if [ "$arch" = armhf ]; then
        run_armhf "$work/test_ms_master_hook-$arch" > "$work/test_ms_master_hook-$arch.log" 2>&1
    else
        "$work/test_ms_master_hook-$arch" > "$work/test_ms_master_hook-$arch.log" 2>&1
    fi
    echo "test_ms_master_hook $arch PASS"
    for contract in fast off; do
        extra=()
        if [ "$arch" = armhf ] && [ "$contract" = fast ]; then
            extra+=(-mcpu=cortex-a17 -mfpu=neon-vfpv4 -mfloat-abi=hard -fno-math-errno -fno-trapping-math)
        fi
        if [ "$contract" = off ]; then extra+=(-DGOLDEN_FP_OFF); fi
        "$compiler" -O2 "${extra[@]+"${extra[@]}"}" -ffp-contract="$contract" "$repo/tools/ui-mod/test_px_off_golden.c" -lm -o "$work/test_px_off_golden-$arch-$contract"
        if [ "$arch" = armhf ]; then
            run_armhf "$work/test_px_off_golden-$arch-$contract" > "$work/test_px_off_golden-$arch-$contract.log" 2>&1
        else
            "$work/test_px_off_golden-$arch-$contract" > "$work/test_px_off_golden-$arch-$contract.log" 2>&1
        fi
        echo "test_px_off_golden $arch $contract PASS"
    done
done
