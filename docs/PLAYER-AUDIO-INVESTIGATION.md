# Playback investigations · December 15, 2026

These results describe development work, not release or physical-device validation.

## #461: SC5000 layer switching

The JP07 Engine 5.4.0 sandbox used four playing decks, software graphics, a
simulated audio clock, and the same UI hook in both arms. Two rounds alternated
stock and pack order at the r3 code base. All 144 switches changed layers.

| Four-deck layout | Stock CPU A/B (ms) | r3 CPU A/B (ms) | Updated pack A/B (ms) |
| --- | ---: | ---: | ---: |
| Grouped legacy | 42 / 43 | 17 / 17 | 17 / 18 |
| Grouped proxy | 46 / 44 | 16 / 17 | 16 / 18 |
| Two-deck proxy | 58 / 92 | 33 / 71 | 32 / 70 |

CPU is the median GUI thread time inside the switch, by destination. Both
original arms had a 93 ms median first frame and 93 ms baseline. The updated
pack replay had 36 switches, 94 ms first frame and 94 ms baseline. No measured
first-frame improvement. The popup parent binding loop seen twice per r3 pack
run was absent from the replay. This is not evidence of a native crash fix.

Reproduce with LSW_PRODUCT=JP07 LSW_MODES=4d and the layer-switch sandbox.
The standard run waits for initial analysis. The optional LSW_COLD=true run
requests a new Deck 3 URI before switching and checks Deck 1 playhead advance.
In a separate run with LSW_RUNS=2, both sandbox arms confirmed three new
tracks in the stock OfflineAnalyzer logs. The layer toggled 168–176 ms after
requesting load on stock and 173–260 ms on the updated pack. Analysis took
3.466–3.644 s stock and 3.474–3.614 s with the pack. The playhead advanced
in all six cases. Median first frame / baseline across the six switches per
arm was 82/83 ms stock and 85/84 ms patched. This is a small sample and
does not compare analyzer implementations. Playhead advance cannot rule
out short audio glitches. Verify with simultaneous line-out and display capture
on two linked SC5000s, local and remote sources, each analyzer, both directions.

### JP07 horizontal waveform optimization

Compared with f92aef7fe on the same ARM sandbox, the two-visible-deck
proxy layout now coalesces transient waveform counts and keeps the hidden
waveform loader sized. The row still collapses, and neither selection nor
visibility waits for a timer. Fixed deck columns alone did not help.

| Destination | Layer setter wall time | Setter CPU | Extra GUI CPU over next second |
| --- | ---: | ---: | ---: |
| A | 36.5 → 22 ms | 32 → 20 ms | 37 → 25 ms |
| B | 73.5 → 22 ms | 67.5 → 20 ms | 80.5 → 24 ms |

Medians, four baseline and three candidate observations per direction.
First swap was 84.2 → 84.5 ms for A and 85.3 → 82.8 ms for B, near the
software renderer's baseline. Swap timestamps do not identify which frame
first displays the new layer. No physical button-to-screen latency claim.
The sandbox checks deck and waveform identity after the transition settles.

### JP07 inactive waveform banks

A follow-up removed unnecessary vertical loaders while horizontal waveforms
are active on the JP07 four-deck path. This includes the hidden vertical
renderer inside each waveform. Selecting vertical restored decks 1 and 2,
then selecting horizontal restored their respective horizontal lanes.

| Layout | Previous A/B setter ms | Updated A/B setter ms | Updated max ms |
| --- | ---: | ---: | ---: |
| Grouped legacy | 19.5 / 18 | 12 / 12 | 14 |
| Grouped proxy | 18 / 18.5 | 11.5 / 12 | 12 |
| Two-deck proxy | 21 / 21 | 15.5 / 15 | 16 |

Same ARM host, two baseline and four updated samples per direction per
layout. In the two-deck case additional GUI CPU fell from 24.5/23.5 to
17.5/18.5 ms. First swaps remained near the renderer baseline (about 85 ms).
All 24 normal switches and six fresh-load switches selected the expected
control deck before returning. All three fresh analyses completed, with
the playing deck advancing. No claim about physical audio continuity.

A separate two-deck rapid run (40 toggles, median spacing 255 ms) returned
in 15 ms median, 16 ms p95 and maximum. Every active pair and waveform pair
matched. Use LSW_MODES=4d LSW_RAPID=true LSW_RUNS=12 for a repeat across
all three layouts. Only compare setter times for rapid runs: neighboring
switches overlap the standard probe's one-second GUI CPU windows.

### Back-to-back Layer and Play

Run the sandbox with `LSW_MODES=4d LSW_ARMS=pack LSW_PLAY=true LSW_RUNS=24`.
Each switch from 1 to 3 or back is followed by a control trial on the same deck
without switching. All four decks are loaded. The probe stops the destination,
waits for it to settle, changes Layer, reads ActiveDeck and sets that deck's
Play property in the same QML call. There is no frame wait between commands.
The delay before dispatch includes the synchronous UI work and target lookup.

The optional ALSA fixture records peak levels for both stereo pairs at entry
to each 450-frame write, before the simulated 48 kHz clock wait. The probe
checks the target was quiet and starts above −80 dBFS, the other pair stays
active, the playhead moves and the deck and waveform positions match.
Swapping output pairs, zeroing the destination and truncating the trace each
failed the measurement as expected.

| Pack | Switches | Layer to block median (1 / 3) | Overall median | p95 | Max |
| --- | ---: | ---: | ---: | ---: | ---: |
| f92aef7fe | 12 | 40.9 / 82.5 ms | 60.9 ms | 89.8 ms | 89.8 ms |
| 346b10d81 | 48 | 19.6 / 19.6 ms | 19.6 ms | 45.8 ms | 74.0 ms |

Both updated runs selected the correct deck every time. The median from
Play to signal was 4.3 ms after switching and 5.9 ms for 48 direct controls.
That difference is smaller than one simulated block. Three long switches
spent 39, 57 and 70 ms before Play; the cause is unconfirmed. The runs
used separate Engine starts on the same ARM host, not simultaneous playback.

This is software command to the first block containing signal, not sample
onset at the speaker. The QML clock has millisecond resolution and the
simulated block period is 9.375 ms. The probe bypasses physical input,
control-surface event dispatch, DAC buffering and analog output. To measure
button-to-sound, record both switch edges and both line outputs on a common
clock, including presses within the same input scan. Do not use the screen
refresh as a proxy for audio timing.

## #464: sample-rate conversion and Key Lock

The supplied 16-bit/44.1 kHz to 32-bit/96 kHz screen captures show inter-impulse
ripple changing over time on both older and 5.4 firmware. One older late trace
has contradictory Key Lock labels. The 5.4 ON swept IMD field is invalid.
Do not substitute the separate fixed-tone IMD+noise result for it.

The 5.4 Gen-1 and SC LIVE 4 binaries import swr_init, swr_convert and
swr_get_delay. The JP07 test fixture logged playback hardware negotiation at
44.1 and 96 kHz with a simulated 48 kHz clock. Neither fact establishes a
32-tap filter, the stage feeding S/PDIF, or a 6 dB pad. The master limiter
operates on samples before final conversion and does not measure true peak.

Use tools/az01-packer/measure_keylock.py SPACING_SECONDS CAPTURE.wav ... on
stereo PCM impulse trains at constant pitch. Capture equal gain and clock,
Key Lock off/on, then repeat after moving and returning the fader. Never
normalize the inputs. Compare equal early/middle/late groups, both channels.
The first 3 ms either side of an impulse are separate from the more distant
residual. The 4x interpolated peak is an estimate. Use separate level sweeps
and inter-sample overload stimuli to measure headroom; it cannot be inferred
from these screenshots. No resampler or clock change is justified yet.

## #465: pre-echo feasibility

A quarter beat at 120 BPM needs 125 ms of future sound: 6,000 frames at
48 kHz or 12,000 at 96 kHz (48,000 or 96,000 bytes of stereo float per deck).
The existing echo rings contain past samples. Reversing them produces a
reverse delay after the event. It cannot generate a swell before the event.

A true pre-echo would need an independent, time-aligned future source per
deck, before mixing. The source must follow the active pitch and Key Lock,
invalidate on cue, scratch, seek, loop, track change or reverse, and fall
back to dry audio on unavailable data. Delaying the whole master by 125 ms
would also delay cue and scratch response. Do not ship that workaround.
No compatible future-audio source was verified for all supported modes.

## Preview integration (#464 and #465)

The Web Console runs the same SRC and pre-echo code in a browser worker. A
local WAV is resampled first, then acts as the future-audio provider. Neither
the source nor the exported 24-bit WAV is sent to the player. An overload
blocks export rather than silently normalizing it. The peak readout is a
sample peak, not a true peak meter. The engine's master path is unchanged.

On the ARM host run `node tools/audio-preview/test_preview.cjs` and
`go test ./pkg/webui -run TestAudioPreview`. To rebuild the embedded
module use LLVM 19, lld and a WASI sysroot with `sh tools/audio-preview/build.sh`.
Instantiate one module per job; terminating a job releases the DSP state.

The JP07 5.4 sandbox observed 44.1 → 48 kHz during loading and playback.
It did not observe the final 48 → 96 kHz stage in the same resampler
interface. These results do not support replacing the player's output
converter. Live pre-echo still needs per-deck output-time lookahead.
