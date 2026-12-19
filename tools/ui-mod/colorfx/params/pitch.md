# Pitch parameters

The module quantises controls to the reference 8-bit range before applying these curves.

| ID | Meaning | Range | Centre code | Default | Smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | Bipolar pitch shift | -12 to +12 semitones, piecewise linear at 0, 0.1, 0.25, 0.5, 0.75 and 1.0 of travel | 127 and 128 are neutral | 0 semitones | 4 ms to 500 ms from `CFX_P_PARAM` |
| `CFX_P_PARAM` | Glide time | 4 ms to 500 ms, exponential | n/a | 44.7 ms | Applies to the shift target |

The wet path uses a two-head, WSOLA-aligned resampler with 22 ms grains and a +/-10 ms alignment search. The dry path has the same fixed latency, 21.1 ms at 48 kHz, so returning the colour control to the neutral band releases to a delayed, bit-exact dry signal. Single tones from 55 Hz through 1 kHz stay within 12 cents at the tested +/-1, +/-3, +/-7 and +/-12 semitone shifts. At 41.2 Hz, the +/-1 semitone case can remain within about 100 cents because its half-period exceeds the 10 ms alignment search.

The time-domain overlap can smear unrelated simultaneous notes. The checked chord-plus-bass render reaches a fitted partial SDR of at least 5.5 dB at the tested shifts, with an 8.4 dB mean. A transient can be phase-dependent, with the measured click peak loss reaching about 35 dB at -12 semitones. The release holds the heads until their residual wet contribution is low before realignment. A 440 Hz release render measured a worst 4.36 dB RMS dip, bounded by the 6 dB test limit.
