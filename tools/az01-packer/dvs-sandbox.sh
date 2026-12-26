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
#   5. A needle drop (+30 s jump to 40.0 s) relocks and Deck 1 jumps & follows (on a vinyl to 30.0 s: its lead-in, #506);
#   6. ZERO timecode audio reaches ANY of the 8 output channels (Master, Booth,
#      Headphones, Zone) while the loaded 80 Hz musical track plays cleanly.
#
# Usage (on an ARM build host, "sandbox" class of the host's run queue; SBX_FEEL is a timing run: "exclusive"):
#   bash tools/az01-packer/dvs-sandbox.sh <work-dir> [pioneer_cd|virtualdj_cd|serato_cd|traktor_a]
#   SBX_MULTI=1 ... traktor_a on CH3 + serato_2a on CH4 (decks 3/4), on JC11, JC11S and JP24; on AUX and on MIC 1 / MIC 2 (decks 1/2) on JP21
#   SBX_SWITCH=1 ... the same two records, and DVS switched on and off while Deck 1 plays without it: dvs-mixer-check.py looks at what the unit's
#       sockets give (no louder moment, no click, a short gap, 6 dB less while it is on) and at the CUE button
#   SBX_ZONE=1 ... Deck 4 plays without DVS, and Zone goes on and off while DVS wants CH3: dvs-zone-check.py looks for Deck 4 at the sockets
#   SBX_KEEP=1 ... Deck 4 plays from the record on CH4 while DVS goes on and off for Deck 3: dvs-keep-check.py listens whether it goes on
#   SBX_FEEL=1 ... [any profile]: a 31 s turntable session (steady, wow, scratches, stops) with known record position;
#       dvs-feel.py prints the deck's latency and speed ripple against it.
#   SBX_ASK=<script.py> ... [any profile]: two songs with a beat, records under a hand, and the interface asked in JavaScript (dvs_ask.py). SBX_HOLD=1: the
#       unit stays up for more questions. dvs-tempo-check.py: the numbers of a deck that follows its record (#537); dvs-start-check.py: the lead-in (#506)
#   SBX_TONES=1 ...: a different tone on every capture channel; prints which of them each mixer channel's LINE plays.
# On JC11 and JC11S the panel and its mixer hardware are there too (controller-seq-fixture.c, and SBX_MIXER in dvs-sandbox-fixture.c), so the hook has to
#   ask that hardware for CH3 as on a deck. SBX_MIXER=0: a bare eight-channel card, as before 5.4.0.4-r5.
# Options: SBX_DECK=1..4 (deck under test), SBX_LINE=3|4 (the socket the turntable is on, default 4), SBX_DVS_PAIR=0..3 (without the mixer: the capture
#   pair that carries the timecode; default 2 = CH4, where Deck 1 has to find it),
#   SBX_CARTRIDGE=<mV> (JP21, RMZ2: the record on the microphone inputs comes straight from the cartridge, dvs-cartridge-check.py),
#   SBX_HOOK_OFF="<names>" (these features of the hook are off, as the official software has them: hook_features.h),
#   SBX_NO_DRAW=1 (nothing is painted: a busy host's software renderer needs 100 ms and more for a picture, and the interface answers that much later),
#   SBX_BESIDE=1 (JP21, RMZ2, any SBX_ASK script: the unit's other turntable plays its own record all the while, dvs_ask.py),
#   SBX_STEMS=1 (the 32-bit models: Engine can make Stems, of four known tones) or SBX_DRIVE=1 (it has a drive to record to; SBX_STICK=<folder>: with these files on it): dvs-stems-check.py, dvs-set-check.py,
#   SBX_CUT=1 (JP21: the check says what the switch on the unit's back cuts off, dvs-missing-check.py),
#   SBX_BOARD=JC11|JC11S|JP24|RMZ2|JP21 (JP24, RMZ2: the 64-bit Engine, the unit's own inputs on six channels; JP24: CH3 on pair 1, CH4 on pair 2; RMZ2: AUX on pair 1; JP21: SC LIVE 4, AUX in the upper halves of two words and MIC 1 / MIC 2 in the lower ones, with SBX_DECK=2 the record is on these; JP07, JP13, with SBX_ASK:
#   SC5000 and SC6000, which have no DVS, for link-beat-check.py), SBX_IMG=<firmware image>, SBX_HOOK=<libengine-ui-hook.so> (default: built from this tree,
#   because the hook and enginex-dvsd speak one private protocol), SBX_BG=1 (stream-sync on CPU 3 at idle priority, as
#   the deck runs it), SBX_REUSE=<earlier work dir> (take its unpacked firmware and builds), SBX_PREP=1 (build everything
#   and stop: needs no place in the run queue; run it again with SBX_REUSE).
set -euo pipefail

REPO=$(cd "$(dirname "$0")/../.." && pwd)
. "${ENGINEX_MIGRATION:-$REPO/rootfs-overlay/usr/libexec/enginex-migration}"
HERE="$REPO/tools/az01-packer"
W=$(realpath -m "${1:?private sandbox directory required}")
SCENARIO="${2:-pioneer_cd}"
INNER="${3:-}"
LAB="${ENGINEX_LAB:-$legacy_lab}"
FIXTURES="${DVS_FIXTURE_CACHE:-/var/cache/enginex-dvs-fixtures}"
BOARD="${SBX_BOARD:-JC11}"
DECK="${SBX_DECK:-1}"
KIND=armhf CC32=arm-linux-gnueabihf-gcc CROSS32=arm-linux-gnueabihf- GOARCH32=arm CARD="PRIME 4 Audio" INS=8 PAIR=2 OUTS=8
CLOCK=44100
case "$BOARD" in JP07 | JP13) CARD=JP07 INS=2 PAIR=0 OUTS=4 CLOCK=48000 ;; JP24 | RMZ2) KIND=az04 CC32=gcc CROSS32= GOARCH32=arm64 CARD=$BOARD INS=6 PAIR=1 ;; JP21) CARD=JP21 INS=2 PAIR=0 ;; esac
# The units that take a second turntable on their microphones, Deck 2's: the pairs of AUX and of MIC 1 / MIC 2, and what the settings call it.
P1=1 P2=2 HALVES=0 DECKS="3 4" SECOND=dvs_deck2
if [ "$BOARD" = JP21 ]; then
    P1=0 P2=1 HALVES=1 DECKS="1 2" SECOND=dvs_mics
    [ "$DECK" != 2 ] || { PAIR=1; [ -z "${SBX_ASK:-}" ] || P1=1 P2=0; }
    PANEL_TOO="${SBX_PANEL:-0}"
elif [ "$BOARD" = RMZ2 ]; then # and the two motor platters on places 5 and 6; with SBX_ASK its front panel is there as well (SBX_PANEL=0: not)
    P2=0 DECKS="1 2" SECOND=dvs_mics
    [ "$DECK" != 2 ] || { PAIR=0; [ -z "${SBX_ASK:-}" ] || P1=0 P2=1; }
    [ -z "${SBX_ASK:-}" ] || PANEL_TOO="${SBX_PANEL:-1}"
elif [ "$BOARD" = JP24 ]; then # only when it is asked for, as on JP21: dvs-rest-check.py turns the platters
    PANEL_TOO="${SBX_PANEL:-0}"
fi
FEEL="${SBX_FEEL:-0}"
ASK="${SBX_ASK:-}"
[ -z "$ASK" ] || ASK=$(realpath "$ASK")
TONES="${SBX_TONES:-0}"
SWITCH="${SBX_SWITCH:-0}"
MIXER="${SBX_MIXER:-1}"
[ "$KIND" != az04 ] && [ "$BOARD" != JP21 ] && [ "$BOARD" != JP07 ] && [ "$BOARD" != JP13 ] && [ "$TONES" = 0 ] || MIXER=0
ZONE="${SBX_ZONE:-0}"
KEEP="${SBX_KEEP:-0}"
[ "$ZONE$KEEP" = 00 ] || [ "$MIXER" = 1 ] || { echo "SBX_ZONE and SBX_KEEP need the mixer stand-in (JC11 or JC11S)" >&2; exit 2; }
[ "$KEEP" = 0 ] || export SBX_MULTI=1
[ "$SWITCH" = 0 ] || { export SBX_MULTI=1; [ "$MIXER" = 1 ] || { echo "SBX_SWITCH needs the mixer stand-in (JC11 or JC11S)" >&2; exit 2; }; }

case "$SCENARIO" in
    pioneer_cd)   DVS_MODE="pioneer" ;;
    virtualdj_cd) DVS_MODE="auto" ;;
    serato_cd)    DVS_MODE="serato" ;;
    traktor_a|traktor_mk2_a) DVS_MODE="traktor" ;;
    serato_*) [ "$FEEL" = 1 ] || [ -n "$ASK" ] || { echo "$SCENARIO needs SBX_FEEL=1 or SBX_ASK" >&2; exit 2; }; DVS_MODE="serato" ;;
    traktor_*) [ "$FEEL" = 1 ] || [ -n "$ASK" ] || { echo "$SCENARIO needs SBX_FEEL=1 or SBX_ASK" >&2; exit 2; }; DVS_MODE="traktor" ;;
    *) echo "Unknown scenario: $SCENARIO (use pioneer_cd|virtualdj_cd|serato_cd|traktor_a|traktor_mk2_a)" >&2; exit 2 ;;
esac

if [ "$INNER" != "--inner" ]; then
    [ "$(uname -m)" = "aarch64" ] || { echo "native ARM build host (aarch64) required" >&2; exit 1; }
    [ ! -e "$W" ] || { echo "refusing existing sandbox $W" >&2; exit 1; }
    mkdir -p "$W"

    case "$BOARD" in
        JC11) IMG="${SBX_IMG:-$(ls "$LAB"/release-5.4.0.*/PRIME4-*-JC11-Update.img "$LAB/fw-5.4.0/PRIME4-5.4.0-Update.img" 2>/dev/null | head -1)}" ;;
        JP07) IMG="${SBX_IMG:-$LAB/fw-5.4.0/SC5000-5.4.0-Update.img}" ;;
        JP13) IMG="${SBX_IMG:-$LAB/fw-5.4.0/SC6000-5.4.0-Update.img}" ;;
        JC11S) IMG="${SBX_IMG:-$LAB/fw-5.4.0-gen2/PRIME4PLUS-5.4.0-Update.img}" ;;
        JP24) IMG="${SBX_IMG:-$LAB/fw-5.4.0-gen2/PRIME4G2-5.4.0-Update.img}" ;;
        RMZ2) IMG="${SBX_IMG:-$LAB/fw-5.4.0-gen2/SYSTEMONE-5.4.0-Update.img}" ;;
        JP21) IMG="${SBX_IMG:-$LAB/fw-5.4.0/SCLIVE4-5.4.0-Update.img}" ;;
        *) echo "SBX_BOARD: JC11, JC11S, JP24, RMZ2, JP21, JP07 or JP13" >&2; exit 2 ;;
    esac

    # Independent builds, all at once; a failed one prints its log and stops the run.
    PARTS=""
    part() { local n=$1; shift; PARTS="$PARTS $n"; ( rc=0; "$@" > "$W/build-$n.log" 2>&1 || rc=$?; echo "$rc" > "$W/build-$n.rc" ) & }
    build_firmware() {
        mkdir -p "$W/$BOARD"
        [ -f "$IMG" ] || { echo "missing $BOARD firmware image: $IMG"; return 1; }
        if [[ "$BOARD" = JC11 || "$BOARD" = JP07 || "$BOARD" = JP13 ]]; then
            rmdir "$W/$BOARD"
            python3 "$HERE/az01_packer.py" unpack "$IMG" --output "$W/$BOARD"
        else
            python3 -I - "$HERE/az0x_packer.py" "$IMG" "$W/$BOARD/rootfs.ext2" <<'PY'
import gzip, importlib.util, lzma, sys
from pathlib import Path
packer, image, out = map(Path, sys.argv[1:])
spec = importlib.util.spec_from_file_location("az0x", packer)
az0x = importlib.util.module_from_spec(spec); spec.loader.exec_module(az0x)
b = image.read_bytes(); r = next(r for r in az0x.parse_header(b)["records"] if r["name"] == "rootfs")
payload = b[r["offset"]:r["offset"] + r["size"]]
out.write_bytes((lzma.decompress if payload.startswith(b"\xfd7zXZ\0") else gzip.decompress)(payload))
PY
        fi
    }
    build_packs() { python3 "$REPO/tools/ui-mod/build_packs.py" --qrc "$LAB/5.4.0/qrc" --out "$W/packs"; }
    build_suite() { . /etc/profile.d/buildtools.sh; cd "$REPO" && GOFLAGS=-buildvcs=false GOOS=linux GOARCH=$GOARCH32 GOARM=7 CGO_ENABLED=0 go build -o "$W/suite" ./cmd/enginex-suite; }
    build_dvsd() { CROSS="$CROSS32" OUT="$W/enginex-dvsd" sh "$REPO/tools/dvs/build.sh"; }
    build_hook() { if [ -n "${SBX_HOOK:-}" ]; then cp "$SBX_HOOK" "$W/hook.so"; else CROSS="$CROSS32" OUT="$W/hook.so" sh "$REPO/tools/ui-mod/build.sh"; fi; }
    build_fixture() {
        $CC32 -O2 -shared -fPIC -Wall -Wextra -o "$W/dvs-sandbox-fixture.so" "$HERE/dvs-sandbox-fixture.c" -ldl -lm &&
        $CC32 -shared -fPIC -Os -Wall -Wextra -Werror -o "$W/identity.so" "$HERE/cc-fit-identity.c" -ldl &&
        $CC32 -shared -fPIC -O2 -Wall -Wextra -Werror -o "$W/ctlseq.so" "$HERE/controller-seq-fixture.c" -ldl -lpthread
    }
    build_ask() { gcc -std=c11 -O2 -I"$REPO/third_party/xwax" "$REPO/tools/dvs/gen_record.c" "$REPO/third_party/xwax/"[a-z]*.c -lm -o "$W/gen_record"; }
    build_parts() { . /etc/profile.d/buildtools.sh; GOOS=linux GOARCH=$GOARCH32 GOARM=7 CGO_ENABLED=0 go build -trimpath -o "$W/stem-fx-parts" "$HERE/stem-fx-parts.go"; }
    build_feel() {
        gcc -std=c11 -O2 -I"$REPO/third_party/xwax" "$REPO/tools/dvs/gen_feel.c" "$REPO/third_party/xwax/"[a-z]*.c -lm -o "$W/gen_feel" &&
        "$W/gen_feel" "$SCENARIO" "$W/dvs-scenario.wav" "$W/feel.pos"
    }
    echo "=== Building firmware, UI pack, stream-sync, enginex-dvsd, hook, fixture ($SCENARIO, mode=$DVS_MODE) ==="
    for p in firmware packs suite dvsd hook; do
        case $p in firmware) f="$BOARD/rootfs.ext2" ;; packs) f=packs ;; suite) f=suite ;; dvsd) f=enginex-dvsd ;; hook) f=hook.so ;; esac
        if [ -n "${SBX_REUSE:-}" ] && [ -e "$SBX_REUSE/$f" ] && ! { [ $p = hook ] && [ -n "${SBX_HOOK:-}" ]; }; then
            mkdir -p "$(dirname "$W/$f")"; cp -a --reflink=auto "$SBX_REUSE/$f" "$W/$f"
        else
            part $p build_$p
        fi
    done
    part fixture build_fixture
    [ "$FEEL" = 1 ] && part feel build_feel
    [ -z "$ASK" ] || part ask build_ask
    [ "${SBX_STEMS:-0}" = 0 ] || part parts build_parts
    wait
    for p in $PARTS; do
        [ "$(cat "$W/build-$p.rc")" = 0 ] || { echo "build $p failed:" >&2; tail -20 "$W/build-$p.log" >&2; exit 1; }
    done

    if [ "${SBX_PREP:-0}" = 1 ]; then echo "prepared: $W"; exit 0; fi

    echo "=== Generating 90s pure 80 Hz musical test track ==="
    python3 -I - "$W/dvs-track.wav" "$FEEL" <<'PY'
import array, math, sys, wave
sr, dur = 44100, 90
n = sr * dur
buf = array.array('h', [0] * (n * 2))
if sys.argv[2] == "1":  # the angle of (left, right) is the deck's position: cosine and sine of one 1 kHz tone
    one = array.array('h')
    for i in range(441):
        a = 2.0 * math.pi * i / 44.1
        one.append(round(14000 * math.cos(a))); one.append(round(14000 * math.sin(a)))
    buf = one * (n // 441)
else:
  for i in range(n):
    v = int(14000 * math.sin(2.0 * math.pi * 80.0 * i / sr))
    buf[i * 2] = v
    buf[i * 2 + 1] = v
with wave.open(sys.argv[1], 'wb') as w:
    w.setnchannels(2); w.setsampwidth(2); w.setframerate(sr); w.writeframes(buf.tobytes())
PY

    echo "=== Building DVS timecode scenario WAV ($SCENARIO) ==="
    if [ "$FEEL" = 1 ] || [ "$TONES" = 1 ] || [ -n "$ASK" ]; then
        :
    elif [ "$SCENARIO" = "serato_cd" ] || [ "$SCENARIO" = "traktor_a" ] || [ "$SCENARIO" = "traktor_mk2_a" ]; then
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
        if [ "${SBX_MULTI:-0}" = 1 ]; then
            "$W/gen_tc" serato_2a "$W/pair3-tc.wav"
        fi
    elif [ "$SCENARIO" = "traktor_mk2_a" ]; then
        gcc -std=c11 -O2 -I"$REPO/third_party/xwax" -x c - "$REPO/third_party/xwax/"*.c -lm -o "$W/gen_tc" <<'CEOF'
#include "timecoder.h"
#include "timecoder_mk2.h"
#include "lut_mk2.h"
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif
int main(int argc, char **argv) {
    const struct timecode_def *def = NULL;
    for (size_t i = 0; i < timecoder_definition_count(); i++) {
        const struct timecode_def *d = timecoder_definition_at(i);
        if (d && strcmp(d->name, argv[1]) == 0) { def = d; break; }
    }
    if (!def || !(def->flags & TIMECODER_TRAKTOR_MK2)) return 2;
    unsigned sr = 44100, dur = 60;
    size_t nf = (size_t)sr * dur, nbits = (size_t)dur * (size_t)def->resolution + 256;
    uint8_t *bits = calloc(nbits, 1);
    if (!bits) return 3;
    struct timecode_def tmp = *def;
    mk2bits_t st = def->seed_mk2;
    for (size_t k = 0; k < nbits; k++) {
        mk2bits_t msb = u128_rshift(st, def->bits - 1);
        bits[k] = (uint8_t)(msb.low & 1u);
        st = fwd_mk2(st, &tmp);
    }
    int16_t *pcm = calloc(nf * 2, sizeof *pcm);
    if (!pcm) return 4;
    for (size_t i = 0; i < nf; i++) {
        double cyc = (double)i / (double)sr * (double)def->resolution;
        size_t k = (size_t)floor(cyc); if (k >= nbits) k = nbits - 1;
        double ph = 2.0 * M_PI * cyc;
        double amp = bits[k] ? (14000.0 + 9500.0) : (14000.0 - 9500.0);
        pcm[i * 2] = (int16_t)lrint(amp * sin(ph));
        pcm[i * 2 + 1] = (int16_t)lrint(14000.0 * cos(ph));
    }
    FILE *fp = fopen(argv[2], "wb"); if (!fp) return 5;
    uint32_t data_sz = (uint32_t)(nf * 4), riff_sz = 36 + data_sz, br = sr * 4, fsz = 16;
    uint16_t tag = 1, ch = 2, ba = 4, bps = 16;
    fwrite("RIFF",1,4,fp); fwrite(&riff_sz,4,1,fp); fwrite("WAVEfmt ",1,8,fp); fwrite(&fsz,4,1,fp);
    fwrite(&tag,2,1,fp); fwrite(&ch,2,1,fp); fwrite(&sr,4,1,fp); fwrite(&br,4,1,fp);
    fwrite(&ba,2,1,fp); fwrite(&bps,2,1,fp); fwrite("data",1,4,fp); fwrite(&data_sz,4,1,fp);
    fwrite(pcm,4,nf,fp); fclose(fp); free(pcm); free(bits); return 0;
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
    [ "$FEEL" = 1 ] || [ "$TONES" = 1 ] || [ -n "$ASK" ] || python3 -I - "$W/src-tc.wav" "$W/dvs-scenario.wav" <<'PY'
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

    if [ "${SBX_MULTI:-0}" = 1 ]; then
        cp "$W/pair3-tc.wav" "$W/dvs-pair3.wav"
    fi
    # Here the decks are looked at when DVS goes off, which on a busy host is anywhere in the scenario: a record that turns all the time, not one that stops.
    if [ "$SWITCH$KEEP" != 00 ]; then cp "$W/src-tc.wav" "$W/dvs-scenario.wav"; fi

    export ENGINEX_OUTER_MNTNS ENGINEX_OUTER_NETNS
    ENGINEX_OUTER_MNTNS=$(readlink /proc/self/ns/mnt)
    ENGINEX_OUTER_NETNS=$(readlink /proc/self/ns/net)
    rc=0
    unshare -m -n -p -f --kill-child --propagation private bash "$0" "$W" "$SCENARIO" --inner || rc=$?
    echo "sandbox inner rc=$rc"

    if [ "$TONES" = 1 ]; then
        grep -E 'DVSSBX\|TONES|DVSSBX TONES' "$W/engine.log" > "$W/tones.txt" || true
        python3 -I "$HERE/dvs-tones.py" "$W/tones.txt"
        exit
    fi
    if [ -n "$ASK" ]; then
        cat "$W/ask.log" 2>/dev/null || true
        exit "$(cat "$W/ask.rc" 2>/dev/null || echo 1)"
    fi
    if [ "$MIXER" = 1 ]; then
        echo "=== What the mixer hardware was told ==="
        grep -a 'DVSSBX WAY|' "$W/engine.log" || true
        grep -a 'engine-ui-hook: DVS: the mixer' "$W/engine.log" || true
    fi
    if [ "$SWITCH" = 1 ]; then
        python3 -I "$HERE/dvs-mixer-check.py" "$W"
        exit
    fi
    if [ "$ZONE" = 1 ]; then
        python3 -I "$HERE/dvs-zone-check.py" "$W"
        exit
    fi
    if [ "$KEEP" = 1 ]; then
        python3 -I "$HERE/dvs-keep-check.py" "$W"
        exit
    fi
    if [ "$FEEL" = 1 ]; then
        echo "=== How closely deck $DECK followed the record ($SCENARIO) ==="
        python3 -I "$HERE/dvs-feel.py" "$W" | tee "$W/feel.json"
        exit "${PIPESTATUS[0]}"
    fi

    echo "=== Verifying DVS sandbox results ($SCENARIO) ==="
DECKS="$DECKS" P1=$P1 P2=$P2 python3 -I - "$W" "$SCENARIO" <<'PY'
import re, sys

W, scenario = sys.argv[1], sys.argv[2]
eng_log = open(f"{W}/engine.log", "r", errors="replace").read()
leak_txt = open(f"{W}/dvs-leakage.txt", "r", errors="replace").read() if True else ""

if __import__("os").environ.get("SBX_MULTI") == "1":
    status_path = f"{W}/dvs-status-snapshot.json"
    try:
        status = open(status_path, "r", errors="replace").read()
    except FileNotFoundError:
        status = open(f"{W}/enginex-dvs.json", "r", errors="replace").read()
    env = __import__("os").environ
    a, b = env["DECKS"].split()
    assert f'"deck":{a},"mode":"traktor","active":true' in status, status
    assert f'"deck":{b},"mode":"serato","active":true' in status, status
    assert '"profile":"traktor_a"' in status and '"profile":"serato_2a"' in status, status
    assert status.count('"locked":true') >= 2, status
    pairs = [int(env[k]) + 1 for k in ("P1", "P2")]  # whatever way the mixer hardware works in
    assert re.search(r'"deck":%s,[^}]*"pair":%d,' % (a, pairs[0]), status) and re.search(r'"deck":%s,[^}]*"pair":%d,' % (b, pairs[1]), status), status
    kv = dict(re.findall(r"(\w+)=([-\d.]+)", leak_txt))
    assert int(float(kv.get("capture_peak_in", "0"))) > 5000, leak_txt
    for c in range(8):
        assert float(kv[f"ch{c}_1000_db"]) <= -50.0, leak_txt
        assert float(kv[f"ch{c}_2000_db"]) <= -50.0, leak_txt
    assert f"accepted pairs={a},{b}" in eng_log, eng_log
    print(f"PASS: {env.get('SBX_BOARD') or 'JC11'} real-Engine two-pair DVS sandbox — deck {a} traktor_a + deck {b} serato_2a, both pairs muted, leakage clean")
    sys.exit(0)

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
music = max(float(kv.get(f"ch{c}_80_db", "-120")) for c in range(8))
if music < -40.0: errs.append(f"the track itself is not heard ({music:.1f} dBFS)")
if not any_locked: errs.append("decoder never locked")
if scenario not in profs: errs.append(f"expected profile {scenario}, got {profs}")
if not (0.85 <= r_fwd <= 1.15): errs.append(f"fwd rate {r_fwd:.3f} out of [0.85, 1.15]")
if not (r_p8 > r_fwd + 0.03 and 0.95 <= r_p8 <= 1.25): errs.append(f"+8% rate {r_p8:.3f} vs fwd {r_fwd:.3f}")
if not (-1.15 <= r_rev <= -0.85): errs.append(f"rev rate {r_rev:.3f} out of [-1.15, -0.85]")
if abs(p7 - p6) > 35.0: errs.append(f"stop drifted {abs(p7-p6):.1f} ms")
if max_seq < 1: errs.append("needle drop never incremented needleSeq")
at = 40000.0 - (10000.0 if scenario.startswith("traktor") else 0.0)  # a vinyl has a lead-in of 10 s (#506), a CD has none
if not (at - 3000.0 <= p8 <= at + 3500.0): errs.append(f"needle drop did not jump near {at:.0f} ms (got {p8:.1f})")
if not (0.85 <= r_nd <= 1.15): errs.append(f"post-needle follow rate {r_nd:.3f} out of [0.85, 1.15]")
# A needle drop is a step in the track, and what that holds at 1 and 2 kHz is as loud as the track is. While the mixer hardware works as a computer's sound
# card, Engine's channels are 14 dB up on their way to it (and it takes 20 dB off), so the same step is too.
limit = -36.0 if "the mixer hardware sends CH3 and CH4 now" in open(f"{W}/engine.log", errors="replace").read() else -50.0
if max_1k > limit: errs.append(f"1000 Hz leakage detected: {max_1k:.2f} dBFS")
if max_2k > limit: errs.append(f"2000 Hz leakage detected: {max_2k:.2f} dBFS")

if errs:
    print("FAIL:", "; ".join(errs), file=sys.stderr)
    sys.exit(1)
print(f"PASS: {__import__('os').environ.get('SBX_BOARD') or 'JC11'} real-Engine DVS sandbox ({scenario}) — speed, +8%, reverse, stop, needle drop, and zero output leakage verified!")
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
mount -o loop "$W/$BOARD/rootfs.ext2" "$R"
for d in tmp run dev data sys; do mount -t tmpfs tmpfs "$R/$d"; done
if [ "$KIND" = az04 ]; then
    mount -t tmpfs tmpfs "$R/var"
    mkdir -p "$R/var/volatile/tmp" "$R/var/volatile/log" "$R/var/volatile/cache" "$R/var/lib/dbus"
    ln -sf volatile/tmp "$R/var/tmp"; ln -sf volatile/log "$R/var/log"; ln -sf ../run "$R/var/run"
    printf '1234567890abcdef1234567890abcdef\n' > "$R/var/lib/dbus/machine-id"
fi
mkdir -p "$R/dev/shm" "$R/dev/pts" "$R/sys/firmware/devicetree/base" "$R/sys/devices/system/cpu" \
    "$R/run/dbus" "$R/run/enginex" "$R/tmp/home" "$R/data/enginex/ui/packs" "$R/data/music"
[ "$KIND" = az04 ] || chroot "$R" /bin/mkdir -p /var/volatile/tmp /var/volatile/log /var/volatile/cache
for f in online possible present; do echo 0-3 > "$R/sys/devices/system/cpu/$f"; done

mkdir -p "$R/dev/dri"
[ "$KIND" = az04 ] || mount --bind /dev/dri "$R/dev/dri"
for d in class devices bus; do
    mkdir -p "$R/sys/$d"
    mount --bind "/sys/$d" "$R/sys/$d"
    mount -o remount,bind,ro "$R/sys/$d"
done
# Provide JC11 card0 sysfs identity matching real PRIME 4 hardware.
mkdir -p "$R/sys/class"
mount -t tmpfs tmpfs "$R/sys/class"
mkdir -p "$R/sys/class/sound"
mkdir -p "$R/sys/class/sound/card0"
printf '%s\n' "$CARD" > "$R/sys/class/sound/card0/id"
if [ "$MIXER" = 1 ]; then # as in the logs of #506: card 0 is "Audio", the panel card 1
    echo Audio > "$R/sys/class/sound/card0/id"
    mkdir -p "$R/sys/class/sound/card1"; echo Surface > "$R/sys/class/sound/card1/id"
fi

if [ "$KIND" = armhf ]; then
mkdir -p "$R/usr/lib/arm-linux-gnueabihf"
mount --bind /usr/lib/arm-linux-gnueabihf "$R/usr/lib/arm-linux-gnueabihf"
mount -o remount,bind,ro "$R/usr/lib/arm-linux-gnueabihf"
mkdir -p "$R/usr/share/glvnd" "$R/usr/share/drirc.d"
for d in glvnd drirc.d; do
    [ -d "/usr/share/$d" ] && mount --bind "/usr/share/$d" "$R/usr/share/$d" && mount -o remount,bind,ro "$R/usr/share/$d"
done
mount --bind /usr/lib/arm-linux-gnueabihf/ld-linux-armhf.so.3 "$R/lib/ld-linux-armhf.so.3"

printf '{"device": "/dev/dri/card0", "headless": "1280x800", "hwcursor": false}\n' > "$W/screen.json"
for c in Default "$BOARD"; do
    [ -f "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json" ] &&
        mount --bind "$W/screen.json" "$R/usr/Engine/ScreenConfiguration/$c/ScreenConfiguration.json"
done
fi
for n in null zero full random urandom; do touch "$R/dev/$n"; mount --bind "/dev/$n" "$R/dev/$n"; done

printf '%s\0' "$BOARD" > "$R/sys/firmware/devicetree/base/inmusic,product-code"
if [ "$BOARD" = JP21 ]; then
    printf 'inmusic,jp21\0inmusic,az01\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
elif [ "$BOARD" = JC11S ]; then
    printf 'inmusic,jc11s\0inmusic,az01\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
elif [ "$BOARD" = JP07 ] || [ "$BOARD" = JP13 ]; then
    printf 'inmusic,%s\0inmusic,az01\0rockchip,rk3288\0' "${BOARD,,}" > "$R/sys/firmware/devicetree/base/compatible"
elif [ "$KIND" = az04 ]; then
    printf 'inmusic,%s\0rockchip,rk3588\0' "${BOARD,,}" > "$R/sys/firmware/devicetree/base/compatible"
else
    printf 'inmusic,jc11\0rockchip,rk3288\0' > "$R/sys/firmware/devicetree/base/compatible"
fi
mount -t proc -o ro proc "$R/proc"
printf '           CPU0\n 41:        100     GICv2  32 Level     ttyS0\n' > "$W/interrupts"
[ "$KIND" != az04 ] || printf ' 42:        100     GICv2  32 Level     dwc3\n 43:        100     GICv2  32 Level     fea10000.dma-controller\n' >> "$W/interrupts"
mount --bind "$W/interrupts" "$R/proc/interrupts"
mount -t tmpfs tmpfs "$R/proc/irq"
for n in 41 42 43; do
    mkdir -p "$R/proc/irq/$n"
    printf 'f\n' > "$R/proc/irq/$n/smp_affinity"
    printf '0-3\n' > "$R/proc/irq/$n/smp_affinity_list"
done

cp "$W/hook.so" "$R/tmp/libengine-ui-hook.so"
cp "$W/dvs-sandbox-fixture.so" "$R/tmp/dvs-sandbox-fixture.so"
cp "$W/suite" "$R/tmp/dvs-suite"; ln -sf dvs-suite "$R/tmp/stream-sync"
cp "$W/enginex-dvsd" "$R/tmp/enginex-dvsd"
if [ -n "${SBX_HOOK_OFF:-}" ]; then # features of the hook that are off (hook_features.h)
    mkdir -p "$R/data/enginex"; printf '%s\n' $SBX_HOOK_OFF > "$R/data/enginex/hook-disable.conf"
fi
EXTRA=()
if [ "${SBX_STEMS:-0}" = 1 ]; then # Engine's Stems processor answers with four known tones, as in stem-fx-sandbox.sh
    cp "$W/stem-fx-parts" "$R/tmp/"
    mkdir -p "$R/content" "$R/secure-media" "$R/usr/local/bin"
    for d in content secure-media; do mount -t tmpfs tmpfs "$R/$d"; done
    mkdir -p "$R/secure-media/stems-child-process.sqsh"; : > "$R/content/stems-child-process.sqsh.signed"
    for d in usr/local/bin secure-media/stems-child-process.sqsh; do
        printf '#!/bin/sh\nexec /tmp/stem-fx-parts stems-processor "$@"\n' > "$R/$d/stems-processor"; chmod 755 "$R/$d/stems-processor"
    done
fi
if [ "${SBX_DRIVE:-0}" = 1 ]; then # for Engine's recorder. With it Engine keeps no analysis of a song here: no Stems then
    mkdir -p "$R/media"; mount -t tmpfs tmpfs "$R/media"; mkdir -p "$R/media/STICK"
    [ -z "${SBX_STICK:-}" ] || cp -a "$SBX_STICK/." "$R/media/STICK/"
    EXTRA=(-extraDriveDir=/media/STICK)
fi
cp "$W/dvs-track.wav" "$R/data/music/dvs-track.wav"
[ "$TONES" = 1 ] || [ -n "$ASK" ] || cp "$W/dvs-scenario.wav" "$R/tmp/dvs-scenario.wav"
[ "${SBX_MULTI:-0}" = 1 ] && cp "$W/dvs-pair3.wav" "$R/tmp/dvs-pair3.wav"
cp -a "$W/packs/en" "$R/data/enginex/ui/packs/"
mkdir -p "$R/data/enginex/ui/packs/en/Skins/Common/Items"
PROBE="$HERE/dvs-sandbox-probe.qml"
[ "${SBX_MULTI:-0}" = 1 ] && PROBE="$HERE/dvs-sandbox-multi-probe.qml"
[ "$FEEL" = 1 ] && PROBE="$HERE/dvs-feel-probe.qml"
[ "$TONES" = 1 ] && PROBE="$HERE/dvs-tones-probe.qml"
[ "$SWITCH" = 1 ] && PROBE="$HERE/dvs-mixer-probe.qml"
[ "$ZONE" = 1 ] && PROBE="$HERE/dvs-zone-probe.qml"
[ "$KEEP" = 1 ] && PROBE="$HERE/dvs-keep-probe.qml"
[ -z "$ASK" ] || PROBE="$HERE/dvs-ask-probe.qml"
sed "s/@DECK@/$DECK/g" "$PROBE" > "$R/data/enginex/ui/packs/en/Skins/Common/Items/QmlWarnings.qml"
if [ "$SWITCH" = 1 ] || [ "$ZONE" = 1 ]; then
    printf 'lang=en\n' > "$R/data/enginex/ui/settings.conf"
elif [ "$KEEP" = 1 ]; then
    printf 'lang=en\ndvs_deck4=serato\n' > "$R/data/enginex/ui/settings.conf"
elif [ "${SBX_MULTI:-0}" = 1 ]; then
    if [ "$DECKS" = "1 2" ]; then printf 'lang=en\ndvs_deck1=traktor\n%s=serato\n' "$SECOND"; else printf 'lang=en\ndvs_deck3=traktor\ndvs_deck4=serato\n'; fi > "$R/data/enginex/ui/settings.conf"
elif [ "$TONES" = 1 ]; then
    printf 'lang=en\n' > "$R/data/enginex/ui/settings.conf"
else
    KEY=dvs_deck$DECK; [ "$DECK" != 2 ] || KEY=$SECOND
    printf 'lang=en\n%s=%s\n' "$KEY" "$DVS_MODE" > "$R/data/enginex/ui/settings.conf"
fi

chroot "$R" /usr/bin/dbus-daemon --system --fork --nopidfile > "$W/dbus.log" 2>&1 || true

# Start real stream-sync so Engine's EmbeddedMain.qml receives /v1/enginex/ui and /v1/enginex/dvs/status.
BG=""
[ "${SBX_BG:-0}" = 1 ] && BG="taskset -c 3 nice -n 19 chrt --idle 0"
$BG chroot "$R" /usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib ENGINEX_DVSD_BIN=/tmp/enginex-dvsd /tmp/stream-sync --deemixd= --disable-guard --listen :8080 > "$W/stream-sync.log" 2>&1 &
SYNC_PID=$!

python3 -I - <<'PY'
import socket, time
for _ in range(150):
    try:
        with socket.create_connection(("127.0.0.1", 8080), 0.1): break
    except OSError: time.sleep(0.1)
PY

LIMIT=150
if [ -n "$ASK" ]; then
    LIMIT="${SBX_LIMIT:-420}"
    python3 "$HERE/dvs_ask.py" "$ASK" "$R" "$W" "$BOARD" "$DECK" > "$W/ask.err" 2>&1 &
else
# Tiny HTTP trigger helper so the QML probe can arm capture playback cleanly.
python3 -I - "$R/tmp/dvs-play-trigger" "$R/data/enginex/ui/settings.conf" "$R/run/enginex-dvs.json" <<'PY' &
import http.server, os, sys
trig, conf, status = sys.argv[1:]
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/start":
            open(trig, "w").write("1\n")
        if self.path.startswith("/set?"):  # the DVS settings, as the Web Console writes them
            open(conf + ".new", "w").write("lang=en\n" + "".join(x + "\n" for x in self.path[5:].split("&") if x))
            os.rename(conf + ".new", conf)
        try:
            self.send_response(200); self.end_headers()
            self.wfile.write(open(status, "rb").read() if self.path == "/status" and os.path.exists(status) else b"ok")
        except BrokenPipeError:  # the probe does not wait for the answer
            pass
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", 18999), H).serve_forever()
PY
fi
CTRL_PID=$!
trap 'kill "$CTRL_PID" "$SYNC_PID" 2>/dev/null || true' EXIT

engine_rc=0
PRELOAD=/tmp/libengine-ui-hook.so:/tmp/dvs-sandbox-fixture.so
# The Gen-2 Engine stops before its UI on a board that is not its own; the gate's sandbox-only identity fixture answers for it.
[ "$BOARD" != JC11 ] && [ "$BOARD" != JP07 ] && [ "$BOARD" != JP13 ] && { cp "$W/identity.so" "$R/tmp/identity.so"; PRELOAD=/tmp/identity.so:$PRELOAD; }
[ -z "${SBX_PRELOAD:-}" ] || { cp "$SBX_PRELOAD" "$R/tmp/first.so"; PRELOAD=/tmp/first.so:$PRELOAD; } # heap-guard.c: what it says is in <work dir>/heap-guard.txt
PANEL=()
if [ "$MIXER" = 1 ]; then
    cp "$W/ctlseq.so" "$R/tmp/ctlseq.so"
    PRELOAD=$PRELOAD:/tmp/ctlseq.so
    PANEL=(SBX_MIXER=1 SBX_LINE="${SBX_LINE:-4}" SBX_HW=/tmp/hw.rec CTLSEQ_TRACE=/tmp/ctlseq-trace.log
        CTLSEQ_IDENTITY="$(python3 -I "$HERE/panel_identity.py" "$R" "$BOARD")" CTLSEQ_MIXER_IDENTITY="$(python3 -I "$HERE/panel_identity.py" "$R" "$BOARD" Mixer)"
        CTLSEQ_CLIENT_NAME="PRIME 4 Control Surface" CTLSEQ_PORT_NAME="PRIME 4 Control Surface MIDI 1")
fi
if [ "${PANEL_TOO:-0}" = 1 ]; then
    cp "$W/ctlseq.so" "$R/tmp/ctlseq.so"
    PRELOAD=$PRELOAD:/tmp/ctlseq.so
    PANEL=(CTLSEQ_TRACE=/tmp/ctlseq-trace.log CTLSEQ_IDENTITY="$(python3 -I "$HERE/panel_identity.py" "$R" "$BOARD")")
fi
case "$BOARD:${SBX_CARTRIDGE:-0}" in RMZ2:* | JP21:[1-9]*) PANEL+=(SBX_UNIT=1) ;; esac
PLATFORM=eglfs
if [ "$KIND" = az04 ]; then
    printf '{"screens":[{"name":"panel","x":0,"y":0,"width":1280,"height":800,"logicalDpi":96,"logicalBaseDpi":96,"dpr":1}]}\n' > "$R/tmp/screen.json"
    PLATFORM=offscreen:configfile=/tmp/screen.json
fi
timeout --kill-after=5s "${LIMIT}s" chroot "$R" /usr/bin/env -i \
    PATH=/usr/bin:/bin:/usr/sbin:/sbin HOME=/tmp/home \
    LD_LIBRARY_PATH=/usr/lib/arm-linux-gnueabihf:/usr/lib:/usr/qt/lib \
    LD_PRELOAD=$PRELOAD \
    SBX_CARD="${SBX_CARD:-$CARD}" SBX_OUT=$OUTS SBX_IN="${SBX_IN:-$INS}" SBX_DVS_PAIR="${SBX_DVS_PAIR:-$PAIR}" SBX_PAIR1=$P1 SBX_PAIR2=$P2 SBX_HALVES=$HALVES SBX_CLOCK_HZ=$CLOCK SBX_HEADLESS_VSYNC=1 \
    SBX_SCENARIO_WAV=/tmp/dvs-scenario.wav SBX_SCENARIO_PAIR3_WAV="$([ -n "${SBX_MULTI:-}$ASK" ] && echo /tmp/dvs-pair3.wav)" SBX_TRIGGER_FILE=/tmp/dvs-play-trigger SBX_RECORDS_LATE="${ASK:+1}" SBX_LEAK_LOG=/tmp/dvs-leakage.txt \
    SBX_TONES="$TONES" SBX_REC="${SBX_REC:-$([ "$FEEL" = 1 ] && echo /tmp/feel.rec)}" SBX_REC_S="${SBX_REC_S:-60}" SBX_RECMIX="${SBX_RECMIX:-0}" SBX_CLICKS="${SBX_CLICKS:-}" SBX_LEVELS="${SBX_LEVELS:-}" SBX_CUT="${SBX_CUT:-0}" SBX_NO_DRAW="${SBX_NO_DRAW:-0}" \
    QT_QPA_PLATFORM="$PLATFORM" QT_QPA_EGLFS_INTEGRATION=eglfs_kms ENGINEX_BOOTVID=0 \
    LIBGL_ALWAYS_SOFTWARE=1 GALLIUM_DRIVER=llvmpipe LP_NUM_THREADS=2 "${PANEL[@]}" \
    QML_DISABLE_DISK_CACHE=1 MALLOC_ARENA_MAX=1 \
    /usr/Engine/Engine -d0 "${EXTRA[@]}" > "$W/engine.log" 2>&1 || engine_rc=$?

# The 64-bit Engine wants its splash service back when it quits and aborts without it; the session is over by then.
if [ "$KIND" = az04 ] && [ "$engine_rc" = 134 ] && grep -aq 'DVSSBX|DONE' "$W/engine.log"; then engine_rc=0; fi

cp "$R/tmp/dvs-leakage.txt" "$W/dvs-leakage.txt" 2>/dev/null || true
cp "$R/tmp/feel.rec" "$R/tmp/feel.rec.idx" "$W/" 2>/dev/null || true
cp "$R/run/enginex-dvs.json" "$W/enginex-dvs.json" 2>/dev/null || true
cp "$R/tmp/heap-guard.txt" "$W/" 2>/dev/null || true
cp "$R/tmp/platter-callers.txt" "$W/" 2>/dev/null || true # platter-callers.c: with the end of the platters, which is Engine's own
cp "$R/tmp/hw.rec" "$R/tmp/ctlseq-trace.log" "$W/" 2>/dev/null || true
cp "$R/tmp/dvs-status-snapshot.json" "$W/dvs-status-snapshot.json" 2>/dev/null || true
echo "$engine_rc" > "$W/engine.rc"
exit "$engine_rc"
