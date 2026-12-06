<div align="center">

# EngineX OS — Denon DJ PRIME 4+ Edition

<p>
  <a href="./README.md"><img src="https://img.shields.io/badge/%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-30363d?style=for-the-badge" alt="简体中文"></a>
  <a href="./README.en.md"><img src="https://img.shields.io/badge/English-00e676?style=for-the-badge" alt="English"></a>
</p>

<p>
  <a href="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml"><img src="https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/actions/workflows/build-prime4plus.yml/badge.svg" alt="Build PRIME 4+"></a>
  <img src="https://img.shields.io/badge/Target-Denon%20DJ%20PRIME%204%2B%20(JC11S)-00b0ff?style=flat-square" alt="Denon DJ PRIME 4+ (JC11S)">
  <img src="https://img.shields.io/badge/Base-Engine%20OS%205.4.0%20%2F%20EngineX%205.4.0.1-1f6feb?style=flat-square" alt="Engine OS 5.4.0">
  <a href="https://github.com/Cd1s/EngineX-OS"><img src="https://img.shields.io/badge/Upstream-Cd1s%2FEngineX--OS-2ea043?style=flat-square" alt="Upstream Cd1s/EngineX-OS"></a>
</p>

**[简体中文](./README.md)** · **[English](./README.en.md)**

**[Highlights](#features)** · **[Bug Fixes](#fixes)** · **[Install & OTA](#install)** · **[Safe Mode & Restore](#recovery)** · **[Build from Source](#build)** · **[Credits](#credits)**

</div>

---

> **Upstream Project Reference**  
> This repository is a **dedicated Denon DJ PRIME 4+ (`inmusic,jc11s` / `PRIME4PLUS`) fork** of **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** (synced to EngineX OS `5.4.0.1` on official Engine OS `5.4.0`).  
> For complete documentation of upstream EngineX OS core features (4-Part Stems, 7 streaming services & Offline Library, Rekordbox USB direct bridge & Pro DJ Link, WebDAV/NAS, `:8080` Web Console, 4-language UI, 21 real-time DSP guards, etc.), please refer to the upstream repository **[Cd1s/EngineX-OS](https://github.com/Cd1s/EngineX-OS)** and user guide **[enginexdj.com](https://enginexdj.com)**.
>
> **⚠️ Denon DJ PRIME 4+ (`JC11S`, 32-bit ARMv7 / RK3288) ONLY**: Non-PRIME 4+ model overrides and multi-model packaging targets have been pruned. Do not flash artifacts from this repository onto other hardware.

---

<a id="features"></a>

## PRIME 4+ Exclusive Enhancements

### 1. JC11S Hardware Specialization & Real-Time Audio Safety
- **Single-model slimming & Cortex-A17 tuning**: Prunes standalone-player, 2-deck, Mixstream, 64-bit AZ04, and battery-model-only paths. Native C audio hooks and DSP paths are built specifically for RK3288 quad-core Cortex-A17 (`NEON + VFPv4`, 2 GB RAM, 10.1" 1280×800 4-deck console).
- **CPU 2 background isolation & stock IRQ preservation**: Background EngineX daemons run isolated on **CPU 2**, keeping stock kernel/audio IRQs untouched (`#298`, never interfering with CPU 3 Audio I2S DMA), alongside `LimitCORE=0` and volatile journald logging.
- **Internal 2.5" SATA bay SQLite `mmap` allowlist**: Strictly verifies PRIME 4+'s internal bay (`ff500000.usb` port `1-1.4` AND JMS578 `152d:0578` AND `removable=0`) before enabling SQLite `mmap_size`, keeping external USB drives completely free of hot-unplug `SIGBUS` risks.

### 2. Hardware PWM Fan Management & Pad LED Brightness Fix
- **Hardware-safe PWM fan control**:
  - Supports `auto` (stock thermal governor), `cool`, `quiet`, and `max` modes on-deck and in the Web Console, with live SoC temperature and fan state telemetry.
  - **Fail-safe thermal guard**: Never disables kernel `thermal_zone*/mode`; automatically fails safe to stock `step_wise` + max cooling state on sensor read errors, and restores stock thermal control on `auto`, shutdown, safe-mode, or uninstall.
- **Pad LED brightness fix**: Fixes broken pad brightness control with startup sync, lock-free updates, and a smooth 10%–100% brightness curve.

### 3. Playback-Aware Auto-GC, Memory Reclamation & RK3288 Performance Profiles
- **Performance scheduling**: Selectable `balanced`, `performance` (with >82°C thermal hysteresis pullback), and `cool` profiles.
- **Fail-closed memory reclamation**: One-tap Web Console memory reclaim plus opt-in `auto_gc` (off by default). Both `drop_caches` and SD high-speed rebind consult a lock-free C real-time audio activity heartbeat (`/run/enginex/audio-activity`) and **fail closed** whenever playback is active or unknown — zero audio xrun impact.

### 4. Color FX UX Overhaul & Controller Mapping Polish
- **Intuitive Color FX control**:
  - Rounded Control Center `Color FX` tile supporting **single-tap ON/OFF** while remembering the last selected style/matrix.
  - **4-button DJM-style Color FX matrix** (`cfx_slots`) allowing independent per-button Color FX assignments and `SHIFT + Sweep FX Button` hardware quick-cycling.
- **Pad & layer mapping refinements**: Fixes first layer-switch Beat Jump cancellation (`PadModeSelect.qml`) and aligns Hot Cue Loop pad/LED indicators.

### 5. China GitHub Acceleration, Domestic NTP Takeover & Fork OTA
- **GH-Proxy China GitHub Accelerator**: Implements [GH-Proxy](https://gh-proxy.com/docs/github-accelerator) acceleration (`https://gh-proxy.org/<original_https_url>`) for mainland China IP devices (with timezone fallback and singleflight detection) across OTA updates, `SHA256SUMS.txt`, installer downloads, and tunnel binaries. Automatically falls back to direct GitHub on non-200 responses, empty/HTML bodies, or failed SHA-256/Ed25519 verification; configurable via `auto` / `gh-proxy` / `off`.
- **Domestic China NTP takeover**: Prioritizes multiple mainland China NTP servers (`ntp.aliyun.com`, `ntp1.aliyun.com`, `ntp.tencent.com`, `ntp.ntsc.ac.cn`, `cn.ntp.org.cn`, `ntp.tuna.tsinghua.edu.cn`) with `FallbackNTP=time.apple.com`, restoring stock NTP settings automatically in safe-mode or on uninstall.
- **Repository-scoped OTA**: On-deck OTA checks and `EngineX-Installer` default to this repository (**[LaokeQwQ/EngineX-OS-Prime4Plus](https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus)**).

---

<a id="fixes"></a>

## Key Real-World Bug Fixes

| Issue | Root Cause & Fix |
| :--- | :--- |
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
- `SHA256SUMS.txt` (SHA-256 verification manifest)

### Steps
1. **Prerequisite**: Ensure your PRIME 4+ is running official **Engine OS 5.4.0**.
2. **First-time install (once)**: Connect via USB-B and run `EngineX-Installer` to unlock and install EngineX OS on PRIME 4+ (preserves music and libraries).
3. **Future updates**:
   - **On-deck OTA**: Check and install directly from `Settings → Device` or the `:8080` Web Console (fetches from this repository with automatic GH-Proxy acceleration for China IPs).
   - **USB update**: Copy `PRIME4PLUS-*-Update.img` to the root of a USB drive and trigger update from the unit or installer.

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
- This is an unofficial open-source community project not affiliated with Denon DJ or inMusic Brands. Always back up your music library and databases before flashing.
