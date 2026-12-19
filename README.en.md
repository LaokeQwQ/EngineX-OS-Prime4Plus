<div align="center">

# EngineX OS — Denon DJ PRIME 4+ Edition

<p>
  <a href="./README.md"><img src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-30363d?style=for-the-badge" alt="简体中文"></a>
  <a href="./README.en.md"><img src="https://img.shields.io/badge/English-00e676?style=for-the-badge" alt="English"></a>
</p>

<p>
  <a href="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml"><img src="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml/badge.svg" alt="Build PRIME 4+"></a>
  <img src="https://img.shields.io/badge/Target-Denon%20DJ%20PRIME%204%2B%20(JC11S)-00b0ff?style=flat-square" alt="Denon DJ PRIME 4+ (JC11S)">
  <img src="https://img.shields.io/badge/Base-Engine%20OS%205.4.0%20%2F%20EngineX%205.4.0.2-1f6feb?style=flat-square" alt="Engine OS 5.4.0">
  <a href="https://github.com/Cd1s/EngineX-OS"><img src="https://img.shields.io/badge/Upstream-Cd1s%2FEngineX--OS-2ea043?style=flat-square" alt="Upstream Cd1s/EngineX-OS"></a>
</p>

**[简体中文](./README.md)** · **[English](./README.en.md)**

**[Showcase](#showcase)** · **[Highlights](#features)** · **[Bug Fixes](#fixes)** · **[Install & OTA](#install)** · **[Safe Mode & Restore](#recovery)** · **[Build from Source](#build)** · **[Credits](#credits)**

</div>

---

> **Upstream Project Reference**  
> This repository is a **dedicated Denon DJ PRIME 4+ (`inmusic,jc11s` / `PRIME4PLUS`) fork** of **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** (built on EngineX OS `5.4.0.2` / official Engine OS `5.4.0`).  
> For complete documentation of upstream EngineX OS core features (4-Part Stems, 7 streaming services & Offline Library, Rekordbox USB direct bridge & Pro DJ Link, WebDAV/NAS, `:8080` Web Console, 4-language UI, 21 real-time DSP guards, etc.), please refer to the upstream repository **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** and user guide **[enginexdj.com](https://enginexdj.com)**.
>
> **⚠️ Denon DJ PRIME 4+ (`JC11S`, 32-bit ARMv7 / RK3288) ONLY**: Non-PRIME 4+ model overrides and multi-model packaging targets have been pruned. Do not flash artifacts from this repository onto other hardware.

---

## PRIME 4+ development build · 5.4.0.4

This branch integrates [Cd1s v5.4.0.4](https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4) for JC11S. The badge and download links describe the stable release. This development build is unpublished.

- Check the current version and available firmware at the top of the Web Console. Confirm installation on the deck under Settings → About / Update. A changed release or repository requires another check.
- Use this fork’s signed PRIME 4+ images for OTA. Keep a library backup and install between performances.
- Pinyin input, DreamSkin, custom boot animations, StageLinQ, fan controls and automatic scheduling remain part of this edition.

<a id="showcase"></a>

## Real-Firmware Visual Showcase (PRIME 4+ · Engine OS 5.4.0)

> Captured at native 1280×800 directly from real PRIME 4+ (`JC11S`) Engine OS 5.4.0 firmware: dropping a custom wallpaper automatically runs **Dual-Color Extraction (`#fca887` primary + `#eedc13` secondary) + Airy Bright-Sky Adaptive Smoked Glass (`60%` glass / `70%` artwork) + WCAG 2.1 Anti-Collision & Automatic Inverse Ink (`AAA 8.85:1`, `#090b12` inverse ink at `10.38:1`)**, layered with DreamSkin DIY 2.0 duotone ambient glow, edge vignette, transparent PNG DJ logo sticker, and custom DJ booth signature pill; localized UI preserves pro DJ proper nouns (`Stems`, `Output EQ`, `Main`/`Booth`/`Zone`, `Key`, `Loop`, `Hot Cue`).

| DreamSkin 2.0 Browser, Sticker & Booth Tag | Native-Keyboard Chinese Pinyin Initial Search (`yng → 越南鼓`) |
| :---: | :---: |
| ![DreamSkin Chinese Track Browser](./docs/assets/prime4plus-dreamskin-library.jpg) | ![Native Pinyin Initial Search](./docs/assets/prime4plus-pinyin-search.jpg) |
| **26-Key Chinese Pinyin IME + Live Chinese Search (`电音`)** | **Unlocked Flagship 10-Band Main / Booth / Zone Output EQ** |
| ![26-Key Chinese IME & Search](./docs/assets/prime4plus-chinese-ime-search.jpg) | ![10-Band Main Output EQ](./docs/assets/prime4plus-output-eq.jpg) |
| **Control Center Top-Bar Icons & PRIME 4+ About Card** | **Online DreamSkin Studio 2.0 (1:1 5-View Hardware Mirror)** |
| ![Control Center & About Card](./docs/assets/prime4plus-dreamskin-about.jpg) | ![Online DreamSkin Studio](./docs/assets/prime4plus-dreamskin-studio.jpg) |

---

<a id="features"></a>

## PRIME 4+ Exclusive Enhancements

### 1. JC11S Hardware Specialization & Real-Time Audio Safety
- **Single-model slimming & Cortex-A17 tuning**: Prunes standalone-player, 2-deck, Mixstream, 64-bit AZ04, and battery-model-only paths. Native C audio hooks and DSP paths are built specifically for RK3288 quad-core Cortex-A17 (`NEON + VFPv4`, 2 GB RAM, 10.1" 1280×800 4-deck console).
- **Native Flagship Main / Booth / Zone Output EQ Unlocked**: Unlocks Engine OS 5.4.0's built-in 10-band **Main Out EQ**, **Booth Out EQ**, and **Zone Out EQ** C++ audio DSP filters and full touchscreen equalizer UI (`Settings → Mixer → Output EQ`, independently toggleable via the `output-eq` hook feature switch).
- **CPU 2 isolation, cgroup memory guardrails & OOM shielding**: Background EngineX daemons run isolated on **CPU 2** inside `enginex-background.slice` (`MemoryHigh=160M`, `MemoryMax=240M`) with `GOMEMLIMIT=48MiB` + `OOMScoreAdjust=800..900`, while `engine.service` gets `OOMScoreAdjust=-900`. Combined with 32-bit ARM `ZONE_NORMAL` lowmem headroom (`min_free_kbytes=32768`, `watermark_scale_factor=100`) and `LowFree`-aware memory reclamation, live playback stays shielded from OOM panics; stock kernel/audio IRQs remain untouched (`#298`, never interfering with CPU 3 Audio I2S DMA).
- **Internal 2.5" SATA SSD, USB/SD queue & low-latency network tuning**: Strictly verifies PRIME 4+'s internal bay (`ff500000.usb` port `1-1.4` + JMS578 `152d:0578` + `removable=0`) before enabling SQLite `mmap_size` (external drives never use `mmap`); applies `add_random=0`, `rq_affinity=2`, and non-rotational flash BFQ `low_latency=1` / `slice_idle=0` (`rotational=0` only, spinning HDDs untouched), plus low-latency Pro DJ Link / streaming sysctls (`fq_codel`, `tcp_fastopen=3`, `tcp_slow_start_after_idle=0`, `tcp_mtu_probing=1`, `netdev_max_backlog=4096`).

### 2. 26-Key Chinese Pinyin IME & Native-Keyboard Pinyin Initial Search
- **Bottom-bar 1-tap 26-key Chinese Pinyin IME**: Hijacks Engine OS's `Keyboard.qml` with a **Native Keyboard ↔ 26-Key Chinese IME** switcher docked right at the **bottom of the keyboard** (no Settings trip needed; password fields strictly force the native keyboard and hide the bottom bar):
  - **Full Pinyin, Sentence Composition, Shorthand & Mixed Pinyin**: Backed by a 74k+ Simplified Chinese & DJ booth lexicon (`电音`, `抖音`, `热搜`, `独家`, `车载`, `热歌`, `舞曲`, `原乡鼓`, `越南鼓`, `司凤`, `串烧`, `慢摇`, etc.) supporting initial shorthand (`yng` → `越南鼓`, `yxg` → `原乡鼓`, `dyrg` → `抖音热歌`, `zjl` → `周杰伦`) and mixed input.
  - **Next-Word Prediction & Frequency-Weighted User Memory**: Predicts follow-up words immediately after selection and persistently remembers user selection frequencies & custom multi-segment phrases in `/data/enginex/state/ime-user-dict.json` — frequently chosen phrases automatically promote to the front of the candidate bar across reboots.
  - **Typo Correction & Toggleable Fuzzy Pinyin**: Handles adjacent transposition, QWERTY neighbor typos, and extra/missing letters (with live `nihoa → nihao` hint), plus all 12 Mandarin fuzzy pairs (`zh↔z`, `ch↔c`, `sh↔s`, `n↔l`, `f↔h`, `r↔l`, `in↔ing`, `en↔eng`, `an↔ang`, `ian↔iang`, `uan↔uang`, `v↔u`), toggleable directly on the keyboard bar, Deck Settings, and Web Console.
- **Native-Keyboard Chinese Track Pinyin Initial Search**: Registers a zero-allocation, zero-RT-overhead Unihan + polyphone Pinyin matcher inside Engine OS's SQLite `LIKE` function (switchable via `pinyin-search`) and OmniSource search — typing initials, full pinyin, mixed queries, or fuzzy pinyin (`yng`, `yxg`, `zjl qhc`, `yyj`/`ylj`) on the **stock native keyboard** instantly finds Chinese tracks across internal SATA, USB, SD, Rekordbox, OneLibrary, and Offline Library.

### 3. DreamSkin 2.0 DIY Engine, Auto Dual-Color WCAG Guard & Custom Boot Animations
- **DreamSkin 2.0 Multi-Scene DIY + Smoked-Glass Native UI (via Native Engine 5.4.0 `EngineOS.UI.Style`)**: Goes far beyond single wallpapers — supports **independent artwork per scene (`Main / 4-Deck`, `Track Browser`, `Control Center`)**, **5 atmospheric scrim modes** (`balanced`, `cinema`, `neon-top`, `duotone`, `clear`), **edge vignette**, **dual-tone ambient aurora wash**, **SearchBox & glass rim border glow**, **draggable transparent PNG/WebP DJ Logo sticker** (`X/Y/Scale/Opacity`), **custom DJ Booth Signature Tag pill**, and **4-Deck + 3-band RGB waveform color recipes**. Ships with **4 curated original artwork DreamSkins** (`Gothic Void`, `Cyber Booth`, `Aurora Nebula`, `Sakura Midnight`) + **1-Click `Denon Stock` restore** + **`DreamSkin Studio 2.0` (`Custom`)**:
  - **Automatic Wallpaper Dual-Color Extraction + WCAG 2.1 Anti-Collision & Inverse-Color Engine (Go Backend + Online Studio)**: Uploading or dropping any JPG/PNG/WebP runs 36-sector HSV chromatic clustering to extract **Primary Accent (`Accent 1`) + Hue-Separated Secondary Accent (`Accent 2`, ΔHue ≥ 32°)** (with harmonious split-complementary synthesis for monochrome images). Simultaneously measures global, top-bar zone (top 18%), and 90th-percentile peak luminance to balance smoked glass over bright skies and protect focus tints against muddy olive-yellow shifts or dark double-alpha filter bricks, enforcing **WCAG 2.1 contrast** (primary text ≥ 7.0:1 AAA, muted text ≥ 4.8:1, both accents ≥ 4.5:1) and **automatic inverse ink** (`fontInverted02Color`, `activePadFontColor`, and 26-key Chinese IME Enter key automatically flip between `#090b12` obsidian ink and `#ffffff` crisp white for ≥ 6.2:1 legibility).
  - Switch live from on-deck `Settings → Device` or the `:8080` Web Console with zero reboot, zero heavy per-frame blur shaders, and zero RT audio overhead; the 26-key Chinese Pinyin IME automatically harmonizes with the active DreamSkin and inverse-ink token, and localized UI keeps pro DJ proper nouns (`Stems`, `Output EQ`, `Main`/`Booth`/`Zone`, `Key`, `Loop`, `Hot Cue`).
  - **DreamSkin Studio 2.0 (`http://<deck-ip>:8080/skin-editor`)**: Features a **pixel-faithful 1:1 PRIME 4+ Engine OS 5.4.0 1280×800 5-view live bezel mirror** (`Browser / Search`, `4-Deck Waves`, `Control Center`, `Output EQ`, `26-Key IME`) paired with a **4-tab segmented DIY inspector** (`Scenes`, `FX & Sticker`, `Colors & Decks`, `50 Tokens`). Drag directly on the screen to pan artwork focal point or move your DJ Logo sticker, run 1-click Dual-Tone + WCAG Guard, inspect live WCAG telemetry, hold to compare Stock, undo/redo, manage persistent on-deck skins (`/data/enginex/ui/skins/`), and share SHA-256-verified **`.dreamskin.zip` (`enginex-dreamskin-v2` multi-scene format, backwards-compatible with v1)** packs.
- **Custom 60fps Boot Animations**: Enhances `SplashScreen.qml` while keeping stock safety confirmations and safe-mode fallback intact (zero-warning 0ms cold boot via `boot-splash-config.qml` + loopback API):
  - **4 upgraded 60fps multi-layer built-in presets** (`Stock`, `Cyber Pulse`: sweep scanline + 7-bar spectrum + orbital rings; `Vinyl Spin`: specular grooves + animated tonearm + strobe dots; `Minimal Dark`: breathing aurora glow + shimmer beam) plus **custom animated GIF / animated WebP / PNG / JPG upload** (≤ 12 MiB, hardware-decoded via stock Qt `libqgif.so`/`libqwebp.so`, automatic stock fallback on missing/corrupt files).
  - One-tap **Live On-Deck Boot Preview** right from the Web Console or DreamSkin Studio without rebooting.

### 4. StageLinQ Enhancements, Auto-BBR & Low-Latency Network Stack
- **StageLinQ Passive Observer, Cross-Interface Bridge & Wake Ping**:
  - Passively monitors UDP `51337` (`SO_REUSEADDR`/`SO_REUSEPORT`, zero conflict with stock StageLinQ) and displays all live LAN StageLinQ peers (SoundSwitch, Resolume, Engine DJ, peer decks) with software, version, IP, port, and self-announcement health in the Web Console.
  - Optional **StageLinQ Cross-Interface Discovery Bridge** (`stagelinq_relay`, opt-in toggle on-deck & in Web Console) relays `airD` discovery beacons across `eth0`/`wlan0` subnets with strict 1.5s loop-prevention deduplication, plus 1-tap **Ping StageLinQ** and **Optimize Network & Routes Now**.
  - Enforces loose reverse-path filtering (`rp_filter=2`) alongside `arp_announce=2`/`arp_ignore=1` and `igmp_max_memberships=64` so dual-homed StageLinQ / Pro DJ Link / Ableton Link traffic never drops.
- **Auto-BBR Probing & Low-Bufferbloat TCP Stack**:
  - Probes `/proc/sys/net/ipv4/tcp_available_congestion_control` at boot and automatically enables `fq` + `bbr` whenever a kernel ships `tcp_bbr`. On the **stock signed LoadPin 5.4.0 kernel** (which compiles in `tcp_cubic` only and rejects unsigned out-of-tree modules), automatically applies BBR-grade low-bufferbloat tuning on `fq_codel` + `cubic` (`tcp_notsent_lowat=16384`, `tcp_autocorking=0`, `rmem/wmem_default=262144`, `tcp_fastopen=3`, `tcp_slow_start_after_idle=0`, SACK/keepalive) and transparently displays active congestion status in the Web Console.

### 5. Hardware PWM Fan Management & Pad LED Brightness Fix
- **Hardware-safe PWM fan control**:
  - Supports `auto` (stock thermal governor), `cool`, `quiet`, and `max` modes on-deck and in the Web Console, with live SoC temperature and fan state telemetry.
  - **Fail-safe thermal guard**: Never disables kernel `thermal_zone*/mode`; automatically fails safe to stock `step_wise` + max cooling state on sensor read errors, and restores stock thermal control on `auto`, shutdown, safe-mode, or uninstall.
- **Pad LED brightness fix**: Fixes broken pad brightness control with startup sync, lock-free updates, and a smooth 10%–100% brightness curve.

### 6. Playback-Aware Auto-GC, Auto Dynamic Scheduling & Stutter Elimination
- **Auto Dynamic Scheduling (`auto_sched`, ON by default)**: Automatically tracks library import/download load, deck playback, and SoC temperature under `balanced`, switching seamlessly across `boost` (fast loads), `active` (live playback priority with background `CPUQuota=30%`), `idle` (`75%`), and `thermal` (`≥82°C` pullback), with live tier + quota telemetry on-deck and in the Web Console.
- **Stutter & jitter elimination**: Clears stock low `vm.dirty_background_bytes=51200`/`vm.dirty_bytes`, isolates SQLite boot prewarming onto CPU 2 (away from CPU 3 Audio IRQ) with audio-busy chunk pacing, and skips redundant `GlobalAssignmentConfig` translator polling.
- **Fail-closed memory reclamation**: One-tap Web Console memory reclaim plus opt-in `auto_gc`, monitoring `MemAvailable` and `LowFree` while consulting `/run/enginex/audio-activity` so `drop_caches` and SD rebind never interrupt active playback.

### 7. Expanded Pioneer DJM/rekordbox FX, Color FX & Pioneer Key Shift Pads
- **5 new Pioneer DJM / rekordbox real-time DSP effects (zero-alloc, lock-free, zero-`libm`)**:
  - **Beat FX (FX1/FX2 selector + hardware FX OLED mini-screens)**: Adds **`Crush (PX)`**, **`Low Cut Echo (PX)`** (with 10–4000 ms millisecond delay mode), **`Mobius Saw (PX)`** (4-octave Shepard-Risset endless sawtooth), and **`Pitch (PX)`** (dual-head smoothstep granular shifter, `-12..+12` semitones) alongside `Spiral`, `Pitch Echo`, `Slip Roll`, `Dub Echo`, `Space`, and `Jet Flanger` (10 Pioneer Beat FX total).
  - **Sound Color FX (bipolar channel knobs + 4-button matrix)**: Unlocks **`Jet`**, **`Crush`**, **`Low Cut Echo`** (post-fader ring-down tail), **`Mobius Saw`**, and **`Pitch`** (11 Pioneer Color FX styles total) in the Control Center popup, 4-button matrix, and Web Console.
- **Pioneer-style Key Shift Pads (`Shift + HOT CUE`, on-screen editable Hot Cue)**:
  - Pressing **`Shift + HOT CUE`** toggles Key Shift mode per deck (enabled by default, configurable in Settings). Pads 1–8 shift semitones (`Mid -3..+4` / `Down -7..0` / `Up 0..+7`, stepped via `Parameter ◄/►` or touch), enable `KeyLock`, and trigger the designated Hot Cue (default `Cue 1`, skipped safely when unset).
  - **On-screen Key Shift Strip & Cue Selector**: Displays live semitone offset & key, an inline **`[Cue N ▾]`** 9-tile picker (`Key Only` / `Cue 1–8` with set-cue highlights), bank arrows, `Key 0` reset, `Done` exit, and touch-clickable semitone pads right inside `Pads.qml`.
- **Intuitive Color FX & Pad refinements**: Rounded Control Center `Color FX` tile supporting **single-tap ON/OFF**, **4-button Color FX matrix** (`cfx_slots`, `SHIFT + Sweep FX Button` cycle), layer-switch Beat Jump preservation, and Hot Cue Loop LED fixes.

### 8. China GitHub Acceleration, Domestic NTP Takeover & Fork OTA
- **GH-Proxy China GitHub Accelerator**: Implements [GH-Proxy](https://gh-proxy.com/docs/github-accelerator) acceleration (`https://gh-proxy.org/<original_https_url>`) for mainland China IP devices (with parallel GeoIP probing & timezone fallback) across OTA updates, `SHA256SUMS.txt`, installer downloads, and tunnel binaries. Automatically falls back to direct GitHub on non-200 responses, empty/`{}`/HTML bodies, or failed SHA-256/Ed25519 verification; configurable via `auto` / `gh-proxy` / `off`.
- **Domestic China NTP takeover**: Prioritizes multiple mainland China NTP servers (`ntp.aliyun.com`, `ntp1.aliyun.com`, `ntp.tencent.com`, `ntp.ntsc.ac.cn`, `cn.ntp.org.cn`, `ntp.tuna.tsinghua.edu.cn`) with `FallbackNTP=time.apple.com`, restoring stock NTP settings automatically in safe-mode or on uninstall.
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
| **Three full codebase review rounds** | Audited across Go, C RT/NEON DSP, QML, systemd/boot guard scripts, and packer pipelines, verified with `-race`, ASan/UBSan/TSan, RT callback checks (`banned=0`), and real Engine 5.4.0 QRC regression suites. |

---

<a id="install"></a>

## Install & Update (PRIME 4+)

### Download Artifacts
Grab the latest PRIME 4+ build from **[Releases](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases)** or **[GitHub Actions](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml)**:
- `PRIME4PLUS-<version>-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` (unified USB / OTA package)
- `PRIME4PLUS-<version>-EngineX-OS-Data-Bundle.tar.gz` (data bundle archive)
- `EngineX-Installer-<version>-<platform>` (Windows, macOS Intel/Apple Silicon, Linux)
- `SHA256SUMS.txt` & `SHA256SUMS.txt.sig` (SHA-256 verification manifest & Ed25519 release signature)

### Steps
1. **Prerequisite**: Ensure your PRIME 4+ is running official **Engine OS 5.4.0**.
2. **First-time install / migrating from upstream**: Keep your PRIME 4+ on the same LAN as your computer (or connect via USB-B in Firmware Update Mode) and run `EngineX-Installer` from this repository — it automatically verifies the Ed25519 release signature and installs/upgrades EngineX OS (preserves music and libraries).
3. **Future updates**:
   - **On-deck OTA**. Open Settings → About / Update on the PRIME 4+ and confirm the version there. The Web Console shows update status.
   - **USB update**: Copy `PRIME4PLUS-*-Update.img` to the root of a USB drive and trigger update via `Settings → Update → Reboot` or the installer.

---

<a id="recovery"></a>

## Safe Mode & Stock Restore

- **Automatic Safe Mode**: `engine-ui-guard` automatically falls back to **stock Engine OS** (restoring stock fan governor and NTP settings) after three failed boots, startup hangs, or `/data` ENOSPC exhaustion.
- **Restore Stock**: Uninstall cleanly from the Web Console / `EngineX-Installer`, or flash the official Denon DJ `PRIME4PLUS-5.4.0-Update.img` at any time.

---

<a id="build"></a>

## Build from Source & GitHub Actions CI

Automated CI/CD lives in [`.github/workflows/build-prime4plus.yml`](./.github/workflows/build-prime4plus.yml) and runs full verification plus PRIME 4+ firmware/installer packaging on pushes to `main`, `v*` tags, and manual dispatches.

To build locally on Ubuntu 24.04 (with `gcc-arm-linux-gnueabihf`, `g++-arm-linux-gnueabihf`, `qemu-user`, `e2fsprogs`, `cmake`, `meson`, `ninja-build`, `zlib1g-dev:armhf`, `libbz2-dev:armhf`, and Go 1.26+):

```sh
sh tools/az01-packer/build-prime4plus.sh \
  --build-fs-helpers \
  --require-aacenc \
  --out out/prime4plus

sh tools/az01-packer/check-release-manifest.sh --prime4plus out/prime4plus
```

---

<a id="credits"></a>

## Credits & Disclaimer

- All credit for the EngineX OS architecture and core features goes to **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** and its contributors.
- Chinese Unihan Pinyin and phrase lexicon data are derived from **[mozillazg/pinyin-data](https://github.com/mozillazg/pinyin-data)** (MIT) and **[rime-pinyin-simp / AOSP PinyinIME](https://github.com/rime/rime-pinyin-simp)** (Apache-2.0).
- This is an unofficial open-source community project not affiliated with Denon DJ or inMusic Brands. Always back up your music library and databases before flashing.
