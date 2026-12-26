# Noise

Source: `cfx_noise.h` (with `cfx_lat.h`). Tests: `test_cfx_noise.c`. Every tunable number is in the `static const` tables and `CFX_NZ_*` defines at the top of the header. Nothing here is matched to a reference capture; every number below is a design choice (see the end of this file).

## Design

A deterministic white-noise oscillator is band-pass filtered by a resonant IirFilter (a TPT state-variable band-pass) and added to the input through a smoothed gain, while the input ducks slightly as the noise grows.

Per channel: `xorshift32` (`cfx_rng_*`) draws one uniform value per sample in [-1, 1), scaled by sqrt(3) to unit variance, then the band-pass `v1` (peak gain 1 at the centre), a normalisation, the smoothed noise gain, a soft limiter, and `out = duck * input + noise`.

- Noise source. One generator per channel, seeds `0x1f123bb5` (left, and the only channel of a mono run) and `0x6c078965` (right), each followed by 32 discarded draws. The seeds are fixed constants and the sequence restarts on `prepare()` and `reset()`, so a render is reproducible (and identical on aarch64 and armhf built with `-ffp-contract=off`). Channels are decorrelated by their own generator (different, well separated starting states of the 2^32-1 period). The generator is drawn on every sample, whatever the controls do, so the noise at tick t never depends on the control history. Measured on 2^21 samples: variance 0.999, spectrum flat within 0.03 dB over 16 band groups, autocorrelation under 0.002 at lags 1..200, L/R cross-correlation under 0.0024 at lags -200..200, no repeated generator state.
- Band-pass and calibration. The filter is a bilinear (TPT) band-pass with g = tan(pi fc / rate) and k = 1 / Q. The white-noise power gain of its unity-peak form is exactly `k g / (1 + g^2 + g k)`, and the coefficient refresh divides by its square root, so the RMS of the filtered noise is the calibrated level whatever the centre and Q (measured within 0.18 dB over the table below, all three PARAM extremes, and 22.05 to 96 kHz).
- Coefficient updates and smoothing. Controls go through one-pole smoothers with fixed times in seconds, evaluated on the `CFX_COEF_BLOCK` lattice (16 samples, keyed to `base.tick`). At each lattice tick the smoothers advance 16 samples, the coefficients (a1, a2, a3, normalisation) and both gains are rebuilt for that value, and the sample path interpolates linearly from the previous values, one add per value per sample. A fast knob move leaves no steps. A control change made between two lattice ticks takes effect at the next one (at most 15 samples, 0.31 ms at 48 kHz): this is what keeps the output independent of the host's block size. When nothing moves no coefficient is rebuilt.
- Neutral. Codes 127 and 128 are the neutral band. Once settled the noise gain is exactly 0 and the input gain exactly 1, the output is the input itself, bit for bit, and the band-pass state is held at rest. Leaving the band, the noise fades in over the first `CFX_NZ_FADE_U` = 0.06 of the knob (about 8 codes, smoothstep), so there is no step at the band edge. While no noise is audible the band centre and Q take their target values at once, so the first move out of the band does not depend on history.
- Gain law (input duck and noise level). Both follow the knob distance u from the band edge (0..1). `out = duck(u) * input + noise(u)`. The duck is -0.15 dB at u = 0.1 and -7 dB at the end stop (table below); the noise is limited at +-1.4 (identity up to 0.9, tanh-shaped between), so with `|input| <= 1` the output never exceeds `duck + 1.4 <= 2.4`; measured worst peak on full-scale square and sine inputs over every 5th code, three PARAM values and 22.05 / 48 / 96 kHz: 1.16. Every input sample goes through the module-wide guard `cfx_in_guard` exactly once, where the process loop reads it: NaN becomes 0, infinities and anything beyond +-64 are clamped to +-64, everything else passes bit for bit. The guarded value is used on every path (neutral and dry output, duck, noise path), so hostile input cannot leave the neutral band either: at codes 127 and 128 the output is the guarded input (NaN gives 0, infinity gives +-64). The noise itself does not depend on the input, so no state can become non-finite.
- Mono and stereo. Mono processes channel 0 only with the left generator, so a mono run equals the left channel of a stereo run (tested). Channels are fully independent (an impulse on one never reaches the other).

## Parameters

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| CFX_P_COLOR | bipolar noise position: right of the band a rising sweep noise, left of it a dark wash | codes 0..255, neutral band 127..128 (dry, no noise) | 127 / 128 | 0.5 | noise gain and input duck 12 ms, band centre and Q 25 ms (all on the 16-sample lattice) |
| CFX_P_PARAM | resonance of the band-pass (Q): wide hiss at 0, narrow whistling band at 1 | 0..1 | none (not bipolar) | 0.5 | 25 ms; takes its value at once while no noise is audible |

Other ids are ignored.

## Curves

Knob distance u = (code - 128) / 127 on the right, (127 - code) / 127 on the left; the table abscissae are u.

Noise level in dBFS RMS of the added noise (after the band-pass, before the limiter), multiplied by the fade-in smoothstep(u / 0.06):

| u | 0 | 0.10 | 0.25 | 0.50 | 0.75 | 1.00 |
| --- | --- | --- | --- | --- | --- | --- |
| right (rising sweep) | -54 | -47 | -39.5 | -29 | -21 | -15 |
| left (dark wash) | -54 | -47 | -39.5 | -30 | -22.5 | -16.5 |

Measured (silent input, 48 kHz, averaged over seconds; PARAM 0.5, identical within 0.2 dB at PARAM 0 and 1):

| code | 255 | 240 | 215 | 190 | 170 | 150 | 140 | 133 | 129 | 0 | 15 | 40 | 65 | 90 | 110 | 120 | 126 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| dBFS RMS | -15.1 | -17.9 | -23.1 | -29.5 | -36.1 | -43.3 | -47.3 | -53.9 | -79.8 | -16.6 | -19.4 | -24.4 | -30.4 | -37.8 | -45.2 | -50.1 | -79.8 |
| centre Hz | 12997 | 8277 | 3657 | 1390 | 504 | 200 | 132 | 99 | 83 | 300 | 255 | 194 | 148 | 115 | 95 | 86 | 81 |

Band centre (octaves above 20 Hz, o = log2(fc / 20)): right 80 Hz / 300 Hz / 1.5 kHz / 5 kHz / 13 kHz at u = 0 / 0.25 / 0.5 / 0.75 / 1 (a riser from low rumble to bright hiss); left 80 Hz / 150 Hz / 300 Hz at u = 0 / 0.5 / 1. The centre is clamped at 0.45 x the sample rate, so the same code gives the same Hz from 22.05 to 96 kHz (9.9 kHz clamp at 22.05 kHz).

Q by PARAM 0 / 0.25 / 0.5 / 0.75 / 1: 0.45 / 0.70 / 1.00 / 2.40 / 8.00 (-3 dB width = centre / Q). The Q is scaled down on the left by 1 - 0.45 u (0.55 at the left end stop) so the wash widens. Measured spectra match the analytic response of the band-pass within 0.4 dB over a third-octave grid (codes 255, 200, 160, 0, 60 at five PARAM values).

Input duck by u 0 / 0.1 / 0.25 / 0.5 / 0.75 / 1: 0 / -0.15 / -1 / -3 / -5 / -7 dB, same on both sides (measured by a 1 kHz sine lock-in within 0.02 dB).

## Test fixtures

The tests do not read the tables of the header: `test_cfx_noise.c` carries its own copy of every number in this file (`fxn_*`, `FXN_*`) and checks the effect against it with measured levels, band shapes (analytic response), the duck (lock-in), an independent double-precision oracle (smoothing times 12 / 25 / 25 ms, soft limiter 0.9 / 1.4, seeds) and fixed literals for the soft limiter, the lattice timing (first noise sample 16 samples after a control change, 1 sample after a change exactly on a tick) and the duck smoothing (63 % after 12 ms, measured 11.85 ms). Tuning a number means editing the header and the fixture block of the test together.

## Chosen without a capture behind it

Everything above: the colour sides and their centre curves, the level and duck tables, the fade-in width, the Q table, the left-side widening, the smoothing times (12, 25 ms), the limiter (0.9 / 1.4), the neutral band 127..128, the seeds, uniform instead of Gaussian white noise, and the 16-sample control latency. The tuning round should look first at the level table (how loud the end stop should be on music), the right-side centre curve, and whether the left wash should be brighter or darker.
