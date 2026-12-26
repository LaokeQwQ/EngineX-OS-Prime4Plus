#!/usr/bin/env python3
"""Sandbox only (tidal-stems-sandbox.sh): writes a short test song (kick, bass and a lead), so its Stems and waveforms are not empty.
Arguments: the file, its seconds and, for a song that is told from the first by ear and by bytes, a pitch factor."""
import array
import math
import sys
import wave

rate, seconds = 44100, int(sys.argv[2])
pitch = float(sys.argv[3]) if len(sys.argv) > 3 else 1
beat = rate // 2  # 120 BPM
frames = array.array("h")
for i in range(rate * seconds):
    into = (i % beat) / rate
    kick = math.exp(-into * 18) * math.sin(2 * math.pi * (50 + 90 * math.exp(-into * 40)) * into)
    bar = i // (beat * 4)
    bass = 0.35 * math.sin(2 * math.pi * pitch * (55, 65.4, 49, 73.4)[bar % 4] * i / rate)
    lead = 0.25 * math.sin(2 * math.pi * pitch * (440, 523.25, 392, 587.33)[(i // beat) % 4] * i / rate) * (1 if bar % 2 else 0.3)
    v = 0.55 * kick + bass
    frames.append(int(max(-1, min(1, v + lead)) * 26000))
    frames.append(int(max(-1, min(1, v + lead * 0.7)) * 26000))
with wave.open(sys.argv[1], "wb") as w:
    w.setnchannels(2)
    w.setsampwidth(2)
    w.setframerate(rate)
    w.writeframes(frames.tobytes())
