#!/bin/bash
# The web files of a film (clip-recorder.sh), for the website and the READMEs:
#   bash tools/az01-packer/clip_export.sh <film.mkv> <out dir> <name> [from] [seconds] [webp from] [webp seconds] [still at]
#   <name>.mp4   the film: 1280x800, H.264, 60 pictures a second, AAC sound when the film has sound that is not silence, at most 6 MB
#   <name>.webp  the same moving in a README: 800x500, 12 pictures a second, endless, at most 2.5 MB
#   <name>.jpg   one still, 1280x800, at most 250 KB
# CLIP_STILLS_ONLY=1 leaves <name>.mp4 as it is.
# Nothing is drawn or sped up; the sound gets one fixed gain so that its loudest moment is at -1 dB.
set -euo pipefail
in=${1:?film} out=${2:?output directory} name=${3:?name} from=${4:-0} len=${5:-20} wfrom=${6:-$from} wlen=${7:-8} at=${8:-$wfrom}
mkdir -p "$out"
ff="ffmpeg -hide_banner -loglevel error -nostdin -y"
sound=()
peak=$(ffmpeg -hide_banner -nostdin -ss "$from" -t "$len" -i "$in" -map 0:a -af volumedetect -f null - 2>&1 | sed -n 's/.*max_volume: \(.*\) dB/\1/p' || true)
if [ -n "$peak" ] && awk "BEGIN { exit !($peak > -60) }"; then
    end=$(awk "BEGIN { print $len - 0.25 }")
    sound=(-map 0:a -af "volume=$(awk "BEGIN { print -1 - ($peak) }")dB,afade=t=in:d=0.02,afade=t=out:st=$end:d=0.25" -c:a aac -b:a 160k)
fi
if [ -z "${CLIP_STILLS_ONLY:-}" ]; then # two passes: the best picture 5.6 MB can hold
    rate=$(awk "BEGIN { printf \"%d\", 5550000 * 8 / $len - ${#sound[@]} / (${#sound[@]} + .001) * 160000 }")
    video=(-map 0:v -c:v libx264 -preset slow -profile:v high -b:v "$rate" -pix_fmt yuv420p -vf "scale=out_color_matrix=bt709:out_range=tv" \
        -colorspace bt709 -color_primaries bt709 -color_trc bt709 -passlogfile "$out/$name-pass")
    $ff -ss "$from" -t "$len" -i "$in" "${video[@]}" -pass 1 -an -f null -
    $ff -ss "$from" -t "$len" -i "$in" "${video[@]}" -pass 2 "${sound[@]}" -movflags +faststart "$out/$name.mp4"
    rm -f "$out/$name-pass"*
fi
for quality in 82 74 66 58 50 42 34; do
    $ff -ss "$wfrom" -t "$wlen" -i "$in" -map 0:v -vf "fps=12,scale=800:-2:flags=lanczos" -c:v libwebp_anim -lossless 0 -quality $quality -compression_level 4 -loop 0 -an "$out/$name.webp"
    [ "$(stat -c %s "$out/$name.webp")" -gt 2500000 ] || break
done
for q in 2 3 4 5 7 9; do
    $ff -ss "$at" -i "$in" -frames:v 1 -q:v $q "$out/$name.jpg"
    [ "$(stat -c %s "$out/$name.jpg")" -gt 250000 ] || break
done
$ff -i "$out/$name.mp4" -vf "fps=2,scale=426:-1,tile=6x8" -frames:v 1 "$out/$name-sheet.png"
ls -l "$out/$name".* | awk '{ print $5, $9 }'
ffprobe -v error -show_entries stream=codec_name,width,height,r_frame_rate,pix_fmt:format=duration -of compact "$out/$name.mp4"
echo "webp quality $quality, peak before the gain ${peak:-none} dB"
