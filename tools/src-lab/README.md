# src-lab: sample-rate conversion lab (#464)

A standalone, real-time-safe sample-rate converter with selectable methods, and
the tools that measure them. It answers the questions in #464 with numbers:
what each method does to the treble, to aliasing, to pre- and post-ringing, to
phase and to inter-sample peaks, and what it costs.

**Nothing in the firmware, the UI hook or Engine's audio routing uses this
yet.** It is isolated here so the methods can be compared and the code
reviewed before anyone decides where (and whether) it goes into the deck.

## What is here

| file | what it is |
| --- | --- |
| `src_lab_rt.h` | the audio-thread half: `srcl_process()`, `srcl_reset()`, NEON and portable inner loops |
| `src_lab.h`, `src_lab.c` | the worker-thread half: config, filter design (Kaiser sinc, minimum phase, Catmull-Rom), allocation |
| `test_src_lab.c` | correctness, chunk-boundary, real-time and block-budget tests |
| `src_cli.c` | offline converter (raw float32 stereo in, out) used by `measure.py` |
| `src_bench.c` | CPU / memory / init time of every method and rate pair, as CSV |
| `measure.py` | runs the real converter on seeded test signals and writes `report/` |
| `report/REPORT.md` | the generated measurements, tables and plots |
| `song_reader_report.c` | the numbers of `tools/ui-mod/song_reader.h` beside Engine's curve and this lab's 64-tap filter |

`tools/ui-mod/song_reader.h` is what came out of this lab and runs on the deck
(Track Sound, #464): the same Kaiser sinc for a **moving** ratio. It reads the
song at any place, at a speed that may change with every frame, both ways, so
it interpolates between 32 phases with a cubic (-119 dB from the exact filter
at worst) and brings its corner down with the speed. `srcl_*` below stays the
tool for fixed rates and is still not used by anything that ships.

## Methods

| method | config |
| --- | --- |
| Catmull-Rom cubic | `kind = SRCL_CUBIC` (4 points, no anti-alias filter) |
| windowed sinc, linear phase | `kind = SRCL_SINC`, `taps = 32 / 64 / 128` |
| windowed sinc, minimum phase | `kind = SRCL_SINC_MINPHASE`, same taps |

Every sinc filter also takes the controls #464 asks for: `cutoff` (corner as a
fraction of the lower Nyquist, default 0.97), `kaiser_beta` (default 9, about
90 dB stopband) and `gain_db` (a headroom pad applied inside the table, so it
costs nothing). Rates: 44.1, 48, 88.2 and 96 kHz in any direction, all 12
pairs (same-rate is a copy).

## Design

One engine serves every method: a polyphase FIR with **exact rational
phases**. For out/in = L/M in lowest terms (44.1k->48k is 160/147, 44.1k->96k
is 320/147) the table has L phases, so there is no interpolation between
phases, no phase-quantisation noise and no drift against the input clock. The
cubic is the N = 4 case of the same table, which keeps one tested code path.

* **Streaming, stereo, persistent state.** History is planar and stored twice
  (each frame written at `w` and `w + N`), so the newest N frames are always
  one contiguous window and the inner loop never wraps. Any chunking of a
  stream, including empty chunks and output buffers that fill up mid-stream,
  gives bit-identical output (tested).
* **Real-time rules (#237).** `srcl_process()` and `srcl_reset()` allocate
  nothing, lock nothing, do no I/O and make no system call; work is N
  multiply-adds per channel per output frame. The tests compile the header
  with those APIs poisoned and wrap the allocator at run time.
* **NEON** (`vmlaq_f32`, armv7 and aarch64) with a portable four-accumulator
  loop that compilers vectorise. Both are checked against each other.
* **Downsampling** widens the filter by in/out so the transition band keeps its
  width relative to the output rate (96k->44.1k sinc64 uses 140 taps).
* **Minimum phase** is designed from the linear-phase prototype by folding its
  real cepstrum (FFT up to 2^19 points). Same magnitude, no pre-ringing, about
  0.06 ms latency instead of N/2 frames.

## Findings (from `report/REPORT.md`)

These are measurements of this lab's implementations on synthetic signals.
`cubic` and `sinc32` are models of what #464 describes for Engine 5.3.0 and
5.4.0. They have **not** been compared against Engine's own converter, so none
of this claims parity with, or a measurement of, the stock firmware.

1. **Cubic interpolation loses treble and produces images.** At 44.1k->48k
   it is -2.1 dB at 16 kHz and -4.4 dB at 20 kHz, and residual RMS reaches -8.5 dB relative to input
   for a 20 kHz tone (a 17 kHz tone leaves an image at 20.9 kHz at -12 dB relative to input, see the
   spectrum plot). For 96k->48k it is plain decimation: a 30 kHz tone comes back at
   18 kHz at full level.
2. **A 32-tap sinc fixes most of that but leaves a leaky top octave.** Flat to
   16 kHz, -1.4 dB at 20 kHz, images of tones near 20 kHz at about -42 dB relative to input.
   64 taps take those to -94 dB relative to input and 20 kHz to -0.1 dB; 128 taps add little
   more with beta 9, because the window, not the length, then sets the floor.
3. **Linear-phase ringing grows with the taps** (to -60 dB: 0.25 ms each side
   for 32 taps, 0.5 ms for 64, 1 ms for 128). The minimum-phase versions have
   no pre-ringing at all (energy before the main lobe below -200 dB) but ring
   about twice as long afterwards and add up to 0.1 ms of group-delay spread
   at 18 kHz.
4. **Minimum phase needs more headroom, not less.** Peaks of a 0 dBFS naive
   square wave reach +2.1 dB through the linear-phase sincs (the ideal is
   +2.3 dB) but +3.7 to +3.9 dB through the minimum-phase ones; a clipped loud
   master reaches +0.9 dB and +1.8 to +2.0 dB. A fs/4 tone at 45 degrees reaches
   +3.0 dB through every sinc. A **-6 dB pad covers every case measured**; -3 dB
   falls just short of the +3.01 dB fs/4 case even for linear phase.
5. **ARM64 host cost.** The report separates per-block best-pass CPU estimates
   from the maximum and deadline misses over all three passes. The benchmark
   saw no deadline misses on the build host. These are not deck timings.
   Reset uses a permanent zero prefix per channel rather than clearing FIR history.

## How to run

```sh
make -C tools/src-lab test          # native, block budget enforced
python3 -m unittest discover -s tools/src-lab -p test_measure.py
make -C tools/src-lab asan          # ASan + UBSan
make -C tools/src-lab test-armhf    # NEON build under qemu-arm (needs gcc-arm-linux-gnueabihf, qemu-user)
make -C tools/src-lab test-arm64    # NEON build under qemu-aarch64
make -C tools/src-lab bench SECONDS=10
make -C tools/src-lab report        # needs python3 with numpy and matplotlib
```

Build output goes to `/tmp/src-lab-build` (`OUT=` to change). On the aarch64
build host, run the armhf test binary natively (drop `--no-timing`) and
regenerate the report there with `BENCH_HOST=...` so the CPU table shows ARM
numbers for both the NEON and the portable path.

## Limitations

* **No physical deck timings.** The report uses native ARM64. The ARMv7
  and ARM64 tests also compare NEON against the scalar path. Input-relative
  residuals include all non-carrier energy, not just aliases.
* **Not compared with Engine.** The 5.3.0 / 5.4.0 descriptions come from the
  #464 report, not from reading Engine's converter. Before calling any method
  "better than stock", record Engine's own impulse and sweep through the same
  signals (S/PDIF capture, as in #464) and add it to the report.
* **Keylock is out of scope.** #464's keylock ripple and IMD observations are
  about the time-stretch engine, not about a fixed-ratio converter.
* **Fixed ratio only.** Pitch / varispeed playback needs a continuously
  variable ratio (phase interpolation or a fractional-delay sinc). The exact
  rational tables here are for the fixed 44.1/48/88.2/96 conversions.
* **Impulse responses of a time-varying converter** depend on where the impulse
  falls between output samples; the plots use one position. The frequency
  response and alias figures come from steady tones and do not have that issue.
* **Minimum-phase design is heavy for a deck at run time** (FFT of up to 2^19
  points, 8 MiB of scratch). Design on a worker, or ship precomputed tables.

## Integration recommendations

1. **Find the stage first.** #464 is unsure whether the changed converter is the
   per-track input SRC or the final stage before the DACs and S/PDIF. Locate it
   in Engine (both bases) and confirm the rate and block size it runs at before
   wiring anything. The hook site rules in CONTRIBUTING.md apply.
2. **Default proposal, to be confirmed by ear and by a stock capture:** linear
   phase, 64 taps, beta 9, corner 0.95 to 0.97, with a -6 dB pad (-3 dB leaves
   a fs/4 tone at +0.01 dBFS; minimum phase needs the full -6 dB). Offer the cubic only as a "5.3.0 sound" option.
3. **Build tables off the audio thread** (or precompute and ship them: 12 pairs
   x 3 lengths x 2 phases is a few MiB) and hand the finished `struct srcl` to
   the audio thread with one atomic pointer swap, as `sc_pfx_instance_prepare`
   does.
4. **Switch methods click-free** by running the new converter alongside the old
   for one block, crossfading, then retiring the old one; the latencies differ
   (0.05 ms to 1.5 ms), so a switch without a crossfade is a phase jump.
5. **On a seek, call `srcl_reset()`** (bounded, RT-safe) or keep the history if
   the stream is continuous; the converter then ramps in over its latency.
6. **Budget it on the deck** with `src_bench` on the build host before choosing
   128 taps for 8 layers: the per-stream cost scales with taps and output rate.
