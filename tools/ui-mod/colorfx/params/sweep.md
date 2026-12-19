# Sweep

Source: `cfx_sweep.h` (with `cfx_lat.h`). Tests: `test_cfx_sweep.c`. Every tunable number is in the `static const` tables and `CFX_SW_*` defines at the top of the header. Nothing here is matched to a reference capture; every number below is a design choice (see the end of this file).

## Design

Two independent resonant filters per channel, a high-pass (the lower window edge) and a low-pass (the upper window edge), each with its own coefficients and state, run in series and form a travelling band-pass window. Bipolar COLOR: right of the neutral band the high-pass edge climbs while the low-pass edge closes in behind it, so the window narrows towards an airy top end; left of it the low-pass edge falls and the high-pass edge follows, narrowing the window towards a low rumble end. In the neutral band the window is fully open and the output is the dry input, bit for bit. PARAM sets the window width and, with it, the resonance.

Per channel: input copy `xf` (the dry path, kept for the crossfade so dry and filtered paths line up sample for sample) -> HP (one TPT state-variable stage, 12 dB/oct) -> LP (one TPT stage, 12 dB/oct) -> level compensation gain -> soft limiter (knee 1, ceiling 2) -> crossfade with `xf`. Both filters run all the time (warm), so moving the knob through the centre hands over without a click: an edge that is not working sits at its open position (HP at 20 Hz, LP at 20 kHz). The wet signal is crossfaded in over the first 0.06 of the knob (smoothstep, about 8 codes).

- Cutoff movement and coefficient updates. Each edge has its own one-pole smoother in the log-frequency domain (octaves above 20 Hz, 18 ms) evaluated on the `CFX_COEF_BLOCK` lattice (16 samples, keyed to `base.tick`). At each lattice tick the smoothers advance 16 samples, the coefficients of both filters, the compensation gain and the wet share are rebuilt, and the sample path interpolates linearly from the previous values. A fast knob move leaves no steps, and the result does not depend on the host block size. A control change made between two lattice ticks takes effect at the next one (at most 15 samples, 0.31 ms at 48 kHz). The cutoff is clamped at 0.45 x the sample rate, so the same code gives the same Hz from 22.05 to 96 kHz.
- Resonance. Q goes from the Butterworth 0.707 towards the PARAM table only on an edge that is working (an open edge stays flat), and the excess is scaled by a bass factor (0.45 at 20 Hz rising to 1 at 300 Hz) so the low end does not boom.
- Level compensation. A wide window leaves the level alone, a narrow or top-end window would be quiet. The wet gain is `P^-0.3`, where P is the share of a model dance-music spectrum (table `cfx_sw_spec_tab`: cumulative energy by octave edge, bass heavy) that lies between the two edges, floored at 0.03, capped at +7.6 dB, divided by `1 + 0.7 x` the resonance excess, and held back so that the estimated response peak (just inside each edge and the middle of the window) stays under +6.8 dB. Measured on the model spectrum the level stays between -9.3 and +0.2 dB (-4.7 .. +0.8 dB on pink noise), the largest step between neighbouring codes is 0.25 dB, and measured peak gains stay under +8.5 dB.
- Stability. The TPT form is stable for every cutoff, Q and rate (largest pole radius 0.99989 over a grid of 6 rates x 81 cutoffs x 25 Q values, 0.999885 for the interpolated midpoints); every input sample goes through the module-wide guard `cfx_in_guard` once (NaN becomes 0, infinities and anything beyond +-64 clamp to +-64, the rest passes bit for bit) and that value is the dry copy, the neutral output and the filter input, so hostile input cannot leave the neutral band and the wet path sees at most +-64 (the limiter bounds it at 2.0); recursive states go through `cfx_flush`; the wet output is soft limited (a full-scale input peaks at 1.96 at the worst setting).
- Mono and stereo. Mono processes channel 0 only; channels are fully independent (an impulse on one never reaches the other).

## Parameters

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| CFX_P_COLOR | bipolar window position: right of the band the window closes in towards the top end, left of it towards the rumble end | codes 0..255, neutral band 127..128 (dry) | 127 / 128 | 0.5 | edges 18 ms (octave domain), wet share 6 ms, on the 16-sample lattice |
| CFX_P_PARAM | window width and resonance: wide and flat at 0, narrow and resonant at 1 | 0..1 | none (not bipolar) | 0.5 | 20 ms; the edges and Q take their values at once while the wet share is 0 |

Other ids are ignored.

## Curves

Knob distance u = (code - 128) / 127 on the right, (127 - code) / 127 on the left. s = smoothstep(u / 0.8) is how far the second edge has closed in to the window width.

Leading edge (octaves above 20 Hz): right, HP at u 0 / 0.12 / 0.30 / 0.55 / 0.80 / 1.00 gives 20 Hz / 49 Hz / 184 Hz / 780 Hz / 2.9 kHz / 7.3 kHz (7.5 kHz at the end stop); left, LP at the same u gives 20 kHz / 10 kHz / 4 kHz / 680 Hz / 270 Hz / 150 Hz.

Second edge: right, LP = 20 kHz - s x (20 kHz - min(20 kHz, HP + W)) in octaves; left, HP = s x max(20 Hz, LP - W). W is the window width in octaves by PARAM 0 / 0.25 / 0.5 / 0.75 / 1: 5.0 / 3.4 / 2.2 / 1.4 / 0.9.

Q of the working edges by PARAM 0 / 0.25 / 0.5 / 0.75 / 1: 0.60 / 0.70 / 0.80 / 0.98 / 1.15.

Edges in Hz at PARAM 0.5 (HP / LP):

| code | 129 | 135 | 145 | 160 | 175 | 190 | 205 | 220 | 235 | 255 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| right | 21 / 19972 | 30 / 18697 | 55 / 14426 | 129 / 8751 | 276 / 5882 | 550 / 5077 | 1060 / 5999 | 1975 / 9255 | 3588 / 16486 | 7496 / 20000 |

| code | 126 | 120 | 105 | 90 | 75 | 60 | 45 | 30 | 15 | 0 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| left | 20 / 19143 | 21 / 14707 | 34 / 7227 | 59 / 3336 | 88 / 1617 | 96 / 787 | 88 / 473 | 65 / 299 | 45 / 207 | 32 / 149 |

At the end stops: right PARAM 0 gives 7.5 kHz / 20 kHz, PARAM 1 gives 7.5 kHz / 14 kHz; left PARAM 0 gives 20 Hz / 149 Hz, PARAM 1 gives 80 Hz / 149 Hz.

Measured response matches the analytic cascade of the two stages (with the compensation gain) within 0.01 dB at 41 log-spaced frequencies for ten code / PARAM pairs and at 22.05, 44.1 and 96 kHz.

## Test fixtures

The tests do not read the tables of the header: `test_cfx_sweep.c` carries its own copy of every number in this file (`fxs_*`, `FXS_*`) and checks the effect against it (analytic response, level compensation, double-precision oracle with the smoothing times 18 / 20 / 6 ms, the limiter 1 / 2). Fixed literals cover the limiter, the lattice timing (first wet sample 16 samples after a control change) and the wet-share smoothing (63 % after 6.00 ms), and the hostile input check at 127 / 128 and at both end stops. Tuning a number means editing the header and the fixture block of the test together.

## Chosen without a capture behind it

Everything above: the window concept (HP and LP in series, 12 dB/oct per edge), both leading-edge tables, the closing-in rule and `CLOSE_U`, the width and Q tables, the model spectrum and the compensation law (exponent 0.3, cap, resonance divisor, peak limit), the smoothing times (18, 20, 6 ms), the bass factor, the limiter, the neutral band 127..128 and the 16-sample control latency. The tuning round should look first at the loudness at the two ends (the top end is about 9 dB below the input on a bass-heavy mix by design, the rumble end about level), at the end-stop edge positions, and at whether 12 dB/oct per edge is steep enough.
