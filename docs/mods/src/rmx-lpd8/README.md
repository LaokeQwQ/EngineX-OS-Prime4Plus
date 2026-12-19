# EngineX RMX Studio — Akai LPD8 control surface

This safe subset ships the opt-in LPD8 MIDI daemon and its local Web/Qt control surface. It does not install an Engine audio hook, does not run DSP in the audio callback, and does not publish mutable PCM sample banks to Engine. Those parts were dropped pending an independent RT-safe design and deck evidence.

## Features
- **Safe control only**: the daemon reports MIDI, clock and UI state on localhost; Engine audio remains stock.
- **Automatic Hardware Rate Calibration**: reads internal console DAC rate (e.g. `44100 Hz` on Prime 4 `"Audio"`, `48000 Hz` on SC5000/SC6000) and smooths sampler level per-sample.
- **Akai LPD8 MK1 / MK2 Plug & Play**:
  - Supports **Program 1 (`CC 0..7`)** and **Programs 2–4 (`CC 1..8`)**, MK2 (`CC 70..77`), `PROG CHANGE` (`0xC0`), all 4 LPD8 pad note layouts, plus optional `7-Knob (K2..K8)` mode and full MIDI Learn.
  - **Top Pads (`PAD 5–8`)**: Select + trigger `Kick`, `Snare`, `Clap`, `Hi-Hat` (switching sample smoothly mid-roll).
  - **Bottom Pads (`PAD 1–4`)**: Single-tap latched Roll toggle (`1/2`, `1/4`, `1/8`, `1/16`) with speed switching on tap and second-tap off, tightly PLL-locked to the live playing Main deck BPM.
- **Control Surfaces**:
  1. **Web Studio Console**: `http://<PLAYER_IP>:17840/` — full single-screen responsive hardware console with interactive rotary SVG knobs, live beat LEDs, WAV uploader & native `<dialog>` Settings modal.
  2. **Built-in Touchscreen**: **EngineX Settings → Mods → rmx-lpd8** (`Panel.qml`) with Console + integrated `⚙ AJUSTES`.

## Provenance

The retained daemon and UI files are attributed in `tools/enginex-rmxd/PROVENANCE.md`. Mixxx-derived synthesis and Engine audio DSP are excluded from this safe subset.
