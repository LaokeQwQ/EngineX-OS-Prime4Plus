# EngineX OS 5.4.0.2

Built on **official Engine OS 5.4.0** across all 16 Denon DJ, Numark, and Rane standalone units, licensed under **GPL-3.0-or-later** (with a Section 7 exception for Engine-side hooks).

> **Upgrading from EngineX OS 5.4.0.1 / 5.3.0.x**: Connect to Wi-Fi or Ethernet and tap **Settings → About / Update → Update** (music, library, and settings are kept).

---

## What's New in 5.4.0.2

### Core Engines & Analysis
- **Audio Offset Engine (`pkg/offsetengine`)**: Routes all Rekordbox-to-Engine audio offsets through measured timeline rules — fixes Fraunhofer VBRI MP3 decoding offsets (+1152 samples / 26 ms), M4A files with `udta`/`iTunSMPB` before the sound `trak`, and MP3s with junk bytes before the first frame to match stock Engine resync behavior, with rules-pinned `rbstate` migration so imported sticks re-stage once cleanly.
- **Experimental compact `v2s2` neural beatgrid model (`v2s2.ebgw`, 566 KB, opt-in and off by default)**: Ships a small pure-Go model trained with a Beat This!-inspired recipe. It is not upstream Beat This!, remains experimental pending clean held-out validation because some validation data overlapped training data, and does not include BeatGridX solver, breakdown, or meter improvements. It includes 32-bit ARM overflow-safe bounds checks and WebUI/EngineDB beatgrid audit and repair support.
- **Rekordbox Cue vs. Memory Loop Write-Back & ANLZ Safety (#381)**: Separates Hot Cue, Memory Cue, and Memory Loop deletion semantics on write-back and safely refreshes ANLZ-only Rekordbox exports without clobbering user edits.
- **Pro DJ Link Interoperability**: Exports `PWAV`/`PWV4`/`PWV6` overview waveforms in ANLZ, emits CDJ-3000 compatible browse rows & analysis blobs, answers empty menu setup requests, handles sync control packets, and parses Rekordbox `exportExt.pdb` MyTag & track/palette colors.

### Console, Workflows & Streaming
- **Remote Playback History & Prepare List (#268)**: Adds bounded per-source (`local` vs. `prolink`) playback history logging, crash-safe flush/close, and validated Prepare list deck loading in the Web Console (`/v1/enginex/history`, `/v1/enginex/prepare/load`).
- **Progressive Apple Music Streaming (#362)**: Streams Apple Music downloads progressively while decoding instead of blocking until full-track decode completes, with unified locked flight/cache handling.
- **Beatport Playlist Priority & `[Chart] ` Prefix (#384)**: Skips fallback charts when the user has personal playlists and labels chart lists with `[Chart] `.
- **TIDAL Pairing Hardening (#371)**: Normalizes TIDAL direct pairing codes cleanly for 5-character login sites.
- **Nested SMB NAS Shares (PR #386)**: Walks nested SMB folders up to depth 4 while filtering symlinks and NAS housekeeping folders.

### Deck UI, Audio, FX & Hardware Fixes
- **Engine 5.4.0 Layer-Switch Stutter Fix**: Keeps `Deck.qml` `layer.enabled: false` while preserving dimming opacity, eliminating offscreen FBO/scenegraph (`QQuickShaderEffectSource` / `Stems30x30`) rebuild stutters when toggling layers on 2-deck and 4-deck layouts.
- **Official Engine Stems Default, Live Switching & AZ04 UI Restoration (#427, #430, #432)**: Sets `Stems Processing` to `Official (Engine)` by default after installation, allows live switching (`Official`, `Auto`, `LAN Computer`, `Server`, `On Deck`) across all 16 models without restarting Engine, restores `stems_target` on boot and enables EngineX Stems UI on `PRIME 4 G2` / `SYSTEM ONE` (`AZ04`) whenever an EngineX backend is selected, and fixes Apple Silicon PyTorch/MLX HTDemucs shift windowing.
- **Color FX `Per Sweep FX` (#420, PR #429)**: Assign independent Pioneer-style Color FX styles per hardware Sweep FX button per channel with click-free mid-turn crossfading.
- **PRIME 4 + Dual SC5000 4-Deck Lane Mapping (#433)**: Console decks can borrow empty standalone peer lanes so all 4 decks map cleanly without clobbering active SC5000 lanes.
- **Beatgrid Editing Overdraw Fix (#358)**: Hides occluded performance views during beatgrid editing and debounces shadow beatgrid refreshes to prevent frame drops.
- **Short-Fader Fine Tempo Mode (#426, PR #428) & Mixstream FX/UI Fixes (#422, #424, #425)**: Adds `Fine Tempo Mode` & `Fine Tempo Range` on Mixstream decks (4-locale UI + Mixstream-only WebUI/Settings Copy), initializes Mixstream (`NH08`/`NH08S`/`NH10`) Beat FX `Amount` to 50% and preserves it across effect changes (#424), aligns the Beat Jump popover to `Overlay.overlay` (#422), and shrinks NH10 Cue Countdown so pitch % fits cleanly at 100% zoom (#425).
- **Bluetooth Jog Recovery (#339) & Low-Rate SBC Anti-Aliasing (#403, PR #411)**: Restores jog wheel rotation after Bluetooth audio on NH10 Deck 2 and applies an RT-safe anti-aliasing low-pass filter on 16/32 kHz Bluetooth SBC output.
- **Opt-In Hot Cue Parameter Arrows Stems (#383) & Pad Mode Return (#413)**: Adds opt-in Hot Cue Parameter Arrows for Acapella/Instrumental Stems on Parameter-button boards and returns to stock pad mode on first press after a custom pad mode (#413).
- **All-in-One Mic in Live Stream (#390)**: Captures mic audio in `/live.wav` via lock-free internal Master bus capture on all-in-ones (excluding packed `JP21` `AUX|MIC2`).
- **SC LIVE 4 StageLinQ over WLAN / Timeout, Remote Load Hints & 5.4.0 Offline Streaming Fix (PRs #367, #368, #388, #389)**: Adds `stagelinq-wlan`, configurable `stagelinq-timeout`, waveform Remote Load transition hints, and stops Engine 5.4.0's Offline Streaming source from being counted as a second removable drive.
- **SC6000 Touchscreen Retry (PR #385), Gen-2 Base-Upgrade Recovery (#396, #398) & Upgrade Cache Cleanup (#421)**: Retries failed SC6000 I2C touchscreen probes once (bounded 8 s timeout); makes Gen-2 1-click official `5.4.0` upgrades recoverable across check/flash/boot boundaries; and purges stale QML cache, runtime markers, and old mod overlays on upgrade.
- **Reliability & Mod Ecosystem (#254, #399–#402, #412, #419)**: Fixes single-anchor beatgrids & OneLibrary FastCues (#419), adds saved beatgrid cue countdown (#412), hardens Wi-Fi Drop concurrent filenames & 256 MiB destination free-space reserves (#399, #400), publishes Mod QML backups atomically (#401), keeps the newest PRIME 4 FX intent (#402), fixes `RMZ2` portrait Control Center/login clipping, localizes `enginex-relay` QR auth pages, updates USB MIDI Controller Mapper to v1.2.0 (#254), and introduces the optional **`usb-4ch-mixer`** Official Mod + RT-safe 4-channel Engine SHM tap (`tap4.h`) for Pioneer DJM-450 USB 4-track mode `102` (all official Mod archives rebuilt deterministically under `GPL-3.0-or-later`).

---

## How to Install & Update

- **Already running EngineX OS (all 16 models, including all 8 Gen-2 units)**: Connect to Wi-Fi or Ethernet and tap `Settings → About / Update → Update` (music, library, and settings are kept).
- **First-time install on a 1st-gen unit** (`SC5000`, `SC5000M`, `SC6000`, `SC6000M`, `PRIME 4`, `PRIME 2`, `PRIME GO`, `Mixstream Pro`): Copy your model's `*-Update.img` unrenamed to the root of a FAT32/exFAT USB drive and select it in `Settings → About / Update → Firmware Update Mode → Options`.
- **First-time install on a stock 2nd-gen unit** (`SC LIVE 4`, `SC LIVE 2`, `PRIME 4+`, `PRIME GO+`, `Mixstream Pro+`, `Mixstream Pro Go`, `PRIME 4 G2`, `SYSTEM ONE`): Update to official Engine OS `5.4.0+` first, back up internal data, and run `EngineX-Installer-5.4.0.2-*`.
- **Restoring stock official Engine OS**: Boot `5.4.0.2` once, shut down normally, then run `Restore-Official-Firmware.*` (`enginex-installer --restore-stock`).

---

## Verification Summary

- Build commit: `a4e70f7e11b642c1acac6c24f63091e4864cd34f`
- Full Go test suite (`go test -race -count=1 ./...`): **58/58 packages PASS**
- ARM QRC / packer suite (`tools/az01-packer` against real `5.4.0/qrc`): **866/866 PASS** (`0 FAIL`, `5 skipped`)
- Rootfs overlay suite (`tests/test_rootfs_overlay.sh`): **48/48 PASS**
- ARM64 + native ARM32 EL0 C hook, DSP & sanitizer tests (`tap4_hook`, `color_fx_hook`, `rt_budget`, `rt_callback` 0 banned/0 misses, `bt_out`, `dsp_smooth` `-O2`/ASan/UBSan/TSan, etc.): **100% PASS**
- Gen-2 `5.4.0` bootstraps (`SCLIVE4` 33 edits, `PRIME4PLUS` `JC11S` 33 edits + fscrypt/mkfs, `PRIME4G2` `AZ04` 28 edits + `SYSTEMONE` preload): **3/3 PASS**
- Mandatory 3-board `release-gate.sh` (`5.4.0.1 → 5.4.0.2`): `SC5000` **`200 PASS / 0 FAIL`**, `SC6000` **`200 PASS / 0 FAIL`**, `PRIME4` **`200 PASS / 0 FAIL`** (**`600/600 PASS`**)
- Boot splash verification: all 3 Gen-1 decoded splashes + all 4 Gen-2 UI pack `SplashScreen.png` files match `docs/assets/boot-splash-enginex.png` (`e38b9f5b55ef6489f9c10613d554ec965c646e8423244fb43afc2c843e75eaaa`) byte-for-byte.
- Signature: `SHA256SUMS.txt` signed with Ed25519 release key (`SHA256SUMS.txt.sig`) and verified via `enginex-sign --verify --tag v5.4.0.2`.

---

## SHA-256 Checksums (20 Release Artifacts + `RELEASE-TAG.txt`)

`SHA256SUMS.txt`, `SHA256SUMS.txt.sig`, and `RELEASE-TAG.txt` are uploaded alongside the 20 release artifacts below (**23 files total**).

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.2-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `b45c80cb39135252d6df7f5b61247536789822ce79ccd8d20b040c10c0b3cad9` |
| `MIXSTREAMPROGO-5.4.0.2-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `4759e43c18f107d9e015b23517bcc3781a1a8fde209a83105a3a15125b00a09b` |
| `MIXSTREAMPROPLUS-5.4.0.2-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `0ef14d17afe8f0442dbdbf3298c1a65eabc352d9bf042fb824d67aca02a8a813` |
| `PRIME2-5.4.0.2-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `b45c80cb39135252d6df7f5b61247536789822ce79ccd8d20b040c10c0b3cad9` |
| `PRIME4-5.4.0.2-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `b45c80cb39135252d6df7f5b61247536789822ce79ccd8d20b040c10c0b3cad9` |
| `PRIME4G2-5.4.0.2-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `0f0afd51faa3bb90e08694e294ad71cfc903c335840bb7ba1d42d7a9088f7a15` |
| `PRIME4PLUS-5.4.0.2-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `fca418a3dca09a0a79e8dfd61241a14ed66b2f5f63de99aa59383afaf9d87d72` |
| `PRIMEGO-5.4.0.2-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `cb60b7624f0c522b1f116d532df861a95c439b36991f41a84d6b074fd93bc7a4` |
| `PRIMEGOPLUS-5.4.0.2-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `4ee6bba31e0b46d59e4a0a5c21ec9d7a7af1cef192401e48ab49e839d2761970` |
| `SC5000-5.4.0.2-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `cb60b7624f0c522b1f116d532df861a95c439b36991f41a84d6b074fd93bc7a4` |
| `SC5000M-5.4.0.2-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `cb60b7624f0c522b1f116d532df861a95c439b36991f41a84d6b074fd93bc7a4` |
| `SC6000-5.4.0.2-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `0a7c9f2daa25935fb024509f54a0cb292074ee30892098f1ec6460eeb80a284b` |
| `SC6000M-5.4.0.2-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `0a7c9f2daa25935fb024509f54a0cb292074ee30892098f1ec6460eeb80a284b` |
| `SCLIVE2-5.4.0.2-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `d94143d12705e8e52fb921d87be969886a56a8670e682124103ffd9012ec60a6` |
| `SCLIVE4-5.4.0.2-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `e6de5322c1aac09f50892608f6a25b8ce3153be81b46e0bf3e3c833b32ad5a65` |
| `SYSTEMONE-5.4.0.2-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `1fcf408ec3de9363fdedfe55e5e70526635914ea6b4c09ad3db4c35ab05b3363` |
| `EngineX-Installer-5.4.0.2-linux-amd64.tar.gz` | `b425fdbd909b00767743ae27c12bcc7aa532613e8f35e03e67a58a617d8c1588` |
| `EngineX-Installer-5.4.0.2-macos-amd64.zip` | `39baa1216b87309fa8a7cd56cd513f45c35d140311bcc479e43402e49b0c2291` |
| `EngineX-Installer-5.4.0.2-macos-arm64.zip` | `4c2ba33eca7c7a547fb383ccd48e62ed9b06998f9fea374c79d9f40859319d9c` |
| `EngineX-Installer-5.4.0.2-windows-amd64.zip` | `c83929a157bf509848727f0d5ac89e80777192e0cd707c2e394b2689dffe7b71` |
| `RELEASE-TAG.txt` | `4437ffb9654eb20d36ca9c7e44d156564b0df82717783c3f130170cba54b4ee9` |
