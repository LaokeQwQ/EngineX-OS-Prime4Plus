# BeatGridX AI Beatgrid Engine (`pkg/beatgrid`, `pkg/analyzer`, `tools/avdec`)

Status: **on by default** (`ai_beatgrid`, persisted as `ai_beatgrid=0` only when explicitly disabled) for EngineX imports, streaming tracks, Wi-Fi Drop, previews, and Audit/Repair. Direct USB/SD loads on the player remain untouched on Denon's official `OfflineAnalyzer`.

## Model & Runtime Architecture

The embedded default model is **`pkg/beatgrid/model.bgxw`** (`155,787` B, `-72.5%` vs legacy `v2s2.ebgw` `566,382` B): the exact byte-identical frozen BeatGridX Stage 3b Family D (`DiagSSM`) per-channel INT8 student [`models/D128_enginex_12k_ema.int8.bgxw`](https://github.com/Cd1s/BeatGridX/blob/main/models/D128_enginex_12k_ema.int8.bgxw) (`SHA-256 73af62ae9802c01318fe69e674ab1e048140bfe67827c179497698a7eb28542b`, `Cd1s/BeatGridX` commit `1ca856c`; `c1=16, c2=32, h=90, n_layers=6`, `bn_folded=true`), paired directly with **BeatGridX Solver v1.3**.

- **Zero-cgo ARMv7/ARM64 NEON assembly kernels (`pkg/beatgrid/internal/`, `pkg/analyzer/decode_arm.s`):**
  - Runtime NEON detection (`/proc/self/auxv` `HWCAP_NEON` on ARMv7; ASIMD on ARM64; scalar Go fallback on other CPUs) with `CGO_ENABLED=0`.
  - Accelerates 4×8 packed FP32 GEMM, 4-wide bidirectional `DiagSSM` recurrence, vectorized GELU/GLU/Bias activations, float32 mixed radix-2/radix-4 FFT with fused 8-pt stage 0+1, symmetric 2:1 integer decimation, 200 fps spectral-flux onset, and stereo 16-bit WAV downmix.
- **O(1)-RAM overlap-save streaming (`StreamRunner`, `StreamAnalyzer`, `analyzer.AnalyzeStream`):**
  - Streams `Audio -> Resample -> LogMel -> 64-frame micro-chunked Stem -> bounded overlap-save DiagSSM windows` (`CoreFrames=8192`, `HaloFrames=512`), simultaneously computing 3-band RGB Waveform, 1024-bin Overview, Loudness, BandPeaks, and streaming Key in a single pass with zero full-track PCM or spectrogram materialization.
  - Supports multi-hour DJ sets (lifting the legacy 12-minute `MaxDecodedSamples` / 15-minute `tooLongToAnalyse` walls up to a 6-hour safety ceiling).
- **All-format decoding (`tools/avdec/enginex-avdec.c`):**
  - Lightweight `~14 KB` dynamic helper modeled on `tools/aacenc/` (links only `libc.so.6` + `libdl.so.2`, glibc `<= 2.39`, zero static codec dependencies), dynamically loading stock Engine OS `libavformat.so.58` / `libavcodec.so.58` / `libavutil.so.56` / `libswresample.so.3` (installed to `/usr/local/lib/enginex/enginex-avdec` on Gen-1 and `bin/enginex-avdec` on Gen-2 armhf + AZ04 arm64).
  - Decodes WAV (native zero-fork NEON fast path), FLAC, MP3, M4A/MP4/AAC, ALAC, OGG, Opus, AIFF/AIFC, and WMA in `< 4 MB` helper RSS, falling back gracefully to pure-Go streaming decoders (FLAC/OGG/MP3) and optional `ffmpeg` CLI when absent.
- **AudioTimeline Engine 5.3/5.4 sample-origin offset alignment (`pkg/analyzer/timeline.go`):**
  - Probes container/codec headers against verified AudioTimeline measurements (E5, E7, E11b, E15, E22, E24E/F) and `pkg/offsetengine` rules: lossless zero-offset for WAV/FLAC/AIFF/ALAC/OGG/ADTS, exact `-frameSamples` correction for MP3 tag-behind-junk, and exact `-e` correction for MP4/M4A AAC with edit-list `media_time e > 0` (conservatively marking `Exact=false` for leading empty edits or `iTunSMPB`/`elst` seek-disagree files).
  - Applies exact Engine 5.3/5.4 alignment on import and unlocks `POST /v1/enginex/beatgrid/repair` for every format whose `TimelineInfo.Exact == true` (including MP3 and M4A/AAC, closing the `#246` audit-only limitation).
- **Drop-in override compatibility (`DefaultModel()`):**
  - Preserves `/data/enginex/beatgrid-model.ebgw` hot-swap with automatic `BGXW` / legacy `EBGW` magic detection and strict R2 QA bounds/overflow/NaN/scale validation.

## Benchmarks

- **Promotion Gate 1 — Unseen Clean Benchmarks (`Cd1s/BeatGridX` `10a00f1`, `3,875` tracks across 9 unseen datasets, `0` model/runtime/solver errors on all `3,874` decodable tracks):**
  - Pooled 5 unseen synthetic DJ stress suites (`s2_all_5_clean`, `n=616`): `F70 0.9212` vs `v2s2_refine` `0.7162` (`+0.2050`, `p=3.29e-37`) and `enginex_main` `0.6707`; `F10 0.8631` (`4.47 ms` median error) vs `0.5710`; `acc1 0.9107` vs `0.6351`.
  - GTZAN (`n=999`): `F70 0.8410`, `dF70 0.5692`, `acc1 0.7725` (vs `enginex_main` `0.7314 / 0.1712 / 0.6864`).
  - Ballroom (`n=685`): `F70 0.8761`, `dF70 0.5450`, `acc1 0.8190`, `4/4 FA 3/512`.
  - GiantSteps Tempo (`661` scored EDM tracks): `acc1 0.8926`, `acc2 0.9667` (beats 20M `beatthis_final0_peak` `0.8364 / 0.9273`, `+0.0561 acc1`, `p=2.32e-04`).
  - Harmonix (`n=911`, mel-only): `F70 0.9158`, `dF70 0.8039` (`0.8518` on 4/4), `acc1 0.8661`, `4/4 FA 2/804`.
- **Single-core Performance (an ARM build host, `GOMAXPROCS=1`):**
  - `BenchmarkForward5min` (`model.bgxw`): **`0.261 s/op` ARMv7** / **`0.397 s/op` ARM64** (`12.2 MB/op`, `16 allocs/op` — `4.7×` ARMv7 / `2.4×` ARM64 faster than un-NEON DiagSSM).
  - Stock Engine OS armhf chroot E2E (`enginex-avdec` + NEON `beatgrid-bench`, `GOMAXPROCS=1`, `GOGC=50`):
    - 5-min WAV (`bgx_v13_noonset` / `bgx_v13` / full EngineX import Wave+Overview+Key+BGX): **`0.66 s` (`19.6 MB`)** / **`1.07 s` (`22.2 MB`)** / **`1.90 s` (`22.3 MB`)**.
    - 5-min MP3 (full EngineX import via `enginex-avdec`): **`1.95 s` (`24.4 MB`)**.
    - 5-min M4A AAC `elst=1024` (`bgx_v13` / full EngineX import via `enginex-avdec`): **`1.12 s` (`20.2 MB`)** / **`2.02 s` (`22.8 MB`)**, exact `-23.22 ms` AudioTimeline alignment.
    - 60-min (1-hour) FLAC DJ set (`bgx_v13_noonset` / full EngineX import via `enginex-avdec`): **`8.29 s` (`50.3 MB`, `434×` real time)** / **`19.15 s` (`60.5 MB`, `188×` real time)**.
- **Real Denon SC5000 Hardware (`RK3288` Cortex-A17 @ 1.6 GHz, CPU 3, `GOMAXPROCS=1`, BeatGridX `1ca856c`):**
  - 5-min 128 BPM stereo WAV: **`4.12 s`** (`-no-onset`) / **`6.89 s`** (with 200 fps onset) at **`15.6 MB` peak RSS** (`6.5×` / `5.5×` faster than original pure-Go runtime).
  - 60-min stereo FLAC DJ set: **`66.8 s` (`54×` real time)** at **`32.6 MB` peak RSS**.

## Scope & Library Safety Contract

- **Direct USB/SD loads stay stock:** Loading an unanalyzed track directly from USB/SD on the player always uses Denon's official `OfflineAnalyzer`; BeatGridX never hijacks `OfflineAnalyzer`.
- **BeatGridX scope:** Runs in `stream-sync` under `pkg/resourceguard` (CPU 3, `SCHED_IDLE`, nice 19, idle I/O) only when EngineX imports tracks (downloads, streams, cloud imports, Wi-Fi Drop), computes streaming previews, or runs explicit Audit/Repair (`GET /v1/enginex/beatgrid/audit`, `POST /v1/enginex/beatgrid/repair`).
- **Library safety:** Repairs write only the adjusted grid (`grids[1]`), leaving the default grid byte-identical so Engine's grid reset restores the original; first repair leaves `m.db.bak.beatgrid`. Refuses locked grids, deck-edited grids, rekordbox/bridge rows, stale `beatData` SHA-256, malformed anchors, and any file whose `TimelineInfo.Exact == false`. While Engine has the library open, repairs queue safely into `enginex-pending.json`.

## Licences

- Beat This! (CPJKU, MIT): log-mel frontend specification, shift-tolerant BCE loss, and training distillation teacher. Training spectrograms: Zenodo 13922116 (CC BY 4.0); annotations: `CPJKU/beat_this_annotations` (MIT). Shipped weights contain no audio.
- `enginex-avdec` carries zero static codec code and dynamically loads the stock system `libav*` libraries already shipped on the player.
