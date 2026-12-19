# Filter

Source: `cfx_filter.h`. Tests: `test_cfx_filter.c`. Every tunable number is in the `static const` block and the `CFX_FLT_*` defines at the top of the header.

## Design

Bipolar COLOR. Left of the neutral band a resonant low-pass whose cutoff falls from 20 kHz (open) to 60 Hz; right of it a resonant high-pass whose cutoff rises from 20 Hz (open) to 6 kHz. Both paths always run (warm): LP (two stages) then HP (two stages) per channel, the path that is not in use sits at its open position. The wet signal is crossfaded with the dry input; the crossfade is fully in at knob distance 0.06 and exactly 0 inside the neutral band, where the output is the dry input bit for bit (no arithmetic on it).

Slope: 24 dB/oct (two cascaded TPT state-variable stages per path, Q1 and Q2 of a 4th-order Butterworth when resonance is 0). Reason: a Color FX sweep must clear the band it is sweeping past, not tilt it; at 12 dB/oct the closed end leaves the bass and mids audible and the effect sounds like a tone control. 24 dB/oct with the resonance on the second stage gives the usual mixer-filter peak without the instability of a 4-pole feedback ladder, and the TPT form stays stable under per-sample coefficient changes.

Cutoff law: the knob distance u from the band edge goes through a piecewise table to octaves above 20 Hz (o = log2(f / 20)). The table is nearly linear in octaves per unit of knob (7 to 8.5 oct per unit on the low-pass, 6 to 10.6 on the high-pass), which is a log sweep. The target o is smoothed per sample with a one-pole smoother (18 ms) in the octave domain; the filter coefficients follow the smoothed o sample by sample (rebuilt only while it still moves), so a fast knob move glides on a log-frequency path with no steps. The cutoff is clamped at 0.45 x sample rate, so the same code gives the same Hz at 22.05 to 96 kHz.

Resonance (PARAM, 0..1, default 0.5): the Q of the second stage from the table below (Q 1.307 is the flat Butterworth stage). Safeguards:
- The first stage widens a little with resonance (Q1 0.541 to 0.891), but only for the working path (`act_lp`, `act_hp`), so the open path stays Butterworth and the neutral history does not depend on PARAM.
- The resonance excess is scaled by `act` (0 for the open path), and by a bass factor that falls from 1 at 300 Hz to 0.45 at the lowest cutoffs, so the boom at 60 Hz stays under control.
- Wet gain compensation 1 / (1 + 0.06 x excess).
- Soft limiter (identity up to the knee, tanh towards the ceiling) on the integrator states of the second stage (knee 2, ceiling 4) and on the wet output (knee 1, ceiling 2): a full-scale input at full resonance cannot run away, the output peak stays under 2.
- Every input sample goes through `cfx_in_guard()` exactly once, where the process loop reads it (NaN becomes 0, infinities and anything beyond +-64 clamp to +-64, ordinary audio passes bit for bit). That guarded value is the dry path, the neutral band output (the dry input, bit for bit for |x| <= 64) and the source of the wet send; the wet send is further clamped to +-16 before it enters the recursive part, and the states are flushed against denormals. Output bound for any input: 64 at neutral, 16 engaged (the crossfade is convex and the wet limiter ceiling is 2).

## Parameters

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| CFX_P_COLOR | bipolar filter position: below the band low-pass, above it high-pass | codes 0..255, neutral band 127..128 (dry) | 127 / 128 | 0.5 | cutoff: 18 ms one-pole in octaves; wet share: 6 ms |
| CFX_P_PARAM | resonance | 0..1 | none (not bipolar) | 0.5 | 20 ms; takes its value at once while the effect is neutral |

Other ids are ignored.

## Curves

Low-pass (u = (127 - code) / 127): u 0 / 0.06 / 0.25 / 0.45 / 0.65 / 0.85 / 1.00 give 20 kHz / 14 kHz / 5 kHz / 1.8 kHz / 650 Hz / 200 Hz / 60 Hz. Code 120 about 14 kHz, 95 about 5 kHz, 60 about 1.2 kHz, 20 about 210 Hz, 0 is 60 Hz.

High-pass (u = (code - 128) / 127): u 0 / 0.15 / 0.35 / 0.55 / 0.75 / 1.00 give 20 Hz / 60 Hz / 200 Hz / 700 Hz / 2 kHz / 6 kHz. Code 150 about 70 Hz, 190 about 475 Hz, 240 about 3.6 kHz.

Resonance Q of the second stage by PARAM 0 / 0.25 / 0.5 / 0.75 / 1: 1.307 / 1.6 / 2.2 / 4.0 / 9.0. Measured peak gain with small signals, code 60 or 190: -0.1 / +1.6 / +4.4 / +9.1 / +14.8 dB.

Wet share (crossfade to the dry input): smoothstep(u / 0.06).

## Chosen without a capture behind it

All of the numbers above: the two cutoff tables, the Q table, Q1 rise, bass factor and floor, compensation, limiter knees and ceilings, the three smoothing times, the neutral band width (2 codes) and the wet-share ramp (0.06). Tuning to a capture edits the tables only.
