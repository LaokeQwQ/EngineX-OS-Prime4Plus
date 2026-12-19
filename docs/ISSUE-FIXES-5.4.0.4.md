# EngineX OS 5.4.0.4 Release and Issue Fix Record

<!-- Skeleton written by the docs lane before the build. Fill every TBD at release (release-workflow steps 4-6, 9),
     resolve the docs lane's pending markers with the lead's merged / missed list, and give every wave-2 lane its
     renumbered checklist rows in section 1 (test_docs_5403_labels.test_fix_record_cites_every_new_regression_row
     fails until every row from 600 up is cited by a change in this record or the 5.4.0.3 one). -->

- **Release tag in the manifest**: `v5.4.0.4` (new version; `newerVersion` sees `5.4.0.4` as newer than `5.4.0.3` and every `v5.4.0.3-rN`).
- **Scope**: `v5.4.0.3-r5` → `v5.4.0.4`. `v5.4.0.3-r5` was the beta of 5.4.0.4, so 5.4.0.4 also carries every r5 change for decks that skipped r5 (see `docs/ISSUE-FIXES-5.4.0.3.md`, section 1a, "5.4.0.3 r5").
- **Build commit**: `TBD`, built in a clean directory (`build-release.sh 5.4.0.4 … none …`, `build-installer.sh`, `sign-release.sh`).
- **Rollback point**: tag `v5.4.0.3-r5` (`b0aab47d429a572817ad8e80d5c8926d859d6a6a`).
- **Artifacts**: 20 release artifacts (`16 *-Update.img` [8 Gen-1 + 8 Gen-2] + `4 EngineX-Installer-5.4.0.4-*`), plus `RELEASE-TAG.txt`, `SHA256SUMS.txt` and `SHA256SUMS.txt.sig` (23 files).
- **Signature**: `TBD` (`sign-release.sh` on the build host; after the upload, the published `SHA256SUMS.txt` and `.sig` downloaded again and checked with `enginex-sign --verify`).
- **Upgrade gates** (old image: `release-5.4.0.3-r5`): Gen-1 SC5000 JP07 `TBD`, SC6000 JP13 `TBD`, PRIME 4 JC11 `TBD`; Gen-2 SC LIVE 4 JP21 `TBD`, SYSTEM ONE RMZ2 `TBD`. Engine patches applied and DSP guards: `TBD` (r5: 23 / 23 / 30, 35, 27; DSP 21). Record why if a count moved.
- **Real-deck impact**: `TBD`. Known at the time of writing: the rebuilt `libengine-ui-hook.so` and UI pack load on first boot; the new settings start at the stock behaviour (`Tap waveform to preview` off, `SoundSwitch Quick Access` off); Performance Mode keeps its level; settings, library and music are kept.
- **Issues**: `TBD` (drafts in the lead's release folder: `REPLIES.md`).

---

## 1. Change & Issue Fix Summary (`v5.4.0.3-r5` → `v5.4.0.4`)

The user-visible text is in the GitHub Release notes for `v5.4.0.4`. Row numbers refer to the integrated regression checklist. Rows and commits are those of `integrate/5404` as pushed to `main` (wave 1 renumbered in `27d5c1fc4`, wave 2 in `6d018782f`, `cb3c82833`, `028b09756`, `68258060a`, `f9f797b03`); each lane merge is named with the lane head it took.

| Topic / Issue | Scope | Regression row | Commit | Real-deck status |
| --- | --- | --- | --- | --- |
| **#490 Tap waveform to preview (opt-in)** | `build_packs.py`, `pkg/webui` (`tap_waveform_preview`), `i18n.tsv` | 721 | `970b942c4` (merge of `705d99cb5`; parse as Go reads it: `2cd470c1d`) | real-Engine helper path on JP07 / JC11; touch on a deck not checked |
| **#489 SoundSwitch quick access (opt-in, follows Lighting)** | `build_packs.py` (inline top-bar button), `pkg/webui`, `i18n.tsv` | 722 | `8d32cf7c2` (merge of `610b935cf`) | JC11 sandbox on / off / tap; real lighting backend not checked |
| **Performance Mode confirm, paused hints, Layer A/B stepper, translated prompt buttons** | `build_packs.py`, `pkg/webui/index.html`, `i18n.tsv` | 723 | `6ca09b38f` (merge of `c89a5693a`; harness `947000788`) | JP07 probes in four languages |
| **B2B USB preparation gate and Instant Double timer guard** | `build_packs.py`, `pkg/bridge`, `internal/cli` | 720 | `7b355730b` (merge of `06fef5b05`; harness `947000788`) | JC11 / JP21 real-Engine probes; the original freeze not reproduced |
| **#492 PQTZ-only constant grids collapse to two anchors** | `pkg/enginedb` | 718 | `961441a83` (merge of `3024a21c2`; tests `720c43a4d`) | - |
| **#491 Dynamic PQT2 grids use a bounded global fit; on-demand wait capped at 75 ms; the Link serves the owner's staged row** | `pkg/enginedb`, `pkg/bridge`, `pkg/webui` (`rekordbox_owner_grid.go`), `rekordbox_stage.h` | 719 | `961441a83` (merge of `3024a21c2`); `720c43a4d`; owner grid `2cd470c1d`, `9d86fbc75`, `1d8b74617`, `7dfba2561` | deck BPM read not checked (sandbox stalls before `SongLoaded` on main too) |
| **Startup film (AAA), reviewed seams, version badge, EngineX firmware splash** | `tools/bootvid`, `tools/ui-mod` (`bootvid_hook.h`, `splash_anim.py`), `build_packs.py`, `build-release.sh`, `build-data-bundle.py`, `splash_tool.py` | 717, 730 | `0a7aa2151` (merge of `4f7374775`); hook `c6f665aa3` | real-Engine seam grabs on JP07, JC11 / SYSTEM ONE layout; the physical panel hand-over is owed (gap entry 57) |
| **PR #495 (sklempert) and UI-scale lane: deck header keeps title and artist** | `build_packs.py` (shadow Loader) | 728–729 | `ace227ddf` (cda4ce9a6, author Simon Klempert), `3e876d0f6` (0bf521019) | real-Engine header renders on armhf boards; AZ04 by the static QML check; not checked on a deck |
| **#496 4-deck view: title and artist fit without overlapping** | `build_packs.py` (4-deck header) | 745 | `c4bc791b5` (fd32a27d0); probe and tests `af601eda1` (df682dfa0), `f5349e900` (7eecc9fdc), `3f7e36523` (df21e5f30), `6ae37a93c` (bebe61d28) | real-Engine deck-header probe (lines measured at every UI Scale, 2-deck and 4-deck); not checked on a deck |
| **Color FX hand-over and start on all mixer models** | `engine_ui_hook.c`, `build_packs.py`, `i18n.tsv` | 726–727 | `ada6d8ca0` (merge of `7236298df`); hook `559678e15` | C tests native / armhf / ASan and RT budget; CPU of the off-centre wake not measured on a deck |
| **#481 FX Off on Track Load on one-button FX boards; #475 SC LIVE 4 pad levels** | `build_packs.py` (controller QML) | 724–725 | `e254c0d6b` (merge of `9dbcad92e`) | JP21 real-Engine probes (`fx-led-sandbox.sh`, `PADLED … PASS`); LED levels not seen on hardware |
| **#451 cold-boot sign-in, log export, Engine exit lines** | `engine-ui-guard`, `build_packs.py`, `pkg/webui/logs*.go`, `internal/cli` | 739–741 | `2e729d474` (merge of `f56fd489f`) | cause read from the reported PRIME 4 G2 export; overlay / boot-safety / Go tests; not shown on a deck |
| **#451 AZ04 Mode C sizing, unchanged files kept, bounded UI-pack staging, copy fallback, parked stand-in** | `cmd/enginex-installer`, `internal/installer/ext4`, `build-data-bundle.py`, `release-gate-gen2.sh` | 731–738 | `954132c48` (merge of `894a75957`) | Gen-2 gate with a realistic AZ04 `/data` (lane); RMZ2 gate at release |
| **MIXSTREAM PRO: a DVS deck without timecode leaves its jog to the DJ; panel meters follow their own decks** | `build_packs.py` (DVS follower) | 742–743 | `39ee7e3e9` (merge of `52cf3ea1d`) | real NH08 / JC11 / JC16 Engine sandboxes with the real stream-sync and enginex-dvsd (all checks pass), panel meter probe on NH08; the reporter's own deck not checked yet |
| **rekordbox: playlists added in rekordbox after a re-export appear again (r5 regression of the #423 tightening), also a new top-level playlist** | `pkg/bridge/consent.go` (`recoverEmptyRoots` source-side check) | 744 | `ce71d6b06` (merge of `1762bd7a7`: lane `d5161e983` plus the reviewer's `5d20a7234`, `1762bd7a7`) | fail-before on r5 and pass on r4 in `TestPort5NewNestedPlaylistAfterEngineRebuild`; #423 / #418 / Port5 tests; not checked with the reporter's own library |
| **Integration: a late deck-state answer after the deck object is rebuilt is dropped (JC11 `scDeckStateReq` error)** | `build_packs.py` (BeatGridX deck-state bridge) | - (sandbox-only log error; guarded by `DeckStateNotifierTest.test_late_answer_after_the_deck_object_is_rebuilt_is_ignored`) | `abdd94582` | JC11 overlap renders show no `scDeckStateReq` line |

## 1b. Deferred to the next update

- **#493 microphone reverb on SC LIVE 2 / SC LIVE 4**: the armhf Engine has the Mic FX classes but does not construct the processor on JP20 / JP21; an injected stock assignment does not create it. No change shipped (`docs/issue493-micreverb.md` on `lane/5404-micreverb`).
- **#494 SSH password login**: waiting for the maintainer's decision.
- Every other wave-2 lane is in the build (film, Color FX, SC LIVE 4 LEDs, UI-scale header with #496, AZ04 space, #451, MIXSTREAM PRO DVS jog/meters, rekordbox re-export playlists).

---

## 2. Verification & Release Gate Results

### 2.1 Automated suites

`TBD` (final tree: `test_ui_mod.py`, Go `-race ./...`, `unittest discover -s tools/az01-packer` and `-s tools/stems`, `tests/test_rootfs_overlay.sh`, the C suites, RT budget and callback with zero misses, Gen-2 bootstraps).

### 2.2 Regression checklist walk

`TBD` (every automated and sandbox row of `docs/REGRESSION-CHECKLIST.md`; Appendix A).

### 2.3 Upgrade gates (`v5.4.0.3-r5` → `v5.4.0.4`)

`TBD`

### 2.4 Final images and splash

`TBD`. The startup film is in the build and the Gen-1 images carry the EngineX pre-Linux splash again, so the step-4 decode must show the EngineX lockup with `5.4.0.4`. The previews were rendered from the official SC5000 5.4.0 splash with the merged tree's tool, the same call `build-release.sh` makes: `splash_tool.py render --preset enginex-logo --version 5.4.0.4 --png docs/assets/boot-splash-enginex.png --portrait-png docs/assets/boot-splash-enginex-portrait.png` (sha256 `91d69b8e…f5ef` landscape, `0a8dd941…a044` portrait, digits checked at 400 %).

## 3. Release Artifacts SHA-256 (`v5.4.0.4`, 20 Artifacts + `RELEASE-TAG.txt`)

`TBD`

## 4. Physical verification scope

`TBD`

## 5. Issues commented or closed

`TBD`

## 6. Build-host cleanup

`TBD` (lab baseline `release-5.4.0.4` replaces `release-5.4.0.3-r5`).

## Appendix A. Regression checklist walk, per row

`TBD`
