# Reverb

Design (clean room, from the report's "stereo reverb core with color, parameter, room or decay controls, internal feedback
and tail management"): COLOR send -> low cut -> 12 ms pre-delay -> 4 all-pass diffusers per channel -> 8-line feedback delay
network (orthogonal Walsh-Hadamard matrix, prime line lengths 29.7 .. 68.3 ms from seconds, Hermite taps modulated +-0.25 ms
by 8 deterministic slow LFOs, one-pole damping per line) -> orthogonal sign patterns read the lines as L and R -> tone
filter -> sum with the ducked dry. All numbers are in the static const block at the top of `cfx_reverb.h`.

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` | reverb amount, away from the centre in either direction | 8-bit code 0..255 | 127 and 128 (neutral band, exactly dry) | 0.5 | send and dry gains 20 ms, tone 60 ms |
| `CFX_P_PARAM` | decay (room size) | 8-bit code | 127.5 (RT60 2.0 s) | 0.5 | 120 ms |

Other ids are ignored.

## COLOR
`b = cfx_bipolar8(code, 127, 128)`, `a = |b|`. Wet send = pwl(a): (0, 0), (0.125, 0.10), (0.5, 0.72), (1, 1.55). Dry gain = pwl(a):
(0, 1), (0.125, 0.98), (0.5, 0.80), (1, 0.55). Below the centre (b < 0) the wet is warmer: low-pass 18 kHz -> 2.5 kHz as a goes
0 -> 1, wet level trim x0.70 at full left. Above the centre it is brighter and leaner: wet low cut 100 Hz -> 600 Hz, trim x1.45 at
full right. The wet always has a 100 Hz low cut or higher (bass does not wash out). Measured (white noise 0.3, PARAM centre, wet
level re input): code 130 -44 dB, 140 -29, 160 -15, 190 -8, 220 -4, 255 -0.2; code 110 -26, 80 -13, 40 -8, 0 -5.

## PARAM
8-bit code -> log2(RT60): (0, 0.35 s), (0.5, 2.0 s), (1, 9.0 s), piecewise linear in log2 seconds. Each line gets
`g = 10^(-3 L / RT60)` (DC) and a damping one-pole whose gain at 6 kHz is the DC gain times what gives RT60(6 kHz) = 0.45 x RT60
(`cfx_rs_loop_design`: defined in Hz, so the same at every rate). Line lengths and the pre-delay never change with PARAM (no
zipper); only gains and damping poles move, every 16 samples, from the smoothed PARAM.
Input normalisation `sqrt(1 - g_ref^2)` (g_ref for a 49 ms line) keeps the wet level roughly independent of RT60.

## Tail management
- COLOR to the neutral band only fades the wet INPUT (20 ms). The network keeps ringing with the decay and tone it had (they
  are frozen while the control is neutral) and decays naturally. Measured: after a noise burst, the output with a return to the
  centre is bit identical to the held run for the whole tail.
- When the send is exactly zero and the lines have been below -120 dB (1e-6) for 0.2 s the state is cleared (step < 2e-5, test
  tolerance; in practice ~1e-6) and process() copies the input: bit exact dry again. Measured 4.3 s after a return at RT60 2 s.
- The quiet-entry clear never touches a big buffer inside `process()` (QA finding 1: it used to memset 344,376 bytes in one call; the rule is at most
  64 KB per call). It resets only the small states (write positions, filter states, LFO phases: about 120 bytes) and sets a fill counter to 0.
  The counter counts the samples written since that logical clear; a read of a position older than the counter returns 0 (`cfx_rs_tap`,
  `cfx_rs_tap_herm` (every Hermite neighbour is checked on its own), `cfx_rs_allpass` in `cfx_revspace.h`; Space's comb read checks
  `fill >= length`), which is what a cleared buffer holds there, so a wake-up is bit identical to the old wipe-then-run and to a freshly
  prepared effect. Once the counter passes the longest delay the plain read is used. `prepare()` and `reset()` still wipe the buffers (control
  thread). Tested in `test_cfx_work.c` (bytes per call, all twelve effects) and `rs_test_wake` (lock step against a really wiped reference and
  a never-idle reference, exact zeros on silent input after the wake, impulse response equal to a fresh effect).
- `process()` with `frames == 0` returns before anything is touched (the first-block snap is not consumed, the pointers may be NULL).
- PARAM is read only from the canonical stored value `param[CFX_P_PARAM]` (`cfx_base_set` canonicalises it to the 8-bit code); there is no copy of the raw value and no TIME alias.
- While idle (nothing rings) decay and tone follow their targets at once, so the state on leaving idle depends only on the
  control values, not on how they were approached (this is what makes reset equal to a fresh instance).
- Stability: loop gain per line <= 0.9995 and < 1 for every PARAM, orthogonal feedback matrix, every state through `cfx_flush`,
  wet input sanitised (NaN / inf to 0, clamp +-16). No freeze mode.

## Design numbers (the test oracle)
`test_cfx_reverb.c` carries its own copy of these numbers; the production table and the test must both change when the design does.
- Line lengths (seconds): 0.0297, 0.0371, 0.0411, 0.0437, 0.0509, 0.0563, 0.0617, 0.0683; the sample length is the prime at or above `round(seconds x rate)`.
- Line modulation: +-0.25 ms, parabolic LFOs at 0.19, 0.27, 0.34, 0.41, 0.52, 0.61, 0.73, 0.89 Hz (turn-fraction start phases i/8). The network is
  linear but not time invariant: the response to an impulse that arrives 1.37 s later is a clearly different sequence (relative rms difference
  about 1.4 measured; 0 without modulation), which the test asserts.
- Diffusers (seconds, left / right): 0.0047, 0.0036, 0.0127, 0.0093 / 0.0051, 0.0039, 0.0121, 0.0097 (primes, gains 0.60, 0.60, 0.50, 0.50); pre-delay 12 ms.
- Output sign patterns (left, right): + + + - + - - - and + - + + - - + -, orthogonal.
- RT60 of PARAM code u/255: 0.35 s (u = 0), 2 s (0.5), 9 s (1), geometric between the corners.

## Hostile input
Every input sample goes through `cfx_in_guard()` once, where the process loop reads it (|x| <= 64 passes bit for bit, NaN becomes 0, infinities and larger
values clamp to +-64). The guarded value is used for the idle copy, the neutral dry gain, the engaged dry term and the wet send (which keeps its own
+-16 clamp). Ordinary audio is bit identical to before the guard. Tested in `rs_test_hostile` (bit exact guarded input at the centre, finite and bounded
elsewhere, mono and stereo, dying tail into the idle path) and in the conformance hostile check.

## Rates
Lengths and times derive from seconds; prime length nearest above `round(seconds * rate)`. Same RT60 at 44.1/48/88.2/96 kHz
within 1.5 % (low band) in the tests. Memory: struct 344592 bytes (8 lines x 8192, pre-delay, diffusers).
