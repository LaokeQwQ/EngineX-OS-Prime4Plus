<div align="center">

# EngineX OS — Denon DJ PRIME 4+ Edition

<p>
  <a href="./README.md"><img src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-30363d?style=for-the-badge" alt="简体中文"></a>
  <a href="./README.en.md"><img src="https://img.shields.io/badge/English-00e676?style=for-the-badge" alt="English"></a>
</p>

<p>
  <a href="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml"><img src="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml/badge.svg" alt="Build PRIME 4+"></a>
  <img src="https://img.shields.io/badge/Target-Denon%20DJ%20PRIME%204%2B%20(JC11S)-00b0ff?style=flat-square" alt="Denon DJ PRIME 4+ (JC11S)">
  <img src="https://img.shields.io/badge/Base-Engine%20OS%205.4.0%20%2F%20EngineX%205.4.0.6-1f6feb?style=flat-square" alt="Engine OS 5.4.0 / EngineX 5.4.0.6">
  <a href="https://github.com/Cd1s/EngineX-OS"><img src="https://img.shields.io/badge/Upstream-Cd1s%2FEngineX--OS-2ea043?style=flat-square" alt="Upstream Cd1s/EngineX-OS"></a>
</p>

**[简体中文](./README.md)** · **[English](./README.en.md)** · [中文快速指南](./PRIME4PLUS.zh-CN.md)

[Latest release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest) · [Performance guide](./PRIME4PLUS-performance.en.md) · [All releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)

**[Showcase](#showcase)** · **[What's new](#current)** · **[5.4.0.5-r14](#r14)** · **[Highlights](#features)** · **[Bug Fixes](#fixes)** · **[Install & OTA](#install)** · **[Safe Mode & Restore](#recovery)** · **[Build from Source](#build)** · **[Credits](#credits)**

</div>

---

**For Denon DJ PRIME 4+ only** (`JC11S` / `inmusic,jc11s`, 32-bit ARM `armhf`). Do not install this edition on a PRIME 4, PRIME 4 G2 or any other model.

This is the community-maintained `LaokeQwQ/EngineX-OS-Prime4Plus` fork. It uses the official **Engine OS 5.4.0** image as its base and includes **EngineX OS 5.4.0.6** and subsequent upstream changes through [Cd1s/EngineX-OS commit 675c6bca](https://github.com/Cd1s/EngineX-OS/commit/675c6bca0fb1d2a8905179371458d91f12c1de89). The repository includes shared upstream code and multi-model documentation. This page covers the PRIME 4+ release, not every model mentioned upstream.

> [!WARNING]
> **Back up before installing or updating.** A first install can erase **all music, library data and settings on internal storage**. Save a copy on another device and check that you can read it. Do not assume the installer will create a backup.

> **Upstream Project Reference**
>
> For shared features such as four-part Stems, streaming, Offline Library, the rekordbox USB bridge, Pro DJ Link, WebDAV/NAS and the `:8080` Web Console, see the [upstream user guide](https://enginexdj.com). The upstream multi-model catalogs ([English](./README.md#upstream-catalog) · [简体中文](./README.zh-CN.md) · [繁體中文](./README.zh-TW.md)) are for reference only. **Do not use their downloads for this edition.** Use [this fork’s PRIME 4+ releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases).

---

<a id="showcase"></a>

## Real-Firmware Visual Showcase (PRIME 4+ · Engine OS 5.4.0)

These images illustrate the PRIME 4+ interface. Labels and layouts may differ between revisions. They are not validation results for this release on physical hardware.

The example wallpaper uses two extracted accents (`#fca887` and `#eedc13`), smoked glass, dark inverse text (`#090b12`), an edge vignette, a transparent PNG DJ logo and a custom booth tag. The localized interface keeps names such as `Stems`, `Output EQ`, `Main`, `Booth`, `Zone`, `Key`, `Loop` and `Hot Cue`.

| DreamSkin 2.0 Browser, Sticker & Booth Tag | Native-Keyboard Chinese Pinyin Initial Search (`yng → 越南鼓`) |
| :---: | :---: |
| ![DreamSkin Chinese Track Browser](./docs/assets/prime4plus-dreamskin-library.jpg) | ![Native Pinyin Initial Search](./docs/assets/prime4plus-pinyin-search.jpg) |
| **26-Key Chinese Pinyin IME + Live Chinese Search (`电音`)** | **Native 10-Band Main / Booth / Zone Output EQ** |
| ![26-Key Chinese IME & Search](./docs/assets/prime4plus-chinese-ime-search.jpg) | ![10-Band Main Output EQ](./docs/assets/prime4plus-output-eq.jpg) |
| **Control Center Top-Bar Icons & PRIME 4+ About Card** | **Online DreamSkin Studio 2.0 (Five-View Preview)** |
| ![Control Center & About Card](./docs/assets/prime4plus-dreamskin-about.jpg) | ![Online DreamSkin Studio](./docs/assets/prime4plus-dreamskin-studio.jpg) |

---

<a id="current"></a>

## 5.4.0.6-r4 · Original Stems, AutoBuildUp and Shift + ROLL

[r4 release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/tag/v5.4.0.6-r4) · [Setup, controls and examples](./PRIME4PLUS-performance.en.md) · [Where did the old settings go?](./PRIME4PLUS-performance.en.md#menu-map) · [中文操作指南](./PRIME4PLUS-performance.zh-CN.md)

Open **Control Center → Profile → Playback** and choose a group at the top. There is no separate panel to open. Updating keeps your current mode buttons, pad assignments and Echo settings.

**Try Vocal Roll:** Under **Profile → Playback → Roll**, select **Shift layer**. Play a track with Stems and an audible vocal. Press **Shift + the physical ROLL button**, release Shift, then hold pad 2 for a quarter-beat vocal repeat. Release it and hold pad 6 for the same length on drums. ROLL alone is unchanged. No custom pads needed.

**Try AutoBuildUp:** Stay in the second layer with drums unmuted. Hold **Shift**, then hold **pad 6** on the bottom row for an eight-beat build. **Release the pad to stop.** Releasing Shift first will not turn it into Drum Roll. No custom mapping or Echo required.

![Profile → Playback → Roll. The third line shows the bottom row with Shift held, not extra pads (ARM simulator).](./docs/assets/screenshots/en/prime4plus-performance-tools.png)

**Original Engine DJ Stems:** Use file-based parts the deck has already loaded and decoded. Play the track and unmute the part. The effect never switches to the full mix if the part is unavailable. Paused pads no longer say “Play track” and will not trigger audio.

| Task | Where to go |
| --- | --- |
| Check vocals or compare two decks | **Profile → Playback → A/B Radar**. Enable Vocal Radar, choose a deck and keep vocals unmuted. For original Stems without preview analysis, the **current level (0–100)** is available during playback. A blank reading is not zero. This meter cannot predict overlaps. With a grid and vocal analysis, one paused deck is enough to preview vocals. Only analyzed sections are compared. Double Drop Guide and Vocal Radar share the Cue slot and default to off. |
| Set pitch, builds and vocal repeats | **Profile → Playback → Key Play** for scales, glide and pitch behavior; **Stem FX** for AutoBuildUp (curve and space) and Last Word (pitch and decay). |
| Assign a mode button or a pad | **Layout → Mode keys** and **Layout → Custom pads**. Assign a build, Last Word or Stem Relay to hand parts between decks. |
| Log transitions and track history | **Profile → Playback → Mix History**. Mix Memory logs transitions automatically. Artwork markers flag repeats. In the console, **Deck → Vocal Radar & history** shows the logs, Next Track suggestions from your local library and scenes to apply while stopped. |
| Choose a Stems method and quality | **Profile → Library → Stems**. For Instant Stems, select Auto, LAN Computer or Server. Pair a computer that supports real-time processing, keep it online and enable Instant Stems. Automatic processing for eligible cached personal streams can be turned off separately. |
| Switch to Standard mode | Stop playback and open **Settings → Device → Performance**. In Ultra, tap **Performance Mode** in the first row of **Settings → Device** instead. Select **Standard** and follow any restart prompt. |

- **Startup and menus:** The default PRIME 4+ film is **Hatsune Miku** (1280 × 800, 20 fps, silent, 9.4 s). Engine takes over as soon as it is ready. OTA keeps your custom scene or disabled film. If the player is unavailable, a matching still replaces the old field scene. In Standard mode, Control Center follows your drag. On release or reversal the transition time adjusts to the distance left.
- **Playback first:** Background work yields on playback or load; live decoding uses smaller blocks.
- **rekordbox drives:** Changing or clearing a star rating twice in one second no longer causes write-back to miss the final rating.

> Check quantization, pad releases and two-deck behavior with a backed-up library before a show. CI and emulation do not replace on-unit listening tests.

## What's new in 5.4.0.6

### Key Shift: CUE for the original key, pads 1–8 for +1 to +8

Under **Profile → Playback → Key Play**, enable **Key Shift (Shift + HOT CUE)**. Press **Shift + HOT CUE**, then use the **Parameter** buttons or on-screen arrows to select a bank. The existing `−7…0`, `−3…+4` and `0…+7` banks are still available. From `0…+7`, step right once more to reach the new `0..+8` bank:

| Control | Physical CUE | Pad 1 | Pad 2 | Pad 3 | Pad 4 | Pad 5 | Pad 6 | Pad 7 | Pad 8 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Semitones | 0 | +1 | +2 | +3 | +4 | +5 | +6 | +7 | +8 |

- **The physical CUE button still performs its normal transport action.** To reset the key without moving the playhead, tap **CUE 0** on the screen in this bank.
- **Key Shift Target Cue** controls what happens when you press a pad, not the physical CUE button. Choose **Off (Key Only)** to change pitch without jumping, or select a saved **Cue 1–8** to trigger that Hot Cue as well. The Web Console labels this setting **Key Shift Designated Hot Cue**.

### Vocal Roll and Drum Roll

1. Under **Profile → Playback → Roll**, select **Original** (default, keeps the existing shortcut) or **Shift layer** for stem rolls. ROLL alone always uses its existing mapping. The second layer does not require Stems FX Pads.
2. In Standard mode, enable Stems and keep DSP Guards on. Play a track with usable Stems and unmute the target part. Press **Shift + the physical ROLL button** to enter the layer and release Shift.
3. Hold a pad below to repeat just that part while the others keep playing. Release it to rejoin the song at its **current position**. Press **Shift + ROLL** again or select another mode to exit.

| Repeat length | 1/8 beat | 1/4 beat | 1/2 beat | 1 beat |
| --- | --- | --- | --- | --- |
| Top row · Vocal Roll | Pad 1 | Pad 2 | Pad 3 | Pad 4 |
| Bottom row · Drum Roll | Pad 5 | Pad 6 | Pad 7 | Pad 8 |

**Hold Shift + a bottom-row pad in the second layer**: pad 5 → 4 beats, 6 → 8 beats, 7 → 16 beats, 8 → 32 beats of AutoBuildUp. Each number sets the time to reach 1/32 beat, which repeats until you release the pad. The third line on the screen labels these same four physical pads.

**Optional: custom lengths.** Use **Layout → Mode keys** and **Layout → Custom pads** to assign Vocal Roll or Drum Roll at `1/32`, `1/16`, `1/8`, `1/4`, `1/2` or `1` beat. For custom stem effects, Echo and vocal-only pitch, enable **Stems FX Pads** under **Profile → Playback → Stem FX**. Web controls are under **Deck → Pads, jog wheels & tempo**.

- **Timing:** The Roll page shows global **Quantize** and the **Cue/Loop Quantization** setting. With Quantize on and a valid grid, Rolls and builds align their start without changing the pad length. A slightly late hit can snap back to the preceding grid line; otherwise the next line is used. With Quantize off or no usable grid, both start immediately.
- **Length:** **Roll pad: hide triplets** does not change these six lengths. At very slow tempos or high sample rates, one cycle may exceed 96,000 source sample frames. The original audio then plays unchanged instead of switching to a different beat length. You can select a shorter length manually.
- **Which part repeats:** Stem rolls have no effect without usable Stems. The **Stems and rolls** preset uses ordinary **Roll** for the entire track. Change those pads to Vocal Roll or Drum Roll to repeat just one part.

> This build has not been validated on physical PRIME 4+ hardware. Check CUE behavior, Stems and quantization with a practice track before playing live.

### Scheduling, library and installer

- **Background scheduling:** The scheduler reads just the fan, performance, automatic memory cleanup and automatic scheduling settings instead of loading the whole UI configuration. Fixed profiles skip unnecessary CPU load and job queue checks while still monitoring playback and temperature.
- **Browse cache:** Hot playlists go directly into the requested track list without an intermediate full-page copy. When space runs low, the cache can release idle decoded views. Cleanup preserves the short retry delay after a failed request, so it does not repeatedly contact an offline provider.
- **djay imports:** All exact paths are tried before falling back to a directory index for case and Unicode differences. Both searches accept only regular files under the current mount.
- **Local installation:** The installer checks the release manifest in the same folder before choosing an image or Data Bundle. An old image no longer takes priority over a listed bundle. If both are listed, the image still takes precedence. The installer then verifies the signature and checksum. Keep each release in a separate folder.

**DVS tip:** If DVS reports “No input in use” when starting with a USB sound or MIDI device connected, start the deck without that device and reconnect it after the main screen appears.

<a id="r14"></a>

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
- **Startup:** Only the selected boot scene loads. For **Built-in · Hatsune Miku** (`stock`), the separate **Start-up film** switch controls playback. The splash screen does not load the film layer behind Cyber Pulse, Vinyl Spin, Minimal Dark or a custom image. If a custom image is missing or fails to load, the static splash appears instead. The on-screen preview loads on demand and closes on tap or after 4.5 seconds.

---

<a id="features"></a>

## PRIME 4+ Exclusive Enhancements

- **Chinese input and search:** Switch between the native keyboard and the 26-key Pinyin keyboard. Search by full Pinyin or initials, for example `yng` for `越南鼓`.
- **DreamSkin:** Set different backgrounds for the deck view, browser and Control Center. Adjust waveform colors, position a logo and add a booth tag in the web console.
- **Audio and device controls:** The edition includes native 10-band Main / Booth / Zone Output EQ controls, a StageLinQ bridge and four fan modes: `auto`, `cool`, `quiet` and `max`.

### 1. JC11S Hardware Specialization & Real-Time Audio Safety

- **Single-model packaging & Cortex-A17 tuning**: The firmware package targets the RK3288 quad-core Cortex-A17 (ARMv7, NEON + VFPv4, 2 GB RAM, 10.1″ 1280×800 four-deck console). Shared source files still cover other hardware.
- **Native Main / Booth / Zone Output EQ**: Use the 10-band **Main Out EQ**, **Booth Out EQ** and **Zone Out EQ** controls in `Settings → Mixer → EQ → Output EQ`. The `output-eq` feature switch controls the touchscreen interface and DSP integration.
- **CPU 2 isolation & memory limits**: Background services run on CPU 2 in `enginex-background.slice` (`MemoryHigh=160M`, `MemoryMax=240M`). The stream service sets `GOMEMLIMIT=48MiB` and `engine.service` uses `OOMScoreAdjust=-900`. The 32-bit ARM low-memory reserve (`min_free_kbytes=32768`, `watermark_scale_factor=100`) and `LowFree` checks help keep memory available for playback.
- **Internal 2.5″ SATA, USB/SD queues & network tuning**: The internal bay check uses the USB port, JMS578 bridge and non-removable flag before enabling SQLite `mmap_size`. Block tuning includes `add_random=0`, `rq_affinity=2` and, on supported non-rotational devices, BFQ `low_latency=1` and `slice_idle=0`. Network settings include `tcp_fastopen=3`, `tcp_slow_start_after_idle=0`, `tcp_mtu_probing=1` and `netdev_max_backlog=4096`.

### 2. 26-Key Chinese Pinyin IME & Native-Keyboard Pinyin Initial Search

- **Bottom-bar 26-key Chinese Pinyin IME**: Switch between **Native Keyboard ↔ 26-Key Chinese IME** at the bottom of the keyboard without going to Settings. Password fields use the native keyboard and hide the switch.
  - **Full Pinyin, Sentence Composition, Shorthand & Mixed Pinyin**: Backed by a Simplified Chinese & DJ booth lexicon (`电音`, `抖音`, `热搜`, `独家`, `车载`, `热歌`, `舞曲`, `原乡鼓`, `越南鼓`, `司凤`, `串烧`, `慢摇`, etc.) supporting initial shorthand (`yng` → `越南鼓`, `yxg` → `原乡鼓`, `dyrg` → `抖音热歌`, `zjl` → `周杰伦`) and mixed input.
  - **Next-Word Prediction & Frequency-Weighted User Memory**: Predicts follow-up words immediately after selection and persistently remembers user selection frequencies & custom multi-segment phrases in `/data/enginex/state/ime-user-dict.json` — frequently chosen phrases automatically promote to the front of the candidate bar across reboots.
  - **Typo Correction & Toggleable Fuzzy Pinyin**: Handles adjacent transposition, QWERTY neighbor typos, and extra/missing letters (with live `nihoa → nihao` hint), plus all 12 Mandarin fuzzy pairs (`zh↔z`, `ch↔c`, `sh↔s`, `n↔l`, `f↔h`, `r↔l`, `in↔ing`, `en↔eng`, `an↔ang`, `ian↔iang`, `uan↔uang`, `v↔u`), toggleable directly on the keyboard bar, Deck Settings, and Web Console.
- **Native-Keyboard Chinese Track Pinyin Initial Search**: The SQLite `LIKE` matcher (`pinyin-search`) and OmniSource support initials, full Pinyin, mixed queries and fuzzy Pinyin, including characters with multiple pronunciations. Try `yng`, `yxg`, `zjl qhc` or `yyj`/`ylj` on the stock keyboard. Supported sources include internal SATA, USB, SD, rekordbox, OneLibrary and Offline Library.

### 3. DreamSkin 2.0 DIY Engine, Auto Dual-Color WCAG Guard & Custom Boot Animations

- **DreamSkin 2.0 Multi-Scene DIY + Smoked-Glass Native UI (via Native Engine 5.4.0 `EngineOS.UI.Style`)**: Supports **independent artwork per scene (`Main / 4-Deck`, `Track Browser`, `Control Center`)**, **5 atmospheric scrim modes** (`balanced`, `cinema`, `neon-top`, `duotone`, `clear`), **edge vignette**, **dual-tone ambient aurora wash**, **SearchBox & glass rim border glow**, **draggable transparent PNG/WebP DJ Logo sticker** (`X/Y/Scale/Opacity`), **custom DJ Booth Signature Tag pill**, and **4-Deck + 3-band RGB waveform color recipes**. Ships with **four DreamSkins** (`Gothic Void`, `Cyber Booth`, `Aurora Nebula`, `Sakura Midnight`) + **1-Click `Denon Stock` restore** + **`DreamSkin Studio 2.0` (`Custom`)**:
  - **Automatic Dual-Color Extraction & WCAG Guard**: Drop a JPG, PNG or WebP into the editor. The palette engine uses 36 hue sectors to select two accents at least 32° apart, estimating a complementary color for monochrome images. It measures brightness across the picture and top bar to adjust the smoked glass. WCAG 2.1 contrast targets include 7:1 for primary text and 4.8:1 for muted text. The active pad label and Chinese IME Enter key use inverse colors.
  - Switch live from on-deck `Settings → Device → Appearance` or the `:8080` Web Console. The 26-key Pinyin IME follows the active skin and inverse text color.
  - **DreamSkin Studio 2.0 (`http://<deck-ip>:8080/skin-editor`)**: Offers a **1280×800 PRIME 4+ preview with five views** (`Browser / Search`, `4-Deck Waves`, `Control Center`, `Output EQ`, `26-Key IME`) paired with a **4-tab segmented DIY inspector** (`Scenes`, `FX & Sticker`, `Colors & Decks`, `50 Tokens`). Drag directly on the screen to pan artwork focal point or move your DJ Logo sticker, run 1-click Dual-Tone + WCAG Guard, inspect live WCAG telemetry, hold to compare Stock, undo/redo, manage persistent on-deck skins (`/data/enginex/ui/skins/`), and share SHA-256-verified **`.dreamskin.zip` (`enginex-dreamskin-v2` multi-scene format, backwards-compatible with v1)** packs.
- **Custom Boot Animations**: Choose the stock splash or another scene in `SplashScreen.qml`.
  - **Built-in presets**: `Stock`, `Cyber Pulse` (scanline, seven-bar spectrum and orbital rings), `Vinyl Spin` (grooves, animated tonearm and strobe dots) and `Minimal Dark` (aurora glow and shimmer).
  - **Custom image**: Upload an animated GIF, animated WebP, PNG or JPG (up to 12 MiB). Missing or unreadable custom images fall back to the static splash.
  - One-tap **Live On-Deck Boot Preview** right from the Web Console or DreamSkin Studio without rebooting.

### 4. StageLinQ Enhancements, Auto-BBR & Low-Latency Network Stack

- **StageLinQ Passive Observer, Cross-Interface Bridge & Wake Ping**:
  - Passively monitors UDP `51337` (`SO_REUSEADDR`/`SO_REUSEPORT`) and lists detected LAN StageLinQ peers (SoundSwitch, Resolume, Engine DJ, peer decks) with software, version, IP, port, and self-announcement health in the Web Console.
  - Optional **StageLinQ Cross-Interface Discovery Bridge** (`stagelinq_relay`, opt-in toggle on-deck & in Web Console) relays `airD` discovery beacons across `eth0`/`wlan0` subnets with strict 1.5s loop-prevention deduplication, plus 1-tap **Ping StageLinQ** and **Optimize Network & Routes Now**.
  - Dual-interface settings include loose reverse-path filtering (`rp_filter=2`), `arp_announce=2`, `arp_ignore=1` and `igmp_max_memberships=64` for StageLinQ, Pro DJ Link and Ableton Link.
- **Auto-BBR Probing & Low-Bufferbloat TCP Stack**:
  - Checks `/proc/sys/net/ipv4/tcp_available_congestion_control` at boot. When supported, the kernel can use `fq` and `bbr`. **The stock PRIME 4+ 5.4.0 kernel uses `fq_codel` and `cubic`, not BBR.** The Web Console reports the active congestion control algorithm.

### 5. Hardware PWM Fan Management & Pad LED Brightness Fix

- **PWM fan control**:
  - Supports `auto` (stock thermal governor), `cool`, `quiet`, and `max` modes on-deck and in the Web Console, with live SoC temperature and fan state telemetry.
  - The thermal guard leaves kernel thermal zones enabled. It requests maximum cooling and restores kernel control on sensor errors. Selecting `auto` or entering safe mode hands control back to the stock governor.
- **Pad LED brightness fix**: The pad LEDs synchronize with the saved setting on startup. Choose 20%, 40%, 60%, 80% or 100% on the unit.

### 6. Playback-Aware Auto-GC, Auto Dynamic Scheduling & Disk I/O

- **Auto Dynamic Scheduling** (`auto_sched`, on by default): In `balanced`, background work follows deck activity, library imports, downloads and SoC temperature. The scheduler reports `boost`, `active`, `idle` or `thermal`. At 82 °C it suppresses boosts; at 85 °C it enters the thermal tier. The CPU quota applies to background services, not the audio engine.
- **Writeback & preloading**: The tuning script starts background writeback at 50 KiB and sets a 16 MiB dirty-page limit. SQLite prewarming runs in chunks, with pacing during playback. The [5.4.0.5-r14 notes](#r14) describe the separate budget for browsing metadata.
- **Memory reclamation**: The Web Console provides one-tap memory reclaim and automatic cleanup (`auto_gc`). The reclaimer checks available memory, ARM low memory (`LowFree`) and playback activity, including `/run/enginex/audio-activity`, before dropping clean file-cache pages.

### 7. Expanded Pioneer DJM/rekordbox FX, Color FX & Pioneer Key Shift Pads

- **Pioneer DJM / rekordbox-style effects**:
  - **Beat FX (FX1/FX2 selector + hardware FX OLED mini-screens)**: Includes **`Crush (PX)`**, **`Low Cut Echo (PX)`** (with 10–4000 ms millisecond delay mode), **`Mobius Saw (PX)`** (4-octave Shepard-Risset endless sawtooth), and **`Pitch (PX)`** (dual-head smoothstep granular shifter, `-12..+12` semitones) alongside `Spiral`, `Pitch Echo`, `Slip Roll`, `Dub Echo`, `Space`, and `Jet Flanger`.
  - **Sound Color FX (bipolar channel knobs + 4-button matrix)**: Includes **`Jet`**, **`Crush`**, **`Low Cut Echo`** (post-fader ring-down tail), **`Mobius Saw`**, and **`Pitch`** in the Control Center popup, 4-button matrix, and Web Console.
- **Pioneer-style Key Shift Pads (`Shift + HOT CUE`, on-screen editable Hot Cue)**:
  - Press **`Shift + HOT CUE`** to toggle Key Shift per deck. The shortcut is enabled by default. The pads shift by semitones and can trigger the selected Hot Cue (default `Cue 1`). Select **Off (Key Only)** to change pitch without moving the playhead.
  - **On-screen Key Shift Strip & Cue Selector**: Check the current key and semitone offset, choose `Key Only` or `Cue 1–8`, step through the four banks with the arrows or `Parameter ◄/►`, or tap a pad on screen. See [the new 0…+8 bank and CUE behavior](#current).
- **Color FX & pad refinements**: The rounded Control Center `Color FX` tile provides a single-tap switch and a four-button matrix. **Per Sweep FX** assignments take precedence over legacy `cfx_slots`. The edition also preserves Beat Jump on layer changes and fixes Hot Cue Loop LEDs.

### 8. China GitHub Acceleration, NTP & Fork OTA

- **GitHub mirror**: `auto` uses parallel GeoIP checks with a time zone fallback to choose the first route. `gh-proxy` tries GH-Proxy first, then direct GitHub. `off` uses direct GitHub. The mirror changes the download route, not the publisher or the requirement to verify release signatures.
- **Time synchronization**: The NTP configuration lists `ntp.aliyun.com`, `ntp1.aliyun.com`, `ntp.tencent.com`, `ntp.ntsc.ac.cn`, `cn.ntp.org.cn` and `ntp.tuna.tsinghua.edu.cn` with `time.apple.com` as a fallback.
- **Repository-scoped OTA**: On-deck OTA checks and `EngineX-Installer` default to this repository (**[LaokeQwQ/EngineX-OS-Prime4Plus](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus)**).

---

<a id="fixes"></a>

## Key Real-World Bug Fixes

| Issue | Root Cause & Fix |
| :--- | :--- |
| **OTA release check timeouts, rate-limit `403`/`429` failures, empty `/releases/latest`, and premature `Up to date` text** | Parallel GeoIP racing avoids sequential timeout starvation; added `/releases?per_page=10` and GitHub HTML `/releases/latest` + `/expanded_assets/` scrape fallback alongside validation-aware JSON candidate iteration (`{}` proxy guard); fixed stacked `boot-activate.sh` bind mounts and `Update.qml` completion text (`"Update installed. Restarting Engine…"`). |
| **CJK / Japanese / Korean / Latin / special-character track filename R/W failures** | End-to-end UTF-8 + NFC/NFD normalization (dual NFC+NFD SQLite queries, DeviceSQL CP1252/UTF-8 handling), FAT32/exFAT `utf8=1`/`iocharset=utf8` fallback with `mnt_reset_context` and `Chmod` `EPERM`/`EOPNOTSUPP` tolerance, 255-byte UTF-8 truncation guards (including short tag temp filenames), QML `scFileUrl`, and RFC 5987 `filename*=` headers. |
| **OneLibrary list fails to load when a firmware `.img` exists on the USB drive** | Fixed `rb-bridge` low-space headroom accounting, staging sizing, chunked in-place fallback, and `swapNext()` `h.Base` refresh so OneLibrary USB drives work reliably even with firmware `.img` files present. |
| **Quantize (`Q`) ON prevents OneLibrary-migrated djay Hot Cues from triggering** | Fixed non-monotonic/single-anchor/short beat-grid extrapolation, sub-ms dummy `outUsec` pre-rounding guard (preventing plain Hot Cues from being misread as loops), `fastSR` decoding, `LoopRegionOutPosition` checks, and waveform-less djay OneLibrary synthesis. |
| **Post-flash FX failure, UI overflow, and red tracks (`isAvailable=0`) requiring reset** | Automatic `.pack-id`/`.warm`-keyed purge of stale `qml-cache`/`browse-v1`/`fx-selector.*`, `settings.conf` & `PlanckGuiState.json` sanitization, NTP clock-jump immunity in FX selector polling, zero-extra-scan `isAvailable=0` recovery in `dbhealer`, and 1280×800 QML + Web Console layout overflow fixes. |
| **Review and regression checks** | The build workflow separates Go, ARM DSP, Web Console and native ARM checks from packaging. See [Build from Source](#build) for the workflow and [the regression checklist](./docs/REGRESSION-CHECKLIST.md) for coverage and manual checks. |

---

<a id="install"></a>

## Install & Update (PRIME 4+)

### Getting the right release

- Use the signed assets from **this fork's releases**. Compare the full release tag, including any `-rN` suffix. Different revisions may display the same version on the deck.
- For a first install, the device must already run official Engine OS **5.4.0 or newer**. Check the requirements for the selected release and confirm that the installer identifies the unit as PRIME 4+.
- Use the installer and `PRIME4PLUS` files from the same release. Check the signed checksum list (`SHA256SUMS.txt` and `SHA256SUMS.txt.sig`). Stop if verification fails or the model does not match.
- Follow the selected release's instructions for installation or updates. For recovery, consult the **PRIME 4+ manual** for your unit. Restoring firmware is not a substitute for restoring your library from a backup.

### Download Artifacts

Use the [latest signed PRIME 4+ release](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest) or choose a specific tag under [All releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases). A workflow artifact is not a signed GitHub Release.

- `PRIME4PLUS-<version>-EngineX-OS-Denon-PRIME-4-Plus-JC11S[-rNN]-Update.img` — update image.
- `PRIME4PLUS-<version>-EngineX-OS-Data-Bundle.tar.gz` — Data Bundle. Its filename does **not** include the revision.
- `EngineX-Installer-<version>[-rNN]-<platform>` — installer archive for Windows x64, macOS Intel or Apple Silicon, or Linux x86-64.
- `RELEASE-TAG.txt` — exact tag. In filenames, the optional revision is padded (e.g. `v5.4.0.6-r4` uses `-r04-` for the image and installers). Keep the original filenames.
- `SHA256SUMS.txt` and `SHA256SUMS.txt.sig` — SHA-256 manifest and Ed25519 signature.

### Steps

**Desktop installer:** Already on this edition? Use OTA. For a first install, connect one PRIME 4+ only, unpack the installer for your platform and check the full release tag in the header.

Windows: `EngineX-Installer-GUI.bat` · macOS: `EngineX-Installer-GUI.command` · Linux: `./enginex-installer-gui.sh`

1. **Before installing:** Back up and check your music, library and settings on another device. Keep one release per folder. Confirm the unit is a **PRIME 4+ (JC11S)**, not a PRIME 4 or PRIME 4 G2.
2. **First installation from stock:** Confirm official Engine OS **5.4.0 or newer** under **Settings → About / Update**. Remove USB drives and SD cards. Extract the matching desktop installer and follow its prompts for Firmware Update Mode and the USB-B connection. **Writing a fresh data partition over USB erases the music, library and settings on internal storage.** A USB stick alone cannot install this edition on a stock unit.
3. **Later updates:** On a unit already running this edition, check **Settings → About / Update** → **Updates** or the `:8080` Web Console. Confirm the source is this fork. For offline updates or migration from another build, follow the selected PRIME 4+ release instructions.

---

<a id="recovery"></a>

## Safe Mode & Stock Restore

- **Automatic Safe Mode**: `engine-ui-guard` watches for startup hangs and repeated failed boots. The default crash threshold is three failures within five minutes. The guard can start the stock interface without EngineX hooks. This does not reinstall firmware or restore lost data.
- **Restore Stock**: Follow the PRIME 4+ recovery instructions for your unit. If using the installer, choose its official firmware restore option and verify the detected model. A separate backup is necessary to recover music, library data and settings.

---

<a id="build"></a>

## Build from Source & GitHub Actions CI

The [PRIME 4+ workflow](./.github/workflows/build-prime4plus.yml) runs on pull requests to `main`, pushes to `main` or `v*` tags, and manual dispatch. Only a version-tag push can publish, after the build and verification jobs succeed.

**Target and build host are different.** PRIME 4+ runs 32-bit ARMv7 (`armhf`). For development builds and tests, follow [the repository instructions](./CLAUDE.md) and use the designated AArch64 build host with 32-bit EL0 support. The workflow lists the toolchain, firmware checks and dependencies; [`go.mod`](./go.mod) specifies the Go version. On the prepared host, the packaging and manifest checks are:

```sh
sh tools/az01-packer/build-prime4plus.sh \
  --build-fs-helpers \
  --require-aacenc \
  --out out/prime4plus

sh tools/az01-packer/check-release-manifest.sh --prime4plus out/prime4plus
```

These commands do not sign or publish a release.

---

<a id="credits"></a>

## Credits & Disclaimer

- All credit for the EngineX OS architecture and core features goes to **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** and its contributors.
- Pinyin data comes from [mozillazg/go-pinyin](https://github.com/mozillazg/go-pinyin) and [mozillazg/pinyin-data](https://github.com/mozillazg/pinyin-data) (MIT). Phrase data comes from [rime-pinyin-simp](https://github.com/rime/rime-pinyin-simp) and AOSP PinyinIME (Apache-2.0).
- This independent community project is not affiliated with Denon DJ or inMusic Brands. Always back up your music library, databases and settings before flashing.
