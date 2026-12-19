# Jet parameters (cfx_jet.h on cfx_tape.h)

Design: the tape core as a short modulated delay (line of 2048 floats per channel, whole-sample reads are not used because the
delay always moves). The delay sweeps exponentially (log-domain sine) around 1.9 ms by +-oct/2 octaves, 0.3 .. 12 ms at full
colour. Regeneration (positive or negative) runs through the loop high-pass (80 Hz), a loop low-pass that darkens with the amount
(7.5 kHz down to 4.9 kHz) and the saturator (ceiling 1.6). The right channel sweeps with a phase offset. Wet level is compensated
for the regeneration (sqrt(1 - 0.7 g^2)); the output is normalised by 1 / (1 + 0.4 mix + 0.4 mix |g|) so that loudness and
peaks stay within a few dB of the input. Every control passes a smoother; the sweep phase is 0 after reset. All numbers are the
`#define`s and tables at the top of `cfx_jet.h`.

| id | meaning | range / curve | centre | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | amount and sign; bipolar | codes 127 / 128 = 0 (dry exactly). With n = 0..1 each side: wet mix = pwl(n): 0 -> 0, 0.1 -> 0.25, 0.4 -> 0.6, 1 -> 0.95; sweep depth 1.4 + 3.9 n octaves; regeneration 0.85 n^0.7 (cap 0.92), negative on the left, positive on the right; stereo phase offset 0.10 + 0.15 n turns; loop low-pass 7.5 kHz x (1 - 0.35 n) | 127 / 128 | 0.5 | mix 40 ms, regeneration 60 ms, depth and offset 120 ms, low-pass 120 ms |
| `CFX_P_PARAM` | sweep rate | 0.08 Hz x 2^(5.23 p): 0.08 Hz at 0, 0.49 Hz at 0.5, 3 Hz at 1 | | 0.5 | 150 ms |
| `CFX_P_FEEDBACK` | regeneration trim | x (0.5 + p): 0.5 = nominal, cap 0.92 | | 0.5 | with the regeneration |
| `CFX_P_LEVEL` | wet trim | pwl: 0 -> 0, 0.5 -> 1, 1 -> 1.3 | | 0.5 | with the mix |
| other ids (HOLD, TIME, TYPE, TONE, X*) | ignored | | | | |

Neutral: COLOR codes 127 and 128 give exactly the input: mix 0, normalisation 1, bit for bit.
The sweep phase is exactly 0 at the first sample after prepare or reset (left delay 1.9 ms, right delay at the phase offset). The loop low-pass corner is capped at 0.45 of the sample rate. The first echo of an impulse is `mix sqrt(1 - 0.7 g^2) x tap` times the normalisation (tested through two regeneration trims).
The sweep keeps running while the mix is 0, so engaging never starts a phase from zero except after reset.
Input guard: every input sample goes through `cfx_in_guard` once (NaN reads 0, |x| <= 64 passes bit for bit, larger values and infinities clamp
to +-64), then denormals read 0; the guarded value feeds the dry path and the send. The send path clamps at +-8.
