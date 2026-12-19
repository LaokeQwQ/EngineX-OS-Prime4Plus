# Space

Design (clean room, from the report's "all-pass and comb network with sample-rate-specific coefficient tables and a smoothed
8-bit space control"): SPACE send -> low cut -> per channel 8 parallel damped feedback combs (prime lengths 17.9 .. 69.7 ms for
the left set, a different set 1.1 .. 1.5 ms longer for the right) -> 4 series all-passes (5 .. 15 ms, the last two modulated
+-0.3 ms at 0.3 .. 0.5 Hz) -> sum with the ducked dry. Lengths come from a static per-rate table (`cfx_sp_tables`: 44.1, 48, 88.2,
96 kHz, distinct primes, left and right); other rates scale the nearest base table (44.1 kHz below 66.15 kHz, else 88.2 kHz)
to the nearest prime. All numbers are in static const blocks at the top of `cfx_space.h`.

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| `CFX_P_COLOR` (the SPACE control) | size of the space, distance from the centre | 8-bit code | 127 and 128 (neutral band, exactly dry) | 0.5 | send and dry 20 ms, size 100 ms |
| `CFX_P_PARAM` | tail brightness (damping) | 8-bit code, bipolar | 127 and 128 = nominal | 0.5 | 60 ms |

## Delay tables (the test oracle)
Comb and all-pass lengths in samples, left then right (`test_cfx_space.c` carries its own copy; all four tables describe the same network in
seconds within the rounding to a prime):

| rate | left combs | right combs | all-passes left | all-passes right |
| --- | --- | --- | --- | --- |
| 44100 | 797 1031 1277 1511 1867 2267 2671 3079 | 839 1091 1319 1571 1931 2333 2729 3163 | 223 347 499 659 | 251 367 479 683 |
| 48000 | 859 1123 1381 1637 2039 2459 2909 3347 | 919 1187 1439 1709 2099 2521 2963 3433 | 241 373 547 719 | 269 397 521 743 |
| 88200 | 1579 2063 2531 3011 3733 4507 5347 6151 | 1693 2179 2647 3163 3847 4637 5441 6287 | 449 683 1009 1319 | 487 727 953 1361 |
| 96000 | 1721 2237 2767 3299 4073 4909 5813 6691 | 1831 2371 2879 3433 4201 5051 5923 6841 | 487 739 1087 1429 | 541 787 1039 1481 |

All-pass gains 0.70, 0.66, 0.60, 0.55 (`w[n] = x[n] + g w[n-D]`, `y[n] = w[n-D] - g w[n]`); modulation of all-passes 3 and 4: +-0.3 ms.
The impulse test isolates one comb at a time in a running processor (input weight 1, others 0, no feedback, no input low cut, no modulation) and compares
the response with a double-precision model of the four all-passes: first sound exactly one comb length after the impulse, whole response equal.

## SPACE
`a = |cfx_bipolar8(code, 127, 128)|` (0 .. 1) is the size position x. Everything below follows x:
- RT60: log2 table (0, 0.45 s), (0.5, 3 s), (1, 14 s). Per comb `g = 10^(-3 L / RT60)`, so the decay is in seconds at every rate.
- Damping: RT60 at 6 kHz is `lerp(0.60, 0.22, x) x RT60` (darker as it grows), times 2^(1.5 PARAM) and 2^(0.6 side).
- Which combs are heard: comb i input weight `0.12 + max(0, 1 - 2.2 |x - i/7|)`, normalised to unit sum of squares and by
  `sqrt(1 - g^2)`. Small x: the three short combs (18 .. 29 ms); large x: the three long ones (51 .. 70 ms). The weights are
  smoothed gains on the comb INPUTS; no delay length ever changes with the control (no zipper), and silent combs keep their
  tails.
- Wet send pwl(a): (0,0), (0.1,0.12), (0.5,0.75), (1,1.3). Dry pwl(a): (0,1), (0.1,0.98), (0.5,0.72), (1,0.45).
- Wet low cut rises from 60 Hz to 220 Hz with x (keeps the bass from washing out).
- Side: below the centre the tail is darker (2^-0.6 on the 6 kHz ratio), above it airier (2^+0.6).
Measured low-band RT60 (design in brackets): code 130 0.47 s (0.48), 150 0.86 (0.87), 175 1.84 (1.83), 200 3.65 (3.69), 255 about 14 s.

## PARAM
Bipolar from 127/128: moves the 6 kHz decay ratio by 2^(+-1.5). Measured at colour 190: low band 2.81 / 2.82 s, high band 0.72 s
(PARAM 20) against 2.25 s (PARAM 235).

## Hostile input
Every input sample goes through `cfx_in_guard()` once at the top of the loop (|x| <= 64 bit for bit, NaN to 0, larger values clamp to +-64) and the guarded
value feeds the idle copy, the neutral dry gain, the engaged dry term and the wet send (own +-16 clamp). Ordinary audio renders are bit identical to before.

## Tail management and stability
As Reverb: only the wet input fades (20 ms) when the control returns to the centre, size / side / damping are frozen while the
control is neutral, the tail rings out, then below -120 dB for 0.2 s the state is cleared and process() is a bit exact copy.

- The quiet-entry clear never touches a big buffer inside `process()` (QA finding 1: it used to memset 324,348 bytes in one call; the rule is at most
  64 KB per call). It resets only the small states (write positions, filter states, LFO phases: about 120 bytes) and sets a fill counter to 0.
  The counter counts the samples written since that logical clear; a read of a position older than the counter returns 0 (`cfx_rs_tap`,
  `cfx_rs_tap_herm` (every Hermite neighbour is checked on its own), `cfx_rs_allpass` in `cfx_revspace.h`; Space's comb read checks
  `fill >= length`), which is what a cleared buffer holds there, so a wake-up is bit identical to the old wipe-then-run and to a freshly
  prepared effect. Once the counter passes the longest delay the plain read is used. `prepare()` and `reset()` still wipe the buffers (control
  thread). Tested in `test_cfx_work.c` (bytes per call, all twelve effects) and `rs_test_wake` (lock step against a really wiped reference and
  a never-idle reference, exact zeros on silent input after the wake, impulse response equal to a fresh effect).
- `process()` with `frames == 0` returns before anything is touched (the first-block snap is not consumed, the pointers may be NULL).
- PARAM is read only from the canonical stored value `param[CFX_P_PARAM]` (`cfx_base_set` canonicalises it to the 8-bit code); there is no copy of the raw value and no TIME alias.

Stereo input feeds each side's combs with 70 % own and 30 % opposite channel. Memory: struct 324352 bytes.
