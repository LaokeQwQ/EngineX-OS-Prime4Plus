#!/bin/bash
# Sandbox only, build host (aarch64 that also runs armhf), as root, never ships: every advertised sound feature on every model, judged by what the
# unit's sound card was given (sound-check-driver.py), in the real 5.4.0 Engine with the EngineX hook and screens (stem-fx-sandbox.sh).
#   bash tools/az01-packer/sound-check.sh <dir> [board ...]        all 16 models without a list
# Result: <dir>/matrix.tsv (board, feature, value measured, wanted, result), one line per board and check; <dir>/w/<board>/ has results.txt,
# raw.jsonl (every number a verdict came from) and engine.log of each.
#   SC_SHORT=1  what is wired model by model, without the long sweeps (about half the time)
#   SC_STREAM=0  no streamed songs beside `gain` (they take a second sandbox with stand-in services)
#   SFX_CASES='eq headphone'  only these cases       SOUND_CHECK_SRC=""  no Output Resampler runs on the players       SFX_STOCK=1  the official software       SFX_REPO=<checkout>  another version's hook and pack
#   ENGINEX_RUN='enginex-run sandbox --' (default when that exists) takes a sandbox slot for each board
# A case that a model does not advertise writes no line. A board whose run broke has a line "run" with NA or FAIL.
set -uo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
D=$(realpath -m "${1:?work directory required}")
shift
[ $# -gt 0 ] || set -- JP07 JP08 JP13 JP14 JC11 JC16 JP11 NH08 JP21 JP20 JC11S JP11S NH08S NH10 JP24 RMZ2
mkdir -p "$D/w"
TABLE=$D/matrix.tsv
[ -s "$TABLE" ] || printf 'board\tfeature\tvalue measured\twanted\tresult\n' > "$TABLE"
RUN=${ENGINEX_RUN-}
[ -n "${ENGINEX_RUN+x}" ] || ! command -v enginex-run > /dev/null || RUN='enginex-run sandbox --'
rc=0
# One Engine for a board, one more for each Output Resampler choice of a player (it is read as Engine starts). Track Gain has to be on at Engine start.
ALL=${SFX_CASES:-headroom eq headphone clipper gain colorfx px tails keylock mic sampler silentcue}
[ "${SC_SHORT:-0}" != 1 ] || ALL=${SFX_CASES:-headroom eq headphone gain colorfx px tails keylock mic sampler silentcue}
one() { # board, tag, cases, settings, more variables
    local b=$1 tag=$2 cases=$3 settings=$4
    shift 4
    env SFX_DRIVER="$HERE/sound-check-driver.py" SFX_NO_DRAW=1 SFX_PANEL64=1 SFX_SECONDS="${SFX_SECONDS:-1500}" SFX_TAG="$tag" SFX_CASES="$cases" SFX_SETTINGS="$settings" "$@" \
        $RUN bash "$HERE/stem-fx-sandbox.sh" "$D/w" "$b" > "$D/w/$b$tag.log" 2>&1 || rc=1
    local o=$D/w/$b$tag
    # What this run measured takes the place of what an earlier run of the same cases wrote.
    if [ -s "$o/matrix.tsv" ]; then
        awk -F'\t' 'NR == FNR { seen[$1 FS $2] = 1; next } FNR == 1 || !(($1 FS $2) in seen)' "$o/matrix.tsv" "$TABLE" > "$TABLE.new"
        cat "$o/matrix.tsv" >> "$TABLE.new"
        mv "$TABLE.new" "$TABLE"
    else
        printf '%s\trun%s\tno result (%s)\ta run to its end\tNA\n' "$b" "$tag" "$(tail -n 1 "$D/w/$b$tag.log" | tr '\t' ' ' | cut -c1-200)" >> "$TABLE"
    fi
}
# Streamed songs need a stand-in for the services: another sandbox (tidal-stems-sandbox.sh), with sound-check-stream.py, on the models it knows.
stream() { # board
    local b=$1 s=$D/stream
    case $b in JP07 | JP13 | JC11 | NH08 | JP21 | NH10 | JC11S | JP24 | RMZ2) ;; *) return 0 ;; esac
    mkdir -p "$s/bin"
    # What the board's sandbox built is used again.
    if [ -x "$D/w/bin/enginex-suite" ] && [ ! -e "$s/bin/armhf.ok" ]; then mkdir -p "$s/bin/armhf" && cp "$D/w/bin/alsa.so" "$D/w/bin/identity.so" "$D/w/bin/libengine-ui-hook.so" "$D/w/bin/enginex-suite" "$s/bin/armhf/" && : > "$s/bin/armhf.ok"; fi
    if [ -x "$D/w/bin64/enginex-suite" ] && [ ! -e "$s/bin/arm64.ok" ]; then mkdir -p "$s/bin/arm64" && cp "$D/w/bin64/alsa.so" "$D/w/bin64/identity.so" "$D/w/bin64/libengine-ui-hook.so" "$D/w/bin64/enginex-suite" "$s/bin/arm64/" && : > "$s/bin/arm64.ok"; fi
    if [ -d "$D/w/packs" ] && [ ! -e "$s/packs.ok" ]; then cp -a "$D/w/packs" "$s/packs" && : > "$s/packs.ok"; fi
    [ ! -f "$D/w/$b.ext2" ] || [ -f "$s/$b.ext2" ] || ln "$D/w/$b.ext2" "$s/$b.ext2"
    # Deezer's song is TIDAL's, 10 dB down.
    if [ ! -f "$s/plain.flac" ]; then
        TIDAL_PREPARE=1 $RUN bash "$HERE/tidal-stems-sandbox.sh" "$s" "$b" > "$s/prepare.log" 2>&1 || return 1
    fi
    ffmpeg -loglevel error -y -i "$s/plain.flac" -af volume=-10dB -c:a flac "$s/deezer.part.flac" && mv "$s/deezer.part.flac" "$s/deezer.flac" || return 1
    # The generic service fixture advertises fixed metadata. Here the loudness has to belong to the actual file.
    local lufs peak
    ffmpeg -hide_banner -nostats -i "$s/plain.flac" -af ebur128=peak=true -f null - > "$s/plain.level" 2>&1 || return 1
    lufs=$(awk '$1 == "I:" {value=$2} END {print value}' "$s/plain.level")
    peak=$(awk '$1 == "Peak:" {value=$2} END {print value}' "$s/plain.level")
    [ -n "$lufs" ] && [ -n "$peak" ] || return 1
    env TIDAL_PLAIN_LUFS="$lufs" TIDAL_PLAIN_PEAK_DB="$peak" SBX_NO_DRAW=1 SBX_TRACE=/tmp/play.bin TIDAL_SETTINGS=track_gain=0 TIDAL_DRIVER="$HERE/sound-check-stream.py" TIDAL_SECONDS=600 \
        $RUN bash "$HERE/tidal-stems-sandbox.sh" "$s" "$b" > "$s/$b.log" 2>&1 || rc=1
    if [ -s "$s/$b/matrix.tsv" ]; then
        awk -F'\t' 'NR == FNR { seen[$1 FS $2] = 1; next } FNR == 1 || !(($1 FS $2) in seen)' "$s/$b/matrix.tsv" "$TABLE" > "$TABLE.new"
        cat "$s/$b/matrix.tsv" >> "$TABLE.new"
        mv "$TABLE.new" "$TABLE"
    else
        printf '%s\trun-stream\tno result (%s)\ta run to its end\tNA\n' "$b" "$(tail -n 1 "$s/$b.log" | tr '\t' ' ' | cut -c1-200)" >> "$TABLE"
    fi
    rm -f "$s/$b.ext2"
}

# Boards whose official system is the same file share one unpacked image: it is unpacked once, and goes after the last of them.
family() {
    case $1 in
    JP07 | JP08 | JP11) echo a ;; JP13 | JP14) echo b ;; JC11 | JC16 | NH08) echo c ;;
    JP21 | JP20 | JC11S | JP11S) echo d ;; NH08S | NH10) echo e ;; JP24 | RMZ2) echo f ;; *) echo "$1" ;;
    esac
}
boards=("$@")
for n in "${!boards[@]}"; do
    b=${boards[$n]}
    for o in "$D"/w/*.ext2; do
        [ -f "$o" ] && [ ! -f "$D/w/$b.ext2" ] && [ "$(family "$(basename "$o" .ext2)")" = "$(family "$b")" ] && ln "$o" "$D/w/$b.ext2"
    done
    # One board at a time.
    # tglive asks what happens when Track Gain was off as Engine started.
    tg='track_gain=0\n'; [ "$ALL" != tglive ] || tg=
    # Auto Tune needs the card clock to match Engine's 44.1 kHz samples on these two boards.
    card=()
    case "$b" in
        JP24 | RMZ2)
            case " $ALL " in
                *" colorfx "* | *" autotune "* | *" moves "*) card=("SFX_CARD_CLOCK=${SFX_CARD_CLOCK:-44100}") ;;
            esac ;;
    esac
    [ "$ALL" = stream ] || one "$b" "" "$ALL" "${SFX_SETTINGS:-$tg}" "${card[@]}"
    case " $ALL " in *" stream "*) stream "$b" || rc=1 ;; *" gain "*) [ "${SC_STREAM:-1}" = 0 ] || stream "$b" || rc=1 ;; esac
    case $b in
    JP07 | JP08 | JP13 | JP14)
        [ "$ALL" = stream ] || for src in ${SOUND_CHECK_SRC-sinc cubic direct}; do
            s=; [ "$src" = sinc ] || s="src_mode=$src\\n"
            one "$b" "-$src" players "$s" SC_SRC=$src SFX_CARD_LAST=1 SFX_CARD_NAMES=1 SFX_NO_CAPTURE=1 SFX_CARD_CLOCK=0
        done ;;
    esac
    printf '%s: ' "$b"
    awk -F'\t' -v b="$b" '$1 == b { n[$5]++ } END { for (k in n) printf "%s %d  ", k, n[k]; print "" }' "$TABLE"
    later=0
    for next in "${boards[@]:$((n + 1))}"; do [ "$(family "$next")" != "$(family "$b")" ] || later=1; done
    [ "${SOUND_CHECK_KEEP_IMAGES:-0}" = 1 ] || [ $later = 1 ] || for o in "$D"/w/*.ext2; do
        [ ! -f "$o" ] || [ "$(family "$(basename "$o" .ext2)")" != "$(family "$b")" ] || rm -f "$o"
    done
    rm -f "$D/w/$b"/root/tmp/pcm.raw "$D/w/$b"-*/root/tmp/pcm.raw "$D/w/$b"*/stick.img
done
exit $rc
