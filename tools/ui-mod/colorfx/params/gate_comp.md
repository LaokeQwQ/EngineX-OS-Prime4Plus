# Gate Comp

Design (clean room, from the report's structure line "band division followed by four compressor paths and four gate paths,
envelope tracking, and state updates"; no capture exists, every number below is a design choice): the input is cleaned
(`cfx_dy_clean`), split into four bands by a Linkwitz-Riley 4th-order crossover at 150 Hz, 1 kHz and 5 kHz with all-pass
compensation (`cfx_dynamics.h`), and every band has one compressor path and one gate path, each with its own power envelope. The
band gain is compressor gain times gate gain; the gained bands are summed, a ceiling bounds the sum, and a cross-fade hands over
between the band sum and the dry signal. Latency 0 samples (no look-ahead; the crossover is IIR). Source: `cfx_gate_comp.h`
(all tunable numbers in the block at its top), `cfx_dynamics.h` (shared primitives, prefix `cfx_dy_`).

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | below the centre the gate engages and deepens, above it the compressor | 8-bit code 0..255 | 127 and 128 (neutral band, exactly dry) | 0.5 | thresholds, ratio, range 35 ms, ceiling 35 ms, cross-fade 20 ms in / 50 ms out |
| `CFX_P_PARAM` | speed of every attack, release and hold time: 2^(4 (p - 0.5)), 0.25x (tight, fast) .. 1x (centre) .. 4x (slow, smooth) | 8-bit code | 127.5 (1x) | 0.5 | none needed: a time constant can jump, the envelopes and gains are continuous. Counts only while COLOR is off the centre |
| `CFX_P_X0` | stereo link: 0.5 and up detects on the louder channel and applies one gain to both, below 0.5 every channel on its own | switch at 0.5 | n/a | 0.5 (linked) | none, read on the 16-sample lattice; leaving the link copies the shared state to channel 1 |

Other ids are ignored. Read on the `CFX_COEF_BLOCK` (16 sample) lattice from the absolute sample counter, so the output does not
depend on the block size (bit exact in the conformance suite).

## Signal path

1. `cfx_dy_clean` = the module-wide guard `cfx_in_guard` (NaN becomes 0, infinities and anything beyond +-64 clamp to +-64, the rest passes bit for bit) followed by the flush of |x| under 1e-20 to 0. One sanitiser for every path: the dry and neutral output (so codes 127 and 128 output the guarded input: NaN gives 0, infinity gives +-64), the splitter and the detectors.
2. Four bands: LR4 at f2 = 1 kHz splits the input; the low half passes the all-pass of f3 (5 kHz) and is split at f1 = 150 Hz; the high
   half passes the all-pass of f1 and is split at f3. 11 TPT state-variable sections per channel. LR4 low-pass plus high-pass is exactly
   the 2nd-order Butterworth all-pass of its crossover point, so the four bands sum to A1 A2 A3: flat magnitude, phase only. Measured
   (`test_cfx_dynamics`): sum within 0.00001 dB (22.05 and 44.1 kHz), 0.00003 (48), 0.00005 (88.2), 0.00018 dB (96 kHz) from 20 Hz to
   0.45 x rate; recombined impulse energy 1 +-1e-3; -6.02 dB (+-0.15) on both sides of each crossover; band 0 under -40 dB two octaves
   above its edge; first sample of the sum non-zero (zero latency).
3. Per band, per channel (or once per band when linked): power envelopes `e = cfx_env_run(x^2)`, one for the compressor (attack and release
   below) and one fast one for the gate. The level reading is `10 log10(2 e)`: a sine reads its own amplitude in dB, plus the lean of
   the fast-attack follower: measured +0.6 dB (low band, 100 Hz), +2.1 dB (400 Hz, 2.5 kHz, 9 kHz). `cfx_log2f` per band per sample, only
   while the compressor slope is above 0.
4. Compressor: soft knee 8 dB, gain reduction `m * over` above the knee (`m = 1 - 1/ratio`), quadratic inside, per sample, no
   gain smoothing beyond the level envelope (the envelope is the smoother: constant dB per second release). Gain = makeup - reduction.
5. Gate (per band): opens when the envelope is above the open threshold, stays open above the close threshold (4 dB lower, the
   hysteresis; any level between them re-arms the hold) and for the hold time after it; closed, the gain target is the range. The gain
   moves with the opening or closing time constant and lands exactly on its target.
6. Sum of `gain x band`, ceiling, cross-fade with the dry signal.

## Curves (colour distance a = |COLOR| 0..1: `cfx_bipolar8(code, 127, 128)`; gate below the centre, compressor above)

Per band the controls are `cfx_gc_lref_db` (typical band level, peak-equivalent dB: -8, -12, -19.5, -21 for the compressor, -14, -21,
-27, -34 for the gate, from the harness music signal) minus a depth in dB that grows with a.

| a (code distance) | compressor depth under typical (dB) | ratio | gate depth under typical (dB) | gate closed gain (dB) |
| --- | --- | --- | --- | --- |
| 0 (127, 128) | -50 (threshold far above, idle) | 1 | 90 (threshold far below, idle) | 0 |
| 0.04 (5 codes) | -36 | 1.13 | 82 | -2 |
| 0.08 (10 codes) | -8 | 1.28 | 64 | -4.1 |
| 0.2 (25 codes) | 0 | 1.79 | 53 | -10.6 |
| 0.5 (code 191 / 64) | 8 | 3.07 | 26 | -26.3 |
| 1.0 (code 255 / 0) | 16 | 6 | 8 | -48 |

(The table is the piecewise-linear xy lists in the code: `cfx_gc_c_depth`, `cfx_gc_c_ratio`, `cfx_gc_g_depth`, `cfx_gc_g_range`.)
Per band weights: compressor depth x {1, 1, 0.9, 0.6}, slope `m` x {1, 1, 0.95, 0.75} (tighter lows, airier highs), gate range x {1,
1, 0.85, 0.6}. Thresholds and slopes at the extremes (printed by the test): compressor, code 255: T -24 / -28 / -33.9 / -30.6 dB, ratio
6 / 6 / 4.8 / 2.67 : 1, makeup 13.3 / 13.3 / 11.4 / 6.0 dB (low .. high band); gate, code 0: open threshold -22 / -29 / -35 / -42 dB, closed
gain -48 / -48 / -40.8 / -28.8 dB.

Makeup law (`cfx_gc_makeup`, evaluated every sample from the smoothed threshold and slope so it never runs ahead of the reduction):
`makeup = min(1.0 * m * max(0, lref - T), 14 dB)`. A signal at the band's typical level is net unity, anything louder is net reduced
at every instant of a control move, anything quieter is lifted by at most the makeup (14 dB cap, 13.3 dB reached).

Idle: up to about code 132 / 123 the compressor threshold is above full scale (exactly gain 1, tested on the music at codes 126, 129, 131),
and the gate thresholds are under -100 dB. The gate gain under the music at 126 / 124 was 0.9992 / 0.9976 at worst (the gate closes
on digital silence by 0.3 .. 0.8 dB: inaudible).

## Times (seconds at speed 1x; scaled by PARAM; per band low .. high)

| | band 0 | band 1 | band 2 | band 3 |
| --- | --- | --- | --- | --- |
| compressor attack (tau of the power envelope) | 25 ms | 6 ms | 2.5 ms | 1.2 ms |
| compressor release | 300 ms | 160 ms | 100 ms | 65 ms |
| gate opening (gain) | 1.5 ms | 0.8 ms | 0.4 ms | 0.25 ms |
| gate closing (gain) | 45 ms | 28 ms | 18 ms | 12 ms |
| gate hold | 30 ms | 20 ms | 12 ms | 8 ms |
| gate detector attack / release (not scaled) | 0.4 / 7 ms | 0.4 / 3.5 ms | 0.4 / 1.8 ms | 0.4 / 1.0 ms |

Coefficients from `cfx_sm_coef(time, rate)`: the same time at every sample rate (tested 44.1, 48, 96 kHz within 1 %). PARAM 0 / 255
measured: low-mid release 40 ms / 640 ms (design 40 / 640). Tested against a double-precision simulation of the design on the actual
band samples: gain trace within 0.0000 dB over a 4 s step test.

## Stereo

Linked (default): the detector sees `max(l^2, r^2)` of each band, one envelope and one gain per band for both channels, so the image
cannot wander (a source panned to R = 0.4 L keeps its ratio within 1e-5). Unlinked (`CFX_P_X0` < 0.5): independent states, the right channel is bit
identical with or without a loud left. Mono: channel 0 only, bit identical to the left channel of a stereo run with a silent right.

## Ceiling and level safety

The sum goes through a soft ceiling, identity up to the knee: next to the centre and on the gate side knee 1.0 and asymptote 1.5 (a
phase-shifting band sum raises the peaks of a kick-heavy mix by up to 2.4 dB with no gain change at all); with the compressor engaged
(distance 0 -> 0.3) it moves to knee 0.8 and asymptote 1.0, so the compressor side never outputs above full scale. Tested for every
colour code at PARAM 0, 128, 255 with quiet material followed by full-scale hits: highest peak 1.4858 (gate side), at most 1.0005 from
code 170 on. The ceiling acts on 0.0 .. 0.35 % of the samples of the music renders.

## Transient peak of the idle phase rotation (measured)

With every band gain at 1 the four-band sum is flat in magnitude but rotates phase, so a waveform with aligned harmonics can peak higher than the dry input (topology unchanged, the ceiling bounds it). Measured by `test_cfx_gate_comp` (`test_fixtures`, 48 kHz, two channels, linked, PARAM centre) as the ratio of the output peak to the dry peak (0.8 full-scale-ish stimuli, 3 s, first 250 ms excluded), identical at the idle codes 124, 126, 129, 131 to within 0.003 and 0.017 lower at code 135 (the compressor engaged but not reducing):

| stimulus | idle (126 .. 131) | code 135 | ceiling in the test |
| --- | --- | --- | --- |
| kick train (pitch-falling thump, click, impulse) | 0.958 | 0.958 | 0.99 |
| square, 60 Hz, 0.8 | 1.663 (+4.4 dB, output 1.33) | 1.644 | 1.70 |
| saw, 55 Hz, 0.8 | 1.397 (+2.9 dB) | 1.395 | 1.43 |
| harness music, 0.708 peak | 1.117 | 1.117 | 1.15 |
| single-sample impulses 0.8 | 0.676 (0.632 .. 0.676) | 0.676 | 0.70 |

Codes 127 and 128 are exactly 1.000 on every stimulus. The hand-over (engaged at code 170, then code 128): in the 250 ms after the return the peak is 1.517 x the dry peak for the 60 Hz square (1.325 for the 55 Hz saw) while the band sum and the dry signal cross-fade, and exactly the dry input afterwards. The kick train does not rise: the real rise comes from sustained, phase-aligned bass (square and saw), which the lax ceiling (knee 1.0) bounds at 1.33 here. Not changed: a quieter near-centre hand-over or an earlier ceiling would trade the kick snap for it, and no listening test has judged it yet.

## Test fixtures

The Gate Comp tests carry fixed numbers written from this file, not read from the production tables: the crossover through an instance (150 / 1000 / 5000 Hz read -6.02 dB in both neighbouring bands, at 44.1, 48 and 96 kHz), the hold times (30 / 20 / 12 / 8 ms at 1x, i.e. 5760 / 3840 / 2304 / 1536 samples at PARAM 255 and 360 / 240 / 144 / 96 at PARAM 0, 48 kHz), the makeup law (13.3 / 13.3 / 11.4 / 6.0 dB at code 255 from the documented thresholds and slopes, cap 14 dB, and a tone at -70 dB lifted by exactly that through the instance), the gate timing (first gain change 46.1 ms after the level drop with hold 20 ms, closing constant 28.1 ms, opening 1.31 ms) and the transient peaks above.

## Neutral, engaging, resetting

- Codes 127 and 128 are bit exact dry (any PARAM, any link) from the start of a run: the output is the guarded input.
- Off the centre the band sum fades in over 20 ms (the band sum is not phase-aligned with the dry signal, so it is a cross-fade of
  two correlated signals, not a switch). Returning to the centre: the gains go back to 1 (0.05 .. 0.07 s measured from code 255, 190,
  0 and 60), then a 50 ms cross-fade hands over to the dry signal, bit exact afterwards. The splitter and the envelopes keep running
  while the output is dry, so engaging never starts from a cold filter.
- The speed (PARAM) counts only while COLOR is off the centre, so a stale PARAM cannot change what the idle dynamics remember (this is
  also what makes a reset instance equal a fresh one when the parameters differ before the first move).
- Reset: every filter state, envelope, gate (open, gain 1, hold 0), band gain and the cross-fade go back to the initial state; the
  controls snap on the first sample after it.
- Memory: struct size printed by the test (a few KB, no delay lines).
