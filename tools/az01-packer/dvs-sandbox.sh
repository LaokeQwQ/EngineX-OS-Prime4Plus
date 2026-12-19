#!/usr/bin/env bash
# Real-Engine JC11 (PRIME 4) DVS sandbox proof (#333).
#
# Feeds real vendor timecode audio (or synthesized Serato/Traktor timecode)
# into JC11's stock ALSA capture device (hw:0, 2ch S32_LE @ 44100 Hz) while
# running real unmodified PRIME 4 Engine 5.4.0 with libengine-ui-hook.so and
# our built UI pack, proving:
#   1. Deck 1 plays forward at record speed (+1.00x);
#   2. Deck 1 tracks pitch change (+8% -> +1.08x);
#   3. Deck 1 reverses (-1.00x);
#   4. Stopping the timecode stops Deck 1 dead;
#   5. A needle drop (+30 s jump to 40.0 s) relocks and Deck 1 jumps & follows;
#   6. ZERO timecode audio reaches ANY of the 8 output channels (Master, Booth,
#      Headphones, Zone) while the loaded 80 Hz musical track plays cleanly.
#
# Usage (on an ARM build host under flock /var/lock/enginex-heavy.lock):
#   bash tools/az01-packer/dvs-sandbox.sh <work-dir> [pioneer_cd|virtualdj_cd|serato_cd|traktor_a]
set -euo pipefail

REPO=$(cd "$(dirname "$0")/../.." && pwd)
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
HERE="$REPO/tools/az01-packer"
W=$(realpath -m "${1:?private sandbox directory required}")
SCENARIO="${2:-pioneer_cd}"
INNER="${3:-}"
LAB="${ENGINEX_LAB:-$legacy_lab}"
FIXTURES="${DVS_FIXTURE_CACHE:-/var/cache/enginex-dvs-fixtures}"

case "$SCENARIO" in
    pioneer_cd)   DVS_MODE="pioneer" ;;
    virtualdj_cd) DVS_MODE="auto" ;;
    serato_cd)    DVS_MODE="serato" ;;
    traktor_a)    DVS_MODE="traktor" ;;
    *) echo "Unknown scenario: $SCENARIO (use pioneer_cd|virtualdj_cd|serato_cd|traktor_a)" >&2; exit 2 ;;
esac

if [ "$INNER" != "--inner" ]; then
    [ "$(uname -m)" = "aarch64" ] || { echo "native ARM build host (aarch64) required" >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    mkdir -p "$W"

    IMG="$LAB/release-5.4.0.3/PRIME4-5.4.0.3-EngineX-OS-Denon-PRIME-4-JC11-Update.img"
    [ -f "$IMG" ] || { echo "missing JC11 firmware image: $IMG" >&2; exit 1; }

    echo "=== Unpacking JC11 firmware & building UI pack ($SCENARIO, mode=$DVS_MODE) ==="
    python3 "$HERE/az01_packer.py" unpack "$IMG" --output "$W/JC11" > "$W/unpack.json"
    python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$W/packs" > "$W/packs.log"

    echo "=== Building stream-sync (armhf) ==="
    ( . /etc/profile.d/buildtools.sh
      cd "$REPO" && GOCACHE="$W/gocache" GOFLAGS=-buildvcs=false GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o "$W/suite" ./cmd/enginex-suite )

    echo "=== Building standalone GPL-3.0 enginex-dvsd (armhf) ==="
    OUT="$W/enginex-dvsd" sh "$REPO/tools/dvs/build.sh"

    echo "=== Building sandbox ALSA fixture (armhf) ==="
    arm-linux-gnueabihf-gcc -O2 -shared -fPIC -Wall -Wextra -o "$W/dvs-sandbox-fixture.so" \
        "$HERE/dvs-sandbox-fixture.c" -ldl -lm

    echo "=== Generating 90s pure 80 Hz musical test track ==="
    python3 -I - "$W/dvs-track.wav" <<'PY'
import array, math, sys, wave
sr, dur = 44100, 90
n = sr * dur
buf = array.array('h', [0] * (n * 2))
for i in range(n):
    v = int(14000 * math.sin(2.0 * math.pi * 80.0 * i / sr))
    buf[i * 2] = v
    buf[i * 2 + 1] = v
with wave.open(sys.argv[1], 'wb') as w:
    w.setnchannels(2); w.setsampwidth(2); w.setframerate(sr); w.writeframes(buf.tobytes())
PY

    echo "=== Building 20s DVS timecode scenario WAV ($SCENARIO) ==="
    if [ "$SCENARIO" = "serato_cd" ] || [ "$SCENARIO" = "traktor_a" ]; then
        gcc -std=c11 -O2 -I"$REPO/third_party/xwax" -x c - "$REPO/third_party/xwax/"*.c -lm -o "$W/gen_tc" <<'CEOF'
#include "timecoder.h"
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif
int main(int argc, char **argv) {
    const char *prof = argv[1], *outp = argv[2];
    const struct timecode_def *def = NULL;
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && strcmp(d->name, prof) == 0) { def = d; break; }
    }
    if (!def) return 2;
    unsigned sr = 44100, dur = 60;
    size_t nf = sr * dur;
    size_t nbits = (size_t)dur * (size_t)def->resolution + 64;
    uint8_t *bits = malloc(nbits);
    unsigned st = def->seed;
    for (size_t k = 0; k < nbits; k++) {
        bits[k] = (uint8_t)((st >> (def->bits - 1)) & 1u);
        unsigned t = st & (def->taps | 1u), p = 0;
        while (t) { p ^= (t & 1u); t >>= 1; }
        st = (st >> 1) | (p << (def->bits - 1));
    }
    int sw_prim = (def->flags & TIMECODER_SWITCH_PRIMARY) != 0;
    int sw_ph = (def->flags & TIMECODER_SWITCH_PHASE) != 0;
    int sw_pol = (def->flags & TIMECODER_SWITCH_POLARITY) != 0;
    double ph0 = sw_pol ? M_PI : 0.0;
    int16_t *pcm = calloc(nf * 2, sizeof(int16_t));
    for (size_t i = 0; i < nf; i++) {
        double cyc = ((double)i / (double)sr) * (double)def->resolution;
        size_t k = (size_t)floor(cyc + 0.25);
        if (k >= nbits) k = nbits - 1;
        double amp = bits[k] ? 16000.0 : 7500.0;
        double ph = 2.0 * M_PI * cyc + ph0;
        double prim = amp * cos(ph);
        double sec = amp * sin(ph) * (sw_ph ? -1.0 : 1.0);
        pcm[i * 2 + 0] = (int16_t)lrint(sw_prim ? prim : sec);
        pcm[i * 2 + 1] = (int16_t)lrint(sw_prim ? sec : prim);
    }
    FILE *fp = fopen(outp, "wb");
    uint32_t data_sz = (uint32_t)(nf * 4), riff_sz = 36 + data_sz, br = sr * 4;
    uint16_t pcm_tag = 1, ch = 2, ba = 4, bps = 16;
    fwrite("RIFF", 1, 4, fp); fwrite(&riff_sz, 4, 1, fp); fwrite("WAVEfmt ", 1, 8, fp);
    uint32_t fsz = 16; fwrite(&fsz, 4, 1, fp);
    fwrite(&pcm_tag, 2, 1, fp); fwrite(&ch, 2, 1, fp); fwrite(&sr, 4, 1, fp);
    fwrite(&br, 4, 1, fp); fwrite(&ba, 2, 1, fp); fwrite(&bps, 2, 1, fp);
    fwrite("data", 1, 4, fp); fwrite(&data_sz, 4, 1, fp);
    fwrite(pcm, 4, nf, fp);
    fclose(fp);
    free(pcm); free(bits);
    return 0;
}
CEOF
        "$W/gen_tc" "$SCENARIO" "$W/src-tc.wav"
    elif [ "$SCENARIO" = "pioneer_cd" ]; then
        [ -f "$FIXTURES/rekordbox_Control_Signal.wav" ] || bash "$REPO/tools/dvs/fetch_fixtures.sh"
        ln -s "$FIXTURES/rekordbox_Control_Signal.wav" "$W/src-tc.wav"
    elif [ "$SCENARIO" = "virtualdj_cd" ]; then
        [ -f "$FIXTURES/timecode_vdj8cd.flac" ] || bash "$REPO/tools/dvs/fetch_fixtures.sh"
        flac -d -f --silent --until=1:00.00 -o "$W/src-tc.wav" "$FIXTURES/timecode_vdj8cd.flac" 2>/dev/null \
            || ffmpeg -v error -y -t 60 -i "$FIXTURES/timecode_vdj8cd.flac" "$W/src-tc.wav"
    fi

    # Build 20-second multi-phase scenario WAV:
    #   0.0-4.0s:  fwd 1.00x from tc 5.0s -> 9.0s
    #   4.0-8.0s:  +8% 1.08x from tc 9.0s -> 13.32s
    #   8.0-12.0s: rev -1.00x from tc 13.32s -> 9.32s
    #   12.0-15.0s: stop (digital silence)
    #   15.0-20.0s: needle drop to tc 40.0s, fwd 1.00x -> 45.0s
    python3 -I - "$W/src-tc.wav" "$W/dvs-scenario.wav" <<'PY'
import array, sys, wave

src_path, out_path = sys.argv[1], sys.argv[2]
with wave.open(src_path, 'rb') as w:
    sr = w.getframerate()
    assert sr == 44100 and w.getnchannels() == 2 and w.getsampwidth() == 2
    n_read = min(w.getnframes(), sr * 55)
    raw = array.array('h')
    raw.frombytes(w.readframes(n_read))

out = array.array('h')

def append_seg(start_s, dur_s, speed):
    n = int(round(dur_s * sr))
    if speed == 0.0:
        out.extend([0] * (n * 2))
        return
    max_i = (len(raw) // 2) - 2
    for i in range(n):
        pos = (start_s + (i / sr) * speed) * sr
        if pos < 0: pos = 0.0
        if pos > max_i: pos = float(max_i)
        idx = int(pos)
        f = pos - idx
        l = int(round((1.0 - f) * raw[idx * 2] + f * raw[(idx + 1) * 2]))
        r = int(round((1.0 - f) * raw[idx * 2 + 1] + f * raw[(idx + 1) * 2 + 1]))
        out.append(max(-32768, min(32767, l)))
        out.append(max(-32768, min(32767, r)))

append_seg(5.0,   4.0,  1.00)
append_seg(9.0,   4.0,  1.08)
append_seg(13.32, 4.0, -1.00)
append_seg(9.32,  3.0,  0.00)
append_seg(40.0,  5.0,  1.00)

with wave.open(out_path, 'wb') as w:
    w.setnchannels(2); w.setsampwidth(2); w.setframerate(sr); w.writeframes(out.tobytes())
print(f"Scenario built: {len(out)//2} frames ({len(out)//2/sr:.2f} s)")
PY

    export ENGINEX_OUTER_MNTNS ENGINEX_OUTER_NETNS
    ENGINEX_OUTER_MNTNS=$(readlink /proc/self/ns/mnt)
    ENGINEX_OUTER_NETNS=$(readlink /proc/self/ns/net)
    rc=0
    unshare -m -n -p -f --kill-child --propagation private bash "$0" "$W" "$SCENARIO" --inner || rc=$?
    echo "sandbox inner rc=$rc"

    echo "=== Verifying DVS sandbox results ($SCENARIO) ==="
    python3 -I - "$W" "$SCENARIO" <<'PY'
import re, sys

W, scenario = sys.argv[1], sys.argv[2]
eng_log = open(f"{W}/engine.log", "r", errors="replace").read()
leak_txt = open(f"{W}/dvs-leakage.txt", "r", errors="replace").read() if True else ""

frames = []
for m in re.finditer(
    r"DVSSBX\|F t=(\d+) p=([-\d.]+) tc=(\d) lk=(\d) sp=([-\d.]+) pf=([\w-]*) ns=(\d+)\|",
    eng_log,
):
    frames.append({
        "t": int(m.group(1)),
        "pos": float(m.group(2)),
        "touch": m.group(3) == "1",
        "locked": m.group(4) == "1",
        "pitch": float(m.group(5)),
        "profile": "" if m.group(6) == "-" else m.group(6),
        "needleSeq": int(m.group(7)),
    })

print(f"Captured {len(frames)} QML probe frames")
assert len(frames) >= 150, f"Too few frames ({len(frames)}); check {W}/engine.log"

def window_rate(t_lo, t_hi):
    sub = [f for f in frames if t_lo <= f["t"] <= t_hi and f["pos"] >= 0]
    assert len(sub) >= 5, f"Too few frames in [{t_lo}, {t_hi}]"
    dt = (sub[-1]["t"] - sub[0]["t"]) / 1000.0
    dp = (sub[-1]["pos"] - sub[0]["pos"]) / 1000.0
    return dp / dt, sub[0]["pos"], sub[-1]["pos"]

r_fwd, p0, p1 = window_rate(1200, 3600)
r_p8,  p2, p3 = window_rate(4800, 7600)
r_rev, p4, p5 = window_rate(8800, 11600)
r_stp, p6, p7 = window_rate(12800, 14700)
r_nd,  p8, p9 = window_rate(16500, 19600)

max_seq = max(f["needleSeq"] for f in frames)
profs = sorted({f["profile"] for f in frames if f["profile"]})
any_locked = any(f["locked"] for f in frames)

print(f"Profiles seen: {profs}, locked={any_locked}, max_needleSeq={max_seq}")
print(f"  Forward 1.00x (1.2-3.6s):  rate={r_fwd:+.3f}x  pos {p0:.0f} -> {p1:.0f} ms")
print(f"  Pitch   +8%   (4.8-7.6s):  rate={r_p8:+.3f}x  pos {p2:.0f} -> {p3:.0f} ms")
print(f"  Reverse -1.0x (8.8-11.6s): rate={r_rev:+.3f}x  pos {p4:.0f} -> {p5:.0f} ms")
print(f"  Stop    0.00x (12.8-14.7s): rate={r_stp:+.3f}x  pos {p6:.0f} -> {p7:.0f} ms (delta={abs(p7-p6):.1f} ms)")
print(f"  Needle  +30s  (16.5-19.6s): rate={r_nd:+.3f}x  pos {p8:.0f} -> {p9:.0f} ms")

print("--- Output Leakage Audit (all 8 channels) ---")
print(leak_txt.strip())

# Parse leakage report
kv = dict(re.findall(r"(\w+)=([-\d.]+)", leak_txt))
cap_peak = int(float(kv.get("capture_peak_in", "0")))
assert cap_peak > 5000, f"Timecode input not fed into capture: peak={cap_peak}"
max_1k = max(float(kv[f"ch{c}_1000_db"]) for c in range(8) if f"ch{c}_1000_db" in kv)
max_2k = max(float(kv[f"ch{c}_2000_db"]) for c in range(8) if f"ch{c}_2000_db" in kv)
print(f"Max timecode carrier across all 8 output ch: 1000Hz={max_1k:.2f} dBFS, 2000Hz={max_2k:.2f} dBFS")

errs = []
if not any_locked: errs.append("decoder never locked")
if scenario not in profs: errs.append(f"expected profile {scenario}, got {profs}")
if not (0.85 <= r_fwd <= 1.15): errs.append(f"fwd rate {r_fwd:.3f} out of [0.85, 1.15]")
if not (r_p8 > r_fwd + 0.03 and 0.95 <= r_p8 <= 1.25): errs.append(f"+8% rate {r_p8:.3f} vs fwd {r_fwd:.3f}")
if not (-1.15 <= r_rev <= -0.85): errs.append(f"rev rate {r_rev:.3f} out of [-1.15, -0.85]")
if abs(p7 - p6) > 35.0: errs.append(f"stop drifted {abs(p7-p6):.1f} ms")
if max_seq < 1: errs.append("needle drop never incremented needleSeq")
if not (37000.0 <= p8 <= 43500.0): errs.append(f"needle drop did not jump near 40000 ms (got {p8:.1f})")
if not (0.85 <= r_nd <= 1.15): errs.append(f"post-needle follow rate {r_nd:.3f} out of [0.85, 1.15]")
if max_1k > -50.0: errs.append(f"1000 Hz leakage detected: {max_1k:.2f} dBFS")
if max_2k > -50.0: errs.append(f"2000 Hz leakage detected: {max_2k:.2f} dBFS")

if errs:
    print("FAIL:", "; ".join(errs), file=sys.stderr)
    sys.exit(1)
print(f"PASS: JC11 real-Engine DVS sandbox ({scenario}) — speed, +8%, reverse, stop, needle drop, and zero output leakage verified!")
PY
    exit 0
fi

# --inner namespace body
if [ -z "${ENGINEX_OUTER_MNTNS:-}" ] || [ "$(readlink /proc/self/ns/mnt)" = "$ENGINEX_OUTER_MNTNS" ]; then
    echo "dvs-sandbox.sh: --inner is internal" >&2
    exit 2
fi

R="$W/root"
mount --make-rprivate /
mount -t proc proc /proc
ip link set lo up
mkdir -p "$R"
mount -o loop "$W/JC11/rootfs.ext2" "$R"
for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" \
    "$R/run/dbus" "$R/run/enginex" "$R/tmp/home" "$R/data/enginex/ui/packs" "$R/data/music"
chroot "$R" /bin/mkdir -p /var/volatile/tmp /var/volatile/log /var/volatile/cache
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done

mkdir -p "$R/dev/dri"
mount --bind /dev/dri "$R/dev/dri"
for d in class devices bus; do
    mkdir -p "$R/sys/$d"
    mount --bind "/sys/$d" "$R/sys/$d"
    mount -o remount,bind,ro "$R/sys/$d"
done
# Provide JC11 card0 sysfs identity matching real PRIME 4 hardware.
mount -t tmpfs tmpfs "$R/sys/class/sound"
mkdir -p "$R/sys/class/sound/card0"
printf 'PRIME 4 Audio\n' > "$R/sys/class/sound/card0/id"

mkdir -p "$R/usr/lib/arm-linux-gnueabihf"
mount --bind /usr/lib/arm-linux-gnueabihf "$R/usr/lib/arm-linux-gnueabihf"
mount -o remount,bind,ro "$R/usr/lib/arm-linux-gnueabihf"
mkdir -p "$R/usr/share/glvnd" "$R/usr/share/drirc.d"
for d in glvnd drirc.d; do
    [ -d "/usr/share/$d" ] && mount --bind "/usr/share/$d" "$R/usr/share/$d" && mount -o remount,bind,ro "$R/usr/share/$d"
done
mount --bind /usr/lib/arm-linux-gnueabihf/ld-linux-armhf.so.3 "$R/lib/ld-linux-armhf.so.3"

printf '{"device": "/dev/dri/card0", "headless": "1280x800", "hwcursor": false}\n' > "$W/screen.json"
for c in Default JC11; do
    [ -f "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json" ] &&
        mount --bind "$W/screen.json" "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json"
done
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done

printf 'JC11\0' > "$R/sys/firmware/devicetree/base/inmusic,product-code"
printf 'inmusic,jc11\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
mount -t proc -o ro proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/interrupts"
mount --bind "$W/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
mkdir -p "$R/proc/irq/41"
printf 'f\n' > "$R/proc/irq/41/smp_affinity"
printf '0-3\n' > "$R/proc/irq/41/smp_affinity_list"

cp "$REPO/rootfs-overlay/etc/enginex/libengine-ui-hook.so" "$R/tmp/libengine-ui-hook.so"
cp "$W/dvs-sandbox-fixture.so" "$R/tmp/dvs-sandbox-fixture.so"
cp "$W/suite" "$R/tmp/dvs-suite"; ln -sf dvs-suite "$R/tmp/stream-sync"
cp "$W/enginex-dvsd" "$R/tmp/enginex-dvsd"
cp "$W/dvs-track.wav" "$R/data/music/dvs-track.wav"
cp "$W/dvs-scenario.wav" "$R/tmp/dvs-scenario.wav"
cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
cp "$HERE/dvs-sandbox-probe.qml" "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
printf 'lang=en\ndvs_deck1=%s\n' "$DVS_MODE" > "$R/data/enginex/ui/settings.conf"

chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/dbus.log" 2>&1 || true

# Start real stream-sync so Engine's EmbeddedMain.qml receives /v1/enginex/ui and /v1/enginex/dvs/status.
chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib ENGINEX_DVSD_BIN=/tmp/enginex-dvsd /tmp/stream-sync --deemixd= --disable-guard --listen :8080 > "$W/stream-sync.log" 2>&1 &
SYNC_PID=$!

python3 -I - <<'PY'
import socket, time
for _ in range(150):
    try:
        with socket.create_connection(("127.0.0.1", 8080), 0.1): break
    except OSError: time.sleep(0.1)
PY

# Tiny HTTP trigger helper so the QML probe can arm capture playback cleanly.
python3 -I - "$R/tmp/dvs-play-trigger" <<'PY' &
import http.server, sys
trig = sys.argv[1]
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/start":
            open(trig, "w").write("1\n")
        self.send_response(200); self.end_headers(); self.wfile.write(b"ok")
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", 18999), H).serve_forever()
PY
CTRL_PID=$!
trap 'kill "$CTRL_PID" "$SYNC_PID" 2>/dev/null || true' EXIT

engine_rc=0
timeout --kill-after=5s 150s chroot "$R" /usr/bin/env -i \
    PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib:/usr/qt/lib \
    LD_PRELOAD=/tmp/libengine-ui-hook.so:/tmp/dvs-sandbox-fixture.so \
    SBX_CARD="PRIME 4 Audio" SBX_OUT=8 SBX_IN=2 SBX_CLOCK_HZ=44100 SBX_HEADLESS_VSYNC=1 \
    SBX_SCENARIO_WAV=/tmp/dvs-scenario.wav SBX_TRIGGER_FILE=/tmp/dvs-play-trigger SBX_LEAK_LOG=/tmp/dvs-leakage.txt \
    QT_QPA_PLATFORM=eglfs QT_QPA_EGLFS_INTEGRATION=eglfs_kms \
    LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe LP_NUM_THREADS=2 \
    QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
    /usr/Engine/Engine -d0 > "$W/engine.log" 2>&1 || engine_rc=$?

cp "$R/tmp/dvs-leakage.txt" "$W/dvs-leakage.txt" 2>/dev/null || true
cp "$R/run/enginex-dvs.json" "$W/enginex-dvs.json" 2>/dev/null || true
echo "$engine_rc" > "$W/engine.rc"
exit "$engine_rc"
