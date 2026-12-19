# Differential test: manifest and report format

`cfx_diff.py` compares our renders with reference captures the maintainer records later. The capture folder lives outside git
(path in `--corpus DIR` or `COLORFX_REF_DIR`); nothing in it is copied or modified. With no corpus the step prints `SKIP` and exits 0.

## Workflow

```
sh harness/build.sh                                   # cfx_render, cfx_compare, cfx_music, cfx_bench into harness/build-native
python3 -I harness/cfx_diff.py --make-stimuli DIR     # writes DIR/in/*.wav (the capture inputs), MANIFEST.template.json, STIMULI.md
# record every case through the original effect into DIR/ref/<id>.wav, rename the template to MANIFEST.json
python3 -I harness/cfx_diff.py --corpus DIR --out REPORT_DIR [--effect echo] [--case impulse]
```

Self-test without captures: `python3 -I harness/cfx_diff.py --make-synthetic DIR` builds a corpus from our own renders (the harness
test effect `_test`), perturbed on purpose; `harness/test_diff_pipeline.sh` runs it end to end.

## MANIFEST.json (format 1)

```json
{
  "format": 1,
  "corpus_id": "name of the capture set (appears in every report row)",
  "cases": [
    {
      "id": "echo.impulse-max.48000",
      "effect": "echo",
      "rate": 48000,
      "rates": [44100, 48000, 96000],
      "channels": 2,
      "blocks": [512],
      "input": "in/impulse-{rate}.wav",
      "reference": "ref/echo.impulse-max.{rate}.wav",
      "params": {"color": 1.0, "param": "127c", "hold": 0},
      "auto": "color:ramp:0@0,1@4,0@8",
      "resets": [2.5],
      "rate_switches": [{"at": 3.0, "rate": 44100}],
      "tail": 0.0,
      "input_end": 0.2,
      "xtalk_ch": 0,
      "mute_ch": null,
      "lag": null,
      "max_lag": 4096,
      "freqs": [100, 1000, 5000, 10000],
      "tolerances": {"null_db": -80, "peak_res": 0.001},
      "kind": "plain",
      "expect": {"result": "FAIL", "lag": 17}
    }
  ]
}
```

Required: `id`, `effect` (registry name, or `_test`), `rate` (or `rates`), `input`, `reference`. Everything else is optional.

- Paths are relative to the corpus folder (absolute paths are used as they are). `{rate}` is replaced by each sample rate: with `rates`,
  the case runs once per rate and needs one input and one reference per rate.
- `input`: a WAV file (PCM 8/16/24/32 or float, mono or stereo), or `{"gen": "noise:0.25", "duration": 5}` (any `cfx_render --gen` spec).
- `blocks`: host block sizes (1..65536), default `[512]`. Each is rendered; the outputs must be bit-identical (block invariance), and the
  comparison runs once per distinct output.
- `params`: normalised value 0..1 or an 8-bit code with a `c` suffix (`"127c"`). Names: color, param, hold, time, feedback, level, type,
  tone, x0..x7 (the `CFX_P_*` ids of cfx.h).
- `auto`: `NAME:VALUE@SEC,...; NAME:ramp:VALUE@SEC,...` (cfx_render `--auto`); the ramp form is linear with one event per millisecond.
- `resets`: seconds at which the effect is reset. `rate_switches`: re-prepare at another rate at that time (state cleared, same stream).
  Event times are converted with `rate` (the first one), see `cfx_render.c`.
- `tail`: seconds of silent input appended to the input. `input_end`: end of the input in seconds (default: last sample of the input file
  above 1e-6); it starts the tail window. `xtalk_ch`: the stimulus drove that channel only, measure leakage into the other.
- `lag` forces the alignment (samples, ours delayed by `lag`); otherwise it is estimated by cross-correlation within `max_lag`.
- `tolerances`: any of `latency` (0.5 samples), `first_sample` (1e-3), `gain_db` (0.1), `rms_res_db` (-80), `peak_res` (1e-3),
  `null_db` (-80), `tail_sec` (0.01), `tail_res` (1e-4), `phase_deg` (3), `xtalk_margin` (3), `xtalk_floor` (-80). Bit-exact check:
  `{"peak_res": 0, "null_db": -300}`.
- `expect` (self-tests only): the driver treats the case as ok when the expectation holds instead of when it PASSes. Keys: `result`,
  `lag`, `null_db`/`gain_db`/`tail_diff` as `[lo, hi]`, `reset_result`, `automation_result`, `ratechange_result`, `block_invariant`.

## Metrics (cfx_compare)

Alignment: ours is compared with the reference at the integer lag `k` found by FFT cross-correlation summed over channels; `k > 0`
means ours is delayed by `k` samples. `lag_total` adds the parabolic sub-sample estimate. Samples outside either file count as zero,
so a missing tail is a residual. The report rows carry: latency in samples (`lag_total`), first-sample response (`first_sample_diff`,
`first_active_*`), steady-state gain (`gain_db`, least squares), `rms_res_dbfs`, `peak_res`, `null_db` (residual energy over reference
energy, -300 when exact), tail (`last_above_ref/ours` = end of the last 1 ms window above -90 dBFS, `tail_dur_*` after the input end,
`tail_diff`, `tail_res` = maximum residual over the tail window), phase and magnitude of ours over the reference at `freqs`
(Hann-windowed DFT bin, worst channel), cross-talk (`leak_ref_db`, `leak_ours_db`, PASS when ours is within `xtalk_margin` dB of the
reference leakage or below `xtalk_floor`). Run `cfx_compare --help`-style usage is in the top comment of `cfx_compare.c`.

Reset and automation results: for cases with `resets` the comparison is repeated from the last reset on (`reset_result`); for cases with
`auto` from the first automation event on (`automation_result`); for `rate_switches` from the first switch on (`ratechange_result`).
A row PASSes only when the whole-file comparison, those window comparisons and block invariance all pass.

## Report

`--out DIR` gets `REPORT.md` and `report.json` (all rows) and, per effect, `<effect>.md` and `<effect>.json`. A row has: case, effect,
kind, rate, block, channels, parameter values, automation, resets, rate switches, corpus id, input name and short sha256, reference name,
output hash, the `metrics` object of cfx_compare, `result`, `reset_result`, `automation_result`, `ratechange_result`, `block_invariant`.
Exit code 0 when every case is ok, 1 when not, 2 on setup errors. `--keep` leaves the rendered WAVs in `DIR/renders`.
