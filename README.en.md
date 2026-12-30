# EngineX OS 5.4.0.6 — Denon DJ PRIME 4+ Edition

[简体中文](./PRIME4PLUS.zh-CN.md) · **English** · [Latest release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest) · [All releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)

**For Denon DJ PRIME 4+ only** (`JC11S` / `inmusic,jc11s`, 32-bit ARM `armhf`). Do not install this edition on a PRIME 4, PRIME 4 G2 or any other model.

This is the community-maintained `LaokeQwQ/EngineX-OS-Prime4Plus` fork. It uses the official **Engine OS 5.4.0** image as its base and includes **EngineX OS 5.4.0.6** and subsequent upstream changes through [Cd1s/EngineX-OS commit 675c6bca](https://github.com/Cd1s/EngineX-OS/commit/675c6bca0fb1d2a8905179371458d91f12c1de89). The repository includes shared upstream code and multi-model documentation. This page covers the PRIME 4+ release, not every model mentioned upstream.

> [!WARNING]
> **Back up before installing or updating.** A first install can erase **all music, library data and settings on internal storage**. Save a copy on another device and check that you can read it. Do not assume the installer will create a backup.

## Getting the right release

- Use the signed assets from **this fork's releases**. Compare the full release tag, including any `-rN` suffix. Different revisions may display the same version on the deck.
- For a first install, the device must already run official Engine OS **5.4.0 or newer**. Check the requirements for the selected release and confirm that the installer identifies the unit as PRIME 4+.
- Use the installer and `PRIME4PLUS` files from the same release. Check the signed checksum list (`SHA256SUMS.txt` and `SHA256SUMS.txt.sig`). Stop if verification fails or the model does not match.
- Follow the selected release's instructions for installation or updates. For recovery, consult the **PRIME 4+ manual** for your unit. Restoring firmware is not a substitute for restoring your library from a backup.

## What's new in 5.4.0.6

### Key Shift: CUE for the original key, pads 1–8 for +1 to +8

In the Web Console, enable **Shift + HOT CUE: Key Shift**. Press **Shift + HOT CUE**, then use the **Parameter** buttons or on-screen arrows to select a bank. The existing `−7…0`, `−3…+4` and `0…+7` banks are still available. From `0…+7`, step right once more to reach the new `0..+8` bank:

| Control | Physical CUE | Pad 1 | Pad 2 | Pad 3 | Pad 4 | Pad 5 | Pad 6 | Pad 7 | Pad 8 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Semitones | 0 | +1 | +2 | +3 | +4 | +5 | +6 | +7 | +8 |

- **The physical CUE button still performs its normal transport action.** To reset the key without moving the playhead, tap **CUE 0** on the screen in this bank.
- **Key Shift Target Cue** controls what happens when you press a pad, not the physical CUE button. Choose **Off (Key Only)** to change pitch without jumping, or select a saved **Cue 1–8** to trigger that Hot Cue as well.

### Vocal Roll and Drum Roll

In Custom mode, hold a pad to repeat just the vocal or drum part while the other parts keep playing. Release it to rejoin the song at its **current position**, not where you pressed the pad. The existing Echo pads in Stems mode remain available.

1. **On the unit**, enable Stems, load a track with usable Stems and turn on **Profile → Playback → Stems FX Pads**.
2. **In the Web Console**, leave DSP Guards (`dsp-guards`, on by default) enabled under **EngineX features → Audio and system**. Open **Deck → Jog wheels, tempo, pads**. Set a **Pad mode slot** to **Custom**. Under **Pads in Custom**, select the pad to assign. Turn on **Left and right different** if you want separate layouts.
3. Choose **Vocal Roll** or **Drum Roll** and set a length of `1/32`, `1/16`, `1/8`, `1/4`, `1/2` or `1` beat. Select that Custom mode on the unit, play the track and make sure the target stem is unmuted. Hold the assigned pad.

- **Timing:** With global **Quantize** on and a valid beat grid, the roll starts on the grid set by **Cue/Loop Quantization**. A press just after a grid line can snap back to that line. With Quantize off or no valid grid, the roll starts immediately.
- **Length:** **Roll pad: hide triplets** does not change these six lengths. At very slow tempos or high sample rates, one cycle may exceed 96,000 source sample frames. The original audio then plays unchanged instead of switching to a different beat length. You can select a shorter length manually.
- **Which part repeats:** Stem rolls have no effect without usable Stems. The **Stems and rolls** preset uses ordinary **Roll** for the entire track. Change those pads to Vocal Roll or Drum Roll to repeat just one part.

> This build has not been validated on physical PRIME 4+ hardware. Check CUE behavior, Stems and quantization with a practice track before playing live.

### Scheduling, library and installer

- **Background scheduling:** The scheduler reads just the fan, performance, automatic memory cleanup and automatic scheduling settings instead of loading the whole UI configuration. Fixed profiles skip unnecessary CPU load and job queue checks while still monitoring playback and temperature.
- **Browse cache:** Hot playlists go directly into the requested track list without an intermediate full-page copy. When space runs low, the cache can release idle decoded views. Cleanup preserves the short retry delay after a failed request, so it does not repeatedly contact an offline provider.
- **djay imports:** All exact paths are tried before falling back to a directory index for case and Unicode differences. Both searches accept only regular files under the current mount.
- **Local installation:** The installer checks the release manifest in the same folder before choosing an image or Data Bundle. An old image no longer takes priority over a listed bundle. If both are listed, the image still takes precedence. The installer then verifies the signature and checksum. Keep each release in a separate folder.

**DVS tip:** If DVS reports “No input in use” when starting with a USB sound or MIDI device connected, start the deck without that device and reconnect it after the main screen appears.

## Previous release: [5.4.0.5-r14](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v5.4.0.5-r14)

### Effects and eight-pad controls

- **Color FX:** In Control Center, choose **Per Sweep FX** to assign a style to each physical button in order: **Filter → Echo → Wash → Noise**. The four-button panel and the style picker use the same assignments. Existing `cfx_slots` settings are read for compatibility; explicit per-button settings take precedence.
- **Pads:** The eight-pad layout no longer uses four-pad paging or the delay that could swallow a rapid HOT CUE press when switching between Cues and Stems. Switching deck layers also preserves the Beat Jump pad mode.
- **Key Shift:** With the feature enabled, **Shift + HOT CUE** maps pads 1–8 to semitones. Choose `−3…+4`, `−7…0` or `0…+7`. Select **Off** for pitch only, or **Cue 1–8** to trigger a stored Hot Cue. The deck's **Pad LED Brightness** choices are 20%, 40%, 60%, 80% and 100%.

### Browsing, playback and startup

- **Browse cache:** Each on-disk metadata cache holds up to 64 snapshots (64 MiB), with a 4 MiB resident payload budget including decoded hot pages. On first use, a background pass reads at most 8 recent snapshots within 512 KiB and yields to foreground reads. Repeated requests share work. Audio is not cached here; these limits are not a cap on the whole process.
- **Scheduling:** With automatic scheduling enabled in `balanced`, the background services' CPU quota is 30% during playback or when idle status is uncertain. When playback is confirmed idle, the quota is normally 75%, or 60% during a temporary boost. At 82 °C the scheduler suppresses boosts; at 85 °C it enters the thermal tier. These quotas apply to background services, not the audio engine. Fixed profiles also recheck clock limits when a temperature threshold is crossed, not on every poll.
- **Memory:** Clearing browse entries does not force immediate garbage collection. The reclaimer rechecks playback telemetry and audio activity before dropping clean file-cache pages. A stopped master callback no longer renews the idle heartbeat.
- **Library indexing:** djay imports reuse a per-scan directory index on spelling or normalization misses. Verified local path repairs can restore unavailable tracks without changing the edit date.
- **Startup:** Only the selected boot scene loads. In **Stock**, the separate **Start-up film** switch controls whether the film plays. The splash screen does not load the film layer behind Cyber Pulse, Vinyl Spin, Minimal Dark or a custom image. If a custom image is missing or fails to load, the static splash appears instead. The on-screen preview loads on demand and closes on tap or after 4.5 seconds.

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
