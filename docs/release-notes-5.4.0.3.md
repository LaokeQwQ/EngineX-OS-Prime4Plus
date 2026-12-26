# EngineX OS 5.4.0.3

**r3 (v5.4.0.3-r3)** — Update through About / Update even if the screen already shows 5.4.0.3 (or 5.4.0.3 r2). The player version and filenames stay the same.

- **Official `usb-4ch-mixer` v1.1.0** in the Mod catalog with automatic dual-side player detection across left and right units.
- **Batch analysis, `net://` BeatGridX relay, and beatgrid alignment**: pending `.batch` results flush and reuse cleanly on load, linked `net://` tracks relay BeatGridX analysis to the source player, and the hook commits track metadata before beats (`OA_TRACK` before `OA_BEATS`) so beatgrids align without reloading.
- **Browse/Zoom knob direction fixed**: turning clockwise zooms IN and counter-clockwise zooms OUT at stock detent size with no key auto-repeat.

**r2 (v5.4.0.3-r2)** — Update through About / Update even if the screen already shows 5.4.0.3. The player version and filenames stay the same.

- Start folder or playlist analysis on the current drive during playback. Existing analyses and protected grids are preserved. Tracks playing at the time are skipped; idle loaded tracks are eligible. Pending results save automatically when the original library is writable. BeatGridX can use a prepared result on load. An exported playlist now resolves its original track IDs (#462).
- Linked players show the source tempo while loading. An unconfirmed default tempo is shown as Calculating. Linked copies preview their saved overview and grid before final load completion. Layer switches keep the deck controls ready (#460, #461).
- Reverb in Mixstream Sweep FX selects Reverb on both channels. The Web Console lists reviewed community Mod downloads with their target versions and players (#462, #457).

Built on **official Engine OS 5.4.0** across all 16 Denon DJ, Numark, and Rane standalone units, licensed under **GPL-3.0-or-later** (with a Section 7 exception for Engine-side hooks).

> **Upgrading from EngineX OS 5.4.0.2 / 5.4.0.1 / 5.3.0.x**: Connect to Wi-Fi or Ethernet and tap **Settings → About / Update → Update** (music, library, and settings are kept).

---

## What's New in 5.4.0.3

### Engine and rekordbox on one drive (#458)

An existing Engine library stays separate by default when a rekordbox export is present. Previously managed drives continue to refresh. To disable the bridge on a drive, create an empty `ENGINEX-RB-OFF` folder at its root. To opt in to a mixed import, make a full backup, remove the OFF folder and create `ENGINEX-RB-MERGE`. Before merging, EngineX saves and verifies a separate copy of `m.db`. [Drive instructions](https://github.com/Cd1s/EngineX-OS/blob/v5.4.0.3/docs/REKORDBOX-MIXED-DRIVES.md).

Refreshing an export now preserves shared tracks used by native playlists and Prepare. A matching title alone cannot claim a populated Engine playlist. If entries were already lost, restore them from a backup made before the loss.

### Boot, Recording & Stability
- **Faster, steadier boot (Phase 1, 2A, 2B)**: Keeps a persistent Qt/Mesa shader cache on `/data` (48 MiB cap, purged on crash, safe mode, upgrade and UI-pack change), loads the UI pack through a single memory-mapped index (`.pack.bin`) with transparent fallback to loose files, trims forks from the warm-boot guard, SD high-speed and prepare services, hashes the read-only suite archive once per boot, lazily constructs hidden modals (Offline Library overlay, login popup), strips dead waveform code from the shadow-deck layers, and pins deterministic 4-deck QML timestamps so compiled QML survives reboots. Guards, hashes and repair paths are unchanged. *(real-deck check pending)* for the wall-clock saving.
- **Slow FAT32 USB recording hang fixed**: Restores stock `vm.dirty_background_bytes` / `vm.dirty_expire_centisecs`, caps dirty memory and sets per-device write limits on removable drives, breaks a stock `RecorderDsp` stop/overrun livelock that could block Stop, Force Eject and Power Off, defers background Rekordbox import pacing, cue write-back and `.prolink-cache` cleanup while a recording is open, and shows `STOPPING...` / `SLOW DRIVE...` feedback with a 15 s Power Off watchdog.
- **Engine Link TCP hardening (#360)**: Bounded keepalive and user-timeout on Engine's `connect`/`accept` sockets so a linked player no longer wedges or crashes after the other player's network drops (kill-switch `link-tcp`). *(real-deck check pending)*
- **Beatport boot refresh no longer stalls Offline Library or login (#451)**: Token refresh no longer holds the state lock across the network call; a 15 s watchdog clears a hung Offline Library load.
- **Beatport switch crash (#435)** *(real-deck check pending)*: Avoids a double `StackView` invalidate when switching from another streaming source to Beatport on PRIME 4 G2.
- **Battery-boot screen brightness (#350)** *(real-deck check pending)*: Syncs Engine's cached AC-power state at start-up so a cold boot on battery uses the Battery brightness profile (a stock Engine issue, verified in a sandbox on a Mixstream Pro Go image).

### Beatgrid, Analysis & Library
- **Choose the analyzer: Engine (default) or BeatGridX (PR #445)**: `Profile → Library → Analysis Engine` (`Engine` / `BeatGridX`; the same choice is in the `:8080` Web Console `Deck display & audio` card) picks who analyzes tracks that have no analysis yet. `Engine` is the default and gives exactly the stock result. With `BeatGridX`, the first time you load a never-analyzed track on the deck (from USB, SD, streaming, cloud, NAS or WebDAV) BeatGridX takes over: the small waveform can appear late on some decks (#460), and BPM, bar-1 downbeats, beatgrid and key go straight into the Engine library. The service gives BeatGridX one budget of max(20 seconds, 10% of the estimated track length + 20 seconds). A normal successful first load finishes when its BeatGridX pass finishes; if that pass fails or runs out of time, the player starts Engine analysis, so the track can take longer than with Engine alone. Switching re-analyzes nothing, and tracks already analyzed by Engine or rekordbox, locked or hand-edited grids, cues and loops are never touched. BeatGridX is a 156 KB `DiagSSM` model (`model.bgxw`, Solver v1.3, ARM NEON) that replaces the 5.4.0.2 `Beat This!` `v2s2` model; its key detection is at least as accurate as Engine's, it reads every format Engine plays (HE-AAC files go to Engine's own analysis), and MP3 now takes about 1.1× the time of WAV instead of 4×. The old `AI Beatgrid` switch of the 5.4.0.2 Web Console is replaced by `Profile → Library → Analysis Engine`, which starts on `Engine` after the upgrade (also if `AI Beatgrid` was on), so choose `BeatGridX` there to use it. *(real-deck check pending; the first-load hand-off is proven with the real Engine in the Gen-1 SC5000 and SC LIVE 4 sandboxes, not yet on PRIME 4 G2 / SYSTEM ONE)*
- **Constant-BPM Rekordbox beatgrid compression (PR #441)**: Collapses quantized constant-BPM 4/4 PQT2 grids into minimal straight runs (interpolation error bounded to 100 µs), removing BPM display jitter, with a galloping probe so long jittered tracks no longer stall.
- **Analyze tracks from folder browsing (#290)**: `Files` shows an `Analyze` button for any external drive folder; the Web Console `Extras → Analyze library tracks` queues paths. Locked grids, Hot Cues and Loops are preserved, and the job waits while Engine holds the library. *(real-deck check pending)*
- **Folder and playlist analysis (#290)**: `Analyze` (in `Files` folders and in the Web Console) now accepts WAV, FLAC, MP3, OGG, AAC/M4A, ALAC and AIFF in any letter case. Selecting a playlist on an external drive shows an `Analyze Playlist` button on the deck, and the console card takes a drive path plus a playlist name or its Engine playlist id; the deck analyzes eligible local tracks with the analyzer chosen in `Profile → Library → Analysis Engine`. It keeps existing analyses and protected grids. The button distinguishes empty lists, no new tracks, busy libraries, skipped tracks, errors and completed work. In r2, the saved, pending and playing counts are separate. *(real-deck check pending)*
- **Streaming playlist sort and tempo/key (#438)**: The sort menu now actually re-sorts streaming playlists, liked tracks, albums and server lists, and streamed rows show tempo and key (bounded ReccoBeats batches, Deezer ISRC lookup). *(real-deck check pending)*
- **Read-only APFS on 32-bit Gen-2 decks (PR #370)**: `SC LIVE 4`, `SC LIVE 2`, `PRIME 4+`, `PRIME GO+`, `Mixstream Pro+` and `Mixstream Pro Go` mount Mac `APFS` drives read-only through the same static `apfs-fuse` as Gen-1. `PRIME 4 G2` and `SYSTEM ONE` are not supported (their kernel has no FUSE). Also adds the 5.4.0 firmware lab to the build-host container and fixes the prepare-test free-space floor.

### Sources, Streaming & Stems
- **OneDrive and Google Drive without SSH (#348, #349)**: Paste your own OAuth app settings in the Web Console (`Music → Cloud Storage`) or `/data/enginex/cloud.env`; settings are stored `0600`, the Google client secret is write-only, and no shared secrets ship in firmware.
- **Deezer Family plans (#442)**: Lists the Family sub-profiles behind your `ARL`, shows public and private playlists, and keeps the saved `ARL` when you switch profile.
- **Rekordbox Pro DJ Link folders, cues and waveforms (#434)**: The rekordbox source opens one level at a time (`▸` folders, `← Back` row) instead of walking the whole tree, and cues and waveforms are read the way a CDJ asks for them when rekordbox 7.3 does not answer the coloured lists. *(real-deck check pending)* (not exercised against a live rekordbox 7.3).
- **Official Engine DJ Stems worker (PR #440)**: LAN and remote workers support Switch Mode and can use the four-stem processor from your own Engine DJ Desktop install (the `engine` / `official` backend). EngineX does not supply the processor. A worker that briefly returns no audio while preparing the next block can now finish the track without the deck redoing that work. If the worker stops short, the deck processes the missing audio; a worker error is no longer mistaken for a clean exit.
- **Stalled streaming loads (#336)**: TIDAL requests and track lookups now time out if the service stops responding. Missing cover art need not hold up the music. A download that stops sending audio data times out after 30 seconds without progress; a slower download that keeps sending data can continue.
- **NetEase swipe-left Stems and Download**: A healthy LAN `htdemucs` server no longer drops to local separation when `aac2` fails to verify, and swipe-left Download works on NetEase in both FLAC and MP3 320k modes.
- **Stems Manager in the Web Console**: In `Library → Stems Manager`, search or filter by drive and source, select tracks, then choose `Delete` or `Recalculate`. Engine DJ Desktop Stems get a warning for either action. Stems that cannot be changed safely stay listed with the reason and no actions: two connected drives with the same library ID, a drive whose library database is a link to another library, a read-only drive, a drive the deck cannot identify, a track whose audio file is missing, or two tracks of one library sharing the same origin (for example, a Desktop track exported twice). Recalculate reports “Stems deleted, analysis started” when Engine queues the new render, not when the new file is finished. If Engine does not start it, the Console says so; it also flags requests whose outcome is unconfirmed after a restart and warns when the deck has not picked up requests for two minutes. *(real-deck check pending)*
- **`Analyze Again?` on the deck**: In any playlist, swipe a local track that already has Stems and tap `Re-analyze`: the deck asks `Analyze Again?`, and only on `Analyze Again` deletes the Stems and analyzes the track again. EngineX checks again at the removal warning: if the track has since loaded on a deck, or its loaded state is unknown, it leaves the Stems alone. Streamed tracks keep their stock behaviour. *(real-deck check pending)*
- **Stems list actions and a Stems source label on the deck**: the `Stems` shortcuts in Merged Library, Device Library and OneLibrary open the same list as the drive’s root. In that list, swipe a stemmed track left for `Re-analyze` or right for `Delete Stems`. Both ask first, refuse a track that is loaded on any deck, handle one track at a time and say when they are done or why they could not run; `Delete Stems` never analyzes again. `Profile → Library` gains `Stems Processing` in front of `Show Stems List` (the same setting as in `Settings → Services`). Each stemmed track's Stems icon carries a small label saying what made its Stems: `HTDemucs` or `HPSS` (EngineX separation), `Engine` (the official processor run through EngineX), `Deck` (the deck's own stock Stems) or `Desktop` (Engine DJ Desktop). *(real-deck check pending)*

### Deck UI, FX & Hardware
- **Fine Tempo Mode needs `Shift` + `-` & `+` (PR #452, #449)**: Unshifted `-` / `+` return to stock Nudge / Beat Jump; stale releases are ignored.
- **Hide Roll Triplets applies after an Engine restart prompt (#448)**.
- **Sync Guard Tolerance is enforced (#447)**: Sync is refused above the chosen 10/15/20 % difference (harmonic ratios `x1/2`, `x2`, `x1/4`, `x4` considered; never blocks UnSync, unloaded or Master decks).
- **LC6000 behind a USB hub (#436)** *(real-deck check pending)*: Bypasses the stock "rear USB ports 3 or 4" restriction (hook feature `lc6000-usb-hub`).
- **PRIME 4 + dual SC5000 four-deck display (#433)**: Single-deck roles `3` and `4` (nine `Deck Role` choices in `4 Decks`), `Line In` card hiding, third-host `net://` waveforms, dual-NIC failover.
- **Pioneer-style FX on 32-bit DJFx decks (#342)**: `Jet Flanger (PX)` and the other PX effects on `PRIME GO` / `GO+` and the other armhf DJFx consoles. *(real-deck check pending)*
- **Color FX: a recreated `New` engine and a smoother `Classic`**: `Profile → Playback → Color FX Engine` (also in the `:8080` Web Console) offers `Classic` (the default, the Color FX of earlier versions) and `New`. `New` plays twelve recreated effect processors on the channel `FILTER` knob and adds `Jet`, `Crush`, `Echo`, `Noise`, `Pitch`, `Reverb`, `Sweep`, `Gate Comp` and `Auto Tune` to the `Global Color FX Style` and per-button `Color FX: <button>` lists after `Spiral`, `Pitch Echo`, `Slip Roll`, `Dub Echo`, `Space` and `Filter`; switch back to `Classic` at any time. `Classic` improves too: it follows the deck's measured render rate (one knob position sounds the same at 44.1, 48 and 96 kHz), its `Filter` is a continuous resonant filter that engages from the stock centre band, and fast knob moves, the first turn and a change from `Filter` to `Space` no longer click or burst. All-in-one consoles with a mixer only. *(real-deck listening check pending)*
- **MIXSTREAM PRO family: the `Reverb` Sweep FX makes sound again**: on `Mixstream Pro`, `Mixstream Pro+` and `Mixstream Pro Go`, stock Engine never created the `Reverb` Sweep FX of the channel `FILTER` knob, so choosing it was silent. EngineX now creates it the way Engine does on other units, only on these three models and their own Engine builds; any unexpected byte leaves the stock code untouched. Other Sweep FX, Beat FX and other models are unchanged. *(listening check on a real MIXSTREAM PRO pending)*
- **SYSTEM ONE settings fit the portrait screen (#453)**: when the `View 1`–`View 5` row of the `Layout` page does not fit the 800×1280 portrait `SYSTEM ONE` screen it now takes two lines, so `Save View`, each row's switch and the `UI Scale` box stay on screen. Tabs, buttons and text on every EngineX settings page were checked at the smallest and largest `UI Scale` in all four languages; the Spanish PX row and the `Profile` tabs no longer overlap or clip. On landscape screens at 100 % and below the row looks exactly like stock. *(check on a real SYSTEM ONE pending)*
- **Shadow copy workers are cancelled and joined on shutdown**: `Server.Close` waits for shadow copy workers instead of leaving them running.
- **Community Mod `splash-manager` v1.0.3 (#170)**: Static Go helper with a `:8081` Web UI to manage the start-up splash (author DJ MR. BROWN, `@Frequenzbetrieb`).

### Packaging & Mod Hub
- **SoundCloud web client ID refresh and `dbhealer` busy warning (rest of PR #392)**: the cached SoundCloud public web client ID is aged out after 24 h, and `dbhealer` reports a busy WAL checkpoint as a warning (the repair itself still succeeds). A fixture-free installer test now checks the SIGPIPE policy. When two SoundCloud refreshes overlap, the most recently started one that succeeds supplies the public client ID, even if the older request finishes last.
- **Mod Hub validator parity**: the Mod Hub browser validator accepts and rejects exactly what the deck installer does.
- **Installer and data bundle ship `legacy_names.py` (PR #439)**: standalone `az01_packer.py` and the bundle helper no longer crash from an unpacked installer. The packer also checks that the data-migration helper defines the required function as valid shell code; a valid function can span several lines.

**Community credits**: PR #452 (Fine Tempo `Shift` chord) by Lewinator56 (Lewis Dixon), PR #439 (`legacy_names.py` packaging) by syntrociety (Syntrociety), PR #370 (Gen-2 32-bit APFS) by Mikefluff (Mikhail Savchenko), and the SoundCloud web-ID cache and `dbhealer` busy warning from PR #392 by Djpd66. Thanks also to everyone who reported #350, #433, #434, #435, #436, #438, #442, #447, #448, #451, #453 and #290.

---

## How to Install & Update

- **Already running EngineX OS (all 16 models, including all 8 Gen-2 units)**: Connect to Wi-Fi or Ethernet and tap `Settings → About / Update → Update` (music, library, and settings are kept).
- **First-time install on a 1st-gen unit** (`SC5000`, `SC5000M`, `SC6000`, `SC6000M`, `PRIME 4`, `PRIME 2`, `PRIME GO`, `Mixstream Pro`): Copy your model's `*-Update.img` unrenamed to the root of a FAT32/exFAT USB drive and select it in `Settings → About / Update → Firmware Update Mode → Options`.
- **First-time install on a stock 2nd-gen unit** (`SC LIVE 4`, `SC LIVE 2`, `PRIME 4+`, `PRIME GO+`, `Mixstream Pro+`, `Mixstream Pro Go`, `PRIME 4 G2`, `SYSTEM ONE`): Update to official Engine OS `5.4.0+` first, back up internal data, and run `EngineX-Installer-5.4.0.3-*`.
- **Restoring stock official Engine OS**: Boot `5.4.0.3` once, shut down normally, then run `Restore-Official-Firmware.*` (`enginex-installer --restore-stock`).

---

## Verification Summary

The `v5.4.0.3-r3` release was built from a clean export of `ae145f19ae27402461fd15d80f19d8e8caac5add`. The Ed25519 signature was verified against the trusted release keys for `v5.4.0.3-r3`, and all 21 checksums matched.

- On ARM the revised analyzer, Engine database, Mod catalog, release version, and Web Console packages passed under the Go race detector (`gofmt -l .` and `go vet ./...` clean); all C hook tests passed (`test_analysis_takeover`, `test_shadow_analysis`, `test_shadow_position_follow`, `test_hook_features`, `test_az04_hook`, `test_stems_feature` across 5.4.0 `gen1`/`sclive4`/`prime4plus`, `test_rt_budget`, and `test_rt_callback`).
- The 5.4.0 JP07 zoom sandbox probe passed (`ZPROBE DONE|PASS`), docs (`22/22`), Mod catalog (`3/3`), and rootfs overlay (`57/57`) tests passed; `tools/az01-packer` ran `1,181` unit tests (`1,180` passed on the clean archive before allowlisting the Mod pre-5.3.0.5 role fallback in `tools/az01-packer/rename234_allowlist.json`, then verified `1,181` / `OK` on the checkout).
- SC5000 (`JP07`), SC6000 (`JP13`), and PRIME 4 (`JC11`) unpacked and verified as `5.4.0.3` / `v5.4.0.3-r3`. All Gen-1 groups had identical hashes within each group, and the decoded boot splashes and all 32 Gen-2 UI-pack splashes matched the upright 5.4.0.3 splash (`b55a5a38c4bcee05a753f818ea4c3e418b930544cc0784fbae81f4e33e7a0044`).
- The PRIME 4+ gate selector chose `JC11S`, 33 Engine edits, and 21 DSP edits from the image names (product-count check, not an upgrade run).

The JP07 full-storage sandbox passed 169 checks with 0 failures.

All five sandbox upgrades from `5.4.0.3` passed with exit 0 and no failed checks: SC5000 (`JP07`) 218; SC6000 (`JP13`) 218; PRIME 4 (`JC11`) 218; SC LIVE 4 (`JP21`) 200; SYSTEM ONE (`RMZ2`) 156. SYSTEM ONE's Engine stopped before the UI because the sandbox lacks the deck's OP-TEE hardware. Its screen and live controls still need a physical deck.

## SHA-256 Checksums (20 Release Artifacts + `RELEASE-TAG.txt`)

**Artifact count: 20** (16 `*-Update.img` + 4 `EngineX-Installer`); `*-Data-Bundle.tar.gz` were retired in 5.4.0.1 (#215). The signed candidate contains 23 files: 20 artifacts + `RELEASE-TAG.txt` + `SHA256SUMS.txt` + `SHA256SUMS.txt.sig`.

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.3-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `e7dc629e75d48cbdbdaa9074525c8d7b047fad6e1bd283486116999cf1ee5958` |
| `MIXSTREAMPROGO-5.4.0.3-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `df03db0859299ab8ac4f5803d6289931ea3a59ce60db4661e329d056742b8065` |
| `MIXSTREAMPROPLUS-5.4.0.3-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `5f89823147b69fa319a58e8583263bbd0d15abf59e0c8d8654df5707710f22bf` |
| `PRIME2-5.4.0.3-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `e7dc629e75d48cbdbdaa9074525c8d7b047fad6e1bd283486116999cf1ee5958` |
| `PRIME4-5.4.0.3-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `e7dc629e75d48cbdbdaa9074525c8d7b047fad6e1bd283486116999cf1ee5958` |
| `PRIME4G2-5.4.0.3-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `3bc4a2757190deb5dca8d2042c8cac204f85cfa2d8c4141f4bcc0b9cf10a2141` |
| `PRIME4PLUS-5.4.0.3-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `f13e32f84e451e87e948e67edc1a6863d6a2eab735512bb62f11dd94666d175f` |
| `PRIMEGO-5.4.0.3-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `5a552e3a1c6de6ea936028d6ec48852e247c0ac1910e74d82040f97a9943ab7f` |
| `PRIMEGOPLUS-5.4.0.3-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `01acc1b84d36dcc2f734929dff477a18c56eac2f41af903728de9a134ef40c6f` |
| `SC5000-5.4.0.3-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `5a552e3a1c6de6ea936028d6ec48852e247c0ac1910e74d82040f97a9943ab7f` |
| `SC5000M-5.4.0.3-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `5a552e3a1c6de6ea936028d6ec48852e247c0ac1910e74d82040f97a9943ab7f` |
| `SC6000-5.4.0.3-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `38999fe17d09eb07d37f0959159ede0e9b5b29dcab64e2bae78deb14ff11d394` |
| `SC6000M-5.4.0.3-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `38999fe17d09eb07d37f0959159ede0e9b5b29dcab64e2bae78deb14ff11d394` |
| `SCLIVE2-5.4.0.3-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `9a3e1833a883a28dad74bae54347ece8111d7254b1510984f7db4b1a03c8f2d5` |
| `SCLIVE4-5.4.0.3-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `9bcb308067ee4af2c796ca4a56cb3e2dfdbaab384a1b9e4a74313df7c04a5b26` |
| `SYSTEMONE-5.4.0.3-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `ed213ff5320d42f839f4e19e93744c8bcae1d5ba83221c25aa5778da9015fb44` |
| `EngineX-Installer-5.4.0.3-linux-amd64.tar.gz` | `14f3aca21dfde75fa3feeaf1a29bd64508bba5fd02811b6ba3419ff0323f0ea4` |
| `EngineX-Installer-5.4.0.3-macos-amd64.zip` | `72e34386e40a10a09e688e31d8105892b982f8d01c1301933d6b4bf2f337c1ab` |
| `EngineX-Installer-5.4.0.3-macos-arm64.zip` | `8640212c77fc8716a0c108f5d1d552cb89091bc900183288814ce4702e0ec355` |
| `EngineX-Installer-5.4.0.3-windows-amd64.zip` | `905b2d910cb807e374ccb90ca384e2c8568ffbd5832e5740e78eafaa5542f374` |
| `RELEASE-TAG.txt` | `e4601cd757db6811b5d2e788eb5b4f818dac4296f92576141c7be25863970116` |

(Gen-1 images in the same group share one hash: SC5000/SC5000M/PRIMEGO, SC6000/SC6000M, PRIME4/PRIME2/MIXSTREAMPRO.)
