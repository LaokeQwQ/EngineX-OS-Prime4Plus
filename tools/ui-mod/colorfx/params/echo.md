# Echo parameters (cfx_echo.h on cfx_tape.h)

Design: two independent tape-echo cores (left, right), each a delay line of up to 1 s (power-of-two size chosen per rate:
32768 / 65536 / 131072 floats) read with a four-point Hermite tap. The delay time glides like a tape capstan: velocity limited
(0.45 samples per sample = repeats bend between 0.55x and 1.45x), critically damped, lands exactly on the target. The loop has a
one-pole high-pass, a one-pole low-pass and a smooth saturator (cfx_sat3, ceiling 1.2). COLOR is the send into the line; the
dry signal is never touched; the return stays open, so tails ring out when COLOR returns to the centre. HOLD freezes the loop.
Everything is per sample; filter coefficients refresh on the CFX_COEF_BLOCK lattice; block size never changes the output.

All numbers live in the `static const` block and `#define`s at the top of `cfx_echo.h`.

| id | meaning | range / curve | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | send into the echo; bipolar | code 127 and 128 = 0 (dry, exactly); `cfx_bipolar8` gives n = 0..1 each side; send = pwl(n): 0 -> 0, 0.02 -> 0.06, 0.20 -> 0.32, 0.50 -> 0.62, 1.00 -> 0.95 | 127 / 128 | 0.5 | send 30 ms |
| COLOR side | left (b < 0): dark tape, loop low-pass 5 kHz x 2^b (2.5 kHz at 0), high-pass 90 Hz x 2^(1.6 b) (30 Hz). Right (b > 0): bright, low-pass up to 10 kHz, high-pass up to 273 Hz, loop gain +0.10 b | | | | filters 60 ms, loop gain 50 ms |
| `CFX_P_PARAM` (alias `CFX_P_TIME`) | delay time | pwl: 0 -> 60 ms, 0.25 -> 190 ms, 0.5 -> 375 ms, 0.75 -> 620 ms, 1 -> 950 ms (exact at every rate) | 0.5 | 0.5 | glide: tau 90 ms, speed lag 16 ms, limit 0.45 |
| `CFX_P_FEEDBACK` | loop gain | pwl: 0 -> 0, 0.5 -> 0.5, 0.85 -> 0.92, 1 -> 1.04 (self-oscillates, level bounded by the saturator, about 0.4 at 1.04) | | 0.5 | 50 ms |
| `CFX_P_HOLD` | freeze the loop | below 0.5 off, otherwise on; time rounds to a whole sample while held | | 0 | 40 ms crossfade |
| `CFX_P_LEVEL` | return gain | pwl: 0 -> 0, 0.25 -> 0.25, 0.5 -> 1 (0 dB), 1 -> 1.8 | | 0.5 | 30 ms |
| `CFX_P_X0` | stereo spread: right time = left x 2^(0.8 (x - 0.5)) | 0.5 = same | | 0.5 | glide |
| `CFX_P_X1` | tape wow and flutter amount | 0 .. 0.5 = off, 1 = wow 0.45 ms at 0.6 Hz + flutter 0.06 ms at 6.8 Hz (peak) | | 0.5 | 60 ms |
| other ids | ignored | | | | |

Hold: crossfades only the feedback path (filter and saturator out, gain exactly 1, input muted by h = 0.5, loop gain rises as h^2
so there is no surge); the returned wet tap stays the filtered one, so the sound does not jump. A whole-sample delay is read
exactly, so the frozen loop is a bit-exact pure delay: no decay, no growth (measured over 10 minutes, see the report). During the crossfade (0 < h < 1) the feedback path is `(1 - h) x filtered tap + h x raw tap`, the loop gain is `g + (1 - g) h^2`, the input is `x (1 - 2h)` (0 from h = 0.5), and wow and flutter depth scale by `(1 - h)`; the tests check this against a double-precision model.
The loop low-pass corner (5 kHz x 2^colour) is capped at 0.45 of the sample rate (9.9 kHz at 22.05 kHz). The time glide is the model of the header comment of `cfx_tape.h`: d' = v, v follows `clamp((target - d) / (tau rate), +-0.45)` through a lag of 16 ms (`1 - exp(-1 / (0.016 rate))` per sample), tau 90 ms; the tests follow it to 0.01 samples.
Hold with nothing in the loop (COLOR at the centre before it was engaged) freezes silence.

Neutral: COLOR codes 127 and 128 give exactly the input (send 0, empty line, `x + ret * 0`), bit for bit.
Reset: lines, filters, glide state, wow phases cleared; smoothers snap to the parameters held at that moment.
Input guard: every input sample goes through `cfx_in_guard` once (NaN reads 0, |x| <= 64 passes bit for bit, larger values and infinities clamp
to +-64), then denormals read 0; the guarded value feeds the dry path and the send. The send path clamps at +-8.
