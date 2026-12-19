# EngineX OS 5.4.0.3 Release and Issue Fix Record

## r5 release: `v5.4.0.3-r5` (beta of 5.4.0.4), 2026-12-18

- **Release tag in the manifest**: `v5.4.0.3-r5` (same version 5.4.0.3, published on the `-rN` path; the version file, file names and About page stay `5.4.0.3`).
- **Scope**: `v5.4.0.3-r4` → `v5.4.0.3-r5`. The changes are listed under "5.4.0.3 r5" in section 1a.
- **Build commit**: `b0aab47d429a572817ad8e80d5c8926d859d6a6a`, built in a clean directory with `RELEASE_TAG=v5.4.0.3-r5`. The two later commits on `main` (`0dc56a258`, `60cf5d4f4`) change only the gate scripts, which do not ship.
- **Not in r5**: the new startup animation (merged, then reverted before the build; it moves to 5.4.0.4), #489 SoundSwitch quick access and #490 waveform tap preview (both deferred to 5.4.0.4).
- **Rollback point**: tag `v5.4.0.3-r4` (`2f03c2974b0699e322ea457641e90caef504916a`).
- **Signature**: `SHA256SUMS.txt.sig` made by `sign-release.sh` and verified on the build host. After the upload, the published `SHA256SUMS.txt` and `.sig` were downloaded again and verified with `enginex-sign --verify`: PASS (all 21 entries). The 23 published asset digests match `SHA256SUMS.txt`.
- **Upgrade gates** (old image: the `v5.4.0.3-r4` release assets; `GATE_RELEASE_TAG=v5.4.0.3-r5`): Gen-1 SC5000 JP07 217 PASS / 0 FAIL, SC6000 JP13 217 / 0, PRIME 4 JC11 217 / 0; Gen-2 SC LIVE 4 JP21 201 / 0, SYSTEM ONE RMZ2 155 / 0. All five refuse the unsigned, wrong-key, edited-list, tampered-image and old-list-under-new-tag releases. Engine patches applied: 23 (JP07, JP13), 30 (JC11), 35 (JP21), 27 (RMZ2); DSP guards 21. The counts moved from r4's 22 / 31 / 36 / 28 because the hook edit tables changed (#480 replaced the old read-only sites; player-only jog and output-resampler edits were added). The embedded DeeMix daemon now starts on the first download, so the gates record its deferred `/healthz` as INFO.
- **Suites on the final tree**: `test_ui_mod.py` 607 OK (2 skipped); data bundle, backstop, hook coverage and rootfs audit 112 OK (1 skipped); `tests/test_rootfs_overlay.sh` 62/62; hook C suites (feature coverage, RT budget and callback with zero misses, Stems Gen-1 / SC LIVE, AZ04) PASS; Go `-race` on `internal/stems` and all `pkg/webui` splits PASS; real-Engine overlap renders JP07 and JC11 in four languages PASS with zero QML errors.
- **Old release**: the `v5.4.0.3` Release assets were replaced with the r5 files (`--clobber`, 23 files, digests identical to `v5.4.0.3-r5`), its notes point to `v5.4.0.3-r5`, and it is no longer Latest. `releases/latest` is `v5.4.0.3-r5`.
- **Real-deck impact**: not yet checked on a physical deck; acceptance was the real-Engine sandbox and the gates. On first boot the rebuilt `libengine-ui-hook.so` and UI pack are used; Performance Mode starts at `Standard` (a saved Minimal Club Mode Mod state becomes `Club`). New settings start at the stock behaviour. Settings, library and music are kept.
- **Issues**: 46 replies posted; PRs #488, #444, #437, #415 and #454 closed (#469 shows as merged); issues #197, #470, #480, #481, #483, #484, #485, #487, #451, #459, #460, #462, #464, #475, #476, #477, #418, #423, #369, #391 and #350 closed as fixed; #465, #471, #316 and #336 closed as not planned or superseded; #351 and #352 carry the post-r5 roadmap.

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.3-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `294c4e9cc8bf5e5050e5dae6903e3fdd3dc3055c755d3293f1b9c1c66e94eb3a` |
| `MIXSTREAMPROGO-5.4.0.3-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `aa448cebcdbd6ee1d730b6c84e2993ea4e5af4faeb2dd892bed6ffe07eea33c6` |
| `MIXSTREAMPROPLUS-5.4.0.3-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `ad322b009b792a694c59a3fa7f4852ce8becbe41a81a024287bb4909764c60e6` |
| `PRIME2-5.4.0.3-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `294c4e9cc8bf5e5050e5dae6903e3fdd3dc3055c755d3293f1b9c1c66e94eb3a` |
| `PRIME4-5.4.0.3-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `294c4e9cc8bf5e5050e5dae6903e3fdd3dc3055c755d3293f1b9c1c66e94eb3a` |
| `PRIME4G2-5.4.0.3-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `e9e5cdee53aee1c5526a9e905baebc42607d58ad3e7eee4a4286380609f7ab2b` |
| `PRIME4PLUS-5.4.0.3-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `a3c30cc67ccf25fa2afbd65eaf4b70fa1341f19885ff3441217807944812b457` |
| `PRIMEGO-5.4.0.3-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `8dba09b2ca10085ab76767551ea50f997dcdf95b14287a31f9d12cfa5bfd3350` |
| `PRIMEGOPLUS-5.4.0.3-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `19e2e64f3c198846f0225949384e9f341fc4d2395e2a675d583ba5b083bcec98` |
| `SC5000-5.4.0.3-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `8dba09b2ca10085ab76767551ea50f997dcdf95b14287a31f9d12cfa5bfd3350` |
| `SC5000M-5.4.0.3-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `8dba09b2ca10085ab76767551ea50f997dcdf95b14287a31f9d12cfa5bfd3350` |
| `SC6000-5.4.0.3-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `00c0d534afbda241bf61f8ec19feb76a3392635dda54fe32bc77c4852097df6b` |
| `SC6000M-5.4.0.3-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `00c0d534afbda241bf61f8ec19feb76a3392635dda54fe32bc77c4852097df6b` |
| `SCLIVE2-5.4.0.3-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `09b138676dbbfb0d1ae88fcbc0f5b3394c9fa24e9f728aeae574605029364845` |
| `SCLIVE4-5.4.0.3-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `d913d27ab395c9fcbcb71562e670d105aa421dde648653814090eec00468e8a4` |
| `SYSTEMONE-5.4.0.3-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `1cdae0af0089ced5464abb2d3f3790b2e228d21c193dc592e10ae3042371d283` |
| `EngineX-Installer-5.4.0.3-linux-amd64.tar.gz` | `62fdbc598b508c2c41daf02de0ab06eb6596b41e8a14d4e23e323b0090793c36` |
| `EngineX-Installer-5.4.0.3-macos-amd64.zip` | `0c876a2900c1fb3ce786ef8689b5a8526e5fc86c1b51f8ae34109f86ac08dd99` |
| `EngineX-Installer-5.4.0.3-macos-arm64.zip` | `4882e26da9eca882a39e784943a3725a9c16a83414ce149c55e48e490216ba1b` |
| `EngineX-Installer-5.4.0.3-windows-amd64.zip` | `e3e5f4c9047d2a47052e29b868a28228d17878146d0a84514dcfc2cbdecbf13b` |
| `RELEASE-TAG.txt` | `b576b5c7a541d71dbfe220d0a2f2a68db7708414ce733bedda7c2c90c23f380c` |

## r4 candidate: rekordbox USB round trip

- Preserve a native export alongside Pro DJ Link data. Do not rebuild Device Library for unchanged imported tags. On insert, recover a missing or zero-byte export.pdb only for an interrupted bridge transaction with a readable, validated copy. Never roll back a nonempty export. When exportExt.pdb accompanies the classic library, leave tags local to Engine and continue independent ANLZ cue and grid updates.
- Flush FAT on normal eject and report a flush failure. Physical removal without eject cannot guarantee persistence.
- ARM: bridge and Pro DJ Link suites and simulated FAT write failure passed. Private mount namespace and QEngine ARMv7 interrupted-write recovery passed. Physical XDJ-XZ round trip remains unverified. A read-only inspection after desktop rekordbox reopened the reported volume found intact playlist references; the original failure is not attributed to a specific writer.


> **5.4.0.3**: The deck feedback below came from RC1. The validation record distinguishes automated results from physical checks.

- **Release tag in the manifest**: `v5.4.0.3`
- **Scope**: `v5.4.0.2` → `v5.4.0.3`, from a clean archive of build commit `8959fba86abc978bdb5ef1bb570bc4fd0c3dad78`.

- **Rollback point**: tag `v5.4.0.2` (`f684428c`)
- **Artifacts**: 20 release artifacts (`16 *-Update.img` [8 Gen-1 + 8 Gen-2] + `4 EngineX-Installer-5.4.0.3-*`), plus `RELEASE-TAG.txt`, `SHA256SUMS.txt` and `SHA256SUMS.txt.sig` (23 files total)
- **Signature**: `SHA256SUMS.txt` signed on the build host (`sign-release.sh`) and verified with `enginex-sign --verify --tag v5.4.0.3`: PASS (all 21 entries)
- **Real-deck impact**: the first boot purges the shared Qt/Mesa shader and QML caches (48 MiB cap, then rebuilt on `/data`); `libengine-ui-hook.so` is rebuilt (new hook sites: link TCP keepalive, recording guard, Mesa redirect, `lc6000-usb-hub`, battery brightness); the UI pack gains `.pack.bin` with fallback to loose files; the boot splash shows `5.4.0.3`. New settings start at the stock behaviour (`Analysis Engine` = `Engine`, `Color FX Engine` = `Classic`). Settings, library and music are kept.

---

## 1. Change & Issue Fix Summary (`v5.4.0.2` → `v5.4.0.3`)

The reasons and user-visible text are in `docs/release-notes-5.4.0.3.md`. The row numbers refer to the integrated regression checklist (600–662 for this release).

| Topic / Issue | Scope | Regression row | Commit | Real-deck status |
| --- | --- | --- | --- | --- |
| **Boot speed Phase 1/2A/2B, `.pack.bin` loader, Mesa/QML cache** | `engine_ui_hook.c`, `build_packs.py`, `rootfs-overlay/` | 610, 611 | `a63b1d1661`, `ba5a1c0171`, `55951c3275` | `[NO AUTOMATED TEST]` wall-clock saving |
| **Slow FAT32 USB recording hang, Stop/Force Eject/Power Off** | `rootfs-overlay/`, hook, `pkg/` | 609 | `dc86a1d658`, `83b6a72203` | pending real deck |
| **#434 rekordbox Pro DJ Link folders, cues, waveforms** | `pkg/prolink`, `pkg/webui` | 602, 603 | `01456724ae`, `d74129f908` | not exercised against live rekordbox 7.3 |
| **#442 Deezer Family profiles** | `pkg/providers` | 604 | `9f3e5eb8e9` | - |
| **#438 streaming sort and tempo/key** | `pkg/webui` | 601 | `3e818f9bf3`, `a1b4caa8f2` | pending real deck |
| **#433 roles 3/4, Line In hiding, dual-NIC failover** | `pkg/webui`, `build_packs.py` | 605 | `3eab73f647`, `5849ea6e8f` | - |
| **#348/#349 OneDrive and Google Drive config** | `pkg/providers`, `pkg/webui` | 600 | `23b873672f`, `a0633db208` | - |
| **#342 PX effects on 32-bit DJFx decks** | `tools/ui-mod/` | 606 | `f011033a94`, `04321f5776` | pending real deck |
| **#360 Engine Link TCP hardening** | `engine_ui_hook.c` | 607 | `f011033a94`, `04321f5776` | pending real deck |
| **#290 Analyze from folder browsing** | `pkg/analyzer`, `pkg/webui`, `Files.qml` | 608 | `f011033a94`, `1bc3cd4afd` | pending real deck |
| **#448 Hide Roll Triplets restart prompt** | `build_packs.py` | 612 | `d017a76e07` | pending real deck |
| **#447 Sync Guard Tolerance enforced** | `build_packs.py`, `pkg/webui` | 613 | `774ff96316`, `a2b810a4c4` | pending real deck |
| **#350 battery-boot brightness** | `engine_ui_hook.c` | 614 | `35f70d3c31`, `a2b810a4c4` | pending real deck |
| **#435 Beatport switch crash** | `build_packs.py` | 615 | `278ca81a7c` | pending real deck |
| **#451 Beatport token refresh stall** | `pkg/providers` | 616 | `081a6ee2c7`, `a2b810a4c4` | pending real deck |
| **PR #452 Fine Tempo `Shift` chord (Lewinator56)** | `build_packs.py` | (Fine Tempo tests) | `714cc6eea2` | pending real deck |
| **PR #441 PQT2 constant-BPM compression** | `pkg/enginedb` | 617 | `af7570f427` | - |
| **PR #439 installer packaging and migration check (syntrociety)** | `tools/az01-packer`: require a migration function that parses in the selected shell; accept valid multiline layouts | - | `4a5be82471`, `39e5942d04` | packaging check, not a deck update test |
| **#436 LC6000 behind a USB hub** | `engine_ui_hook.c`, `hook_features.h` | 618 | `12dedf1ed3` | pending real deck |
| **PR #445 BeatGridX** | `pkg/beatgrid`, `cmd/` | 619 | `bc2852397d` | pending real deck |
| **PR #370 Gen-2 32-bit APFS (Mikefluff)** | `tools/az01-packer`, buildhost | 620 | `6b3da4a7d9` | pending real deck; AZ04 unsupported |
| **PR #440 official Engine DJ Stems worker** | `tools/stems`, `internal/stems`, `internal/stemsproc`: brief gaps in worker output no longer trigger local processing; preserve the processor's exit status and count preparation time when reconnecting on the LAN | 621 | `6557aaae5a`, `63972cc537`, `471d197ad1` | host fixtures only; vendor processor and physical deck not tested |
| **NetEase swipe-left Stems and Download** | `internal/stems`, `pkg/providers` | 622 | `ac811515cd` | pending real deck |
| **Shadow copy workers joined on shutdown** | `pkg/webui` | - | `3035cc7dc7`, `39e5942d04` | - |
| **PR #392 SoundCloud web client ID and database repair warning (Djpd66)** | `pkg/providers`, `pkg/dbhealer`: refresh the public ID after 24 h; the latest-started successful refresh wins, and a failed newer refresh does not erase an older success. A busy checkpoint remains a warning | - | `97f723407e`, `28afba3749`, `d783805f3d` | no live SoundCloud session in the supplied reports |
| **Mod Hub validator parity** | `docs/mods`, `pkg/mods` | - | `6ac34787eb`, `88c5dfcaea` | - |
| **Stems Manager (Web Console) and deck `Analyze Again?` prompt** | `internal/stems`, `pkg/webui`, `build_packs.py`: recheck the loaded track at the warning, distinguish a queued render from a refusal, and name refused requests in the Console language | 626–634, 645–646; gaps 36–37 | `6504523835`, `ae5be79ef6` | real-deck acceptance open (see section 1c) |
| **Boot splash never reuses a stock glyph slot for a different digit (stock 5.4.0 printed `5.4.0.4`)** | `tools/splash/splash_tool.py` | 623 | `bff3a6113d` | All three decoded RC1 splashes show 5.4.0.3 |
| **Analysis engine choice: Engine (default) or BeatGridX, first-load hand-off, `Analyze Playlist`, every format Engine plays (PR #445, #290)** | `pkg/analyzer` (one analyzer per request, float32 band peaks, overview bins published once, playlist identity and order), `engine_ui_hook.c` (first-load takeover client: split CR/LF reads, one time budget from the track length, stall watchdog, fall back to Engine), `build_packs.py` (`Profile → Library → Analysis Engine`, `Analyze Playlist`), `pkg/webui`, `i18n.tsv`; BeatGridX MP3 decode about 1.1× WAV (was 4×) | 644 (also 608, 619) | `3eefacc5fa`, `a6cf8512b8` | sandbox: first-load proof 24/24 with the real Engine on Gen-1 `JP07` and SC LIVE 4; `PRIME 4 G2` / `SYSTEM ONE` static only; real deck pending (first load, audio continuity, waveform and key parity) |
| **BeatGridX checks the recording and respects existing grids on first load** | `pkg/webui/analyzer_service.go` | 647–648 | `e7cc8336c2` | Ambiguous downloads are refused; locked and analyzed rows keep their grids. |
| **Stems Manager verifies the same track at hand-off, removal and render** | `pkg/webui/stems_manager.go`, `tools/ui-mod/build_packs.py` | 649 | `760291f932` | USB and SD actions still need the physical retest in gap 37. |
| **BeatGridX R3 P1: a late helper buffer cannot return as success** | `pkg/analyzer/avdec.go`: caller-side Tick-only deadline check after a successful helper read | 650 | `b18e9644fd`, `0e40b8a7de` | ARM race tests passed; no physical-deck timing measurement |
| **BeatGridX R3 P1: an installed decoder restart failure is not beatless** | `pkg/analyzer/local.go`, `pkg/webui/jobs.go`: preserve the helper's actual failure while keeping missing/unsupported decoder answers distinct | 651 | `b18e9644fd` | ARM race tests passed; no physical-deck failure-display check |
| **Color FX: `Color FX Engine` `Classic` / `New`, twelve recreated processors, nine new styles; `Classic` at the measured render rate with a continuous resonant `Filter` and click-free fast moves** | `tools/ui-mod/colorfx/` (portable processors and conformance suite), `engine_ui_hook.c` (bank handover, 30 ms style crossfade, bounded callback copy), `build_packs.py` (`Profile → Playback → Color FX Engine`), `pkg/webui` (setting, Settings Copy), `i18n.tsv` | 637 (also 501, 539) | `dd32bc74e8`, `a212f6ec9b`, `59bf384c04` | RT, Color FX, PX golden and JC11 render pass; real all-in-one listening check pending (44.1, 48 and 96 kHz) |
| **MIXSTREAM PRO family `Reverb` Sweep FX is created again (`NH08`, `NH08S`, `NH10`)** | `engine_ui_hook.c`: one board-gated Engine edit per 32-bit Engine build in the `EDIT_MIXSTREAM_FX` group, exact model plus its own Engine profile, the whole group left stock on any unknown byte; Gen-2 gate expected counts per product | 530 | `8b54ec5e59` | real `Mixstream Pro` / `Pro+` / `Pro Go` listening check pending |
| **#453 SYSTEM ONE settings fit the portrait screen; every EngineX settings page checked at the smallest and largest UI Scale** | `build_packs.py` (the `Layout` view row takes two lines when it does not fit; rows stack their control when it has no room), `tools/az01-packer/doc-shots.sh` and the layout probe | 635, 636; gap 38 | `d5a3d5d78f`, `fc25154275`, `35e31847cc` | real-Engine render matrix `bad=0` (PRIME 4 image at 800×1280 and 1280×800, SC5000, UI Scale 75 % / 110 %, en / zh-Hans / zh-Hant / es); real SYSTEM ONE pending |
| **Player-side Stems: `Re-analyze` / `Delete Stems` in the `Stems` list, `Profile → Library → Stems Processing`, Stems source label** | `build_packs.py`, `pkg/webui` (`/v1/enginex/stems/sources` cached source map, request list), `internal/stems`, `i18n.tsv` | 638–643; gap 39 | `15a4911f1b`, `ae5be79ef6` | tests for the last change set still owed by the lane; real deck pending (SC5000 and PRIME 4 with stemmed tracks) |
| **#336 stalled streaming requests (S24)** | TIDAL requests: 20 s for headers, 45 s overall. First manifest lookup: 50 s. Optional cover: 8 s. Media download: 30 s without progress, not 30 s per track | 625 | `6930caafb0` | no live stalled service or physical deck tested |
| **Gen-2 candidate update checks: SC LIVE 4 and SYSTEM ONE** | `release-gate-gen2.sh`: checks update and restart against each model's image; no change to deck controls | 624 | `1f44fe84c8`, `5fb59fa00a` | sandbox only; SYSTEM ONE live UI not covered |

---

## 1a. Changes since RC1

Mixed-drive consent and backup: `3f6e0e0098`.

- **#458, refresh** (`f4e85d46a0`): when a rekordbox export drops a file or reuses a track number, a native Engine playlist or Prepare list can still need the original track. Keep that row and its memberships. In a synthetic refresh with 497 native playlists, the old logic emptied 75 lists by removing 918 memberships; the corrected refresh retained all 1,340 memberships and every ordering link on two mounts. This is a separate reproduction, not a reconstruction of the reporting drive. It does not restore entries already removed.
- **Exact playlist selection** (`008bd52657`, `de7d9db424`): use the complete hierarchy for a repeated title. On an SC5000 sandbox with 24 shared files, the selected playlist kept two analyzed tracks and processed 22. The other two lists then kept all 24. The dynamic Stems view is not offered as a playlist analysis target.

Commits: `7477f6f246` (header), `d43c556059` (analysis), `4e82e3ae14` (Console translations), `f9ede89c7f` (player Stems).

| Change | Source | Checklist row |
| --- | --- | --- |
| **Playlist header spacing**: the back control and title leave room for the current Analyze Playlist label. | `tools/ui-mod/build_packs.py` | 652 |
| **Playlist and folder Analyze (#290, #445)**: both buttons skip protected tracks and report when there is nothing to analyze. If Engine holds the library open, switch sources without ejecting the drive. The job retries for up to two minutes. | `pkg/analyzer`, `pkg/webui`, `tools/ui-mod` | 653–654 |
| **Console analysis messages (#290)**: track and drive errors appear in the selected language. | `pkg/webui/index.html` | 655 |
| **Player Stems**: the three shortcuts select the native list. Local stemmed tracks show Re-analyze and the player checks deck occupancy and verifies silent removals. | `tools/ui-mod/build_packs.py`, `pkg/webui/stems_manager.go` | 656–659 |
| **Mixed Engine and rekordbox drives (#458)**: [per-drive consent, backup and opt-out](REKORDBOX-MIXED-DRIVES.md), with native playlist and Prepare protection. This does not recover entries already lost. | `pkg/bridge`, `pkg/enginedb`, `internal/cli` | 660–662 |

### 5.4.0.3 r2

| Change | Source | Checklist row |
| --- | --- | --- |
| **Mixstream Sweep FX (#462)**: translate the selected effect to the native type for both channels. | `tools/ui-mod/build_packs.py` | 663 |
| **Community Mod downloads (#457)**: show supported models and versions, validate the archive and leave installation to the user. | `pkg/webui/community_mods.go` | 664 |
| **Exported playlists (#462)**: resolve external member identities in the selected library. | `pkg/analyzer/playlist.go` | 665 |
| **Active source (#462)**: stage results separately and save when writable. A load can use a prepared BeatGridX result. The original switch-source advice above applied before r2. | `pkg/webui/library_analysis_queue.go` | 666 |
| **Linked display (#460)**: show the source tempo and preview a verified grid and overview during loading. | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/build_packs.py` | 667 |
| **Layer changes (#461)**: retain inactive controls on four-deck players and restore the visible columns in deck order. | `tools/az01-packer/layer-switch-sandbox.sh` | 668 |

### 5.4.0.3 r3

| Change | Source | Checklist row |
| --- | --- | --- |
| **Official `usb-4ch-mixer` v1.1.0**: ship the official archive with automatic dual-side player detection in the Mod catalog. | `docs/mods/registry.json`, `pkg/mods` | 669 |
| **Batch flush, `net://` BeatGridX relay & `OA_TRACK` order**: flush/reuse `.batch` files, relay linked `net://` analysis requests to the source player, and emit `OA_TRACK` before `OA_BEATS`. | `pkg/analyzer/batch.go`, `pkg/webui`, `tools/ui-mod/engine_ui_hook.c` | 670 |
| **Browse/Zoom encoder direction**: invert `JogOutput.qml` only for `/Engine/Master/WaveformZoom` so clockwise zooms in and counter-clockwise zooms out with stock detent steps and zero repeat. | `tools/ui-mod/build_packs.py`, `tools/az01-packer/test_ui_mod.py` | 671 |
| **AudioTimeline Rules 8, E37 waveform/peak speedups, interactive CPU 3 guard & real-time external Stems (#460, #197)**: apply MP3/AAC timeline realignment, SIMD waveform/overview/EXA3 acceleration, CPU 3 interactive guard, and external-compute live Stems pipeline. | `pkg/offsetengine`, `pkg/analyzer`, `pkg/beatgrid`, `internal/stems`, `tools/ui-mod/engine_ui_hook.c` | 676–679 |
| **On-deck HTDemucs / EngineX Stems provenance on Desktop-exported USB drives (#478, #479)**: log canonical `.stems` placements in `libengine-ui-hook.so`, bind untagged receipts in `BindRenderedIdentifiers`, and preserve proven EngineX makers in `stemSourceMemory`. | `internal/stems`, `pkg/webui`, `tools/ui-mod/engine_ui_hook.c` | 680 |
| **PR #469 & #470 Track Gain on Load across all 16 models, BS.1770-4 4× True Peak, and dynamic Master Auto-Gain bypass**: add ITU-R BS.1770-4 4× oversampled True Peak ceiling, suppress dynamic `master_gain` while Track Gain is active, and enable Gen-1 mixers, 64-bit AZ04 mixers, and standalone players (`SplitMini` badge + wait-free smoother). | `pkg/analyzer`, `pkg/webui`, `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/trackgain.h`, `tools/ui-mod/build_packs.py` | 681–682 |

### 5.4.0.3 r5

| Change | Source | Checklist row |
| --- | --- | --- |
| **Apple Music → Beatport UAF fix, Beatport cold-boot/catalog/subscription errors, and Gen-2 native Apple Music isolation (#435, #451, #459)**: detach `AIRTouchList` raw `m_model` pointers top-down before stack teardown, make Beatport verify lightweight and refresh-lock cancellable, separate `My Playlists` from `Featured`/`Genres` with clear non-streaming errors, and gate TIDAL-carrier row hiding strictly on `tidal`. | `pkg/providers/beatport.go`, `pkg/webui/tidal_gateway.go`, `tools/ui-mod/build_packs.py` | 683–686 |
| **Faster first-load BeatGridX analysis, progressive overview EOF tail flush, warm cache, and localized pending BPM (#460)**: flush final overview bins on imprecise length hints, cache recent analyses with in-flight locked-grid re-check, match extensionless/`inMusicTempFiles` stems in `deck-load-state`, show localized `Calculating` during pending BPM, and fuse FFT stages. | `pkg/analyzer`, `pkg/beatgrid`, `pkg/webui/analyzer_service.go`, `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/build_packs.py` | 687 |
| **Read-only media fixes, three-value insert popup, and experimental read-only APFS on AZ04 (#477, #466, PR #444)**: restore stock read-only status and streaming notice across `5.4.0`/`5.4.0-sclive4`/`5.4.0-az04` while loading v3.4 and no-library drives without writes, add `Ask when inserted` / `Always read-only` / `Always normal` with a 10 s pre-mount popup, and add opt-in shadow-ext4 read-only `APFS` on AZ04. | `cmd/apfs-shadow`, `internal/apfsro`, `internal/shadowext4`, `internal/shadowmount`, `pkg/webui`, `tools/edisksd-hook`, `tools/ui-mod` | 688–690 |
| **JP21 Pad LED Brightness NoteOn scaling, Desktop Stems icon cleanup, mono `avdec` fallback, and live Stems SHM 0600 hardening (#475, #462)**: scale 2-bit-per-channel NoteOn pad LEDs on SC LIVE 4, omit the `Desktop` label next to the track-list Stems icon, report mono channels for `ffmpeg -ac 1`, and tighten live Stems index permissions to `0600`. | `tools/ui-mod/build_packs.py`, `pkg/analyzer/avdec.go`, `internal/stems/live_index.go` | 691–692 |
| **PRIME 4 G2 LC6000 Deck 3/4 enablement and Apple Silicon MLX HTDemucs worker hardening (#356, #197)**: populate `JC20` in `JP24` `compatibleControllerNames` with verified LC6000 sysfs `realpath` Deck 3/4 routing across USB 1–4 and powered hubs, and add `STEMS_MLX_ATTN` (`fp32`/`fp16`), batched/channel-last stem array normalization, and `auto`-mode runtime PyTorch fallback. | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/lc6000_usb_hub.h`, `tools/stems/worker.py` | 693–694 |
| **Flat 0.316 V / 1.228 V player Line outputs, Reverb Off Tail, CDJ jog nudge curve & max bend, and selectable 48→96 kHz output resampler (#476, #369, #391, #464)**: add `-16.02 dB`/`-4.24 dB` flat Line levels with 20 ms ramps on players, add `Reverb Off Tail` (`Off`/`5-8 s`/`8-12 s`/`Follow Knob`) on armhf consoles, add `Jog Nudge Curve` (`Stock`/`CDJ`) & `Jog Max Bend` (`100%`/`150%`/`200%`) on players, and add opt-in `5.3 Cubic` (`HermitianClippedResampler` with full-scale `S32_LE` scaling) alongside stock `5.4 Sinc` on players. | `tools/ui-mod/phono_output.h`, `tools/ui-mod/reverb_time.h`, `tools/ui-mod/jog_nudge.h`, `tools/ui-mod/src_mode.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui`, `tools/ui-mod/build_packs.py` | 695–698 |
| **Compact EngineX settings steppers, Web Console hierarchy, Track Gain shared selector, and 7-inch player readouts (#1216)**: opt EngineX multi-choice `ListEntry` rows into the compact Color FX-style stepper with wraparound, group Web Console settings with concise four-language descriptions and a compact language picker, and enlarge Quantize icon and pitch readout on landscape 7-inch players. | `tools/ui-mod/build_packs.py`, `pkg/webui/index.html`, `pkg/webui/index_i18n_test.go` | gaps 43–46 |
| **Gen-1 responsiveness, four-level Performance Mode (`Standard`/`Club`/`Minimal`/`Ultra`), and hidden opt-in Gen-1 Turbo (`perf2`)**: lazy-load shadow/hint QML layers, adapt idle polling and `deemixd` lazy startup, yield background workers during UI activity with cool-mains boost, add four-level Performance Mode gating across `hook_features.h`, `engine_ui_hook.c`, `engine-ui-guard`, `enginex-perf-tune`, `pkg/webui`, and the 7-file Ultra pack, migrate legacy `minimal-club-mode`, and add hidden lab-only RK3288 Turbo DTBO/thermal-cap/fallback tooling. | `pkg/webui/perf_mode.go`, `internal/cli/deemixd.go`, `tools/ui-mod`, `rootfs-overlay/etc/enginex/engine-ui-guard`, `rootfs-overlay/usr/local/bin/enginex-perf-tune`, `tools/az01-packer/gen1_turbo.py`, `tools/diagnose/turbo-stress.sh` | 699–701 |
| **DVS timecode vinyl/CD deck control on all-in-one units (`#333`), `#295` evidence, and continuous `±8%` pitch-fader resolution**: add per-deck DVS selectors (`Off`/`Auto`/`Serato`/`Traktor`/`Pioneer`, default `Off`, hidden on standalone players), lock-free SPSC capture tap with zero-leakage input muting in `engine_ui_hook.c` (`dvs_rt.h`), standalone GPL-3.0 `enginex-dvsd` daemon (`third_party/xwax/` isolated from `libengine-ui-hook.so`), lazy supervisor and QML scratch follower (`ExternalScratchWheel*` + `/Track/SetSongPosition`), and continuous piecewise-linear ramps between whole-BPM `SpeedSlider` plateaus at `±8%`. | `third_party/xwax`, `tools/dvs`, `tools/ui-mod/dvs_rt.h`, `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/build_packs.py`, `pkg/webui/dvs_supervisor.go`, `pkg/webui/ui_settings.go`, `tools/az01-packer` | 702–703 |
| **Keyboard layout Mods (`#331`), PX Beat FX `FX Bands`/`Feedback`/`Rate` wiring (`#342`), and PR `#454` comparison**: ship English-only base keyboard layout (`en_US`) with stock fallback and official `keyboard-russian` / `keyboard-hebrew` (bundling `NotoSansHebrew-Regular.ttf` under `OFL.txt`) declarative-QML Mods persisted via `mods-keyboard-overlay`; hook `ChannelDJFx` `FilterCutoff` (`cut1`/`cut2`) and `Effect::setParameter` (`Parameter`/`Rate`/`FilterCutoff`) into `sc_pfx_process_bands()` with a wet-path 2-pole Butterworth SVF on `5.4.0` and `5.4.0-sclive4`; PR `#454` Color FX items remain superseded by `tools/ui-mod/colorfx/` (`Row 637`). | `docs/mods/`, `pkg/mods/mods.go`, `pkg/webui`, `rootfs-overlay/etc/enginex/engine-ui-guard`, `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/fx_selector.h`, `tools/ui-mod/pioneer_fx.h`, `tools/ui-mod/build_packs.py` | 704–705 (and 606, 637) |
| **Opt-in Akai LPD8 control Mod (`PR #437`, credited to Javi Saenz / JaviLabarumDJ)**: retain the standalone LPD8 MIDI daemon and local Web/Qt control surface (`rmx-lpd8`) with Engine audio DSP and shared PCM sample publication intentionally disabled (`enabled=0` forced off; stock Engine audio untouched; review recorded in `review/PR-437.md`). | `docs/mods/src/rmx-lpd8/`, `tools/enginex-rmxd/`, `tools/ui-mod/rmx_shm.h`, `review/PR-437.md` | 706 |
| **Live set tracklist across all-in-one and linked standalone players (`#199`)**: add `pkg/stagelinq` and `pkg/tracklist`, wire broadcast / `Auto Tracklist on Record` sessions, onset metadata (`scDeckAudibleOnMaster`), `/peer/tracklist` replication, `/api/tracklist` + `/api/tracklist/export`, and WAV sidecars while keeping `#268` export intact. | `pkg/stagelinq`, `pkg/tracklist`, `pkg/broadcast`, `pkg/webui`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv`, `docs/design/199-live-stream-tracklist.md` | 707 |
| **Installer Mode-C 96 MiB `/data` image and bundle budget gates (`#116`, `#244`)**: cherry-pick `521ce8d6f` (without splash art or `packs/shared` dedup) to raise `azDataSize` to `96 MiB` (`85.79 MiB` usable, single block group + `4 MiB` journal), enforce the `77 MiB` unpacked / `64 MiB` compressed build caps in `build-data-bundle.py`, and add Mode-C margin/overflow and `96 MiB` `datagrow` kernel/unit tests. | `cmd/enginex-installer`, `internal/datagrow`, `tools/az01-packer/build-data-bundle.py`, `tools/az01-packer/test_data_bundle.py` | 708 |
| **JP21 FX LED levels and track-load FX selector guard (`#481`)**: preserve JP21 2-bit active LED levels (`>= 2`) across all six Pad LED Brightness steps (`100/80/60/50/40/20%`) and add a 750 ms `scFxTrackLoadGuard` timer in the shared FX selector so transient Engine-owned type notifications during track load never send an unsolicited `fxMode=0`. | `tools/ui-mod/build_packs.py`, `tools/ui-mod/test_az04_hook.c`, `tools/az01-packer/test_ui_mod.py` | 709 |
| **RGB → 3-Band waveform overview preservation, self-healing recovery, and read-only display fallback (`#480`)**: in `engine_ui_hook.c` (`HF_ALWAYS` across `5.4.0`, `5.4.0-sclive4`, and `5.4.0-az04`), complete `OfflineAnalyzer` RGB-only passes (`prefs[12]==1`) with genuine 3-Band + RGB overviews behind the `QMetaObject::activate` GOT filter while dropping `OA_TRACK`/`OA_BEATS` and rewriting `OA_DONE` to `-1.0`, patch `LoadedTrackData::analyze`'s skip-guard to check both `m_rgbOverview.m_length` and `m_overview.m_length` so pre-broken 5.3.0.2/5.4.0.3 tracks heal on next writable load, and add a pure read-only fallback in `WaveformOverviewItem::updatePaintNode` so Deck overview and Track List mini waveforms (`#337`) draw immediately in 3-Band mode with zero writes on read-only media. | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/test_overview_rgb_3band.c`, `tools/ui-mod/test_az04_hook.c`, `rootfs-overlay/etc/enginex/libengine-ui-hook.so`, `rootfs-overlay/usr/local/lib/enginex/libengine-ui-hook.so` | 710 |
| **Official `dual-os-switch` Mod (`v1.0.0`) and minimal off-by-default core switcher (`#482`)**: ship the standalone static Go `dual-os-helper` (`armhf` + `arm64`, zero Python, `127.0.0.1:17847`) and QML overlays (`DayModeEnable.qml`, `HardwareCheck.qml`, `Panel.qml`) as an official Mod package (`docs/mods/packages/dual-os-switch-1.0.0.tar.gz`) backed by the inert-by-default core `enginex-rkb.service`, `enginex-rkb-switch` contract validator/runner, and Mod-gated `/api/rkb-switch` proxy with automatic `engine.service` rollback and `Server.restartEngine()` guard while `/run/enginex/rkb-active` is set. | `docs/mods/src/dual-os-switch/`, `docs/mods/packages/dual-os-switch-1.0.0.tar.gz`, `docs/mods/registry.json`, `rootfs-overlay/etc/systemd/system/enginex-rkb.service`, `rootfs-overlay/usr/local/bin/enginex-rkb-switch`, `pkg/webui/rkb_switch.go`, `tests/test_rkb_switch.sh`, `tools/mods/build_official_mods.py` | 711 |
| **SoundCloud Go+ via stock Engine `SoundCloud` alongside `"SoundCloud (EngineX)"`, JWT sign-in validation, masked manifest logging, and HTTP 403 deck error banners (`#484`)**: unhide stock Engine 5.4.0 `SoundCloud` (`denondj.soundcloud.com`/`numark.soundcloud.com` via inMusic SSO) while relabelling EngineX's gateway row to `"SoundCloud (EngineX)"` (mirroring `#323` Apple Music), inspect JWT `exp` claims and `subscriptions`, validate pasted tokens via `/me` even when username is provided, refuse DRM-encrypted HLS and `SNIP` previews without decryption, log masked manifest upstream details, and return HTTP `403` + localized TIDAL `userMessage` instead of `502` `"Unknown Error"`. | `pkg/providers/soundcloud.go`, `pkg/providers/soundcloud_484_test.go`, `pkg/webui/jobs.go`, `pkg/webui/tidal_gateway.go`, `pkg/webui/ui_login.go`, `pkg/webui/phone_pages.go`, `pkg/webui/soundcloud_484_test.go`, `tools/ui-mod/build_packs.py`, `tools/az01-packer/test_ui_mod.py` | 712 |
| **5% steppers for Sampler Volume and Bluetooth Device Volume (`#483`)**: add `- value +` 5% (`0.05`) steppers snapped and clamped to `0–100%` in Control Center (`SamplerVolumeLevel.qml`, `BluetoothVolume.qml`) and `BluetoothSelect.qml`, matching the Color FX stepper tile layout while keeping stock Engine volume properties as write targets. | `tools/ui-mod/build_packs.py`, `tools/az01-packer/test_ui_mod.py` | 713 |
| **On-deck Hot Cue comments editor with Read-only media refusal (`#485`)**: add eight Hot Cue comment slots in `TrackInfo.qml` wired to reactive `TextInputDialog` properties (keeping `TrackInfo` open while editing) and Engine's live `QuickCueNName` (written only after backend acceptance), preserve existing cue color / volume-lock / pending-queue / `tmp.Sync()` ordering / literal track matching in `pkg/webui/hotcues.go` and `pkg/enginedb/pending.go`, and refuse edits cleanly (HTTP `403`, zero live or disk mutations) under `read_only_media=always` or read-only mounts (`ST_RDONLY` / `EROFS`). | `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv`, `tools/az01-packer/test_ui_mod_issue485.py`, `pkg/webui/hotcues.go`, `pkg/webui/hotcues_test.go`, `pkg/webui/track_metadata.go`, `pkg/enginedb/pending.go` | 714 |
| **JP21 FX Enable LED replay across the assignment QML engine boundary (`#481` round 3)**: after `FX Off on Track Load` clears `/Engine/Mixer/ChannelN/DJFx/Active`, `scClearLoadedFx()` pulses `/GUI/Scripted/EngineXFxLedReplay` and the patched assignment-side `DJFxActivate.qml` re-invokes each stock `FX Enable LED`'s own `send()` method without adding an alternate LED transport. | `tools/ui-mod/build_packs.py`, `tools/az01-packer/test_ui_mod.py`, `tools/az01-packer/fx481-assignment-probe.qml` | 715 |
| **Drive Load Profile Prompt mode (`#487`)**: add `profileLoadMode` (`ask` default, `always_yes`, `always_no`; persisted as `profile_load_mode=` only when non-default) to Settings → Device (`Load Profile Prompt`) and the Web Console in 4 languages, routing `always_yes` through the existing filtered `usb-prepare` + stock `loadPreferences()` path and `always_no` to prompt dismissal without importing. | `pkg/webui/ui_settings.go`, `pkg/webui/ui_settings_test.go`, `pkg/webui/index.html`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/settings_copy.qml`, `tools/ui-mod/i18n.tsv`, `tools/az01-packer/test_settings_copy_ui.py`, `tools/az01-packer/test_ui_mod.py` | 716 |

### Development follow-up (not shipped in r3)

| Change | Source | Regression |
| --- | --- | --- |
| **Color FX (#454)** | One list of 17 styles, including Low Cut Echo and Mobius Saw. Older assignments keep their names; mixer presets use the current processors regardless of the retired engine flag. | 637 |
| **FX Off on Track Load (#468)** | Channel-only FX switch in the UI pack and console | 672 |
| **Read-only media (#466)** | edisksd mount policy, applied on insertion | 673 |
| **EQ / Stems indicators (#463)** | Live channel status by Quantize | 674 |
| **rekordbox USB round trip (`b7c399a`, `677fd0f`, `33f3539`)** | Preserve paired Device Library files while writing deck cues, recover interrupted writes, and verify FAT flush on eject | 675 |

## 1b. Deferred to 5.4.0.4

- **Startup animation, #489 SoundSwitch quick access and #490 waveform tap preview** were not in `v5.4.0.3-r5`. The animation was reverted before the r5 build; #489 passed code review and the full UI suite but its real-Engine renders were incomplete; #490 is being rebuilt to the maintainer's final behaviour: tapping the cover keeps previewing as today, and a new option, off by default, lets one tap on a track's waveform preview from that point on any row.
- **Stems Click Action setting, provenance map and queue-based Stems Manager (lane D, branch `lane/d-stems-manager`)** was removed from 5.4.0.3 (reverts of the round 2 and round 3 merges). It failed three cross-family reviews, with P1 findings on delete and recalculate safety, and needs real-deck verification before it ships. Its checklist row and Automated Test Gaps entry were dropped; rows 622-624 were renumbered to 621-623.

## 1c. Included in this release: simple Stems Manager and `Analyze Again?`

- **SC5000 field corrections (656–659)**: nested Stems shortcuts select the drive's native list. The swipe label on local tracks with Stems is `Re-analyze` in all playlists. A loaded track can have only a network path. The player checks that path as well, refuses uncertain or loaded targets, and verifies the selected output and original audio when Engine omits the removal event.

- **What changed**: `Library → Stems Manager` and the deck's `Analyze Again?` prompt work on one track at a time. The deck rechecks the track before accepting the removal warning. A loaded track or an unknown deck state blocks removal; duplicate library IDs and linked library databases stay visible but are not actionable. The Console warns before deleting **or** recalculating Engine DJ Desktop Stems. `Delete` does not start a render. For `Recalculate`, “Stems deleted, analysis started” means Engine queued the render, not that it finished. If Engine does not queue it, the message says the old Stems were deleted and new analysis did not start.
- **Review rounds (rows 645–646 and 649)**: rows on a read-only drive and Stems files named after an origin that two tracks of one library carry are listed with their reason and no actions, like twin and linked libraries, tracks with missing audio and drives the deck cannot identify. The Console names the same Stems maker as the deck, flags unconfirmed requests after a restart, and says when the deck has not asked for requests for two minutes; all in English, Simplified Chinese, Traditional Chinese and Spanish.
- **Tests**: `pkg/webui/stems_manager_test.go` (listing, exact-identity requests, cross-origin refusal), `tools/az01-packer/test_stems_manager_qml.py` and `test_stems_reanalyze_qml.py` (the deck flow on mocks), and the real-Engine smoke sandbox `stems-reanalyze-sandbox.sh`.
- **Review status**: The two previously English-only refusal reasons (“track not identified” and “already queued”) have messages in English, Simplified Chinese, Traditional Chinese and Spanish. Host tests do not establish how a real deck times its removal warning, identifies the track or signals that removal finished. Acceptance still needs stemmed tracks on SC5000, PRIME 4 and, when available, an AZ04 deck (checklist gap 37).

## 1d. Additional changes: what is proven and what is not

- **Analysis engine choice (PR #445, #290)**: Engine stays the default and an explicit `Analyze` with `Engine` selected is answered with Engine's own analysis. The first-load proof (24 checks: BPM, grid, overview, `isAnalyzed`, deck BPM and stored trackData equal to the service's) passes 24 of 24 on Gen-1 `JP07` and SC LIVE 4 with the real Engine; before the fix one check failed on every combination, because trackData band peaks were written as float64 and Engine stores float32. At a deck-class CPU cap (18 % of one core) BeatGridX's final result takes 8.0 s (30.9 s before the incremental overview); uncapped 1.8 s (6.8 s). A stream that stops or exceeds its time budget hands the track back to Engine. One load in about 36 once ended with `bgx-replayed` and `isAnalyzed=0` on an older hook and service and did not recur: the real-deck check watches for it. `PRIME 4 G2` / `SYSTEM ONE`: static checks and the hook installing in the real OfflineAnalyzer only, since that Engine does not start in the sandbox.
- **Color FX**: the twelve processors pass the conformance suite (block-size invariance, reset, rate change, mono and stereo, hostile input, no allocation, lock or I/O), the two-thread handover test under ThreadSanitizer, the RT budget and callback tests, and the PX golden set. `Classic` is the default and is never written to the settings file. When the output sample rate changes, `New` can fade to dry audio until the wet signal returns, normally within one 80 ms check (250 ms on the fallback check). A worker prepares the effect outside the audio callback; resets clear some buffers and mark others empty until new samples overwrite them. Not proven: the sound on a real all-in-one.
- **MIXSTREAM PRO `Reverb` Sweep FX**: proven on the real Engine binaries (edit sites and surrounding bytes pinned; group left stock on one unknown byte; model and profile must match). Expected applied counts: Gen-1 `NH08` 33; Gen-2 `NH08S` / `NH10` 35, `JP21` 36, `JC11S` / `JP11S` / `JP20` 33. Not proven: that the effect is audible on a real unit (the sandbox has no FX audio path).
- **#453**: stock's own Layout row fits 800 px; ours (five views plus `Save View`) was 948 px and widened the whole page. The fix keeps stock's look on landscape at 100 % and below. Not proven: a physical SYSTEM ONE (the render uses the PRIME 4 image's 32-bit Engine at SYSTEM ONE's size).
- **Player-side Stems**: the actions use the same guards as `Analyze Again?` (exact track pinned when the question opens and compared again before removal and before rendering, refused while loaded on any deck, one at a time). Only the queue event that names this very track confirms a render. Not proven: Engine's real queue-name forms and timing on a deck (gap 39).

---

## 2. Verification & Release Gate Results

### 2.1 Automated suites

**Final checks (December 13, 2026):** The UI suite passed all 556 tests. The combined documentation, Console and Stems suite passed 199 checks and the mods suite passed three. The revised bridge and CLI, Engine database, Stems, analyzer and Web Console packages passed their ARM race runs. Checked Go formatting, vet and the armhf build. A disposable 768 MiB FAT32 volume exercised the mixed-drive controls, backup validation and record preservation. The original 2,007 tracks, 497 lists and 13,761 entries were byte-for-byte unchanged before consent. The approved import and refresh preserved all 13,761 native memberships.

**RC1 checks:** On the merged code, `gofmt -l .` was clean, `go vet ./...` and the armhf cross-build passed. A fresh `go test -race -count=1 -timeout 40m` passed all tests in `internal/stems/...`, `pkg/analyzer/...` and `pkg/webui/`. The UI suite passed 553/553 with both Chromium relay cases. Of 194 docs, Console and Stems tests, one flagged missing reasons for disabled actions. The updated release notes and test now cover missing audio and drives that cannot be identified; 194/194 passed on rerun, plus three mods tests. Only documentation and the docs regression test changed between the race run and the build.

**Earlier integration evidence:** The following broader suites ran during Phase A. Later checks supersede them where indicated.
- **Go:** `gofmt -l .` clean; `go vet` clean on all packages. The full `-race` run (80 min limit): 62 of 63 packages passed on the first run. `pkg/bridge` `TestIssue394ExclusiveJoinsCleanerOnReplacedStick` failed 1 time in 30 on this tree and 2 in 30 on `origin/main`: a test that checked the watcher lock a moment too early. The test now retries for up to a second. A mutation that really holds the lock across the join still fails it 3 of 3 times, and 200 of 200 race runs pass. After the fix, the whole of `pkg/bridge` passes `-race`.
- **Packer suite** (`python3 -m unittest discover -s tools/az01-packer`): 1123 tests, 7 skipped, 1 error. The three Web Console node tests passed the page's whole translation table to `node -e`, which is now over Linux's 128 KiB single-argument limit; they now feed the same script to `node` on stdin. `test_ui_mod` alone on the final tree (with the screenshot tools merged): 547 tests OK, 2 skipped.
- **Other Python:** `tools/ui-mod` (real 5.4.0 QRC) 84 OK; `tools/stems` 79 OK (1 skipped); `tools/splash` 14 OK; `docs/mods/test_mods.py` 3 OK; `tools/dev/test_renumber_checklist.py` 13 OK, with `renumber_checklist.py --check` changing 0 files; `test_regression_checklist_shape`, `test_docs_audit`, `test_rename234_names` and `test_docs_5403_labels` OK.
- **`tests/test_rootfs_overlay.sh`:** 57 of 57 PASS.
- **C tests in release-workflow section 2:**
  - `test_dsp_smooth` passes plain, with ASan/UBSan and with TSan.
  - `test_rt_budget` and `test_rt_callback` (plus `selftest`) pass native and armhf.
  - `test_az04_hook` passes against the SYSTEM ONE 5.4.0 Engine.
  - `test_stems_feature` (armhf) passes against the SC5000, SC LIVE 4 and PRIME 4+ 5.4.0 Engines (77 PASS lines).
  - `test_edisksd_hook` passes, plus `--mounts` under `unshare -m`.
- **Other C tests the checklist names**, each built as its file header says (native and/or armhf, sanitizers where named), against the stock 5.4.0 gen1, sclive4 and az04 Engines. All pass:
  - Color FX module `run_tests.sh` (native and armhf) and the hook-side Color FX tests (13 runs);
  - `test_fx_selector.sh` (Pioneer FX, DSP, Jet Flanger, flanger scope, reverb time, PX golden);
  - `battery_brightness`, `bt_out`, `gen2_img`, `hide_title_stems`, `hook_features`, `lc6000_usb_hub`, `link_socket`, `mic_live`, `mixstream_hook`, `perf_optimizations`, `phono_output`, `profile_sso`, `recording_usb_guard`, `rekordbox_browse`, `roll_triplets`;
  - `s8`, `s9`, `s12` and `s13`;
  - `sclive_aux`, `shadow_analysis`, `shadow_master`, `shadow_position_follow`, `stagelinq_wlan`, `stems_encode`, `stems_folder_row`, `stems_import_only`, `tap4_hook`, `uuid_overview_hook`, `waveform_guard`.
- **Three of those failed first, all in test code; each is fixed and rerun native and armhf:**
  - `test_mic_live` and `test_phono_output` read the build host's own sound cards. A host with a loopback card has card 0 "Loopback", which the board gate rightly rejects; these failed on `origin/main` too. They now start on a missing sysfs root.
  - `test_roll_triplets` still expected the Mixstream gate to accept every Mixstream model on any Engine profile. This release made it exact (NH08 on 5.4.0, NH08S and NH10 on 5.4.0-sclive4). The test now checks each model on its own profile, plus the swapped pairs.
- **Gen-2 5.4.0 bootstraps:**
  - SC LIVE 4: PASS (33 edits, UI pack loaded).
  - PRIME 4+ `JC11S`: PASS (33 edits).
  - PRIME 4 G2 / SYSTEM ONE `AZ04=1`: PASS (28 edits).
- **Deck plugin library:** The Phase A hook was replaced after the Color FX changes. Two clean armhf builds matched, SHA-256 `2af051b639899e8534261b023ebf46871a9c51302a364ea5187a4e1941374cdc`. RC1 uses those same bytes. Phase B passed native, armhf and ASan/UBSan module runs, 18 plugin variants, and both RT tests on native and armhf.
- **Layout check (#453, repeated with the round 4 probe in Phase B)** with the real Engine (`doc-shots.sh` overlap probe, 4 languages):
  - SC5000 `JP07`: 50 rows across 27 measured views;
  - PRIME 4 `JC11`: 61 rows across 32 measured views;
  - both: `bad=0 uncovered=0 lost=0`, no QML parse error.
- **Sandbox and deployment scripts:** all PASS.
  - Scripts: `test_boot_safety.sh`, `test_battery_power_opt.sh`, `test_backend.sh`, `test_backend_private_flag.sh`, `test_tier2_arch_guard.sh`, `test_build_release_only_group.sh`, `test_sclive_rootfs_layout.sh`, `test_rekordbox_unwind.sh` and `tools/dev/test_integrate.sh`.
  - Official Mods in the SC LIVE 4 and SYSTEM ONE 5.4.0 rootfs (`test_mods_chroot.sh`).
  - The analyzer client's conformance with the Go service (`test_analyzer_conformance.sh`).
  - The Color FX harness, native and armhf.
  - The gate's ELF loader audit (`test_elf_loader_audit.sh`) on the three 5.4.0 base rootfs.
  - Controller-side QML compile in each board's stock 5.4.0 Engine (`test_controller_qml_compile.sh`): 14 boards; 137 of 142 files compile with the pack, the same as stock.
  - The Beat Jump pads sandbox.
- **Fixed on the way:**
  - `test_backend.sh` still expected the one-click installer's old `--stems` texts. The official Engine Stems mode (#440) changed them, and no listed suite runs this script.
  - The QML compile check booted the lab's 5.3.0 images, whose qrc the pack builder refuses. It now runs on the 5.4.0 base.

### 2.2 Regression checklist walk
Rows `600`–`662` are new in this release:
- `600`–`611`: earlier 5.4.0.3 rows;
- `612` #448; `613` #447; `614` #350; `615` #435; `616` #451;
- `617` PR #441; `618` #436; `619` BeatGridX runtime; `620` Gen-2 APFS;
- `621` official Stems worker (PR #440); `622` NetEase swipe-left; `623` boot-splash glyph fix; `624` Gen-2 release gate; `625` stalled streaming loads (#336 S24);
- `626`–`634`: Stems Manager and `Analyze Again?`; `635`–`636`: #453; `637`: Color FX Engine; `638`–`643`: player-side Stems; `644`: analysis engine choice; `645`–`646`: Stems Manager review rounds; `647`–`648`: analyzer recording identity and first load; `649`: Stems Manager track identity; `650`–`651`: helper deadlines and decoder restart failures.

- 652–659: playlist layout, selected path and job outcomes, localized refusals and player Stems actions.
- 660–662: mixed-drive consent and native playlist preservation (#458).

Row `530` gained the MIXSTREAM PRO `Reverb` construction.

**Walk: 653 rows — 545 PASS, 107 WARN, 0 FAIL, 1 DECK only.** All 63 additions from 600 through 662 passed their automated coverage. Appendix A combines the new runs with earlier integration evidence for unchanged areas. A passing test does not establish physical-deck behavior.

- The remaining warnings refer to missing, renamed, manual or unavailable checks. See Appendix A for individual reasons.
- The JP07 full-storage sandbox passed 169 checks on the final signed image.
- 108 rows include a physical step. The release-specific checks appear in section 4.

### 2.3 Final upgrade gates (`5.4.0.3` → `v5.4.0.3-r3`, build `ae145f19ae27402461fd15d80f19d8e8caac5add`)

| Model | Board | Exit | Passed | Failed | Engine edits |
| --- | --- | --- | --- | --- | --- |
| SC5000 | JP07 | 0 | 218 | 0 | 22 |
| SC6000 | JP13 | 0 | 218 | 0 | 22 |
| PRIME 4 | JC11 | 0 | 218 | 0 | 31 |
| SC LIVE 4 | JP21 | 0 | 200 | 0 | 36 |
| SYSTEM ONE | RMZ2 | 0 | 156 | 0 | 28 |

All five sandbox gates passed on the signed `v5.4.0.3-r3` build (1,010 checks, zero failed checks), and the JP07 full-storage sandbox passed 169 checks with zero failures. `tools/az01-packer` ran 1,181 unit tests (1,180 passing on the exported tree; the pre-5.3.0.5 role-file fallback in `docs/mods/src/usb-4ch-mixer/feature.go` was added to `tools/az01-packer/rename234_allowlist.json` and re-verified clean). With the actual PRIME 4+ image names, the gate selector chose `JC11S`, 33 Engine edits, and 21 DSP guards (product-count check, not a sixth upgrade).

On SYSTEM ONE the sandbox lacks the deck's OP-TEE secure element. The hook, patch counts, services and endpoints were checked. Engine stopped before the UI, so the live screen, Engine liveness, offline analysis scheduling, UI bytecode generation and UI-ready safe-mode behavior remain unverified.

### 2.4 Final images and splash

- SC5000, SC6000 and PRIME 4 unpacked with `"verified": true`. Each reported version `5.4.0.3`, release tag `v5.4.0.3-r3` and the rebuilt hook (`11b0bf04c948dcc91d7137b9f591052620a8bf01994b5306066617a9663456ab`) at both installed paths.
- Each Gen-1 group shares one image digest: SC5000/SC5000M/PRIMEGO, SC6000/SC6000M and PRIME4/PRIME2/MIXSTREAMPRO.
- The three decoded boot pictures (`JP07`, `JP13`, `JC11`), all four JP07 UI packs and all 32 Gen-2 language packs match `docs/assets/boot-splash-enginex.png` byte for byte. The picture is upright and reads `5.4.0.3` at bottom right. PNG SHA-256: `b55a5a38c4bcee05a753f818ea4c3e418b930544cc0784fbae81f4e33e7a0044`.

---

## 3. Release Artifacts SHA-256 (`v5.4.0.3-r3`, 20 Artifacts + `RELEASE-TAG.txt`)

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


---

## 4. Physical verification scope

Both SC5000 units ran RC1. The repeat power-on timings were 42 seconds on the left and 38 seconds on the right. The new image includes changes since that session. Physical retests still open:
- Boot-time saving, slow-USB recording Stop/Eject/Power Off, Engine Link drop (#360), battery-boot brightness (#350), Beatport switch (#435) and offline library (#451).
- Fine Tempo `Shift` chord (PR #452), Hide Roll Triplets prompt (#448), Sync Guard (#447), LC6000 behind a hub (#436), PX effects on PRIME GO (#342).
- APFS read-only on a real 32-bit Gen-2 deck (PR #370), BeatGridX import (PR #445), NetEase swipe-left (row 622).
- Stems Manager and `Analyze Again?`: with Stems made by Engine DJ Desktop, the deck and EngineX, check the source labels, the Desktop warning for both actions, and loading the track while a warning is open. Check that Delete only removes, and that Recalculate removes the selected track's Stems and actually starts a new render. Compare the Console status with the deck; “analysis started” is not proof of a completed file (SC5000, PRIME 4 and, when available, AZ04).
- Analysis engine: with `Profile → Library → Analysis Engine` = `BeatGridX` on `JP07`, SC LIVE 4 and, when available, `SYSTEM ONE`, load a never-analyzed track from USB: no stock grid flashes, no audible interruption, the progress-bar waveform grows from the start, BPM / grid / key land and `isAnalyzed` is set; with `Engine` the result is stock. `Analyze Playlist` on an external drive.
- Color FX (all-in-one only): `Classic` and `New` by ear, `Dub Echo`, `Space` and `Filter` fast moves and a `Filter` → `Space` change; each new style once; back to `Classic`. MIXSTREAM PRO `Reverb` Sweep FX audible on `NH08` (and `NH08S` / `NH10` if at hand), other Sweep FX and Beat FX unchanged.
- #453: a physical SYSTEM ONE `Layout` page at UI Scale 75 % and 110 %.
- Player-side Stems: both swipes in the `Stems` list on a stemmed track, the refusal while it is loaded, the source label for Stems made by EngineX, the deck and Engine DJ Desktop, and the Stems job-name journal line (gap 39).
- Boot picture: after flashing the final image, the boot splash shows `5.4.0.3` (a deck push does not replace the splash partition).
- Standard `[NO AUTOMATED TEST]` items: manual dual-deck `MASTER` handoff, stock `LOAD` streaming playback, physical LED check.

## 5. Issues commented or closed
See section 1 for issue scope. A sandbox pass does not mean the original reporter confirmed the fix.

## 6. Build-host cleanup

Keep release artifacts and upgrade baselines separate from the disposable test workspaces.

---

## Appendix A. Regression checklist walk, per row

Evidence: Go packages, Python suites, C and shell tests, and the five upgrade gates. Rows marked + deck step also require manual checks.

| Row | Status | Evidence in this run | Notes |
| --- | --- | --- | --- |
| 1 | PASS | py:test_ui_mod.py | + deck step |
| 2 | PASS | go:pkg/webui, py:test_ui_mod.py, test_shadow_master.c | - |
| 3 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 4 | PASS | py:test_ui_mod.py | - |
| 5 | PASS | py:test_ui_mod.py | - |
| 6 | PASS | go:pkg/providers, go:pkg/webui, test_rootfs_overlay.sh, test_stems_feature.c | gate (5.4.0.3); + deck step |
| 7 | PASS | test_rootfs_overlay.sh, test_stems_feature.c | gate (5.4.0.3) |
| 8 | PASS | test_rootfs_overlay.sh | - |
| 9 | PASS | suite:tools/az01-packer, py:test_ui_mod.py | - |
| 10 | PASS | py:test_ui_mod.py | - |
| 11 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 12 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 13 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 14 | PASS | go:pkg/enginedb, go:pkg/webui | - |
| 15 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 16 | WARN | go:pkg/webui, py:test_ui_mod.py, test_rootfs_overlay.sh | no py DeckTabs |
| 17 | PASS | py:test_rootfs_audit.py | gate (5.4.0.3) |
| 18 | WARN | go:pkg/webui, py:test_az01_packer.py, py:test_data_bundle.py, test_gen2_systemd_activate.sh:needs a real systemd container (podman --systemd); not run | test_gen2_systemd_activate.sh needs a real systemd container (podman --systemd); not run; gate (5.4.0.3) |
| 19 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh | - |
| 20 | PASS | py:test_ui_mod.py | gate (5.4.0.3) |
| 21 | WARN | go:pkg/webui, py:test_ui_mod.py | no py SplashScreen; gate (5.4.0.3) |
| 22 | PASS | py:test_ui_mod.py, test_az04_hook.c | + deck step |
| 23 | WARN | test_fx_selector_native.c:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_pioneer_selector.c | test_fx_selector_native.c harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run |
| 24 | PASS | test_sclive4_bootstrap.sh, test_sclive_aux.c | - |
| 25 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py, test_sclive4_bootstrap.sh, test_stems_feature.c | - |
| 26 | PASS | go:pkg/enginedb, go:pkg/prolink, go:pkg/rekordbox, test_rootfs_overlay.sh, test_edisksd_hook.c | gate (5.4.0.3) |
| 27 | PASS | go:pkg/mods, go:pkg/webui, py:test_mods.py | - |
| 28 | WARN | go:pkg/webui, py:test_fx_ms_ui.py, test_fx_selector_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_fx_selector.sh, test_px_off_golden.c | no py test_master_golden; test_fx_selector_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run |
| 29 | PASS | py:test_ui_mod.py | - |
| 30 | PASS | py:test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.3) |
| 31 | WARN | go:internal/cli, go:pkg/webui, py:test_az01_packer.py, py:test_data_bundle.py, py:test_ui_mod.py, test_rootfs_overlay.sh, test_gen2_systemd_activate.sh:needs a real systemd container (podman --systemd); not run, test_timesync_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run | test_gen2_systemd_activate.sh needs a real systemd container (podman --systemd); not run; test_timesync_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run |
| 32 | PASS | go:internal/testlibrary, py:test_ui_mod.py, test_rootfs_overlay.sh | gate (5.4.0.3); + deck step |
| 33 | PASS | go:pkg/webui, py:test_ui_mod.py, test_boot_safety.sh, test_rootfs_overlay.sh | gate (5.4.0.3) |
| 34 | WARN | go:internal/audioheader, go:pkg/bridge, go:pkg/compat, go:pkg/enginedb | no Go TestIssue178MP3OffsetClassesAndExistingLibraryResync |
| 35 | PASS | suite:tools/az01-packer, py:test_ui_mod.py | - |
| 36 | PASS | test_rootfs_overlay.sh, test_stems_feature.c | - |
| 37 | PASS | go:pkg/mods, py:test_mods.py, test_mods_chroot.sh | - |
| 38 | PASS | py:test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.3); + deck step |
| 39 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 40 | WARN | - | no automated test named |
| 41 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 42 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 43 | PASS | go:docs/mods/src/dmx-studio, go:pkg/mods, go:pkg/webui, py:test_ui_mod.py, test_mods_chroot.sh | + deck step |
| 44 | PASS | test_edisksd_hook.c | - |
| 45 | PASS | go:pkg/webui, test_edisksd_hook.c | - |
| 46 | WARN | suite:tools/az01-packer, go:pkg/bridge, go:pkg/webui, py:test_ui_mod.py | no Go TestLibraryStatusEndpointAndSkeletonRejection; no Go TestHasPopulatedLibrary |
| 47 | PASS | test_edisksd_hook.c | - |
| 48 | PASS | test_edisksd_hook.c | - |
| 49 | WARN | go:pkg/bridge | no Go TestLargeLibraryGetsItsCuesLoopsAndGridOnTheNextMount; no Go TestLargeMountIncrementalSyncAddsNewTracksAndPlaylists_GL011; no Go TestLargeLibraryResumesAndHealsAnOldStamp |
| 50 | PASS | suite:tools/az01-packer, py:test_ui_mod.py | gate (5.4.0.3) |
| 51 | PASS | go:pkg/broadcast, go:pkg/webui | - |
| 52 | PASS | go:pkg/prolink | - |
| 53 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 54 | PASS | go:pkg/prolink, go:pkg/webui, py:test_ui_mod.py | + deck step |
| 55 | PASS | go:pkg/webui, py:test_ui_mod.py | gate (5.4.0.3) |
| 56 | PASS | go:pkg/providers, go:pkg/webui | + deck step |
| 57 | PASS | go:cmd/enginex-installer, go:pkg/webui, test_sclive4_bootstrap.sh | - |
| 58 | PASS | suite:tools/splash, py:test_splash_tool.py | - |
| 59 | PASS | go:pkg/deemixclient | - |
| 60 | PASS | go:internal/stems | - |
| 61 | PASS | go:cmd/enginex-relay, go:internal/stems | - |
| 62 | PASS | go:internal/stems, go:pkg/webui | - |
| 63 | PASS | suite:tools/stems, py:test_worker.py | - |
| 64 | PASS | go:pkg/providers | - |
| 65 | PASS | go:pkg/providers | - |
| 66 | PASS | go:pkg/prolink | - |
| 67 | PASS | go:internal/stems, go:pkg/webui, py:test_worker.py | - |
| 68 | PASS | py:test_ui_mod.py | + deck step |
| 69 | PASS | py:test_ui_mod.py, test_stems_feature.c | gate (5.4.0.3); + deck step |
| 70 | PASS | test_edisksd_hook.c | - |
| 71 | PASS | test_edisksd_hook.c | - |
| 72 | PASS | go:pkg/enginedb, go:pkg/webui | - |
| 73 | PASS | go:pkg/enginedb | - |
| 74 | PASS | go:pkg/webui | - |
| 75 | PASS | go:pkg/webui | - |
| 76 | PASS | go:pkg/webui | - |
| 77 | PASS | go:pkg/webui, test_rootfs_overlay.sh | - |
| 78 | PASS | go:pkg/webui | - |
| 79 | PASS | go:pkg/webui, py:test_data_bundle.py | - |
| 80 | PASS | go:pkg/webui | gate (5.4.0.3) |
| 81 | PASS | go:pkg/broadcast | - |
| 82 | PASS | go:pkg/dbhealer | - |
| 83 | PASS | test_rootfs_overlay.sh | - |
| 84 | PASS | py:test_data_bundle.py | - |
| 85 | PASS | go:pkg/broadcast | - |
| 86 | PASS | py:test_data_bundle.py, test_gen2_img.c | - |
| 87 | PASS | go:cmd/enginex-installer | - |
| 88 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py | - |
| 89 | PASS | py:test_data_bundle.py | - |
| 90 | PASS | test_edisksd_hook.c | - |
| 91 | PASS | test_stems_feature.c | - |
| 92 | PASS | py:test_data_bundle.py | - |
| 93 | PASS | go:cmd/enginex-installer | - |
| 94 | PASS | go:cmd/enginex-installer | - |
| 95 | PASS | test_gen2_img.c | - |
| 96 | PASS | test_rootfs_overlay.sh | - |
| 97 | PASS | py:test_data_bundle.py | - |
| 98 | PASS | test_az04_hook.c | - |
| 99 | PASS | go:pkg/broadcast | - |
| 100 | PASS | go:pkg/broadcast, test_rootfs_overlay.sh | - |
| 101 | PASS | go:pkg/dbhealer | - |
| 102 | PASS | go:pkg/enginedb | - |
| 103 | PASS | go:pkg/webui | - |
| 104 | PASS | go:pkg/webui, test_rootfs_overlay.sh | - |
| 105 | PASS | test_edisksd_hook.c | - |
| 106 | PASS | test_edisksd_hook.c | - |
| 107 | PASS | test_edisksd_hook.c | - |
| 108 | PASS | test_edisksd_hook.c | - |
| 109 | WARN | go:pkg/bridge, go:pkg/enginedb | no Go TestConvertAtMountAppliesQueuedEdits |
| 110 | PASS | test_edisksd_hook.c | - |
| 111 | PASS | go:pkg/enginedb | - |
| 112 | PASS | go:pkg/webui | - |
| 113 | PASS | go:pkg/webui | - |
| 114 | PASS | go:pkg/webui | - |
| 115 | PASS | go:pkg/webui | - |
| 116 | PASS | suite:tools/az01-packer, py:test_docs_audit.py | - |
| 117 | PASS | suite:tools/az01-packer, py:test_docs_audit.py | - |
| 118 | PASS | suite:tools/az01-packer, py:test_docs_audit.py | - |
| 119 | PASS | suite:tools/az01-packer, py:test_docs_audit.py | - |
| 120 | PASS | go:internal/stems, go:pkg/webui | - |
| 121 | PASS | go:internal/stemsproc | - |
| 122 | PASS | go:internal/stems, go:pkg/webui | - |
| 123 | PASS | go:internal/stems | - |
| 124 | PASS | go:internal/stems | - |
| 125 | PASS | go:internal/stemsd | - |
| 126 | PASS | go:internal/stems | - |
| 127 | PASS | go:internal/stemsproc | - |
| 128 | PASS | suite:tools/stems, py:test_bh2_a9.py | - |
| 129 | PASS | suite:tools/stems, py:test_bh2_a9.py | - |
| 130 | PASS | go:pkg/webui | - |
| 131 | PASS | go:cmd/enginex-relay | - |
| 132 | PASS | go:pkg/webui | - |
| 133 | PASS | go:pkg/webui | - |
| 134 | PASS | suite:tools/az01-packer, py:test_docs_audit.py | - |
| 135 | PASS | go:pkg/webui | - |
| 136 | PASS | go:pkg/webui | - |
| 137 | PASS | go:internal/deezer | - |
| 138 | WARN | go:pkg/bridge | no Go TestSmallLibraryDeferredMountWritesPendingAndResumes |
| 139 | WARN | go:pkg/enginedb | no Go TestPlaylistHashIgnoresFastAndDatabaseDir |
| 140 | PASS | go:pkg/enginedb | - |
| 141 | PASS | go:pkg/webui | - |
| 142 | PASS | go:internal/deemixd | - |
| 143 | PASS | go:pkg/rekordbox | - |
| 144 | PASS | go:pkg/providers | - |
| 145 | PASS | go:pkg/providers | - |
| 146 | PASS | py:test_ui_mod.py | - |
| 147 | PASS | go:pkg/dbhealer | - |
| 148 | PASS | go:pkg/dbhealer | - |
| 149 | PASS | test_edisksd_hook.c | - |
| 150 | PASS | test_edisksd_hook.c | - |
| 151 | PASS | test_edisksd_hook.c | - |
| 152 | PASS | go:pkg/broadcast | - |
| 153 | PASS | go:pkg/broadcast | - |
| 154 | WARN | - | no Go TestLiveMP3DropsAListenerThatStoppedReading; no Go TestLiveMP3UsesExternalEncoder |
| 155 | PASS | go:pkg/broadcast | - |
| 156 | PASS | test_rootfs_overlay.sh | - |
| 157 | PASS | go:pkg/broadcast | - |
| 158 | PASS | go:pkg/broadcast | - |
| 159 | PASS | py:test_az01_packer.py | - |
| 160 | PASS | py:test_data_bundle.py | - |
| 161 | PASS | py:test_data_bundle.py | - |
| 162 | PASS | go:cmd/enginex-installer | - |
| 163 | PASS | go:pkg/webui | - |
| 164 | PASS | go:pkg/webui | - |
| 165 | PASS | py:test_ui_mod.py | - |
| 166 | PASS | go:pkg/rekordbox | - |
| 167 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 168 | WARN | go:pkg/webui, py:test_ui_mod.py | no py test_prepare_state_lifecycle |
| 169 | WARN | go:internal/testfixture, go:pkg/compat | no Go TestIssue233ReconcileCanceledLeavesLibraryUntouched; no Go TestIssue233ExpiredIncrementalBudgetDoesNotReadEveryNewMP3; no Go TestIssue233LargeIncrementalExportDefersNewTracks; no Go TestIssue233ArtworkDeadlineCommitsProgressAndRetries; no Go TestIssue233StampBypassDoesNotReloadMigratedArtwork |
| 170 | WARN | - | no Go TestIssue178MP3OffsetClassesAndExistingLibraryResync; no Go TestIssue233LargeSkeletonAndEngineAnalyzedResume; no Go TestIssue233CompletedV2LibraryReexportKeepsFinishedTracks; no Go TestIssue233UninspectedExistingOffsetStaysPending; no Go TestIssue233LargeLegacyOffsetMigrationResumes |
| 171 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 172 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 173 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 174 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 175 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 176 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 177 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 178 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 179 | PASS | suite:tools/az01-packer, py:test_ui_mod_bh2.py | - |
| 180 | PASS | go:pkg/webui, py:test_ui_mod.py, test_rootfs_overlay.sh | + deck step |
| 181 | PASS | py:test_fx_ms_ui.py, test_stems_feature.c | - |
| 182 | PASS | go:pkg/webui | - |
| 183 | PASS | go:pkg/webui, py:test_shadow_review.py, py:test_ui_mod.py | + deck step |
| 184 | PASS | go:pkg/webui | - |
| 185 | PASS | py:test_ui_mod.py | + deck step |
| 186 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh | + deck step |
| 187 | PASS | go:pkg/webui, test_bt_out.c, test_stems_feature.c | + deck step |
| 188 | PASS | py:test_ui_mod.py | + deck step |
| 189 | WARN | go:pkg/bridge, go:pkg/enginedb | no Go TestIssue264ResumeNeverDeadlocksOnExpiredDeadline; no Go TestIssue264LargeExportWithMissingFilesResumesAndFinishes |
| 190 | PASS | py:test_fx_ms_ui.py, test_rootfs_overlay.sh, test_ms_master_hook.c | + deck step |
| 191 | WARN | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | no Go TestBridgeDetailsBelongToLibraryPathAndDuration; no Go TestIssue272BridgeAnalysisCappedAndResumed; no Go TestIssue272BridgeAnalysisSizeCapped |
| 192 | PASS | go:pkg/webui | + deck step |
| 193 | PASS | go:pkg/webui | + deck step |
| 194 | PASS | py:test_ui_mod.py | - |
| 195 | WARN | go:pkg/enginedb, py:test_ui_mod.py | missing pkg/bridge/overview_maxima_test.go; missing pkg/enginedb/overview_progress_test.go; no Go TestOverviewBackfillCutShortGoesOnAtTheNextInsert; no Go TestFillOverviewMaximaGoesOnWhereTheLastMountStopped; no Go TestImportByAnEarlierBuildIsCompletedAtTheNextInsert; no Go TestOverviewProgressOutlastsOnlyAnImportThatKeepsIt; no Go TestOverviewBackfillGoesOnAfterTheRecordedTrack; no Go TestFillOverviewMaximaCompletesEveryZeroTrailer; no Go TestOwnImportKeepsThePlaceOfTheBackfill; no Go TestOverviewProgressWithoutAGenerationGoesRound; no Go TestOwnImportDoesNotVouchForAPlaceRecordedWithoutAGeneration; no Go TestResumedImportCompletesOldOverviews; no Go TestOverviewBackfillStopsOnReadError; no Go TestStampBypassCompletesOldOverviewsOnce; no Go TestFillOverviewMaximaKeepsWhatItCompletedBeforeTheDeadline; no Go TestFillOverviewMaximaReadsABatchAgainWhenItsPlaceWasNotRecorded; no Go TestOwnImportDoesNotScanACompletedLibraryAgain |
| 196 | PASS | go:pkg/enginedb, go:pkg/prolink | + deck step |
| 197 | WARN | go:pkg/broadcast, go:pkg/webui | no Go TestBroadcastAPIHasNoBitrateAndIgnoresOldClients; no Go TestUpdateMetadataSkipsAShoutcastTarget; no Go TestConsoleIsFullyTrilingual; no Go TestConsoleBroadcastCardIsWAVOnly; no Go TestSavedShoutcastConfigDoesNotPushAndSaysSo; + deck step |
| 198 | PASS | go:pkg/webui, py:test_shadow_review.py | + deck step |
| 199 | PASS | py:test_shadow_review.py | + deck step |
| 200 | PASS | py:test_ui_mod.py | - |
| 201 | PASS | py:test_data_bundle.py, py:test_ui_mod.py, test_rootfs_overlay.sh, test_qml_cache.c | + deck step |
| 202 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh | - |
| 203 | WARN | go:pkg/enginedb | missing pkg/bridge/overview_maxima_test.go; no Go TestBackfillCompletesTheTracksEngineHasLoaded; no Go TestFillOverviewMaximaCompletesEveryZeroTrailer; no Go TestOverviewsDoNotWaitForAnImportThatDoesNotFinish; + deck step |
| 204 | PASS | py:test_ui_mod.py | - |
| 205 | WARN | go:pkg/webui, py:test_ui_mod.py | no Go TestConsoleIsFullyTrilingual; + deck step |
| 206 | WARN | go:pkg/webui, py:test_ui_mod.py | no Go TestConsoleIsFullyTrilingual |
| 207 | WARN | go:internal/cli, go:pkg/bridge, go:pkg/enginedb, py:test_data_bundle.py, test_rootfs_overlay.sh | no Go TestConvertAtMountFixesEngineXMP3Grids; no Go TestConvertAtMountMP3GridsShareReadBudget; gate (5.4.0.3) |
| 208 | PASS | go:internal/stemsd, py:test_ui_mod.py, py:test_worker.py | + deck step |
| 209 | PASS | test_edisksd_hook.c | - |
| 210 | PASS | go:pkg/webui, py:test_settings_copy_ui.py | + deck step |
| 211 | WARN | go:internal/cli | no Go TestStagedLibrariesShareOneBudgetOfTheDrive; no Go TestStagingDropsLongUnseenPlayersForRoom; no Go TestStagingNeverCopiesADeckOfOurs; no Go TestStagingRemovesWhatNoImportCanUse; + deck step |
| 212 | PASS | py:test_ui_mod.py | + deck step |
| 213 | PASS | go:pkg/webui | + deck step |
| 214 | WARN | - | missing pkg/bridge/import_recreate_test.go; no Go TestLegacyImportPreservesEngineRowsAndEdits; no Go TestLegacyImportMissingSourceRecordsUsesOwnedPaths; + deck step |
| 215 | PASS | go:cmd/enginex-installer, go:cmd/enginex-sign, go:internal/releasesig, go:pkg/webui, py:test_release_manifest.py, py:test_ui_mod.py | + deck step |
| 216 | WARN | go:cmd/enginex-installer, py:test_data_bundle.py | no Go TestActivationFilesAcceptEitherAlsaName; + deck step |
| 217 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py | - |
| 218 | WARN | go:cmd/enginex-installer, py:test_data_bundle.py | no py test_release_scripts_emit_28_artifacts_and_sha256sums; + deck step |
| 219 | WARN | - | missing pkg/bridge/overview_maxima_test.go; no Go TestConvertAtMountMP3GridsShareReadBudget; no Go TestOverviewsDoNotWaitForAnImportThatDoesNotFinish; no Go TestConvertAtMountKeepsOverviewDeadlineWhenImportFails; no Go TestOverviewsDoNotWaitForAnExportThatIsStillBeingRead; + deck step |
| 220 | PASS | test_boot_safety.sh | - |
| 221 | PASS | test_rootfs_overlay.sh | - |
| 222 | PASS | go:internal/stems | + deck step |
| 223 | PASS | go:pkg/broadcast, go:pkg/webui | - |
| 224 | PASS | py:test_az01_packer.py, py:test_data_bundle.py, test_rootfs_overlay.sh | + deck step |
| 225 | PASS | py:test_ui_mod_bh2.py | - |
| 226 | PASS | go:pkg/webui | - |
| 227 | PASS | py:test_ui_mod.py | - |
| 228 | PASS | go:pkg/broadcast | - |
| 229 | PASS | test_rt_budget.c | - |
| 230 | PASS | test_rt_callback.c | - |
| 231 | PASS | py:test_az01_packer.py, py:test_data_bundle.py, py:test_rename234_names.py, py:test_upgrade_contract.py | - |
| 232 | PASS | go:cmd/enginex-installer, go:internal/leave, go:pkg/webui, py:test_data_bundle.py | - |
| 233 | WARN | go:docs/mods/src/minimal-club-mode | no Go TestRename234PauseSavedUnderAnotherReleasesUnitIsUndone |
| 234 | PASS | go:pkg/broadcast, go:pkg/webui | - |
| 235 | PASS | py:test_az01_packer.py | gate (5.4.0.3) |
| 236 | PASS | go:pkg/webui, py:test_upgrade_contract.py | - |
| 237 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step |
| 238 | PASS | py:test_ui_mod.py | - |
| 239 | PASS | go:pkg/webui | - |
| 240 | WARN | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | no Go TestUnpackAnalysisReadsPlainRowsAndBoundsSize; no Go TestBridgeAnalysisRowsAreCompressedAndLossless; no Go TestBridgeDetailsBelongToLibraryPathAndDuration; no Go TestEndToEndPDBAnalysisNFDIncrementalSmartMatch; no Go TestPooledAnalysisWritersKeepRowsIndependent |
| 241 | WARN | go:pkg/bridge, go:pkg/enginedb | no Go TestLargePDBRepeatMountTimings253; no Go TestRepeatImportDoesNotReadUnneededAnalysis253; no Go TestLegacyIdentityDoesNotReadAnalysisPayload; no Go TestLargePDBPreparationProgress253 |
| 242 | PASS | go:pkg/webui | gate (5.4.0.3); + deck step |
| 243 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 244 | PASS | go:internal/stems, go:internal/stemsproc | - |
| 245 | PASS | go:internal/stems | + deck step |
| 246 | WARN | py:test_ui_mod.py | no py test_ui_mod_bh2; no py test_ui_perf |
| 247 | PASS | py:test_ui_mod.py | - |
| 248 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 249 | PASS | py:test_ui_mod.py | - |
| 250 | PASS | py:test_ui_mod.py | - |
| 251 | PASS | py:test_ui_mod.py | - |
| 252 | PASS | go:pkg/webui, py:test_data_bundle.py, py:test_ui_mod.py, test_rootfs_overlay.sh | - |
| 253 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 254 | PASS | go:pkg/webui | - |
| 255 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, py:test_ui_mod.py, py:test_ui_perf.py | - |
| 256 | PASS | py:test_az01_packer.py | gate (5.4.0.3) |
| 257 | PASS | py:test_ui_mod.py | - |
| 258 | PASS | test_rootfs_overlay.sh | - |
| 259 | PASS | go:pkg/deemixclient, go:pkg/webui | - |
| 260 | PASS | go:pkg/webui | - |
| 261 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_ui_mod_shift_view.py | - |
| 262 | WARN | - | no Go TestIssue272CompactRowSize; no Go TestBridgeDetailsReadCompactRows; no Go TestIssue272CompactConsumerFields; no Go TestIssue272CompactPWV5FallbackAndEmpty; no Go TestIssue272CompactLibraryFitsCap; no Go TestIssue272CompactLegacyAndBounds |
| 263 | WARN | - | no automated test named |
| 264 | WARN | - | no automated test named |
| 265 | PASS | py:test_ui_mod.py | - |
| 266 | WARN | go:pkg/rekordbox, go:pkg/webui | no Go TestWriteBackCuesPullOutMidWriteLeavesOriginalIntact; no Go TestWriteBackCuesEndToEndAndBridgeFastReinsert |
| 267 | WARN | go:pkg/enginedb, go:pkg/webui | no Go TestFillOverviewMaximaSlowWriteProgressesAcrossMountBudgets |
| 268 | WARN | test_reverb_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_reverb_time.c, test_stems_feature.c | test_reverb_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; gate (5.4.0.3); + deck step |
| 269 | PASS | go:pkg/webui, py:test_ui_mod.py, test_jet_flanger.c | + deck step |
| 270 | PASS | py:test_ui_mod_shift_view.py | - |
| 271 | PASS | go:docs/mods/src/minimal-club-mode, go:docs/mods/src/sampler-sequencer, py:test_mods.py | + deck step |
| 272 | PASS | py:test_ui_mod.py, test_overview_maxima.c | - |
| 273 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 274 | PASS | py:test_spotify_review.py, py:test_ui_mod.py, py:test_ui_mod_bh2.py | - |
| 275 | PASS | py:test_ui_mod.py | - |
| 276 | WARN | go:pkg/webui, py:test_ui_mod.py | no py test_device_tab_and_jog_wheel_patches_on_530_and_504_compat |
| 277 | PASS | py:test_shadow_review.py, py:test_ui_mod.py | - |
| 278 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 279 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 280 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py | - |
| 281 | PASS | py:test_data_bundle.py, test_rootfs_overlay.sh, test_edisksd_hook.c | - |
| 282 | PASS | go:pkg/webui | - |
| 283 | WARN | go:pkg/webui | no Go TestRekordboxCacheSharesTheDrivesStagingBudget |
| 284 | PASS | go:pkg/webui | - |
| 285 | PASS | py:test_mods.py | - |
| 286 | PASS | go:pkg/webui, py:test_data_bundle.py, test_gen2_ssh_password.sh | - |
| 287 | WARN | py:test_ui_mod.py | no py test_a_tap_with_every_deck_playing_says_so; no py test_busy_message_shows_on_the_swipe_that_found_every_deck_playing |
| 288 | PASS | py:test_data_bundle.py, test_edisksd_hook.c | - |
| 289 | PASS | py:test_ui_mod.py | - |
| 290 | PASS | py:test_ui_mod.py | - |
| 291 | PASS | py:test_ui_mod.py | - |
| 292 | PASS | py:test_ui_mod.py | - |
| 293 | PASS | py:test_ui_mod.py | - |
| 294 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 295 | PASS | go:pkg/providers, go:pkg/webui | - |
| 296 | WARN | go:internal/cli, go:pkg/bridge, go:pkg/webui, py:test_ui_mod.py | no Go TestMountImportPreservesConcurrentEngineWrite; no Go TestIssue301FirstImportPastTheMountWindowFinishesInTheBackground; no Go TestIssue301EjectOrKillKeepsTheFinishedPasses; no Go TestIssue301LargeFirstImportRepeatMounts253; no Go TestIssue301SkeletonChangedDuringTheImportIsKept; no Go TestHasPopulatedLibrary; no Go TestIssue301StageDroppedForALibraryOfItsOwn; no Go TestLibraryStatusEndpointAndSkeletonRejection; no py test_eject_stops_the_background_import |
| 297 | WARN | go:pkg/bridge, go:pkg/enginedb | no Go TestLargeLibraryGetsItsCuesLoopsAndGridOnTheNextMount; no Go TestLargeLibraryResumesAndHealsAnOldStamp; no Go TestIssue301LargeFirstImportRepeatMounts253; no Go TestIssue301BulkFastImportIsTheOrdinaryLibrary; no Go TestSmallLibraryDeferredMountWritesPendingAndResumes; no Go TestIssue301FastCuesFromTheExportDatabase; no Go TestIssue301BulkRefusesTheLiveLibrary; no Go TestIssue301TrustPathsSkipsTheLookup; no Go TestMountPastItsReadBudgetStillImportsPlaylists |
| 298 | WARN | go:pkg/bridge | no Go TestIssue301FirstImportPastTheMountWindowFinishesInTheBackground; no Go TestIssue301EjectOrKillKeepsTheFinishedPasses; no Go TestIssue301UpdateLeavesALibraryEngineChanged; no Go TestDefaultMountCompressionThroughputDelta; no Go TestIssue301UpdateCarriesWhatEngineWroteMeanwhile |
| 299 | WARN | go:internal/cli, py:test_ui_mod.py | no py test_only_an_eject_marks_the_stick; no py test_removal_detaches_a_view_in_use |
| 300 | PASS | go:docs/mods/src/cpu-ram-monitor, go:pkg/mods, py:test_mods.py | - |
| 301 | PASS | go:internal/cli, go:pkg/prolink, py:test_ui_mod.py | + deck step |
| 302 | PASS | go:pkg/prolink, go:pkg/webui | + deck step |
| 303 | WARN | py:test_ui_mod.py | no py test_grid_is_fitted_above_the_bottom_row_on_5_3_0_only |
| 304 | WARN | go:pkg/webui, py:test_fx_ms_ui.py, test_colorfx_native.c:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_color_fx_hook.c, test_ms_master_hook.c, test_rt_callback.c | test_colorfx_native.c harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; + deck step |
| 305 | PASS | go:cmd/enginex-installer, test_backend.sh | - |
| 306 | PASS | go:pkg/prolink, go:pkg/webui, py:test_rekordbox_rows.py, test_rekordbox_unwind.sh | - |
| 307 | PASS | py:test_ui_mod.py | - |
| 308 | PASS | py:test_ui_mod.py | - |
| 309 | WARN | - | no automated test named |
| 310 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 311 | PASS | go:pkg/providers, go:pkg/webui | - |
| 312 | WARN | go:pkg/dbhealer, test_rootfs_overlay.sh | no Go TestDebloatRuntimeLeavesIRQsAndSetsWiFiAndEthernet; + deck step |
| 313 | PASS | py:test_ui_mod.py | - |
| 314 | PASS | go:internal/cli, go:pkg/prolink, go:pkg/webui, py:test_ui_mod.py | - |
| 315 | PASS | py:test_settings_copy_ui.py | - |
| 316 | PASS | py:test_ui_mod.py | + deck step |
| 317 | PASS | py:test_ui_mod.py | - |
| 318 | WARN | go:pkg/wifi, test_rootfs_overlay.sh | no Go TestWiFiPowerSaveWaitsForUpAndAppliesOnce; no Go TestDebloatUsesSuiteOnlyWhenStockIWMissing |
| 319 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 320 | PASS | test_profile_sso.c | - |
| 321 | PASS | go:pkg/webui | - |
| 322 | PASS | go:cmd/enginex-installer | - |
| 323 | PASS | py:test_ui_mod.py | - |
| 324 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step |
| 325 | PASS | go:pkg/prolink, go:pkg/webui, py:test_rekordbox_analysis.py, test_rekordbox_analysis.c | + deck step |
| 326 | PASS | py:test_rekordbox_analysis.py, test_rekordbox_analysis.c | + deck step |
| 327 | PASS | go:pkg/webui, test_shadow_analysis.c, test_stems_feature.c | - |
| 328 | PASS | py:test_ui_mod.py | - |
| 329 | PASS | py:test_ui_mod.py | + deck step |
| 330 | PASS | go:pkg/mods, py:test_mods.py | + deck step |
| 331 | PASS | test_boot_safety.sh | - |
| 332 | WARN | py:test_hook_feature_coverage.py | no py test_analysis_dispatch |
| 333 | WARN | - | no Go TestRekordboxLinkAnalysisIsRbBridgesForTheSameTrack; no Go TestAACGridMigratesAnUnchangedV2Export |
| 334 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 335 | PASS | go:pkg/webui | - |
| 336 | PASS | test_rekordbox_analysis.c | - |
| 337 | WARN | go:internal/audioheader, go:pkg/webui | no Go TestInfoLavcLinkOffsetKeepsUSBCorrectionSeparate |
| 338 | PASS | py:test_ui_mod.py, py:test_ui_perf.py | - |
| 339 | WARN | - | no automated test named |
| 340 | PASS | go:pkg/webui | - |
| 341 | PASS | go:pkg/webui | - |
| 342 | PASS | test_rekordbox_analysis.c | - |
| 343 | PASS | test_rekordbox_analysis.c | - |
| 344 | PASS | test_shadow_analysis.c | - |
| 345 | PASS | test_hook_features.c, test_shadow_position_follow.c, test_stems_feature.c | - |
| 346 | WARN | go:internal/audioheader, go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | missing pkg/bridge/one_offset_rule_test.go; no Go TestRekordboxLinkAnalysisIsRbBridgesForTheSameTrack; no Go TestIssue178MP3OffsetClassesAndExistingLibraryResync |
| 347 | PASS | go:pkg/enginedb, go:pkg/webui | - |
| 348 | PASS | go:pkg/webui | - |
| 349 | PASS | go:internal/installer/usb | - |
| 350 | WARN | - | no automated test named |
| 351 | PASS | test_edisksd_hook.c | - |
| 352 | PASS | test_dsp_smooth.c | - |
| 353 | WARN | go:pkg/bridge | no Go TestUpdateKeepsTheTracksOfAStickListedFromItsExport; no Go TestUpdateKeepsTheTracksWhoseFilesCannotBeFound; no Go TestUpdateStillRemovesWhatIsGone |
| 354 | PASS | py:test_ui_mod.py | - |
| 355 | PASS | go:pkg/webui, py:test_fx_ms_ui.py | - |
| 356 | WARN | go:pkg/bridge | no Go TestUpdatePublishOnADeckWhoseClockIsBehindTheLibrary; no Go TestUpdatePublishComparesEveryTrackOfALibraryWithoutDates; no Go TestUpdatePublishComparesOnlyTheTracksEngineWrote; no Go TestOneOffsetRuleStagedUpdateCorrectsARowEngineHasLoaded; no Go TestIssue301UpdateCarriesWhatEngineWroteMeanwhile |
| 357 | PASS | py:test_ui_mod.py | - |
| 358 | PASS | go:pkg/webui | - |
| 359 | WARN | go:pkg/bridge | no Go TestLargeReexportKeepsDeckCueWhenBridgeAnalysisCapped |
| 360 | PASS | go:pkg/webui | - |
| 361 | PASS | go:pkg/webui | - |
| 362 | WARN | go:pkg/bridge, go:pkg/enginedb | no Go TestRGBOverview |
| 363 | PASS | py:test_ui_mod.py | - |
| 364 | PASS | go:pkg/prolink | - |
| 365 | PASS | go:pkg/webui | - |
| 366 | PASS | go:pkg/webui | - |
| 367 | PASS | py:test_ui_mod.py | - |
| 368 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 369 | PASS | go:pkg/webui | - |
| 370 | PASS | py:test_ui_mod.py | - |
| 371 | WARN | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | no Go TestWriteBackTrackMetadataToPDBAndOneLibrary; no Go TestWriteBackCuesFailureBeforeSecondRenameLeavesStickUntouched |
| 372 | PASS | py:test_ui_mod.py | + deck step |
| 373 | WARN | go:internal/cli, go:pkg/bridge, go:pkg/rekordbox, go:pkg/webui, test_edisksd_hook.c | no Go TestIssue321ARefusedFirstPassLeavesTheStickAsItWas; no Go TestIssue321AStagedFilesDirectoryIsSyncedBeforeTheFile; no Go TestIssue321WatcherWritesAQuietTimeAfterEnginesLastWrite; no Go TestIssue321WatcherPassCutAtEveryWriteStepOfExportPDB; no Go TestIssue321WatcherWaitsForAConversionAndLeavesAnEjectToItsPass; no Go TestIssue321ARenameCutThatLeftATargetMissingIsPutBack; no Go TestIssue321TheNextInsertRemovesStagedCopies; no Go TestIssue321EditIsFoundAndOnlyItIsRead; no Go TestIssue321AMarkLineThroughASymbolicLinkStaysInsideTheMount; no Go TestIssue321BackupDirectoriesAreMadeBeforeTheMark; no Go TestIssue321WatcherPassCutAtEveryWriteStep; no Go TestIssue321AStagedCopyCutAnywhereIsNotPutBack; no Go TestIssue321UntouchedTracksAreNotRead; no Go TestIssue321AnExportPutBackFromItsOriginalIsWrittenAgain; no Go TestIssue321OneLogLinePerPass; no Go TestIssue321AStickThatHangsAtInsertHoldsOnlyItself; no Go TestIssue321EjectDuringTheFinalPassFailsVisiblyAndTheNextOneWorks; no Go TestIssue321AStickWithStaleEntriesIsNotWrittenUntilADiskCheck; no Go TestWriteBackCuesRestoresMP3RekordboxOffsetAndSkipsUntouched; no Go TestWriteBackCuesDotPioneerMacOSStickAndExactPadSlots; no Go TestWriteBackCuesDetectsActiveLoopDeactivation; no Go TestIssue321ReplacedFileStaysAllocatedUntilTheNewEntryIsSynced; + deck step |
| 374 | PASS | go:pkg/webui | - |
| 375 | PASS | py:test_ui_mod.py | - |
| 376 | WARN | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | no Go TestWriteBackTrackMetadataToPDBAndOneLibrary; no Go TestWriteBackCuesFailureBeforeSecondRenameLeavesStickUntouched |
| 377 | PASS | go:pkg/webui, test_rootfs_overlay.sh | - |
| 378 | PASS | py:test_ui_mod.py | + deck step |
| 379 | PASS | py:test_ui_mod.py | + deck step |
| 380 | PASS | go:pkg/webui | - |
| 381 | PASS | py:test_ui_mod.py | - |
| 382 | WARN | go:pkg/bridge, go:pkg/enginedb, go:pkg/rekordbox, go:pkg/webui | no Go TestIssue253GateIsTheDetailReader; no Go TestIssue253CutListFirstUpdate; no Go TestIssue253FastPublishStartsTheBackgroundUpdate; no Go TestIssue253StateRowNamesTheANLZFilesInsteadOfCopyingTheWaveform; no Go TestIssue253StateStaysWithinAPerTrackBudget; no Go TestIssue253QuickUpdateLeavesAMovedTrackToTheUpdate; no Go TestIssue253ImportLeavesTheEXTWaveformsUnread; no Go TestIssue253PacedReadsLeaveTheRestOfTheFileUnread; no Go TestIssue253MountReadsNoANLZFileForTheWaveformCopies; no Go TestIssue253ReexportTooLargeForTheMountPublishesItsListFirst; no Go TestIssue253CutInPlaceUpdate; no Go TestIssue253ChecksArePacedAndStopCleanly; no Go TestIssue253GateReadsTheFileAsTheDisplayDoes; no Go TestIssue253BrokenANLZKeepsItsWaveformRow; no Go TestIssue253QuickUpdateThatDoesNotFitWritesNothing; no Go TestIssue253ReexportShowsItsPlaylistsAndNewTracksAtTheMount; no Go TestIssue253CutStagedUpdate; no Go TestIssue253UpdateLeavesTheWaveformCopiesBehind; no Go TestIssue253CutMountOnlyUpdate; no Go TestIssue253SmallUpdateOfALargeLibraryIsReadInPlace; no Go TestIssue253QuickUpdateEstimateIsTheDecks |
| 383 | WARN | go:pkg/bridge | no Go TestIssue253StateStaysWithinAPerTrackBudget; no Go TestIssue253QuickUpdateEstimateIsTheDecks; + deck step |
| 384 | WARN | - | no automated test named |
| 385 | WARN | - | no automated test named |
| 386 | WARN | - | no automated test named |
| 387 | WARN | - | no automated test named |
| 388 | WARN | - | no automated test named |
| 389 | WARN | - | no automated test named |
| 390 | WARN | - | no automated test named |
| 391 | WARN | - | no automated test named |
| 392 | PASS | go:pkg/webui | - |
| 393 | PASS | py:test_ui_mod.py | - |
| 394 | WARN | test_colorfx_property.c:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_fx_selector_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_color_fx_hook.c | test_colorfx_property.c harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; test_fx_selector_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run |
| 395 | WARN | py:test_ui_mod.py, test_led_brightness_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_az04_hook.c | test_led_brightness_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run |
| 396 | WARN | - | no automated test named |
| 397 | WARN | - | no automated test named |
| 398 | PASS | go:docs/mods/src/jog-logo-studio, go:docs/mods/src/midi-controller-mapper, go:docs/mods/src/minimal-club-mode | - |
| 399 | WARN | go:pkg/webui, py:test_ui_mod.py, test_console_link_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run | test_console_link_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; + deck step |
| 400 | WARN | go:pkg/webui, py:test_ui_mod.py, test_console_link_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run | test_console_link_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; + deck step |
| 401 | WARN | py:test_ui_mod.py | no py test_the_offline_playlist_mark_follows_the_selected_service_on_530_only; + deck step |
| 402 | PASS | py:test_ui_mod.py | + deck step |
| 403 | PASS | py:test_ui_mod.py | - |
| 404 | PASS | go:pkg/webui | - |
| 405 | PASS | py:test_ui_mod.py | - |
| 406 | PASS | go:pkg/dbhealer, go:pkg/enginedb | - |
| 407 | PASS | go:pkg/webui, py:test_az01_packer.py, test_rootfs_overlay.sh, test_data_full_sandbox.sh | - |
| 408 | PASS | py:test_ui_mod.py | - |
| 409 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_ui_mod_shift_view.py, py:test_layout_notes.py, test_beatjump_pads_sandbox.sh, test_controller_qml_compile.sh | - |
| 410 | WARN | go:pkg/bridge | no Go TestInvalidateUnsyncedEditsKeepsWrittenAndDropsEdited; no Go TestIssue321AStickThatHangsAtInsertHoldsOnlyItself; no Go TestResolveRekordboxTrackUsesPathBeforeShiftedID; no Go TestIssue321AnalysisOnlyChangeSkipsExportDecrypt; no Go TestTrackRekordboxOffsetRejectsUnreadableMP3AndMP4; no Go TestMergeEngineCuesClampAtZeroPreserved; no Go TestStripShiftedForeignCuesPreservesOwnDeckCues; no Go TestQuickUpdateAndFullUpdateKeepStableIDsAndUUIDWhenSourceIDsShift; no Go TestResolveRekordboxTrackRejectsIDWithDifferentPath; no Go TestWriteBackAnalysisOnlyBeatDataChangeSkipsDecrypt; no Go TestWriteBackStampReason; no Go TestMergeEngineCuesPreservesLegacyMP3OffsetDrift; no Go TestImportedRecordChangedTreatsOpaqueFingerprintAsChanged |
| 411 | WARN | go:pkg/bridge, go:pkg/enginedb | no Go TestRGBVerifiedCacheAndCountMissing; no Go TestMigrateArtworkUsesCoveringHashIndex; no Go TestConvertAtMountHandsOffBeforeHookKillWhenPruneConsumesBudget; no Go TestConvertAtMountKeepsOverviewDeadlineWhenImportFails; no Go TestPruneRGBOverviewsRespectsMountBudget; no Go TestStageImportAndUpdateKeepOverviewProgressAndFastIndex |
| 412 | WARN | go:pkg/bridge | no Go TestQuickUpdateFoldsSecondaryCaseSpelling; no Go TestReconcileOwnedContextDoesNotWalkKnownTrackDirectories; no Go TestReconcileOwnedContextRejectsMismatchedIDOwnership |
| 413 | WARN | go:pkg/bridge | no Go TestDualExportDropsGhostEmptyRootPlaylistsAbsentFromPDB |
| 414 | WARN | go:pkg/bridge, go:pkg/enginedb, go:pkg/rekordbox, go:pkg/webui, py:test_ui_mod.py | no Go TestImportInBackgroundConsumesAndAcksPriority; no Go TestConfirmedRefsSkipsPacingWhenIdleAndPacesWhenPlaying; no Go TestRGBVerifiedCacheAndCountMissing; no Go TestPublishRemovesRGBOverviewsOfAnotherTrack; no Go TestPublishGeneratesAndPreservesRGBOverviews; no Go TestOrderTracksForPreparePriorityThenPathSorted; no Go TestPruneRGBOverviewsAgainstThePreviousLibrary; no Go TestPriorityImportsTargetTrackFirstInBackground; no Go TestBackgroundPassOptionsIdleVsPlaying |
| 415 | WARN | test_boot_safety.sh, test_issue311_firstboot.sh:needs the v5.3.0.5-r1 release assets (ISSUE311_RELEASE_ASSETS); not run, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | test_issue311_firstboot.sh needs the v5.3.0.5-r1 release assets (ISSUE311_RELEASE_ASSETS); not run |
| 416 | PASS | go:pkg/rbstate, py:test_rekordbox_analysis.py, py:test_rekordbox_stage.py, test_rekordbox_stage.c, test_stems_feature.c | + deck step |
| 417 | PASS | py:test_ui_mod.py, py:test_ui_mod_shift_view.py, test_beatjump_pads_sandbox.sh, test_controller_qml_compile.sh | - |
| 418 | PASS | go:pkg/webui, test_integrate.sh, test_shadow_analysis.c | - |
| 419 | PASS | go:pkg/webui, py:test_ui_mod.py, test_shadow_analysis.c, test_stems_feature.c | - |
| 420 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step |
| 421 | PASS | go:pkg/webui | - |
| 422 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 423 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 424 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 425 | WARN | go:internal/cli, go:pkg/webui, go:pkg/wifi | no Go TestWiFiPowerSaveUsesStockIW; no Go TestWiFiPowerSaveWaitsForUpAndAppliesOnce; no Go TestWiFiPowerSaveReappliesWhenKernelResetsPowerSaveOn; no Go TestWiFiPowerSaveRetriesAfterTransientError; no Go TestWiFiPowerSaveReappliesOnInterfaceIndexChange; no Go TestWiFiPowerSaveReappliesAfterDownUp; + deck step |
| 426 | PASS | go:pkg/dbhealer | - |
| 427 | PASS | go:pkg/dbhealer, test_uuid_overview_hook.c | - |
| 428 | WARN | go:internal/cli, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb | no Go TestHealedArtworkKeepsBridgeDeduplication; no Go TestArtworkIsServedToOtherDecks |
| 429 | PASS | go:internal/cli, go:pkg/dbhealer | - |
| 430 | PASS | go:pkg/dbhealer, test_edisksd_hook.c | - |
| 431 | PASS | py:test_rename234_names.py, py:test_ui_mod.py, py:test_ui_perf.py, test_controller_qml_compile.sh | + deck step |
| 432 | PASS | go:pkg/webui, py:test_hook_feature_coverage.py, py:test_ui_mod.py, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh, test_az04_hook.c, test_hook_features.c, test_stems_feature.c | + deck step |
| 433 | PASS | test_hide_title_stems.c | - |
| 434 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s12_recorder_buffer.c | - |
| 435 | PASS | test_s9_autoloop_sync.c | - |
| 436 | PASS | test_hook_features.c, test_waveform_guard.c | - |
| 437 | PASS | test_dsp_smooth.c, test_rt_budget.c, test_rt_callback.c, test_s13_audio_guards.c | - |
| 438 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s8_flac_guard.c | - |
| 439 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | - |
| 448 | WARN | py:test_ui_mod.py | no Go TestEvent |
| 449 | PASS | go:pkg/compat, go:pkg/providers, go:pkg/webui, py:test_ui_mod.py | - |
| 450 | PASS | go:pkg/webui | - |
| 451 | WARN | go:pkg/webui, py:test_fx_ms_ui.py, py:test_settings_click_e4.py, py:test_ui_mod.py, py:test_ui_perf.py, test_controller_qml_compile.sh, test_fx_selector_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_led_brightness_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_settings_click_restart_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_settings_click_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run | test_fx_selector_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; test_led_brightness_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; test_settings_click_restart_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; test_settings_click_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run |
| 452 | WARN | go:pkg/webui, py:test_docs_audit.py, py:test_rename234_names.py, py:test_search_fields.py, py:test_settings_click_e4.py, py:test_ui_mod.py, py:test_ui_perf.py, test_controller_qml_compile.sh, test_search_fields_sandbox.sh:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run | test_search_fields_sandbox.sh harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; + deck step |
| 453 | PASS | go:pkg/dbhealer, go:pkg/enginedb | - |
| 454 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | + deck step |
| 455 | PASS | go:pkg/webui, py:test_ui_mod.py, test_controller_qml_compile.sh | - |
| 456 | PASS | go:pkg/webui, test_rootfs_overlay.sh, test_rt_callback.c, test_s13_audio_guards.c | - |
| 457 | PASS | go:internal/cli, go:internal/deemixd, go:internal/stemsproc, go:pkg/resourceguard, go:pkg/webui, py:test_data_bundle.py, test_rootfs_overlay.sh | - |
| 458 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_phase_meter.py | - |
| 459 | PASS | go:pkg/bridge | - |
| 460 | PASS | go:pkg/bridge | - |
| 461 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/webui | - |
| 462 | PASS | go:internal/cli, go:pkg/dbhealer | - |
| 463 | WARN | - | no automated test named |
| 464 | WARN | - | no automated test named |
| 465 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | - |
| 466 | PASS | go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | + deck step |
| 467 | PASS | go:internal/stemsproc | - |
| 468 | PASS | py:test_instant_double.py | + deck step |
| 469 | PASS | py:test_instant_double.py | + deck step |
| 470 | PASS | go:cmd/stems-probe, go:internal/stems, go:internal/stemsproc, py:test_readahead.py | - |
| 471 | PASS | go:internal/datagrow, go:internal/leave, go:pkg/webui, py:test_data_bundle.py, py:test_data_bundle_backstop.py | - |
| 472 | PASS | go:pkg/webui, test_boot_safety.sh | - |
| 473 | PASS | go:cmd/enginex-installer, go:internal/installer/proto/azupdate | - |
| 474 | PASS | go:pkg/bridge, go:pkg/prolink, go:pkg/rbstate, test_rekordbox_browse.c | - |
| 475 | PASS | go:internal/cli, go:pkg/bridge, test_edisksd_hook.c | - |
| 476 | PASS | go:pkg/deemixclient, go:pkg/webui | - |
| 477 | PASS | go:pkg/webui | + deck step |
| 478 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/enginedb, go:pkg/rbstate, go:pkg/rekordbox, go:pkg/webui | - |
| 479 | PASS | py:test_instant_double.py | + deck step |
| 480 | PASS | py:test_instant_double.py | + deck step |
| 481 | PASS | py:test_instant_double.py | + deck step |
| 482 | PASS | go:pkg/bridge, py:test_eject_dialog.py, test_edisksd_hook.c | - |
| 483 | PASS | test_edisksd_hook.c | - |
| 484 | PASS | go:pkg/bridge, go:pkg/dbhealer | - |
| 485 | PASS | go:internal/stems, py:test_engine_aac.py, test_stems_encode.sh | + deck step |
| 486 | PASS | go:internal/stems, go:internal/stemsd, py:test_engine_aac.py, py:test_worker.py, test_stems_encode.c | + deck step |
| 487 | PASS | go:internal/stems, py:test_engine_aac.py | + deck step |
| 488 | WARN | - | no automated test named |
| 489 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_row_art.py | - |
| 490 | PASS | go:pkg/bridge | - |
| 491 | PASS | py:test_dual_column.py, py:test_layout_notes.py | - |
| 492 | WARN | py:test_layer_switch_sandbox.py, py:test_ui_mod.py, py:test_ui_perf.py, py:test_instant_double.py, py:test_layer_switch_fast.py, py:test_perf_telemetry.py | missing tools/az01-packer/test_az04_hook.c |
| 493 | PASS | py:test_fx_assign_badge.py | + deck step |
| 494 | PASS | py:test_ui_mod.py | - |
| 495 | PASS | go:pkg/broadcast, go:pkg/webui, py:test_data_bundle.py, test_elf_loader_audit.sh | - |
| 496 | WARN | go:pkg/bridge, go:pkg/webui, py:test_ui_mod.py | no Go TestUiSettingsRoundTripAndValidation |
| 497 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_show_linked_player.py | + deck step |
| 498 | PASS | go:pkg/webui | - |
| 499 | PASS | go:internal/audioheader, go:pkg/bridge, go:pkg/compat, go:pkg/enginedb, py:test_rekordbox_stage.py, test_rootfs_overlay.sh | - |
| 500 | DECK | - | - |
| 501 | PASS | test_rootfs_overlay.sh, test_color_fx_hook.c, test_pioneer_selector.c | - |
| 502 | PASS | py:test_az01_packer.py, py:test_data_bundle.py, py:test_rootfs_audit.py, test_boot_safety.sh, test_rootfs_overlay.sh | + deck step |
| 503 | PASS | go:pkg/dbhealer, go:pkg/prolink, go:pkg/webui, test_battery_power_opt.sh | - |
| 504 | PASS | py:test_ui_perf.py, test_perf_optimizations.c | - |
| 505 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/webui, py:test_data_bundle.py, test_rootfs_overlay.sh, test_data_full_sandbox.sh | - |
| 506 | WARN | go:pkg/webui, py:test_phono_response.py(no suite runs this file in this walk), py:test_ui_mod.py, test_phono_output.c | + deck step |
| 507 | WARN | go:pkg/webui, py:test_ui_mod.py, test_rootfs_overlay.sh, test_colorfx_property.c:harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run, test_az04_hook.c, test_color_fx_hook.c, test_rt_budget.c, test_rt_callback.c | test_colorfx_property.c harness boots the retired 5.3.0 Engine (library has 5.4.0 profiles only); not run; + deck step |
| 508 | WARN | - | no automated test named |
| 509 | PASS | go:pkg/webui, py:test_docs_audit.py | - |
| 510 | PASS | test_rt_budget.c | - |
| 511 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 512 | PASS | go:internal/cli, go:pkg/webui, test_rootfs_overlay.sh | - |
| 513 | PASS | suite:tools/stems, go:internal/stems, test_rootfs_overlay.sh | - |
| 514 | WARN | - | no automated test named |
| 515 | PASS | go:pkg/bridge, go:pkg/compat, go:pkg/rbstate | - |
| 516 | PASS | go:pkg/webui, py:test_ui_mod.py, test_stems_import_only.c | - |
| 517 | PASS | test_edisksd_hook.c | - |
| 518 | PASS | py:test_ui_mod.py | - |
| 519 | PASS | go:internal/cli | - |
| 520 | PASS | go:pkg/webui | - |
| 521 | PASS | go:pkg/bridge, py:test_ui_mod.py | - |
| 522 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 523 | PASS | go:pkg/analyzer, go:pkg/dbhealer, go:pkg/enginedb | - |
| 524 | PASS | go:pkg/webui, test_rekordbox_analysis.c | - |
| 525 | PASS | go:pkg/deemixclient, go:pkg/webui, py:test_ui_mod.py, test_shadow_analysis.c | - |
| 526 | PASS | test_phono_output.c | - |
| 527 | WARN | py:test_ui_mod.py | no py test_bug3_hot_cue_loop_in_cues_mode_and_leds |
| 528 | PASS | py:test_ui_mod.py, py:test_shadow_loops.py | - |
| 529 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 530 | PASS | go:pkg/webui, py:test_ui_mod.py, test_mixstream_hook.c, test_roll_triplets.c, test_stems_feature.c | - |
| 531 | PASS | go:pkg/webui, test_roll_triplets.c | - |
| 532 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 533 | PASS | go:pkg/webui | - |
| 534 | PASS | go:pkg/bridge, go:pkg/rekordbox, go:pkg/webui | - |
| 535 | PASS | py:test_data_bundle.py | - |
| 536 | PASS | go:internal/baseupgrade, py:test_data_bundle.py | - |
| 537 | PASS | go:pkg/webui, py:test_ui_mod.py, test_color_fx_hook.c | - |
| 538 | PASS | py:test_ui_mod.py | - |
| 539 | PASS | test_rootfs_overlay.sh, test_color_fx_hook.c, test_fx_selector.sh | - |
| 541 | PASS | py:test_ui_mod.py, doc-shots.sh | - |
| 542 | PASS | go:internal/cli, go:pkg/bridge | - |
| 543 | PASS | go:pkg/webui | - |
| 544 | PASS | go:pkg/webui | - |
| 545 | PASS | go:pkg/providers | - |
| 546 | PASS | go:pkg/lighting | - |
| 547 | PASS | go:pkg/history | - |
| 548 | PASS | go:pkg/enginedb | - |
| 549 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 550 | PASS | go:pkg/webui, py:test_perf_telemetry.py | - |
| 551 | PASS | go:pkg/enginedb | - |
| 552 | PASS | go:pkg/bridge | - |
| 553 | PASS | py:test_ui_mod.py | - |
| 554 | PASS | go:pkg/mods, go:pkg/webui | - |
| 555 | PASS | go:pkg/bridge | - |
| 556 | PASS | go:pkg/bridge | - |
| 557 | PASS | go:pkg/webui | - |
| 558 | PASS | go:pkg/mods | - |
| 559 | PASS | go:pkg/mods, py:test_mods.py | + deck step |
| 560 | PASS | py:test_engine_choice.py, py:test_shift_windows.py | - |
| 561 | PASS | go:internal/stemsproc, go:pkg/webui, test_az04_hook.c | - |
| 562 | PASS | go:pkg/bridge, go:pkg/enginedb | + deck step |
| 563 | PASS | go:pkg/mods, py:test_az01_packer.py, py:test_data_bundle.py, test_rootfs_overlay.sh | + deck step |
| 564 | WARN | go:pkg/webui | no Go TestTidalDirectPairingPayloadNormalization |
| 565 | WARN | - | no automated test named |
| 566 | WARN | - | no automated test named |
| 567 | PASS | py:test_mods.py | - |
| 568 | PASS | py:test_ui_mod.py, test_color_fx_hook.c | - |
| 569 | PASS | py:test_ui_mod.py | + deck step |
| 570 | PASS | go:cmd/enginex-relay | - |
| 571 | PASS | go:pkg/webui | - |
| 572 | PASS | py:test_ui_mod.py | - |
| 573 | PASS | test_bt_out.c | - |
| 574 | WARN | - | no automated test named |
| 575 | PASS | test_mic_live.c | + deck step |
| 576 | PASS | suite:tools/splash | - |
| 577 | PASS | py:test_ui_mod.py | - |
| 578 | PASS | go:pkg/webui, py:test_stagelinq_timeout_ui.py, test_stagelinq_wlan.c | - |
| 579 | PASS | go:pkg/webui, py:test_remote_hint_ui.py | - |
| 580 | PASS | py:test_data_bundle.py | - |
| 581 | PASS | py:test_ui_mod.py | - |
| 582 | PASS | py:test_sc6000_touch.py, test_rootfs_overlay.sh | - |
| 583 | PASS | py:test_ui_mod.py | - |
| 584 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 585 | PASS | go:docs/mods/src/usb-4ch-mixer, go:pkg/mods, go:pkg/webui, py:test_mods.py, test_rootfs_overlay.sh, test_tap4_hook.c | - |
| 586 | PASS | go:internal/audioheader, go:pkg/analyzer, go:pkg/enginedb | - |
| 587 | PASS | go:pkg/offsetengine, go:pkg/webui | - |
| 588 | PASS | go:pkg/offsetengine | - |
| 589 | PASS | go:pkg/analyzer, go:pkg/offsetengine | - |
| 590 | PASS | py:test_ui_mod.py, py:test_mixstream_fx_amount.py | - |
| 591 | PASS | go:pkg/webui | - |
| 592 | PASS | go:pkg/bridge | - |
| 593 | PASS | go:pkg/providers, go:pkg/webui | - |
| 594 | PASS | go:pkg/webui | - |
| 595 | PASS | go:pkg/webui | - |
| 596 | PASS | go:pkg/webui | - |
| 597 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 598 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 599 | PASS | py:test_mods.py, test_mods_chroot.sh | + deck step |
| 600 | PASS | go:pkg/providers, go:pkg/webui, py:test_data_bundle.py, test_rootfs_overlay.sh | - |
| 601 | PASS | go:pkg/providers, go:pkg/webui, py:test_ui_mod.py, py:test_wifi_suppression.py | + deck step |
| 602 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step |
| 603 | PASS | go:pkg/prolink, go:pkg/webui | + deck step |
| 604 | PASS | go:pkg/providers, go:pkg/webui | - |
| 605 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_show_linked_player.py, test_rootfs_overlay.sh, test_stems_feature.c | - |
| 606 | PASS | go:pkg/webui, py:test_ui_mod.py, test_flanger_scope.c | + deck step |
| 607 | PASS | go:pkg/webui, test_link_socket.c | - |
| 608 | PASS | go:pkg/analyzer, go:pkg/webui, py:test_ui_mod.py | - |
| 609 | PASS | py:test_recording_ui_escape.py, test_battery_power_opt.sh, test_boot_safety.sh, test_rootfs_overlay.sh, test_edisksd_hook.c, test_recording_usb_guard.c, test_s12_recorder_buffer.c | + deck step |
| 610 | PASS | py:test_az01_packer.py, test_rootfs_overlay.sh | + deck step |
| 611 | PASS | py:test_ui_mod.py, py:test_ui_perf.py, test_rootfs_overlay.sh, test_qml_cache.c | + deck step |
| 612 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 613 | PASS | py:test_ui_mod.py | - |
| 614 | PASS | test_rootfs_overlay.sh, test_battery_brightness.c | - |
| 615 | PASS | py:test_ui_mod.py | - |
| 616 | PASS | go:pkg/providers, go:pkg/webui, py:test_ui_mod.py | - |
| 617 | PASS | go:pkg/enginedb | - |
| 618 | PASS | go:pkg/webui, test_lc6000_usb_hub.c, test_rt_budget.c | + deck step |
| 619 | PASS | go:pkg/webui, py:test_data_bundle.py | + deck step |
| 620 | PASS | py:test_az01_packer.py, py:test_data_bundle.py, test_sclive4_bootstrap.sh | + deck step |
| 621 | PASS | py:test_engine_aac.py, py:test_worker.py, py:test_bh2_a9.py, py:test_readahead.py, py:test_official_backend.py, py:test_score.py, py:test_engine_choice.py, py:test_shift_windows.py, go:cmd/enginex-relay, go:internal/stems, go:pkg/webui, py:test_docs_audit.py, py:test_ui_mod.py, py:test_official_backend.py | + deck step |
| 622 | PASS | py:test_engine_aac.py, py:test_worker.py, py:test_bh2_a9.py, py:test_readahead.py, py:test_official_backend.py, py:test_score.py, py:test_engine_choice.py, py:test_shift_windows.py, go:internal/stems, go:pkg/webui | - |
| 623 | PASS | suite:tools/splash, py:test_splash_tool.py | - |
| 624 | PASS | py:test_gen2_gate_tool.py, py:test_gen2_gate_guards.py, py:test_gen2_gate_guards.py | gate (5.4.0.3) |
| 625 | PASS | go:pkg/deemixclient, go:pkg/webui | - |
| 626 | PASS | py:test_stems_console_page.py | gate (5.4.0.3) |
| 627 | PASS | py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | - |
| 628 | PASS | py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | - |
| 629 | PASS | py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | + deck step |
| 630 | PASS | go:internal/stems, go:pkg/webui, py:test_stems_console_page.py | - |
| 631 | PASS | go:pkg/webui, py:test_stems_console_page.py | - |
| 632 | PASS | go:pkg/webui, py:test_stems_console_page.py, py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | gate (5.4.0.3) |
| 633 | PASS | go:internal/stems | - |
| 634 | PASS | go:internal/stems | - |
| 635 | PASS | py:test_ui_mod.py, doc-shots.sh | + deck step |
| 636 | PASS | py:test_ui_mod.py, doc-shots.sh | + deck step |
| 637 | PASS | go:pkg/webui, py:test_ui_mod.py, test_color_fx_hook.c, test_color_fx_new.c, test_color_fx_rate.c, test_rt_budget.c, test_rt_callback.c | + deck step |
| 638 | PASS | py:test_stems_deck_list_qml.py, py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | - |
| 639 | PASS | py:test_stems_deck_list_qml.py | - |
| 640 | PASS | py:test_stems_deck_list_qml.py | - |
| 641 | PASS | py:test_stems_identity_qml.py | - |
| 642 | PASS | go:pkg/webui, py:test_stems_identity_qml.py | - |
| 643 | PASS | go:pkg/webui, py:test_stems_console_page.py | gate (5.4.0.3) |
| 644 | PASS | go:pkg/analyzer, go:pkg/webui, py:test_ui_mod.py, test_analyzer_conformance.sh | + deck step |
| 645 | PASS | go:pkg/webui, py:test_stems_console_page.py, py:test_stems_manager_qml.py | - |
| 646 | PASS | go:pkg/webui, py:test_stems_console_page.py, py:test_stems_manager_qml.py | - |
| 647 | PASS | go:pkg/webui | - |
| 648 | PASS | go:pkg/webui | - |
| 649 | PASS | go:pkg/webui, py:test_stems_console_page.py, py:test_stems_console_pin_qml.py, py:test_stems_identity_qml.py | - |
| 650 | PASS | go:pkg/analyzer | - |
| 651 | PASS | go:pkg/webui | - |
| 652 | PASS | py:test_ui_mod.py | - |
| 653 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 654 | PASS | py:test_ui_mod.py | - |
| 655 | PASS | go:pkg/webui, py:test_stems_console_page.py | - |
| 656 | PASS | py:test_stems_deck_list_qml.py | - |
| 657 | PASS | py:test_stems_deck_list_qml.py, py:test_ui_mod.py | - |
| 658 | PASS | py:test_stems_reanalyze_qml.py | - |
| 659 | PASS | go:pkg/webui, py:test_stems_manager_qml.py | - |
| 660 | PASS | go:pkg/bridge | - |
| 661 | PASS | go:pkg/bridge | - |
| 662 | PASS | go:pkg/bridge | - |
