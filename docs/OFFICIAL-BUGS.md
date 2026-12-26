# Bugs of the official Engine software that EngineX repairs

EngineX runs on top of the official Engine DJ software. Some of what we repair is not ours: the bug is in the official program, and
EngineX corrects it while that program runs. This page keeps those repairs in one place, for two reasons.

1. **inMusic may repair the same bug one day.** Two repairs of one bug can add up to a new one. With every new official version each
   entry below is checked before ours is carried over.
2. **If a repair of ours ever does harm, it can be taken back alone.** Every entry names its switch and its place in the code.

**Contents:** [what happens with a new official version](#what-happens-with-a-new-official-version) · [to run first](#to-run-first-on-a-new-official-version) ·
four entries in full: [synced decks](#1-synced-decks-land-one-sound-block-late-543), [the loudest hits](#2-the-loudest-hits-are-missing-in-the-large-waveform-from-the-second-load-on),
[songs at a changed tempo](#3-songs-do-not-sound-clean-at-a-changed-tempo-544), [the same song on two decks](#4-the-same-song-on-two-synced-decks-sounds-like-a-flanger-543-544) · [all repairs](#all-repairs): sound, decks, waveforms, library and drives, streaming, start and network,
screen · [known, not repaired](#known-not-repaired) · [repairs without a check](#repairs-without-a-check-of-the-official-software)

## What happens with a new official version

- A repair never travels by itself. Each one is tied to the exact official program it was made for: the hook compares the program's build
  number and the instructions at the place it changes. On any other program it does nothing.
- For a new version, first run the entry's check on the **official** program, without our repair.
  - **The bug is still there:** find the new places, fill in the table of that build, run the entry's test.
  - **The bug is gone:** leave the places of that build empty, note the version under "Repaired officially in", and say so in the release
    notes. Older official versions keep the repair.
- To see whether a complaint comes from one of these repairs, switch it off on the unit: Web Console, **Help and system → EngineX
  features**, then restart Engine. The name of the switch is given with each entry.

## To run first on a new official version

In this order. `OLD` is the 5.4.0 program we know, `NEW` the new one, both the file `usr/Engine/Engine` out of the official images. There are three
different programs: first generation, SC LIVE 4 and its family, and the 64-bit one of PRIME 4 G2 and SYSTEM ONE.

1. **Is the code of each bug still there?** `python3 tools/ui-mod/official_bug_sites.py OLD NEW`, half a minute for each of the three programs. It answers for 21 of the
   bugs below ("Code check") and gives the new addresses.
2. **Did the official screens change?** Build the UI pack (`tools/ui-mod/build_packs.py`) from the new files. It stops at every official screen file whose text at a
   repaired place is no longer the one we know ("Pack build"): read that file before the repair is made to fit again.
3. **Start scripts:** `grep -nE "az01-ethernet-speed 100$|--erase-data|--file|shift1" usr/Engine/Scripts/*` in the official root file system. 5.3.0 and 5.4.0 have all of them: the
   slow cable, the erasing by itself (`encrypt-fs.sh`), the two calls of the updater in `engine` whose "no" nobody hears, and the missing space (`setup-usb-gadget.sh`).
4. **Synced decks in the sound**: the command of entry 1. The one a dance floor hears.
5. **The sound itself**: the comparisons of entries 3 and 4.
6. **Set recording and auto loops**: `s12-recorder-buffer`, `recording-usb-guard` and `s9-autoloop-sync` with the new program (their lines are in `tools/dev/c-tests.txt`).
   These tests, and the next, know a program by its row in the table: fill that in first, step 1 gives the addresses.
7. **Two linked units, one drops from the network**: `link-clock-start` with the new program.
8. **Stems pads on a slow drive**: row 1013 of the code check. There is no run with the official software alone: the switch `stems` that turns our repair off also turns off what gives the
   bench its Stems (tried on 2026-12-24).
9. **A drive pulled in the middle of something, a power cut, a damaged file**: the "without a check" list at the end, by hand. That is where units restart.

## 1. Synced decks land one sound block late (#543)

| | |
| --- | --- |
| What the DJ hears | Two decks in SYNC, on one unit or on two linked players, are a few milliseconds apart: 9.4 ms on the players, 11.6 ms on the Mixstreams. With the same song on both decks it sounds hollow. It stays until SYNC is pressed again |
| When | After a beat jump, a hot cue, a loop or a jump in slip mode on the leading deck. After a plain press of SYNC now and then: 14 of 204 with 5.4.0, 5 of 57 with 5.3.0, only 2 of 95 with 5.0.4, and those by less than 3 ms. After an Instant Double (LOAD pressed twice) with SYNC on: 3 of 12 with 5.4.0, none of 12 with 5.3.0 and 5.0.4 |
| Official versions | **5.0.3, 5.0.4, 5.3.0 and 5.4.0**, each measured in the sound of the official SC5000 software on 2026-12-24 (5.4.0 also on Mixstream Pro). Late after jumps of the leading deck: 46 of 46 with 5.0.4, 19 of 19 with 5.3.0; with 5.0.3 a beat jump 9.3 ms and a hot cue 7.2 ms. The instructions at that place are the same in all of them, so older versions and all models should have it too. It was first noted here as a bug of 5.4.0 only; that was wrong |
| Cause | All synced decks follow one beat clock. Engine sets that clock to the place the leading deck had one block of sound ago |
| Our repair | Since 5.4.0.5 r2: the clock gets the place of the moment. `tools/ui-mod/sync_phase.h`, `install_sync_phase()` in `tools/ui-mod/engine_ui_hook.c`; checklist row 1143; switch `sync-phase` |
| Is it still in a new version? | In the sound: `SFX_STOCK=1 SFX_DRIVER=$PWD/tools/az01-packer/sync-land-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP07 NH08`. **FAIL** with jumps 9 to 12 ms late: still there. **PASS**: repaired officially. In the code: `tools/ui-mod/test_sync_phase.c` runs the clock of the official program itself and says whether it ends one block behind. At a glance: row 1143 of the code check |
| To take ours out | Leave `sync_step_slot` and the four addresses after it at 0 for that build |
| Repaired officially in | - |

## 2. The loudest hits are missing in the large waveform from the second load on

| | |
| --- | --- |
| What the DJ sees | Gaps at the loudest hits of the large waveform. One song looks different on two linked players, or after it is loaded again |
| When | Every load but the first; most of all in music whose beat is a whole number of drawing blocks (126 BPM) |
| Official versions | 5.4.0, all three programs, seen in the drawn waveform. 5.3.0 has the same instructions there (first generation, 400 of 400 but for where things lie in memory), so it has the bug too. 5.0.4 had other code: not checked |
| Cause | A block whose value comes out a hair above 1 is taken for damaged and drawn as silence. The loudest hit divided by itself is 1 or 1.0000001, as the rounding falls |
| Our repair | Since 5.4.0.5 r2: `wf_keep_loudest()` in `tools/ui-mod/engine_ui_hook.c`; checklist row 1144; part of the switch `rb-bridge` |
| Is it still in a new version? | `tools/shadow-twin/check_shadow_waves.py` without the call: blocks "differ" between the first and the second load. At a glance: row 1144 of the code check |
| To take ours out | Remove the call in `waveform_job_run()` for that build |
| Repaired officially in | - |

## 3. Songs do not sound clean at a changed tempo (#544)

First noted as "the sound of 5.4 is harsher than that of earlier versions". Measured on 2026-12-24 with the official software of three versions.

| | |
| --- | --- |
| What the DJ hears | High notes sound slightly harsh, not clean |
| When | **Key Lock on:** as soon as the tempo is not at 0. **Key Lock off:** whenever the song has to be converted: every tempo but 0; 44.1 kHz songs on SC5000 and SC6000 and 48 kHz songs on the other models even at 0 |
| Official versions | 5.0.4, 5.3.0 and 5.4.0 alike (SC5000, PRIME 4 and Mixstream Pro software). New in 5.4.0: a clean converter for songs of another sample rate with Key Lock on, and a better last conversion on the players, 48 to 96 kHz (`Output Resampler` chooses, #464, rows 509 and 1035). It no longer softens the treble (at 16 kHz 1.5 dB louder than 5.3.0 with Key Lock off, 3.5 dB with Key Lock on) and lets the false tones of the step before it through 1 to 3 dB louder. So SC5000 and SC6000 do sound harsher with 5.4.0 than with 5.3.0 |
| Cause | One and the same: a curve through four samples of the song where a filter belongs. **Key Lock off:** the song itself is read with it: 15 kHz comes out 1.7 dB too quiet with a false tone 14 dB below it. **Key Lock on:** the time stretcher works in whole samples and spreads its result over the length the tempo asks for with the same curve, at places that wander: a second tone 84 Hz beside each high one, 14 dB below it at 15 kHz, so that its level goes up and down |
| Our repair | Since 5.4.0.5 r3, on all 16 models: a filter over 64 samples at exactly the places where Engine asks. Key Lock off: `hook_song_frame()` with `tools/ui-mod/song_reader.h`, and `song_guard.h`, which steps back to less work when a unit is late. Key Lock on: `tools/ui-mod/keylock_curve.h`; the stretcher's own curve still counts the samples, only the values are ours, so two decks stay together as they do officially. False tones 95 dB and more below the music, treble complete. Checklist rows 1145 to 1149; switch `song-sound`; the DJ chooses with `Track Sound` (Settings, Profile, Playback): `Clean`, or `Stock` for the official sound |
| Is it still in a new version? | In the sound: `python3 tools/az01-packer/track-sound-driver.py --songs <folder>`, then `SFX_NO_DRAW=1 SFX_SONGS=<folder> SFX_DRIVER=$PWD/tools/az01-packer/track-sound-driver.py SFX_CASES='sound keylock' bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11 JP07`: the lines of `Stock` are the official software. False tones 14 dB below the tone: still there. 80 dB and more: repaired officially. At a glance: row 1145 of the code check (Key Lock off) |
| To take ours out | Key Lock on alone: leave `keylock_vtable` at 0 for that build. Both: leave `song_frame_fn` at 0 |
| Repaired officially in | - |

## 4. The same song on two synced decks sounds like a flanger (#543, #544)

| | |
| --- | --- |
| What the DJ hears | Two decks play the same song in SYNC, or LOAD is pressed twice (Instant Double). The beats are together, but the treble comes and goes, as with a flanger |
| When | **Key Lock on:** at every tempo but 0, all the time. **Key Lock off:** a steady, slightly hollow sum, another one after every press of SYNC. The nearer the decks stand, the more it stands out: a delay of 10 ms is heard as an echo, one of a tenth of a millisecond as a flanger. So it was heard better once entry 1 was repaired |
| Official versions | **5.4.0**, measured in the sound of the official Mixstream Pro software on 2026-12-24, the same song on two decks, +1.5 %. Key Lock on: at 8 and 12 kHz the two together are now 6 dB louder than one deck, now 4 to 6 dB quieter, and change by 4 dB from one fifth of a second to the next. Key Lock off: 3 samples apart, at -6 % 5 samples; steady, but at 8 kHz up to 7 dB quieter than one deck. The SC5000's software, Instant Double with Key Lock, +1.5 %, four times each: at its weakest 12 kHz is 4 dB quieter than one deck with 5.4.0, 13 dB with 5.3.0, 16 dB with 5.0.4. SYNC's number is the same, in the same code, in all three and on all models. From 5.3.0 on the players have one cause more, see below: a DJ with a real unit heard it with 5.3 and 5.4.0, not with 5.0.4 |
| Cause | Six. **Key Lock:** the time stretcher works on blocks of 512 frames of the song (12 ms), and they lie wherever a deck was started. So two decks stretch the same song in two ways, alike in the bass, strangers from a few kHz on. **SYNC:** Engine leaves a deck alone as soon as it is within 0.0002 beats of the beat clock, 5 samples at 120 BPM; with Key Lock its reader leaves up to 5 more. **SC5000, SC5000M, SC6000, SC6000M from 5.3.0 on:** a resampler from 44.1 to 48 kHz stands in front of the stretcher and keeps its place between two frames when it is cleared, another one at every start. **The leader's tempo:** after it was moved nobody lays the beat clock on that deck again, up to 10 samples. **A small last step of the tempo:** with Key Lock Engine's reader does not listen to a change of the speed below a hundred-thousandth, so the time stretcher keeps the stretch of the step before, and a sample is left out or played twice every few seconds for as long as the deck plays. One step of a tempo fader can do that; the official SYNC ends with larger steps, ours, which goes on to the same sample, does not. **An Instant Double without SYNC:** the second deck begins with the sample that the first one has just given, so it is one sample behind for as long as both play: steady, no flanger, but at 12 kHz the two together are 3 dB too quiet; measured in 5.0.4, 5.3.0 and 5.4.0 |
| Our repair | Since 5.4.0.5 r3. Every start of a deck with Key Lock lies on one grid of the song (`tools/ui-mod/keylock_grid.h`, `hook_keylock_begin()` in `tools/ui-mod/engine_ui_hook.c`), so two decks make the same sound, and what is left between them is made good once the tempo stands: checklist row 1157, switch `song-sound`, only with `Track Sound: Clean`. The resampler is brought to one state with silence (`hook_keylock_anew()`): row 1162. SYNC holds a deck to 0.000002 beats, a twentieth of a sample (`install_sync_near()`): row 1158; the clock is laid on the leader again (`sp_lay()` in `tools/ui-mod/sync_phase.h`): row 1163; switch `sync-phase`. When a deck's speed has stood for a tenth of a second, its reader is told the exact one (`hook_keylock_tempo()`): row 1164, switch `song-sound`. Since r4 a double goes one sample further (`install_double()`, `sp_double()`): row 1167, switch `sync-phase` |
| Is it still in a new version? | In the sound: the command of entry 3 with `SFX_CASES='same lead double'`, and `TRACK_WAYS=official` on software without ours: how loud the two decks are together against one of them, by band. **+6 dB in every band, and it does not move:** repaired officially. **Less than +5 dB from 3 kHz on:** still there. The double without SYNC: `SFX_CASES=double TRACK_HELD=0`, still there when deck 2 is 1.00 samples behind; once inMusic has repaired that, ours makes it one too early and has to go. At a glance: rows 1157, 1158 and 1164 of the code check |
| To take ours out | The grid goes with the rest of the Key Lock repair: leave `keylock_vtable` at 0 for that build; the resampler alone: `keylock_resampler_vtable`. SYNC: leave `sync_near_at` at 0; the leader's part goes with entry 1. The double: leave `double_fn` at 0 |
| Repaired officially in | - |

## All repairs

Every repair whose bug is in the official software, the most serious first in each group. What each one does, and why, is in
[`REGRESSION-CHECKLIST.md`](./REGRESSION-CHECKLIST.md) under its row. Bugs of our own, and wishes, are not here.

**Seen in** says how sure we are:

- **measured**: it happened in front of us in the official program, on a test bench or on a unit;
- **run**: a test ran the official instructions and they did it;
- **read**: the instructions that do it are in the official program; "same code" means they were compared, one by one, with those of 5.4.0 (first generation);
- **reported**: DJs describe it in the official forum. That the official software is to blame is likely, but *not proven* by us.

**Switch**: Web Console, Help and system → EngineX features. "UI" means that the official screen file named there is changed when the pack is built
(`tools/ui-mod/build_packs.py`); it has no switch of its own. Functions without a file are in `tools/ui-mod/engine_ui_hook.c`.

**How to see it**: "code check" is `tools/ui-mod/official_bug_sites.py`; "pack build" is `build_packs.py`, which stops when the official file has changed; a name in
`code letters` without a path is a line of `tools/dev/c-tests.txt`, run with the new official program.

Nothing in the last column yet means: never seen repaired up to 5.4.0.

### Sound

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| Two synced decks are a few milliseconds apart after a jump | measured 5.0.3, 5.0.4, 5.3.0, 5.4.0 | 1143, #543 | `sync-phase` | entry 1 | entry 1; code check | - |
| The same song on two synced decks sounds like a flanger with Key Lock on | measured 5.4.0 | 1157, #543, #544 | `song-sound` | entry 4 | entry 4; code check | - |
| Two synced decks stay up to ten samples apart; with the same song the treble is hollow | measured 5.4.0; read 5.0.4, 5.3.0 (same code) | 1158, #543 | `sync-phase` | entry 4 | entry 4; code check | - |
| With Key Lock on, a deck leaves out or repeats one sample every few seconds after a very small last change of its tempo | run 5.4.0; read 5.0.4, 5.3.0 (same code) | 1164, #544 | `song-sound` | entry 4 | entry 4; code check | - |
| An Instant Double without SYNC is one sample behind: the two decks together have too little treble | measured 5.0.4, 5.3.0, 5.4.0 | 1167, #544 | `sync-phase` | entry 4 | entry 4 | - |
| With Key Lock on, a song played from its very first sample ticks faintly, most of all in its first seconds | measured 5.4.0; read 5.0.4, 5.3.0 (same code) | 1168, #544 | `song-sound` | `hook_keylock_begin()`: a stretch five billionths beside the exact one | the case `first` of `tools/az01-packer/track-sound-driver.py`; `keylock-grid` | - |
| Songs do not sound clean as soon as their tempo is changed; on SC5000 and SC6000 every 44.1 kHz song | measured 5.0.4, 5.3.0, 5.4.0 | 1145, 1146, #544 | `song-sound` | entry 3 | entry 3; code check | - |
| Silence costs the processor more than music: a deck that stands, a record that is held or an effect that rings out goes on calculating with numbers below 1e-38, up to 50,000 a sound block on each deck. Engine tests for it at its start and only writes into its journal: "Flush to zero not applied. This may lead to audio dropouts and/or freezes." | measured 5.4.0 (counted in the running program; what one costs on a unit is not known); read 5.0.4, 5.3.0, 5.4.0, all three programs: nothing in them sets it | -, #506 | `flush-zero` | `tools/ui-mod/flush_zero.h`: the hook sets it before Engine's own test | start the official software: the line in the journal means it is still there; code check | - |
| A loud pop, then the master stays silent until a restart | reported (2018 to 2026). Read: a broken number is passed on to the sound card, and a card that has stopped is not started again; same code 5.0.4, 5.3.0, 5.4.0 | 437, #336 | `dsp-guards` | the check in `hook_master_output()`, the new start in `snd_pcm_writei()` | no check yet | - |
| A set recording to USB stops with "drive speed is too slow" after the drive paused for four seconds | reported; run 5.0.4, 5.3.0, 5.4.0 | 434, #336 | `dsp-guards` | `install_recorder_buffer_guard()`: 24 seconds instead of 4 | code check; `s12-recorder-buffer` | - |
| Stop, Eject and Power Off hang while a set is recorded to a slow stick | met on a unit with EngineX, 5.4.0; read 5.0.4, 5.3.0, 5.4.0 (same code): the job that writes waits for itself | 609 | `dsp-guards`; UI `RecordingQuitHandler.qml` | `install_recorder_stop_guard()` | code check; `recording-usb-guard` | - |
| Some FLAC files lose pieces, or go silent for good after a seek | reported; run with the decoder of 5.3.0, 5.4.0 has the same release of it | 438, #336 | `dsp-guards` | `tools/ui-mod/flac_guard.h` | `s8-flac-guard` | - |
| A Stems pad's light goes out, but its part is heard on for up to three seconds when the drive is slow | measured 5.4.0 (16 of 60 presses); read 5.3.0 (same code) | 1013, 1026, #513 | `stems` | `stems_ahead()`, `stems_look()` | code check | - |
| PRIME 4 G2 and SYSTEM ONE: the repeats of the microphone's Echo are beside the beat. They count at 120 BPM, whatever the decks play | measured 5.4.0 (1000.00, 500.00 and 250.00 ms at 90 and at 128 BPM) | 1237, #547 | `dsp-guards` | `Echo Beats` beside the three official speeds, off until it is chosen: `tools/ui-mod/mic_echo_beat.h` | `mic-echo-beat`; `SFX_STOCK=1 SFX_DRIVER=$PWD/tools/az01-packer/mic-echo-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JP24`: 120 BPM means it is still there | - |
| Flanger makes the deck clearly quieter | read 5.0.4, 5.3.0 | -, #54 | `dsp-guards` | the Flanger gain in `tools/ui-mod/dsp_smooth.h` | no check yet | - |
| "Sync Time" in the settings makes a noise in the master or slows the music down | reported 4.0 to 5.0.4, *not proven* | -, RA002 | `alsa-timestamp` | `snd_pcm_sw_params()` | no check yet | - |
| Effects click when they are switched on, off or over, and Auto Gate keeps its old place | reported for 4.x, *not proven* | - | `dsp-guards` | the guards in `tools/ui-mod/dsp_smooth.h` | no check yet | - |
| On the players the treble gets softer on its way to 96 kHz | measured 5.3.0 | 339, 509, #172 | taken out | ours is gone since 5.4.0.1 | - | **5.4.0** (see entry 3 for what came with it) |

### Decks, sync and loops

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| An auto loop slowly leaves the beat of the other deck, or SYNC falls back from beat to tempo | reported; run 5.0.4, 5.3.0, 5.4.0 | 435, #336 | `dsp-guards` | `install_autoloop_sync_fix()` | code check; `s9-autoloop-sync` | - |
| Switching a channel to LINE throws the deck's song out | measured 5.4.0 (PRIME 4, 4+, SC LIVE 4, PRIME 4 G2) | 765, #506 | UI `EmbeddedMain.qml` | `scLineKeep…`: the song comes back paused where it was | no check yet (ours: `LineKeepAcrossLineSwitchTest`) | - |
| With "Hide Title/Artist" on, the Stems buttons are dead | reported; run 5.0.4, 5.3.0, 5.4.0 | 433, #336 | `stems` | `install_hide_title_stems_fix()` | code check; `hide-title-stems` | - |
| Instant Double refuses with "Streaming quality mismatch" though both decks have the same song | reported; read 5.0.4, 5.3.0, 5.4.0 | 432, #336 | `instant-double` | two places in Instant Double: an unknown length is not a mismatch | code check | - |
| Instant Double does not see a deck of the other unit after one of the two was restarted | measured on two units, 5.3.0; read 5.4.0 (same file) | 480 | UI `RemoteData.qml` | `scRefill`: asks for that deck again | no check yet (ours: `tools/ui-mod/test_instant_double.py`) | - |
| The channel meter keeps the lights of LINE after the switch back (PRIME 4, 4+) | measured 5.4.0; read 5.3.0 (same line) | 1011, #333 | UI `VUMeter.qml` | the level is sent again after LINE | pack build; `FXLED_STOCK=1` with `line-meter-probe.qml` (row 1011) | - |
| A CUE light is the wrong way round while its channel is on LINE (PRIME 4, 4+), after Engine has started anew with the unit on: back from Computer Mode, after a crash, or when "Auto PFL" has chosen a deck | measured 5.4.0 (new start); read 5.3.0 (same lines). The mixer hardware keeps a CUE state of its own; Engine asks it and writes the answer to `/Engine/Deck<N>/PFL`, which it does not have | -, #506 | none (`mixer_cue_files` in `rootfs-overlay/etc/enginex/engine-ui-guard`; a file that was changed officially stays as it is) | the official `JC11*_Mixer_Device.qml` and `JC11*_Mixer_Assignments.qml` with CUE in step | `SFX_STOCK=1 SFX_TRACE=1 SFX_DRIVER=$PWD/tools/az01-packer/cue-light-driver.py bash tools/az01-packer/stem-fx-sandbox.sh <work-dir> JC11`: FAIL at the new start | - |

### Waveforms and pictures

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| Gaps at the loudest hits of the large waveform | measured 5.4.0; read 5.3.0 (same code) | 1144 | `rb-bridge` | entry 2 | entry 2; code check | - |
| The large waveform stays blank until the song is loaded again | reported; read 5.0.4, 5.3.0, 5.4.0 | 436, #336 | `dsp-guards` | `install_waveform_guards()` | code check | - |
| After a time with RGB waveforms the 3-Band overviews are empty for good | measured 5.4.0; read 5.0.4, 5.3.0 (same code) | 710, #480 | none | `install_overview_analyze_fix()` and the drawing beside it | code check | - |
| A copied (cloned) drive loses its RGB overviews in one of the two | reported; read 5.0.4, 5.3.0, 5.4.0 (same code) | 427, #336 | `sqlite-tuning` | the wrapper of the drive's new number; `pkg/dbhealer/overview.go` | code check | - |
| Covers are gone, or huge ones disturb playing, after the move to 5.x | reported | 428, 543, #223, #250 | runs when a drive is mounted | `pkg/dbhealer/artwork.go` | no check yet | - |

### Library and drives

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| "Database corrupted" in the middle of a set, playlists empty | reported 2017 to 2026, *not proven* what damages it | 465, #336 | runs when a drive is mounted | `pkg/dbhealer/snapshot.go`: a copy that was checked, put back when the library is damaged | no check yet | - |
| The unit restarts when a drive goes while one of its playlists is being removed | measured 5.4.0 (5 of 6, SC5000); read 5.3.0 (same line) | 955, #336 | UI `Craylist.qml`, `Historylist.qml` | the list is only removed while its drive is there | pack build | - |
| The unit restarts when a drive goes while one of its playlists is dragged | measured 5.4.0 (up to 10 of 24) | 956, #336 | UI `Craylist.qml` | the dragged row is let go of | pack build | - |
| The unit can restart when a drive goes while a list still slides | read 5.4.0; measured with memory that is overwritten when freed, not seen on a unit | 974, #499 | UI, the track list | the waiting row is dropped with its drive | pack build | - |
| Playlists are gone on the unit after an export with Engine DJ Desktop 5.0.0 | reported; read: 5.3.0 asks for a mark that this export leaves out | 454, #336 | runs when a drive is mounted | `pkg/dbhealer/db.go`, `healPlaylistPersistence()` | no check yet | - |
| A song that was just analysed counts as new again, its key is missing | measured 5.4.0 (10 of 240 on a slow drive); 5.3.0 saves in the same way, its tempo job was not checked | 1103 | `sqlite-tuning` | `tools/ui-mod/track_turns.h` | code check | - |
| A song shows its cover at the first load and never again, neither on the deck nor on the jog wheel | measured 5.4.0 (6 of 12 songs with covers of 3000 x 3000, none of 36 with smaller ones); 5.3.0 has the same jobs, not measured | 1331, #584 | `sqlite-tuning` | `tools/ui-mod/track_turns.h`: the job that writes the tempo waits for the one that makes the cover | code check; in Engine: `wheel-cover-driver.py` with `SFX_STOCK=1` and large covers (`wheel-cover-songs.py <dir> 60 12`) | - |
| Songs appear twice in a playlist, or a playlist cannot be exported | reported | 453, #336 | runs when a drive is mounted | `pkg/dbhealer/chains.go`, `healPlaylistEntityIntegrity()` | no check yet | - |
| Songs with accents, Vietnamese or Korean names are red after a sync on a Mac | measured (official program, FAT and exFAT); explained by inMusic in 2022 | 406, #322 | runs when a drive is mounted | `pkg/dbhealer/dropbox.go`, `runMountTrackPass()` | no check yet | - |
| Songs whose names have trailing spaces, dots or odd signs are red after a sync on a Mac | reported | 466, #336 | runs when a drive is mounted | the same pass | no check yet | - |
| A library that another program made is not opened at all, though it is healthy | measured 5.3.0 (its database pages keep a few bytes free) | 147 | `internal-heal` for the internal library; else when mounted | `pkg/dbhealer`, `TestNormalizeReserve…` | no check yet | - |
| The internal drive of a PRIME 4 falls asleep in the middle of a set, every deck goes silent | reported 4.3.4 to 5.x, *not proven* | -, CF017, CF018 | none | `enginex-perf-tune`: no power saving for drives | no check yet | - |
| Preview plays only at the second try, and the screen stands still | reported 5.3, 5.4; measured 5.4.0 (5.1 s) | 933 | UI `PreviewButton.qml` | the file is read first (`pkg/webui/preview_read.go`) | pack build; `tools/az01-packer/preview-sound-sandbox.sh` measures ours | - |
| A drive cannot be ejected while one of its songs is being listened to in the list: "Failed to eject" after half a minute, with empty decks, too | measured 5.4.0 (SC LIVE 4, SC5000; the official program with our screens, Eject called while the list was open): the preview keeps the song's file open, all 30 unmounts are refused. Once the preview is stopped the drive goes. *Not proven:* that a DJ gets there by hand with the official screens, which stop a preview when another song is selected or an overlay opens | 1227, discussion 554 | `drive-protect` | `dp_leave_drive()`: with nothing left in the way of an Eject, Engine lets go of each finished file of that drive, as it does itself when a drive is pulled | `check_eject.py --stock program --states preview --times 3` (`tools/shadow-twin`, section 7 there): FAIL with "Engine has open: <the song>" means it is still there | - |
| The first opening of a folder takes up to a minute | measured 5.4.0 | 1006, #508 | `sqlite-tuning` | `fdatasync()` for the one list that is made anew at every start | `strace -f -e trace=fdatasync,unlink` on the official program: `fsm.db` | - |
| A folder on a large exFAT or FAT32 card takes up to two minutes to open right after a start: Engine looks through all folders of the card by itself, and the units' kernel reads each one in up to 256 single pieces while every song waits | measured 5.4.0 (kernel 6.18) | 1179, #508 | none | `tools/edisksd-hook/folders_ahead.h`: the first piece of every folder is read ahead at the mount, then the kernel leaves the rest out | `/sys/block/mmcblk*/stat` before and after a look through 100 folders with 128 KiB clusters: 25,600 reads; or `exfat_dir_readahead()` in the new kernel's source: requests put together or not | - |
| Opening a folder waits for the internal memory after every song | measured 5.4.0 | 1180, #508 | `sqlite-tuning` | `folder_list_journal()`: the journal of that throw-away list is in RAM | `strace -f -e trace=ftruncate` on the official program: `fsm.db-journal` cut to 0 after each song | - |
| Playlists of a big library open slowly | reported 5.0.1; read: the path of every playlist is worked out again each time | -, EOS-04 | runs when a drive is mounted | `pkg/dbhealer/chains.go`, `materialize()` | no check yet | - |
| Dropbox songs stay locked without a network though the whole file is on the drive | reported; read 5.3.0 | 429, #336 | runs when a drive is mounted | `pkg/dbhealer/dropbox.go` | no check yet | - |
| The history file grows for ever and is never tidied up | read 5.3.0 | 426, #336 | runs when a drive is mounted | `pkg/dbhealer/history.go` | no check yet | - |
| "Update rekordbox library" says yes, and the new songs are not there | reported 5.0.4 (21 of 21 tries, PRIME 4) | -, GL-011 | `rb-bridge` | the import of `pkg/bridge` takes its place | no check yet | - |
| Songs whose folder name ends with a space or a dot do not play | reported 1.x | -, H019 | none | `pkg/compat/path.go` | no check yet | - |
| Playlist Bank: the button of a drive stays on the Prepare list (second generation) | reported; measured 5.4.0 | 1033 | UI `EmbeddedMain.qml` | the recall goes to the playlists | pack build; `tools/ui-mod/test_source_bank_recall.py` | - |
| Sorted by comment, the comment runs through too narrow a column too fast to read | reported; measured 5.4.0 (PRIME GO) | 1034 | UI `SortRole.qml` | the column takes the width its text needs | pack build; `tools/ui-mod/test_comment_column.py` | - |
| The choice of what Search looks at is forgotten at every start | reported; read 5.0.4, 5.3.0, 5.4.0 | 452, #336 | UI `Search.qml` | the choice is kept (`pkg/webui/ui_settings.go`) | pack build | - |

### Streaming

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| A song that TIDAL refuses is replaced by a random one, in the playlist too | measured 5.4.0, with refusals from our service; whether TIDAL itself ever answers so is open | 923, #513 | `gateway` | the answers of `pkg/webui` never have that form | no check yet (`TIDAL_CASES=player` in `tools/az01-packer/tidal-stems-sandbox.sh` tests ours) | - |
| TIDAL's login is renewed or the network hiccups, and the songs are thrown off the decks | reported 5.3.0. *Only repaired where songs come through EngineX; the official TIDAL alone still does it* | 477, #336 | `gateway` | `pkg/webui/tidal_auth.go`, `tidal_gateway.go` | no check yet | - |
| "Fetching Track Info" never ends, only a restart helps | reported (Mixstream Pro) | 625, #336 | `gateway` | time limits in `pkg/webui/tidal_gateway.go` | no check yet | - |
| "Fetching Track Info" stays after a login was cancelled | reported; read 5.0.4, 5.4.0 | -, H166 | UI `StreamingLoginDialog.qml`, `StreamingPairingDialog.qml` | the login is ended and the old source comes back | pack build | - |
| A song is replaced by another one with the same number | measured 5.4.0; only met through numbers that EngineX gave | 973, #513 | `gateway` | a number of its own for each song | `TIDAL_CASES=twins` in the same bench | - |
| TIDAL lists ignore the sort menu | read 5.0.4, 5.3.0, 5.4.0. *Only repaired for lists that come through EngineX* | 601, #438 | `gateway` | `pkg/webui` sorts them | no check yet | - |
| A cloud account still says "log out" after it was logged out | reported; read 5.0.4, 5.3.0, 5.4.0 | -, CF013 | UI `CloudUtilityDialog.qml` | the button says "log in" and does it | pack build | - |

### Start, stop and network

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| The unit restarts when the network of the other linked unit drops | reported; run 5.4.0, read 5.3.0 (same code); 32 and 64 bit | 845, #360 | `link-tcp` | Link's clock starts its call last | code check; `link-clock-start` | - |
| The unit hangs at the start picture after a power cut damaged one of its kept screen files | measured 5.3.0 (SC6000M): five crashes, then nothing | 7, 502 | none | EngineX keeps screen files of its own and throws them away after a crash (`engine-ui-guard`) | by hand: overwrite 512 bytes in the middle of one `.qmlc` file, start the official software | - |
| All user data can be erased by itself when a check at the start fails | read 5.0.4, 5.3.0, 5.4.0: `encrypt-fs.sh` | - | none | `enginex-debloat` takes the command out | step 3 above | - |
| Factory Reset on battery: the unit stays on "Shutting down" (PRIME GO) | measured 5.0.4 (the official updater refuses, the script ends as if all were well); read 5.3.0, 5.4.0 (same script) | - | none | `engine-ui-guard stop` starts Engine again | step 3 above | - |
| The screen stays black after an update file was refused | read 5.3.0, 5.4.0: the same script | 77, #222 | none | the same | step 3 above | - |
| Songs from the other unit load slowly though a cable is in: they go over Wi-Fi | measured on two SC5000, 5.3.0 (1.3 to 1.9 instead of 14 to 17 MB/s) | 192, 193 | none | `GuardRoutes()` in `pkg/webui/radios.go` | no check yet | - |
| Wi-Fi drops now and then, or falls asleep again after a hiccup | reported; read in 5.3.0 | 425, #336 | none | `DisableWiFiPowerSave()` in `pkg/webui/radios.go` | no check yet | - |
| SC5000: Wi-Fi is lost, or a new network cannot be joined | measured on a unit, 5.3.0 | 258 | none | `rootfs-overlay/usr/lib/modprobe.d/brcmfmac.conf`, for that Wi-Fi chip only | no check yet | - |
| SC6000: the touch screen is dead after some starts | measured on a unit (PR #385) | 582 | none | `enginex-sc6000-touch` tries once more | no check yet | - |
| A cable carries only a tenth of what it can (100 instead of 1000 Mbit) | read 5.0.4, 5.3.0, 5.4.0: the start script asks for it | 84 | none | the same line with 1000 (`boot-activate.sh`, `enginex-debloat`) | step 3 above | - |
| Started on battery, the screen is as bright as on mains power (PRIME GO, GO+, Mixstream Pro Go) | measured 5.4.0; read 5.3.0 (same code) | 614, #350 | none, only by its table | `install_battery_brightness_fix()` | code check; `battery-brightness-armhf` | - |
| PRIME 4, 4+, 2, GO and GO+ start five seconds later than they need to | measured 5.4.0; read 5.3.0 (same code); 5.0.4 does not have it in this form | 1132 | `input-wait` | the start goes on while the sound input comes up | code check; `input-wait-armhf` | - |
| The date is wrong where Google's time servers cannot be reached | measured (official system in a bench, 5.3.0) | 31 | none | other time servers beside them | `tools/az01-packer/test_timesync_sandbox.sh` starts with the official system | - |
| All units of the second generation answer with the same secret key for remote access | measured 5.4.0 (four official root file systems) | 749, #494 | none | each unit makes its own | `tools/az01-packer/test_gen2_ssh_hostkey.sh` | - |
| The mode in which the unit is a USB device of a computer ends early | read 5.0.4, 5.3.0, 5.4.0: a missing space in `setup-usb-gadget.sh` | - | none | `enginex-debloat` | step 3 above | - |

### Screen

| What the DJ notices | Seen in | Row, issue | Switch | What we change | How to see it in a new version | Repaired officially in |
| --- | --- | --- | --- | --- | --- | --- |
| After hours of playing, search, lists and waveforms get slow | reported 2018 to 2026, *not proven*. Read: every touch writes to the internal memory for inMusic's statistics | -, EOS-05 | `telemetry-block`, `sqlite-tuning` | those files are kept in memory only | no check yet | - |
| The browse knob does nothing after a change of view or Instant Double | reported; read 5.0.4, 5.4.0 | -, CF009, CF010 | UI `TrackList.qml`, `BreadcrumbStackView.qml` | the list takes the knob back | pack build | - |
| On the Source page Back and the knob do nothing | read 5.0.4, 5.3.0, 5.4.0 | -, CF008 | UI `SourceScreen.qml`, `SourceScreenState.qml` | they do what the page listens to | pack build | - |
| A switch of layers stutters | measured 5.4.0, new in it: 5.3.0 does not have that line | 583 | UI `Deck.qml` | the deck's picture is not built again for it | pack build; `tools/az01-packer/layer-switch-sandbox.sh` | - |
| Touches are lost for two and a half seconds after the start | measured 5.4.0 | 856, #475 | UI, the start picture | they pass as soon as the first screen is drawn | pack build | - |
| "Hide Title/Artist" does not hide them on the main view | reported; read 5.0.4, 5.3.0, 5.4.0 | -, RA008 | UI `ArtistSong.qml`, `TrackDisplayText.qml` | they obey the setting | pack build | - |
| The question "which deck?" stays open after "Load playlist" was closed | reported; read 5.0.4, 5.3.0, 5.4.0 | -, RA001 | UI `SelectPlaylistDeckMenuLayoutBase.qml` | it closes with the menu | pack build | - |
| Engine Connect: the channel page of an X1800 / X1850 is empty, nothing can be assigned, and the fader check of a preview is blind. The player asks the mixer once how many channels it has; asked before the mixer is ready, that is lost and never asked again: Engine drops a question for a value that does not exist yet without any answer, on both sides | reported since 2.4.0 (community.enginedj.com 46940, 71786); measured 5.4.0 with Engine's own `-simulateMixer 4`: mixer first 2 of 2 players answered, players first or all at once 0 of 4 | 891, #583 | UI `EngineConnect/EngineConnect.qml` (`scAskMixer`), `Layer.qml` | asked again until it is answered; a button only for a channel the mixer has told of | `connect-mixer-sandbox.py <work-dir> --stock --players 2 --first players lost`: repaired when `seconds` has a number for both players | - |
| The preview of a track is always heard on Layer A while both layers are idle, also when the list belongs to Layer B | reported (32822); measured 5.4.0 | #583 | UI main page (`scStartPreview`), `PreviewButton.qml` | it goes to the layer in use | `connect-mixer-sandbox.py <work-dir> --stock preview`: repaired when "list on Layer B" is loud on the second output | - |
| The unit works though nothing moves: hidden waveforms and hidden "please wait" wheels go on turning | measured 5.4.0; read 5.0.4, 5.3.0 | 791, 792 | UI `Spinner.qml`; Web Console "Rest the screen while the deck view is hidden" | what cannot be seen stands still | pack build | - |
| Every waveform is built twice at a start | measured 5.4.0 | 1133, #461 | UI `Waveforms.qml` | only the one that is shown | pack build | - |
| Streamed lists scroll less smoothly: hidden buttons are built again for every row | measured 5.4.0 | 987, #499 | UI, the track list | they are built when a row is swiped | pack build | - |

## Known, not repaired

| What the DJ notices | Seen in | Issue |
| --- | --- | --- |
| SC LIVE 4: microphone and AUX reach the master 40 to 60 ms late, with a second copy behind | reported since 2023; not measured by us | #336 (S2) |
| SYSTEM ONE: all buttons, lights and platters stop now and then, the screen goes on | reported 2026; it may be the hardware | #336 (S21) |
| Drives in the Mac format (HFS+): no preview, and changes made on the unit do not last | reported 2021. EngineX has its own way for such drives (row 430) | #336 (S14) |
| A linked unit's drive is missing in the sources when both units were switched on at the same moment | seen once on two SC5000, 5.3.0; not tried with the official software alone. Restart the unit that misses it | - |
| Covers can disappear after songs were removed from a drive: the software deletes the picture files that one of the drive's databases no longer needs, though the library, the history and two more share the folder | read 5.3.0, the same statement is in 5.4.0; never seen happening | #584 |
| A LOAD that is pressed in the very moment in which the song before it is put on the deck is ignored; press it again | seen 5.4.0 on a test bench, SC6000 | - |

## Repairs without a check of the official software

Our debt: for these a new official version cannot be asked quickly whether it still has the bug. The ones where most is at stake come first.

1. **The master goes silent after a pop** (437): never reproduced; needs a bench in which the sound card stops.
2. **The library is damaged during a set** (465): nobody knows what damages it.
3. **Hangs at the start after a power cut** (7, 502): known how to do it by hand, only done with 5.3.0; belongs into a script.
4. **A drive is pulled while a playlist is removed or dragged** (955, 956, 974): it was measured by hand; there is no script that does it with the official software alone.
5. **LINE throws the song out** (765) and **Instant Double misses the other unit's deck** (480): only our side is tested.
6. **Red songs, double entries and vanished playlists after a sync** (406, 453, 454, 466, 429), **a library that is not opened** (147), **missing covers** (428, 543), **the history that only
   grows** (426), slow playlists of a big library, the rekordbox update that adds nothing, folder names that end with a space: the tests begin with a damaged library and check our repair,
   not what the official program does with it.
7. **Refused songs and logins of TIDAL** (923, 477, 625, 601): needs the official program against a stand-in for TIDAL, without our service.
8. **Wi-Fi and cable** (192, 193, 425, 258), **the touch screen of the SC6000** (582), **the sleeping drive of the PRIME 4**: need the real unit.
9. **Stems pads on a slow drive** (1013, 1026): only the code check. The sound needs a switch of its own for this repair, or a drive whose Stems the official software takes.
10. **Flanger, clicks of the effects, Sync Time**: small, could be measured in the sound.
11. **The slow unit after hours** (EOS-05): needs a bench that runs for hours with the official software.

A repair that is missing here belongs here: add it with the next change that touches it.
