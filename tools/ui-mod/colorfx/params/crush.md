# Crush

Source: `cfx_crush.h` (uses the TPT helpers of `cfx_filter.h`). Tests: `test_cfx_crush.c`. Tunables are the `cfx_crs_*` tables and `CFX_CRS_*` defines at the top of the header.

## Design

Per channel: input guard (`cfx_in_guard()` once per sample: NaN becomes 0, infinities and beyond +-64 clamp to +-64, ordinary audio bit for bit; that value is the dry and neutral output, the wet send is clamped to +-16 further) -> 4th-order Butterworth low-pass (the "anti-alias" input filter) -> sample-and-hold on an integer phase accumulator -> integer quantizer -> crossfade with the dry input.

Quantizer: the sample is clamped to +-1 and scaled to a 16-bit integer (int32, +-32768); a whole number of bits `b` is applied as `u = ((i + 32768 + 2^(15-b)) >> (16-b)) << (16-b)` (round to the nearest level, ties up, mid-tread: 0 and full scale are levels) and scaled back by a power of two, so the result is exact. A non-integer bit depth (the amount is smoothed) crossfades the two neighbouring exact depths, so the amount moves without steps. No libm, no float rounding mode dependence: identical on armhf and arm64 (fingerprint test). Dither: none, by choice (the grit is the effect; dither would add a noise floor under quiet passages and a second thing to tune).

Sides of COLOR (neutral band codes 127..128, the output is the dry input bit for bit):
- Left: bit crusher. Bit depth 16 -> 2, input low-pass 20 kHz -> 5 kHz (dark and gritty).
- Right: digital crusher. Bit depth 16 -> 5 plus sample-and-hold decimation up to 12x (fractional ratios allowed, held samples renewed on a Q16 phase accumulator), the input low-pass follows the reduced rate (cutoff at most half the reduced rate, times the tone factor).

PARAM (tone / bite): scales the input low-pass cutoff by 2^((PARAM - 0.5) x 3.5) (factor 0.30 .. 3.4), in proportion to how far the effect is engaged. Low = dark and smooth (the filter sits below the folding frequency, little aliasing), 0.5 = the table value (right side: the cutoff at the reduced Nyquist), high = bright and aliasing. At the neutral centre PARAM has no effect on the signal path, so engaging does not depend on its history.

Engage and dry/wet: the signed amount is smoothed (20 ms); the wet share is smoothstep(a / 0.08) of the smoothed amount a, so the first codes beside the band blend a nearly clean wet signal in, quantization noise appears gradually and there is no level jump or click. A jump across the centre passes through zero amount on the way (the smoother), i.e. through dry. A smoothed amount within 5e-5 of a neutral target lands exactly on dry.

## Parameters

| id | meaning | range | centre code | default | smoothing |
| --- | --- | --- | --- | --- | --- |
| CFX_P_COLOR | bipolar amount and side | codes 0..255, neutral band 127..128 | 127 / 128 | 0.5 | 20 ms (signed amount) |
| CFX_P_PARAM | tone / bite (input filter) | 0..1 | none | 0.5 | 25 ms; takes its value at once while neutral |

## Curves (a = knob distance from the band edge, 0..1)

| a | 0 | 0.15 | 0.2 | 0.35 | 0.5 | 0.6 | 0.8 | 1 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| left bits | 16 | 12.5 | | 9 | | 6 | 4 | 2 |
| right bits | 16 | | 14 | | 10 | | 7 | 5 |
| right hold ratio | 1 | | 1 | | 2.5 | | 6 | 12 |
| left input LP (Hz) | 20000 | | | | | 9000 (a 0.6), 14000 (a 0.3) | | 5000 |
| right input LP (Hz) | 20000 | | | | 18000 | | | 14000 |

(Nodes are linearly interpolated: the exact node lists are in the header.) Measured effective bits from the SNR of a slow sine against design: within 0.4 bit at 8 bits and below (left code 70: 8.27 vs 7.81, code 50: 6.13 vs 5.94, code 0: 2.07 vs 2.00; right code 255: 4.88 vs 5.00). Measured hold runs on noise match the design ratio (right code 190: 2.44, 220: 5.14, 255: 12.8).

## Chosen without a capture behind it

All table nodes, the side assignment (bit crusher left, digital crusher right), the 20 / 25 ms smoothing times, the 0.08 wet-share ramp, the tone range of 3.5 octaves, the 2-code neutral band, and the absence of dither.
