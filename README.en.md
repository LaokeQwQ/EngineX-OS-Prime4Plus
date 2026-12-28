# EngineX OS 5.4.0.5 — Denon DJ PRIME 4+ Edition

[简体中文](./PRIME4PLUS.zh-CN.md) · **English** · [Latest release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest) · [All releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)

**For Denon DJ PRIME 4+ only** (`JC11S` / `inmusic,jc11s`, 32-bit ARM `armhf`). Do not install this edition on a PRIME 4, PRIME 4 G2 or any other model.

This is the community-maintained `LaokeQwQ/EngineX-OS-Prime4Plus` fork. It uses the official **Engine OS 5.4.0** image as its base and incorporates the **EngineX OS 5.4.0.5** line from `Cd1s/EngineX-OS`. The repository includes shared upstream code and multi-model documentation. This page covers the PRIME 4+ release, not every model mentioned upstream.

> [!WARNING]
> **Back up before installing or updating.** A first install can erase **all music, library data and settings on internal storage**. Save a copy on another device and check that you can read it. Do not assume the installer will create a backup.

## Getting the right release

- Use the signed assets from **this fork's releases**. Compare the full release tag, including any `-rN` suffix. Different revisions may display the same version on the deck.
- For a first install, the device must already run official Engine OS **5.4.0 or newer**. Check the requirements for the selected release and confirm that the installer identifies the unit as PRIME 4+.
- Use the installer and `PRIME4PLUS` files from the same release. Check the signed checksum list (`SHA256SUMS.txt` and `SHA256SUMS.txt.sig`). Stop if verification fails or the model does not match.
- Follow the selected release's instructions for installation or updates. For recovery, consult the **PRIME 4+ manual** for your unit. Restoring firmware is not a substitute for restoring your library from a backup.

## Changes in this edition

### Effects and eight-pad controls

- **Color FX:** In Control Center, choose **Per Sweep FX** to assign a style to each physical button in order: **Filter → Echo → Wash → Noise**. The four-button panel and the style picker use the same assignments. Existing `cfx_slots` settings are read for compatibility; explicit per-button settings take precedence.
- **Pads:** The eight-pad layout no longer uses four-pad paging or the delay that could swallow a rapid HOT CUE press when switching between Cues and Stems. Switching deck layers also preserves the Beat Jump pad mode.
- **Key Shift:** With the feature enabled, **Shift + HOT CUE** maps pads 1–8 to semitones. Choose `−3…+4`, `−7…0` or `0…+7`. Select **Off** for pitch only, or **Cue 1–8** to trigger a stored Hot Cue. The deck's **Pad LED Brightness** choices are 20%, 40%, 60%, 80% and 100%.

### Browsing, playback and startup

- **Browse cache:** Each on-disk metadata cache holds up to 64 snapshots (64 MiB), with a 4 MiB resident payload budget including decoded hot pages. On first use, a background pass reads at most 8 recent snapshots within 512 KiB and yields to foreground reads. Repeated requests share work. Audio is not cached here; these limits are not a cap on the whole process.\n- **Scheduling:** With automatic scheduling enabled in `balanced`, the background services' CPU quota is 30% during playback or when idle status is uncertain. When playback is confirmed idle, the quota is normally 75%, or 60% during a temporary boost. At 82 °C the scheduler suppresses boosts; at 85 °C it enters the thermal tier. These quotas apply to background services, not the audio engine. Fixed profiles also recheck clock limits when a temperature threshold is crossed, not on every poll.\n- **Memory:** Clearing browse entries does not force immediate garbage collection. The reclaimer rechecks playback telemetry and audio activity before dropping clean file-cache pages. A stopped master callback no longer renews the idle heartbeat.\n- **Library indexing:** djay imports reuse a per-scan directory index on spelling or normalization misses. Verified local path repairs can restore unavailable tracks without changing the edit date.\n- **Startup:** Only the selected boot scene loads. In **Stock**, the separate **Start-up film** switch controls whether the film plays. The splash screen does not load the film layer behind Cyber Pulse, Vinyl Spin, Minimal Dark or a custom image. If a custom image is missing or fails to load, the static splash appears instead. The on-screen preview loads on demand and closes on tap or after 4.5 seconds.

## Other PRIME 4+ features

- **Chinese input and search:** Switch between the native keyboard and the 26-key Pinyin keyboard. Search by full Pinyin or initials, for example `yng` for `越南鼓`.
- **DreamSkin:** Set different backgrounds for the deck view, browser and Control Center. Adjust waveform colors, position a logo and add a booth tag in the web console.
- **Audio and device controls:** The edition includes native 10-band Main / Booth / Zone Output EQ controls, a StageLinQ bridge and four fan modes: `auto`, `cool`, `quiet` and `max`.

## Interface examples

These images illustrate the PRIME 4+ interface. Labels and layouts may differ between revisions. They are not validation results for this release on physical hardware.

| DreamSkin library | Pinyin initials search |
| :---: | :---: |
| ![DreamSkin library](./docs/assets/prime4plus-dreamskin-library.jpg) | ![Pinyin initials search](./docs/assets/prime4plus-pinyin-search.jpg) |
| **Chinese keyboard and search** | **Main Output EQ** |
| ![Chinese keyboard and search](./docs/assets/prime4plus-chinese-ime-search.jpg) | ![Main Output EQ](./docs/assets/prime4plus-output-eq.jpg) |
| **Control Center and About** | **DreamSkin Studio** |
| ![Control Center and About](./docs/assets/prime4plus-dreamskin-about.jpg) | ![DreamSkin Studio](./docs/assets/prime4plus-dreamskin-studio.jpg) |

## Credits

Thanks to the maintainers and contributors of `Cd1s/EngineX-OS`. Pinyin data comes from `mozillazg/go-pinyin` and `mozillazg/pinyin-data` (MIT); phrase data comes from `rime-pinyin-simp` and AOSP PinyinIME (Apache-2.0).

This independent community project is not affiliated with Denon DJ or inMusic Brands.
