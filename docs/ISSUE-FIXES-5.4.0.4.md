# EngineX OS 5.4.0.4 Release and Issue Fix Record

- **Published**: 2026-12-19 00:05:11 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4>, tag `v5.4.0.4` on the build commit, marked Latest (`releases/latest` returns `v5.4.0.4`).
- **Release tag in the manifest**: `v5.4.0.4` (new version; `newerVersion` sees `5.4.0.4` as newer than `5.4.0.3` and every `v5.4.0.3-rN`).
- **Scope**: `v5.4.0.3-r5` → `v5.4.0.4`. `v5.4.0.3-r5` was the beta of 5.4.0.4, so 5.4.0.4 also carries every r5 change for decks that skipped r5 (see `docs/ISSUE-FIXES-5.4.0.3.md`, section 1a, "5.4.0.3 r5").
- **Build commit**: `b0f3aa74dfb89c52f5df962d6f06ffe7da1b9af2` (`origin/main` when built), built in a clean directory (`build-release.sh 5.4.0.4 … none …`, `build-installer.sh`, `sign-release.sh`).
- **Rollback point**: tag `v5.4.0.3-r5` (`b0aab47d429a572817ad8e80d5c8926d859d6a6a`).
- **Artifacts**: 20 release artifacts (`16 *-Update.img` [8 Gen-1 + 8 Gen-2] + `4 EngineX-Installer-5.4.0.4-*`), plus `RELEASE-TAG.txt`, `SHA256SUMS.txt` and `SHA256SUMS.txt.sig` (23 files).
- **Signature**: `SHA256SUMS.txt.sig` made by `sign-release.sh` and verified on the build host; checked again from the output with `enginex-sign --verify --tag v5.4.0.4`: verified (a control with `--tag v5.4.0.5` is refused). After the upload: the Release has 23 assets and each asset's digest equals the build's (`SHA256SUMS.txt` lines plus `SHA256SUMS.txt` and `.sig` themselves, 23 of 23); `SHA256SUMS.txt` and `.sig` downloaded again into a fresh directory are byte-identical to the build's and verify with `enginex-sign --verify --tag v5.4.0.4`. All 20 download links of the READMEs and the docs site (`releases/latest/download/...`) return 200.
- **Upgrade gates** (old image: `release-5.4.0.3-r5`): Gen-1 SC5000 JP07 217 PASS / 0 FAIL, SC6000 JP13 217 / 0, PRIME 4 JC11 217 / 0; Gen-2 SC LIVE 4 JP21 201 / 0, SYSTEM ONE RMZ2 155 / 0 (exit 0 each, no WARN line, `systemd-analyze verify` output empty). Engine patches applied 23 / 23 / 30, 35, 27 and 21 DSP guards on every model: unchanged from r5.
- **Real-deck impact**: no deck run before publication (section 4 lists the checks owed). Expected: the rebuilt `libengine-ui-hook.so` and UI pack load on first boot; the new settings start at the stock behaviour (`Tap waveform to preview` off, `SoundSwitch Quick Access` off); Performance Mode keeps its level; settings, library and music are kept.
- **Issues**: see section 5.
- **Re-release `v5.4.0.4-r2` (2026-12-19)**: rekordbox hot cues (the on-demand wait back to 1500 ms), #497 console notices, #494 SSH password; see section 7. Its files replace this build's on the `v5.4.0.4` Release.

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
| **#491 Dynamic PQT2 grids use a bounded global fit; on-demand wait capped at 75 ms (reverted in r2, row 750); the Link serves the owner's staged row** | `pkg/enginedb`, `pkg/bridge`, `pkg/webui` (`rekordbox_owner_grid.go`), `rekordbox_stage.h` | 719 | `961441a83` (merge of `3024a21c2`); `720c43a4d`; owner grid `2cd470c1d`, `9d86fbc75`, `1d8b74617`, `7dfba2561` | deck BPM read not checked (sandbox stalls before `SongLoaded` on main too) |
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
| **r2: rekordbox hot cues back: the on-demand wait is 1500 ms again (revert of `1e872d400`)** | `rekordbox_stage.h`, hook binaries, `test_rekordbox_stage.c`, `pkg/bridge` test | 750 | `f6eb31dd9`, `8a7398249`, `8b0add845` (section 7) | cold-stick hot cues owed on a deck |
| **r2: #497 safe-mode and full-storage notices in the Web Console** | `pkg/webui` (`index.html`, `space_backstop.go`, `ui_settings.go`) | 746–747 | `21b1ee1a5`, `5ea28f111` (section 7) | notices owed on a deck |
| **r2: #494 root password over SSH on first-generation decks; second-generation decks serve a host key of their own** | `pkg/webui` (`system_admin.go`, `views.go`, `index.html`), `az01_packer.py`, `build-data-bundle.py` | 748–749 | `66d4758eb`, `0de6c9eea`, `4662e266e`, `a0700de4b` (section 7) | sandbox logins on the 5.4.0.4 JP07 rootfs and the stock SC LIVE 4 / SYSTEM ONE rootfs; no deck run (maintainer: release directly) |
| **r2: an old "Auto" Stems processing setting from 5.3.0.5-5.4.0.1 returns to "Official (Engine)" once (settings schema 2)** | `az01_packer.py`, `build-data-bundle.py` | 751 | `d5d44840d` (lane `9c6230209`, section 7) | - |
| **r2: a second-generation Factory Reset equals the stock reset; EngineX stays installed as a fresh install** | `engine_ui_hook.c` (Factory Reset hook, service stop check and retry), `test_gen2_img.c` | 752 | `0535f6252`, `6b6725f31` (lane `36d49e0b7`, `93102e3ea`); hook binaries `2c42edd9d` (section 7) | reset on a deck owed (gap entry 59) |
| **r2: a Mod EngineX quarantined by itself is shown in the Web Console with its error** | `pkg/webui` (`mods.go`, `index.html`) | 753 | `8dd3c304b` (lane `eea331d84`, section 7) | - |
| **r2: #339 closing Bluetooth audio with the on-screen X gives the deck's platter back (stock's "-1" release, all models)** | `build_packs.py`, `test_ui_mod.py`; sandbox tools `jog-midi-probe.qml`, `fake-bluez.py`, `jog-scratch-sandbox.sh` (not packaged) | 754 | `cae4c385b` (lane `9c54b7aeb`); tooling `01b293487`, `995d9aed0` (lane `23fd42f7f`, `aff64e52f`) (section 7) | JP07 / JC11 real-Engine renders; the X on a deck owed |
| **r2: #451 an unexpected Engine stop keeps its log as "Last crash" within about a second; a requested stop writes nothing; the log copies of a long session fit their budgets at deck speed** | `pkg/webui` (`logs_crash.go`, `engine_watch_linux.go`, `logs_export.go`, `logs.go`), `engine-ui-guard`; sandboxes `crash-log-sandbox.sh`, `log-copy-sandbox.sh`, `pid1-stop-sandbox.sh` (not packaged) | 755–757 | `8acea761e` (merge of lane `4891c3c27`; checklist `7eba46904`) (section 7) | real Engine and the deck's systemd 255 as PID 1 in the sandbox; no real deck yet; known limit: a `Reboot` / `UpdateFrom*` quit during stream-sync's own ~3 s restart is lost |
| **r2: the Gen-2 release gate brings the 64-bit AZ04 Engine to its UI, so the live-UI checks run on PRIME 4 G2 and SYSTEM ONE too; 64-bit exemptions and board lists ratcheted** | `release-gate-gen2.sh`, `cc-fit-identity.c` (sandbox only), `test_gen2_gate_guards.py`, `test_64bit_board_lists.py`, `test_hook_feature_coverage.py`, `check_hook_features.py`, `test_az04_hook.c`, doc-shots capture modes, `build_packs.py` (SYSTEMONE console-deck name), `release-workflow.md` | 758 | `d2f1af904` (merge of lane `fd53de882`; checklist `711c57dac`) (section 7) | gate only; AZ04 applied stays 27 (lane B not in r2) |
| **r2: 64-bit (PRIME 4 G2, SYSTEM ONE): the standalone players' shadow and sync features are hardware N/A, the A64 streamed-overview replay stays guarded in the shipped hook, and the PX selector and the #369 Reverb tail choices are not offered (the Web Console hides the tail row)** | `engine_ui_hook.c` (AZ04 exemption reasons, A64 replay guard), `test_az04_hook.c`, `test_hook_feature_coverage.py` (release-mode guard), `check_hook_features.py` (ratchet allowlist shrunk by the 7 resolved entries), `index.html` (comment) | 761–762 | `e65c242e1` (merge of lane `1de2c84f9`; checklist `d20a6d2cf`) (section 7) | AZ04 native hook tests; no deck run; #369 on 64-bit waits for the maintainer |
| **r2: DVS (#333) on the all-in-ones takes the right input from the unit's 8-channel capture, runs on several decks at once (up to four on 8-channel units), refuses an unavailable input safely and shows the input, its level and the reason in the Web Console; units with one stereo input run DVS on Deck 1** | `engine_ui_hook.c`, `dvs_rt.h`, `tools/dvs/dvsd.c`, `pkg/webui/index.html`, tests (`test_dvs_rt.c`, `test_dvsd.c`, `test_rt_budget.c`, `test_rt_callback.c`, `dvs_test.go`); sandbox `dvs-sandbox.sh`, `dvs-sandbox-fixture.c`, `dvs-sandbox-multi-probe.qml` (not packaged) | 702 | `09beaf71f` (merge of lane `4815dcd98`) (section 7) | JC11 two-pair sandbox, JC16 / NH08 / JP11 routing; no deck run yet |
| **r2: #51 a CDJ posted through the Pro DJ Link API right after sharing is switched off is no longer wiped by the delayed stop (each stop clears only what came before its request)** | `internal/cli/prolink_embed.go`, `pkg/webui/prolink.go`, `prolinkstop.go`, `server.go`, `internal/cli/prolink_stop_race_test.go`; sandbox `prolink-stop-replay.sh` (not packaged) | 764 | `b98e4d8d7` (merge of lane `e2eed6861`, GPT review re-check 1 PASS) (section 7) | found by the r2 RMZ2 gate; replay 20 / 20 (16 / 20 before); no deck run |
| **r2: #503 with Tap waveform to preview off, the tap that selects a track row only selects it (the setting made no difference)** | `build_packs.py` (`TrackList.qml` row press), `test_ui_mod.py`; sandbox tools `tap-preview-probe.qml`, `doc-shots.sh` (not packaged) | 759 | `1c424c369`; tooling `fa9a9a0fe`, `bea26e0d3`, `16f7d3ecc` (lane `lane/503-tap-preview`) | JP21 / JP07 / JC11 real-Engine runs with real touch events; the taps on a deck owed |
| **r2: #463 channel EQ/Stems mode badges off by default, with a Show EQ/Stems Mode Badges switch (deck and Web Console, live)** | `build_packs.py`, `i18n.tsv`, `pkg/webui` (`ui_settings.go`, `settings_copy.go`, `index.html`), tests; sandbox tools `eq-badges-probe.qml`, `doc-shots.sh` (not packaged) | 760 | lane `lane/503-tap-preview` (after the #503 commits) | JC11 / JP21 real-Engine status bar renders off and on; the badges on a deck owed |
| **r2: the startup film plays on every deck: Engine's unlock-to-boot state (true before the splash exists) no longer cuts it to the finale, and the stock hand-over waits for the finale** | `splash_anim.py`, `build_packs.py` (`SplashScreen.qml` hand-over), `test_boot_anim.py` | 763 | lane `bootfilm-real-deck` | the film on a deck owed |
| **r2: #506 a channel switched to LINE and back (PRIME 4 / 4+ switch, SC LIVE 4 / PRIME 4 G2 Mixer menu) gets its deck's track back, paused, where it was; review 49d5e4e5 closed (escaped URL, kept switch-time proof, bounded dialog wait), one load at a time; review 2: a track the DJ takes over (same-track reload, hot cue, play, CUE, jog) is never moved; review 3: nor a DJ load made while the keeper's load is on its way** | `build_packs.py` (`scLineKeep*`), `pkg/webui/line_keep.go` and its loopback route, `test_ui_mod.py`, `line_keep_test.go`; sandbox tools `fx-led-sandbox.sh` (`FXLED_SUITE`, `FXLED_MEDIA`), `jog-midi-probe.qml` (`keep` mode) (not packaged) | 765 | `75ee16908` (merge of lane `allinone-source-switch`, head `dbbe4364b`) | JC11S / JC11 / JP21 / JP24 real-Engine sandboxes; the switch on real decks owed |
| **r2: #501 the 4-deck title and artist at the stock Engine sizes (maintainer: "use the factory default"): the Grouped mini header sets no font, so stock `ArtistSong.qml`'s sizes apply; on a loaded deck the artist sits beside the title, never overlapping or shrunk, also for headers created on decks that were loaded before the switch to 4 decks (review fix)** | `build_packs.py` (Grouped mini header), `test_ui_mod.py`; sandbox tools `deck-header-probe.qml`, `doc-shots.sh` (JP21 audio stub; not packaged) | 766 | `a480e1e43` (merge of lane `501-4deck-text`, head `efd70f72b`) | JP21 / JC11 real-Engine 4-deck renders (`FIT ok mode=beside` on every loaded deck, both load orders, four languages); the 4-deck view on a deck owed |
| **r2: every EngineX text follows the deck's Language row live, with no Engine restart (maintainer report: after switching to English the playlist and some sidebar items stayed Chinese); shared Chinese spellings get their right English; the History root's breadcrumb title follows too** | `build_packs.py` (`scT` / `scI18n`, sidebar branches, hints, prompts, UIKit files), `test_ui_mod.py`, `test_lang_switch_compare.py`; sandbox tools `lang-switch-probe.qml`, `lang_switch_compare.py`, `doc-shots.sh` `DOC_SHOT_LANG_SWITCH` (not packaged) | 767 | `18e8c5326` (merge of lane `lang-follow-engine`, head `7c527f2d8`) | JP07 / JC11 real-Engine live switches zh-Hans→en, en→zh-Hans, es→zh-Hant equal a fresh start (FAIL on `31e9d6cd5`); the switch on a deck owed |
| **r2: rekordbox 5 stick (no AIFF tracks, empty playlists, red rows; not reproduced in three rounds): regression tests for an RKB5-shaped export (AIFF variants, playlist memberships, PCOB / PCO2 cues on both paths, Mac-stick AppleDouble and Unicode paths) and a capped missing-file journal line (at most 20 paths per fill, the rest counted in the fill summary)** | `pkg/bridge/fill.go`, `rb5_export_test.go`, `rb5_mac_stick_test.go`, `missing_log_test.go` | 768 | `c79d8f362` (merge of lane `rb5-export`, head `55073f470`) | JC11S real-Engine sandbox accepts the AIFF variants; playlist visibility on a deck and the reporter's stick owed |
| **r2: rekordbox tracks no longer rebuild their overview waveform when loaded (5.4.0.4 regression of `1e872d400`'s 75 ms wait, fixed by the row-750 revert); the cold-stick test now requires `trackData` and `overviewWaveFormData` in the row after the on-demand fill. The scrolling waveform is built from audio by stock Engine, not a regression** | `tools/ui-mod/test_rekordbox_stage.c` (test only) | 769 | `963326eaf` (merge of lane `rb-waveforms`, head `527994465`); the fix itself `f6eb31dd9` | JP07 / JC11 real-Engine runs: the on-demand fill, no `OfflineAnalyzer` pass for the filled track; the overview on a deck owed |
| **r2: #502 PX effects on SC LIVE 4 and the other boards whose FX units share one ChannelDJFx owner play the selected effect instead of the stock Flanger: one route state machine per owner (the latest completed selection owns the route; the unit holding the stock carrier Mix hands it over with the user's Mix), a try-only gate with coalesced recorded state so no hook on an audio thread waits (the control hooks run on SCHED_RR 49 render threads); eight review rounds** | `fx_selector.h`, `engine_ui_hook.c`, `docs/fx-selector.md`, `test_pioneer_selector.c` (transition matrix, interleaving explorer, TSan stress), `test_flanger_scope.c`, `test_rt_callback.c` (RT contention), `test_fx_selector.sh` | 770 | `1c9c72426` (merge of lane `502-px-sclive4`, head `0dfea21e7`) | selector tests plain, ASan/UBSan, TSan and armhf; RT budget / callback native and armhf; the six PX modes on a JP21 owed |
| **r2: every deck header item (title, time, key, BPM, Auto Loop, Beat Jump, LEAD, Cue, soft takeover arrows, pitch range, pitch %) stays inside its header at every UI Scale (75-110 %), in the 2-deck and 4-deck views (maintainer photo: the pitch % was cut off): the FINE ±8% range width only on Mixstream (NH08 / NH08S / NH10), LEAD elastic from 164 / 135 px down to 88 px, no text made smaller** | `build_packs.py`, `test_ui_mod.py` (`DeckHeaderRowFitTest`); sandbox tools `deck-header-probe.qml`, `doc-shots.sh` `DOC_SHOT_UI_SCALES` / `DOC_SHOT_VIEWS` (not packaged) | 771 | `5bf240524` (merge of lane `deck-header-cutoff`, head `1a934bd9c`) | real-Engine renders at every UI Scale and view (the probe fails on any item outside its header; FAIL on `45920f89a`); the header at 110 % on a deck owed |
| **r2: the DJM-450 Mod (`usb-4ch-mixer` 1.2.0) no longer turns choppy while a USB stick mounts. Two fixes: Mod daemons now start in a scope of their own in `system.slice` (ordinary service weights, best-effort I/O) instead of inheriting stream-sync's background group (`cpu.weight` 10, idle I/O), for every Mod, with a clean environment from an allowlist (no cloud credential from `cloud.env`, no stream-sync Go limits); and the helper runs only its audio loops (ALSA writer, LAN receiver and sender, USB capture) on their own `SCHED_FIFO` 10 threads (below Engine's audio and the IRQ threads; the Go runtime, GC and HTTP stay normal) with locked memory, because the group fix alone still left 3-7 underruns per 20 s under load; those loops allocate nothing and take no lock or channel per period (lock-free hand-offs, waits only in the kernel), and a Mod script falls back to a direct start only when its scope never started (a marker byte, never the script's output), so it is never run twice** | `pkg/mods/scope.go`, `pkg/mods/env.go`, `pkg/mods/mods.go`; `docs/mods/src/usb-4ch-mixer/` (`rt_linux.go`, `rtloops.go`, `drift.go`, `feature.go`, `lan.go`, tests), `docs/mods/packages/usb-4ch-mixer-1.2.0.tar.gz`, `docs/mods/registry.json` | 772, 773, 774 | `64dfe7b4f` (merge of lane `djm450-usb-choppy`, head `216fc75d9`) | build-host harness (real helper into `snd-aloop`, real tap ring, deck cgroup layout): shipped 1-99 ALSA underruns per 20 s, group fix alone 3-7, both fixes 0; real systemd scope check; two SC5000 + DJM-450 with a stick inserted on each deck owed |
| **r2: the official Mod archives rebuild from their committed sources again (`build_official_mods.py --check` had failed since 2026-12-16): Minimal Club Mode's superseded catalogue entry moved into the builder's metadata; seven shared-helper archives rebuilt (`golang.org/x/sys` v0.49.0 -> v0.50.0 in the helper only), the two keyboard archives without their macOS `._numbers.qml`; dual-os-switch and splash-manager kept as built with go1.27.3 (accepted by their sha256, sources still compared); the builder refuses `._`, `.DS_Store` and `__MACOSX`** | `tools/mods/build_official_mods.py`, `docs/mods/test_mods.py`, `docs/mods/packages/*` (nine archives), `docs/mods/registry.json` | 285 | `243ba6ea0`, `ef522021e`, `8aa891117`, `1b6984636` | `--check` passes in full, `test_mods.py` 8 OK; every Mod with a helper starts, answers its health check and stops in a chroot on the SC LIVE 4 (armv7) and SYSTEM ONE (arm64) rootfs |
| **r2: a streamed track mastered loud keeps the shape of its overview waveform (maintainer photo: two streamed NetEase DJ remixes drawn as a flat band): the stream-sync peak sidecar maps each band to its own loudest bin instead of clamping at 127; Track Gain reads a loudness measured in the same overview pass (exact, or none for a helper downmix of more than two channels or the ffmpeg fallback), never the drawn scale; quiet tracks draw as in 5.4.0.4** | `pkg/analyzer/overview_peaks.go`, `pkg/webui/stream_overview.go`, `pkg/webui/track_gain.go`, tests | 779 | `758b88935` (merge of lane `streamed-overview-flat`; the reviewed head `9ced08661` with one test comment reworded, merged as `43506959b`) | five review rounds; the overview on a deck and Track Gain on Load owed |
| **r2: Settings → About keeps the Console Access Code and the console QR code hidden until a tap (maintainer, after the screenshot in #510): the version line still shows the Web Console address; `Access Code  [Tap to show]` and `Scan to open the console  [Tap to show]` are stock button rows; a second tap, another page or tab, the Control Center shut, one minute and the screensaver hide both again** | `build_packs.py` (`Entries/Version.qml`, `ABOUT_CONSOLE_QR`, `SERVICES_MAIN`), `i18n.tsv`, `test_ui_mod.py`; sandbox tools `about-reveal-probe.qml`, `doc-shots.sh` (a custom probe stops Engine once saved; not packaged) | 775 (gap entry 65) | `8f14c3195` (merge of lane `f-qr-privacy`, head `2c600a128`) | real-Engine sandbox, real touch taps: JP07 and JP24 (64-bit, lane A's AZ04 path) 35/35 each (hidden until tapped, the tap not a secret tap, a second tap, another page, the screensaver, the Control Center shut, the one-minute timer); overlap renders JP07 / JC11 / JP24 in 4 languages pass; real deck not checked |
| **r2: #510 the stock screen saver dims the whole screen at every UI Scale (PRIME 4 G2 photo at 90 %: the top bar and a band round the edges stayed bright). It is a Popup in the scaled Overlay sized to the screen, so below 100 % it covered only the middle; it now takes the scaled canvas like the other full-screen views. The faint second top bar in the photo is a reflection in the glass** | `build_packs.py`, `test_ui_mod.py` (`UIScaleScreensaverIssue510Test`, with a ratchet over every stock item bound to the screen size); sandbox tools `screensaver-probe.qml`, `doc-shots.sh` `DOC_SHOT_SCREENSAVER` (not packaged) | 776 (gap entry 66) | `848a9d834` (merge of lane `510-screensaver`, head `59aa6cf91`; fix `834895c21`) | real-Engine renders at 90 % on JP07, JC11, JP21, JC11S and JP24 (FAIL on `d4c212fea`: dim layer 64,40 to 1216,760; PASS after, edge pixels dimmed); the timer-started screen saver on a deck owed |
| **r2: #504 Track Gain's loudness sidecar drops the readings of tracks that left their library: only from two matching reads of every mounted copy of the library, never a reading above Track's AUTOINCREMENT mark and never another library's; compaction amortized (40 of 40 readings rewrote a 50,000-track file before), lookups 53.6 -> 1.6 ms for 40,000 lines** | `pkg/analyzer/loudness_sidecar.go`, `pkg/webui/track_gain_backfill.go`, `pkg/webui/track_gain_queue.go`, tests (`TestTrackGainBackfillWaitsForTheDecksAndCanBeStopped` now waits for its track to be back before the stop, a racy-test fix) | 777 (gap entry 67) | `217205f90` (merge of lane `perf-system`, head `47626ecaf`) | stand-in libraries and copies on the build host; the prune on a deck owed |
| **r2: the deck's device-tree compatible is read once instead of on every call (a sixth of the UI poll handler's CPU in a 3,000-poll profile); a failed read is not kept** | `pkg/webui/update.go`, `device_compatible_test.go` | 778 | `217205f90` (merge of lane `perf-system`, head `47626ecaf`) | `pkg/webui` board tests; the release gates read the board from the sandbox device tree |
| **r2: #508 a folder lists at once again on a deck signed in to no EngineX service: the #451 carrier recovery signs Engine's TIDAL client back in only for a service the DJ is signed in to; before, it signed in for the selected service (Deezer by default) with nobody signed in, and that relogin aborted Engine's folder import (a 630-track folder took 100-105 s in Standard)** | `build_packs.py` (`scCarrierRecover`), `test_ui_mod.py` | 780 (gap entry 68) | `832cc79ad` (merge of lane `508-folder`, head `5fc19f7fa`) | real-Engine sandbox repro on JC11 and JP07 (full Standard pack, `gateway` and `sso` on); a cold boot of a real PRIME 4+ owed |
| **r2: #509 a Beat FX Reverb (Classic) held on at the top of Parameter no longer crackles: the #207 long decay (up to 0.99) built up about 7.5 dB above stock's top (0.90) and clipped the output; while the FX is on and the decay is above 0.90 the hook scales the Classic Reverb's own input send (gated to type 0), so a held Reverb settles at stock's maximum; the decay, the tails and #369 OFF are unchanged, the other reverb types untouched** | `tools/ui-mod/reverb_time.h`, the two armhf `libengine-ui-hook.so` copies (rebuilt from the merged source), `test_reverb_time.c`; sandbox `test_reverb_beatfx_540.c`, `test_reverb_beatfx_sandbox.sh` | 781 | `8bb2e11b7` (merge of lane `509-beatfx`, head `61b9fff55`; fixes `7865cd0f8`, `61b9fff55`) | real JC11 5.4.0 Beat FX Reverb offline in the sandbox; listening on a real all-in-one owed |
| **r3: #502 SC LIVE 4 (and other shared-owner boards) PX effects are audible again: the hook no longer feeds Flanger's beat-phase parameter (set to ~0.9985 at deck load) into PX FX Bands, which had put an ~18 kHz high-pass on the wet path; PX bands now remain full-range unless driven by real FX Bands** | `tools/ui-mod/fx_selector.h`, `engine_ui_hook.c`, `test_px_phase_bands.c`, `test_fx_selector.sh`, both armhf `libengine-ui-hook.so` copies | 782 | `d7968c067` (merge of `lane/502-px-bands`, head `2e99341b9`) | `test_px_phase_bands`, `test_fx_selector.sh` 25/25, RT budget/callback, and JP21/JP20 real-Engine sandboxes; physical SC LIVE 4 verification owed |
| **r3: #512 Windows rekordbox 7.3.0 Pro DJ Link track loading (`NFS error 13`): `prolink` queries `MOUNTPROC_EXPORT` (proc 5), handles UTF-16LE and UTF-8 wire encodings, falls back cleanly across Windows drive-letter export paths (`/J/`, `/J:/`, `J:/`, `J:\`, `J:`, `/j/`, `/`) when mountd refuses `/`, supports `;`-separated multi-drive share folders, and probes portmap `50111` exports in `/api/prolink/diag`** | `pkg/prolink/nfs.go`, `nfs_server.go`, `nfs_exports_test.go`, `pkg/webui/rekordbox_link.go`, `rekordbox_link_test.go`, `prolink_diag.go`, `prolink_diag_test.go`, `index.html` | 783 (gap entry 69) | `c67b4c30f` | `go test -race ./pkg/prolink/...` and `TestRekordbox*` / `TestProlinkDiag*` / `TestConsoleSettings*`; Windows rekordbox 7.3.0 on a real deck owed |
| **r3: #451 / #513 stock streaming rows (Apple Music, SoundCloud Go+, Amazon Music) and real-account TIDAL rows under settled TIDAL scope delegate Stems taps to Engine's stock Stems action on Official when `Config.device.hasStemsProEmbeddedRendering` is true, while EngineX gateway rows keep EngineX's Stems path** | `tools/ui-mod/build_packs.py`, `tools/az01-packer/test_ui_mod.py` (`PrimeGoSwipeStemsTest`), `tools/az01-packer/test_stems_deck_list_qml.py` | 784 (gap entry 70) | `141825fdb` (merge of `lane/451-stems-r2`, head `29872d660`) | `PrimeGoSwipeStemsTest` (280 scope/row/target matrix cases) and QML Stems suites; real-deck check with a real streaming sign-in owed |
| **r3: #500 Mixstream (`NH08` / `NH08S` / `NH10`) exposes all 10 stock Touch FX by clearing the plain board config byte `Config.audio.fx.hasLimitedTouchFx` (`+0x12d`) conditionally on `hasNHFx` and `HF_SWEEP_FX` without touching any inMusic license feature (`ENFX0` / `ENFX1`)** | `tools/ui-mod/engine_ui_hook.c`, `test_mixstream_hook.c`, both armhf `libengine-ui-hook.so` copies | 785 (gap entry 71) | `bd9641dc9` (merge of `lane/500-nh10-touchfx`, head `9c85846f2`) | `test_mixstream_hook` on both 5.4.0 armhf Engines, `test_hook_features`, `test_stems_feature`, RT budget/callback; real Mixstream Pro Go touch/audio check owed |
| **r3: #509 part 1 hide unused Beat FX from the touch popup, player Touch FX list, PX selector, and hardware knobs via a per-board Web Console list (all shown by default, at least one kept, running effect survives hiding)** | `tools/ui-mod/build_packs.py`, `pkg/webui/ui_settings.go`, `index.html`, `tools/az01-packer/test_ui_mod.py` (`BeatFxHideTest`) | 786 (gap entry 72) | `798d94d00` (merge of `lane/509p1-hide-beatfx`, head `427d34e95`) | `BeatFxHideTest`, `pkg/webui` BeatFx race tests, JC11 PX + JP21 panel sandboxes; physical knob/encoder check owed |
| **r3: #504 Track Gain's loudness readings travel with the library on its USB drive or SD card (`Engine Library/.enginex/loudness/<uuid>.jsonl`): a second deck, or this deck after a reset or reflash, takes them instead of measuring again; the deck keeps its own copy (the one every load reads); the drive copy is rewritten whole (temp file and rename) only while the decks rest and the drive is writable, not ejecting and not held by rb-bridge; the newest reading that matches the file wins; existing readings migrate; Web Console switch, on by default** | `pkg/analyzer/loudness_drive.go`, `loudness_sidecar.go` (reading time, this-deck-only mark, `ImportLoudness`), `pkg/webui/track_gain_drive.go`, `track_gain_queue.go`, `track_gain_backfill.go`, `stream_overview.go`, `ui_settings.go`, `server.go`, `index.html`; tests `loudness_drive_test.go`, `track_gain_drive_test.go`, `track_gain_drive_card_test.go` | 787 (gap entry 73) | `6ac677ab5` (merge of `lane/504-loudness-drive`, head `d6a441400`) | real `stream-sync` (armhf and arm64) on exFAT and FAT32 images in a build-host sandbox; two real decks sharing a card and Engine DJ desktop on a real computer owed |
| **r3: #505 import embedded Traktor ID3 (`TRAKTOR4`) hot cues, loops, beatgrid, and key from local drive and SMB/WebDAV NAS MP3s (read-only on MP3s, off by default, Web Console Extras card, locked queued edits for `stm.db` NAS rows)** | `pkg/traktor/`, `pkg/offsetengine/`, `pkg/enginedb/`, `pkg/providers/`, `pkg/webui/traktor_import*.go`, `internal/cli/guardian.go`, `rootfs-overlay/` | 788 (gap entry 74) | `5e1c0eade` (merge of `lane/505-traktor-id3`, head `57fc73389`) | fuzzed parser, real Samba share race tests, pre-start `stm.db` queued edit test, JC11 real-Engine pad check; reporter's real MP3s and NAS check owed |
| **r3: #507 High Quality (`htdemucs_ft`) Stems option for LAN/server workers (Standard default, optional protocol field) and extended Stems re-analyse check wait for large libraries** | `internal/stems/`, `internal/stemsd/`, `internal/stemsproc/`, `cmd/enginex-relay/`, `pkg/webui/`, `tools/stems/`, `tools/ui-mod/build_packs.py` | 789–790 (gap entries 75–76) | `99f731bb1` | `tools/stems` 111 tests, QML Stems suites 104 tests, Go race suites; real MLX/PyTorch `htdemucs_ft` render and large-library deck re-analyse owed |
| **r3: perf wave 2 stops hidden stock busy spinners from animating every frame, rests hidden deck waveforms while fully covered by Browser/Control Center/Settings via `QQuickItem::update` PLT interposition (Web Console switch), and builds Control Center EngineX rows lazily per page on first visit** | `tools/ui-mod/engine_ui_hook.c`, `test_rest_hidden_waveforms.c`, `build_packs.py`, `pkg/webui/ui_settings.go`, `index.html`, both armhf `libengine-ui-hook.so` copies, `tools/az01-packer/test_ui_mod.py` | 791, 792, 793 (gap entries 77–79) | `6bf587d7a`, `00c0d2242` (merge of `lane/perf-wave2`, head `68ca3ed40`) | `test_rest_hidden_waveforms` (armhf + aarch64), `test_az04_hook`, RT budget/callback, `HiddenSpinnersRestTest`, `PerfWave2*` tests, overlap renders; real-deck GPU/panel/tap check owed |
| **r3: #516 a first second-generation install asks for the stock version again after a blank answer (an extra Enter after `yes`) instead of reporting a 5.4.0 deck as older than 5.4.0; an empty answer, text that is not a version and a base below 5.4.0 each get their own error, every one ending with "nothing flashed"** | `cmd/enginex-installer/main.go` (`confirmStockBase`, `readLineEOF`), `main_test.go` | 794 | `0393cfca0` | `TestConfirmStockBaseRepromptsBlankAndSeparatesErrors` on an ARM build host; the reporter's deck not rerun |
| **r4: #513 Stems on official streaming rows, with every Stems target** (maintainer; TIDAL's own plain stream with the deck's TIDAL login and SoundCloud's public tracks, with no other sign-in; else the same recording from TIDAL or another service the DJ is signed in to; encrypted streams are left alone; replaces the r3 line on #451 / #513) | `pkg/webui/stems_official.go`, `pkg/webui/stems_tidal.go`, `pkg/webui/jobs.go`, `pkg/webui/stems_lists.go`, `tools/ui-mod/build_packs.py` | 795 | `v5.4.0.4-r4` | Go race tests with a mock service, node tests of both swipe sides, the tap, the row mark and the load; account check owed |
| **r4: #511 EngineX's own Output EQ** (Low / Mid / High on Main, on the PRIME 4 also Booth; Engine's licensed Output Equalizer stays as it is) | `tools/ui-mod/output_eq.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/sound_settings.go`, `tools/ui-mod/build_packs.py` | 796 | `v5.4.0.4-r4` | DSP, hook and real-time tests on both ABIs; four-language renders; listening check owed |
| **r4: #493 EngineX's own Mic FX on SC LIVE 2 / SC LIVE 4** (Reverb, or Echo on the lead deck's beat; Engine's licensed Mic FX stays as it is) | `tools/ui-mod/mic_fx.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/sound_settings.go`, `tools/ui-mod/build_packs.py` | 797 | `v5.4.0.4-r4` | hook test against the real Engine; echoes measured on Engine's own mic channel on JP20 and JP21; microphone check owed |
| **r4: #475 Pad LED Brightness `+` brightens, `-` dims, and both stop at the ends (PR #525)** | `tools/ui-mod/build_packs.py` | 798 | `v5.4.0.4-r4` | the row pressed in Node; deck look owed |
| **r4: #451 every way a streamed track's Stems can end without a render writes one journal line (PR #526; evidence for the open SYSTEM ONE report, not its fix)** | `tools/ui-mod/build_packs.py` | 799 | `v5.4.0.4-r4` | Node tests of each ending; no title or path in a line |
| **r4: #518 the FX SELECT knob reaches the `(PX)` effects when the controller loads before the screen, and `Space (PX)` is heard as a reverb (PR #528)** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/pioneer_fx.h`, `tools/ui-mod/engine_ui_hook.c`, both armhf `libengine-ui-hook.so` copies | 800-801 | `v5.4.0.4-r4` | Node test of the knob; wash level measured at every Rate; deck check owed |
| **r4: #519 UI Scale `+` enlarges, `-` shrinks, and both stop at the ends (PR #522)** | `tools/ui-mod/build_packs.py` | 802 | `v5.4.0.4-r4` | the row pressed in Node |
| **r4: #520 the Track Info keyboard opens for Genre / Label / Comment, and an edit stays with its song (PR #523)** | `tools/ui-mod/build_packs.py` | 803 | `v5.4.0.4-r4` | Node tests of the dialog and of a song change before and after the reply |
| **r4: #521 comment, genre and label edits made on the deck reach Engine DJ Desktop's Sync Manager (PR #527)** | `pkg/webui/track_metadata.go`, `pkg/enginedb/pending.go` | 804 | `v5.4.0.4-r4` | both write paths on Engine's own schema; Desktop round trip owed |
| **r4: #199 a set tracklist is found after a restart, the Web Console exports EngineX sets, and a recording's sidecars go only beside its own WAV (PR #524)** | `pkg/tracklist/tracklist.go`, `pkg/webui/tracklist.go`, `pkg/webui/index.html` | 707 | `v5.4.0.4-r4` | Go race tests, `tests/test_tracklist*.js` |
| **r4: #513 / #451 a streamed row shows its Stems download, its failure and the reason, also while nothing renders; #520 the edit keyboard's title is translated** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv` | 805-807 | `v5.4.0.4-r4` | Node tests of the row, the drop limit, the notice and the title; deck look owed |
| **r4: #513 a stemmed official row joins the Stems list on screen, plays with its real codec and is matched only within two seconds; TIDAL's file address must be on the internet** | `pkg/webui/stems_official.go`, `pkg/webui/stems_tidal.go`, `pkg/webui/stems_lists.go` | 808-809 | `v5.4.0.4-r4` | Go race tests with a mock service; check with a real TIDAL account owed |
| **r4: #507 the check before Analyze Again / Delete Stems looks only at the tapped track** (it read every Stems library on every drive, 95 to 105 s with two large drives) | `pkg/webui/stems_manager.go`, `internal/stems/catalog.go` | 810 | `v5.4.0.4-r4` | Go race tests: same answers as the full scan; time on real drives owed |
| **r4: #451 Stems of streamed tracks are rendered again, on every model** (since `v5.4.0.3-r5` the read-only guard of #477 also refused the deck's own library, whose root `/` is mounted read-only on every deck, so Engine dropped the downloaded track without a word) | `tools/ui-mod/engine_ui_hook.c`, both armhf `libengine-ui-hook.so` copies | 814 | `v5.4.0.4-r4` | hook tests on both ABIs fail on the old hook; real deck owed |
| **r4: a power cut or a full disk at start no longer leaves empty UI packs, an empty SSH host key or a cut-off `Engine.conf`** (own boot audit) | `tools/az01-packer/az01_packer.py`, `tools/az01-packer/build-data-bundle.py` | 811-813 | `v5.4.0.4-r4` | ext4 power-cut run and packer tests |
| **r4: #485 renaming a hot cue on the deck keeps the pad's colour; #74 a taken path no longer blocks every other queued edit, backups are never partial, and relocation gives a file only to its own song** | `pkg/webui/hotcues.go`, `pkg/enginedb/pending.go`, `pkg/enginedb/relocate.go`, `pkg/enginedb/beatgrid_repair.go` | 815-817, 820 | `v5.4.0.4-r4` | Go race tests that fail on the old code |
| **r4: #521 a deck's comment, genre, label or hot cue edit reaches only the file the deck names, and a library without the newer columns takes it** | `pkg/webui/deck_track.go`, `pkg/webui/track_metadata.go`, `pkg/enginedb/pending.go` | 818-819 | `v5.4.0.4-r4` | Go race tests that fail on the old code; volume names of real internal drives still to be seen |
| **r4: server files (WebDAV, Subsonic, Plex) of any size load over a slow link; a saved WAV, AIFF or AAC is found again after a restart** (own streaming audit) | `pkg/providers/media_do.go`, `pkg/providers/selfhosted.go`, `pkg/webui/jobs.go` | 821, 824 | `v5.4.0.4-r4` | Go race tests with slow and silent servers |
| **r4: a cut-off Apple Music helper stream is a failed load, a failed library import is tried again, and a linked deck that stops sending is given up after 30 s** (own streaming audit) | `pkg/webui/tidal_gateway.go`, `pkg/webui/jobs.go`, `pkg/webui/peer_servers.go` | 822-823, 828 | `v5.4.0.4-r4` | Go race tests; two linked decks owed |
| **r4: the internal stream cache fits the disk, gives room back every minute, clears unfinished files and never drops an Offline Library track** | `internal/cli/streamsync.go`, `pkg/deemixclient/fetch.go` | 825-827 | `v5.4.0.4-r4` | Go tests of the limit, the timer, open files and shared names; a full `/data` on a deck owed |
| **r4: the Web Console fills every card when one request fails, says in its own language when the deck is out of reach, translates the common server answers, and fits a phone** (own walk-through) | `pkg/webui/index.html`, `pkg/webui/server.go` | 829-832 | `v5.4.0.4-r4` | node tests of the page's own code; walked in Chromium in four languages and three sizes |
| **r4: #361 / PR #357 Maestro DMX Studio 2.6.0, a community Mod by syntrociety for the MaestroDMX light controller** (a deck without the Mod does nothing for it; DMX Studio is 1.2.1 and every helper archive is built with one pinned Go) | `docs/mods/src/dmx-studio/`, `docs/mods/src/helper/`, `docs/mods/packages/`, `docs/mods/registry.json`, `pkg/webui/lighting_tag.go`, `pkg/webui/shadow.go`, `tools/ui-mod/build_packs.py`, `tools/mods/` | 833-844 | `v5.4.0.4-r4` | Go race and node tests, reproducible archives on two hosts, real-Engine renders on JP13 and JC11; a real MaestroDMX owed |
| **r4: #360 Engine no longer crashes some time after the other linked unit's network dropped** (stock starts Engine Link's clock stream before its first read; the hook starts it last, on every model, behind `link-tcp`) | `tools/ui-mod/engine_ui_hook.c`, both armhf `libengine-ui-hook.so` copies, `tools/ui-mod/test_link_clock_start.c`, `tools/shadow-twin/`, both release gates | 845 | `v5.4.0.4-r4` | crash reproduced and gone with two real 5.4.0 Engines; real pair owed |
| **r4: #199 / #360 linked players find each other while EngineX listens for an X1800 / X1850** (since `v5.4.0.3-r5` the set tracklist's mixer listener could keep Engine's discovery port for itself on SC5000 / SC6000 players) | `pkg/stagelinq/stagelinq.go` | 846 | `v5.4.0.4-r4` | Go race test in both start orders; two real Engines link again; real pair owed |
| **r4: every test the regression checklist names exists again, and tests that passed or skipped without checking anything now check** (own test audit; about 70 old rows had no visible guard) | `docs/REGRESSION-CHECKLIST.md`, `tools/az01-packer/test_checklist_citations.py`, `pkg/bridge/checklist_regression_test.go`, `tools/az01-packer/legacy_names.py` | 847-848 | `v5.4.0.4-r4` | the citation test fails when a named test is renamed; the first-insert cue test fails with that write disabled |
| **r4: #511 sound review of the own Output EQ: the limiter holds an output as long as its EQ runs, Booth is PRIME 4 only, a runaway block cannot silence Main; the EQ is offered on PRIME 4 G2 and SYSTEM ONE too** | `tools/ui-mod/output_eq.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/ui_settings.go`, `tools/ui-mod/build_packs.py`, both armhf `libengine-ui-hook.so` copies | 849-850, 852 | `v5.4.0.4-r4` | hook tests on both ABIs, nine checks red on the old code; the EQ measured on channels 1-2 of the real 64-bit Engine; listening check owed |
| **r4: #493 sound review of the own Mic FX: no click when Amount changes, no tail cut off and replayed, no old echo after Mic 2 was on AUX** | `tools/ui-mod/mic_fx.h`, `tools/ui-mod/engine_ui_hook.c`, both armhf `libengine-ui-hook.so` copies | 851 | `v5.4.0.4-r4` | hook and real-time tests on both ABIs; microphone check owed |
| **r4: settings rows are tap buttons again** (maintainer: Language and the other options no longer on - / +), a stepper is left only where the buttons do not fit; `+` means more on every ordered row, Track Gain and Layer A/B Output included | `tools/ui-mod/build_packs.py` | 853-854 | `v5.4.0.4-r4` | Node tests; real-Engine walk of every settings page on JP07 and JC11 in four languages, also 800x1280 at 110 % |
| **r4: Engine starts with its screen again on a deck with the community Mod Settings Polish** (broken since `v5.4.0.3-r5`) | `tools/ui-mod/build_packs.py` | 855 | `v5.4.0.4-r4` | real-Engine walk with the Mod's files in the pack |
| **r4: #475 a touch skips the opening film; #507 Web Console selects save again, and the Stems computer says how to add the High model** | `tools/ui-mod/splash_anim.py`, `pkg/webui/ui_settings.go`, `tools/stems/worker.py`, `tools/stems/run-home-worker.sh` | 856-858 | `v5.4.0.4-r4` | fail-before tests; film skip on a real deck owed |
| **r4: #499 four screen warnings that only EngineX caused are gone** (SoundSwitch button icon, two colours Engine does not have, the breadcrumb on source and language changes), and the deck follows Web Console settings faster while the Control Center is open again | `tools/ui-mod/build_packs.py`, `tools/ui-mod/settings_copy.qml`, `tools/az01-packer/ui-monkey.sh` | 859-863 | `v5.4.0.4-r4` | fail-before tests; stock and EngineX tours compared in the real Engine on JC11 and JP07; more boards owed |
| **r4: #451, both release gates run Engine on a read-only root, as every deck does, and look for an imported track's row in the deck's own library** (the first-generation gate had a writable root, so the refusal passed every gate from r5 to r3; the check fails on the published 5.4.0.4 images and passes with the fix) | `tools/az01-packer/deck-root.sh`, `tools/az01-packer/gate-own-import.sh`, `tools/az01-packer/release-gate.sh`, `tools/az01-packer/release-gate-gen2.sh` | 864 | `v5.4.0.4-r4` | `test_deck_root.py`, mutants of every new check in `test_gen2_gate_guards.py`; both gates run on published images and with the fixed hook |
| **r4: #199 Auto Tracklist on Record starts and stops with Engine's own recorder, and Live Stream titles follow the tracks on all-in-ones** (the ported feature had no trigger, and its level check never counted a deck as heard; times are places in the WAV, the list goes beside the WAV Engine wrote, a Live Stream keeps its own set) | `tools/ui-mod/build_packs.py`, `pkg/webui/engine_recording.go`, `pkg/webui/tracklist.go`, `pkg/webui/broadcast.go`, `pkg/tracklist/tracklist.go` | 865 | `v5.4.0.4-r4` | Node test of the generated QML and Go race tests, all red on the base; real PRIME 4 Engine sandbox, tones in the WAV against the CUE; deck check owed |
| **r4: a healthy library or snapshot is not reported as unreadable on a busy deck** (the helper that reads a library header had 50 ms after its end to hand over what it read; now 2 s, a cancel is still immediate) | `pkg/dbhealer/reserve.go` | 866 | `v5.4.0.4-r4` | `TestIsolatedReadWaitsForTheCommandsOutput` fails on the old code; seen twice on a loaded build host, never on a deck |
| **r4: one command runs every test suite over several hosts and compares failures with a base commit; the tests that need no firmware run on every push** (three merges had broken tests nobody ran) | `tools/dev/suites.py`, `tools/dev/c-tests.txt`, `.github/workflows/tests.yml` | 867 | `v5.4.0.4-r4` | `tools/dev/test_suites.py`; four parts run on an x86 host, never yet on GitHub |
| **r4: #513 a TIDAL track gets its Stems from every list, whatever service is open, and no row is fetched by its number alone** (a playlist, History, the Prepare list and a search keep one address for TIDAL's own tracks and for every EngineX row; the gateway now tells them apart by title, artist and length) | `pkg/webui/stems_tidal.go` (`rowOfTidalSlot`), `pkg/webui/stems_official.go`, `tools/ui-mod/build_packs.py` (`scOfficialRow`, `scStemAnyRow`) | 868-869 | `v5.4.0.4-r4` | Go and QML tests fail on the base; real 5.4.0 Engine with a stand-in for TIDAL's service (`tools/az01-packer/tidal-stems-sandbox.sh`); a real TIDAL account is owed |
| **r4: #513 an encrypted TIDAL track says so, a row's Stems message no longer covers its rating, and a streamed track loaded again on its deck comes with its Stems** | `pkg/webui/stems_official.go`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv` | 870-872 | `v5.4.0.4-r4` | `tools/az01-packer/test_ui_mod_issue513.py`; seen in the real Engine |
| **r4: #513 a TIDAL login from the Engine DJ profile stays usable** (the gateway replaced Engine's newer login by its older stored one: "Not logged in" the next day, 503 until a restart, or the previous account; on a second-generation start the gateway sent its own used-up login instead of the one Engine had just renewed, which cost one refusal; a Stems tap no longer removes the login and says when TIDAL needs a sign-in; the journal gives the reason) | `pkg/webui/tidal_engine_login.go`, `pkg/webui/tidal_auth.go`, `pkg/webui/tidal_gateway.go`, `pkg/webui/stems_tidal.go` | 873-876 | `v5.4.0.4-r4` | 7 of 8 new Go tests fail on the old code, all S10, #224 and #371 tests unchanged; a real profile login is owed |
| **r4: #514 a theme that hangs or crashes Engine costs the Mods, not EngineX** (three crashes, or a main view that never came up, sent the deck straight to the stock Engine; the guard now switches the Mods off first and starts EngineX once more, and a start that fails again still ends in stock) | `rootfs-overlay/etc/enginex/engine-ui-guard`, `pkg/webui/index.html` | 877 | `v5.4.0.4-r4` | `tests/test_boot_safety.sh` (six new cases); real 64-bit Engine with a theme that loops for ever |
| **r4: #514, #499 the console leaves a running theme's files alone while Engine starts, and an unfinished copy from a power cut is removed** (every start deleted and rebuilt the theme's folder at the moment Engine reads it) | `pkg/mods/mods.go`, `pkg/mods/exchange_linux.go` | 878-879 | `v5.4.0.4-r4` | `pkg/mods` tests fail on the base; the race was watched in the 64-bit sandbox |
| **r4: #506, #333 a DVS deck runs with its record** (the record moved the deck through a 16 ms screen timer, a status file and jog ticks, and Engine stops a platter after 29.5 ms without one: wobble and lag; the hook now follows the carrier sample by sample in the capture tap and writes the speed into Engine's own scratch buffer, on all three 5.4.0 Engines) | `tools/ui-mod/dvs_motion.h`, `tools/ui-mod/dvs_rt.h`, `tools/ui-mod/engine_ui_hook.c` (`hook_scratch_fill`), `tools/ui-mod/build_packs.py`, `tools/dvs/dvsd.c`; hook and daemon ship together | 880 | `v5.4.0.4-r4` | real Engine with a synthesized record: 2 ms behind in scratches, speed within 0.02 %; a turntable is owed |
| **r4: #506, #333 PRIME 4 / PRIME 4+ decks read their own input** (CH4 arrives on capture channels 5/6 and drove Deck 3; channels 1/2 are the unit's own mix and are no longer read or muted; a deck that hears no record looks for the input that carries one) (PR #529) | `tools/ui-mod/dvs_rt.h`, `tools/ui-mod/engine_ui_hook.c` | 881 | `v5.4.0.4-r4` | the reporter's logs; two decks at once in the real PRIME 4 Engine; a PRIME 4 owner confirms Deck 4 on CH4 with r4 (2026-12-23); CH3: row 1017 |
| **r4: #333, #506 Traktor MK2 locks within seconds, and a busy unit does not throw a DVS deck to another place in the song** (the 43 MB table took longer than the hook waited and was built again and again; lost audio blocks looked like a needle drop) | `tools/dvs/dvsd.c`, `tools/dvs/dvs_decoder.c`, `tools/dvs/build.sh` | 882-883 | `v5.4.0.4-r4` | `tools/dvs/test_dvsd.c`; real Engine |
| **r4: #513 a track of a playlist, History, Prepare or a search plays its own song whatever service is open** (Engine loads it by a number alone: with TIDAL open a Deezer row played TIDAL's song of that number, with the right title on the deck; with another service open a TIDAL track said "Track not found"; a drive written on another player plays no stranger's song; a refused TIDAL load signs nothing out) | `pkg/webui/tidal_slot.go`, `pkg/webui/tidal_gateway.go`, `pkg/webui/stems_lists.go`, `tools/ui-mod/build_packs.py` | 884, 894-895 | `v5.4.0.4-r4` | Go matrix fails on the old code; real 5.4.0 Engine on JP07 compares the file it plays; a real TIDAL account is owed |
| **r4: Analyze Playlist is off by default** (maintainer, 2026-12-22: wrong results and lag; one Off / On row in Settings > Library, no key = Off; Off means no button, no request, no timer; the folder browser's button is gone in both positions; what an older version left waiting is not resumed) | `tools/ui-mod/build_packs.py`, `pkg/webui/ui_settings.go`, `pkg/webui/library_analysis_queue.go` | 885 | `v5.4.0.4-r4` | QML and settings tests fail on the base |
| **r4: #290, #445, #462 Analyze Playlist gives Engine's own result** (the button ran EngineX's analyzer and marked the tracks as analyzed, so a wrong grid stayed for good; the tracks are now named to Engine's own analysis queue, one at a time, only while decks and browser are quiet; our analyzer writes no grid into a library any more, except BeatGridX from the Web Console) | `tools/ui-mod/library_analyze.h`, `pkg/webui/library_engine_analysis.go`, `pkg/webui/library_analysis.go`, `pkg/webui/jobs.go` | 886-887 | `v5.4.0.4-r4` | the queued track and a deck load of the same file agree in the real 5.4.0 Engine; deck check owed |
| **r4: #290, #445 tracks our analyzer had spoiled go back to Engine at the next insert** (recognized by three marks only that writer leaves; rekordbox tracks, locked grids and tracks with own cues or loops are not touched) | `pkg/dbhealer/own_analysis.go`, `pkg/dbhealer/performance.go` | 888 | `v5.4.0.4-r4` | `pkg/dbhealer` tests |
| **r4: #316, #222 an effect switched on one deck no longer blips the effects of the others** (BH-O55-6: any FX event ran the short ramp on every running effect and reset every AutoGate; the event's own channel is now found and only its effects are marked; one that cannot be named still ramps everything, so the old click cannot come back) | `tools/ui-mod/engine_ui_hook.c` (`dsp_fx_touched`), `tools/ui-mod/dsp_smooth.h` | 889 | `v5.4.0.4-r4` | `test_fx_ramp_owner.c` fails 25 checks on the base; by ear on a deck owed |
| **r4: #434 a track loaded from rekordbox over the network keeps its waveform when a request is dropped** (a lost request was cached as the track's analysis, and a failed first read was never repeated) | `pkg/webui/rekordbox_analysis.go`, `pkg/webui/rekordbox_source.go`, `pkg/webui/rekordbox_dbserver_fallback.go` | 890 | `v5.4.0.4-r4` | six tests with a stand-in rekordbox fail on the base; a live rekordbox is owed |
| **r4: Engine Connect shows four channel buttons when the mixer reports none** (SC6000 with an X1800) | `tools/ui-mod/build_packs.py` | 891 | `v5.4.0.4-r4` | QML test; the real pair is owed |
| **r4: #311 files uploaded to a PRIME 4 G2's or SYSTEM ONE's internal storage show up as the source Wi-Fi Drop** (these decks list no source for `/data`) | `rootfs-overlay/etc/enginex/engine-ui-guard`, `pkg/webui/shadow.go`, `pkg/webui/index.html`, `tools/ui-mod/build_packs.py` | 892 | `v5.4.0.4-r4` | stock 64-bit Engine lists the source and the track; a real G2 is owed |
| **r4: moved tracks are found again on a slow stick too** (the 500 ms for the path check also counted the work before the first row, so on a slow stick with a large rekordbox library it never got anywhere; found by the independent review) | `pkg/dbhealer/paths.go` | 893 | `v5.4.0.4-r4` | new test fails on the old code; the whole package passes with race detection |
| **r4: #290, #445 with Engine selected no file EngineX brings to the player gets a grid from us** (downloads, Offline Library saves, Wi-Fi Drop, cloud and NAS files carried our analyzer's guess for good; they are filed like any new file now and Engine analyzes them at the first load; a neutral 120 BPM grid is no longer written either) | `pkg/webui/jobs.go`, `pkg/analyzer/library.go`, `pkg/analyzer/stream_analyze.go`, `pkg/analyzer/cloud_import.go` | 896 | `v5.4.0.4-r4` | WAV, MP3 and FLAC: the import, a given-back track and a plain copy agree in the real 5.4.0 Engine; Stems render |
| **r4: #290, #445 old downloads with our grid go back to Engine at the next insert too, also when they were loaded since** (Engine replaces the overview at a load, so the overview is no mark; a given-back track gets its key again) | `pkg/dbhealer/own_analysis.go` | 897 | `v5.4.0.4-r4` | on a library the real Engine had loaded: 3 of 3 given back, the other 6 untouched |
| **r4: a linked player's track is on the other unit without waits of our own** (maintainer, 2026-12-22: "shadow tracks sync slowly"; a new track, and the end of its analysis, are told at once, the audio travels beside the analysis, a broken copy goes on where it stopped, a load is taken when Engine has it and not after a fixed 1.2 s) | `pkg/webui/shadow.go`, `pkg/webui/shadow_analysis.go`, `tools/ui-mod/build_packs.py` | 898 | `v5.4.0.4-r4` | two-player bench, real 5.4.0 Engines: a repeated load follows after 0.7 s (was 1.8), a first load after 2.7 s (was 3.3; 1.3 s on a quieter host); two SC5000 owed |
| **r4: #433 the scrolling waveform of a linked deck no longer takes minutes** (the unit with the file read it with our own decoder at a quarter of one core and showed nothing before the end; now Engine's own decoder, faster while no deck plays, piece by piece; M4A had none at all) | `pkg/analyzer/shadow_waveform.go`, `pkg/webui/shadow_source.go`, `pkg/webui/shadow_display.go` | 899 | `v5.4.0.4-r4` | 5 minutes of MP3 on one ARM core 9.1 s -> 0.95 s; PRIME 4 owed |
| **r4: RGB waveforms: the receiving player no longer decodes every shadow track again** (maintainer: waveform recalculation; the source's own overview file is put where Engine keeps it) | `tools/ui-mod/shadow_analysis.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/shadow_analysis.go` | 900 | `v5.4.0.4-r4` | bench: no pass on the receiver, the same picture on both units |
| **r4: while the source analyses a track the other unit shows its waveform as far as it is, and a new grid does not blank the lane** | `pkg/webui/shadow_source.go`, `pkg/webui/shadow_display.go`, `tools/ui-mod/build_packs.py` | 901 | `v5.4.0.4-r4` | Go and QML tests; two SC5000 owed |
| **r4: a track on the unit's own stick that the other unit loaded is analysed by one Engine only** (both worked on it side by side) | `pkg/webui/shadow.go` | 902 | `v5.4.0.4-r4` | bench: the receiver has the result 0.4-0.8 s after the source |
| **r4: a paused shadow deck that Engine moved goes back to its source** (a grid edit left the copy 4.7 s away once: Engine ignores a repeated seek to the same value) | `tools/ui-mod/build_packs.py` | 903 | `v5.4.0.4-r4` | QML test and an experiment on the real Engine |
| **r4: #49, #240, #346 a shadow lane follows the other player's deck by that deck's own line, sent from Engine to Engine** (the position went through both screens' timers and a background process: 20 to 140 ms late, up to 2 s on a busy unit, and wrong throughout a loop roll, reverse or Censor; new port UDP 50196 between linked players, stream-sync's feed stays as the fallback) | `tools/ui-mod/shadow_line.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/shadow_position_feed.go`, `tools/ui-mod/build_packs.py` | 904 | `v5.4.0.4-r4` | two real 5.4.0 Engines, `check_follow.py`: every action within one frame, a scratch 4-7 ms from the hand (was 105-167); two SC5000 owed |
| **r4: #49 a linked player's lanes survive a short network dropout** (its decks were dropped after 2 s and every copy loaded again; now 6 s, and a lost player is looked for twice a second) | `pkg/webui/shadow.go` | 905 | `v5.4.0.4-r4` | network cut for 3, 30 and 180 s between two real Engines; two SC5000 owed |
| **r4: #514 switching a theme on, off or updating it no longer hangs Engine at the next start** (Engine 5.4.0 runs for ever in Qt's loader when interface files changed over a warm QML cache, and after 180 s the deck was on the stock Engine; the guard keeps an id of what the cache was made with and clears it when pack, language or Mod files differ) | `rootfs-overlay/etc/enginex/engine-ui-guard` | 906 | `v5.4.0.4-r4` | PRIME 4 G2 sandbox, real Engine: 22 of 22 starts hung on the released build, 0 of 45 theme changes with the fix; a 32-bit Engine and a real deck owed |
| **r4: #514 the deck says once per start when EngineX came up without the Mods** (the DJ only saw a plain interface) | `pkg/webui/mods.go`, `pkg/mods/mods.go`, `tools/ui-mod/build_packs.py` | 907 | `v5.4.0.4-r4` | notice seen in English and Chinese on JP24 (sandbox) |
| **r4: a track rekordbox analysed is never analysed again** (maintainer: small and large waveform calculated again for some playlist tracks; one unreadable analysis file dropped the other two, files moved by a new export, an audio header not understood, a half-filled row, a write-protected drive or an answer later than 1.5 s left the row empty, and Engine started over without a word; now every readable file is used, and `OfflineAnalyzer` asks for rekordbox's analysis before it starts) | `pkg/bridge/ondemand.go`, `pkg/webui/rekordbox_file.go`, `tools/ui-mod/rekordbox_file.h`, `tools/ui-mod/engine_ui_hook.c` | 908 | `v5.4.0.4-r4` | SC5000 sandbox, real 5.4.0 Engine: 6 of 8 broken tracks and every track of a write-protected drive analysed again before, 0 after; real deck owed |
| **r4: a rekordbox row filled between Engine's read and the analyzer's question is not analysed again** (a slow stick right after the insert) | `pkg/webui/rekordbox_file.go` | 909 | `v5.4.0.4-r4` | sandbox, a stick that answers after 2 s: 2 of 3 before, 0 of 3 after |
| **r4: data loss: hot cues of a track that loaded before rekordbox's data was in its row are no longer deleted from rekordbox's own files, and come back at the next insert** (every release until r3: Engine stored the track without its cues, and write-back took them for deleted) | `pkg/bridge/cues_owed.go`, `pkg/bridge/writeback.go`, `pkg/bridge/apply.go`, `pkg/enginedb/import_row.go` | 910 | `v5.4.0.4-r4` | write-back test: 2 cues in rekordbox's files before, 0 after without the fix, 2 with it; real deck owed |
| **r4: #49 a linked player never shows the last track's hot cues on the track that loads** (Engine names the new track when a load begins, but its cues are the last track's until the load ends; our report to the other unit sent them as the new track's, up to 2 s) | `tools/ui-mod/build_packs.py` | 911 | `v5.4.0.4-r4` | two real 5.4.0 Engines, all 9 cases of the Link check twice; real pair owed |
| **r4: #499 no more `scAckKey` warning at every start** (a late answer reached a deck object that had been rebuilt) | `tools/ui-mod/build_packs.py` | 912 | `v5.4.0.4-r4` | start log: 5 lines before, 0 after |
| **r4: the large waveform of a rekordbox track is rekordbox's own and whole at once** (Engine keeps none and read the whole audio again at every load; the hook fills Engine's own waveform job from `PWV7` / `PWV5`; no detail waveform on the stick, another length or no answer in 1.5 s: as before) | `pkg/bridge/ondemand_wave.go`, `pkg/webui/rekordbox_wave.go`, `tools/ui-mod/rekordbox_wave.h`, `tools/ui-mod/engine_ui_hook.c` | 913 | `v5.4.0.4-r4` | real 5.4.0 Engine: a 7-minute track 0.15-0.25 s, was 1.2-3.0 s; kicks within 5 ms of the audio; look on a real stick owed |
| **r4: PRIME 4 G2 and SYSTEM ONE fill a rekordbox track's row at its load, as the 32-bit models do** (they only had the import in the background; a track loaded before that had no grid, overview or cues) | `tools/ui-mod/engine_ui_hook.c`, `internal/cli/rbbridge_import.go` | 914 | `v5.4.0.4-r4` | PRIME 4 G2 software: 3,000 tracks, first load after the insert ready in 0.4-0.7 s with its hot cues |
| **r4: test bench: rekordbox tracks are loaded in the real Engine, and one that is analysed again fails the check** (`integrate.sh` runs it when the bridge, the routes or the hook change) | `tools/shadow-twin/check_rb_no_reanalysis.py`, `tools/shadow-twin/rb_stick.py`, `tools/dev/integrate.sh` | 915 | test only | the code before the fixes fails 24 of 30 loads; SC5000 and SC LIVE 4 pass 30 of 30 |
| **r4: one rekordbox track whose cues are owed no longer stops the cue write-back of the whole stick** (second independent review; never released) | `pkg/bridge/writeback.go`, `pkg/bridge/apply.go`, `pkg/bridge/mount.go`, `pkg/rbstate/rbstate.go` | 916 | `v5.4.0.4-r4` | test with two tracks |
| **r4: data loss: write-back deletes a cue or loop of rekordbox's only when a deck is known to have had it** (every release until r3: a row Engine had stored without rekordbox's cues became the baseline, and the DJ's next cue edit deleted rekordbox's own from the stick; second independent review) | `pkg/bridge/writeback.go`, `pkg/bridge/cues_owed.go`, `pkg/enginedb/stock_oa.go`, `pkg/webui/rekordbox_file.go` | 917 | `v5.4.0.4-r4` | tests on generated sticks; a real stick owed |
| **r4: a rekordbox row is never filled from files that lack some of its cues** (never released) | `pkg/bridge/ondemand.go`, `pkg/webui/rekordbox_ondemand.go`, `pkg/webui/rekordbox_file.go` | 918 | `v5.4.0.4-r4` | Go tests |
| **r4: data loss: loops beyond Engine's eight slots stay in rekordbox's files** (every release until r3 deleted the ninth and later at the first cue edit) | `pkg/bridge/writeback.go` | 919 | `v5.4.0.4-r4` | test with ten loops |
| **r4: shadow audio that the space backstop removed is brought again** (never released) | `pkg/webui/shadow.go` | 920 | `v5.4.0.4-r4` | Go test |
| **r4: #513 two players never give one number to two songs** (every gateway counted from 1, or from the highest TIDAL number in its library, so a Deezer row deck A had put on a stick played deck B's own song; new numbers start at 1,900,000,000, each player at a random place of its own; old numbers keep their songs) | `pkg/webui/gateway_ids.go`, `pkg/webui/tidal_gateway.go` | 921 | `v5.4.0.4-r4` | Go tests; real 5.4.0 Engine plays and keeps 1,900,000,077; two decks owed |
| **r4: #513 a row added on another player plays its own song, found by its name on a service signed in here, or the deck says where it is from** | `pkg/webui/tidal_slot.go`, `pkg/webui/stems_tidal.go`, `pkg/webui/tidal_gateway.go` | 922 | `v5.4.0.4-r4` | sandbox, real Engine (`TIDAL_CASES=player`); two decks owed |
| **r4: #513, #336 a refused load never makes Engine play a random song or overwrite the playlist row** (every release until r3 while a TIDAL login was renewed: Engine takes a 403, 502 or 503 with a body on the track info for a track) | `pkg/webui/tidal_slot.go` | 923 | `v5.4.0.4-r4` | seen and fixed in the real Engine; rows overwritten before cannot be recovered |
| **r4: #335 a library that is missing for a moment repeats no number** | `pkg/webui/gateway_ids.go` | 924 | `v5.4.0.4-r4` | Go test, 6 of 6 failing on the old code |
| **r4: #513 a new TIDAL login survives the refusal of the old one** (Engine's old and new profile token crossed, and the DJ was signed out of TIDAL with a good login) | `pkg/webui/tidal_auth.go`, `pkg/webui/tidal_engine_login.go` | 925 | `v5.4.0.4-r4` | under load 120 of 480 runs failed before, 0 of 480 after; a real account owed |
| **r4: a rekordbox stick on PRIME 4 G2 and SYSTEM ONE has everything it has on the other models** (small waveforms in the lists, Stems rows in the rekordbox folders, BPM and key in Pro DJ Link rows, cues, loops and memory cues with the first load; `rb-bridge` read on demand on 32-bit decks only) | `tools/ui-mod/engine_ui_hook.c`, `internal/cli/rbbridge_import.go`, `pkg/rbstate/rbstate.go`, `tools/ui-mod/stems_folder_row.h` | 926 | `v5.4.0.4-r4` | a rekordbox 7 library in the real 64-bit Engine: both models identical to an SC5000 in every list, search, folder and deck; a real deck owed |
| **r4: a function wrap in the 64-bit Engine is refused when its first instructions cannot move** (they were copied unseen) | `tools/ui-mod/engine_ui_hook.c` | 927 | `v5.4.0.4-r4` | hook test on the real 64-bit Engine |
| **r4: the second-generation gate asks for each rekordbox part of the hook by name** | `tools/az01-packer/release-gate-gen2.sh` | 928 | test only | the edit count alone cannot tell |
| **r4: test bench: what a DJ sees of a rekordbox stick, the same steps on every model** | `tools/shadow-twin/check_rb_browse.py` | 929 | test only | fails on 5.4.0.4 on PRIME 4 G2 |
| **r4: Pro DJ Link rows show BPM and key on SC LIVE 2 and 4, PRIME 4+, PRIME GO+, Mixstream Pro+ and Go too** (the hook knew the first-generation Engine's row decoder only) | `tools/ui-mod/engine_ui_hook.c` | 930 | `v5.4.0.4-r4` | SC LIVE 4 software: rows blank before, `11B` / `174` after; a real CDJ owed |
| **r4: #205 Copy settings also takes saved views and MIDI mappings** (one box each in the summary, off by default, shown only when the source has some; network and USB stick; Undo covers both) | `pkg/webui/settings_copy_extras.go`, `tools/ui-mod/settings_copy.qml`, `tools/ui-mod/build_packs.py` | 931 | `v5.4.0.4-r4` | two real 5.4.0 Engines: copy, restart, Undo, over the network and through a stick; two decks owed |
| **r4: #205 copied settings are not put back by the receiver's selected view** (that view is applied at every start and restored the old waveform style, UI Scale and more) | `pkg/webui/settings_copy_extras.go`, `pkg/webui/settings_copy_usb.go` | 932 | `v5.4.0.4-r4` | two real Engines: the receiver stayed on its old waveform style before |
| **r4: a tapped preview is heard on the first try, also from a slow or busy stick** (public forum; Engine opens a preview on its screen thread and reads an MP3 there to the last byte, and a second tap made meanwhile stopped it before its first sound; stream-sync reads the file first now) | `tools/ui-mod/build_packs.py`, `pkg/webui/preview_read.go` | 933 | `v5.4.0.4-r4` | real SC5000 software at 3 MB/s, tap to sound at the sound card: 8 of 27 checks failed before, all pass now; SC LIVE 4, PRIME 4 and PRIME 4 G2 pass |
| **r4: a write-protected rekordbox drive on FAT32 or exFAT has its tracks, hot cues, loops and waveforms** (an SD card with its lock on, a stick with a switch, or read-only by the setting, HFS+ included; it gets the library on `/data` that a read-only HFS+ drive has, nothing is written to the drive; such a library is copied in seconds instead of failing after 20) | `tools/edisksd-hook/edisksd_hook.c`, `libedisksd-hook.so` (to be rebuilt) | 934 | `v5.4.0.4-r4` | real FAT32 and exFAT on read-only devices, image hash unchanged; real SC5000 and PRIME 4 G2 software: never unlocked, unlocked once, by the setting; a real locked card is owed |
| **r4: data loss: a cue edit on the deck leaves every other cue of the track in rekordbox's files as it is** (every release until r3 wrote the whole list again from what we understand: hot cues above H and unknown entries went away, and rekordbox's own seek positions in the OneLibrary became 0) | `pkg/rekordbox/anlz_write.go`, `pkg/rekordbox/sqlite_write.go`, `pkg/rekordbox/analysis.go` | 935 | `v5.4.0.4-r4` | Go tests, byte for byte |
| **r4: the DJ's own cues on a track that loaded without rekordbox's are written back beside them, additions only** | `pkg/bridge/writeback.go` | 936 | `v5.4.0.4-r4` | Go tests |
| **r4: an insert that only owes a track its cues does not read the exports again** (never released) | `pkg/bridge/cues_owed.go`, `pkg/bridge/mount.go` | 937 | `v5.4.0.4-r4` | 6,000 tracks; by the deck's cost model 4 s before, 1.3 s now |
| **r4: a rekordbox track loaded over Engine Link has rekordbox's small and large waveform on the player without the stick** (maintainer: waveforms calculated again; that player read the file a second time over the network and calculated both; it asks the player with the stick now) | `pkg/webui/rekordbox_link_file.go`, `tools/ui-mod/rekordbox_file.h`, `tools/ui-mod/engine_ui_hook.c` | 938 | `v5.4.0.4-r4` | two real SC5000 software players: 6-minute track whole after 0.1 s, 8.1 s before |
| **r4: the shadow deck of a rekordbox track shows rekordbox's large waveform** (its copy was read and calculated at every load) | `pkg/webui/shadow_wave.go`, `tools/ui-mod/rekordbox_wave.h`, `tools/ui-mod/engine_ui_hook.c` | 939 | `v5.4.0.4-r4` | the same two players: 0 of 2 shadow copies before, all now; load times within the limits |
| **r4: test bench: sticks with only a OneLibrary, loads during the import, overview styles, and two players when a merge touches the waveforms** | `tools/shadow-twin/check_rb_no_reanalysis.py`, `tools/shadow-twin/check_load_times.py`, `tools/dev/integrate.sh` | 940 | test only | 36 of 36 loads at once |
| **r4: test bench: a rekordbox 5 stick with every kind of file** (maintainer's question; no fault found) | `tools/shadow-twin/check_rb_no_reanalysis.py` | 941 | test only | real SC5000 software: 12 of 12 loads in 0.4 to 1.0 s, nothing analysed, hot cue there |
| **r4: write-back never adds the cues and loops an insert put on a row as the DJ's own** (never released; third independent review) | `pkg/bridge/writeback.go`, `pkg/enginedb/fastedits.go` | 942 | `v5.4.0.4-r4` | Go tests: every saved loop of an M4A was written twice before |
| **r4: a row that owes its cues is compared with rekordbox's library once, not at every pass** (never released) | `pkg/bridge/writeback.go` | 943 | `v5.4.0.4-r4` | Go tests |
| **r4: data loss: write-back does not delete a hot cue because a saved loop has the loop slot of its number, or because it lies in the first 52 ms of an MP3** (the second also in every release until r3) | `pkg/bridge/writeback.go` | 944 | `v5.4.0.4-r4` | Go tests, the second shown on r3 too |
| **r4: data loss: cues deleted or moved in rekordbox stay deleted and moved on a track the deck had not loaded before** (every release until r3 brought them back, on the deck and then on the stick) | `pkg/bridge/rules_reset.go` | 945 | `v5.4.0.4-r4` | Go test, same failure on r3; a stick used with r3 heals at its next new export |
| **r4: an edit of one cue leaves the place and colour of the others** (1 ms in every release until r3) | `pkg/bridge/writeback.go` | 946 | `v5.4.0.4-r4` | byte for byte through four inserts and five edits |
| **r4: cue edits of a track rekordbox has no beat grid for reach the stick** (after one deleted hot cue none did) | `pkg/bridge/writeback.go` | 947 | `v5.4.0.4-r4` | Go test |
| **r4: reading waveforms never holds up a load's hot cues** (they shared the slots of a stick and of the serving player; never released) | `pkg/bridge/ondemand.go`, `pkg/bridge/ondemand_wave.go`, `pkg/webui/rekordbox_link_file.go` | 948 | `v5.4.0.4-r4` | Go tests |
| **r4: a linked player with a slow stick is asked again, not taken for gone** (never released) | `pkg/webui/rekordbox_link_file.go` | 949 | `v5.4.0.4-r4` | Go test |
| **r4: a track preview never leaves its row silent for good, and lets go of a stick that is ejected** (never released) | `tools/ui-mod/build_packs.py`, `pkg/webui/preview_read.go` | 950, 951 | `v5.4.0.4-r4` | tests of the button and the reader |
| **r4: #290 Analyze Playlist is Engine's own switch row** | `tools/ui-mod/build_packs.py` | 952 | `v5.4.0.4-r4` | two UI tests |
| **r4: 17 tests that failed now and then wait for what they check, not for a length of time** (no fault in the product behind any of them) | `pkg/webui`, `pkg/bridge`, `internal/shadowmount`, `tools/az01-packer/test_ui_mod.py` | 953 | test only | repeated under load: 40 and 9 of 100, 3 of 30, 4 of 4 failures before, none now; the rest shown with forced delays |
| **r4: choosing another USB drive no longer restarts Engine** (a filter category left open in Search and the other drive chosen: every time; also a drive ejected or pulled with its folder open, Search opened again, and Back in a streaming playlist while the list still slides. In `v5.4.0.3-r5`, `v5.4.0.4`, `-r2`, `-r3`: the model clean-up freed the model of a list that was still on the screen, and the detach of `#435` / `#451` read it) | `tools/ui-mod/build_packs.py` | 954 | `v5.4.0.4-r4` | real Engine with freed memory made unreadable: JP07 8 of 8 dead before, none of 12 after; RMZ2 3 of 6 before, none of 12 after; stress run: 3 restarts in 9 minutes before, none in 720 actions after |
| **r4: a drive that goes while one of its playlists is being removed or dragged no longer restarts Engine** (both faults of the stock browser) | `tools/ui-mod/build_packs.py` | 955, 956 | `v5.4.0.4-r4` | real Engine, before and after on JP07, JP20 and JP24 |
| **r4: a rekordbox stick is answered after Engine has taken it in, and the search fields menu may outlive its page** (no restart seen from either) | `tools/ui-mod/build_packs.py` | 957, 958 | `v5.4.0.4-r4` | UI tests |
| **r4: a slow answer about the last streamed track is not taken for the next one's Stems, Yes to a USB drive's settings never loads another drive's, the MaestroDMX page belongs to the Control Center** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/settings_copy.qml` | 959-961 | `v5.4.0.4-r4` | UI tests; 1,245 places outside the browser read, and driven on five boards and a linked pair with dead objects unreadable: no restart |
| **r4: a rekordbox stick pulled while its rows are read no longer restarts Engine** | `tools/ui-mod/rekordbox_browse.h` | 962 | `v5.4.0.4-r4` | C test, 64-bit and 32-bit |
| **r4: a row of an emptied list is not read on the 64-bit decks** (never released) | `tools/ui-mod/engine_ui_hook.c` | 963 | `v5.4.0.4-r4` | C test with the stock Engine |
| **r4: a streamed track's finished overview reaches its deck on the deck's own thread** (first-generation decks; before, another thread wrote into an object that could be gone; found by reading, no restart was traced to it) | `tools/ui-mod/engine_ui_hook.c` | 964 | `v5.4.0.4-r4` | C test with the stock Engines |
| **r4: a full RAM disk does not end Engine at every start, and nothing of ours is used while Engine quits** | `tools/ui-mod/tap4.h`, `tools/ui-mod/engine_ui_hook.c` | 965, 966 | `v5.4.0.4-r4` | C tests |
| **r4: an Eject that was refused takes its mark back** (before, cues and grids were not written to that rekordbox drive any more) | `tools/edisksd-hook/edisksd_hook.c` | 967 | `v5.4.0.4-r4` | C test; seen with the decks' own mount library |
| **r4: #499 our own dialogs have their buttons in the deck's language, and two Spanish Track Info labels fit** | `tools/ui-mod/settings_copy.qml`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv` | 968-970 | `v5.4.0.4-r4` | UI tests; seen on the real Engine on four boards |
| **r4: the screen test tool loads tracks, changes drives and checks languages on every board** | `tools/az01-packer/ui-monkey.sh` | 971 | tool only | walked 14 boards |
| **r4: #513 this player's own old streaming row plays next to another player's song with the same number, and Engine never plays the file it kept of the other song** (the UI says at the press which row is loaded; such a song gets a number of its own at its load) | `pkg/webui/old_numbers.go`, `pkg/webui/tidal_slot.go`, `pkg/webui/tidal_gateway.go`, `tools/ui-mod/build_packs.py` | 972, 973, 979 | `v5.4.0.4-r4` | Go tests with `-race`; real Engine on JP07: the refusal before, the own song after |
| **r4: a row Engine asks for while a list slides is dropped when its drive goes** (stock's own fault; not seen on a deck) | `tools/ui-mod/build_packs.py` | 974 | `v5.4.0.4-r4` | UI tests; real Engine on JP07 with freed memory unreadable: none of 21 drive pulls into a waiting row |
| **r4: a stress test on the real Engine: a DJ in a hurry with three USB drives** (it finds the old restart on its own; 4,672 actions on five models with this version, no crash) | `tools/az01-packer/browse-storm.sh`, `tools/dev/browse-storm-short.sh` | 975, 976 | test only | base of this morning: 4 crashes in 2,375 actions, all the restart of row 954 |
| **r4: #499 scrolling through tracks costs almost what it costs in the official version** (Engine rebuilt the five hidden swipe buttons of every row that came in, because our Stems action changed their labels each time; it joins the menu now when the finger touches the row. In r3 and earlier) | `tools/ui-mod/build_packs.py` | 977 | `v5.4.0.4-r4` | real Engine on JP07, 2,000 tracks, time of the screen thread: a row 11.6 to 8.5 ms (official 7.6), an encoder step 16.5 to 14.0 (official 13.6 to 15), a list opens in 78 ms instead of 104 (official 65) |
| **r4: a tap on a streaming service never opens a USB drive's own "My Playlists"** (the search for the service's list went through the whole screen for up to 2.4 s) | `tools/ui-mod/build_packs.py` | 978 | `v5.4.0.4-r4` | UI test; real Engine on JP07 with the sign-in stood in for |
| **r4: #511 Stems FX Pads, off by default: pads 5-8 of the Stems mode take a part out and leave its echo ringing on the beat** (EngineX's own effect; Engine's licensed one is not touched. 14 models; PRIME 4 G2 and SYSTEM ONE have Engine's own) | `tools/ui-mod/stem_fx.h`, `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/build_packs.py`, `pkg/webui/ui_settings.go` | 980-983 | `v5.4.0.4-r4` | real Engine on JC11, JP21 and JP07, sound card recorded: each part with and without key lock, loop, another tempo, all endings |
| **r4: #342 Beats, Feedback and FX Frequency reach every PX effect** (Engine 5.4.0 sends the hook no Rate or Parameter event any more; only Wet / Dry arrived, on all seven boards with the PX list. The number under Beats is the time one hears, and each effect starts at its own beats) | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/pioneer_ms.h`, `tools/ui-mod/pioneer_fx.h`, `tools/ui-mod/build_packs.py` | 984-986 | `v5.4.0.4-r4` | real Engines of all seven boards, sound card recorded: r3 9 to 14 controls wrong, now none |
| **r4: #499 a streamed row that scrolls by does not rebuild its hidden buttons** (23.0 to 11.0 ms of the screen thread a row, official 11.8) | `tools/ui-mod/build_packs.py` | 987 | `v5.4.0.4-r4` | real Engine on JP07 |
| **r4: #499 a deck watches its track path once, and a web request that failed does not stay in memory** (both left something behind with every load or failed request; memory, not speed) | `tools/ui-mod/build_packs.py` | 988, 989 | `v5.4.0.4-r4` | UI tests; real Engine on JP07, 200 requests of each ending |
| **r4: #499 the browser's lists keep their models as in the official version** (our early clean-up, since `v5.3.0.5-r2`, is gone: over an evening of about 1,200 browser actions on the real Engine it saved no time and 0.13 MB per five minutes, and it caused the restarts of row 954) | `tools/ui-mod/build_packs.py` | 990 | `v5.4.0.4-r4` | stress run with freed memory unreadable, about 700 actions each on JP07 and RMZ2: no crash; no action slower after the evening than at its start |
| **r4: a history list held under the finger is let go when its drive goes** (a precaution: the same line of Engine's as in the playlists; no crash was seen in History) | `tools/ui-mod/build_packs.py` | 991 | `v5.4.0.4-r4` | UI test |
| **r4: #499 the parts we build into Engine hold about 100 MB less of the deck's memory** (Engine locks all of it: 59 MB of delay lines for mixer effects, on players without a mixer too, and 8 MB for each of our helper threads. Memory for an effect is taken with its first use, threads have 320 KB, and the build refuses more than 1 MB of static memory) | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/hook_mem.h`, `tools/ui-mod/pioneer_fx.h`, `tools/ui-mod/pioneer_ms.h`, `tools/ui-mod/check_static_memory.py` | 992-994 | `v5.4.0.4-r4` | real Engine, locked memory at rest: JP07 761 to 653 MB, JC11 878 to 773, JP21 905 to 813, JP24 1167 to 1098; the effects sound the same bit for bit |
| **r4: #499 a newer preview ends the read of the one before it** (never released; a cut-off request kept one of the six connections all our screens share) | `pkg/webui/preview_read.go` | 995 | `v5.4.0.4-r4` | Go test; real Engine: with five cut-off requests the next one waited 22.7 s |
| **r4: #499 a request that waits never holds up a quick one** (all our screens shared six connections: eight Stems taps on streamed rows made the shadow decks, the settings and the state of the services wait for up to a minute. In r3 and earlier) | `tools/ui-mod/build_packs.py` | 996 | `v5.4.0.4-r4` | real Engine on JP07: with a service that takes 10 s the state waited 9,642 ms before, 17 ms after; with 60 s 59,647 and 23 ms |
| **r4: #499 a slow cover holds neither its row nor the shadow decks' waveforms** (in r3 and earlier: a dead cover server held all eight picture loads for 6 s at a time) | `pkg/webui/tidal_gateway.go` | 997 | `v5.4.0.4-r4` | Go test: 6 s before, 1.5 s after; three rows ask the server once |
| **r4: #499 the table of streamed tracks is no longer written whole after every list** (it lives on over restarts and grows to 40,000 rows; r3 and earlier wrote all of it 3 s after each list page, so a deck got slower month by month) | `pkg/webui/gateway_journal.go`, `pkg/webui/tidal_gateway.go` | 998 | `v5.4.0.4-r4` | Go tests with power cut, torn line, older file and failed write; at 40,000 rows 1,240 ms of CPU and 15.4 MiB before, 6 ms and 32 KiB after (build host, 32-bit); v5.4.0.4-r3's own code reads the file; no deck has run it |
| **r4: #499 the tempo cache is one write per list page** (it was written once for every track answered; in r3 and earlier) | `pkg/providers/bpm.go` | 999 | `v5.4.0.4-r4` | Go test: 40 writes before, one after |
| **r4: #197 Live Stems pads on a deck without key lock** (Engine reads such a deck through another function, which had no Live Stems: the pad went dark and the whole part was still heard; in r3 and earlier, on every model) | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/live_stems.h` | 1000 | `v5.4.0.4-r4` | real Engine on JC11: 100 % of the part was left before, 0.1 % after, the other parts as before; after the merge also on JP21 and JP07; on JP24 (64-bit) 96 to 100 % before, 0.1 % after; the SYSTEM ONE runs the same Engine file; no deck has run it |
| **r4: #499 a stick that hangs no longer stops the shadow decks of linked players** (the look for the other player's track on this player's drives held the lock of all shadow requests; in r3 and earlier) | `pkg/webui/shadow.go` | 1001 | `v5.4.0.4-r4` | Go test with a drive that does not answer; found by reading the code, no deck has shown it |
| **r4: #499 a track loaded on a deck goes before the Stems and offline downloads** (they all stood in one row, and a load gives up after 50 s; in r3 and earlier) | `internal/deemixd/deemixd.go`, `pkg/webui/jobs.go`, `pkg/deemixclient/client.go` | 1002 | `v5.4.0.4-r4` | Go tests of the row and of both ends; no deck has run it |
| **r4: #499 a deck gets its cover also when it is slow to come** (never released: since the gateway answers a row within a second and a half, a deck kept the empty square for the whole track) | `tools/ui-mod/build_packs.py`, `pkg/webui/tidal_gateway.go` | 1003 | `v5.4.0.4-r4` | Go test and QML test, both fail without it; the pack runs in the real Engine on JP07 |
| **r4: #499 the LOAD button does not make the row's swipe menus anew** (never released: two binding loops and both hidden menus at every load by button) | `tools/ui-mod/build_packs.py` | 1004 | `v5.4.0.4-r4` | QML test on the generated file; real Engine on JP07: no binding loop in the log |
| **r4: #511 Stems FX echoes in every session** (never released: the track's tempo and sample rate were read behind the end of two Engine objects, and in about every fifth session of the real Engine on JP07 the pad was a plain mute until the next restart) | `tools/ui-mod/engine_ui_hook.c` | 1005 | `v5.4.0.4-r4` | hook test with wrong values in the places it read before; every field these hooks read lies inside its heap block on JP07, JC11 and JP21; real Engine, many starts: see the row; no deck has run it |
| **r5: #508 the first opening of a folder after a start does not wait for the internal memory** (the second cause of this report, reproduced from the reporter's measurements of r3: about a minute for 632 tracks after every start, in Standard and Ultra, with and without network. Engine forces its scratch list of opened folders to the memory at every track; in every version and in the stock Engine) | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/drive_protect.h` | 1006 | `b322c4bea` | hook test on both ABIs, fails without it; real Engine with a slow internal memory: PRIME 4+ 33 s -> 5.3 s, SC5000 37 s -> 9.5 s, PRIME 4 G2 39 s -> 5.6 s; a damaged list at the start on all three Engines; no deck has run it |
| **r5: #508, #451 the sign-in 12 s after a start does not take the browser away from the DJ** (second generation, signed in to a service, started with internet; since `v5.4.0.4`) | `tools/ui-mod/build_packs.py` | 1007 | `f3a4b75f5` | QML test, fails without it; real Engine: folders list before, during and after the sign-in, the service opens when it is tapped; no deck has run it |
| **r5: #333 a timecode record is recognised however the session starts** (broken for a first-generation Traktor record in `v5.4.0.4-r4` on a PRIME 4+, and by the same rule possible since DVS exists: missed in the first 0.18 s, never looked for again) | `tools/dvs/dvs_decoder.c` | 1008 | `a72ba0ec0` | 314 starts and changes, r4 218; under the memory checkers; real PRIME 4+ Engine with that record on CH4: r4 never moves the deck, now speed error 0.002 %, 1.5 ms behind a scratch; no deck has run it. CH3 of PRIME 4 / 4+: row 1017 |
| **r5: #333 a channel's level meter on PRIME 4 / PRIME 4+ does not keep the lights of LINE** (reported with r3 and r4: on LINE the mixer hardware draws the meter; back on USB with a silent deck the stock file sent nothing, as Engine's level had not changed; in every version and in the stock Engine) | `tools/ui-mod/build_packs.py` | 1011 | `5eab14876` | real PRIME 4 Engine with its own controller file and a stand-in for the panel: LINE and back sent nothing, now 5 times the level in two seconds; UI test, fails without it; no deck has run it |
| **r5: #505 real Traktor tags import** (all of a reporter's 588 tracks were skipped as damaged) | `pkg/traktor/traktor.go`, `pkg/enginedb/traktor_import.go`, `pkg/webui/traktor_import.go` | 1009 | `cfe02fbc4` | the new tests fail on the old reader; eight of the reporter's tags through the whole import; no deck has run it |
| **r5: #505 a file that the drive or the server does not give is "unreadable", not "tag-damaged"** (a read error was taken for a damaged tag, and its text could put a file name into the log line that names none; found in the review of r5) | `pkg/enginedb/traktor_import.go`, `pkg/enginedb/traktor_streamed.go` | 1009 | `c857ac889` | the new tests fail on the old code; no deck has run it |
| **r5: a log says which release, model, Performance Mode and Mods it comes from** (it said only `5.4.0.4`, the version of five releases) | `pkg/webui/logs_export.go`, `pkg/mods/mods.go` | 1010 | `3fb0c058c` | Go test, fails without it: the download, the copy for the next boot and the crash copy |
| **r5: #333, #506 two turntables with DVS on PRIME 4 / PRIME 4+: CH3 as well as CH4** (the way Engine sets the mixer hardware up, only CH4 comes back from it: two owners' measurements, on USB and on LINE. The hardware can also work as a computer's sound card; then CH3 and CH4 come back. While a deck other than Deck 4 has DVS on, the hook asks for that and sorts the channels) | `tools/ui-mod/mixer_inputs.h`, `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/dvs_rt.h` | 1017 | `2d7664197`, `5f045aed0`, `14c1b22d4` | every sample at the unit's sockets against a model of the hardware, 17 deliberate breaks all found; the hardware's own program run block by block: every knob, button and setting gives the same in both ways within 0.01 dB, so do 48 random combinations with the microphones and LINE inputs in use; real PRIME 4 and PRIME 4+ Engine: both records locked at once, 2 ms behind the record as on CH4, a pause of 0.1 s when it goes on or off, master 6 dB quieter and never louder; no unit has run it |
| **r5: #513 a small-quality TIDAL track shows its title instead of the file name** (its file is an MP4 without tags; found in the reporter's list) | `pkg/deemixclient/tags.go` | 1014 | `dbef404c4`, `61d4965cd` | Go tests with odd, damaged and concurrent files, 277,000 random ones; 28 real files bit-identical in sound; real Engine on JP07; no deck has run it |
| **r5: #513 a streaming row shows that its track has Stems, and who made them** | `pkg/webui/stems_sources.go`, `tools/ui-mod/build_packs.py` | 1015 | `e5ee7b0ad`, `8783d6349` | Go and UI tests; real Engine on JP07, JC11, JP21, NH08, NH10; no deck has run it |
| **r5: #513 a Stems pad takes its part out also where the Stems load slowly** (32-bit models; a stick or card under load read them about as slowly as they played, and the part went on) | `tools/ui-mod/engine_ui_hook.c` | 1013 | `9c9c715fe` | real Engine with the reads slowed to 250 ms: 9 of 20, 4 of 18 and 3 of 22 late mutes before, none of 79 after (SC LIVE 4, MIXSTREAM PRO, MIXSTREAM PRO GO); not proven to be the reporter's case; no deck has run it |
| **r5: #507 the Stems computer fetches its models also with a Python that has no certificates** (a Mac with Python from python.org; reported with r4) | `tools/stems/run-home-worker.sh` (in the installer packages only) | 1018 | `44767f23f` | the new test fails on the old script; the failure and the cure seen on a Mac with a Python that has no list, against both download servers |
| **r5: #513 the TIDAL sandbox runs on PRIME 4+ and tests another player's song again** (test set-up only) | `tools/az01-packer/tidal-stems-sandbox.sh`, `tools/az01-packer/tidal-stems-driver.py` | 1016 | `ddd61d78f`, `9d44a56ff` | the cases `plain` (PRIME 4+) and `loads elsewhere player` (SC5000) pass |
| **r5: every button, knob and fader of a panel gives no error that the stock files do not give** (release check; nothing changed on the deck: until now no test had loaded the controller file of the PRIME 4 family, the PRIME GO or the players) | `tools/az01-packer/panel-sweep.sh`, `tools/az01-packer/panel_identity.py` | 1012 | `608c0de32` | real 5.4.0 Engine of nine boards, stock files against r5's pack, without and with Shift |

## 1b. Deferred to the next update

- **#493 microphone reverb on SC LIVE 2 / SC LIVE 4**: the armhf Engine has the Mic FX classes but does not construct the processor on JP20 / JP21; an injected stock assignment does not create it. No change shipped (`docs/issue493-micreverb.md` on `lane/5404-micreverb`). Built after r3 as EngineX's own effect (row 797).
- **#494 SSH password login**: waiting for the maintainer's decision at release; shipped in r2 (section 7).
- Every other wave-2 lane is in the build (film, Color FX, SC LIVE 4 LEDs, UI-scale header with #496, AZ04 space, #451, MIXSTREAM PRO DVS jog/meters, rekordbox re-export playlists).

---

## 2. Verification & Release Gate Results

### 2.1 Automated suites

All on the build host family (native armhf where the test is 32-bit), on the build commit's tree or a tree whose code under test is identical to it:

- `gofmt -l .` empty, `go vet ./...` clean. `go test -race ./...`: every package ok. `pkg/bridge` is ok in its own full run on the final Go sources (`pkg/bridge` 721 s, `pkg/webui` 1273 s, `internal/cli`, `cmd/enginex-suite`); in the run of all packages beside the Python suites two timing tests of `pkg/bridge` failed once under that load (`TestMountLeavesWhatDoesNotFitToTheJob`, a known deadline flake on main, and `TestPort4WatcherWaitsForQuietAndDoesNotRepoll`) and pass 3 of 3 alone.
- `test_ui_mod.py`: 636 tests OK. `unittest discover -s tools/az01-packer`: 1327 tests; its two failures were fixed before the build (`b0f3aa74d`: the opt-in early-boot video unit now runs after `enginex-prepare.service`, as #103's ordering guard requires; `5df034dca`: no issue number in a README line) and their modules pass on the build commit. `tools/stems` (99), `tools/ui-mod`, `tools/dev`, `docs/mods`, `tests/*.py`, `tools/avdec`, `tools/splash` (17), `test_boot_anim` (13): OK.
- Shell: `tests/test_rootfs_overlay.sh` PASS 64, `tests/test_boot_safety.sh` 14 PASS, `test_backend*.sh`, `test_battery_power_opt.sh`, `test_rkb_switch.sh`, `test_safe_mode_helpers.sh`, `test_tier2_arch_guard.sh`, `test_usb_audio_bind.sh`, `tools/dev/test_integrate.sh`: pass; `test_sclive4_bootstrap.sh` SC LIVE 4 + PRIME 4+ (JC11S) and `AZ04=1`: pass.
- C: `test_dsp_smooth` (plain, ASan/UBSan, TSan), `test_az04_hook` (repo Engine and SYSTEM ONE fixture), `test_edisksd_hook` (`--mounts`, `--media-ro`), `test_stems_feature` (three 32-bit 5.4.0 Engines), `test_bootvid_hook` and `test_qml_cache` (native and armhf), `test_color_fx_new` (armhf, aarch64, ASan): pass. RT, native and armhf: `test_rt_budget` 0 misses; `test_rt_callback` `blocks=8400 misses=0`, worst 72 µs native / 97 µs armhf of the 667 µs budget, `banned=0`, selftest `banned=33600`. The other C tests the checklist names: Appendix A.
- Real Engine: settings overlap renders JP07 (51 rows) and JC11 (66 rows) in four languages, `bad=0`, no QML error.

### 2.2 Regression checklist walk

All 736 rows, walked against the runs on the final tree (Appendix A; generated from each row's "how it is checked" and gate cells, every named test resolved to the run that covered it):

- **PASS 645**: every test the row names passed on the final tree (Go by package, Python by suite, C tests by name, shell tests, the gates, the renders).
- **PASS\* 74**: every test that ran passed; the row also names a real-Engine sandbox script (for example `test_fx_selector_sandbox.sh`, `mixstream-sandbox.sh`, `fx-led-sandbox.sh`, `jog-scratch-sandbox.sh`) that was not rerun on the final tree. For the 5.4.0.4 rows the lane and its reviewer ran it on the lane head; for older rows it ran when the row shipped.
- **NOT RUN 1**: row 668, checked only by `layer-switch-sandbox.sh` (not rerun).
- **STALE 15**: the row names only tests that no longer exist (renamed or removed before 5.4.0.4; this release removed none); 65 rows carry at least one such name. They need re-pointing at the current tests in a later update.
- **SUPERSEDED 1**: row 339 (by row 509). **FAIL 0.**
- C tests: all 62 standalone C tests the checklist names compile and pass on the final tree (15 of them with their own header build line and the stock 5.4.0 Engines as arguments); `test_colorfx_native.c`, `test_colorfx_property.c` and `test_fx_selector_native.c` are drivers of the real-Engine FX sandbox, not standalone tests. `test_controller_qml_compile.sh`: all 14 boards `CQC_PASS` (the pack compiles everything stock compiles, 141/146 on each).
- Not run, environment: `tests/test_issue311_firstboot.sh` (needs the v5.3.0.5-r1 assets), `test_gen2_systemd_activate.sh` (needs a systemd container), `tools/src-lab` (needs matplotlib); `tools/shadow-twin` has one failure that clean main `1e4926e27` has too (its test still builds against the retired 5.3.0 qrc); no row cites either.
- Real-deck steps: 14 rows new or changed in 5.4.0.4 owe one (section 4); 324 older rows carry a deck step recorded when they shipped, not repeated here.

### 2.3 Upgrade gates (`v5.4.0.3-r5` → `v5.4.0.4`)

`release-gate.sh` (JP07, JP13, JC11) and `release-gate-gen2.sh` (JP21, RMZ2), each alone under the build host's exclusive slot, old image from the lab's `release-5.4.0.3-r5` (the published r5 assets), `GATE_DEEMIXD_LAZY=1` (DeeMix starts on first use since r5):

| Gate | Exit | PASS | FAIL | Patches / DSP | Time |
| --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 217 | 0 | 23 / 21 | 352 s |
| SC6000 JP13 | 0 | 217 | 0 | 23 / 21 | 353 s |
| PRIME 4 JC11 | 0 | 217 | 0 | 30 / 21 | 418 s |
| SC LIVE 4 JP21 | 0 | 201 | 0 | 35 / 21 | 433 s |
| SYSTEM ONE RMZ2 | 0 | 155 | 0 | 27 / 21 | 352 s |

Every gate: the previous release takes the signed online update and boots the new image (Gen-2: installs the new bundle itself, on the realistic 22,336,224,256-byte AZ04 `/data` for SYSTEM ONE, keeping the user's SSH key, settings, state and track), the new release is not offered again, and the unsigned, wrong-key, edited-list, tampered-image and old-list-under-new-tag releases are refused without installing (11-12 refusal checks per gate); power cut and second boot clean. The AZ04 Engine stops before its UI in the sandbox (no OP-TEE), so its rendered screen, liveness, QML bytecode and safe-mode checks are reported as not covered (the documented exemption).

### 2.4 Final images and splash

- 16 `*-Update.img`, 4 installers, `RELEASE-TAG.txt` (`v5.4.0.4`), `SHA256SUMS.txt` (21 lines, `sha256sum -c` OK) and `.sig`: 23 files. One sha256 per Gen-1 group (SC5000 / SC5000M / PRIME GO; SC6000 / SC6000M; PRIME 4 / PRIME 2 / MIXSTREAM PRO).
- One unpack per Gen-1 group (JP07, JP13, JC11): `"verified": true`, `/etc/enginex/version.txt` `5.4.0.4`, `/etc/enginex/release-tag` `v5.4.0.4`, `libengine-ui-hook.so` equal to the committed `445f2497…`, `enginex-bootvid` present.
- Gen-2 (SC LIVE 4, PRIME 4+, PRIME 4 G2, SYSTEM ONE): header and payload sha256 OK, no manifest mismatch or unlisted file, version `5.4.0.4`, tag `v5.4.0.4`, `bin/enginex-bootvid` and the model's film clip in the UI pack (`gen2-960x600.mp4`, `az04-prime4g2.mp4`, portrait `az04-systemone.mp4`).
- Splash: the decoded firmware splashes of SC5000, SC6000 and PRIME 4, and the Gen-2 UI packs' `SplashScreen.png`, are byte-identical to `docs/assets/boot-splash-enginex.png` (SYSTEM ONE's `SplashScreen_portrait.png` to the portrait preview).

The startup film is in the build and the Gen-1 images carry the EngineX pre-Linux splash again, so the step-4 decode must show the EngineX lockup with `5.4.0.4`. The previews were rendered from the official SC5000 5.4.0 splash with the merged tree's tool, the same call `build-release.sh` makes: `splash_tool.py render --preset enginex-logo --version 5.4.0.4 --png docs/assets/boot-splash-enginex.png --portrait-png docs/assets/boot-splash-enginex-portrait.png` (sha256 `91d69b8e…f5ef` landscape, `0a8dd941…a044` portrait, digits checked at 400 %).

## 3. Release Artifacts SHA-256 (`v5.4.0.4`, 20 Artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `021c7b2189452574343a90265481114249c2bc0142f5e167f625d44a2342973e` |
| `MIXSTREAMPROGO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `8662e6e49d980d0d1087e3f7ac72b05c962e7d89afb089b6bf9e614ff179b4a5` |
| `MIXSTREAMPROPLUS-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `1fcc53de97af471f8d758ff681a9a1e79457cfad49fe907e46e5d1ca2e5e9323` |
| `PRIME2-5.4.0.4-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `021c7b2189452574343a90265481114249c2bc0142f5e167f625d44a2342973e` |
| `PRIME4-5.4.0.4-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `021c7b2189452574343a90265481114249c2bc0142f5e167f625d44a2342973e` |
| `PRIME4G2-5.4.0.4-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `bbe3a7e7b7be4019c3adfe780531ff0a7912cd95d325f8f4afce78311150c999` |
| `PRIME4PLUS-5.4.0.4-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `0b74deae5681ee1b059ea9945b63c0ceec887a83d7789ed43c563d60a06e22c8` |
| `PRIMEGO-5.4.0.4-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `59855f33ac6971462dc534efbfcc99f6de61c810ff21083220342260193d434e` |
| `PRIMEGOPLUS-5.4.0.4-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `727be10300969d70473c96ca701df4bcc97786d2e9cf664e9611730ab8589c5b` |
| `SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `59855f33ac6971462dc534efbfcc99f6de61c810ff21083220342260193d434e` |
| `SC5000M-5.4.0.4-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `59855f33ac6971462dc534efbfcc99f6de61c810ff21083220342260193d434e` |
| `SC6000-5.4.0.4-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `3292d71d305520d64c14bc7cda1cc1d3e7676f1374e4e1700cef5d7c52337056` |
| `SC6000M-5.4.0.4-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `3292d71d305520d64c14bc7cda1cc1d3e7676f1374e4e1700cef5d7c52337056` |
| `SCLIVE2-5.4.0.4-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `516315a0cb0199b62aed25d1fe98e51a54167e845194e5b7f225205849150252` |
| `SCLIVE4-5.4.0.4-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `305954c0b7298f6ef0553e5752baaf9287e7f7699c4272ea4a018b04208a0080` |
| `SYSTEMONE-5.4.0.4-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `981025eeea8964c658cc051c19dede584d1e6ef1c8700f8603108ad79348e5e6` |
| `EngineX-Installer-5.4.0.4-linux-amd64.tar.gz` | `f7466f5587708da9831660b9d4a4751da4f40cb6dac1813f3898ad38163fb781` |
| `EngineX-Installer-5.4.0.4-macos-amd64.zip` | `76097eda16d85b593374d663e1a07f67e99276d2369cb62714e5344fa220621f` |
| `EngineX-Installer-5.4.0.4-macos-arm64.zip` | `b332a3063a453be1b82ce199c0691f590f50024e4b125195d0fbd59b10ae16c4` |
| `EngineX-Installer-5.4.0.4-windows-amd64.zip` | `18d46643e321d1ded35b0e7b0b57ec80c7708867ffec1c9e370f555b61f838fb` |
| `RELEASE-TAG.txt` | `4656b9952a4150289b8ee880cbd9896e50da8e305a2d654f5fa7afe3762c8bf6` |

`SHA256SUMS.txt` `52279f0dec6dfb9a84aedbd07c9bc6b7f4f04dd98dad2e75711699e4d22278e2`, `SHA256SUMS.txt.sig` `a76fb379746082f1a91f142dd4a2e1ac84a9e59a21ba3a9f034b4af23ec003d5`.

## 4. Physical verification scope

No deck run in this release; every change was proven in sandboxes, the real Engine and the five gates. Owed on real decks (the rows' own steps):

- Row 709 / 724 / 725 (SC LIVE 4, `#481` / `#475`): FX LED with `FX Off on Track Load`, 50-load loop per deck; Pad LED Brightness 100 / 60 / 20 % by eye.
- Row 720 (B2B): the local/remote USB tap loop on both JP07 decks and a restart.
- Row 722 (`#489`): SoundSwitch Quick Access with Lighting on.
- Rows 726 / 727 (Color FX): button-assigned Color FX against the Sweep FX knob; start right after a hand-back.
- Row 730 (startup film): 60 fps panel hand-over, hazard blink and live Engine transition on Gen-1, PRIME 4 and SYSTEM ONE (gap entry 57).
- Rows 736 / 737 (`#451` Gen-2): power cut during and right after an on-device update; failed update on a nearly full `/data`.
- Row 741 (`#451`): Detailed log on, download, the Engine stop and exit lines.
- Rows 742 / 743 (MIXSTREAM PRO): `DVS Deck 1 = Auto` with nothing on the input, the left platter scratches and lets go; VU Meter Mode `Channel`, each column follows its deck.
- Row 744 (rekordbox): a re-export that adds a playlist after Engine rebuilt the tree (gap entry 58).

## 5. Issues commented or closed

The replies (#489, #490, #491, #492, #475, #481, #451, #495 thanks and close, #493 and #496 status) are posted by the maintainer's lead after the published release was verified; they are not recorded here.

## 6. Build-host cleanup

- Lab baseline: `release-5.4.0.4/` holds the 3 Gen-1 gate images (JP07, JP13, JC11), the 4 Gen-2 baselines (SC LIVE 4, PRIME 4+, PRIME 4 G2, SYSTEM ONE), `SHA256SUMS.txt` and `SHA256SUMS.gen2.txt` (all verified). `release-5.4.0.3-r5/` was removed (its assets stay on its Release); `release-5.4.0.3/` stays with its `WHY-KEPT.txt` (the only copy of the original 5.4.0.3 build).
- Step 9 on the three ARM build hosts: build, gate, sandbox and scratch directories removed (nothing mounted under them; entries a running process used, and fresh `/tmp` entries, left alone); the firmware lab, the BeatGridX directories and the `hfsplusx` / `apfs-fuse` build caches kept; `go clean -cache -testcache`. Free space afterwards: 70 GB (63 % used), 111 GB (41 %) and 24 GB (73 %).

## 7. Re-release `v5.4.0.4-r2`

- **Published**: 2026-12-21 01:21:14 UTC on the maintainer's approval, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4-r2>, titled "EngineX OS 5.4.0.4 r2", Latest; tag `v5.4.0.4-r2` = build commit `3ff234030b283d9935c0bc62ec7e424032ba1645`. Checked after the upload: 23 assets, every asset digest equal to `SHA256SUMS.txt` (and to the two signature files' own SHA-256); the downloaded `SHA256SUMS.txt`, `SHA256SUMS.txt.sig` and `RELEASE-TAG.txt` byte-identical to the build; `enginex-sign --verify --tag v5.4.0.4-r2` exit 0, and the same list under the tag `v5.4.0.5` refused (exit 1). `v5.4.0.4` (tag unchanged at `b0f3aa74d`): the same 23 file names replaced with `--clobber` (01:21-01:23 UTC), the same checks passed, a note at the top of its notes names the r2 build and the table lists the new SHA-256, and it is no longer Latest; `releases/latest` returns `v5.4.0.4-r2`. The docs (site, READMEs, manual, Mod Hub list, About screenshots) are merge `b6801ae77`, after the build commit.
- **Why**: on 2026-12-19 the maintainer ordered an urgent patch for the missing rekordbox hot cues, the #497 console notices and #494 SSH; the scope was then widened ("Get everything into r2 ... ship it only after everything has been handled"), and on 2026-12-20 the fixes for the maintainer's and users' new deck reports were added. Earlier r2 candidates (`6d15c16ec`, `92e66fb7b`, `af008e0c6`) were built and gated as baselines only, never published.
- **Release tag**: `v5.4.0.4-r2` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.4`; a deck on `v5.4.0.4` sees `v5.4.0.4-r2` as newer, is not offered it again once installed, and still sees the next version).
- **Build commit**: `3ff234030b283d9935c0bc62ec7e424032ba1645` (`origin/release/5404-rpatch` when built, checked with `git ls-remote`), `git archive` into a fresh directory, `RELEASE_TAG=v5.4.0.4-r2` inside the remote build script right before `build-release.sh 5.4.0.4 … none …`, then `build-installer.sh` and `sign-release.sh`.
- **Rollback point**: `v5.4.0.4` as first built, `b0f3aa74dfb89c52f5df962d6f06ffe7da1b9af2`.
- **Not in r2**: #451 Beatport Stems on 64-bit (decided 2026-12-20; next update); 64-bit lane B (rekordbox extras on AZ04); Roll FX option A; the rekordbox late-delivery worker.

### 7.1 Scope

Every r2 change has its own line in section 1 (rows marked "r2:"), with the files, checklist rows and commits. In short: rekordbox on-demand wait back to 1500 ms (row 750) and the overview guard (769); #497 notices (746-747); #494 SSH (748-749); clean-state (751-753); #339 (754); #451 crash logs (755-757); 64-bit lanes A and C (758, 761-762); #503 / #463 (759-760); #333 DVS (702); boot film (763); #51 Pro DJ Link stop race (764); #506 LINE keep (765); #501 4-deck text (766); language follows the deck (767); rekordbox 5 tests and missing-file log (768); #502 PX on shared owners (770); deck header at every UI Scale (771); DJM-450 Mod and Mod scope / environment (772-774); About hides the access code and QR (775); #510 screen saver (776); #504 sidecar prune and device-tree read once (777-778); streamed overview shape and Track Gain reading (779); #508 folder import (780); #509 Beat FX Reverb level (781); official Mod archives reproducible again (285). Hook binaries: rebuilt from the merged source after every hook-source change; the shipped armhf `libengine-ui-hook.so` is `a7812246…` (both copies), byte-identical to a fresh build (overlay test) and to the #509 lane's own build; the AArch64 hook is unchanged by #509 (`dec54fcf…` from the merge base and from the head).

### 7.2 Verification

All on ARM build hosts. On the build commit's code (`3ff234030b283d9935c0bc62ec7e424032ba1645`; the only change after `53aafe09f` is #509 in `reverb_time.h`, its tests and docs):
- C and sandbox suites: rootfs overlay 64 PASS (hooks byte-identical); DSP smooth plain, ASan/UBSan and TSan; AZ04 hook; edisksd; rekordbox stage (native, armhf, ASan/UBSan); stems; boot safety; bootvid native and armhf; QML cache; Color FX; RT budget and callback native and armhf with selftests (0 misses); 5.4.0 fixtures; `test_stems_feature.c` against the three 32-bit 5.4.0 Engines; both bootstraps (SC LIVE 4 + PRIME 4+, AZ04); `test_reverb_time` armhf; `test_reverb_beatfx_sandbox.sh` (real JC11 5.4.0 Beat FX Reverb, 22 PASS); `test_fx_selector.sh` (all modes, armhf) on `033261567` (on the build commit the script's own link of `test_reverb_time` failed: #509 added `log10f` and the script had no `-lm`; `033261567` adds `-lm` to that test script only, no shipped file changes); overlap renders JP07 51 / JC11 66 rows bad=0 in four languages, 0 binding loops, 0 QML errors.
- Python and docs: full `test_ui_mod.py` 696 OK (2 skipped); `docs/mods/test_mods.py` 8 OK; checklist shape, docs labels (fix-record citations), docs audit, rename and renumber tests OK; `build_official_mods.py --check` passes in full (at `1b6984636`; `docs/mods` unchanged since).
- Go (unchanged since `53aafe09f`): gofmt empty, `go vet ./...` clean; race `pkg/analyzer` 440 PASS; race of `pkg/analyzer` and `pkg/webui` for TrackGain / Loudness / StreamOverview / Overview 182 PASS; full race `internal/cli` and `pkg/webui` ok (no failed test); full race `pkg/webui` again at `3ff234030b283d9935c0bc62ec7e424032ba1645` ok (1264 s). `TestStreamOverviewGatewayScope` fails only when a process named `OfflineAnalyzer` (a real-Engine sandbox) runs on the same host: the test does not stub the analyser scan and the decode then waits 15 s + 3 s, past its 5 s deadline; older than r2 (`8c4a24265`), test-only, fix owed.
- Real-Engine probes on earlier heads of the same code: QR about-reveal JP07 35 / 35 and screen saver JP07 at 90 % and 110 % (`a70ffefa2`); #508 folder repro JC11 630 rows in 2.17 s (`53aafe09f`).

Build (2026-12-20, 21:12-21:36Z, on an ARM build host): `build-release.sh` exit 0 in 1399 s, then `build-installer.sh` and `sign-release.sh`; `check-release-manifest.sh` and `sha256sum -c` 0 failures (16 `*-Update.img` + 4 installers + `RELEASE-TAG.txt`, which reads `v5.4.0.4-r2`); the signature verifies with the built-in public key under the tag `v5.4.0.4-r2`. One SHA-256 per Gen-1 group. Step 4: JP07, JP13 and JC11 unpack with `"verified": true`; in each `rootfs.ext2`, `/etc/enginex/version.txt` is `5.4.0.4`, `/etc/enginex/release-tag` is `v5.4.0.4-r2`, and the armhf hook `/usr/local/lib/enginex/libengine-ui-hook.so` is `a7812246…`. Splash: the SC5000, SC6000 and PRIME 4 decodes and the SC LIVE 4, PRIME 4+ and PRIME 4 G2 `img/SplashScreen.png` are one image (`91d69b8e…`, upright, `5.4.0.4` bottom right); SYSTEM ONE's portrait splash is `0a8dd941…`. Gen-2: the four gate models' bundles read version `5.4.0.4` and tag `v5.4.0.4-r2`. `SHA256SUMS.txt` is `adf51390c7cea0a2917cf1e605665d8375c337a80c072383f3e64718ebffcee8`, `SHA256SUMS.txt.sig` is `a48dfcc053bb63158ea4e88aee4d36c1b3d1b83d0abd6475e561de8b5215a5cd`.


### 7.3 Upgrade gates (`v5.4.0.4` → `v5.4.0.4-r2`)

Old images: the lab's `release-5.4.0.4` (the published 5.4.0.4 build); `GATE_RELEASE_TAG=v5.4.0.4-r2`, `GATE_DEEMIXD_LAZY=1`; the 64-bit gates reach the Engine's UI (lane A).

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 217 | 0 | 0 | 23 / 21 | 5 / 5 | 347 s |
| SC6000 JP13 | 0 | 217 | 0 | 0 | 23 / 21 | 5 / 5 | 351 s |
| PRIME 4 JC11 | 0 | 217 | 0 | 0 | 30 / 21 | 5 / 5 | 442 s |
| SC LIVE 4 JP21 | 0 | 203 | 0 | 0 | 35 / 21 | 5 / 5 | 461 s |
| SYSTEM ONE RMZ2 | 0 | 200 | 0 | 0 | 27 / 21 | 5 / 5 | 402 s |
| PRIME 4 G2 JP24 | 0 | 200 | 0 | 0 | 27 / 21 | 5 / 5 | 687 s |

Every gate: `systemd-analyze verify` clean; 5.4.0.4 is offered `v5.4.0.4-r2` and installs it; the installed r2 is not offered again; unsigned, bad-signature, edited-list, tampered-image and old-list-under-new-tag releases are refused and the signed next version is offered after them; power cut and second boot clean.

### 7.4 Artifacts SHA-256 (`v5.4.0.4-r2`, 20 artifacts + `RELEASE-TAG.txt`)

| Artifact | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `6a5453c029187b53f1b6008b24ea26a3206c7829911e7cbb218d003776122454` |
| `PRIME2-5.4.0.4-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `6a5453c029187b53f1b6008b24ea26a3206c7829911e7cbb218d003776122454` |
| `PRIME4-5.4.0.4-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `6a5453c029187b53f1b6008b24ea26a3206c7829911e7cbb218d003776122454` |
| `PRIMEGO-5.4.0.4-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `dd1d9c8abe37858dcd767ae79e87bbfd76972966f7f9c3869adfa34a6d948b50` |
| `SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `dd1d9c8abe37858dcd767ae79e87bbfd76972966f7f9c3869adfa34a6d948b50` |
| `SC5000M-5.4.0.4-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `dd1d9c8abe37858dcd767ae79e87bbfd76972966f7f9c3869adfa34a6d948b50` |
| `SC6000-5.4.0.4-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `069fbaca74117387b02d764124c05e8e2b01c2f11e2ad53c12bd2aeb19ad6f61` |
| `SC6000M-5.4.0.4-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `069fbaca74117387b02d764124c05e8e2b01c2f11e2ad53c12bd2aeb19ad6f61` |
| `MIXSTREAMPROGO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `9bfea6531f9f949dd0784b85f1765757fea3f07f6e480bc2d76088800b2131c7` |
| `MIXSTREAMPROPLUS-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `a23e46d69a47ca2c031b92b22c2b1420cfd57e81280f7d3987dbfd512c49a8e3` |
| `PRIME4G2-5.4.0.4-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `97d024f8100a155f948b4709bf15f64da42875ce3583d8a5df9e70a728c90808` |
| `PRIME4PLUS-5.4.0.4-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `5a7930fa8abba2a9dc53983de5710e257ee52d951f764e3d345069af4a233ca7` |
| `PRIMEGOPLUS-5.4.0.4-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `a8264c6856908f66f12954347ae7c578f472a7cf7c14489b940cf6a866959757` |
| `SCLIVE2-5.4.0.4-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `f710c2c53f5cbb6d7cb425e5514a512f0939ecd9d83110a7cf9b215341dadc83` |
| `SCLIVE4-5.4.0.4-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `50d2b58ac5de27dc6301accf2c3c2c7fb16fc65c4db8bf59f33aaa125c7fc8b6` |
| `SYSTEMONE-5.4.0.4-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `f4cf087d4e6c3ade8c99327614d64d08b323c74ca393ad852b42b994af245cb6` |
| `EngineX-Installer-5.4.0.4-linux-amd64.tar.gz` | `ab3380099983dcd97dcf3110aac58e2936cbb89259e329121390cfdb9d72eec9` |
| `EngineX-Installer-5.4.0.4-macos-amd64.zip` | `3e1133eef4fe55257edbddb63379c6b4c4102153f63899404a362a4cdb721d4e` |
| `EngineX-Installer-5.4.0.4-macos-arm64.zip` | `db134d686df5955f9f68adcfbd3eeb52f4d585842b5fb7585555d12c08648abc` |
| `EngineX-Installer-5.4.0.4-windows-amd64.zip` | `bce56f63267ba1a21001911f89eb3e9c2869ca097c72508427bed253116ae96c` |
| `RELEASE-TAG.txt` | `9ca43a10e4a38509d338477d8e6f637fecac30acff7f34d11a7c62696ebe3319` |

### 7.5 Real-deck impact

No deck run before publication. Owed, each row's own deck step: 750 / 769 (rekordbox stick: hot cues and overview on the first load), 748 / 749 (SSH password; one host-key warning on Gen-2), 752 (Gen-2 Factory Reset), 754 (Bluetooth X), 755-757 (crash log after a SEGV and a power cut), 702 (DVS on PRIME 4 / 4+ turntables), 763 (boot film), 765 (LINE switch), 766 / 771 (deck header and 4-deck text at 110 %), 767 (language switch), 770 (six PX modes on JP21), 772-774 (DJM-450 with a stick inserted), 775 (About reveal), 776 (screen saver at 90 %), 779 (loud streamed track), 780 (folder after a cold boot), 781 (Reverb held at 100 %).

### 7.6 Regression checklist walk

Rows 285, 702 and 746-781 walked on the code of the build commit; every named automated test passed (section 7.2), with one expected skip (`TestRedactionPreChecksChangeNothingOnARealJournal_451` needs `ENGINEX_LOG_FIXTURE`, as row 756 says). Rows 772-774 (DJM-450 Mod, Mod scope and environment): race of `pkg/mods`, `docs/mods/src/usb-4ch-mixer` and `docs/mods/src/helper` ok at `d4c212fea`, and that code is unchanged up to the build commit; row 285: `build_official_mods.py --check` and `docs/mods/test_mods.py` at `1b6984636` (`docs/mods` and `tools/mods` unchanged since) plus the start smoke of every Mod with a helper on SC LIVE 4 and SYSTEM ONE; rows 775 and 776: the real-Engine probes at `a70ffefa2` (QR 35 / 35, screen saver at 90 % and 110 %), on the same pack code; rows 777-779 by the Go races above; row 780 by `test_ui_mod.py` and the JC11 folder repro; row 781 by `test_reverb_time`, `test_stems_feature.c` and the Beat FX sandbox on the build commit's code. Rows whose own sandbox runs were the lanes' (751 stems route check, 752 reset sandbox, 754 jog / LED sandboxes, 755-757 crash-log and log-copy sandboxes, 759 / 760 / 765 / 767 doc-shots probes, 763 boot-view probe) passed in the lanes and their reviews and were not rerun on the final tree. Every `[NO AUTOMATED TEST]` deck step is owed (7.5). The rest of the checklist is covered by the full suites above and the six gates. No existing row or test was removed or weakened; one test was changed as a fix of a racy test (`TestTrackGainBackfillWaitsForTheDecksAndCanBeStopped`, reviewed).

### 7.7 Issues

Replied on 2026-12-21 (01:25-01:26 UTC) after publication, each reply naming `v5.4.0.4-r2` and how to update:
- Fixed in r2 and closed: #501 (4-deck text), #502 (PX on SC LIVE 4), #503 (tap to preview), #506 (DVS on the all-in-ones and the LINE switch), #508 (folders in Standard), #510 (screen saver), #497 (notices; the reporter had confirmed the switch works), #494 (SSH password on first-generation units).
- Already closed when the fix reached `main`, reply only: #339 (Bluetooth X), #463 (EQ/Stems badges switch), #333 (DVS).
- Kept open: #509 (part 2, the Reverb crackle, is fixed in r2; part 1, choosing the Beat FX list, is for the next update) and #451 (crash logs are in r2; Beatport Stems waits for the log asked for on 2026-12-20).
- Not commented: #504 (r2 only prunes old readings; the request, readings on the library drive, is for the next update) and #51 (the maintainer's own feature issue; r2 has only the Pro DJ Link stop-race fix).

## 8. Re-release `v5.4.0.4-r3`

- **Published**: 2026-12-21 18:31:47 UTC on the maintainer's approval, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4-r3>, titled "EngineX OS 5.4.0.4 r3", Latest; tag `v5.4.0.4-r3` = build commit `ead23b119b5588d875d3c1591b333c10b878e51c`. Checked after the upload: 23 assets, every asset digest equal to `SHA256SUMS.txt` (and to the two signature files' own SHA-256); the downloaded `SHA256SUMS.txt`, `SHA256SUMS.txt.sig` and `RELEASE-TAG.txt` byte-identical to the build; `enginex-sign --verify --tag v5.4.0.4-r3` exit 0, and the same list under the tag `v5.4.0.5` refused (exit 1). `v5.4.0.4` (tag unchanged, `b0f3aa74d`) got the same 23 files with `--clobber` (same checks, all equal), a note at the top of its notes and is not Latest; `v5.4.0.4-r2` is unchanged. `releases/latest` = `v5.4.0.4-r3`; the 20 README download links answer 200.
- **Why**: the maintainer approved r3 on 2026-12-21 (about 15:05 UTC) to ship the fixes that followed r2: #502 (r2's PX effects were silent on SC LIVE 4), #512, #451 part 2 / #513, #500, #509 part 1, #504, #505, #507, perf wave 2, the Deck language live switch and #516.
- **Release tag**: `v5.4.0.4-r3` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.4`; a deck on `v5.4.0.4` or `v5.4.0.4-r2` sees `v5.4.0.4-r3` as newer, is not offered it again once installed, and still sees the next version).
- **Build commit**: `ead23b119b5588d875d3c1591b333c10b878e51c` (`origin/release/5404-r3` when built, checked with `git ls-remote`), `git archive` into a fresh directory, `RELEASE_TAG=v5.4.0.4-r3` inside the remote build script right before `build-release.sh 5.4.0.4 … none …`, then `build-installer.sh` and `sign-release.sh`.
- **Rollback point**: `v5.4.0.4-r2`, build commit `3ff234030b283d9935c0bc62ec7e424032ba1645` (its Release and tag are unchanged).
- **Not in r3**: #511 / #493 (no license bypass, decision 115; the parked Output EQ patch was not applied); #451 part 1 (Beatport Stems on 64-bit, the reporter's new log is still being analysed); PR #357.

### 8.1 Scope

Every r3 change has its own line in section 1 (rows marked "r3:"), with the files, checklist rows and commits: #502 PX bands (row 782), #512 Windows rekordbox NFS (783), #451 part 2 / #513 stock Stems on Official (784), #500 Mixstream Touch FX (785), #509 part 1 Beat FX list (786), #504 loudness on the drive (787), #505 Traktor ID3 import (788), #507 Stems quality and the re-analyse wait (789-790), perf wave 2 (791-793, the armhf hook rebuilt in `00c0d2242`), the Deck language live switch (`ff1d70bd8`), #516 installer re-prompt (794).

### 8.2 Verification

All on ARM build hosts, on the build commit's code (`ead23b119`; local main's verified 28 commits, `0393cfca0` #516 and its checklist row):
- Go: gofmt empty, `go vet ./...` clean; the full race run 70 packages ok, one failure `pkg/bridge::TestMountLeavesWhatDoesNotFitToTheJob` (`next_test.go:837`, the load-dependent flake already listed after r2): alone 10 of 10 on the r2 base `b5e1cf5ac` and 10 of 10 on the build commit, interleaved, plus 3 of 3 right after the run; `pkg/bridge` has no change between the two. A second full `pkg/webui` race run on another host: ok, no failed test. `cmd/enginex-installer` race with `-v`: 298 PASS (#516; fail-before of its new test on `c8ca7b4b5`).
- Python: `test_ui_mod.py` 724 OK (2 skipped); `unittest discover -s tools/az01-packer` 1437 OK (11 skipped), no failure; `tools/stems` OK; `tools/ui-mod` discover OK; checklist shape, docs labels and docs audit OK with row 794.
- C and sandbox suites: rootfs overlay (both 32-bit hooks byte-identical to fresh builds); DSP smooth plain, ASan/UBSan and TSan; AZ04 hook on both stock AZ04 Engines; edisksd (`--mounts`, `--media-ro`); rekordbox stage (native, armhf); boot safety; bootvid and QML cache native and armhf; Color FX armhf and aarch64; RT budget and callback native and armhf with selftests; 5.4.0 fixtures; `test_stems_feature.c` against the three 32-bit 5.4.0 Engines; both bootstraps (SC LIVE 4 with the PRIME 4+ rootfs, AZ04); `test_gen2_img`; Gen-2 SSH host key (SC LIVE 4, SYSTEM ONE) and Gen-1 SSH password sandboxes; gate guards; hook feature coverage; board lists; DVS RT, decoder and daemon IPC (no daemon left); boot animation and splash tools; r3's own: `test_mixstream_hook.c` armhf on the 5.4.0 Gen-1 and SC LIVE 4 Engines, `test_hook_features.c` armhf, `test_rest_hidden_waveforms.c` armhf and aarch64, `test_link_socket.c` ASan/UBSan, `test_fx_selector.sh` (all modes, incl. `test_px_phase_bands.c` armhf).
- Gate probe fix after the build (test-only, never shipped): the first gate run failed one check on JP21 and JP24, "new: real Engine screenshot captured". r3's still screen draws no frame of its own (hidden spinners and the hidden BusyIndicator no longer animate, rows 791-792), so the probe's next step, a whole-tree walk of about 23 s, ran before the frame that serves its `grabToImage`, and the screenshot came one walk after the gate's look at 90 s (r3 105-107 s; the r2 code on the same host 87 s; `report()` itself at 59 s on r3 and 61 s on r2, with the screen-rest switch on or off). Stock 5.4.0 and the packs never call `grabToImage`. `ea0049094` makes the probe hold its next step until its grab is saved (up to 10 ticks), with a regression test that fails on the previous probe; the gate's checks are unchanged. All six gates were then run again on the unchanged images.

Build (2026-12-21 15:32-15:44 UTC, 693 s, exit 0): `IMAGES_OK`, `INSTALLERS_OK`, `SIGN_VERIFY_OK`, `sha256sum -c` all OK, 21 manifest lines, `RELEASE-TAG.txt` = `v5.4.0.4-r3`; `SHA256SUMS.txt` `595f5f9f2a9fd13c2b15e9d4599d7c7b8982c6971ec9cf8af64c456195ca5a65`, `SHA256SUMS.txt.sig` `b4e60cfee488de8401a83004d767e9f4e037de9b415ebb45835190a47d7e41bd`. GitHub's `lkl/linux.git` stalled from the build host during the first attempt (an idle connection, no bytes for 8 minutes), so the pinned LKL commit `d0f76a77e8c2ca68bd7d96190b8da09040eab072` (`build_lklfuse.sh` `LKL_REF`) was fetched on another ARM build host, its `.git` copied over with a sha256 check, checked out clean and placed at `prototypes/hfs-lkl/.build/src/lkl-linux` in the fresh archive tree, the prefetched-source path `build-release.sh` supports; everything else, `lklfuse` included, was built from source as usual (`prototypes/hfs-lkl` is unchanged since r2).
Image checks: JP07 / JP13 / JC11 unpack `"verified": true`, `version.txt` 5.4.0.4, release tag `v5.4.0.4-r3`, shipped armhf hook = committed `7cad98a08c2fec3c62591d485ed114ede3c694b01dc32e107d509b5018299bb8`, bootvid present; one sha256 per Gen-1 group; Gen-2 SC LIVE 4 / PRIME 4+ / PRIME 4 G2 / SYSTEM ONE: header, payload sha256, version, tag, bootvid, opening clip; the armhf bundles carry the committed hook and the AZ04 bundles the hook a fresh native build of the same tree gives (`116ac0397c3fb33b4830b160f4f7db2accf0b6205dfafbd21d3a2c9b88bd4637`); splash decodes of SC5000, SC6000, PRIME4 and the Gen-2 `SplashScreen.png` = `91d69b8e…` (= `docs/assets/boot-splash-enginex.png`), SYSTEM ONE portrait `0a8dd941…`, upright, `5.4.0.4`.

### 8.3 Upgrade gates (`v5.4.0.4` r2 images → `v5.4.0.4-r3`)

Old images: the lab's `release-5.4.0.4` (the r2 build, equal to the public `v5.4.0.4` and `v5.4.0.4-r2` assets); `GATE_RELEASE_TAG=v5.4.0.4-r3`, `GATE_DEEMIXD_LAZY=1`. New images: the build's, unchanged. Gate tree: a fresh `git archive` of `ea0049094` (the build commit's tree plus the r3 docs and the gate probe fix of 8.2; no shipped file differs). The first run on the build commit's own tree (2026-12-21 15:45-16:32 UTC) had 0 FAIL on JP07, JP13, JC11 and RMZ2 with the same counts, and one FAIL each on JP21 and JP24, the probe's screenshot timing (8.2).

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC LIVE 4 JP21 | 0 | 203 | 0 | 0 | 35 / 21 | 5 / 5 | 450 s |
| PRIME 4 G2 JP24 | 0 | 200 | 0 | 0 | 27 / 21 | 5 / 5 | 471 s |
| SC5000 JP07 | 0 | 217 | 0 | 0 | 23 / 21 | 5 / 5 | 353 s |
| SC6000 JP13 | 0 | 217 | 0 | 0 | 23 / 21 | 5 / 5 | 349 s |
| PRIME 4 JC11 | 0 | 217 | 0 | 0 | 30 / 21 | 5 / 5 | 442 s |
| SYSTEM ONE RMZ2 | 0 | 200 | 0 | 0 | 27 / 21 | 5 / 5 | 401 s |

Every gate: `systemd-analyze verify` clean; the r2 image is offered `v5.4.0.4-r3` and installs it; the installed r3 is not offered again; unsigned, bad-signature, edited-list, tampered-image and old-list-under-new-tag releases are refused and the signed next version is offered after them; power cut and second boot clean.

### 8.4 Artifacts SHA-256 (`v5.4.0.4-r3`, 20 artifacts + `RELEASE-TAG.txt`)

| Artifact | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `a96aedae0729a4a3b0ff457cc354a97932b7e92f27e65753a27b1053970f6afe` |
| `PRIME2-5.4.0.4-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `a96aedae0729a4a3b0ff457cc354a97932b7e92f27e65753a27b1053970f6afe` |
| `PRIME4-5.4.0.4-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `a96aedae0729a4a3b0ff457cc354a97932b7e92f27e65753a27b1053970f6afe` |
| `PRIMEGO-5.4.0.4-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `00df7c52675b15c7e05f53c39a10af7244d998eea29a12cf41ebc50606335b66` |
| `SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `00df7c52675b15c7e05f53c39a10af7244d998eea29a12cf41ebc50606335b66` |
| `SC5000M-5.4.0.4-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `00df7c52675b15c7e05f53c39a10af7244d998eea29a12cf41ebc50606335b66` |
| `SC6000-5.4.0.4-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `0d106c54274481ec3351e32e9aaab31ef6388cfa1351f81cc69a3f0933240c65` |
| `SC6000M-5.4.0.4-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `0d106c54274481ec3351e32e9aaab31ef6388cfa1351f81cc69a3f0933240c65` |
| `MIXSTREAMPROGO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `1cc777b0e4b34b4c97ac6c75a4d9fce0afcee3c14c71073bc3e3c4bcbe234969` |
| `MIXSTREAMPROPLUS-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `ad54c46a9b531e54ce14b42a86f50da2e1b40cc44b94400d2a89279ce1bca64f` |
| `PRIME4G2-5.4.0.4-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `af1fbabde4836b46744bf77fe322f5e0aa140f0f8f29313b121323879be160ba` |
| `PRIME4PLUS-5.4.0.4-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `bf4a6d02ec581cb23cd23b72f4d845f2a0fb7cb0b922b5e0a3e16ac135ff47fa` |
| `PRIMEGOPLUS-5.4.0.4-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `395d945ae7b11849174711de167f3f38569c157ace3b81397aa5853296a817a9` |
| `SCLIVE2-5.4.0.4-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `a54e1e05d218684eec202638f71a29970de8aecf1566c86f7a12b4586053d01b` |
| `SCLIVE4-5.4.0.4-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `48eded0f75555745f92255141f8cda70507747c7bb92555337a77f6633315702` |
| `SYSTEMONE-5.4.0.4-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `9ec2bb5f33f049f80331891fbe9ff21b6746929d71845c31f58517935e006607` |
| `EngineX-Installer-5.4.0.4-linux-amd64.tar.gz` | `7d998239c3e791681d81d3e5bea08709a8a2b5569da83a1240b5d36298ad1b6d` |
| `EngineX-Installer-5.4.0.4-macos-amd64.zip` | `9b6fffdf3879f43628f057101dbe751796c513935dd3dfcebc7b331252e96ab5` |
| `EngineX-Installer-5.4.0.4-macos-arm64.zip` | `aa64f021c8d18fc92192b1b968d1814c7fed9e1778a6453a602f19e2e157a893` |
| `EngineX-Installer-5.4.0.4-windows-amd64.zip` | `e8d2755881f4253eec0dead02082a17fc2ecfe2ebaf02dfcee9af5441e9e6c57` |
| `RELEASE-TAG.txt` | `c112558a741641e20371dd27c3706b2b872f91136f154453d8c6be3a7105f7cb` |

### 8.5 Real-deck impact and regression checklist walk

No deck run before publication. Owed, each row's own deck step: 782 (every PX effect heard on a SC LIVE 4 / PRIME GO with Wet/Dry up), 783 (gap 69: a Windows PC with rekordbox 7.3.0 and tracks on `C:` and another drive), 784 (gap 70: a stock streaming row and a real TIDAL row on a deck that renders Stems itself), 785 (gap 71: the 10 Touch FX on Mixstream Pro Go / Pro+), 786 (gap 72: hidden Beat FX skipped by FX SELECT and the touch list), 787 (a second deck takes the card's readings), 788 (a Traktor-prepared MP3 imported and loaded), 789-790 (gaps 75-76: a real `htdemucs_ft` render; Analyze Again on a large library), 791-793 (gaps 77-79: spinners, the resting screen and Control Center pages on a deck's GPU), 794 (a first Gen-2 install with an extra Enter).

Regression checklist walk on the build commit's code, rows 782-794 (the rows added since r2) plus every automated row through the full suites and the six gates:
- 782: `test_px_phase_bands.c` armhf inside `test_fx_selector.sh` (all modes, exit 0), `test_flanger_scope.c` in the same script; the lane's real-Engine JP21 panel sandbox was not rerun.
- 783, 787, 788, 789, 794: the named Go tests are in packages that passed the full race run (`pkg/prolink`, `pkg/webui` twice, `pkg/analyzer`, `pkg/traktor`, `pkg/offsetengine`, `pkg/enginedb`, `internal/stems`, `internal/stemsproc`, `cmd/enginex-relay`, `cmd/enginex-installer`); 794 also alone with `-v` (`TestConfirmStockBaseRepromptsBlankAndSeparatesErrors`, `TestStockBaseOK`, `TestFirstInstallStopsOnAStockBaseBelow540`) and its fail-before on `c8ca7b4b5`.
- 784, 786, 791, 792, 793: `test_ui_mod.py` 724 OK (`PrimeGoSwipeStemsTest`, `BeatFxHideTest`, `HiddenSpinnersRestTest`, `PerfWave2RestHiddenTest`, `PerfWave2LazyControlCenterRowsTest`), the `pkg/webui` tests, and `test_rest_hidden_waveforms.c` armhf and aarch64.
- 785: `test_hook_features.c` armhf, `test_mixstream_hook.c` armhf against the 5.4.0 Gen-1 and SC LIVE 4 Engines, `test_stems_feature.c` against the three 32-bit Engines, RT budget and callback native and armhf with selftests; the lane's real-Engine NH10 / NH08S Touch FX probes were not rerun.
- 789-790: `tools/stems` (numpy) OK, `test_stems_deck_list_qml.py` and `test_stems_prepare507_qml.py` in the `tools/az01-packer` discover (1437 OK).
- Rows whose own sandbox runs were the lanes' (782 JP21 panel, 785 Touch FX picker, 786 `fx-led-sandbox.sh`, 792-793 real-Engine rest and Control Center probes) passed in the lanes and their reviews and were not rerun on the final tree. No existing row or test was removed or weakened; one test was added for the gate probe (`test_gate_probe_waits_for_its_screenshot_grab_before_the_next_step`).

### 8.6 Issues

Commented after publication (2026-12-21): #502, #512, #500, #509, #504, #505 and #507 closed as done; #513 left open until the reporter confirms Stems on a Mixstream Pro Go; #516 (already closed) told the installer now asks again.

## 9. Re-release `v5.4.0.4-r4`

- **Published**: 2026-12-22 20:20:13 UTC on the maintainer's approval, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4-r4>, titled "EngineX OS 5.4.0.4 r4", Latest; tag `v5.4.0.4-r4` = build commit `21240f542e039fc5c746bf68b84ff807300a0049`. Checked after the upload: 23 assets, every asset digest equal to `SHA256SUMS.txt` (and to the two signature files' own SHA-256); the downloaded `SHA256SUMS.txt`, `SHA256SUMS.txt.sig` and `RELEASE-TAG.txt` byte-identical to the build; `enginex-sign --verify --tag v5.4.0.4-r4` exit 0, and the same list under the tag `v5.4.0.5` refused (exit 1). `v5.4.0.4` (tag unchanged, `b0f3aa74d`) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.4-r2` and `v5.4.0.4-r3` are unchanged.
- **Why**: the maintainer approved r4 on 2026-12-22 (19:27 UTC) to ship everything reported since r3: Engine restarted when the DJ switched USB drives (`#336`, `#499`; ours, since `v5.4.0.3-r5`), rekordbox tracks were analysed again, linked players lagged, Stems on official streaming rows, settings on - / + controls, and the open issues of the tracker.
- **Release tag**: `v5.4.0.4-r4` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.4`; a deck on `v5.4.0.4`, r2 or r3 sees `v5.4.0.4-r4` as newer, is not offered it again once installed, and still sees the next version).
- **Build commit**: `21240f542e039fc5c746bf68b84ff807300a0049`, a fresh worktree of the commit, `RELEASE_TAG=v5.4.0.4-r4` right before `build-release.sh 5.4.0.4 ... none ...`, then `build-installer.sh`; signed after the gates with `sign-release.sh`. The commits after it on `main` change only documents, screenshots and test tools.
- **Rollback point**: `v5.4.0.4-r3`, build commit `ead23b119b5588d875d3c1591b333c10b878e51c` (its Release and tag are unchanged).
- **Not in r4**: `#530` Practice Mode (three corrections proposed to its author) and `#517` Automix (runs in the real Engine; the source of its helper is asked for) are Mods and need no release; `#295` AUX or MIC in the PRIME GO's headphones is not possible in software; `#482` was declined by the maintainer.

### 9.1 Scope

Every r4 change has its own line in section 1 (rows marked "r4:"), with the files, checklist rows (795-1005) and evidence. The main ones: the browser's lists keep their models as in stock, and every other screen and hook that read something already gone (859-990); rekordbox tracks are never analysed again, on the player and on linked players (902-957); a shadow lane follows the linked deck by that deck's own line (`#49`); Stems on the DJ's own TIDAL and the other official rows (`#513`, `#451`); settings are tap buttons again (853-854); EngineX's own Output EQ, Mic FX and Stems FX Pads (`#511`, `#493`: 796-797, 849-852, 980-983, 1005); PX effects follow Beats, Feedback and Frequency (`#342`: 984-986); DVS (`#333`, `#506`); about 100 MB of locked memory given back (992-994).

### 9.2 Verification

All on ARM build hosts.
- Go, JavaScript, shell and Python suites: 195 parts on the final code, Go with race detection: 4,667 Go / JavaScript / shell tests and 1,906 Python tests passed. One timing test failed on a host that ran three other suites at the same time: `TestAnalyzerExpiredDeadlineIs408EveryTime` got 500 instead of 408 for one of 240 requests with a deadline of a millisecond; alone it passes 25 of 25. The cause (a deadline that ends between two steps of one library query, in `v5.4.0.4-r3` as well) has no effect on a deck, where any answer but 200 hands the track to Engine; it is left for the next version.
- C tests: the whole list, 247 parts, no failure, on `93b86bbd2`; the one hook change after it (Live Stems without key lock on the 64-bit models, three preprocessor lines, no byte of the 32-bit hook) with its own test plain, with ASan/UBSan and with TSan, and against the old code, which fails it.
- Two linked players in the real Engine, alone on the host: every load within its limits and no analysis on the receiving player; the shadow lane within 0.5 ms of the deck at normal speed and at +4 %, within 1 ms at +50 %; play, pause, seeks, hot cue, beat jump, loops, roll, reverse, Censor, nudge, pitch and scratch: PASS.
- Browse storm (a DJ in a hurry, three USB drives plugged, ejected and pulled at any moment, freed memory poisoned): SC5000 280 actions, SC LIVE 4 250, PRIME 4 G2 223, no crash and no hang.
- Stems FX Pads and Live Stems in the real Engine with the sound card recorded: SC5000, PRIME 4, SC LIVE 4; Live Stems also on PRIME 4 G2.
- Image checks on the final set: 21 manifest lines, one sha256 per first-generation group, JP07 / JP13 / JC11 unpack `"verified": true`, version, release tag, hook and splash; all eight second-generation packages: header, payload sha256, version, tag, opening clip; the 32-bit hook is the committed one, the 64-bit one equals a fresh build of the same tree. No EngineX SSH key is in an image (the gates check it).

### 9.3 Upgrade gates (`v5.4.0.4-r3` images -> `v5.4.0.4-r4`)

Old images: the public `v5.4.0.4-r3` assets; `GATE_RELEASE_TAG=v5.4.0.4-r4`, `GATE_DEEMIXD_LAZY=1`. New images: the published set. One patch more than r3 on every model: the start order of the Link clock connection (`#360`).

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 360 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 365 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 31 / 21 | 5 / 5 | 462 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 486 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 33 / 21 | 5 / 5 | 472 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 495 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 402 s |

### 9.4 Artifacts SHA-256 (`v5.4.0.4-r4`, 20 artifacts + `RELEASE-TAG.txt`)

| Artifact | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `3dc01f086f7df2617a6304d84f234a82a50c2ba823254f7593256b376fbc5008` |
| `MIXSTREAMPROGO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `5b4eb2c84b1035fd4768dadae932c5b27f876ea9f464f317a5ac790812859422` |
| `MIXSTREAMPROPLUS-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `36c694f1ee6f12380b454465234b406d7f8171ef717435f49afbed37c4febdd3` |
| `PRIME2-5.4.0.4-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `3dc01f086f7df2617a6304d84f234a82a50c2ba823254f7593256b376fbc5008` |
| `PRIME4-5.4.0.4-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `3dc01f086f7df2617a6304d84f234a82a50c2ba823254f7593256b376fbc5008` |
| `PRIME4G2-5.4.0.4-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `31908a88a7cd1323785f54e98e35f21f68fd0931f1b1692034be9e5a16cefa77` |
| `PRIME4PLUS-5.4.0.4-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `9f19427ac8b5d365dc83e5be7f40463162a8b89ab6080c212c6c208d3d5d18bf` |
| `PRIMEGO-5.4.0.4-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `43b6e23cec40b9292bc85dbfd2344f31c3e8d52132b6b62ce08616234b3f2dba` |
| `PRIMEGOPLUS-5.4.0.4-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `1069c432b7f0702a7b650a9420e4974d9347133587e1dcae8b3b258ca383e16b` |
| `SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `43b6e23cec40b9292bc85dbfd2344f31c3e8d52132b6b62ce08616234b3f2dba` |
| `SC5000M-5.4.0.4-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `43b6e23cec40b9292bc85dbfd2344f31c3e8d52132b6b62ce08616234b3f2dba` |
| `SC6000-5.4.0.4-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `f16e3ff1636e82ee1d6c6ab6c0c01a2fbfbfc1ee4c52abbfcb1223a9e141b05d` |
| `SC6000M-5.4.0.4-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `f16e3ff1636e82ee1d6c6ab6c0c01a2fbfbfc1ee4c52abbfcb1223a9e141b05d` |
| `SCLIVE2-5.4.0.4-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `12f8a80a1c60b10e5c4c6eeea0c661299eecdf89d505ce542c5327ff563f94c9` |
| `SCLIVE4-5.4.0.4-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `0eb46842ff6c93ea1719f74fdd485504ab067f84aab4393b5a943fb49ea97c30` |
| `SYSTEMONE-5.4.0.4-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `d47228790a457cfed70a46c3c0c358b9059b4c60a4a11207b9cb5fca63f8417f` |
| `EngineX-Installer-5.4.0.4-linux-amd64.tar.gz` | `56602706b7ec1ac2717c8d3474c045e233ee318889714af5e29cd59aa1dcf2c9` |
| `EngineX-Installer-5.4.0.4-macos-amd64.zip` | `44335669a55173c8b76079dfa148b287b57172c8dd8ef96da74b1208f671b4ee` |
| `EngineX-Installer-5.4.0.4-macos-arm64.zip` | `c55ac61281cbf5e75345c2ef0907f72fb0e1fe8c6f6682be1eabd383321caf97` |
| `EngineX-Installer-5.4.0.4-windows-amd64.zip` | `2c3c3cf80be9620c3aaf3e05867692a8b0aa6ef0448916ba2e1189ec1fa4aa37` |
| `RELEASE-TAG.txt` | `13b29e04184fb0d19d077102532ee8ce1ff39a60e73a8d2c3eef39c97b418633` |

### 9.5 Real-deck impact and regression checklist walk

No deck has run r4 before its release, and the release notes say so. Everything above is the real Engine software in sandboxes. Owed, each row's own deck step: rows 795-1005, first of all switching, ejecting and pulling USB drives after a Search filter (`#336`), a rekordbox stick on two linked players, shadow lanes on two real players, Stems on real TIDAL, SoundCloud, Apple Music and Amazon Music accounts, listening checks of Output EQ, Mic FX, Stems FX Pads and the PX effects, DVS with a real turntable, the Phono levels of Layer A / B Output, and an update from r3 on a 64-bit unit.

Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above. The 211 rows added since r3 (795-1005) cite 111 test and sandbox files; all exist, and `tools/dev/test_suites.py` fails on a test file that no suite runs. 11 of them have a step that only a deck can do (`[NO AUTOMATED TEST]`: 798, 799, 802-804, 814, 855, 856, 858, 926, 930). Rows 928 and 929 are checks of the gate and the bench themselves. No existing row or test was removed or weakened, except the four tests of the browser's own model clean-up, which went with that code (row 990 replaces it).

### 9.6 Issues

Commented after publication (2026-12-22). Closed as done: `#360`, `#361`, `#451`, `#493`, `#499`, `#511`, `#513`, `#514`, `#518`, `#531`; closed with a reason: `#295` (not possible in software on the PRIME GO), `#482` (a second player system next to EngineX is not taken on). Left open: `#517` and `#530`, two community Mods that wait for their authors. Pull request `#357` is closed by hand: it went in as one commit with its author, because its branch carries about 70 MB of package builds.

## 10. Re-release `v5.4.0.4-r5`

- **Published**: 2026-12-23 08:19:36 UTC on the maintainer's word, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.4-r5>, titled "EngineX OS 5.4.0.4 r5", Latest; tag `v5.4.0.4-r5` = commit `955aa9e09a8ce10644e9eb13054474c4fa839416`. Checked after the upload: 23 assets, every asset digest equal to `SHA256SUMS.txt` (and to the two signature files' own SHA-256); the downloaded `SHA256SUMS.txt`, `SHA256SUMS.txt.sig` and `RELEASE-TAG.txt` byte-identical to the build; `enginex-sign --verify --tag v5.4.0.4-r5` exit 0, and the same list under the tag `v5.4.0.5` refused (exit 1). `v5.4.0.4` (tag unchanged, `b0f3aa74d`) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.4-r2`, `-r3` and `-r4` are unchanged.
- **Why**: reports on r4 and r3 that came in on 2026-12-22 after r4 (20:16 to 21:04 UTC), all from one tester with a PRIME 4+: folders still open slowly after every start (`#508`, second cause), DVS never locks on a first-generation Traktor record since r4 (`#333`, ours), the Traktor import skips every real file (`#505`), and, added while r5 was being checked, DVS on CH3 of PRIME 4 / PRIME 4+ (`#333`, `#506`, 2026-12-23), a tester's list for Stems on TIDAL rows (`#513`) and the Stems computer on a Mac with Python from python.org (`#507`).
- **Release tag**: `v5.4.0.4-r5` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.4`; a deck on `v5.4.0.4`, r2, r3 or r4 sees `v5.4.0.4-r5` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: the 16 images from `2098e6eb474b459a1c1a7f60dfbc17c32a192c44`, a fresh worktree, `RELEASE_TAG=v5.4.0.4-r5` right before `build-release.sh 5.4.0.4 ... none ...`; the 4 installer packages after the gates from `955aa9e09a8ce10644e9eb13054474c4fa839416` (the tag), again a fresh worktree, with `build-installer.sh`. Between the two: `tools/stems/run-home-worker.sh` (`#507`, row 1018), its test, one corrected Go test (`955aa9e09`), the READMEs, the website and this record, none of which `build-release.sh` reads. Signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.4-r4`, build commit `21240f542e039fc5c746bf68b84ff807300a0049` (its Release and tag are unchanged).
- **Not in r5**: `#464` a direct 48 kHz output (not planned), `#517` Automix (waits for its author). `#530` Practice Mode 1.0.1 goes on the Mod Hub with this release; it is not part of an image.

### 10.1 Scope

Rows marked "r5:" in section 1, checklist rows 1006-1018: the folder list no longer waits for the internal memory (hook), the sign-in after a start leaves the browser alone (UI pack), the DVS decoder listens for every record for as long as it needs (`enginex-dvsd`), the Traktor reader takes real files and says what it cannot read, PRIME 4 and PRIME 4+ take two turntables, on CH3 and CH4 (the hook asks their mixer hardware to work as a computer's sound card and sorts the channels; the decks are 6 dB quieter meanwhile), a Stems pad takes its part out also where the Stems load slowly (32-bit), streamed rows show their Stems and what made them, an MP4 download gets its tags, the Stems computer fetches its models with a Python that has no certificates, the Web Console names the recognised record, a log names its release, model, Performance Mode and Mods, and a channel's level meter on PRIME 4 / PRIME 4+ gets its level again after LINE. A deadline that ends inside a library query answers 408 like any other (`0d71db147`). Everything else since r4 is tests: the ones GitHub runs pass there, fifteen shell checks that could not fail now can, and a test that slipped under load runs again by itself before it counts.

### 10.2 Verification

All on ARM build hosts, on the images' commit unless a line says otherwise.
- Complete suites (Go with race detection, JavaScript, shell, Python, C on 64-bit and 32-bit): 448 parts, 6,844 tests passed, 56 skipped (they need files or hardware the test host does not have), one failed: `TestAnotherPlayersOldRowIsFoundByItsName_513`, which gave the running server new folders and wrote a library the server had open; it fails on `v5.4.0.4-r4`'s code as well and passes 150 of 150 since `955aa9e09`. GitHub's own run of the same commit on x86 passes (run 51272446910), and of the installers' commit as well (run 51279780485). The parts that the last two commits touch, again on the installers' commit: the Stems computer's whole suite, the web server's tests that use drives and Stems (race detector), documents, website, checklist and suite lists.
- Folder list (`#508`): the real Engine with an internal memory that takes a realistic time to write, 632 tracks, JC11S, JP07 and JP24: first opening 33 / 37 / 39 s with r4, 5 / 10 / 6 s with r5; a damaged temporary list at the start is rebuilt. Checklist row 1006.
- DVS decoder (`#333`): 314 starts and record changes with 15 kinds of records, r4 218, r5 all; the real Engine with a first-generation Traktor record on JC11S, JC11 and JP24: at most 2 ms behind in scratches, speed error 0.002 % in steady play.
- DVS on CH3 and CH4 (`#333`, `#506`): `test_mixer_inputs.c` (64-bit, 32-bit, ASan/UBSan) and 17 deliberate breaks, each caught; `test_rt_callback.c` and `test_rt_budget.c` with the new path; the real Engine of JC11 and JC11S in `dvs-sandbox.sh` with a stand-in for the mixer hardware: Deck 3 on CH3, Deck 1 / 2 on either input, two records at once, Traktor, Serato and Pioneer records, DVS switched on and off while another deck plays (asked and answered in 21-24 ms, 81 and 137 ms without sound, no click, -6.02 dB, no sample louder than before), CUE, FX select lights; JP24 as before. The mixer hardware's own firmware in a simulator (private notes): the same start state in both ways, 1,834 single controls and 48 random combinations; what differed was the measuring (drift, a recording path driven too hard), and one real difference: a LINE channel switched off in the very moment of the change fades out in 1 s instead of 0.3 s.
- Stems of streamed tracks (`#513`): the TIDAL sandbox on JC11S, JP21 and JC11, 68 checks, no failure; before that also JP07 and JP24. Pads with a storage that answers 250 ms late: about one press in four late before, none of 79 now (JP21 and JP07, 32-bit).
- Stems computer (`#507`): `test_launcher_certificates.py` with the real start script, 9 failures on the old one; on a Mac, a Python without a list fails with the reported error and reaches both download servers with pip's list.
- Traktor import (`#505`): eight files of the reporter through the whole import.
- Button sweep: every button, knob and fader of nine models with the real controller files, stock and pack side by side.
- Image checks on the final set: 21 manifest lines, one sha256 per first-generation group, JP07 / JP13 / JC11 unpack `"verified": true`, version, release tag, hook and splash; all eight second-generation packages: header, payload sha256, version, tag, opening clip; the 32-bit hook is the committed one, the 64-bit one equals a fresh build of the same tree
- Start-up tests on official 5.4.0 systems: `test_sclive4_bootstrap.sh` on SC LIVE 4 and PRIME 4+ (18 checks, 33 patches) and on PRIME 4 G2 (8 checks, 28 patches): all pass

### 10.3 Upgrade gates (`v5.4.0.4-r4` images -> `v5.4.0.4-r5`)

Old images: the public `v5.4.0.4-r4` assets; `GATE_RELEASE_TAG=v5.4.0.4-r5`, `GATE_DEEMIXD_LAZY=1`. New images: the published set. No patch place was added or moved since r4, so the expected patch counts are the same; the build table names one more stock function (`ls_keep_fn`, the Stems reader's own "keep these pieces in memory"), which the hook calls only when the object's function table really holds it.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 356 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 359 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 31 / 21 | 5 / 5 | 451 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 474 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 33 / 21 | 5 / 5 | 480 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 480 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 420 s |

### 10.4 Artifacts SHA-256 (`v5.4.0.4-r5`, 20 artifacts + `RELEASE-TAG.txt`)

| Artifact | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `06b922f7178ac0f6b18350f42730e0bbfd397132a0995fb6eb6b36fdac6cb612` |
| `MIXSTREAMPROGO-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `d2a24af84b3e7a94615bfeba65fd76e363556787f39897bc203215bccec998b6` |
| `MIXSTREAMPROPLUS-5.4.0.4-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `10e3341546078fb9bc254e0144ad5de7064ba11c65a474068f7ab351f3a61b0e` |
| `PRIME2-5.4.0.4-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `06b922f7178ac0f6b18350f42730e0bbfd397132a0995fb6eb6b36fdac6cb612` |
| `PRIME4-5.4.0.4-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `06b922f7178ac0f6b18350f42730e0bbfd397132a0995fb6eb6b36fdac6cb612` |
| `PRIME4G2-5.4.0.4-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `7b0b548b21f8cef66ba30389b8d808a01efed0b3762eaa4f379180a517c04fad` |
| `PRIME4PLUS-5.4.0.4-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `3cf8a028e4975bcd1a4fd726f6486a77ea671d8435489ab5c768504ee3023358` |
| `PRIMEGO-5.4.0.4-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `3815e89b338722cec724016a6377035f867442106c7da57e95e9e8ee4a0653e9` |
| `PRIMEGOPLUS-5.4.0.4-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `609ddde09062c5f3346c0d4b9df16652dfc1698c2ed5b737d0b82b86eeaaeb09` |
| `SC5000-5.4.0.4-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `3815e89b338722cec724016a6377035f867442106c7da57e95e9e8ee4a0653e9` |
| `SC5000M-5.4.0.4-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `3815e89b338722cec724016a6377035f867442106c7da57e95e9e8ee4a0653e9` |
| `SC6000-5.4.0.4-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `867ca76eb4bd37c0f44db3b83861882e0bd72ab9de25e0bbf71bd9e1f3e583e3` |
| `SC6000M-5.4.0.4-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `867ca76eb4bd37c0f44db3b83861882e0bd72ab9de25e0bbf71bd9e1f3e583e3` |
| `SCLIVE2-5.4.0.4-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `c5527343bd5bab84016a6012ede41bf1c9d8e4b2ef98f6a1fbe1e5407d0c4f3b` |
| `SCLIVE4-5.4.0.4-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `f5201f1c748b0fa9f9af32dcf77e2e2c143cb2f874fba8ff46ddeb439b06ee5b` |
| `SYSTEMONE-5.4.0.4-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `04fe4d3e4fba8bd9e7e66102711992dee1937a79f9e85759429837cb46c587de` |
| `EngineX-Installer-5.4.0.4-linux-amd64.tar.gz` | `06369e3cbc20a297ec40151372e8e93af50aba67dabcdfd791526959fdc9f012` |
| `EngineX-Installer-5.4.0.4-macos-amd64.zip` | `e442726401a423c57b53eb73ba4e195c0a447e5e6cf6fc712fe3c10149d1864f` |
| `EngineX-Installer-5.4.0.4-macos-arm64.zip` | `4d67df3ef5c9819c9947690487eb0c85f124463830b2ad90f644a029beffdb98` |
| `EngineX-Installer-5.4.0.4-windows-amd64.zip` | `f779e738c7d5fd2ed32ea63c220ae698300f45202f41fa7b7325af1de3904d84` |
| `RELEASE-TAG.txt` | `276c3ea5772edca260a70a0a71685514b40ab55126888ea6f5bd8457308deecf` |

### 10.5 Real-deck impact and regression checklist walk

No deck has run r5 before its release, and the release notes say so. Owed, each row's own deck step: rows 1006-1017, first of all two turntables on a real PRIME 4 or PRIME 4+ (row 1017), and the first opening of a large folder after a restart on a real PRIME 4+. Reports on r4 so far: everything runs smoothly on a PRIME 4 G2 and a SYSTEM ONE (`#451`, 2026-12-22 23:34 UTC); DVS on CH4 with Deck 4 "absolutely flawlessly" on a PRIME 4 (`#506`, 2026-12-23 06:07 UTC); Analyze Again 2 to 5 seconds with two drives and High Stems from an M1 on a PRIME 4 (`#507`, 07:28 UTC).

Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above. Rows 1006-1018 cite test files and sandbox scripts that all exist and ran (`test_checklist_citations`). No existing row or test was removed or weakened. Changed tests: `test_the_sign_in_after_a_start...` replaces the value the old `#451` test had pinned wrongly (row 1007), the recorded turntable session of the DVS tests begins with a platter start (row 1008), and the Traktor test data is laid out like real files (row 1009).

Known limits of DVS on CH3 + CH4, found by an independent reading of the code after the build and named in the release notes: with `Send to Zone Out` on, Deck 4 is heard in the headphones only; Auto-Gain is squashed by the limiter; the decks come back 6 dB louder when DVS goes off, so MASTER has to be turned back first; a deck that follows a record stops until it has recognised it again when DVS changes on another deck; microphones and LINE are 6 dB louder in recordings. The fixes, and a few guards against rarer cases (a lost message, sound streams that open again), are for 5.4.0.5.

### 10.6 Issues

Commented after publication (2026-12-23): `#333`, `#391`, `#451`, `#464`, `#505`, `#506`, `#507`, `#508`, `#511`, `#513` (all closed before; the answers say what r5 brings and what no real unit has shown yet). Pull request `#532` closed as superseded by `e5ee7b0ad` and `8783d6349`. Left open: `#517` Automix (waits for its author) and `#530` Practice Mode (handled by the maintainer; its 1.0.1 is on the Mod Hub with this release).

## Appendix A. Regression checklist walk, per row

Evidence: Go packages (`go test -race`), Python suites, C tests (own build lines), shell tests, the five upgrade gates and the real-Engine renders, all on the final tree. PASS\* = passed, and the row also names a sandbox script not rerun on the final tree (named in Notes).

| Row | Status | Evidence in this run (final tree) | Notes |
| --- | --- | --- | --- |
| 1 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 2 | PASS | go:pkg/webui, py:test_ui_mod.py, test_shadow_master.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 3 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 4 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 5 | PASS* | py:test_ui_mod.py | doc-shots.sh probe: real-Engine render, not rerun on the final tree |
| 6 | PASS | test_az04_hook.c, test_stems_feature.c, test_rootfs_overlay.sh, go:pkg/providers, go:pkg/webui | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 7 | PASS | test_stems_feature.c, release-gate.sh (5 gates), test_rootfs_overlay.sh | gate (5.4.0.4) |
| 8 | PASS | build.sh, test_rootfs_overlay.sh | - |
| 9 | PASS | py:test_ui_mod.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 10 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 11 | PASS | py:test_ui_mod.py, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 12 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 13 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 14 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 15 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 16 | PASS | go:pkg/webui, py:test_ui_mod.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 17 | PASS | py:test_rootfs_audit.py, release-gate.sh (5 gates) | gate (5.4.0.4) |
| 18 | PASS* | py:test_data_bundle.py, py:test_az01_packer.py, release-gate.sh (5 gates), go:pkg/webui | gate (5.4.0.4); test_gen2_systemd_activate.sh: needs a real systemd container (podman --systemd); not run |
| 19 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | - |
| 20 | PASS | py:test_ui_mod.py, release-gate.sh (5 gates) | gate (5.4.0.4) |
| 21 | PASS* | go:pkg/webui, py:test_ui_mod.py, release-gate.sh (5 gates) | gate (5.4.0.4); doc-shots.sh probe: real-Engine render, not rerun on the final tree |
| 22 | PASS | py:test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 23 | PASS* | test_dsp_smooth.c, test_flanger_scope.c, test_pioneer_selector.c, release-workflow step 2 suites (all run on the final tree) | test_fx_selector_native.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree; validate_fx_selector.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; stale test name(s), gone before 5.4.0.4 (not removed by this release): test_master_golden.c |
| 24 | PASS* | test_mixstream_hook.c, test_sclive_aux.c, test_sclive4_bootstrap.sh, release-workflow step 2 suites (all run on the final tree) | mixstream-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; sclive-aux-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 25 | PASS | py:test_data_bundle.py, test_az04_hook.c, test_stems_feature.c, test_sclive4_bootstrap.sh, go:cmd/enginex-installer, release-workflow step 2 suites (all run on the final tree) | - |
| 26 | PASS | test_edisksd_hook.c, release-gate.sh (5 gates), test_rootfs_overlay.sh, go:pkg/rekordbox, go:pkg/enginedb, go:pkg/prolink, release-workflow step 2 suites (all run on the final tree) | gate (5.4.0.4) |
| 27 | PASS | go:pkg/mods, py:test_mods.py, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 28 | PASS* | py:test_fx_ms_ui.py, test_fx_ms.c, test_ms_lazy.c, test_ms_master_hook.c, test_px_off_golden.c, go:pkg/webui | test_fx_selector.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_fx_selector_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; stale test name(s), gone before 5.4.0.4 (not removed by this release): test_master_golden.c |
| 29 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 30 | PASS | py:test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.4) |
| 31 | PASS* | py:test_data_bundle.py, py:test_ui_mod.py, py:test_az01_packer.py, test_rootfs_overlay.sh, go:internal/cli, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | test_gen2_systemd_activate.sh: needs a real systemd container (podman --systemd); not run; test_timesync_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 32 | PASS | go:internal/testlibrary, py:test_ui_mod.py, release-gate.sh (5 gates), test_rootfs_overlay.sh, go:internal/testfixture | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 33 | PASS | py:test_ui_mod.py, test_boot_safety.sh, test_rootfs_overlay.sh, go:pkg/webui | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 34 | PASS | go:internal/audioheader, go:pkg/compat, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue178MP3OffsetClassesAndExistingLibraryResync |
| 35 | PASS | py:test_ui_mod.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 36 | PASS | test_stems_feature.c, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 37 | PASS* | go:pkg/mods, py:test_mods.py | + deck step (recorded when the row shipped; not repeated in this release); start.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_mods_chroot.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 38 | PASS | py:test_ui_mod.py, test_az04_hook.c, test_stems_feature.c, test_sclive4_bootstrap.sh | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 39 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 40 | PASS | py:test_fx_ms_ui.py, py:test_ui_mod.py, test_ms_master_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 41 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 42 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 43 | PASS* | go:pkg/mods, go:pkg/webui, py:test_ui_mod.py, go:docs/mods/src/dmx-studio | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 44 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 45 | PASS | go:pkg/webui, test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 46 | PASS | py:test_ui_mod.py, go:pkg/bridge, go:pkg/webui, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestHasPopulatedLibrary, TestLibraryStatusEndpointAndSkeletonRejection |
| 47 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 48 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 49 | PASS | release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestLargeLibraryGetsItsCuesLoopsAndGridOnTheNextMount, TestLargeLibraryResumesAndHealsAnOldStamp, TestLargeMountIncrementalSyncAddsNewTracksAndPlaylists_GL011 |
| 50 | PASS | py:test_ui_mod.py, release-gate.sh (5 gates), py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 51 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 52 | PASS | go:pkg/prolink, release-workflow step 2 suites (all run on the final tree) | - |
| 53 | PASS | go:pkg/webui, go:pkg/prolink, release-workflow step 2 suites (all run on the final tree) | - |
| 54 | PASS | go:pkg/prolink, go:pkg/webui, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 55 | PASS | go:pkg/webui, py:test_ui_mod.py | gate (5.4.0.4) |
| 56 | PASS | go:pkg/providers, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 57 | PASS | go:cmd/enginex-installer, go:pkg/webui, test_sclive4_bootstrap.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 58 | PASS | py:test_splash_tool.py, py:tools/splash, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 59 | PASS | go:pkg/deemixclient, release-workflow step 2 suites (all run on the final tree) | - |
| 60 | PASS | go:internal/stems, release-workflow step 2 suites (all run on the final tree) | - |
| 61 | PASS | go:internal/stems, go:cmd/enginex-relay, release-workflow step 2 suites (all run on the final tree) | - |
| 62 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | - |
| 63 | PASS | py:test_worker.py, py:tools/stems, release-workflow step 2 suites (all run on the final tree) | - |
| 64 | PASS | go:pkg/providers, release-workflow step 2 suites (all run on the final tree) | - |
| 65 | PASS | go:pkg/providers, release-workflow step 2 suites (all run on the final tree) | - |
| 66 | PASS | go:pkg/prolink, release-workflow step 2 suites (all run on the final tree) | - |
| 67 | PASS | go:internal/stems, go:pkg/webui, py:test_worker.py, release-workflow step 2 suites (all run on the final tree) | - |
| 68 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 69 | PASS | py:test_ui_mod.py, test_stems_feature.c, release-gate.sh (5 gates) | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 70 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 71 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 72 | PASS | go:pkg/enginedb, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 73 | PASS | go:pkg/enginedb, go:pkg/prolink, release-workflow step 2 suites (all run on the final tree) | - |
| 74 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | - |
| 75 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 76 | PASS | go:pkg/webui, go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 77 | PASS | go:pkg/webui, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 78 | PASS | go:pkg/webui, go:cmd/enginex-installer, release-workflow step 2 suites (all run on the final tree) | - |
| 79 | PASS | go:pkg/webui, py:test_data_bundle.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 80 | PASS | go:pkg/webui, go:pkg/prolink, release-workflow step 2 suites (all run on the final tree) | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 81 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 82 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all run on the final tree) | - |
| 83 | PASS | test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | - |
| 84 | PASS | py:test_data_bundle.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 85 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 86 | PASS | py:test_data_bundle.py, test_gen2_img.c | gate (5.4.0.4) |
| 87 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 88 | PASS | py:test_data_bundle.py, go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 89 | PASS | py:test_data_bundle.py, test_sclive4_bootstrap.sh | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 90 | PASS | test_edisksd_hook.c | - |
| 91 | PASS | test_az04_hook.c, test_mixstream_hook.c, test_stems_feature.c | - |
| 92 | PASS | py:test_data_bundle.py | - |
| 93 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 94 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 95 | PASS | test_gen2_img.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 96 | PASS | test_rootfs_overlay.sh | - |
| 97 | PASS | py:test_data_bundle.py, test_sclive4_bootstrap.sh | - |
| 98 | PASS | test_az04_hook.c | - |
| 99 | PASS | go:pkg/broadcast | - |
| 100 | PASS | go:pkg/broadcast, test_rootfs_overlay.sh | - |
| 101 | PASS | go:pkg/dbhealer | - |
| 102 | PASS | go:pkg/enginedb | - |
| 103 | PASS | go:pkg/webui | - |
| 104 | PASS | go:pkg/webui, test_rootfs_overlay.sh | - |
| 105 | PASS | test_edisksd_hook.c | - |
| 106 | PASS | test_edisksd_hook.c | - |
| 107 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 108 | PASS | test_edisksd_hook.c | - |
| 109 | PASS | go:pkg/enginedb, go:pkg/bridge | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestConvertAtMountAppliesQueuedEdits |
| 110 | PASS | test_edisksd_hook.c | - |
| 111 | PASS | go:pkg/enginedb | - |
| 112 | PASS | go:pkg/webui | - |
| 113 | PASS | go:pkg/webui | - |
| 114 | PASS | go:pkg/webui | - |
| 115 | PASS | go:pkg/webui | - |
| 116 | PASS | py:test_docs_audit.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 117 | PASS | py:test_docs_audit.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 118 | PASS | py:test_docs_audit.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 119 | PASS | py:test_docs_audit.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 120 | PASS | go:pkg/webui, go:internal/stems, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 121 | PASS | go:internal/stemsproc, go:internal/stemsproc/..., release-workflow step 2 suites (all run on the final tree) | - |
| 122 | PASS | go:internal/stems, go:pkg/webui, go:internal/stems/..., go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 123 | PASS | go:internal/stems, go:internal/stems/..., release-workflow step 2 suites (all run on the final tree) | - |
| 124 | PASS | go:internal/stems, go:internal/stems/..., release-workflow step 2 suites (all run on the final tree) | - |
| 125 | PASS | go:internal/stemsd, go:internal/stemsd/..., release-workflow step 2 suites (all run on the final tree) | - |
| 126 | PASS | go:internal/stems, go:internal/stems/..., release-workflow step 2 suites (all run on the final tree) | - |
| 127 | PASS | go:internal/stemsproc, go:internal/stemsproc/..., release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 128 | PASS | py:test_bh2_a9.py, py:tools/stems, release-workflow step 2 suites (all run on the final tree) | - |
| 129 | PASS | py:test_bh2_a9.py, py:tools/stems, release-workflow step 2 suites (all run on the final tree) | - |
| 130 | PASS | go:pkg/webui, go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 131 | PASS | go:cmd/enginex-relay, go:cmd/enginex-relay/..., release-workflow step 2 suites (all run on the final tree) | - |
| 132 | PASS | go:pkg/webui, go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 133 | PASS | go:pkg/webui, go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 134 | PASS | py:test_docs_audit.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 135 | PASS | go:pkg/webui, go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 136 | PASS | go:pkg/webui, go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 137 | PASS | go:internal/deezer, go:internal/deezer/..., release-workflow step 2 suites (all run on the final tree) | - |
| 138 | PASS | go:pkg/bridge/..., release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestSmallLibraryDeferredMountWritesPendingAndResumes |
| 139 | PASS | go:pkg/enginedb/..., release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestPlaylistHashIgnoresFastAndDatabaseDir |
| 140 | PASS | go:pkg/enginedb, go:pkg/enginedb/..., release-workflow step 2 suites (all run on the final tree) | - |
| 141 | PASS | go:pkg/webui, go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | - |
| 142 | PASS | go:internal/deemixd, go:internal/deemixd/..., release-workflow step 2 suites (all run on the final tree) | - |
| 143 | PASS | go:pkg/rekordbox, go:pkg/rekordbox/..., release-workflow step 2 suites (all run on the final tree) | - |
| 144 | PASS | go:pkg/providers, go:pkg/providers/..., release-workflow step 2 suites (all run on the final tree) | - |
| 145 | PASS | go:pkg/providers, go:pkg/providers/..., release-workflow step 2 suites (all run on the final tree) | - |
| 146 | PASS | py:test_ui_mod.py | - |
| 147 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all run on the final tree) | - |
| 148 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all run on the final tree) | - |
| 149 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | - |
| 150 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | - |
| 151 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | - |
| 152 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 153 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 154 | PASS | release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestLiveMP3DropsAListenerThatStoppedReading, TestLiveMP3UsesExternalEncoder |
| 155 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 156 | PASS | test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 157 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 158 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 159 | PASS | py:test_az01_packer.py, release-workflow step 2 suites (all run on the final tree) | - |
| 160 | PASS | py:test_data_bundle.py, release-workflow step 2 suites (all run on the final tree) | - |
| 161 | PASS | py:test_data_bundle.py, release-workflow step 2 suites (all run on the final tree) | - |
| 162 | PASS | go:cmd/enginex-installer, release-workflow step 2 suites (all run on the final tree) | - |
| 163 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 164 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | - |
| 165 | PASS | py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 166 | PASS | go:pkg/rekordbox, release-workflow step 2 suites (all run on the final tree) | - |
| 167 | PASS | go:pkg/webui, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 168 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 169 | PASS | go:internal/testfixture, go:pkg/compat | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue233ReconcileCanceledLeavesLibraryUntouched, TestIssue233ExpiredIncrementalBudgetDoesNotReadEveryNewMP3, TestIssue233LargeIncrementalExportDefersNewTracks, TestIssue233ArtworkDeadlineCommitsProgressAndRetries, TestIssue233StampBypassDoesNotReloadMigratedArtwork |
| 170 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue233LargeSkeletonAndEngineAnalyzedResume, TestIssue233LargeLegacyOffsetMigrationResumes, TestIssue233CompletedV2LibraryReexportKeepsFinishedTracks, TestIssue233UninspectedExistingOffsetStaysPending, TestIssue178MP3OffsetClassesAndExistingLibraryResync |
| 171 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 172 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 173 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 174 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 175 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 176 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 177 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 178 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 179 | PASS | py:test_ui_mod_bh2.py, py:tools/az01-packer, release-workflow step 2 suites (all run on the final tree) | - |
| 180 | PASS | go:pkg/webui, py:test_ui_mod.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 181 | PASS | py:test_fx_ms_ui.py, test_stems_feature.c, release-workflow step 2 suites (all run on the final tree) | - |
| 182 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 183 | PASS | go:pkg/webui, py:test_shadow_review.py, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 184 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 185 | PASS | py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 186 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 187 | PASS | go:pkg/webui, test_bt_out.c, test_mixstream_hook.c, test_sclive_aux.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 188 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 189 | PASS | release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue264LargeExportWithMissingFilesResumesAndFinishes, TestIssue264ResumeNeverDeadlocksOnExpiredDeadline |
| 190 | PASS | py:test_fx_ms_ui.py, test_ms_master_hook.c, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 191 | PASS | release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue272BridgeAnalysisCappedAndResumed, TestIssue272BridgeAnalysisSizeCapped, TestBridgeDetailsBelongToLibraryPathAndDuration |
| 192 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 193 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 194 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 195 | PASS | go:pkg/enginedb, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestFillOverviewMaximaCompletesEveryZeroTrailer, TestFillOverviewMaximaKeepsWhatItCompletedBeforeTheDeadline, TestFillOverviewMaximaGoesOnWhereTheLastMountStopped, TestFillOverviewMaximaReadsABatchAgainWhenItsPlaceWasNotRecorded, TestOverviewProgressOutlastsOnlyAnImportThatKeepsIt, TestOverviewProgressWithoutAGenerationGoesRound, TestStampBypassCompletesOldOverviewsOnce, TestImportByAnEarlierBuildIsCompletedAtTheNextInsert, TestOwnImportDoesNotScanACompletedLibraryAgain, TestOverviewBackfillCutShortGoesOnAtTheNextInsert, TestOverviewBackfillGoesOnAfterTheRecordedTrack, TestOwnImportKeepsThePlaceOfTheBackfill, TestOwnImportDoesNotVouchForAPlaceRecordedWithoutAGeneration, TestResumedImportCompletesOldOverviews, TestOverviewBackfillStopsOnReadError |
| 196 | PASS | go:pkg/prolink, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 197 | PASS | go:pkg/broadcast, go:pkg/webui, go:pkg/broadcast/..., go:pkg/webui/..., release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestUpdateMetadataSkipsAShoutcastTarget, TestBroadcastAPIHasNoBitrateAndIgnoresOldClients, TestSavedShoutcastConfigDoesNotPushAndSaysSo, TestConsoleBroadcastCardIsWAVOnly, TestConsoleIsFullyTrilingual |
| 198 | PASS | py:test_shadow_review.py, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 199 | PASS | py:test_shadow_review.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 200 | PASS | py:test_ui_mod.py | - |
| 201 | PASS | py:test_data_bundle.py, py:test_ui_mod.py, test_qml_cache.c, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 202 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh | - |
| 203 | PASS | go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestFillOverviewMaximaCompletesEveryZeroTrailer, TestBackfillCompletesTheTracksEngineHasLoaded, TestOverviewsDoNotWaitForAnImportThatDoesNotFinish |
| 204 | PASS* | py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | mixstream-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 205 | PASS | go:pkg/webui, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestConsoleIsFullyTrilingual |
| 206 | PASS | go:pkg/webui | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestConsoleIsFullyTrilingual |
| 207 | PASS | go:pkg/enginedb, go:internal/cli, py:test_data_bundle.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | gate (5.4.0.4); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestConvertAtMountFixesEngineXMP3Grids, TestConvertAtMountMP3GridsShareReadBudget |
| 208 | PASS | go:internal/stemsd, py:test_ui_mod.py, py:test_worker.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 209 | PASS | test_edisksd_hook.c | - |
| 210 | PASS* | go:pkg/webui, py:test_settings_copy_ui.py, test_settings_copy_profile.c | + deck step (recorded when the row shipped; not repeated in this release); settings-copy-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 211 | PASS | go:internal/cli | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestStagedLibrariesShareOneBudgetOfTheDrive, TestStagingRemovesWhatNoImportCanUse, TestStagingDropsLongUnseenPlayersForRoom, TestStagingNeverCopiesADeckOfOurs |
| 212 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 213 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 214 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestLegacyImportPreservesEngineRowsAndEdits, TestLegacyImportMissingSourceRecordsUsesOwnedPaths |
| 215 | PASS | go:pkg/webui, go:cmd/enginex-installer, py:test_release_manifest.py, py:test_ui_mod.py, go:internal/releasesig, go:cmd/enginex-sign | + deck step (recorded when the row shipped; not repeated in this release) |
| 216 | PASS | go:cmd/enginex-installer, go:internal/installer/usb, go:pkg/analyzer, py:test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestActivationFilesAcceptEitherAlsaName |
| 217 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py | - |
| 218 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 219 | PASS | go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestOverviewsDoNotWaitForAnExportThatIsStillBeingRead, TestOverviewsDoNotWaitForAnImportThatDoesNotFinish, TestConvertAtMountKeepsOverviewDeadlineWhenImportFails, TestConvertAtMountMP3GridsShareReadBudget |
| 220 | PASS | test_boot_safety.sh | - |
| 221 | PASS | test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 222 | PASS | go:internal/stems, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 223 | PASS | go:pkg/broadcast, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 224 | PASS | py:test_data_bundle.py, py:test_az01_packer.py, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 225 | PASS | py:test_ui_mod_bh2.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 226 | PASS | go:pkg/webui, go:cmd/enginex-relay, go:pkg/deemixclient, go:pkg/providers | - |
| 227 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 228 | PASS | go:pkg/broadcast | + deck step (recorded when the row shipped; not repeated in this release) |
| 229 | PASS | test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 230 | PASS | test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 231 | PASS | py:test_data_bundle.py, py:test_upgrade_contract.py, py:test_az01_packer.py, py:test_rename234_names.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 232 | PASS | py:test_data_bundle.py, test_gen2_img.c, go:cmd/enginex-installer, go:internal/leave | - |
| 233 | PASS | go:docs/mods/src/cpu-ram-monitor, release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestRename234PauseSavedUnderAnotherReleasesUnitIsUndone |
| 234 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | - |
| 235 | PASS | py:test_az01_packer.py, release-gate.sh (5 gates) | gate (5.4.0.4) |
| 236 | PASS | go:pkg/webui, py:test_upgrade_contract.py | - |
| 237 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 238 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 239 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 240 | PASS | release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestBridgeAnalysisRowsAreCompressedAndLossless, TestUnpackAnalysisReadsPlainRowsAndBoundsSize, TestPooledAnalysisWritersKeepRowsIndependent, TestEndToEndPDBAnalysisNFDIncrementalSmartMatch, TestBridgeDetailsBelongToLibraryPathAndDuration |
| 241 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestRepeatImportDoesNotReadUnneededAnalysis253, TestLargePDBPreparationProgress253, TestLegacyIdentityDoesNotReadAnalysisPayload, TestLargePDBRepeatMountTimings253 |
| 242 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 243 | PASS | go:pkg/webui, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 244 | PASS | go:internal/stems, go:internal/stemsproc, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 245 | PASS | go:internal/stems, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 246 | PASS* | py:test_ui_mod_bh2.py, py:test_ui_mod.py, py:test_fx_ms_ui.py, py:test_ui_perf.py | test_fx_selector_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 247 | PASS* | py:test_ui_mod.py | test_fx_selector_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 248 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 249 | PASS* | py:test_ui_mod.py | test_prime4_views_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 250 | PASS* | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_prime4_views_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 251 | PASS* | py:test_ui_mod.py | test_prime4_views_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 252 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_data_bundle.py, test_rootfs_overlay.sh | - |
| 253 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 254 | PASS | go:pkg/webui | - |
| 255 | PASS | go:pkg/providers, go:pkg/webui, go:cmd/enginex-relay, py:test_ui_mod.py, py:test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 256 | PASS | py:test_az01_packer.py | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 257 | PASS | py:test_ui_mod.py | - |
| 258 | PASS | test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 259 | PASS | go:pkg/deemixclient, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 260 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 261 | PASS | go:pkg/webui, py:test_ui_mod_shift_view.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 262 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue272CompactRowSize, TestIssue272CompactLibraryFitsCap, TestIssue272CompactConsumerFields, TestIssue272CompactPWV5FallbackAndEmpty, TestIssue272CompactLegacyAndBounds, TestBridgeDetailsReadCompactRows |
| 263 | PASS | py:test_ui_mod.py | - |
| 264 | PASS | go:pkg/webui, go:internal/cli, py:test_ui_mod.py | - |
| 265 | PASS | py:test_ui_mod.py | - |
| 266 | PASS | go:pkg/rekordbox, go:pkg/webui | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestWriteBackCuesEndToEndAndBridgeFastReinsert, TestWriteBackCuesPullOutMidWriteLeavesOriginalIntact |
| 267 | PASS | go:pkg/webui, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestFillOverviewMaximaSlowWriteProgressesAcrossMountBudgets |
| 268 | PASS* | test_reverb_time.c, test_stems_feature.c, release-workflow step 2 suites (all run on the final tree) | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release); test_reverb_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 269 | PASS* | go:pkg/webui, py:test_ui_mod.py, test_fx_ms.c, test_jet_flanger.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 270 | PASS | py:test_ui_mod_shift_view.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 271 | PASS | go:docs/mods/src/minimal-club-mode, go:docs/mods/src/sampler-sequencer, py:test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 272 | PASS | py:test_ui_mod.py, test_overview_maxima.c via test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 273 | PASS | go:pkg/webui, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 274 | PASS | py:test_ui_mod.py, py:test_ui_mod_bh2.py, py:test_spotify_review.py | - |
| 275 | PASS | py:test_ui_mod.py | - |
| 276 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 277 | PASS | py:test_ui_mod.py, py:test_shadow_review.py | - |
| 278 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 279 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 280 | PASS | go:cmd/enginex-installer, py:test_data_bundle.py | - |
| 281 | PASS* | py:test_data_bundle.py, test_edisksd_hook.c, test_rootfs_overlay.sh | test_hfsplusx_qemu.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 282 | PASS | go:pkg/webui | - |
| 283 | PASS | go:pkg/webui | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestRekordboxCacheSharesTheDrivesStagingBudget |
| 284 | PASS | go:pkg/webui | - |
| 285 | PASS | py:test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 286 | PASS* | go:pkg/webui, py:test_data_bundle.py | test_gen2_ssh_password.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 287 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 288 | PASS* | py:test_data_bundle.py, test_edisksd_hook.c | test_lklfuse_qemu.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 289 | PASS | py:test_ui_mod.py | - |
| 290 | PASS | py:test_ui_mod.py | - |
| 291 | PASS | py:test_ui_mod.py | - |
| 292 | PASS | py:test_ui_mod.py | - |
| 293 | PASS* | py:test_ui_mod.py | mixstream-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 294 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 295 | PASS | go:pkg/providers, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 296 | PASS | go:internal/cli, py:test_ui_mod.py, test_edisksd_hook.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue301FirstImportPastTheMountWindowFinishesInTheBackground, TestIssue301EjectOrKillKeepsTheFinishedPasses, TestIssue301SkeletonChangedDuringTheImportIsKept, TestIssue301StageDroppedForALibraryOfItsOwn, TestIssue301LargeFirstImportRepeatMounts253, TestHasPopulatedLibrary, TestMountImportPreservesConcurrentEngineWrite, TestLibraryStatusEndpointAndSkeletonRejection |
| 297 | PASS | release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue301BulkFastImportIsTheOrdinaryLibrary, TestIssue301BulkRefusesTheLiveLibrary, TestIssue301FastCuesFromTheExportDatabase, TestIssue301TrustPathsSkipsTheLookup, TestLargeLibraryGetsItsCuesLoopsAndGridOnTheNextMount, TestLargeLibraryResumesAndHealsAnOldStamp, TestSmallLibraryDeferredMountWritesPendingAndResumes, TestMountPastItsReadBudgetStillImportsPlaylists, TestIssue301LargeFirstImportRepeatMounts253 |
| 298 | PASS | release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue301UpdateCarriesWhatEngineWroteMeanwhile, TestIssue301UpdateLeavesALibraryEngineChanged, TestDefaultMountCompressionThroughputDelta, TestIssue301EjectOrKillKeepsTheFinishedPasses, TestIssue301FirstImportPastTheMountWindowFinishesInTheBackground |
| 299 | PASS | go:internal/cli, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 300 | PASS | py:test_mods.py, go:docs/mods/src/cpu-ram-monitor, go:pkg/mods | - |
| 301 | PASS | go:pkg/prolink, go:internal/cli, py:test_ui_mod.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 302 | PASS | go:pkg/prolink, go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 303 | PASS* | py:test_ui_mod.py | cc-fit-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 304 | PASS* | go:pkg/webui, py:test_fx_ms_ui.py, test_color_fx_hook.c, test_ms_master_hook.c, test_rt_callback.c, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree |
| 305 | PASS | go:cmd/enginex-installer, test_backend.sh | - |
| 306 | PASS* | go:pkg/prolink, go:pkg/webui | test_rekordbox_unwind.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 307 | PASS | py:test_ui_mod.py | - |
| 308 | PASS | py:test_ui_mod.py | - |
| 309 | PASS | test_pioneer_selector.c, test_rt_callback.c | - |
| 310 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 311 | PASS | go:pkg/providers, go:pkg/webui | - |
| 312 | PASS | test_rootfs_overlay.sh, go:pkg/dbhealer | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestDebloatRuntimeLeavesIRQsAndSetsWiFiAndEthernet |
| 313 | PASS* | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); cue-countdown-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 314 | PASS | go:pkg/webui, go:pkg/prolink, go:internal/cli, py:test_ui_mod.py | - |
| 315 | PASS | py:test_settings_copy_ui.py | - |
| 316 | PASS* | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); layer-switch-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; mixstream-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 317 | PASS | py:test_ui_mod.py | - |
| 318 | PASS | test_rootfs_overlay.sh, go:pkg/wifi | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestDebloatUsesSuiteOnlyWhenStockIWMissing, TestWiFiPowerSaveWaitsForUpAndAppliesOnce |
| 319 | PASS* | go:pkg/webui, py:test_ui_mod.py | slot-icon-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 320 | PASS | test_profile_sso.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 321 | PASS | go:pkg/webui | - |
| 322 | PASS | go:cmd/enginex-installer | - |
| 323 | PASS | py:test_ui_mod.py | - |
| 324 | PASS* | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); restore-bpm-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 325 | PASS | go:pkg/webui, py:test_rekordbox_analysis.py, test_rekordbox_analysis.c via test_rekordbox_analysis.py, go:pkg/prolink | + deck step (recorded when the row shipped; not repeated in this release) |
| 326 | PASS | py:test_rekordbox_analysis.py, test_rekordbox_analysis.c via test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 327 | PASS | go:pkg/webui, test_shadow_analysis.c, test_stems_feature.c | - |
| 328 | PASS* | py:test_ui_mod.py | cc-fit-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 329 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 330 | PASS | go:pkg/mods, py:test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 331 | PASS | test_boot_safety.sh | - |
| 332 | PASS | py:test_hook_feature_coverage.py, test_hook_features.c, test_stems_feature.c | - |
| 333 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestAACGridMigratesAnUnchangedV2Export, TestRekordboxLinkAnalysisIsRbBridgesForTheSameTrack |
| 334 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 335 | PASS | go:pkg/webui | - |
| 336 | PASS | test_rekordbox_analysis.c via test_rekordbox_analysis.py | - |
| 337 | PASS | go:pkg/webui | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestInfoLavcLinkOffsetKeepsUSBCorrectionSeparate |
| 338 | PASS* | py:test_ui_perf.py, py:test_ui_mod.py | cue-countdown-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 339 | SUPERSEDED | - | superseded by row 509 |
| 340 | PASS | go:pkg/webui | - |
| 341 | PASS | go:pkg/webui | - |
| 342 | PASS | test_rekordbox_analysis.c via test_rekordbox_analysis.py | - |
| 343 | PASS | test_rekordbox_analysis.c via test_rekordbox_analysis.py, test_stems_feature.c | - |
| 344 | PASS | test_shadow_analysis.c | - |
| 345 | PASS | test_hook_features.c, test_shadow_position_follow.c, test_stems_feature.c | - |
| 346 | PASS | go:internal/audioheader, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue178MP3OffsetClassesAndExistingLibraryResync, TestRekordboxLinkAnalysisIsRbBridgesForTheSameTrack |
| 347 | PASS | go:pkg/enginedb, go:pkg/webui | - |
| 348 | PASS | go:pkg/webui | - |
| 349 | PASS | go:internal/installer/usb | - |
| 350 | PASS | test_rt_callback.c | - |
| 351 | PASS | test_edisksd_hook.c | - |
| 352 | PASS | test_dsp_smooth.c | - |
| 353 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestUpdateKeepsTheTracksWhoseFilesCannotBeFound, TestUpdateKeepsTheTracksOfAStickListedFromItsExport, TestUpdateStillRemovesWhatIsGone |
| 354 | PASS | py:test_ui_mod.py | - |
| 355 | PASS | py:test_fx_ms_ui.py, go:pkg/webui | - |
| 356 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestUpdatePublishComparesOnlyTheTracksEngineWrote, TestUpdatePublishComparesEveryTrackOfALibraryWithoutDates, TestUpdatePublishOnADeckWhoseClockIsBehindTheLibrary, TestIssue301UpdateCarriesWhatEngineWroteMeanwhile, TestOneOffsetRuleStagedUpdateCorrectsARowEngineHasLoaded |
| 357 | PASS | py:test_ui_mod.py | - |
| 358 | PASS | go:pkg/webui | - |
| 359 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestLargeReexportKeepsDeckCueWhenBridgeAnalysisCapped |
| 360 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 361 | PASS | go:pkg/analyzer, go:pkg/webui, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 362 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestRGBOverview |
| 363 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 364 | PASS | go:pkg/prolink, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 365 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 366 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 367 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 368 | PASS | py:test_ui_mod.py, go:pkg/webui | - |
| 369 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 370 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 371 | PASS | go:pkg/webui, go:pkg/enginedb | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestWriteBackTrackMetadataToPDBAndOneLibrary, TestWriteBackCuesFailureBeforeSecondRenameLeavesStickUntouched |
| 372 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 373 | PASS | go:pkg/rekordbox, go:internal/cli, go:pkg/bridge, go:pkg/webui, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestWriteBackCuesDotPioneerMacOSStickAndExactPadSlots, TestWriteBackCuesRestoresMP3RekordboxOffsetAndSkipsUntouched, TestWriteBackCuesDetectsActiveLoopDeactivation, TestIssue321UntouchedTracksAreNotRead, TestIssue321EditIsFoundAndOnlyItIsRead, TestIssue321WatcherWritesAQuietTimeAfterEnginesLastWrite, TestIssue321WatcherWaitsForAConversionAndLeavesAnEjectToItsPass, TestIssue321WatcherPassCutAtEveryWriteStep, TestIssue321WatcherPassCutAtEveryWriteStepOfExportPDB, TestIssue321ReplacedFileStaysAllocatedUntilTheNewEntryIsSynced, TestIssue321OneLogLinePerPass, TestIssue321AStickThatHangsAtInsertHoldsOnlyItself, TestIssue321AStickWithStaleEntriesIsNotWrittenUntilADiskCheck, TestIssue321EjectDuringTheFinalPassFailsVisiblyAndTheNextOneWorks, TestIssue321ARefusedFirstPassLeavesTheStickAsItWas, TestIssue321TheNextInsertRemovesStagedCopies, TestIssue321ARenameCutThatLeftATargetMissingIsPutBack, TestIssue321BackupDirectoriesAreMadeBeforeTheMark, TestIssue321AStagedCopyCutAnywhereIsNotPutBack, TestIssue321AnExportPutBackFromItsOriginalIsWrittenAgain, TestIssue321AMarkLineThroughASymbolicLinkStaysInsideTheMount, TestIssue321AStagedFilesDirectoryIsSyncedBeforeTheFile |
| 374 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 375 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 376 | PASS | go:pkg/webui, go:pkg/enginedb | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestWriteBackTrackMetadataToPDBAndOneLibrary, TestWriteBackCuesFailureBeforeSecondRenameLeavesStickUntouched |
| 377 | PASS | go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 378 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 379 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 380 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 381 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 382 | PASS | go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue253ReexportShowsItsPlaylistsAndNewTracksAtTheMount, TestIssue253QuickUpdateThatDoesNotFitWritesNothing, TestIssue253QuickUpdateLeavesAMovedTrackToTheUpdate, TestIssue253FastPublishStartsTheBackgroundUpdate, TestIssue253UpdateLeavesTheWaveformCopiesBehind, TestIssue253SmallUpdateOfALargeLibraryIsReadInPlace, TestIssue253ReexportTooLargeForTheMountPublishesItsListFirst, TestIssue253QuickUpdateEstimateIsTheDecks, TestIssue253StateStaysWithinAPerTrackBudget, TestIssue253CutInPlaceUpdate, TestIssue253CutStagedUpdate, TestIssue253CutListFirstUpdate, TestIssue253CutMountOnlyUpdate, TestIssue253BrokenANLZKeepsItsWaveformRow, TestIssue253MountReadsNoANLZFileForTheWaveformCopies, TestIssue253ChecksArePacedAndStopCleanly, TestIssue253GateIsTheDetailReader, TestIssue253GateReadsTheFileAsTheDisplayDoes, TestIssue253PacedReadsLeaveTheRestOfTheFileUnread, TestIssue253StateRowNamesTheANLZFilesInsteadOfCopyingTheWaveform, TestIssue253ImportLeavesTheEXTWaveformsUnread |
| 383 | STALE | - | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestIssue253StateStaysWithinAPerTrackBudget, TestIssue253QuickUpdateEstimateIsTheDecks |
| 384 | PASS | go:internal/stems, py:test_worker.py, test_backend.sh, release-workflow step 2 suites (all run on the final tree) | - |
| 385 | PASS | test_backend_private_flag.sh, release-workflow step 2 suites (all run on the final tree) | - |
| 386 | PASS | go:internal/cli, go:pkg/webui, go:internal/stemsproc, go:pkg/bridge, go:pkg/broadcast, release-workflow step 2 suites (all run on the final tree) | - |
| 387 | PASS | go:internal/cli, release-workflow step 2 suites (all run on the final tree) | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestLocalExportsFollowMediaRoot |
| 388 | PASS | test_boot_safety.sh, release-workflow step 2 suites (all run on the final tree) | - |
| 389 | PASS | go:pkg/providers, release-workflow step 2 suites (all run on the final tree) | - |
| 390 | PASS | go:pkg/deemixclient, release-workflow step 2 suites (all run on the final tree) | - |
| 391 | PASS | go:pkg/webui, release-workflow step 2 suites (all run on the final tree) | - |
| 392 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 393 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 394 | PASS* | test_color_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree; test_colorfx_property.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree; test_fx_selector_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 395 | PASS* | py:test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_led_brightness_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 396 | PASS | py:test_data_bundle.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 397 | PASS | test_boot_safety.sh, release-workflow step 2 suites (all run on the final tree) | - |
| 398 | PASS | go:docs/mods/src/minimal-club-mode, go:docs/mods/src/midi-controller-mapper, go:docs/mods/src/jog-logo-studio, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 399 | PASS* | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_console_link_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 400 | PASS* | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_console_link_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 401 | PASS* | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); browse-icon-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 402 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 403 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 404 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 405 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 406 | PASS | go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 407 | PASS* | go:pkg/webui, py:test_az01_packer.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all run on the final tree) | test_data_full_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 408 | PASS | py:test_ui_mod.py | - |
| 409 | PASS* | py:test_layout_notes.py, py:test_ui_mod.py, py:test_ui_mod_shift_view.py, test_controller_qml_compile.sh, go:pkg/webui, go:pkg/webui/... | test_beatjump_pads_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 410 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestResolveRekordboxTrackUsesPathBeforeShiftedID, TestResolveRekordboxTrackRejectsIDWithDifferentPath, TestWriteBackStampReason, TestImportedRecordChangedTreatsOpaqueFingerprintAsChanged, TestMergeEngineCuesClampAtZeroPreserved, TestTrackRekordboxOffsetRejectsUnreadableMP3AndMP4, TestMergeEngineCuesPreservesLegacyMP3OffsetDrift, TestStripShiftedForeignCuesPreservesOwnDeckCues, TestInvalidateUnsyncedEditsKeepsWrittenAndDropsEdited, TestQuickUpdateAndFullUpdateKeepStableIDsAndUUIDWhenSourceIDsShift, TestWriteBackAnalysisOnlyBeatDataChangeSkipsDecrypt, TestIssue321AnalysisOnlyChangeSkipsExportDecrypt, TestIssue321AStickThatHangsAtInsertHoldsOnlyItself |
| 411 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestPruneRGBOverviewsRespectsMountBudget, TestConvertAtMountHandsOffBeforeHookKillWhenPruneConsumesBudget, TestConvertAtMountKeepsOverviewDeadlineWhenImportFails, TestStageImportAndUpdateKeepOverviewProgressAndFastIndex, TestRGBVerifiedCacheAndCountMissing, TestMigrateArtworkUsesCoveringHashIndex |
| 412 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestReconcileOwnedContextDoesNotWalkKnownTrackDirectories, TestReconcileOwnedContextRejectsMismatchedIDOwnership, TestQuickUpdateFoldsSecondaryCaseSpelling |
| 413 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestDualExportDropsGhostEmptyRootPlaylistsAbsentFromPDB |
| 414 | PASS | go:pkg/rekordbox, go:pkg/enginedb, go:pkg/bridge, go:pkg/webui, py:test_ui_mod.py | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestPruneRGBOverviewsAgainstThePreviousLibrary, TestRGBVerifiedCacheAndCountMissing, TestOrderTracksForPreparePriorityThenPathSorted, TestPublishGeneratesAndPreservesRGBOverviews, TestPublishRemovesRGBOverviewsOfAnotherTrack, TestPriorityImportsTargetTrackFirstInBackground, TestImportInBackgroundConsumesAndAcksPriority, TestBackgroundPassOptionsIdleVsPlaying, TestConfirmedRefsSkipsPacingWhenIdleAndPacesWhenPlaying |
| 415 | PASS* | test_boot_safety.sh, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | test_issue311_firstboot.sh: needs the v5.3.0.5-r1 release assets as a fixture (ISSUE311_RELEASE_ASSETS); not run |
| 416 | PASS | test_rekordbox_stage.c via test_rekordbox_stage.py, test_stems_feature.c, go:pkg/rbstate | + deck step (recorded when the row shipped; not repeated in this release) |
| 417 | PASS* | py:test_ui_mod.py, py:test_ui_mod_shift_view.py, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release); test_beatjump_pads_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 418 | PASS* | go:pkg/webui, test_shadow_analysis.c, test_integrate.sh | integrate.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 419 | PASS | go:pkg/webui, py:test_ui_mod.py, test_shadow_analysis.c, test_stems_feature.c | - |
| 420 | PASS* | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); share-decks-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 421 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 422 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 423 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 424 | PASS | go:pkg/webui, py:test_ui_mod.py, test_controller_qml_compile.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 425 | PASS | go:pkg/webui, go:pkg/wifi, go:internal/cli | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestWiFiPowerSaveWaitsForUpAndAppliesOnce, TestWiFiPowerSaveUsesStockIW, TestWiFiPowerSaveRetriesAfterTransientError, TestWiFiPowerSaveReappliesAfterDownUp, TestWiFiPowerSaveReappliesOnInterfaceIndexChange, TestWiFiPowerSaveReappliesWhenKernelResetsPowerSaveOn |
| 426 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all run on the final tree) | - |
| 427 | PASS | go:pkg/dbhealer, test_uuid_overview_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 428 | PASS | go:pkg/dbhealer, go:pkg/enginedb, go:internal/cli | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestHealedArtworkKeepsBridgeDeduplication, TestArtworkIsServedToOtherDecks |
| 429 | PASS | go:pkg/dbhealer, go:internal/cli, go:pkg/dbhealer/..., go:internal/cli/..., go:pkg/enginedb/... | - |
| 430 | PASS | go:pkg/dbhealer, test_edisksd_hook.c, build.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 431 | PASS | py:test_ui_perf.py, py:test_ui_mod.py, py:test_rename234_names.py, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 432 | PASS | go:pkg/webui, py:test_hook_feature_coverage.py, py:test_ui_mod.py, test_az04_hook.c, test_hook_features.c, test_stems_feature.c, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 433 | PASS | test_az04_hook.c, test_hide_title_stems.c, test_hook_features.c, test_profile_sso.c, test_rt_callback.c | - |
| 434 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s12_recorder_buffer.c, build.sh | - |
| 435 | PASS | test_az04_hook.c, test_hook_features.c, test_profile_sso.c, test_rt_callback.c, test_s9_autoloop_sync.c, build.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 436 | PASS | test_hook_features.c, test_waveform_guard.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 437 | PASS | test_dsp_smooth.c, test_rt_budget.c, test_rt_callback.c, test_s13_audio_guards.c, build.sh | - |
| 438 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s8_flac_guard.c | - |
| 439 | PASS | go:pkg/bridge, go:pkg/webui, go:pkg/rbstate, go:pkg/dbhealer, go:internal/cli, go:pkg/enginedb | - |
| 448 | PASS | py:test_ui_mod.py, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestEvent |
| 449 | PASS | go:pkg/compat, go:pkg/providers, go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 450 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 451 | PASS* | go:pkg/webui, py:test_ui_mod.py, py:test_settings_click_e4.py, py:test_ui_perf.py, py:test_fx_ms_ui.py, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_led_brightness_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_settings_click_restart_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_settings_click_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 452 | PASS* | go:pkg/webui, py:test_docs_audit.py, py:test_ui_mod.py, py:test_ui_perf.py, py:test_settings_click_e4.py, py:test_rename234_names.py, py:test_search_fields.py, test_controller_qml_compile.sh, go:pkg/webui/... | + deck step (recorded when the row shipped; not repeated in this release); test_search_fields_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 453 | PASS | go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 454 | PASS | go:pkg/dbhealer, go:internal/cli, go:pkg/enginedb, go:pkg/rbstate | + deck step (recorded when the row shipped; not repeated in this release) |
| 455 | PASS | go:pkg/webui, py:test_ui_mod.py, test_controller_qml_compile.sh | - |
| 456 | PASS | go:pkg/webui, test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s13_audio_guards.c, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 457 | PASS | go:pkg/resourceguard, go:internal/cli, go:internal/deemixd, go:internal/stemsproc, go:pkg/webui, py:test_data_bundle.py, test_rootfs_overlay.sh | - |
| 458 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_phase_meter.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 459 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 460 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 461 | PASS | go:pkg/bridge, go:internal/cli, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 462 | PASS | go:internal/cli, go:pkg/dbhealer | + deck step (recorded when the row shipped; not repeated in this release) |
| 463 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 464 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 465 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | - |
| 466 | PASS | go:pkg/dbhealer, go:pkg/enginedb, go:pkg/bridge, go:pkg/webui, go:pkg/rbstate | + deck step (recorded when the row shipped; not repeated in this release) |
| 467 | PASS | go:internal/stemsproc | - |
| 468 | PASS | py:test_instant_double.py, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 469 | PASS | py:test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 470 | PASS | go:internal/stems, go:internal/stemsproc, py:test_readahead.py, go:cmd/stems-probe | - |
| 471 | PASS* | go:internal/datagrow, go:internal/leave, go:pkg/webui, py:test_data_bundle.py, py:test_data_bundle_backstop.py | test_gen2_systemd_activate.sh: needs a real systemd container (podman --systemd); not run |
| 472 | PASS | go:pkg/webui, test_boot_safety.sh | - |
| 473 | PASS | go:internal/installer/proto/azupdate, go:cmd/enginex-installer | - |
| 474 | PASS | go:pkg/bridge, go:pkg/prolink, go:pkg/rbstate, test_rekordbox_browse.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 475 | PASS | go:pkg/bridge, go:internal/cli, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 476 | PASS | go:pkg/webui, go:pkg/deemixclient | + deck step (recorded when the row shipped; not repeated in this release) |
| 477 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 478 | PASS | go:internal/cli, go:pkg/rbstate, go:pkg/rekordbox, go:pkg/bridge, go:pkg/webui, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 479 | PASS | py:test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 480 | PASS | py:test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 481 | PASS | py:test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 482 | PASS | go:pkg/bridge, py:test_eject_dialog.py, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 483 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 484 | PASS | go:pkg/bridge, go:pkg/dbhealer | + deck step (recorded when the row shipped; not repeated in this release) |
| 485 | PASS | go:internal/stems, py:test_engine_aac.py, test_stems_encode.sh, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 486 | PASS | go:internal/stems, go:internal/stemsd, py:test_worker.py, py:test_engine_aac.py, test_stems_encode.c, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 487 | PASS | go:internal/stems, py:test_engine_aac.py, release-workflow step 2 suites (all run on the final tree) | + deck step (recorded when the row shipped; not repeated in this release) |
| 488 | PASS | test_stems_folder_row.c, go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 489 | PASS | go:pkg/webui, py:test_row_art.py, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 490 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 491 | PASS | py:test_layout_notes.py, py:test_dual_column.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 492 | PASS* | py:test_layer_switch_fast.py, py:test_ui_mod.py, py:test_ui_perf.py, py:test_instant_double.py, py:test_perf_telemetry.py, py:test_layer_switch_sandbox.py, test_az04_hook.c, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release); mixstream-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_prime4_views_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 493 | PASS* | py:test_fx_assign_badge.py | + deck step (recorded when the row shipped; not repeated in this release); fx-assign-badge-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 494 | PASS* | py:test_ui_mod.py, test_controller_qml_compile.sh | stop-time-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 495 | PASS* | go:pkg/broadcast, go:pkg/webui, py:test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release); test_elf_loader_audit.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 496 | PASS | go:pkg/webui, go:pkg/bridge, py:test_ui_mod.py | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestUiSettingsRoundTripAndValidation |
| 497 | PASS | go:pkg/webui, py:test_show_linked_player.py, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 498 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 499 | PASS | go:internal/audioheader, go:pkg/compat, go:pkg/enginedb, go:pkg/bridge, test_rootfs_overlay.sh | - |
| 500 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 501 | PASS* | test_az04_hook.c, test_color_fx_hook.c, test_dsp_smooth.c, test_flanger_scope.c, test_fx_ms.c, test_jet_flanger.c, test_ms_lazy.c, test_ms_master_hook.c, test_pioneer_selector.c, test_px_off_golden.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_property.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree; stale test name(s), gone before 5.4.0.4 (not removed by this release): test_master_golden.c |
| 502 | PASS* | py:test_data_bundle.py, py:test_rootfs_audit.py, py:test_az01_packer.py, test_boot_safety.sh, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_gen2_systemd_activate.sh: needs a real systemd container (podman --systemd); not run |
| 503 | PASS | go:pkg/prolink, test_battery_power_opt.sh, go:pkg/dbhealer, go:pkg/webui | - |
| 504 | PASS* | py:test_ui_perf.py, test_az04_hook.c, test_perf_optimizations.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release); test_beatjump_pads_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_led_brightness_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 505 | PASS* | go:internal/cli, go:pkg/webui, go:pkg/bridge, py:test_data_bundle.py, release-gate.sh (5 gates), test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_data_full_sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; test_gen2_systemd_activate.sh: needs a real systemd container (podman --systemd); not run |
| 506 | PASS | py:test_ui_mod.py, py:test_phono_response.py, test_phono_output.c, test_rt_budget.c, test_rt_callback.c, test_controller_qml_compile.sh, test_rootfs_overlay.sh, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 507 | PASS* | py:test_ui_mod.py, test_az04_hook.c, test_color_fx_hook.c, test_rt_budget.c, test_rt_callback.c, test_rootfs_overlay.sh, go:pkg/webui/..., go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_property.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree |
| 508 | PASS | py:tools/az01-packer, py:tools/ui-mod | - |
| 509 | PASS | py:test_docs_audit.py, go:pkg/webui | - |
| 510 | PASS | test_color_fx_hook.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 511 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 512 | PASS | test_rootfs_overlay.sh, go:pkg/webui, go:internal/cli | + deck step (recorded when the row shipped; not repeated in this release) |
| 513 | PASS | test_rootfs_overlay.sh, go:internal/stems, py:tools/stems | - |
| 514 | PASS | test_sclive4_bootstrap.sh | - |
| 515 | PASS | go:pkg/compat, go:pkg/rbstate, go:pkg/bridge | - |
| 516 | PASS | go:pkg/webui, py:test_ui_mod.py, test_stems_import_only.c | - |
| 517 | PASS | test_edisksd_hook.c | - |
| 518 | PASS | py:test_ui_mod.py | - |
| 519 | PASS | go:internal/cli | - |
| 520 | PASS | go:pkg/webui | - |
| 521 | PASS | go:pkg/bridge, py:test_ui_mod.py | - |
| 522 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 523 | PASS | go:pkg/analyzer | + deck step (recorded when the row shipped; not repeated in this release) |
| 524 | PASS | go:pkg/webui, test_rekordbox_analysis.c via test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 525 | PASS | go:pkg/deemixclient, go:pkg/webui, py:test_ui_mod.py, test_shadow_analysis.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 526 | PASS | test_phono_output.c, test_rt_budget.c | - |
| 527 | PASS | py:test_ui_mod.py, test_controller_qml_compile.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 528 | PASS | py:test_ui_mod.py, py:test_shadow_loops.py | - |
| 529 | PASS | py:test_ui_mod.py, go:pkg/webui | - |
| 530 | PASS | py:test_ui_mod.py, test_mixstream_hook.c, test_roll_triplets.c, test_stems_feature.c, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 531 | PASS | test_roll_triplets.c, go:pkg/webui | - |
| 532 | PASS | py:test_ui_mod.py, test_controller_qml_compile.sh, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 533 | PASS | go:pkg/webui | - |
| 534 | PASS | go:pkg/rekordbox, go:pkg/bridge, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 535 | PASS | py:test_data_bundle.py | - |
| 536 | PASS | py:test_data_bundle.py, go:internal/baseupgrade | - |
| 537 | PASS | py:test_ui_mod.py, test_color_fx_hook.c, go:pkg/webui | - |
| 538 | PASS | py:test_ui_mod.py | - |
| 539 | PASS* | test_az04_hook.c, test_color_fx_hook.c, test_px_off_golden.c, test_rt_callback.c, test_rootfs_overlay.sh | test_fx_selector.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 541 | PASS | py:test_ui_mod.py, doc-shots overlap JP07/JC11 | + deck step (recorded when the row shipped; not repeated in this release) |
| 542 | PASS | go:pkg/bridge, go:internal/cli | - |
| 543 | PASS | go:pkg/webui | - |
| 544 | PASS | go:pkg/webui | - |
| 545 | PASS | go:pkg/providers | - |
| 546 | PASS | go:pkg/lighting | + deck step (recorded when the row shipped; not repeated in this release) |
| 547 | PASS | go:pkg/history | + deck step (recorded when the row shipped; not repeated in this release) |
| 548 | PASS | go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 549 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 550 | PASS | go:pkg/webui, py:test_perf_telemetry.py | - |
| 551 | PASS | go:pkg/enginedb | - |
| 552 | PASS | go:pkg/bridge | - |
| 553 | PASS | py:test_ui_mod.py | - |
| 554 | PASS | go:pkg/mods, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 555 | PASS | go:pkg/bridge | - |
| 556 | PASS | go:pkg/bridge | - |
| 557 | PASS | go:pkg/webui | - |
| 558 | PASS | go:pkg/mods | - |
| 559 | PASS | go:pkg/mods, py:test_mods.py, go:pkg/mods/... | + deck step (recorded when the row shipped; not repeated in this release) |
| 560 | PASS | py:test_shift_windows.py, py:test_engine_choice.py | - |
| 561 | PASS | go:pkg/webui, go:internal/stemsproc, test_az04_hook.c, test_mixstream_hook.c, test_stems_feature.c | - |
| 562 | PASS | go:pkg/enginedb, go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 563 | PASS | go:pkg/mods, py:test_az01_packer.py, py:test_data_bundle.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 564 | STALE | - | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestTidalDirectPairingPayloadNormalization |
| 565 | PASS | go:pkg/rekordbox/... | - |
| 566 | PASS | go:pkg/prolink/... | - |
| 567 | PASS | py:test_mods.py, go:pkg/mods/... | - |
| 568 | PASS | py:test_ui_mod.py, test_color_fx_hook.c, test_dsp_smooth.c, test_rt_callback.c, go:pkg/webui/... | - |
| 569 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 570 | PASS | go:cmd/enginex-relay, go:cmd/enginex-relay/... | - |
| 571 | PASS | go:pkg/webui, go:pkg/webui/... | - |
| 572 | PASS | py:test_ui_mod.py, go:pkg/mods/..., go:pkg/webui/... | - |
| 573 | PASS | test_bt_out.c, test_rt_budget.c, test_rt_callback.c | - |
| 574 | PASS | go:pkg/webui/... | - |
| 575 | PASS | test_mic_live.c, test_rt_budget.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 576 | PASS | py:tools/splash | - |
| 577 | PASS | py:test_ui_mod.py | - |
| 578 | PASS | py:test_stagelinq_timeout_ui.py, test_stagelinq_wlan.c, go:pkg/webui | - |
| 579 | PASS | py:test_remote_hint_ui.py, go:pkg/webui | - |
| 580 | PASS | py:test_data_bundle.py | - |
| 581 | PASS | py:test_ui_mod.py | - |
| 582 | PASS | py:test_sc6000_touch.py, release-gate.sh (5 gates), test_rootfs_overlay.sh | - |
| 583 | PASS* | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); layer-switch-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 584 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 585 | PASS | go:pkg/webui, go:pkg/mods, go:docs/mods/src/usb-4ch-mixer, py:test_mods.py, test_rt_budget.c, test_rt_callback.c, test_tap4_hook.c, test_rootfs_overlay.sh, go:pkg/mods/... | - |
| 586 | PASS | go:pkg/analyzer, go:internal/audioheader, go:pkg/enginedb | - |
| 587 | PASS | go:pkg/offsetengine, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); stale test name(s), gone before 5.4.0.4 (not removed by this release): TestRekordboxToEngineKeepsLegacyOnRealFixtures, TestOpenOrInferredRulesNeverMoveALegacyOffset |
| 588 | PASS | go:pkg/offsetengine | - |
| 589 | PASS | go:pkg/offsetengine, go:pkg/analyzer | + deck step (recorded when the row shipped; not repeated in this release) |
| 590 | PASS | py:test_mixstream_fx_amount.py, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 591 | PASS | go:pkg/beatgrid/..., go:pkg/enginedb/..., go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 592 | PASS | go:pkg/bridge | - |
| 593 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui | - |
| 594 | PASS | go:pkg/analyzer, go:pkg/webui | - |
| 595 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, go:docs/mods/src/dmx-studio, go:pkg/analyzer, go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxmodel, go:pkg/broadcast | - |
| 596 | PASS | go:pkg/dbhealer, go:pkg/webui, go:pkg/rekordbox | - |
| 597 | PASS | py:test_ui_mod.py, go:pkg/webui | - |
| 598 | PASS | py:test_ui_mod.py, go:pkg/webui | - |
| 599 | PASS* | py:test_mods.py, go:pkg/mods/... | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 600 | PASS | go:pkg/providers, go:pkg/webui, py:test_data_bundle.py, test_rootfs_overlay.sh | - |
| 601 | PASS | go:pkg/webui, go:pkg/providers, go:cmd/enginex-relay, py:test_wifi_suppression.py, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 602 | PASS | go:pkg/webui, py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 603 | PASS | go:pkg/prolink, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 604 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui | - |
| 605 | PASS | go:pkg/webui, py:test_show_linked_player.py, py:test_ui_mod.py, test_stems_feature.c, test_rootfs_overlay.sh | - |
| 606 | PASS | go:pkg/webui, py:test_ui_mod.py, test_flanger_scope.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 607 | PASS | go:pkg/webui, test_link_socket.c | - |
| 608 | PASS | go:pkg/webui, go:pkg/analyzer, py:test_ui_mod.py, go:pkg/analyzer/... | - |
| 609 | PASS | py:test_recording_ui_escape.py, test_edisksd_hook.c, test_recording_usb_guard.c, test_s12_recorder_buffer.c, test_battery_power_opt.sh, test_boot_safety.sh, test_rootfs_overlay.sh, go:pkg/bridge/..., go:internal/cli/... | + deck step (recorded when the row shipped; not repeated in this release) |
| 610 | PASS | py:test_az01_packer.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 611 | PASS | py:test_ui_perf.py, py:test_ui_mod.py, test_qml_cache.c, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 612 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 613 | PASS | py:test_ui_mod.py | - |
| 614 | PASS | test_battery_brightness.c, build.sh, test_rootfs_overlay.sh | - |
| 615 | PASS | py:test_ui_mod.py | - |
| 616 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, py:test_ui_mod.py | - |
| 617 | PASS | go:pkg/enginedb, go:pkg/enginedb/..., go:pkg/bridge/... | - |
| 618 | PASS | go:pkg/webui, test_lc6000_usb_hub.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 619 | PASS | go:pkg/webui, py:test_data_bundle.py, build.sh, release-gate.sh (5 gates), go:pkg/beatgrid/..., go:pkg/analyzer/... | + deck step (recorded when the row shipped; not repeated in this release) |
| 620 | PASS* | py:test_az01_packer.py, py:test_data_bundle.py, build-release.sh, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); fetch-lab.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 621 | PASS* | go:cmd/enginex-relay, go:pkg/webui, go:internal/stems, py:test_official_backend.py, py:test_docs_audit.py, py:test_ui_mod.py, go:internal/stems/..., go:internal/stemsd/..., go:internal/stemsproc/..., go:cmd/enginex-relay/..., go:pkg/webui/..., py:tools/stems | + deck step (recorded when the row shipped; not repeated in this release); run-home-worker.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 622 | PASS | go:pkg/webui, go:internal/stems, go:internal/stems/..., go:internal/stemsd/..., go:internal/stemsproc/..., go:pkg/webui/..., py:tools/stems | + deck step (recorded when the row shipped; not repeated in this release) |
| 623 | PASS | py:test_splash_tool.py, py:tools/splash | - |
| 624 | PASS | py:test_gen2_gate_guards.py, py:test_gen2_gate_tool.py, release-gate-gen2.sh (5 gates), py:tools/az01-packer | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 625 | PASS | go:pkg/webui, go:pkg/deemixclient | + deck step (recorded when the row shipped; not repeated in this release) |
| 626 | PASS | py:test_stems_console_page.py | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 627 | PASS | py:test_stems_reanalyze_qml.py, py:test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 628 | PASS | py:test_stems_reanalyze_qml.py, py:test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 629 | PASS | py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 630 | PASS | go:pkg/webui, go:internal/stems, py:test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 631 | PASS | go:pkg/webui, py:test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 632 | PASS | go:pkg/webui, py:test_stems_console_page.py, py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | gate (5.4.0.4) |
| 633 | PASS | go:internal/stems, go:internal/stems/... | + deck step (recorded when the row shipped; not repeated in this release) |
| 634 | PASS | go:internal/stems, go:internal/stems/... | + deck step (recorded when the row shipped; not repeated in this release) |
| 635 | PASS | py:test_ui_mod.py, doc-shots overlap JP07/JC11 | + deck step (recorded when the row shipped; not repeated in this release) |
| 636 | PASS | py:test_ui_mod.py, doc-shots overlap JP07/JC11 | + deck step (recorded when the row shipped; not repeated in this release) |
| 637 | PASS | py:test_ui_mod.py, test_cfx_454.c, test_color_fx_hook.c, test_color_fx_new.c, test_color_fx_rate.c, test_rt_budget.c, test_rt_callback.c, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 638 | PASS | py:test_stems_deck_list_qml.py, py:test_stems_manager_qml.py, py:test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 639 | PASS | py:test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 640 | PASS | py:test_stems_deck_list_qml.py, go:internal/stems, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 641 | PASS | py:test_stems_identity_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 642 | PASS | go:pkg/webui, py:test_stems_identity_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 643 | PASS | go:pkg/webui, py:test_stems_console_page.py | gate (5.4.0.4) |
| 644 | PASS* | go:pkg/rekordbox, go:pkg/webui, go:internal/audioheader, go:pkg/analyzer, py:test_ui_mod.py, go:pkg/analyzer/... | + deck step (recorded when the row shipped; not repeated in this release); test_analyzer_conformance.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 645 | PASS | go:pkg/webui, py:test_stems_manager_qml.py, py:test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 646 | PASS | go:pkg/webui, py:test_stems_console_page.py, py:test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 647 | PASS | go:pkg/webui | - |
| 648 | PASS | go:pkg/webui | - |
| 649 | PASS | go:pkg/webui, py:test_stems_identity_qml.py, py:test_stems_console_pin_qml.py, py:test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 650 | PASS | go:pkg/analyzer | + deck step (recorded when the row shipped; not repeated in this release) |
| 651 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 652 | PASS | py:test_ui_mod.py | - |
| 653 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 654 | PASS | py:test_ui_mod.py | - |
| 655 | PASS | go:pkg/webui, py:test_stems_console_page.py | - |
| 656 | PASS | py:test_stems_deck_list_qml.py | - |
| 657 | PASS | py:test_ui_mod.py, py:test_stems_deck_list_qml.py | - |
| 658 | PASS | py:test_stems_reanalyze_qml.py | - |
| 659 | PASS | go:pkg/webui, py:test_stems_manager_qml.py | - |
| 660 | PASS | go:pkg/bridge | - |
| 661 | PASS | go:pkg/bridge | - |
| 662 | PASS | go:pkg/bridge | - |
| 663 | PASS | py:test_ui_mod.py | - |
| 664 | PASS | go:pkg/webui, py:test_mods.py | - |
| 665 | PASS | go:pkg/webui, go:pkg/analyzer | - |
| 666 | PASS | go:pkg/webui | - |
| 667 | PASS | py:test_ui_mod.py, test_stems_feature.c | - |
| 668 | NOTRUN | - | layer-switch-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 669 | PASS | go:pkg/mods, py:test_mods.py | - |
| 670 | PASS | go:pkg/webui, test_analysis_takeover.c, test_stems_feature.c | - |
| 671 | PASS | py:test_ui_mod.py | - |
| 672 | PASS | go:pkg/webui, py:test_ui_mod.py | - |
| 673 | PASS | go:pkg/webui, test_edisksd_hook.c | - |
| 674 | PASS | py:test_ui_mod.py | - |
| 675 | PASS | go:pkg/bridge, go:pkg/prolink | - |
| 676 | PASS | go:pkg/enginedb, go:pkg/bridge, go:pkg/offsetengine | - |
| 677 | PASS | go:pkg/analyzer | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestAnalyzeFileFormatsShiftsOverviewOnceOnPositiveTimelineShift |
| 678 | PASS | test_analysis_takeover.c, go:pkg/resourceguard, go:pkg/beatgrid | + deck step (recorded when the row shipped; not repeated in this release) |
| 679 | PASS | py:test_ui_mod.py, test_live_stems.c, test_live_stems_hook.c, test_rt_callback.c, go:cmd/enginex-relay | gate (5.4.0.4); + deck step (recorded when the row shipped; not repeated in this release) |
| 680 | PASS | test_stems_feature.c, go:internal/stems, go:pkg/webui | - |
| 681 | PASS | go:pkg/analyzer, py:test_avdec_stereo.py | - |
| 682 | PASS | go:pkg/webui, py:test_ui_mod.py, test_az04_hook.c, test_rt_callback.c, test_trackgain.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 683 | PASS | py:test_ui_perf.py | - |
| 684 | PASS | py:test_ui_mod.py, go:pkg/providers | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestBeatportRefreshLockHonorsCallerContext_451, TestBeatportLinkVerifyUsesSingleLightweightEndpoint_451 |
| 685 | PASS | py:test_ui_mod.py, go:pkg/providers | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestBeatportPlaylistsOwnOnlyAndCatalogEndpoints_459, TestBeatportSaveStreamReturnsSubscriptionRequiredOn403_459, TestBeatportGatewayBrowseCatalogAndNonStreamingErrors_459 |
| 686 | PASS | py:test_ui_mod.py | - |
| 687 | PASS | go:pkg/analyzer, go:pkg/webui, py:test_ui_mod.py, test_analysis_takeover.c, test_rt_budget.c, test_rt_callback.c, doc-shots overlap JP07/JC11 | - |
| 688 | PASS | py:test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | - |
| 689 | PASS* | go:pkg/webui, py:test_ui_mod.py, test_edisksd_hook.c | doc-shots.sh probe: real-Engine render, not rerun on the final tree |
| 690 | PASS* | go:pkg/webui, py:test_data_bundle.py, test_edisksd_hook.c, go:internal/apfsro/..., go:internal/shadowext4, go:internal/shadowmount | + deck step (recorded when the row shipped; not repeated in this release); test_mount.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 691 | PASS | py:test_ui_mod.py | - |
| 692 | PASS | py:test_stems_deck_list_qml.py | - |
| 693 | PASS | go:pkg/webui, test_az04_hook.c, test_lc6000_usb_hub.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 694 | PASS* | py:test_engine_choice.py | run-home-worker.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 695 | PASS | go:pkg/webui, py:test_ui_mod.py, test_phono_output.c | - |
| 696 | PASS | go:pkg/webui, py:test_ui_mod.py, test_reverb_time.c | - |
| 697 | PASS | go:pkg/webui, py:test_ui_mod.py, test_jog_nudge.c | - |
| 698 | PASS | go:pkg/webui, py:test_ui_mod.py, test_src_mode.c | - |
| 699 | PASS* | go:internal/cli, py:test_ui_perf.py, py:test_ui_mod.py | doc-shots.sh probe: real-Engine render, not rerun on the final tree; stale test name(s), gone before 5.4.0.4 (not removed by this release): TestUIBusyYieldsAndTriggersBoost |
| 700 | PASS | go:pkg/webui, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_boot_safety.sh, test_rootfs_overlay.sh | - |
| 701 | PASS* | py:test_gen1_turbo.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); turbo-stress.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 702 | PASS* | py:test_ui_mod.py, test_dvs_decoder.c, test_dvs_rt.c, test_rt_budget.c, test_rt_callback.c, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 703 | PASS | py:test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 704 | PASS | go:pkg/webui, py:test_ui_mod.py, py:test_data_bundle.py, py:test_az01_packer.py, py:test_mods.py, test_qml_cache.c, go:pkg/mods | + deck step (recorded when the row shipped; not repeated in this release) |
| 705 | PASS | test_cfx_454.c, test_flanger_scope.c, test_jet_flanger.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 706 | PASS | py:test_mods.py, test_enginex_rmxd.c, test_rt_budget.c, test_rt_callback.c, build.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 707 | PASS | py:test_ui_mod.py, doc-shots overlap JP07/JC11, go:pkg/stagelinq/..., go:pkg/tracklist/..., go:pkg/webui/... | + deck step (recorded when the row shipped; not repeated in this release) |
| 708 | PASS | py:test_data_bundle.py, go:cmd/enginex-installer/..., go:internal/datagrow/..., go:internal/installer/... | - |
| 709 | PASS | py:test_ui_mod.py, test_az04_hook.c, doc-shots overlap JP07/JC11 | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 710 | PASS | test_analysis_takeover.c, test_az04_hook.c, test_hook_features.c, test_overview_maxima.c via test_ui_mod.py, test_overview_rgb_3band.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_stream_overview.c, test_trackgain.c, test_rootfs_overlay.sh, go:pkg/enginedb, go:pkg/bridge, go:pkg/dbhealer, go:pkg/analyzer, go:pkg/webui | - |
| 711 | PASS* | py:test_mods.py, test_rkb_switch.sh, go:pkg/webui/..., go:pkg/mods/... | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 712 | PASS | py:test_ui_mod.py, py:test_ui_mod_bh2.py, py:test_spotify_review.py, doc-shots overlap JP07/JC11, go:pkg/providers | + deck step (recorded when the row shipped; not repeated in this release) |
| 713 | PASS | py:test_ui_mod.py, doc-shots overlap JP07/JC11 | + deck step (recorded when the row shipped; not repeated in this release) |
| 714 | PASS* | go:pkg/webui, go:pkg/prolink, py:test_ui_mod_issue485.py, py:test_ui_mod.py, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh probe: real-Engine render, not rerun on the final tree |
| 715 | PASS | py:test_ui_mod.py, doc-shots overlap JP07/JC11 | + deck step (recorded when the row shipped; not repeated in this release) |
| 716 | PASS | py:test_ui_mod.py, py:test_ui_perf.py, py:test_settings_copy_ui.py, doc-shots overlap JP07/JC11, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 717 | PASS | py:test_site_redesign.py, py:test_data_bundle.py, py:test_ui_mod.py, py:test_boot_anim.py, py:test_splash_tool.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 718 | PASS | go:pkg/enginedb | stale test name(s), gone before 5.4.0.4 (not removed by this release): TestPQTZConstantBPMCollapsesToTwoAnchors |
| 719 | PASS | go:pkg/enginedb, go:pkg/webui, go:pkg/bridge, go:pkg/rbstate | - |
| 720 | PASS | go:internal/cli, go:pkg/webui, py:test_instant_double.py, py:test_ui_mod.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 721 | PASS | py:test_ui_mod.py, go:pkg/webui | - |
| 722 | PASS | go:pkg/webui, py:test_ui_mod.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 723 | PASS | py:test_ui_mod.py, go:pkg/webui | gate (5.4.0.4) |
| 724 | PASS* | py:test_ui_mod.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release); fx-led-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 725 | PASS* | py:test_ui_mod.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release); fx-led-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 726 | PASS* | test_color_fx_hook.c, test_color_fx_new.c | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release); test_colorfx_native.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree |
| 727 | PASS* | test_color_fx_new.c, test_rt_budget.c, test_rt_callback.c | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release); test_colorfx_native.c: FX driver of test_fx_selector_sandbox.sh (real-Engine sandbox), not a standalone test; run by the Color FX lane and its reviewer on the lane head, not rerun on the final tree |
| 728 | PASS | py:test_ui_mod.py, py:test_ui_perf.py | - |
| 729 | PASS | py:test_ui_mod.py | - |
| 730 | PASS | py:test_data_bundle.py, py:test_boot_anim.py, py:test_splash_tool.py, test_bootvid_hook.c | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 731 | PASS | py:test_data_bundle.py, go:cmd/enginex-installer | gate (5.4.0.4) |
| 732 | PASS | py:test_data_bundle.py, go:internal/installer/ext4 | - |
| 733 | PASS | go:internal/installer/ext4 | - |
| 734 | PASS | py:test_data_bundle.py | - |
| 735 | PASS | py:test_data_bundle.py | - |
| 736 | PASS | py:test_data_bundle.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 737 | PASS | py:test_data_bundle.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 738 | PASS | go:pkg/webui, py:test_data_bundle.py | - |
| 739 | PASS | go:pkg/webui | - |
| 740 | PASS | py:test_ui_mod.py, test_rootfs_overlay.sh | - |
| 741 | PASS | test_boot_safety.sh | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 742 | PASS* | py:test_ui_mod.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release); dvs-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree; jog-scratch-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 743 | PASS* | py:test_ui_mod.py | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release); jog-scratch-sandbox.sh: real-Engine sandbox script, last run when its row shipped (lane review for 5.4.0.4 rows); not rerun on the final tree |
| 744 | PASS | go:pkg/bridge | real-deck step OWED (row new or changed in 5.4.0.4; no deck run in this release) |
| 745 | PASS | py:test_ui_mod.py | - |
