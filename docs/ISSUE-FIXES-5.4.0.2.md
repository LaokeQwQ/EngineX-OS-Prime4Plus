# EngineX OS 5.4.0.2 Release and Issue Fix Record

- **Date**: `2026-12-07` (UTC+7)
- **Scope**: `v5.4.0.1` (`b679bda1acbc64033131e8d246d640c39a2cae5f`) → `v5.4.0.2` (build commit `a4e70f7e11b642c1acac6c24f63091e4864cd34f`)
- **Rollback point**: tag `v5.4.0.1` (`b679bda1acbc64033131e8d246d640c39a2cae5f`)
- **Artifacts**: 20 release artifacts (`16 *-Update.img` [8 Gen-1 + 8 Gen-2] + `4 EngineX-Installer-5.4.0.2-*`), plus `RELEASE-TAG.txt`, `SHA256SUMS.txt`, and `SHA256SUMS.txt.sig` (23 files total)
- **Signature**: `SHA256SUMS.txt` signed with the EngineX Ed25519 release key on the build host (`sign-release.sh`) and verified against the embedded public key via `enginex-sign --verify --tag v5.4.0.2`; no private key material is stored in this repository or evidence
- **Publication status**: Published as **official GitHub Release `v5.4.0.2` (`--latest`)** built from `a4e70f7e11b642c1acac6c24f63091e4864cd34f`. All 3 mandatory release gates (`SC5000`, `SC6000`, `PRIME4`) passed `200 PASS / 0 FAIL` each (`600/600`), 4/4 splash PNGs matched and visually verified upright displaying `5.4.0.2`, and all 3 Gen-2 `5.4.0` bootstraps (`SCLIVE4`, `PRIME4PLUS` `JC11S`, `PRIME4G2` `AZ04`) passed.

---

## 1. Change & Issue Fix Summary (`v5.4.0.1` → `v5.4.0.2`)

| Topic / Issue | Scope | Summary of Changes | Verification |
| --- | --- | --- | --- |
| **Audio Offset Engine (`pkg/offsetengine`)** | `pkg/offsetengine/`, `internal/audioheader/`, `pkg/analyzer/`, `pkg/compat/`, `pkg/enginedb/`, `pkg/webui/` | Unifies all Rekordbox-to-Engine offsets under measured timeline rules: Fraunhofer VBRI MP3 (+1152 samples), M4A `udta`-before-`trak` priming, junk-prefix MP3 resync parity, and rules-pinned `rbstate` migration (`74107a29`, `c93c7531`). | `go test -race ./pkg/offsetengine/... ./internal/audioheader/... ./pkg/analyzer/...`, Rows `586`–`589`. |
| **Embedded `Beat This!` AI Beatgrid Engine (`v2s2.ebgw`)** | `pkg/beatgrid/`, `pkg/enginedb/`, `pkg/webui/`, `cmd/beatgrid-bench/` | Embeds pure-Go `v2s2.ebgw` (`ch=64, stride=2`) neural beat/downbeat model with 32-bit ARM checked `uint64` dimension bounds (`checkedMulCount`), spectrogram/TCN forward pass, alignment, and beatgrid audit/repair (`b9f3c1ba`, `739d7b39`). | `go test -race ./pkg/beatgrid/... ./pkg/enginedb/... ./pkg/webui/...`, `GOARCH=arm go vet/build`, Row `591`. |
| **Optional `usb-4ch-mixer` Official Mod & `tap4.h` SHM Hook (DJM-450)** | `tools/ui-mod/{tap4.h,engine_ui_hook.c,test_tap4_hook.c}`, `docs/mods/src/usb-4ch-mixer/`, `pkg/webui/shadow.go`, `tools/mods/build_official_mods.py` | Lock-free 4-channel post-limiter SHM tap (`tap4.h`) + optional static Go helper (`armv7`/`arm64`) streaming 8ch 48 kHz `S24_3LE` to Pioneer DJM-450 USB mode `102` with isolated `EXQM` v1 beat metadata; all official mod metadata aligned to `GPL-3.0-or-later` (`88298caa`, `8de0a693`, `a8d9f61a`). | `test_tap4_hook` (`arm64`+`armhf`), `test_rt_callback` (0 banned/0 misses), `go test -race ./docs/mods/src/...`, `build_official_mods.py --check`, Row `585`. |
| **Remote Playback History & Prepare List (`#268`)** | `pkg/webui/`, `pkg/history/` | Adds bounded per-source (`local`/`prolink`) playback history, crash-safe flush/close without queue-full deadlock, and validated Prepare list loading in Web Console (`cfc96870`, `24fafeee`, `c1022dc5`). | `go test -race ./pkg/webui/... ./pkg/history/...`, Row `596`. |
| **Progressive Apple Music Streaming (`#362`)** | `pkg/webui/` | Streams Apple Music downloads progressively while decoding with unified locked flight/cache-hit handling (`ec4911ea`, `e1586353`, `e76b2f7f`). | `go test -race ./pkg/webui/...`, Row `595`. |
| **PRIME 4 + Dual SC5000 4-Deck Mapping (`#433`), Beatgrid Overdraw (`#358`) & AZ04 Stems UI (`#432`)** | `pkg/webui/`, `tools/ui-mod/build_packs.py` | Allows PRIME 4 console decks to borrow empty standalone peer lanes (`#433`, `9184308f`); hides occluded views during beatgrid editing (`#358`) and gates AZ04 Stems UI only when `Official (Engine)` is selected (`#432`, `5e839b1b`). | `go test -race ./pkg/webui/...`, `tools/az01-packer/test_ui_mod.py` (`866/866`), Rows `594`, `597`. |
| **Rekordbox Cue/Loop Write-Back (`#381`), Beatport Charts (`#384`), Mixstream Beat FX Amount (`#424`), BT Jog (`#339`) & Hot Cue Stem Arrows (`#383`)** | `pkg/bridge/`, `pkg/providers/`, `tools/ui-mod/build_packs.py`, `pkg/webui/` | Separates Hot Cue vs. Memory Loop deletion semantics (`#381`, `27ef90f6`); skips Beatport fallback charts when user playlists exist & prefixes `[Chart] ` (`#384`, `bf1a0772`); defaults/persists Mixstream (`NH08`/`NH08S`/`NH10`) Beat FX `Amount` (`#424`, `bf6b1dae`, `739d7b39`); restores NH10 Deck 2 jog after Bluetooth audio (`#339`) and adds opt-in Hot Cue Parameter Arrows Stems (`#383`, `642a5799`, `e1862085`). | `go test -race ./pkg/bridge/... ./pkg/providers/... ./pkg/webui/...`, `test_mixstream_fx_amount.py` (`3/3`), `test_ui_mod.py` (`866/866`), Rows `590`, `592`, `593`, `598`. |
| **Engine 5.4.0 Layer-Switch Stutter Fix** | `tools/ui-mod/build_packs.py`<br>`tools/az01-packer/{test_ui_mod.py,layer-switch-probe.qml,layer-switch-sandbox.sh}` | Root-caused 5.4.0 layer-switch stutters on the live ARM Engine binary: stock `Deck.qml` toggled `layer.enabled: deck.contentOpacity < 1` on `activeDeck` changes, triggering offscreen FBO/scenegraph allocation and rebuilding up to 324–341 proxy subtree objects (`QQuickShaderEffectSource`, loaders, `Stems30x30`) per toggle. Setting `layer.enabled: false` while preserving `DeckContent` item opacity eliminates object churn to `0` (`b9f44c9`). | `LayerSwitchDeckSceneGraphTest`, `test_ui_mod.py` (473/473 on 5.4.0 QRC), live 5.4.0 ARM `layer-switch-sandbox.sh`, Row `583`. |
| **Official Engine Stems Default, Live Switching & Apple Silicon HTDemucs (`#427`, PR `#430`)** | `internal/stemsproc/`<br>`pkg/webui/`<br>`tools/ui-mod/`<br>`tools/stems/`<br>`README*.md`, `docs/site/content.js` | Defaults `Stems Processing` to `Official (Engine)` after install (stock processor on 64-bit AZ04, `Auto` fallback on 32-bit), enables live backend switching (`Official`, `Auto`, `LAN Computer`, `Server`, `On Deck`) across all 16 models including AZ04 without restarting Engine, and fixes Apple Silicon PyTorch/MLX HTDemucs shift windowing and strict `--engine` selection (`f991949`, `71ad8e2`). | `tools/stems` (45 OK, 1 skipped), `test_az04_hook`, `test_mixstream_hook`, `test_stems_feature`, `go test -race ./internal/stemsproc/... ./pkg/webui/...`, Rows `560`–`561`. |
| **Color FX `Per Sweep FX` (`#420`, PR `#429`)** | `tools/ui-mod/{engine_ui_hook.c,build_packs.py,test_color_fx_hook.c}`<br>`pkg/webui/`<br>`README*.md`, `docs/site/content.js` | Adds `Color FX Button = Per Sweep FX` (`color_fx_slot=per_sweep`) with per-button styles (`pioneer_fx_filter`..`pioneer_fx_reverb`) per channel and click-free mid-turn crossfading (`46b1c20..7789595`, author Christian Zucchelli). | `test_color_fx_hook` (`5j` max step `0.0194`), `test_dsp_smooth` (`-O2` + ASan/UBSan + TSan), `test_rt_callback`, `test_ui_mod.py`, Row `568`. |
| **Short-Fader Fine Tempo Mode (`#426`, PR `#428`)** | `tools/ui-mod/{build_packs.py,i18n.tsv}`<br>`pkg/webui/{ui_settings,settings_copy,index.html}`<br>`tools/az01-packer/test_ui_mod.py` | Adds Fine Tempo Mode & Fine Tempo Range on short-fader Mixstream decks with 4-locale UI strings (`en`, `zh-Hans`, `zh-Hant`, `es`), WebUI `!isMixstream` hiding, and Mixstream-only Settings Copy (`96c1809`, author Lewis Dixon). | `go test -race ./pkg/webui` (`TestFineTempoModeAndRange`, `TestSettingsCopyFineTempoIsMixstreamOnly`, `TestConsoleIsFullyTranslated`), `MixstreamPadsLayoutTest`, `DeckHeaderLayoutTest`, Row `584`. |
| **Mixstream Beat Jump Popover & NH10 Cue Countdown (`#422`, `#425`)** | `tools/ui-mod/build_packs.py`<br>`tools/az01-packer/test_ui_mod.py` | Aligns Beat Jump popover to `Overlay.overlay` importing both `QtQuick.Controls 2.12` and `QtQuick.Controls.Basic` (`3454cba`), and sets `Layout.fillWidth: Config.audio.fx.hasNHFx` on `EngineX_CueCountdown` so pitch % fits cleanly at 100% zoom on NH10 (`22f8597`). | `Issue422MixstreamBeatJumpTest`, `Issue425Nh10PitchClippingTest`, Row `581`. |
| **SC LIVE 4 StageLinQ WLAN/Timeout, Remote Load Hints & 5.4.0 Offline Streaming Drive Fix (PRs `#367`, `#368`, `#388`, `#389`)** | `tools/ui-mod/{engine_ui_hook.c,build_packs.py,hook_features.h,i18n.tsv}`<br>`pkg/webui/`<br>`docs/` | Excludes Engine 5.4.0 Offline Streaming from dual-drive detection (`34a8644`), adds `stagelinq-wlan` (`0480411`) and configurable `stagelinq-timeout` (`4da8b1e`) on SC LIVE 4 (`5.4.0-sclive4`), and displays Remote Load transition hints on deck waveforms (`267b18e`, author Simon Klempert). | `test_stagelinq_wlan`, `test_stagelinq_timeout_ui.py`, `test_remote_hint_ui.py`, `go test -race ./pkg/webui`, `SCLIVE4`/`PRIME4PLUS` `5.4.0` bootstraps (`33` edits), Rows `577`–`579`. |
| **All-in-One Mic in Live Stream (`#390`) & Low-Rate Bluetooth SBC Filter (`#403`, PR `#411`)** | `tools/ui-mod/{engine_ui_hook.c,test_mic_live.c,test_bt_out.c}` | Captures mic audio in `/live.wav` via lock-free internal Master bus capture on all-in-ones (excluding packed `JP21` `AUX|MIC2`, with silence/error/stale fallback; `7038802`), and adds an RT-safe anti-aliasing low-pass filter for 16/32 kHz Bluetooth SBC output (`dd58720`). | `test_mic_live` (`-O2` + ASan/UBSan), `test_bt_out`, `test_rt_budget` (`misses=0`), `test_rt_callback` + `selftest`, Rows `573`, `575`. |
| **SC6000 Touchscreen Probe Retry (PR `#385`)** | `rootfs-overlay/etc/systemd/system/`<br>`rootfs-overlay/usr/libexec/enginex-sc6000-touch`<br>`tools/az01-packer/test_sc6000_touch.py` | Adds bounded (`TimeoutStartSec=8`, once per boot, `Wants=`/`After=`) I2C touchscreen retry on `inmusic,jp13` before `engine.service` starts, no-oping immediately on other boards, healthy logs, active IRQs, or running Engine (`57831ec`, author Syntrociety). | `test_sc6000_touch.py` (7/7), `test_rootfs_overlay.sh`, `release-gate.sh` `systemd-analyze verify` clean across all 3 groups, Row `582`. |
| **Gen-2 Base-Upgrade Recovery (`#396`, `#398`)** | `tools/az01-packer/{build-data-bundle.py,test_data_bundle.py}` | Fails closed before `/data/enginex` swap on check errors, rolls back cleanly while keeping staged images on flash failure, and recovers on boot if interrupted across the flash boundary (`3420d79`). | `test_data_bundle.py` (4 targeted `#396`/`#398` recovery tests + full suite), Row `580`. |
| **Nested SMB NAS Browsing (PR `#386`)** | `pkg/providers/`, `pkg/webui/` | Walks nested SMB folders up to depth 4 (500 folders, 4 s budget, 30 s cache reuse) while filtering symlinks and NAS housekeeping directories (`0285c77`, `d282847`, `8636bcf`, author/co-author KirovAir). | `go test -race ./pkg/providers/... ./pkg/webui/...`, Row `574`. |
| **RMZ2 Portrait Fit & `enginex-relay` i18n (`#384`)** | `tools/ui-mod/build_packs.py`<br>`cmd/enginex-relay/` | Fixes Rane SYSTEM ONE (`RMZ2` 800×1280 portrait) Control Center `scFit` span & `LOGIN_DIALOG` narrow scaling (`c91c74c`), and adds English-default i18n (`en`, `zh-CN`, `zh-TW`) to `enginex-relay` QR auth & console pages with strict BCP-47 / `q=` validation (`0f110bc`). | `PortraitMenuFitTest`, `go test -race ./cmd/enginex-relay/...`, Rows `569`–`570`. |
| **OneLibrary Beatgrids/FastCues (`#419`), Upgrade Cache/Mod Purge (`#421`), Wi-Fi Drop/Mods/FX Hardening (`#399`–`#402`, PRs `#407`–`#410`)** | `pkg/enginedb/`, `pkg/bridge/`, `pkg/mods/`, `pkg/webui/`, `rootfs-overlay/`, `tools/` | Repairs single-anchor beatgrids & OneLibrary FastCues decoding (`4c5bc22`), purges stale QML cache/markers/old mod overlays on upgrades (`2e8d713`), publishes Wi-Fi Drop files without collisions and enforces actual destination-volume space reserve (`96f0dba`, `2e6e9b3`, `4caaabd`), publishes Mod QML backups atomically (`db880c9`), and keeps newest PRIME 4 FX intent across delayed ACKs (`1265c89`). | `go test -race`, `test_rootfs_overlay.sh`, `test_az01_packer.py`, `test_data_bundle.py`, Rows `562`–`563`, `571`–`572`. |
| **TIDAL Pairing (`#371`), Rekordbox `exportExt.pdb`, Pro DJ Link Overviews, MIDI Mapper v1.2.0 (`#254`), APFS Prototype (PR `#379`), Boot Splash Digit `'2'`** | `pkg/webui/`, `pkg/rekordbox/`, `pkg/prolink/`, `docs/mods/`, `prototypes/`, `tools/splash/` | Hardens TIDAL direct pairing (`ca0e800`), parses `exportExt.pdb` MyTag & track/palette colors (`726375b`), exports `PWAV`/`PWV4`/`PWV6` overview waveforms in ANLZ (`6bf5520`), ships USB MIDI Controller Mapper v1.2.0 (`c8fd440`), merges AZ04 read-only APFS `shadow-ext4` prototype (PR `#379`), and adds drawn sans-serif digit `'2'` to `splash_tool.py` (`1c41276`). | `tools/splash` (8/8), `docs/mods/test_mods.py` (3/3), `go test -race`, native ARM APFS test kit PASS, Rows `564`–`567`, `576`. |

---

## 2. Verification & Release Gate Results

### 2.1 Automated Suites (`069ee2af`)
- **Go (`-race` on ARM64)**: `gofmt -l internal pkg cmd` clean, `go vet ./...` exit 0. Full-repository `go test -race -timeout 25m ./...` passed across every package (`cmd/*`, `docs/mods/src/*`, `internal/*`, `pkg/*`, zero data races) with one pre-existing `5.4.0.1` assertion failure in `pkg/webui::TestDeckShareBundleCopyBrowsePlayAllServicesAndUndo` (NetEase MP3 stream returns `53485` bytes vs raw fixture `53376` bytes because `5.4.0.1`'s `deemixclient.TagInPlace` embeds a 109-byte ID3v2 tag in-place; tracked for follow-up without weakening tests).
- **C Hooks, RT Audio & Overlay (`armhf` + `aarch64`)**:
  - `check_hook_features.py` PASS, `tests/test_rootfs_overlay.sh` **48/48 PASS** (including `ok 37` byte-for-byte hook parity on the build host).
  - `test_dsp_smooth` (`-O2`, ASan/UBSan, TSan) ALL PASS, `test_color_fx_hook` PASS, `test_mic_live` (`-O2` + ASan/UBSan) PASS, `test_bt_out` PASS, `test_stagelinq_wlan` PASS, `test_rt_budget` (`misses=0`) PASS, `test_rt_callback` + `selftest` PASS.
  - Real 5.4.0 Engine binary tests: `test_az04_hook` (`engine-5.4.0-az04`) PASS, `test_mixstream_hook` (`engine-5.4.0-gen1` + `engine-5.4.0-sclive4`) PASS, `test_stems_import_only` (all 3 ELFs, armhf + arm64) PASS, `test_stems_feature` (`engine-5.4.0-gen1` + `engine-5.4.0-sclive4` with `sqlite3.o`) PASS.
  - `test_edisksd_hook` + `unshare -m --mounts` PASS on the ARM64 build host.
- **Python / QML / Packer Suites**:
  - `tools/az01-packer/test_ui_mod.py` (5.4.0 QRC): **473 OK (2 skipped)**
  - `tools/stems`: **45 OK (1 skipped)**
  - `tools/splash`: **8/8 OK**
  - `docs/mods/test_mods.py`: **3/3 OK**
  - `test_docs_audit.py` (7/7), `test_sc6000_touch.py` (7/7), `test_stagelinq_timeout_ui.py` + `test_remote_hint_ui.py` (26/26), `test_data_bundle.py`, `test_az01_packer.py`, `test_release_manifest.py` — ALL PASS; `node --check docs/site/content.js` clean.
- **Gen-2 `5.4.0` End-to-End Bootstraps (`test_sclive4_bootstrap.sh`, updated `EDITS=33` for `+2` `stagelinq-wlan` sites on `5.4.0-sclive4`)**:
  - **`SCLIVE4-5.4.0` (armhf)**: **PASS** (Method A, Gen-2 SSH password/restore, Stage 1 ALSA activation, Stage 2 `33` edits + UI pack, Method B, legacy upgrade, preloaded `*-Update.img`).
  - **`PRIME4PLUS-5.4.0` (`JC11S`)**: **PASS** (`JC11S stock mkfs and fscrypt first boot: PASS`, Stage 2 `33` edits, Method A/B, legacy upgrade, preloaded `*-Update.img`).
  - **`PRIME4G2-5.4.0` (`AZ04=1`, aarch64)**: **PASS** (Stage 2 `28` edits, Method A/B, legacy upgrade, preloaded `SYSTEMONE` `*-Update.img`).

### 2.2 Mandatory Release Gates (`5.4.0.1 -> 5.4.0.2`)

| Image Group | Baseline (`5.4.0.1`) | Candidate (`5.4.0.2`) | Result | Key Checks |
| --- | --- | --- | --- | --- |
| **SC5000 (`JP07`)** | `SC5000-5.4.0.1-...-JP07-Update.img` | `SC5000-5.4.0.2-...-JP07-Update.img` | **200 PASS, 0 FAIL** (`rc=0`) | Static audit (69 files, 0 FAIL, `systemd-analyze verify` 20 units clean incl. `enginex-sc6000-touch`), signed `5.4.0.1 -> v5.4.0.2` upgrade, live Engine `5.4.0` render, 8 Gen-2 `enginex-aacenc` checks, Stems render, Rekordbox convert, SIGKILL power-cut recovery, signed `v5.4.0.3` offer & all 5 signature refusals |
| **SC6000 (`JP13`)** | `SC6000-5.4.0.1-...-JP13-Update.img` | `SC6000-5.4.0.2-...-JP13-Update.img` | **200 PASS, 0 FAIL** (`rc=0`) | Full static audit, upgrade, live Engine `5.4.0` render, 8 Gen-2 checks, power-cut recovery, and signature enforcement |
| **PRIME 4 (`JC11`)** | `PRIME4-5.4.0.1-...-JC11-Update.img` | `PRIME4-5.4.0.2-...-JC11-Update.img` | **200 PASS, 0 FAIL** (`rc=0`) | All-in-one boot (`31` patches, `21` DSP guards, Color FX channel knobs, `#206` recording with streaming), 8 Gen-2 checks, power-cut recovery, and signature enforcement |

### 2.3 Gen-1 Spot-Checks, Splash Verification & Same-Group Hash Parity
- Unpack verification (`az01_packer.py unpack`): `SC5000`, `SC6000`, `PRIME4` all `"verified": true`, `/etc/enginex/version.txt == 5.4.0.2`, `/etc/enginex/release-tag == v5.4.0.2`.
- All 4 splash PNGs (`SC5000`, `SC6000`, `PRIME4` decoded splash payloads + Gen-2 `SplashScreen.png` extracted from `SCLIVE4-5.4.0.2`) match `docs/assets/boot-splash-enginex.png` byte-for-byte (`12,880 B`) and passed visual inspection (upright landscape orientation, crisp baseline-aligned `5.4.0.2` with digit `'2'`).
- Same-group byte identity confirmed: `SC5000 == SC5000M == PRIMEGO`, `SC6000 == SC6000M`, `PRIME4 == PRIME2 == MIXSTREAMPRO`.

---

## 3. Release Artifacts SHA-256 (`v5.4.0.2`, 20 Artifacts + `RELEASE-TAG.txt`)

`check-release-manifest.sh`: **21 entries for `v5.4.0.2`, complete** (`SHA256SUMS.txt.sig` verified via `enginex-sign --verify --tag v5.4.0.2`).

| Artifact | SHA-256 |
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

---

## 4. Real-Deck Verification Notes (Pending Hardware Check Before `--latest` Promotion)
- Layer switching smoothness across 2-deck and 4-deck layouts on physical 5.4.0 hardware (Row `583`).
- `Official (Engine)` Stems install default and live backend switching without restarting Engine across 32-bit and 64-bit models (Row `561`).
- `Per Sweep FX` Color FX multi-channel switching mid-turn without audio clicks (Row `568`).
- Short-fader Fine Tempo Mode (`#426`), Beat Jump popover (`#422`), and 100% zoom pitch % fit (`#425`) on Mixstream Pro Go (`NH10`) (Rows `581`, `584`).
- All-in-one mic capture in `/live.wav` (`#390`) on PRIME GO / consoles (Row `575`) and `RMZ2` portrait Control Center/login check (`#384`, Row `569`).
- Standard `[NO AUTOMATED TEST]` hardware checklist items (manual dual-deck `MASTER` handoff, stock `LOAD` streaming playback, physical LED check).
