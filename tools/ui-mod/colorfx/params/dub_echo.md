# Dub Echo parameters (cfx_dub_echo.h on cfx_tape.h)

Design: the shared tape core (two independent channels, 1 s lines) plus dub voicing: three delay types (digital, tape, analog),
a pre-filter on the send, a post-filter on the return and a high-frequency control. The knob rides the send. Repeats darken as
they decay (low-pass in the loop), feedback can self-oscillate in a controlled way (saturator ceiling limits the level), the
delay time bends smoothly. All numbers are in the tables at the top of `cfx_dub_echo.h`.

| id | meaning | range / curve | centre | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | send into the line; bipolar (rides the send) | codes 127 / 128 = 0, dry exactly; send = pwl(n): 0 -> 0, 0.02 -> 0.06, 0.2 -> 0.35, 0.5 -> 0.68, 1 -> 1.0. Side tilts the loop low-pass by 2^(0.7 b): dark left, bright right | 127 / 128 | 0.5 | 30 ms, tilt 60 ms |
| `CFX_P_PARAM` (alias `CFX_P_TIME`) | delay length | pwl: 0 -> 35 ms, 0.25 -> 120 ms, 0.5 -> 375 ms, 0.75 -> 600 ms, 1 -> 950 ms | 0.5 | 0.5 | glide per type |
| `CFX_P_LEVEL` | input volume (also drives the saturator) | pwl: 0 -> 0, 0.5 -> 1, 1 -> 1.6 | | 0.5 | 30 ms |
| `CFX_P_FEEDBACK` | loop gain | pwl: 0 -> 0, 0.5 -> 0.5, 0.8 -> 0.82, 0.9 -> 0.98, 1 -> 1.10 (self-oscillation from about 0.93) | | 0.5 | 50 ms |
| `CFX_P_HOLD` | freeze the loop | below 0.5 off; same crossfade, rounding and guarantees as Echo | | 0 | 40 ms |
| `CFX_P_TYPE` | delay type | nearest of 3: 0 digital, 0.5 tape, 1 analog | | 0.5 (tape) | voice values 60 ms |
| `CFX_P_TONE` | high-frequency control: loop low-pass x 2^(3.2 (x - 0.5)) (x0.33 .. x3) | | 0.5 | 0.5 | 60 ms |
| `CFX_P_X0` | pre-filter on the send | below 0.5: low-pass 20 kHz -> 250 Hz (12 dB); above: band-pass 250 Hz -> 4 kHz; engages along a smoothstep (3u^2 - 2u^3, u = distance from 0.5 over 0.075) either side; exactly off at 0.5 | 0.5 | 0.5 | 30 ms |
| `CFX_P_X1` | post-filter on the return | same law as X0 | 0.5 | 0.5 | 30 ms |
| `CFX_P_X2` | return level | pwl: 0 -> 0, 0.25 -> 0.25, 0.5 -> 1, 1 -> 1.8 | | 0.5 | 30 ms |
| `CFX_P_X3` | stereo spread: right time = left x 2^(0.8 (x - 0.5)) | 0.5 = same | | 0.5 | glide |
| other ids | ignored | | | | |

Voices (loop low-pass, second low-pass, high-pass, saturator ceiling, wow, flutter, glide tau, speed limit):

| type | lp | lp2 | hp | ceiling | wow | flutter | glide tau | speed limit |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| digital | 12 kHz | 20 kHz | 40 Hz | 2.0 (clean) | 0 | 0 | 40 ms | 0.70 |
| tape | 5.2 kHz | 16 kHz | 80 Hz | 1.15 | 0.18 ms @ 0.55 Hz | 0.04 ms @ 7.3 Hz | 110 ms | 0.45 |
| analog (BBD-like) | 2.8 kHz | 4.5 kHz | 120 Hz | 0.75 (dirty) | 0.35 ms | 0.06 ms | 200 ms | 0.30 |

Switching the type moves every voice value through its smoother (60 ms): the loop filters, saturator ceiling, wow, flutter, speed
limit and the glide time constant. The glide constants (`kg = 1 / (tau rate)` and the speed lag, 0.2 tau) are derived on the
`CFX_COEF_BLOCK` lattice from the smoothed time constant, so a type change in the middle of a delay-time move does not step the
glide's acceleration (test `test_type_change_during_glide`: largest jerk 1.8e-7 per sample squared, against 2.7e-6 to 4.3e-4 when the
constants switched at once). The tail is kept.
Input guard: every input sample goes through `cfx_in_guard` once (NaN reads 0, |x| <= 64 passes bit for bit, larger values and
infinities clamp to +-64), then denormals read 0; the guarded value feeds the dry path, the send and the filters. The send path clamps at +-8.
Neutral: COLOR codes 127 and 128 give exactly the input. Reset clears lines, filters (loop and dub), glide state, wow phases.
Hold crossfade (0 < h < 1): feedback path `(1 - h) x filtered tap + h x raw tap`, loop gain `g + (1 - g) h^2`, input `x (1 - 2h)`, wow and flutter depth x `(1 - h)`; HOLD at or above 0.5 rounds both channels' times to whole samples (also with X3). TYPE is the nearest of three (boundaries 0.25 and 0.75). X2 = 0 leaves the dry signal bit for bit. Each voice's time glide is d' = v, v follows `clamp((target - d) / (tau rate), +-limit)` through a lag of 0.2 tau; the tests follow it to 0.01 samples for every type.
