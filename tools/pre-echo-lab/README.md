# Pre-echo and reverse reverb lab (#465)

**Lab only.** This folder is a standalone DSP engine with its own tests, an offline WAV tool and
audio demonstrations. It is not linked into `engine_ui_hook.c`, the firmware, any effect ID or any
UI pack, and it has not run on a deck. What an Engine integration still has to provide is listed
under [Integration requirements](#integration-requirements).

中文摘要：这是 #465 的独立实验室。真正的 pre-echo（从“未来音频”生成，不延迟主输出）、
reverse reverb、reverse delay 和普通 echo，共用一个双极旋钮：左边 pre-echo / reverse reverb，
中间完全干声（逐位相同），右边 echo / reverse delay。支持 1/16 到 4 拍、44.1/48/96 kHz 立体声，
干声零延迟，音频回调里不分配内存、不加锁、不做 I/O。尚未接入 Engine，也没有在实机上跑过。

## Files

| File | What it is |
| --- | --- |
| `pre_echo.h` | The engine: header-only C11, one `struct px` in static storage |
| `px_track.h` | A lab stand-in for the deck: a track, a playhead and a future-audio provider |
| `test_pre_echo.c` | Behaviour tests: dry bit-exactness, latency, impulse responses, continuity |
| `test_rt_pre_echo.c` | Real-time tests: poisoned allocation/lock/I/O calls, per-block timing |
| `pre_echo_demo.c` | Offline tool: synthesize a test track, render WAVs, render probes |
| `plot_lab.py` | The plots below (numpy, matplotlib) |
| `run-tests.sh` | Builds and runs every test (native, ASan + UBSan, optional armhf) |
| `run-demos.sh` | Renders `demos/` and `plots/` |

```sh
sh tools/pre-echo-lab/run-tests.sh /tmp/pre-echo-tests             # native + sanitizers + RT budget
CROSS=1 sh tools/pre-echo-lab/run-tests.sh /tmp/pre-echo-tests-arm # also armhf
sh tools/pre-echo-lab/run-demos.sh /tmp/pre-echo-demos             # demos/ and plots/
```

## The control

One bipolar knob, `-1 .. +1`, smoothed with a 15 ms time constant:

| Position | Sound | Built from |
| --- | --- | --- |
| left (`< -0.03`) | pre-echo **or** reverse reverb (`left` style) | future audio from the provider |
| centre (`|x| <= 0.03`) | the dry signal, bit for bit | nothing |
| right (`> 0.03`) | echo **or** reverse delay (`right` style) | past audio the engine has heard |

The division (`beats`) runs from 1/16 to 4 beats at the heard tempo (`bpm` = track BPM x pitch),
and `feedback` (0 .. 0.95) sets how loud each repeat is. 44.1, 48 and 96 kHz stereo are supported.

- **Pre-echo**: up to 8 copies of what is coming, each `D` frames earlier than the last
  (`D` = one division) at `feedback^k`, so the repeats grow towards the real note. Repeats below
  -40 dB or past the provider's horizon are dropped.
- **Reverse reverb**: an 8-line feedback delay network (Hadamard mixing, per-line decay, damping)
  run *backwards* over the future, in overlapping segments, so a reverb tail swells into each note
  and stops at it. The decay time (T60) is the division, 50 ms to 2 s.
- **Echo**: a delay line with feedback; a division change crossfades two read heads over 10 ms.
- **Reverse delay**: the last division of audio played backwards, two heads half a division
  apart with sin² windows, so there is no seam.

## Guarantees

- **Zero added latency.** `out[i] = in[i] + wet[i]` in the same block. The master is never held
  back to fake pre-echo; when there is no future audio, the left side fades out and the deck plays
  dry. Tested: an echo impulse is unchanged and a provider with no horizon gives exactly the dry
  signal.
- **Transparent centre.** With the knob in the dead zone the output equals the input bit for bit,
  also after the knob has been moved and brought back.
- **Real time.** `px_process()` allocates nothing, takes no lock, does no I/O, reads no clock and
  waits for nothing. Every loop is bounded by the block, a fixed count or the 10 ms fade. The
  reverse reverb's backward pass is spread over playback at a fixed amount of work per frame.
  `px_init()` clears the state off the audio thread. It returns 0 on success,
  -1 for unsupported rates (dry bypass). Invalid numeric controls keep their last finite values.
- **Safe transitions.** A seek, cue, loop in/out, track load, scratch, reverse play or a jump in
  the host's frame count changes the provider's *generation* (or the position). The engine renders
  the left side 10 ms ahead, so when the generation changes it fades out what it had already
  rendered from the old one and fades the new one in. Division, tempo and style changes do the
  same. A small tempo nudge (under 0.5 % of the spacing) does not restart anything.
- **Missing future.** If `fetch()` returns fewer frames than asked, the left side fades out over
  10 ms and comes back with a fade once the future is there again.
- **Bad numbers.** NaN, infinities and denormals are cleared from the feedback paths and the
  rendered wet signal.

## The future-audio provider

```c
struct px_provider {
    uint32_t (*generation)(void *ctx);
    uint32_t (*fetch)(void *ctx, uint32_t gen, int64_t frame, uint32_t frames, float *l, float *r);
    void *ctx;
    uint32_t horizon;
};
```

- Frames are in **output time**: frame `f` is what the dry path will play, already through the
  deck's pitch and keylock, before the channel fader and the FX. `px_process(px, pos, ...)` is
  told the output frame `pos` of `in[0]`.
- `generation()` names the mapping from output time to track content. It must change on every
  seek, cue, loop in/out, track load, scratch, reverse, slip return and rate change that moves
  content.
- `fetch()` copies up to `frames` frames from `frame` and returns how many it copied. It returns
  fewer (usually 0) when `gen` is stale or the frames are not rendered yet. Past the end of the
  track it returns zeros, which are real silence.
- Both are called on the audio thread (once per block, and a bounded number of times per block),
  so they must be wait-free: copy from memory the deck has already decoded and rendered.
- `horizon` is how far past the output frame `fetch()` serves in steady state. The engine never
  asks for more, so it cuts back what would need more:
  - pre-echo tap `k` reaches `k x D` ahead: at 1 beat, 124 BPM and feedback 0.55, all 8 taps need
    about 3.9 s;
  - reverse reverb needs about `2.5 x T60` plus 10 ms plus 1024 frames: 1.3 s for a 0.5 s
    decay, 5 s for the 2 s maximum. With a 1 s horizon, a 1-beat reverse reverb is cut back to
    a decay of about 0.39 s.

`px_track.h` implements this contract for the lab (seek, cue, loop, scratch with no future,
track replacement, reverse, horizon).

## Results

The behaviour suite passed on native ARM64 and ARMHF and under ARM64 ASan + UBSan.
The short reverse-reverb setting (1/16 beat, 120 BPM) now checks 1, 7, 128, 512,
1000, 1024 and 4096-frame calls against the same output, without starvation.
Tests also cover tempo changes on steady reverse delay, OFF transitions and
recovery after invalid controls.

- centre is bit-exact dry, also after touch and release;
- zero latency, and exact dry with a blind or zero-horizon provider;
- pre-echo impulse at 44.1, 48 and 96 kHz: 7 taps at exactly `0.5^k`;
- reverse reverb impulse at all three rates: T60 0.5 s, the last 1/8 s before the note is 17.0 dB
  louder than the 1/8 s before it, nothing after the note, tail under 1e-6, left and right
  decorrelated; on noise it sits 3.2 dB under the dry level;
- echo impulse; reverse delay checked sample by sample against its formula;
- every division from 1/16 to 4 beats, and clamping outside that range;
- the same output, bit for bit, for blocks of 1, 7, 128, 1000 and 4096 frames;
- 20 continuity stories, each with a fixed bar on the largest sample-to-sample step of the wet
  signal: seek/cue, scratch then release elsewhere, loop in and out, track load, division,
  tempo nudge (must not restart), tempo change, reverse play, host clock jump, the same for
  reverse reverb, echo division, echo to reverse delay, full sweeps left to right and back, and
  style switches. With the fades disabled, the seek, scratch, track load, division, tempo,
  reverse play, every reverse reverb case and the style switches fail this test;
- NaN containment; a 1 s horizon gives 1 pre-echo tap and a 0.3-0.4 s reverse reverb with no
  starvation.

**Real-time test** (`test_rt_pre_echo.c`): the headers compile with `malloc`, `free`, mutexes,
`sleep`, file I/O, `mmap`, `poll` and clock calls poisoned. Every block of six modes at three rates
and three block sizes is timed, with a seek in the middle. The 25% cost gate
uses the worst per-block minimum across three passes. The unfiltered maximum
and full deadline misses are reported separately. Native ARM64 and ARMHF
build-host runs both passed the cost gate with zero observed deadline misses.
The maximum over all block sizes was 687.9 µs and 912.4 µs respectively;
each block has its own deadline based on its size and rate.

The state is 8.4 MB at `PX_MAX_RATE 96000` (about half with `-DPX_MAX_RATE=48000`).

## Audio demonstrations

`demos/` holds 16-bit FLAC renders of a synthesized 124 BPM test track (sung vowel phrases, kick,
snare, hats, chord stabs; 48 kHz). All files are turned down by the same 3 dB so the wettest one
does not clip.

| File | Settings |
| --- | --- |
| `01-dry.flac` | the track, dry |
| `02-pre-echo-1beat.flac` | pre-echo, 1 beat, knob -0.85, feedback 0.55 |
| `03-reverse-reverb-1beat.flac` | reverse reverb, 1 beat, knob fully left |
| `05-echo-3-4beat.flac` | echo, 3/4 beat, knob 0.7, feedback 0.5 |
| `06-reverse-delay-1beat.flac` | reverse delay, 1 beat, knob 0.8, feedback 0.4 |
| `07-performance.flac` | a played sequence: knob moves, style switches, a hot cue, a scratch, a loop; events in `07-performance-events.csv` |

The scratch in `07` is simulated as "no future available" for the effect; the dry track itself is
not scratched.

## Plots

**A plucked note through each style** (wet only, the dry note in grey):

![responses](plots/responses.png)

**The first sung phrase**: the left side is heard before the phrase starts.

![vocal swell](plots/vocal-swell.png)

![vocal spectrogram](plots/vocal-spectrogram.png)

**The performance render**: the wet signal over the whole sequence, and the first 50 ms after a hot
cue (fade out of the old generation), a scratch and the platter release.

![performance](plots/performance.png)

## Limitations

- Not integrated or run on a physical deck. Build-host CPU figures do not predict deck performance.
- After a generation change the left side dips for about 20 ms (10 ms out, 10 ms in). After a seek,
  reverse reverb needs its first segment before it sounds again: about 0.1 s for a 0.5 s decay and
  0.33 s for 2 s.
- Scratching and reverse play have no future, so the left side fades out while they last.
- Pre-echo tap spacing is a whole number of frames, and a tempo change under 0.5 % keeps the old
  spacing until the next restart.
- How much pre-echo and reverse reverb the deck can give depends on its horizon (above).
- The reverse delay evaluates `sinf` per frame, which is most of its idle cost.
- The demo track is synthesized; real music on a deck still has to be heard.

## Integration requirements

Before this can become an effect on a deck, Engine work (not done here) has to:

1. **Expose future audio in output time**: rendered after pitch/keylock and before the fader and
   FX, for the deck the effect is on, at least a few seconds ahead (see the horizon figures).
2. **Bump the generation** on seek, cue, loop in/out, track load/replace, scratch, reverse, slip
   return and rate changes that move content, and give `px_process` the output frame of `in[0]`.
3. **Make `fetch()` and `generation()` wait-free** on the audio thread: copy from already rendered
   memory, no decoding, no locks, no page faults.
4. **Hand parameters over without locks** (for example one atomic word written by the UI thread)
   and call `px_init()` off the audio thread, with the `struct px` in static storage.
5. **Pass the deck's real-time tests**: add the processing path to `tools/ui-mod/test_rt_budget.c`
   and `tools/ui-mod/test_rt_callback.c` (native and armhf) on the build host, and measure on the
   slowest model.
6. **Choose where it lives**: which effect slot or new control, and its UI. No existing effect ID
   or UI pack is changed here.
