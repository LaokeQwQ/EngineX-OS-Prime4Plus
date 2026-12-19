#!/bin/sh
# #465 lab: render the audio demonstrations and the plots in README.md.
#   sh tools/pre-echo-lab/run-demos.sh WORKDIR
# WORKDIR must not exist; it receives the float WAVs. The 16-bit FLAC demos go to
# tools/pre-echo-lab/demos/ and the plots to tools/pre-echo-lab/plots/.
# Needs gcc, ffmpeg (FLAC), python3 with numpy and matplotlib.
# The FLACs are all turned down by the same 3 dB so the wettest one (pre-echo with
# feedback stacks on the dry) does not clip in 16 bit; the WAVs are untouched.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
work=${1:?usage: run-demos.sh WORKDIR}
[ ! -e "$work" ] || { echo "$work exists" >&2; exit 1; }
mkdir -p "$work" "$here/demos" "$here/plots"
bin="$work/pre_echo_demo"
gcc -std=c11 -O2 -Wall -Wextra -Werror "$here/pre_echo_demo.c" -lm -o "$bin"

cd "$work"
"$bin" synth 01-dry.wav --rate 48000 --bpm 124
"$bin" render 01-dry.wav 02-pre-echo-1beat.wav --left pre --control -0.85 --feedback 0.55 --bpm 124 --beats 1
"$bin" render 01-dry.wav 03-reverse-reverb-1beat.wav --left rr --control -1 --bpm 124 --beats 1
"$bin" render 01-dry.wav 05-echo-3-4beat.wav --right echo --control 0.7 --feedback 0.5 --bpm 124 --beats 0.75
"$bin" render 01-dry.wav 06-reverse-delay-1beat.wav --right rdelay --control 0.8 --feedback 0.4 --bpm 124 --beats 1
"$bin" render 01-dry.wav 07-performance.wav --scenario performance --events performance.csv --bpm 124
"$bin" render 01-dry.wav performance-dry.wav --scenario performance --dry-only 1 --bpm 124
for m in pre:-1:echo rr:-1:echo pre:1:echo pre:1:rdelay; do
  l=${m%%:*}; rest=${m#*:}; c=${rest%%:*}; r=${rest#*:}
  key=$l; [ "$c" = 1 ] && key=$r
  "$bin" probe probe-$key.wav --left "$l" --right "$r" --control "$c" --bpm 120 --beats 1 --feedback 0.5
done

for f in 01-dry 02-pre-echo-1beat 03-reverse-reverb-1beat 05-echo-3-4beat \
         06-reverse-delay-1beat 07-performance; do
  ffmpeg -loglevel error -y -i "$f.wav" -af volume=-3dB -c:a flac -sample_fmt s16 -compression_level 12 "$here/demos/$f.flac"
done
cp performance.csv "$here/demos/07-performance-events.csv"
python3 -I "$here/plot_lab.py" "$work" "$here/plots"
echo "demos in $here/demos, plots in $here/plots"
