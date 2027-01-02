# EngineX OS 5.4.0.6 Release and Issue Fix Record

- **Published**: 2026-12-30T03:29:56Z on the maintainer's word, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.6>, titled "EngineX OS 5.4.0.6", Latest; tag `v5.4.0.6` = commit `22c94db428423dc5037630199bd84a70da89d0ef`. Checked after the upload: 23 assets, every asset digest equal to `SHA256SUMS.txt` (and to the two signature files' own SHA-256); the downloaded `SHA256SUMS.txt`, `SHA256SUMS.txt.sig` and `RELEASE-TAG.txt` byte-identical to the build; `enginex-sign --verify --tag v5.4.0.6` exit 0, and the same list under the tag `v5.4.0.7` refused.
- **Release tag in the manifest**: `v5.4.0.6` (new version; `newerVersion` sees `5.4.0.6` as newer than `5.4.0.5` and every `v5.4.0.5-rN`).
- **Scope**: `v5.4.0.5-r10` → `v5.4.0.6`. For decks on an earlier 5.4.0.5 build it also carries every r2 to r10 change (see `docs/ISSUE-FIXES-5.4.0.5.md`).
- **Build commit**: `22c94db428423dc5037630199bd84a70da89d0ef`, a fresh worktree of the pushed test branch, `RELEASE_TAG=v5.4.0.6` right before `build-release.sh 5.4.0.6 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`. Images, installers and tag are the same commit. Five earlier complete builds, one of 27, three of 29 and one of 30 December, were candidates and were never published: the second one had passed all seven gates when the check of the Mods found row 1534, the third one too when the pitch at -20 % showed row 1535, the fourth one was signed when the code check of `#610` changed the code once more (rows from 1536 on), and the fifth one had passed all seven gates when the list of Mods got the present name of an author and row 1676 was found; two builds of 29 December stopped by themselves because the first-generation images kept less than 16 MiB free (row 1533). Between the tag and `main` lie only tests and texts.
- **Rollback point**: tag `v5.4.0.5-r10`.
- **Artifacts**: 20 release artifacts (`16 *-Update.img` [8 Gen-1 + 8 Gen-2] + `4 EngineX-Installer-5.4.0.6-*`), plus `RELEASE-TAG.txt`, `SHA256SUMS.txt` and `SHA256SUMS.txt.sig` (23 files).
- **Signature**: `SHA256SUMS.txt.sig` (Ed25519), made with the release key on its own host; verifies with the built-in key and under this tag only.

---

## 1. Change & Issue Fix Summary (`v5.4.0.5-r10` → `v5.4.0.6`)

The user-visible text is in the GitHub Release notes for `v5.4.0.6`. Row numbers refer to the integrated regression checklist.

| Topic / Issue | Scope | Regression row | Commit | Real-deck status |
| --- | --- | --- | --- | --- |
| **#571, second generation: a press of VIEW counts from the EngineX picture on, not only in the last three seconds** | `rootfs-overlay/etc/enginex/engine-ui-guard`, `tools/az01-packer/build-data-bundle.py`, `tests/test_computer_mode_start.sh` | 1357 | 51304c0c2, 0fbe83caf, c04841a93, 4178b24aa, f1376561f | `With VIEW` on a Mixstream Pro Go |
| **#506, a deck beside a turning control record says why it does not follow** | `tools/dvs/dvs_why.h`, `tools/dvs/dvsd.c`, `pkg/webui/dvs_log.go`, `pkg/webui/logs.go`, `pkg/webui/ui_settings.go`, `pkg/webui/index.html`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv` | 1358 | 0ae87819c, afc7540b8, aa3636b55 | what the owner's CH4 is like the next time |
| **#579, our beats reach a CDJ with the sound, after every PLAY and on every model** | `pkg/webui/link_unit.go`, `pkg/webui/link_unit_test.go`, `pkg/webui/shadow.go`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/test_beat_place.py`, `tools/az01-packer/link-beat-check.py`, `tools/az01-packer/test_ui_mod.py` | 1359 | 8af6e05e2 | a unit's own sound card beside a CDJ's: the 11 ms (32-bit) and 4 ms (64-bit) between picture and sound are measured on the bench |
| **#579, SYNC on a deck of ours follows a CDJ that is MASTER** | `pkg/prolink/follow.go`, `pkg/prolink/follow_test.go`, `pkg/prolink/export.go`, `pkg/webui/link_follow.go`, `pkg/webui/link_follow_test.go`, `pkg/webui/link_unit.go`, `pkg/webui/shadow.go`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/test_link_follow.py`, `tools/az01-packer/link-beat-check.py` | 1360, 1361 | 8a9571ee3 | a CDJ on a table (its owner has not tried it); two units of ours together with a CDJ; Sync Mode Bar beside the player's own software (measured in the simulation only) |
| **#579, beats of a CDJ that come all at once do not move a deck (test)** | `pkg/prolink/follow_test.go` | 1360 | b795b66e3 | nothing |
| **#579, the answers in the test are those of a CDJ-3000's software, not of a player on a table (wording)** | `pkg/prolink/dbcategories.go`, `pkg/prolink/dbcategories_test.go`, `pkg/prolink/prolink_test.go`, `pkg/prolink/testdata/cdj3000-answers.json` | - | 274d2467e | nothing |
| **playalong: a song of the DJ's own server, NetEase or SoundCloud is on the deck while it still comes in, with its hot cues, loops, SYNC and jumps** | `pkg/webui/play_along*.go`, `pkg/analyzer/coming.go`, `tools/ui-mod/play_along.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/jobs.go`, `pkg/webui/tidal_gateway.go`, `pkg/providers/line_retry.go` | 1362–1367, 1371, 1372, 1375 | 7c2d5fb33, 5d8196e75, be3f42200, 13ae4a741, tests b3d844ff7, 1c1670a75 | a real unit on a slow Wi-Fi with SoundCloud, NetEase or a server |
| **playalong: a deck says when the network is slower than its song, or when the rest of a song did not come in** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv`, `pkg/webui/ui_settings.go` | 1369 | f6c7a4062 | the words on a unit |
| **playalong: a page that a server sends instead of a song is not kept as one** | `pkg/providers/selfhosted.go`, `internal/soundfile/sound.go`, `pkg/webui/jobs.go` | 1368, 1373 | 7872869e7, b0e0e42e8 | a server that answers with a sign-in page |
| **playalong: a song's cover is fetched beside the song and not behind it** | `pkg/webui/tidal_gateway.go` | 1370 | 11cbef2e3 | none |
| **playalong: a song whose analysis came after it had been played has it in the history** | `pkg/dbhealer/history_analysis.go`, `pkg/dbhealer/db.go`, `internal/cli/guardian_edits.go` | 1374 | fa7165836, 4d8615733 | the history of a unit that plays new songs from a server |
| **Auto Mix says which fader it is waiting for** | `tools/ui-mod/auto_mix.qml`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv`, `tools/az01-packer/auto-mix-driver.py` | 1376 | 3adbd59a8, f88f1434a, f80470e56, 9558bf38f | the line on a unit with a mixer |
| **A song that starts while one of our loads is on its way keeps playing (#536)** | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/build_packs.py`, `docs/remote-load-api.md`, `tools/shadow-twin/check_locked_deck.py` | 1377 | 4c972770c, 0ecb1907f | the slow stick on a unit |
| **#587, Open Decks Manager by AEON for all 16 models, in the Mod list** | `docs/mods/src/open-decks/`, `docs/mods/registry.json`, `tools/mods/build_official_mods.py`, `tools/shadow-twin/check_open_decks.py`, `tools/shadow-twin/twin.py` | 1378 | 15593bb7f | the other models than SC LIVE 4 |
| **A rekordbox stick that is full to its last MB shows its songs, from a library on the unit** | `pkg/bridge/noroom.go`, `pkg/bridge/mount.go`, `pkg/bridge/writeback.go`, `internal/cli/rbbridge.go`, `internal/cli/rbbridge_import.go`, `tools/edisksd-hook/edisksd_hook.c`, `pkg/webui/media_prompt.go`, `tools/ui-mod/build_packs.py`, `tools/ui-mod/i18n.tsv` | 1379–1385 | 351294e3b, e41023a93, 046d94737, 8e6fd5f53 | a stick filled up on a computer: songs, a hot cue, Eject, again; then with room |
| **A damaged number of cues or loops is an error and never fewer cues** | `pkg/enginedb/display.go`, `pkg/enginedb/enginedbtest/damaged.go`, `pkg/webui/hotcues.go` | 1386, 1387 | a651b73fc, 0051b44de | none |
| **Loading a song and ejecting adds no memory cue to rekordbox's files** | `pkg/bridge/writeback.go` | 1388 | 5ca359ac8 | a real rekordbox 7 stick with a song without a grid and a memory cue |
| **A Stems FX pad press while the deck reads a block keeps its echo** | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/test_stem_fx_hook.c` | 1389 | ef1b8330e | by ear on a unit |
| **discussion 554, Track Gain on Load: readings found again after a new export; FAT32 and the time zone; a pulled card** | `pkg/analyzer/loudness_byfile.go`, `loudness_sidecar.go`, `pkg/webui/track_gain_refind.go`, `track_gain_queue.go`, `track_gain_backfill.go`, `track_gain_drive.go` | 1390–1392 | 4137d6b77, d6c8d30f2 | an SC LIVE 4 whose card was exported anew |
| **Linked players: a lane stays while the other player's screen is busy (found in simulated DJ sets)** | `pkg/webui/shadow.go`, `engine_watch_linux.go`, `tools/shadow-twin/dj_set.py` | 1393 | 47fc4cbdb, 12943a06b, 2f5b180dd, 13c7127aa | none reported by an owner |
| **#590, Auto Mix: a deck whose song was played before is free; SYNC lit by the DJ; one line in the log** | `tools/ui-mod/auto_mix.qml`, `pkg/webui/auto_mix.go`, `tools/az01-packer/auto-mix-driver.py` | 1394–1396 | e32afa06b, 6ff9ba7f2 | its reporter's Mixstream Pro Go |
| **A drive that is missing from Source, a song without its cues after a load while the drive was out (found while hunting)** | `tools/ui-mod/engine_ui_hook.c`, `tools/az01-packer/*-sandbox.sh` | 1397 | 52f34f0d2, f18d81db3 | none reported by an owner |
| **Loudness values found again by the file: only for their own songs, and measured at the first LOAD (discussion 554; found by the last reading)** | `pkg/webui/track_gain_refind.go`, `track_gain_queue.go`, `pkg/analyzer/loudness_*.go` | 1398–1399 | 234be1a9c | none reported by an owner |
| **A damaged beat grid or overview no longer takes the unit down** | `tools/ui-mod/field_guard.h`, `engine_ui_hook.c` | 1400 | 897b372e8, ac1ba65c8, bc8ca4985, f994199d0, 097ceede4 | none reported by an owner |
| **Loudness values: a new library on a known card is seen at once (discussion 554; found by the public tests)** | `pkg/webui/track_gain_drive.go` | 1401 | 4035397fb | none reported by an owner |
| **Loudness values found by the file: once heard, no other unit measures them again (discussion 554)** | `pkg/analyzer/loudness_drive.go` | 1402 | 892d9ead8 | none reported by an owner |
| **#517, Automix DJ 3.3.2 by LoxlC in the Mod list** | `docs/mods/packages/automix-go-3.3.2.tar.gz`, `docs/mods/registry.json`, `tools/mods/build_official_mods.py`, `docs/mods/test_mods.py` | 1403 | 78fc37106, b07539510, 1dd78f60b | a real PRIME GO, by its author |
| **The Mods' packages are rebuilt and compared by the automatic tests** | `internal/soundfile/sound.go`, `pkg/providers/selfhosted.go`, `tools/dev/suites.py` | 1404 | 0fc14d7c8 | - |
| **#506, #333: Key Lock on a record holds through dust, pops and a run-down; SLIP the same** | `tools/ui-mod/dvs_run.h`, `tools/ui-mod/dvs_slip.h`, `tools/ui-mod/engine_ui_hook.c` | 1405 | cad97351b | the reporters' PRIME 4 and PRIME 4+ |
| **#506: with DVS on Deck 1 to 3 of PRIME 4 / 4+ the level stays while mixing** | `tools/ui-mod/master_limiter.h`, `tools/ui-mod/mixer_inputs.h`, `pkg/webui/index.html` | 1406 | fcd820b1d | the reporter's PRIME 4 |
| **#506: and the headphones are as loud as ever at the end of Headphone Gain** | `tools/ui-mod/mixer_inputs.h`, `tools/ui-mod/engine_ui_hook.c` | 1407 | 0676ed6ee | the reporter's PRIME 4 |
| **#506: the log says when the screen stood still, and why** | `tools/ui-mod/screen_gap.h`, `tools/ui-mod/engine_ui_hook.c`, `pkg/webui/logs_export.go` | 1408 | 712b517b5 | the reporter's PRIME 4 |
| **A loaded song keeps its small waveform in the list of a rekordbox stick (found on the way to discussion 567)** | `tools/ui-mod/build_packs.py` (`Overview.qml`) | 1409 | a24bd2556, b3a2adc36 | nobody has reported it |
| **Discussion 567: a rekordbox stick's list on the linked player has its small waveforms** | `pkg/bridge/listwave.go`, `pkg/webui/rekordbox_list_wave.go`, `tools/ui-mod/rekordbox_browse.h`, `tools/ui-mod/rekordbox_list_link.h` | 1410–1413 | c8e938d21, aff8eb563, a3274ad85, 7868de7de, 660ca7a9a, 3f063ed84, 1f94e0167 | two linked units, the reporter's SC6000s |
| **Discussion 567: every unit knows its own Engine Link id from its screen, so a console with the stick answers without Console linking** | `tools/ui-mod/build_packs.py`, `pkg/webui/ui_settings.go` | 1414 | 8232d8fb7 | a console with a stick and a second unit |
| **#583: `Deck Role` 1 and 2 in the two-deck view keep both layers** | `tools/ui-mod/build_packs.py` (`FOUR_DECK_ENTRIES`) | 1415 | 461e46cd9 | the reporter's two SC6000M with an X1850 |
| **A song with a cover on a rekordbox stick is written into History (found beside discussion 567; our own fault since `v5.3.0.5-r2`)** | `tools/ui-mod/rekordbox_browse.h` | 1416 | 62f642224, 299a7fc6c | play three songs with artwork from a rekordbox stick for a minute each: all three are in History; nobody has reported it |
| **An SC5000 / SC6000 announces itself on the network when its software can answer, so an X1800 / X1850 that is already on gets tempo and beats of a player that was started or restarted (#583; an official bug)** | `tools/ui-mod/engine_ui_hook.c` (`hook_sendmsg`, `QApplication::exec`; the four players), `tools/ui-mod/hook_features.h` (`link-ready`), `pkg/webui/hook_features.go`, `pkg/webui/index.html` | 1417 | 7781c6075, cb572f2ab, 8b45c63d1 | the owner of a real X1850 is asked to restart both players beside the running mixer |
| **A temporary file of the streamed songs' list no longer stays behind after a power cut (found by ourselves)** | `pkg/deemixclient/fetch.go` | 1418 | 96880e236 | nobody has reported it |
| **#592: Stems from the Folder view found no song (the list's numbers went to the queue); found by the file in the drive's library instead, imported first if needed, with a sentence when it cannot be done** | `tools/ui-mod/build_packs.py` (`scStemFile`), `pkg/webui/tidal_gateway.go` (`stemsTrackID`), `tools/ui-mod/i18n.tsv` | 1419 | 612c41d2a, 609cffa69, d46ff4eda, 7ab7d9f88, be55e8cb2 | the reporter's PRIME 4+ (SD card and internal SSD) |
| **#464: with Key Lock on and the tempo a hair above 0 the clean track sound was 3.4 cents flat and rough: the stretcher is asked for a key higher by that hair and leaves the song as it is** | `tools/ui-mod/engine_ui_hook.c` (`keylock_key`, `hook_keylock_stretch`, `hook_keylock_tempo`), `tools/ui-mod/keylock_curve.h` | 1420 | d94d55140 | an SC5000M, the measurement of the report once more |
| **#591: Serato hot cues and saved loops from MP3 tags into the drive's library, on the Traktor import page (`Traktor` or `Serato`)** | `pkg/serato`, `pkg/id3tag` (ID3 reading shared with `pkg/traktor`), `pkg/enginedb/serato_import.go`, `pkg/offsetengine` (Serato timeline), `pkg/webui` | 1421 | f2bb07229, 61c764efb, f3fce07e8, fafba5b4b | the reporter's PRIME 4+ |
| **#593: a Stems removal that does not count says why (reason on the request, `detail`, one line in each log) instead of "the deck did not answer"; why the reporter's removal does not count is not known** | `pkg/webui/stems_manager.go` (`stemsVerifyProblem`, `stemsNoteCheck`), `tools/ui-mod/build_packs.py` (`scMgrVerify`, `scReTimeout`, `scMgrReport`), `pkg/webui/index.html`, `tools/ui-mod/i18n.tsv` | 1422 | e853a984d | a PRIME 4+ with an SD card library and an internal drive |
| **#593: a second try within a minute of a failed Recalculate or Delete asks again whether the files are gone** | `tools/ui-mod/build_packs.py` (`scMgrCheckRemoved`) | 1423 | 2017a068b | found on the bench; not the reporter's five tries (155 s or more apart) |
| **#505, #591: the import page's drive menu stood on `NAS` although a drive was plugged in** | `pkg/webui/index.html` (`renderDrives`) | 1424 | 44e37f5a4 | - |
| **#589: Mic FX (reverb, echo on the beat) on the three Mixstreams** | `tools/ui-mod/engine_ui_hook.c` (`mic_fx_site`, `mic_fx_process`), `tools/ui-mod/build_packs.py` (`scHasMicFx`), `pkg/webui/ui_settings.go` (`MicFX`) | 1425 | 2643f88f5 | a real Mixstream Pro Go (the reporter's): by ear, and that the microphone is where Engine reads it |
| **#589: no second effect where the mixer has no second microphone** | `tools/ui-mod/engine_ui_hook.c` (`mic_fx_process`) | 1426 | 6c764fc10 | - |
| **#593: a Stems removal that Engine does not answer says what Engine was doing.** (Until the code check it also set Engine's job controller going again; taken back: only Engine's own Turn Off stops it, and no unit ever showed it) | `tools/ui-mod/build_packs.py` (`scReJobState`, `scReTimeout`, `scMgrReport`), `pkg/webui/stems_manager.go` (the result's `detail`) | 1427 | 2611dddae | a PRIME 4+ with an SD card library and an internal drive |
| **#594: the source label beside the Stems icon can be hidden in the Web Console** | `pkg/webui/ui_settings.go`, `pkg/webui/settings_copy.go`, `pkg/webui/index.html`, `tools/ui-mod/build_packs.py` (`StemsIcon.qml`, `scShowStemsSource`) | 1428 | a6e3b55b1 | a real unit: that the title's new place reads well on its screen |
| **#582: shorter Stems FX echo** | `tools/ui-mod/stem_fx.h` | 1429 | 67ade1005 | a real unit, by ear: the length in a mix |
| **#582: the official arrow choice on the 32-bit models with arrows** | `tools/ui-mod/build_packs.py` (`StemFxBehavior.qml`, `scStemsFxArrow`) | 1430 | a273d907b | a real unit with arrow buttons: both choices |
| **#464, Key Lock keeps the key at every tempo, with no second movement after a tempo step; two places where its sound was read beside the memory** | `tools/ui-mod/keylock_turns.h`, `tools/ui-mod/keylock_curve.h`, `tools/ui-mod/keylock_grid.h`, `tools/ui-mod/engine_ui_hook.c` (`keylock_turn`, `hook_keylock_need`, `hook_keylock_curve`, `hook_keylock_place`), `tools/az01-packer/track-sound-driver.py` | 1431 | 14d8ee0b6, 5e6496f24, 7183829ae, aa9d2aa9b, cd7283c81, 16d501f0d, 8883a8c80, 66447f78e, 27307733a, 3583504ef, cf20af892, e3525d7aa, e446ef85a | a tuner on a real unit, and the DJ's ears on long pads with Key Lock |
| **Discussion 567: stars given on the unit go back into both rekordbox libraries of the stick; changed on both sides they are rekordbox's** | `pkg/bridge/writeback.go`, `writeback_files.go`, `stars.go`, `pkg/rekordbox/pdb_rating.go`, `sqlite_write.go`, `pkg/enginedb/library.go`, `pkg/webui/index.html` (the hint) | 1432–1434 | 68214ec8e, 4a68e57c2, b491154ef, d9a409753, 4ac9435a3, 511a5d8b3, b91077f50 | rekordbox on a computer (Update Collection) and a CDJ: whether they take the stars over |
| **#505: `Browse` for the folder of the Traktor / Serato import; the chosen folder is matched as the drive's file system sees it** | `pkg/webui/traktor_folders.go`, `pkg/enginedb/traktor_import.go` (`folderFilter`), `pkg/webui/index.html` | 1435, 1436 | 3b5d0f0bb | the reporter's PRIME 4+ with their own drive or NAS |
| **#578: the Sweep FX and the crossfader do not end Auto Mix** | `tools/ui-mod/auto_mix.qml` | 1437 | 690ee1750 | piatekdamian08-lang (PRIME 4 G2); maintainer's decision 2026-12-27 |
| **#578: Back to Own BPM `Auto` and `2 Bars`, Auto Mix Length `16 Bars`** | `pkg/webui/auto_mix.go`, `tools/ui-mod/auto_mix.qml`, `tools/ui-mod/build_packs.py` | 1438 | 0681de5e4 | maintainer's decision 2026-12-27 |
| **#578: Auto Mix Style `EQ`** | `tools/ui-mod/auto_mix_eq.h`, `tools/ui-mod/auto_mix.h`, `engine_ui_hook.c` (`auto_mix_piece`, `auto_mix_one`), `pkg/webui/auto_mix.go` | 1439 | 802a489de | maintainer's decision 2026-12-27; order of the mix by @LoxlC |
| **#578: a deck emptied or reloaded on its way back keeps no in-between tempo (since r8)** | `tools/ui-mod/auto_mix.qml` (`scAmWaysLeft`, `scAmWayBack`) | 1440 | 5e87d52cd | found by the real-Engine cases `back` after `tempo`; the base does the same |
| **#595: Sync Guard Tolerance let half and double time pairs through, which Engine plays at +100 % or -50 %** | `tools/ui-mod/build_packs.py` (`scSyncGuardBlocks`, `scMainSyncGuardBlocks`, `scSyncGuardBlocksLoad`) | 1441 | 90fa7462b | found by @djkavika (PRIME GO); official and ours measured side by side on JP11 and JP21 |
| **#470: a streamed song keeps its hot cues, cue point, loops and grid when it is loaded with its Stems** | `pkg/webui/stems_carry.go`, `stems_carry_sound.go`, `stems_lists.go`; `tools/ui-mod/stems_carry.h`, `engine_ui_hook.c` | 1442 | f4d34fa27, 6e8c89e88, cee3bcd38 | the reporter's PRIME GO+ with real TIDAL |
| **#578: the song that is ready on a free deck is the next one, from where the DJ left it** | `tools/ui-mod/auto_mix.qml` (`scAmTheirs`, `scAmPrepared`), `pkg/webui/auto_mix.go` (`planFrom`) | 1443 | 7233ba045 | maintainer's decision 2026-12-27 |
| **#578: Auto Mix Style `EQ Light`** | `tools/ui-mod/auto_mix_eq.h` (`sc_am_bass_of`), `tools/ui-mod/auto_mix.h`, `pkg/webui/auto_mix.go` | 1444 | ea9335b4a | maintainer's decision 2026-12-27 |
| **#590, #578: Auto Mix Range** | `tools/ui-mod/auto_mix.qml` (`scAmWiden`, `scAmRangesBack`), `pkg/webui/auto_mix.go`, `tools/ui-mod/build_packs.py` | 1445 | bbd9a54d4 | maintainer's decision 2026-12-27 |
| **#545: Delete Stems for streamed songs, on the held song and in a service's `Stems` list** | `pkg/webui/stems_streamed.go`, `stems_manager.go` (`stemsDeckResult`), `tools/ui-mod/build_packs.py` (Track Info, swipe, `scReStreamed`) | 1446 | 92126f6c8..35098cb77 | wish of an SC LIVE 4 owner (discussion 554) and the maintainer's order of 2026-12-27 |
| **The linked player got nothing of rekordbox's by file: the drive's name on the network has its socket behind the label** | `pkg/webui/rekordbox_link_file.go` (`volumeFile`), `pkg/webui/shadow_wave.go` | 1447 | 34c92d033 | the maintainer's two SC5000 (log of 2026-12-27) |
| **#579: the list of streamed songs for a CDJ is made anew when only their number changed** | `pkg/webui/cdj_streams.go` (`stampOf`) | 1448 | 9ecc225f5 | - |
| **#506: a known record is not called "not recognised" for a moment without a place** | `pkg/webui/index.html`, `pkg/webui/console_dvs_status_test.go` | 1449 | f2cd94936 | ArthurEschner (PRIME 4) |
| **The log line about a gap in the sound says at which clock the processor ran** | `tools/ui-mod/sound_gap.h`, `tools/ui-mod/engine_ui_hook.c` | 1450 | 63ecd5cd3 | the next log of a unit with a gap |
| **A slow rekordbox stick in the other player: its rows have as long as those of a stick in this player** | `pkg/webui/rekordbox_link_ondemand.go`, `tools/ui-mod/rekordbox_stage.h` | 1451 | 4d8796f51 | the maintainer's two linked SC5000 |
| **#470: the corrected beat grid stays on the copy with Stems at its first load (Engine's loader could read the copy before it was filled)** | `tools/ui-mod/engine_ui_hook.c` (`rbx_bind_text`), `tools/ui-mod/stems_carry.h` | 1452 | 0e7050b9f | the reporter's PRIME GO+ |
| **#470: what the DJ sets on the copy with Stems is on the streamed song again after Delete Stems, and follows it again** | `pkg/webui/stems_carry_pairs.go`, `stems_carry.go`, `stems_manager.go`, `tools/ui-mod/stems_carry.h` | 1453 | cb1b1d03f, 102b30288, 9e0a282eb | the reporter's PRIME GO+ with real TIDAL |
| **Linked players: the shadow deck's large waveform is the one of the player that plays the song (the maintainer's two SC5000; only some songs)** | `pkg/webui/shadow_wave.go`, `shadow_engine_wave.go`, `shadow_analysis.go`, `shadow.go`, `pkg/enginedb/peaks_guess.go`, `tools/ui-mod/engine_ui_hook.c` (`wf_fill_copy`), `wave_share.h` | 1454 | d3616d671, 6702ba470, e42bd71c2 | the maintainer's two SC5000 with the songs of 27 December |
| **Auto Mix: a screen that stands still for a moment no longer takes a transition off the beat or leaves two songs playing; a new streamed song is no hand; a song loaded where another one ran out is not left out (discussion 554: streamed songs that were not beatmatched at first; found on the bench)** | `tools/ui-mod/auto_mix.qml` (`scAmTick`, `scAmKeepBook`, `scAmArmed`, `scAmMix`, `scAmClose`, `scAmHush`, `scAmBeforeTold`) | 1455–1457 | a279e08d2, bad6590bd, 88dc5860b, 4c6790fd9 | the reporter's SC LIVE 4: whether this was the reason there; the log of the next version says it for each mix |
| **The knob and BACK on every window: Instant Double of a player, recording, lighting, Engine Connect, sign-ins, sort menu (the maintainer's SC5000: "tapping the knob does nothing, and the back button does nothing either")** | `tools/ui-mod/build_packs.py` (`ScRemoteDeckPicker`, `ScAnyWindow`, `scPickMarked()`, `scCloseWindow()`), `tools/az01-packer/ui-monkey-probe.qml` | 1458 | 7a07b8206, b40602b90 | the maintainer's SC5000 |
| **The start film of the first generation comes to its end (the maintainer's SC5000: "only displays the first few seconds and never plays through to the end")** | `rootfs-overlay/etc/systemd/system/enginex-start-film.service`, `tools/bootvid/start_film.h`, `tools/ui-mod/bootvid_hook.h`, `splash_anim.py`, `build_packs.py` (`SPLASH_STAYS`), `tools/az01-packer/build-release.sh` | 1127 | 63d45e9ff | the maintainer's SC5000: film the start from power-on to the decks |
| **The on-screen keyboard has ě and ů (an owner's PRIME 4+: "Only ě and ů are missing")** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/keyboard_layouts/en_US/main.qml` | 1459 | b12bf82ec | an owner's PRIME 4+ |
| **`start-stems.sh`: Stems for a drive, question by question (written by jacekruf, PRIME 4 G2)** | `tools/stems/start-stems.sh`, `tools/az01-packer/build-installer.sh` | 1460 | c2e44cc74 | an owner's Linux computer |
| **The rating window says what made the Stems, and in which quality (asked for by apiccione76, SC LIVE 4)** | `tools/ui-mod/build_packs.py` (Track Info), `pkg/webui/tidal_gateway.go`, `pkg/webui/deck_track.go` | 1461 | 671e45195 | not yet on a unit |
| **A Traktor record of the second generation runs evenly and at its speed, and its place is right, also straight from the cartridge on a microphone input (mazyngaz, PRIME 4 and PRIME 4+: "wow and flutter")** | `tools/ui-mod/dvs_motion.h`, `tools/ui-mod/dvs_curve.h`, `tools/dvs/dvs_decoder.c`, `tools/dvs/tc_synth.h`, `tools/ui-mod/engine_ui_hook.c` | 1462–1463 | 721afe0df | not yet on a unit |
| **The log of a PRIME 4 / 4+ says how its mixer stands (ArthurEschner: CUE of a channel on LINE heard at the Main output; its cause was not found, and nothing you hear changes)** | `tools/ui-mod/mixer_inputs.h`, `tools/ui-mod/engine_ui_hook.c`, `rootfs-overlay/etc/enginex/engine-ui-guard` | 1464 | 05b9221c2, 0bcd8e576, 59b80537f | not yet on a unit |
| **A re-release has its number in the names of its files, and the installer picks the file that its signed list names (apiccione76)** | `tools/az01-packer/{build-release.sh,build-installer.sh,build-data-bundle.py,check-release-manifest.sh}`, `cmd/enginex-installer/main.go`, `tools/site/release_links.py`, `docs/site/content.js`, the three READMEs | 1465–1466 | c1c5cd9bc | tried on the official software of three models, not on a unit |
| **Insertions of drives with normal and very large libraries: what was in order is not looked at again, edits always go in, a check that cannot end is not begun every time** | `pkg/dbhealer/{checked,db,performance,own_analysis,artwork,paths,snapshot}.go`, `pkg/enginedb/pending.go`, `pkg/rbstate/readahead.go`, `docs/engine-guardian.md` | 1467–1469 | 249beca0d, efda03972 | measured on a slowed drive with the unit's own program, not on a unit |
| **Quick playlist switching with three buttons at the top of the library, like the G2 (asked for by a PRIME 4 owner and a second owner, #601)** | `tools/ui-mod/build_packs.py` (PLAYLIST_BUTTONS, status bar of the library), `pkg/webui/ui_settings.go`, `settings_copy.go`, `index.html`, `tools/ui-mod/i18n.tsv` | 1470–1472 | 2861dd917, 9fc2873f1, 392982c13 | not yet on a unit |
| **The lane of a resting deck of the other player went on saying OFFLINE after this player's own screen had been busy (the maintainer's two SC5000: "it still shows as disconnected. If I go back out and come back in, it shows connected again")** | `tools/ui-mod/build_packs.py` (`SHADOW_LAYER`), `tools/shadow-twin/check_offline_mark.py` | 1473 | 784582b88 | the maintainer's two SC5000 |
| **The newer models' clock came down to 1.2 GHz since 5.3.0.5-r2, which nobody had decided for them (found while looking for the reason of the gaps on an SC LIVE 4, discussion 554)** | `rootfs-overlay/usr/local/bin/enginex-perf-tune` | 1474 | d4570ba50 | the owner's SC LIVE 4 |
| **Two Mods on one screen: one Mod's start and stop step was lost (found while trying the community Mod Track Tags beside others, #603)** | `internal/qmlpage/carry.go`, `pkg/mods/carry.go` | 1475 | 744cba23b, 070368a05 | not yet on a unit |
| **With Show Linked Player on, a player's Shift + Eject unloaded nothing** | `tools/ui-mod/build_packs.py` (the pack's `Media.qml`) | 1476 | c718021d6 | the maintainer's SC5000 |
| **The knob stood in the empty list of a linked player that had gone or restarted (official fault, 1 of 6 tries on the official software, too)** | `tools/ui-mod/build_packs.py` (the pack's `EmbeddedFocusAreaStateProperty.qml`), `docs/OFFICIAL-BUGS.md` | 1477 | 4c6b392f3 | the maintainer's two SC5000 |
| **Auto-Gain got +9 dB for every song on PRIME 4 and 4+, and less of the same on PRIME 2, GO, GO+, SYSTEM ONE and the Mixstream Pro Go's speakers** | `tools/ui-mod/master_limiter.h`, `tools/ui-mod/engine_ui_hook.c` (`auto_gain_full_of`) | 1478 | b1b877c8e, 00a7d7518 | a PRIME 4 and a PRIME 2 |
| **Auto-Gain pulled up the end of a song that fades out** | `tools/ui-mod/master_limiter.h` | 1479 | 3038092db | any unit with a mixer |
| **Auto-Gain took back what MASTER, Booth, the headphone knob and the speakers' level turned down** | `tools/ui-mod/engine_ui_hook.c` (`install_gain_knobs`) | 1480 | 372d22849, 00a7d7518 | an SC LIVE 4 |
| **A PX delay time in milliseconds came too early with Spiral and Pitch Echo** | `tools/ui-mod/pioneer_ms.h` | 1481 | 40b9cf89c | a PRIME 4 |
| **Apple Music (EngineX) played nothing without a helper program** | `pkg/webui/jobs.go` (`acquireAppleMusic`), `pkg/webui/tidal_gateway.go` | 1482 | 8797351ab | not yet on a unit |
| **The wrong song in a playlist from a drive's fifth insertion on** | `tools/ui-mod/build_packs.py` (`root.scExactId`, `Select.qml`, `TrackList.qml`) | 1483 | dfacb39eb | played in the software of the SC LIVE 4 and the SC5000 at library numbers 16, 40 (and 200); not yet on a unit |
| **Stems, Re-analyze and Delete Stems hit a neighbouring song from a drive's fifth insertion on** | `tools/ui-mod/build_packs.py` (`scExactNumber`, `scExactAddress`, `scReParse`) | 1484 | 942a193fd | played with a finger in the software of the SC LIVE 4 and the PRIME 4 at library numbers 16 and 40, 20 of 20 each; Analyze Playlist and streamed rows by unit tests only; not yet on a unit |
| **The Mod Track Tags 1.0.1 (#603) in the Mod list** | `docs/mods/src/track-tags`, `docs/mods/registry.json`, `tools/mods/build_official_mods.py` | 1485 | 21fe22cbf | on a unit by its author only (SC LIVE 4) |
| **A library that was being written when its drive went is made whole at the next insertion (#336, official fault)** | `pkg/dbhealer/indexes.go`, `pkg/dbhealer/rowcopy.go`, `internal/cli/guardian.go`, `tools/edisksd-hook/edisksd_hook.c`; how Engine writes is unchanged, rekordbox sticks and the unit's internal library are not covered | 1486–1487 | 06d9b932a, 45485d6fe, b9b49420b, ea1f7ab88 | 294 cards cut at every write of one session: 26 damaged before, 2 after one insertion, no value older than before; on a unit not tried yet |
| **`Recalculate` and `Re-analyze` with the Stems list on the unit's screen (#593; our own fault since #549)** | `tools/ui-mod/engine_ui_hook.c` (`stems_aside_note`, `stems_aside_ours`, `stems_old_back`) | 1488 | 43e507929 | the owner's steps in the software of PRIME 4+, SC5000 and PRIME 4: fails before, 4 of 4 after; not on a unit yet |
| **A rekordbox stick that was cut off while its library was written (#336; the first of the two is ours, the second how Engine writes)** | `pkg/bridge/rollback.go`, `pkg/bridge/aside.go`, `internal/cli/rbbridge.go`, `tools/edisksd-hook/edisksd_hook.c`; how Engine writes is unchanged | 1489–1490 | 814def53f, ad51cfa63, 74e93eefa | every write of three sessions cut once, sticks in order after one insertion before and after: update 123 and 168 of 168, first conversion 570 and 576 of 576, a DJ playing 1,058 and 1,082 of 1,111 (songs listed on 1,107); of the other 29: 25 keep a damaged index, page or one song's values behind a complete list, 1 an unreadable library behind an unchanged export, 3 a damaged file system; not on a unit yet |
| **Color FX that click when they begin, or when the knob jumps back to the middle (found by our own sound tests)** | `tools/ui-mod/pioneer_fx.h`, `tools/ui-mod/pioneer_ms.h`, `tools/ui-mod/colorfx/`, `tools/ui-mod/engine_ui_hook.c` (`cfxn_run`) | 1491 | 620764bf7, 73600c802 | tone tests before and after; the real software again after the merge; not heard on a unit |
| **Auto-Gain on SYSTEM ONE goes by a song's level** | `tools/ui-mod/engine_ui_hook.c` (`auto_gain_full_of`) | 1492 | 3a599a137 | measured in the official and in our software; not on a unit yet |
| **Stems from the Folder view and the Stems Manager after many insertions (our own tests)** | `tools/ui-mod/build_packs.py` (`scHighSlot`), `pkg/webui/stems_streamed.go` | 1493 | b99657094, 98ff0d4e7 | real software at library numbers 16 and 40, times on a card of 3,000 songs; not on a unit |
| **Memory held for Engine's blocked crash reporter (found by our own long runs)** | `tools/ui-mod/engine_ui_hook.c` (`telemetry-block`, one site for each program) | 1494 | 70adcd670 | the official software, ours before and ours with the block off side by side; not on a unit |
| **A hot cue lost on two linked players with the same song (#606)** | `tools/ui-mod/build_packs.py` (`scShadowOwnCues`), `pkg/webui/shadow.go` (`ownFile`) | 1495 | a4822265b | the official software, ours before and ours now played the same steps on two linked SC5000: four rounds with the cable out, eleven quick presses, nine calm ones; not on two real units |
| **A Mod switched on in Performance Mode Club started (#606)** | `pkg/mods` (`HoldWhile`), `pkg/webui` | 1496 | 6eee50c7f | tests with a real script; 48 windows of ten seconds recorded while the mode was switched, on four models: no gap in the sound |
| **Web Console: a turntable's reason was gone between two beats (#606)** | `pkg/webui/index.html` | 1497 | 54de1c3a1 | the page's own function with the unit's answers, before and after |
| **Silent Cue did nothing on ten models with a Censor button (#606)** | `tools/ui-mod/engine_ui_hook.c` (`silent_cue_board_for`, `sc_jp24_config`), `tools/ui-mod/build_packs.py` | 1498 | f45fef8d9 | the recorded sound of the real Engine on every model; not on a real unit |
| **Two linked players stayed apart after short network hiccups (#606)** | `tools/ui-mod/engine_ui_hook.c` (`sc_tcp_harden_fd`) | 1499 | 393f82d70 | seen in the 24-hour set, once in 48 breaks; two linked players with their real software through breaks of 3 and 10 seconds: with the limit the pair came apart twice in ten breaks, without it all five short ones left it together (after ten seconds both have MASTER and SYNC is pressed again, official too); 160 connections alone through breaks 16 minutes apart, on Linux 6.12 and 7.2: none ended; not on two real units |
| **A genre, comment or label typed on the unit reached the drive's library only at its next insertion into a unit; an edit that was kept nowhere was called queued (#606)** | `tools/edisksd-hook/edisksd_hook.c` (`save_waiting_edits`), `pkg/webui/queued_edits.go`, `pkg/webui/track_metadata.go`, `tools/ui-mod/build_packs.py` | 1500–1501 | cc9e12daa | played in the real Engine of SC5000, PRIME 4, SC LIVE 4 and PRIME 4 G2 with our mount hook and service: typed, ejected in 0.6 to 0.7 s, the stick read outside the unit has the new genre and nothing waits; pulled instead, it is there after the next insertion; not on a real unit |
| **An import of Traktor or Serato cues while Engine still had the old analysis of a replaced file noted the song as done for good (#606)** | `pkg/enginedb/traktor_import.go` (`applyTraktorJob`) | 1502 | fb87cd3f8 | Go test that fails on the old code; not on a real unit |
| **Two folders of a WebDAV server whose names differ by a percent sign were one folder for the import of cues (#606)** | `pkg/webui/traktor_import.go` (`traktorNASRemotes`) | 1503 | a8cfde89e | Go test that fails on the old code; not on a real server |
| **A song that Engine had analysed without marking it stayed without BPM and key in the History (#606)** | `pkg/dbhealer/history_analysis.go` (`analysedRow`) | 1504 | 243190036 | Go test on libraries made by hand after the real rows; not on a real unit |
| **Auto-Gain's switch moved the level by up to 9 dB from one sample to the next (#606)** | `tools/ui-mod/engine_ui_hook.c` (`hook_master_output`), `tools/ui-mod/master_limiter.h` (`sc_gain_planar`) | 1505 | 83651ecb1 | C tests on the output of the sound callback, 32 and 64 bit; not by ear |
| **A thump every four seconds in Stems that are played while they are made, with Key Lock on (#606)** | `tools/ui-mod/live_stems.h` (`ls_goes_on`, `ls_transition`) | 1506 | 8bf2ba3f4 | measured on the recorded sound of the real Engine of SC5000, SC5000M and SC6000 before; the repair by a C test on a continuous tone over 5 pieces, 9 block sizes and 5 lengths; not by ear on a unit |
| **An answer in the Web Console could reach another stick with the same name, an import could lose its folder, Relocate could include a newly inserted drive and a copy could change destination (#606)** | `pkg/webui/index.html`, `pkg/webui/drive_mount_linux.go`, `pkg/webui/drop.go`, `pkg/webui/relocate.go`, `pkg/rbstate/hold.go`, `pkg/bridge/writeback.go` | 1507–1510 | ded2eae1b, 7f383ccbf | The six page reports no longer reproduce. Two exFAT images with the same label at the same place, one after the other, on the built service. The first upload reached the first drive. Eight stale requests returned 409 and every file on the second drive matched byte for byte after a read-only remount. No physical unit tested |
| **Songs of a NAS with more than 5,000 were not found by the search (#606)** | `pkg/providers/selfhosted_smb.go` (`smbWalkCache`, `smbSearch`), `pkg/providers/webdav_walk.go` (`filenameSearch`) | 1511 | 892ea713b | found in the real Engine of an SC5000 with a NAS of 5,002 songs, the same in r10; the repair by a Go test against a real SMB server; not on a real NAS |
| **#606: a song cued before Auto Mix is chosen started at its Cue point** | `tools/ui-mod/auto_mix.qml` (`scAmPlaces`, `scAmMovedSinceLoad`) | 1512 | 6194876b1 | real SC PRIME 4 and SC6000 software: cued at 30 s, not moved, and a never-analysed song cued at 30 s; not on a real unit |
| **#606: a song previewed for over a minute was loaded over** | `tools/ui-mod/auto_mix.qml` (`scAmKeepBook`, `scAmWasPlayed`) | 1513 | ead48915d | real SC PRIME 4 software: 65 s with the fader down read as not played (65.2 of 65.3 s unheard) and that song came in next; not on a real unit |
| **#606: a tempo set right after a mix was taken back** | `tools/ui-mod/auto_mix.qml` (`scAmGlide`, `scAmClose`, `scAmTempoHanded`) | 1514 | b7d67920f | real SC PRIME 4 software with its panel fader at once and 0.5 s after the mix (95.000 BPM set and still there 9 s later); SC6000 software with a page write; not on a real unit |
| **#606: a mix broken off before it was heard left the next song at the old one's tempo** | `tools/ui-mod/auto_mix.qml` (`scAmBack`, `scAmPitchDue`) | 1515 | 57919a6f2 | real SC PRIME 4 and SC6000 software: paused at once and 0.5 s after SYNC lit, the waiting song played at its own 101 BPM (96 while the mix was set up); not on a real unit |
| **#606: a tempo set by hand after a wide mix was lost at the next load** | `tools/ui-mod/auto_mix.qml` (`scAmRangesBack`, `scAmClose`, `scAmLetGo`, `scAmGlide`) | 1516 | 4732b40ad | real SC PRIME 4 software with its panel fader and SC6000 software with a page write: set by hand on a ±50 % deck, the next song loaded kept it; not on a real unit |
| **A click at the second Stems pad, and a small thump when the last part comes back, in Stems that are played while they are made, with Key Lock on (#606)** | `tools/ui-mod/live_stems.h` (`ls_mix_block`, `ls_stage`, `ls_to_single`, `ls_to_blocks`), `tools/ui-mod/engine_ui_hook.c` (`ls_rt_clear`) | 1517 | d71b18002 | real Engine of SC5000: 10 of 22 pad readings stepped before, up to 12 times the song's own step, none after; not by ear on a unit |
| **Songs that rekordbox has no beat grid for came without their hot cues and loops from a stick with only `export.pdb` (#606)** | `pkg/bridge/cue_fill.go`, `ondemand.go`, `writeback.go`, `pkg/webui/rekordbox_ondemand.go`, `rekordbox_link_ondemand.go`, `tools/ui-mod/rekordbox_stage.h` | 1518 | 26c0f876a, 4630fad4b, 05270fe65, fc0931d62, f21cc0c1f | real Engine of SC5000: pads, CUE point and loop at the same places as in a song with a grid, seven files of the stick unchanged at load, play, eject and insert; one stick with v5.4.0.5-r10 in 24 cases, nothing doubled or lost; not on a real unit |
| **A quiet song about 6 dB too loud for a tenth of a second when Track Gain is switched on over Auto-Gain (#606)** | `tools/ui-mod/master_limiter.h` (`SC_GAIN_GIVEN`), `engine_ui_hook.c` (`tg_gave`, `hook_master_output`) | 1519 | 7cc5c724f | measured in the real Engine of PRIME 4 before: +5.6 to +7.5 dB in 4 of 4 tries; not on a unit |
| **Every short call of EngineX's own program at power-on built 105 text rules it did not need (#606 No. 26)** | `internal/lazyre/`, the files that made a rule at the top level | 1520 | edd6e8465 | measured with the 32-bit program on the test host: own part of the program start 10 ms to 0.5 ms; not on a unit |
| **The second-generation models switched EngineX on slowly after the official start (#606 No. 26)** | `build-data-bundle.py` (`BOOT_ACTIVATE`), `engine-ui-guard` | 1521 | 9349df042, c9074d011, 7f93dc5e3 | whole starts at a quarter of a core, five each: from our hook in the official Engine to our own Engine's, median SC LIVE 4 4.56 to 3.80 s, SYSTEM ONE 4.45 to 3.66 s; safe mode, a new rekordbox stick and four pulled plugs each; not on a unit |
| **The Record screen called a recording saved whose drive had been pulled out (#606, official)** | `tools/ui-mod/build_packs.py` (`RecordingView.qml`), `tools/ui-mod/i18n.tsv` | 1522 | 9c5d33bb8, 5089372b1, 8f0cbd9f4 | in the official software too, 3 of 3; files on the drive read afterwards; not on a unit |
| **With Stems that are still being made a muted part came back at every pass of a loop (#606)** | `internal/stems/live_scheduler.go` (`seek`) | 1523 | ff16140d5, f4c0aed27 | found by the play test on SC LIVE 4 and PRIME 4 G2 software: 269 and 284 ms at every pass of four beats; not on a unit |
| **Hold Echo went on after it was switched off (#606, official)** | `tools/ui-mod/hold_echo_off.h`, `install_hold_echo_off()`; switch `hold-echo-off` | 1524 | ef47d6d2e | the official software does it too; PRIME 4's software before and after; not on a unit |
| **Engine's own filter clicked after it had stood at its far end (#606, official)** | `tools/ui-mod/filter_endstop.h`, `install_filter_endstop()`; switch `filter-endstop` | 1525 | 7e06aec48, 2daa9efb9 | the official software does it too; two models' software before and after; not on a unit |
| **An effect switched on during a LOAD was switched off by FX Off on Track Load (#606)** | `tools/ui-mod/build_packs.py` (`scFxHandEnabledInLoad`) | 1526 | fd82de689 | SC LIVE 4's software before and after; not on a unit |
| **Work at rest without a linked player (#606, final round)** | `pkg/webui/rekordbox_link_ondemand.go` | 1527 | 7d883a7de | counted in PRIME 4's software: 414 file names in 20 s before, none after |
| **Long loops over Stems that are being made (#606, final round)** | `internal/stems/live_scheduler.go`, `internal/stems/live_shm.go`, `pkg/webui/stems_live.go`, `pkg/webui/stems_live_wiring.go`, `tools/ui-mod/build_packs.py` | 1528 | e672bf842 | tests on the code before and after; played on the bench by the tester |
| **SYNC beside a CDJ and loops (#579)** | `tools/ui-mod/build_packs.py` | 1529 | e672bf842 | page test before and after |
| **Stems that are being made and a deck in reverse (#606, final round)** | `tools/ui-mod/engine_ui_hook.c` | 1530 | 790421b22 | hook test before and after on the 64-bit and the 32-bit build; played on the bench by the tester |
| **Work after a LOAD (#606, final round)** | `pkg/webui/track_gain_backfill.go`, `pkg/webui/track_gain.go`, `pkg/webui/stream_overview.go` | 1531 | 4b3b4a9b6 | counted in PRIME 4's software: 11 openings of a library before, 7 after |
| **Library search and capitals (#606 No. 46, official)** | `tools/ui-mod/unicode_like.h`, `tools/ui-mod/engine_ui_hook.c` | 1532 | 7aa5ad2ed | SC5000's and PRIME 4 G2's software: 22 songs each for `Кино`, `кино` and `КИНО`, all 26 letters give the same lists as before; 25,000 songs at a quarter of a core: 0.9 to 1.5 times the time |
| **Room in a first-generation image** | `tools/az01-packer/build-release.sh`, `tools/ui-mod/icons/splash/1280x800/*.jpg`, `tools/ui-mod/icons/splash/800x1280/*.jpg` | 1533 | 5fe2970d1, 634f6dda3 | the pictures decoded with two programs: every pixel the same before and after |
| **The Mod Splash Manager could not be switched on: its port was taken by our own listener** | `pkg/webui/forward.go` | 1534 | 0a137fa2e | its page on a real unit |
| **#464, Key Lock after a start at a tempo of whole lengths** | `tools/ui-mod/engine_ui_hook.c`, both copies of the hook | 1535 | 40b026394 | the note at -20 % on a real unit |
| **#610 No. 1: A library that was put aside as damaged could** | `pkg/bridge/noroom.go` | 1536 | e8d39aa57, 5df325992 | - |
| **#610 No. 2: The last good backup of a song's cues could** | `pkg/dbhealer/checked.go`, `pkg/dbhealer/db.go`, `pkg/dbhealer/snapshot.go`, `pkg/dbhealer/rowcopy.go` | 1537 | 4d5826abd, f2eaa49b6 | - |
| **#610 No. 3: Stars set on the unit could take a comment** | `pkg/bridge/stars.go`, `pkg/bridge/writeback.go`, `pkg/bridge/writeback_files.go`, `pkg/rbstate/rbstate.go` | 1538 | 48a8a1cb9 | - |
| **#610 No. 4: The preview of a write-back to rekordbox writes a** | `pkg/bridge/writeback.go` | 1539 | 49853cd36 | - |
| **#610 No. 5: Cues set while a rekordbox stick was full could** | `pkg/bridge/noroom.go`, `pkg/bridge/writeback.go` | 1540 | fdfbc6662, df079d1ca | - |
| **#610 No. 6: A cue brought back on the computer could be** | `pkg/bridge/cue_fill.go`, `pkg/bridge/writeback.go` | 1541 | cec3ce4c1 | - |
| **#610 No. 7: An edit that still waits could land on another** | `pkg/bridge/aside.go` | 1542 | 214da4af5 | - |
| **#610 No. 9: A song in History could keep an unfinished analysis** | `pkg/dbhealer/history_analysis.go` | 1543 | a9fe81508 | - |
| **#610 No. 10: Track Gain could keep the level of the old** | `pkg/analyzer/loudness_byfile.go`, `pkg/analyzer/loudness_drive.go`, `pkg/analyzer/loudness_sidecar.go`, `pkg/webui/track_gain.go`, `pkg/webui/track_gain_backfill.go` and 3 more | 1544 | 34038c5fe | - |
| **#610 No. 11: Track Gain could take a level that was only** | `pkg/webui/track_gain_queue.go` | 1545 | dc6ebb12f | - |
| **#610 No. 12: Two sticks with the same name in one player** | `pkg/webui/rekordbox_link_file.go` | 1546 | d0f0bdc5b, b956210a2 | - |
| **#610 No. 13: A song in the list of a linked player's** | `pkg/webui/rekordbox_list_wave.go`, `pkg/bridge/listwave.go` | 1547 | 75a2cdcab, 04a23a05c | - |
| **#610 No. 14: Relocate in the Web Console says "nothing was done"** | `pkg/webui/relocate.go` | 1548 | 5593ec805 | - |
| **#610 No. 15: The Track Gain service keeps old tables in memory** | `pkg/webui/track_gain_refind.go` | 1549 | 874be6cff | - |
| **#610 No. 16: Track Gain could search very long** | `pkg/webui/track_gain_refind.go` | 1550 | 41ffeed57 | - |
| **#610 No. 17: A card with a completely new library could miss** | `pkg/webui/track_gain_drive.go` | 1551 | 6c2d5db29 | - |
| **#610 No. 18: The program that reads control records could stop when** | `tools/dvs/dvs_decoder.c` | 1552 | 481af4992 | - |
| **#610 No. 19: The log could go on saying that a control** | `tools/dvs/dvs_why.h` | 1553 | 33b5bdc72 | - |
| **#610 No. 20: The log could note a frozen screen when only** | `tools/ui-mod/screen_gap.h` | 1554 | 7b7da971a, ac151381f | - |
| **#610 No. 22: On a slow drive the check of a library** | `pkg/dbhealer/checked.go` | 1555 | 5b6558282 | - |
| **#610 No. 23: A drive that was pulled during its check could** | `pkg/dbhealer/db.go` | 1556 | 1afcda848 | - |
| **#610 No. 24: A damaged library made with Engine DJ could be** | `pkg/bridge/aside.go` | 1557 | d08b42705, 96f00930b | - |
| **#610 No. 25: The note about cues of songs without a beat** | `pkg/bridge/cue_fill.go`, `pkg/bridge/writeback.go` | 1558 | a0be63682, 5cc1d8608 | - |
| **#610 No. 26: Opening a list on a linked player could read** | `pkg/bridge/listwave.go` | 1559 | 07d623352, 08646d36d | - |
| **#610 No. 28: A unit whose own storage is full could take** | `pkg/bridge/apply.go`, `pkg/bridge/next.go`, `pkg/bridge/noroom.go`, `pkg/bridge/source.go` | 1560 | 4f4f4215d | - |
| **#610 No. 29: A card pulled during the very last song of** | `pkg/webui/track_gain_queue.go` | 1561 | b18cd0c78 | - |
| **#610 No. 30: A stick pulled while stars and other song information** | `pkg/bridge/writeback_files.go` | 1562 | d136a4dfb | - |
| **#610 No. 31: A Track Gain level that was only looked up** | `pkg/analyzer/loudness_drive.go`, `pkg/webui/track_gain_drive.go` | 1563 | 406a984f8 | - |
| **#610 No. 32: PRIME 4 and PRIME 4+: the headphones could stay** | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/mixer_inputs.h` | 1564 | c1910d64a | - |
| **#610 No. 34: A cue set in the Web Console could get** | `pkg/dbhealer/db.go`, `pkg/dbhealer/rowcopy.go`, `pkg/enginedb/pending.go` | 1565 | c23195446 | - |
| **#610 No. 35: The repair of the unit's own History does not** | `pkg/dbhealer/history_analysis.go` | 1566 | 6683e1ee8 | - |
| **#610 No. 36: A song without a beat grid could get old** | `pkg/webui/rekordbox_ondemand.go` | 1567 | ed945fe51 | - |
| **#610 No. 37: The small waveforms of a linked player could stay** | `pkg/webui/rekordbox_list_wave.go` | 1568 | 80db774fd | - |
| **#610 No. 38: Two parts of the Track Gain service could read** | `pkg/webui/track_gain_drive.go` | 1569 | 45152491f | - |
| **#610 No. 40: A cue that only one of a song's two** | `pkg/bridge/cue_fill.go`, `pkg/bridge/writeback.go` | 1570 | 4f99cbeb4 | - |
| **#610 No. 43: Lists of a linked player could stop filling up** | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/rekordbox_browse.h` | 1571 | 8a4546d4b | - |
| **#610 No. 44: An upload from a phone that hangs before its** | `pkg/webui/drop.go` | 1572 | 34768d421 | - |
| **#610 No. 45: The repair of a song's damaged cues could bring** | `pkg/dbhealer/rowcopy.go` | 1573 | 1f529b547 | - |
| **#610 No. 46: A song from a network drive that is already** | `pkg/webui/jobs.go` | 1574 | 8b29e4800, c37bc4df5 | - |
| **#610 No. 47, 48, 49, 50, 52, 75, 127: Deleting the Stems of a streamed song could delete** | `pkg/webui/stems_carry.go`, `pkg/webui/stems_carry_ear.go`, `pkg/webui/stems_carry_pairs.go`, `pkg/webui/stems_carry_sound.go`, `tools/ui-mod/stems_carry.h` | 1575 | 128621bae, 527c7436b | - |
| **#610 No. 51: On a slow drive a streamed song could start** | `pkg/webui/stems_carry.go`, `pkg/webui/stems_carry_ear.go`, `pkg/webui/stems_carry_pairs.go`, `pkg/webui/stems_carry_sound.go`, `tools/ui-mod/stems_carry.h` | 1576 | 128621bae, 527c7436b, 7817db255 | - |
| **#610 No. 53, 83: Two decks that load two different streamed songs at** | `pkg/webui/play_along.go`, `pkg/webui/play_along_page_linux.go`, `pkg/webui/play_along_page_other.go` | 1577 | f50c92a1d | - |
| **#610 No. 54: A damaged WAV file from a network drive could** | `pkg/analyzer/coming.go` | 1578 | 90c5f8a04 | - |
| **#610 No. 55, 126: A streamed song whose line hangs could keep the** | `pkg/deemixclient/fetch.go`, `pkg/providers/line_retry.go`, `pkg/providers/media_do.go`, `pkg/webui/play_along.go`, `pkg/webui/play_along_source.go` | 1579 | 8ecee7650 | - |
| **#610 No. 56: A sign-in page of a network drive that was** | `pkg/providers/selfhosted.go`, `pkg/webui/jobs.go`, `pkg/webui/peer_servers.go` | 1580 | cfdb3b576 | - |
| **#610 No. 57: A picture sent by a network drive in the** | `internal/soundfile/sound.go` | 1581 | 3f2141a66 | - |
| **#610 No. 58: A good AAC file could be taken for something** | `internal/soundfile/sound.go` | 1582 | fd8eb4e5e | - |
| **#610 No. 59: The search in a network drive could stay empty** | `pkg/providers/selfhosted_smb.go` | 1583 | 409d1adae | - |
| **#610 No. 60: The search in a Windows share does not find** | `pkg/providers/webdav_walk.go` | 1584 | 9bcdf7acf | - |
| **#610 No. 62: A song whose cues are damaged could be passed** | `pkg/dbhealer/performance.go` | 1585 | d2221635a | - |
| **#610 No. 64: A cue point set at the very start of** | `pkg/bridge/writeback.go` | 1586 | 8f2f26acc | - |
| **#610 No. 66: A Serato import could be marked as done although** | `pkg/enginedb/traktor_import.go` | 1587 | 8f57f3022 | - |
| **#610 No. 67, 150: Copying the settings to a unit that still runs** | `pkg/webui/settings_copy.go`, `pkg/webui/settings_file.go` | 1588 | 2b5495ec6 | - |
| **#610 No. 68: A CDJ that has left could still set the** | `pkg/prolink/export.go`, `pkg/prolink/follow.go` | 1589 | 12b36003e, ca954b1d3 | - |
| **#610 No. 69: On two linked players a colour changed on one** | `tools/ui-mod/build_packs.py` | 1590 | 187930eac, 1c51db998 | - |
| **#610 No. 70: An import could go to another card with the** | `pkg/webui/index.html` | 1591 | 211591975 | - |
| **#610 No. 71: An import could take another folder** | `pkg/webui/index.html`, `pkg/webui/traktor_import.go` | 1592 | eac2c5096 | - |
| **#610 No. 72: A deck in SYNC with a CDJ could stay** | `pkg/webui/link_follow.go` | 1593 | c6fb2f1e7 | - |
| **#610 No. 73: The library that the unit keeps for a full** | `tools/edisksd-hook/edisksd_hook.c` | 1594 | 770c9cc83 | - |
| **#610 No. 74: With REVERSE held on a slow drive, a Stems** | `tools/ui-mod/engine_ui_hook.c` | 1595 | 4a31bc5d9 | - |
| **#610 No. 76, 161: Deleting the Stems of one streamed song could take** | `pkg/webui/stems_streamed.go` | 1596 | a8c9afedc, 19b5d1a7d | - |
| **#610 No. 77: Delete Stems could offer the wrong recording** | `pkg/webui/stems_streamed.go` | 1597 | dfb2bdd4f | - |
| **#610 No. 78, 79: A muted part could come back for a moment** | `internal/stems/live_scheduler.go`, `pkg/webui/stems_live_wiring.go` | 1598 | c28d4c8e8 | - |
| **#610 No. 80: A swipe in the Folder list could make the** | `tools/ui-mod/build_packs.py` | 1599 | 616f2a59c | - |
| **#610 No. 81: Making Stems could fail for a drive with a** | `tools/ui-mod/build_packs.py` | 1600 | 661aedb85, 8811963b4 | - |
| **#610 No. 82: Delete Stems does not notice when the same song** | `tools/ui-mod/build_packs.py` | 1601 | dacd7ba0e, 843f165b4 | - |
| **#610 No. 84: A drive could be noted as whole although it** | `tools/edisksd-hook/edisksd_hook.c` | 1602 | a12fefc17 | - |
| **#610 No. 85: With the rekordbox part switched off, a streamed song** | `tools/ui-mod/engine_ui_hook.c` | 1603 | 87d0a4505, 96dafac5a, 47fd08d08, 7d2b30dc7 | - |
| **#610 No. 87: A streamed song that broke off and was loaded** | `pkg/webui/play_along.go`, `pkg/webui/play_along_source.go` | 1604 | d4f3dfc7d, 60bfa2018 | - |
| **#610 No. 88: The words "Load it again" could stay on the** | `pkg/webui/play_along.go` | 1605 | d4f3dfc7d | - |
| **#610 No. 89: The first look into a list of a linked** | `tools/ui-mod/rekordbox_browse.h` | 1606 | 4a97b2d9a, b71996ccd | - |
| **#610 No. 90: The first row of a list of a linked** | `tools/ui-mod/rekordbox_browse.h` | 1607 | dd5d67256 | - |
| **#610 No. 91: A streamed song could end too early without a** | `pkg/webui/play_along_source.go`, `pkg/webui/play_along.go` | 1608 | 5f6c71638, 60bfa2018 | - |
| **#610 No. 92: A streamed song that has left every deck could** | the test alone | 1609 | 3ae7ae16d | - |
| **#610 No. 93: After a power cut the cues kept on the** | `internal/cli/rbbridge.go`, `tools/edisksd-hook/edisksd_hook.c` | 1610 | 220134dd4 | - |
| **#610 No. 94: A Mod that fails in an unusual way could** | `internal/qmlpage/carry.go` | 1611 | 454eb0722 | - |
| **#610 No. 95: Auto Mix does not look whether a song that** | `tools/ui-mod/auto_mix.qml` | 1612 | fb68aba16, 50b13d7a7 | - |
| **#610 No. 98: The bass of a third song could come in** | `tools/ui-mod/auto_mix.h` | 1613 | 122e7826f | - |
| **#610 No. 101: On a Mac the shortcut that makes Stems for** | `tools/stems/STEMS-SD.command`, `tools/stems/drive_stems.py`, `tools/stems/run-home-worker.sh` | 1614 | 87b6a6cd7, e7a4c8d23 | - |
| **#610 No. 102: On a Mac a copied Stems shortcut could pick** | `tools/stems/STEMS-LAN.command`, `tools/stems/STEMS-REMOTE.command`, `tools/stems/STEMS-SD.command` | 1615 | d171ddbe1, 558d955d7 | - |
| **#610 No. 104: Two of our own tools would not notice a** | `tools/az01-packer/edisksd_fixture.py`, `tools/site/release_links.py` | 1616 | 8787de32a | - |
| **#610 No. 105: A CDJ-3000 could stand as MASTER on our screen** | `pkg/webui/prolink.go` | 1617 | 38b9c2253 | - |
| **#610 No. 107: The Stems program for Linux and Mac could refuse** | `tools/stems/start-stems.sh` | 1618 | 323b9d03b | - |
| **#610 No. 110: With three linked players a change of the Deck** | `tools/ui-mod/build_packs.py` | 1619 | 8c9576359, 740180c04, b545e4af3, 3d5aea732 | - |
| **#610 No. 111: A Mod could start in spite of the chosen** | `pkg/webui/perf_mode.go` | 1620 | 999f47331 | - |
| **#610 No. 112: Between 75 and 85 °C a newer model could** | `rootfs-overlay/usr/local/bin/enginex-perf-tune` | 1621 | 59312fdee, 28c4f3e6e | - |
| **#610 No. 113: On newer models a press on VIEW during the** | `rootfs-overlay/etc/enginex/engine-ui-guard` | 1622 | c3fd5aec6 | - |
| **#610 No. 114: PRIME 4 G2: with LC6000 support switched off, Silent** | `pkg/webui/hook_features.go`, `tools/ui-mod/engine_ui_hook.c` | 1623 | 3907cda21 | - |
| **#610 No. 115: Auto Mix could load another song over one that** | `tools/az01-packer/auto_mix_sim.js`, `tools/ui-mod/auto_mix.qml` | 1624 | 664fa301f | - |
| **#610 No. 117: Auto Mix could end a transition while the crossfader** | `tools/ui-mod/auto_mix.qml` | 1625 | de1873aba | - |
| **#610 No. 118: A song name or star that could not be** | `tools/ui-mod/build_packs.py` | 1626 | 4fbc25827, 8d7f9dc4a, d9534d5f2 | - |
| **#610 No. 119: A deck in SYNC with a CDJ could jump** | `tools/ui-mod/build_packs.py` | 1627 | 59f2eb4bc | - |
| **#610 No. 121: Track Info could say "saved at the next Eject"** | `tools/ui-mod/build_packs.py` | 1628 | 03b4df951 | - |
| **#610 No. 122: With a linked player on the screen and a** | `tools/ui-mod/build_packs.py` | 1629 | 088b5577b | - |
| **#610 No. 123: A slow Offline load could still replace a song** | `tools/ui-mod/build_packs.py` | 1630 | d83add530, 3f6b951c4, dcd2c3a35 | - |
| **#610 No. 124: Before each Stems removal we switched on a queue** | `tools/ui-mod/build_packs.py` | 1631 | 8e2873962 | - |
| **#610 No. 125: After a jump back to an earlier cue the** | `internal/stems/live_scheduler.go`, `pkg/webui/stems_live_wiring.go` | 1632 | 252c224b2, 234b5ba6e | - |
| **#610 No. 128: On a player that shows a linked player's decks** | `pkg/webui/shadow.go` | 1633 | 0680aabbf, cefedec2f, 2dec5c39b | - |
| **#610 No. 129, 130: Two parts of ours could write the report about** | `pkg/webui/boot.go`, `pkg/webui/boot_report.go` | 1634 | c9ebcac90 | - |
| **#610 No. 132: Track Info no longer says what made a song's** | `tools/ui-mod/build_packs.py` | 1635 | e1e14cde3, 5fd4e822b, d6f206f19 | - |
| **#610 No. 133: An effect switched on while a streamed song loads** | `tools/ui-mod/build_packs.py` | 1636 | 3fa7e192d | - |
| **#610 No. 134: On a unit that has never measured a song** | `pkg/analyzer/loudness_byfile.go` | 1637 | 63e059fa2 | - |
| **#610 No. 135: The large waveform of a linked player's song could** | `pkg/webui/shadow_wave.go` | 1638 | 2e45b8d19 | - |
| **#610 No. 137: The list of streamed songs that a CDJ sees** | `pkg/webui/cdj_streams.go` | 1639 | 0529dba9c | - |
| **#610 No. 138: An import from a network drive could be refused** | `pkg/webui/traktor_import.go` | 1640 | 52e75036d | - |
| **#610 No. 140: Without internet the installer could name the oldest of** | `cmd/enginex-installer/main.go` | 1641 | 9e0fab173 | - |
| **#610 No. 141: A drive dragged from the Mac's Finder into the** | `tools/stems/start-stems.sh` | 1642 | 3b0c600c4 | - |
| **#610 No. 142: The Stems program for Mac and Linux first set** | `tools/stems/run-home-worker.sh`, `tools/stems/start-stems.sh`, `tools/stems/run-home-worker.ps1` | 1643 | 827926145, b56f23bf1 | - |
| **#610 No. 143: A deck that follows a CDJ could be slowed** | `pkg/prolink/follow.go` | 1644 | cd4fc91d8 | - |
| **#610 No. 144: A new backup of a drive's library could be** | `pkg/dbhealer/snapshot.go` | 1645 | 7e807c01d | - |
| **#610 No. 145: A song that the DJ puts on the free** | `tools/ui-mod/auto_mix.qml` | 1646 | 785bb3f6b | - |
| **#610 No. 146: A channel switched to LINE while Auto Mix has** | `tools/ui-mod/auto_mix.qml` | 1647 | 23813b6a2 | - |
| **#610 No. 147: An M4A song with a tag in front of** | `internal/audioheader/id3.go`, `internal/soundfile/sound.go` | 1648 | 5355b3f8b, 1ecb5b319 | - |
| **#610 No. 148: An import from Serato or Traktor could overlook the** | `pkg/id3tag/id3tag.go` | 1649 | 31c9b3b03 | - |
| **#610 No. 149: A Stems server set up with our install script** | `deploy/one-click-backend.sh`, `deploy/stems/install-backend.sh` | 1650 | b44e5426b | - |
| **#610 No. 151: A Stems program on the computer that hangs while** | `internal/stems/songs_server.go` | 1651 | a309fbed6, 96ed3da09, e807fcf1d | - |
| **#610 No. 152, 153: A failure that the official Stems program reports at** | `tools/stems/worker.py` | 1652 | e5412ab93, 94efeaad6, 3ff792698 | - |
| **#610 No. 154: "Find moved songs" does not notice an exchange of** | `pkg/webui/relocate.go` | 1653 | 756960ebe | - |
| **#610 No. 155: A corrected place of a song that waits for** | `pkg/enginedb/pending.go` | 1654 | e9c9cc50b, 772680b3c | - |
| **#610 No. 157: An expired sign-in page could block new sign-ins from** | `cmd/enginex-relay/main.go` | 1655 | 0ffbb89a9 | - |
| **#610 No. 158: Signing in to Beatport and Deezer did not work** | `cmd/enginex-relay/i18n.go`, `cmd/enginex-relay/pages.go`, `cmd/enginex-relay/main.go` | 1656 | 7c049d1ed, 352b91382 | - |
| **#610 No. 160: A song whose sound format changes in the middle** | `tools/avdec/enginex-avdec.c` | 1657 | cee08c5c0 | - |
| **#610 No. 179: On a stick from rekordbox 5 or older, a** | `pkg/bridge/writeback.go`, `pkg/rekordbox/pdb_write.go` | 1658 | 69eb65977 | - |
| **#610 No. 180: A Mac drive (APFS) could be refused as a** | `internal/apfsro/apfsro.go` | 1659 | bc2de4ac1 | - |
| **#610 No. 181: An import from Traktor could overlook the cues of** | `pkg/id3tag/id3tag.go`, `pkg/serato/serato.go`, `pkg/traktor/traktor.go` | 1660 | 63b940051 | - |
| **#610 No. 182: Playlists from djay on Windows, or on a Linux** | `pkg/djay/djay.go` | 1661 | d18ca5bdf | - |
| **#610 No. 188: The first time cues go over to a song's** | `pkg/webui/stems_carry.go` | 1662 | 7419e04a7 | - |
| **#610 No. 189: A corrected place of a song that waits for** | `pkg/enginedb/pending.go` | 1663 | 565c74a26 | - |
| **#610 No. 190: Cues of a streamed song could be lost when** | `pkg/webui/stems_carry_pairs.go` | 1664 | 12f6c16f7 | - |
| **#610 No. 191: Track Gain could keep a looked-up peak when the** | `pkg/webui/track_gain_queue.go` | 1665 | 350901d88, c8c4d2e0d | - |
| **#610 No. 192: Up to three minutes after an Auto Mix transition** | `tools/ui-mod/auto_mix.qml` | 1666 | 86a733066, 50b13d7a7 | - |
| **#610 No. 193: When DVS is switched off while nothing plays at** | `tools/ui-mod/mixer_inputs.h` | 1667 | 0f7221b10 | - |
| **#610 No. 194: PRIME 4 and PRIME 4+ with DVS: a check** | `tools/ui-mod/mixer_inputs.h` | 1668 | 7e932e6dc | - |
| **#610 No. 195: A song whose Track Gain is just being measured** | `pkg/webui/track_gain_backfill.go`, `pkg/webui/track_gain_queue.go` | 1669 | f8708e6d1 | - |
| **#610 No. 196: A Track Gain run that is stopped and started** | `pkg/webui/track_gain_backfill.go`, `pkg/webui/track_gain_queue.go` | 1670 | 11cc8ee0c | - |
| **#610 No. 197: A stick whose own library is empty is taken** | `pkg/bridge/noroom.go` | 1671 | 9c21714db, df75dcaf7 | - |
| **#610 No. 198: After a fast backspin a record on another input** | `tools/dvs/dvs_decoder.c` | 1672 | 73f349f78 | - |
| **#610 No. 199: A hot cue could be undone a moment later** | `tools/ui-mod/build_packs.py` | 1673 | 6aba6a4e6 | - |
| **#610 No. 200: A cue point and a beat grid that the** | `pkg/webui/stems_carry_pairs.go` | 1674 | 06745b1cd | - |
| **#613, the way back to the official firmware finds the unit** | `cmd/enginex-installer/main.go` | 1675 | 6ae81d922, 09abdbee8, f891df884 | the reporter's own network |
| **#610 No. 201: an address that nobody can find** | `internal/stemsd/tunnel.go` | 1676 | 95d1feba8 | - |
| **#610 No. 156: the place and the server of a network drive** | `pkg/webui/system_admin.go` | 1677 | a896f84c6, 425f84107 | - |
| **#610 No. 159: the address of a unit on the relay's page** | `cmd/enginex-relay/decks.go` | 1678 | 836a5cf3d | - |
| **After the release, Mod list only: Automix DJ 3.3.4 by LoxlC** | `docs/mods/packages`, `docs/mods/registry.json`, `docs/mods/src/automix-go`, `tools/mods/build_official_mods.py` | 1679 | 1095a1eec | a real PRIME GO, by its author |
| **After the release, Mod list only: Automix DJ 3.3.6 by LoxlC** | `docs/mods/packages`, `docs/mods/registry.json`, `docs/mods/src/automix-go`, `tools/mods/build_official_mods.py` | 1680 | - | a real PRIME GO, by its author |
| **PRIME 4+ fork only, 5.4.0.6-r2: Performance tools were missing from the deck after OTA. Open them from Profile → Playback and assign a single pad without replacing the pad bank.** | `tools/ui-mod/performance_page.qml`, `tools/ui-mod/build_packs.py`, `pkg/webui/performance_pad_edit.go` | 1689 | 8be6e10c, 6405075f | Physical touch, pad response and sound on JC11S still need a deck check. |
| **PRIME 4+ 5.4.0.6-r3: long menus and a second Performance tools entry hid related options.** Group stock and EngineX settings together; separate Deck layout from individual pad assignments. | `tools/ui-mod/prime4plus_menu.py`, `prime4plus_sections.qml`, `pkg/webui/index.html` | 1690 | cbd9fd6a, 55e01a14, 3c9d4568 | Check touchscreen and readability at non-default scales on JC11S. |
| **PRIME 4+ 5.4.0.6-r3: a custom pad assignment and an unrelated Echo setting blocked the two stem rolls.** Keep Original or opt into Shift + ROLL in Playback → Roll. | `tools/ui-mod/prime4plus_roll.py`, `performance_settings.qml`, `engine_ui_hook.c` | 1691 | cbd9fd6a, 55e01a14 | Physical keys, LED mapping and audible timing require hardware. |
| **PRIME 4+ 5.4.0.6-r3: unavailable Vocal Radar looked like an empty track.** Offer direct controls and per-deck reasons, attach activity on completed renders and allow an explicit sidecar for older personal renders. | `pkg/webui/performance_radar.go`, `internal/stems/live_vocal.go`, `tools/stems/drive_stems.py` | 1692 | cbd9fd6a, 55e01a14 | Compare markers with the actual material and beat grid on hardware. |
| **PRIME 4+ 5.4.0.6-r4: playable official Engine DJ Stems could leave the Shift layer unavailable.** Route Vocal and Drum Roll and Shift + pads 5–8 AutoBuildUp through the same Quantize and part checks, without remapping pads or enabling Echo. | `tools/ui-mod/prime4plus_roll.py`, `engine_ui_hook.c`, `stem_roll.h` | 1693 | PRIME 4+ r4 integration | Check physical presses, changed tempo, handoff between pads and release timing on JC11S. |
| **PRIME 4+ 5.4.0.6-r4: official Stems lacked a useful Vocal Radar reading.** Show a current level only while receiving matching playback data; keep EngineX look-ahead separate. | `tools/ui-mod/stem_native_meter.h`, `performance_guide.qml`, `pkg/webui/performance_native_meter.go` | 1694 | PRIME 4+ r4 integration | Compare the meter with audible passages and verify clearing on pause, seek and reload. |
| **PRIME 4+ 5.4.0.6-r4: Control Center opened and closed abruptly.** Settle the existing drawer according to the remaining travel in Standard mode. | `tools/ui-mod/prime4plus_menu.py` | 1695 | PRIME 4+ r4 integration | Check swipes, reversals, tap-to-close, frame pacing and audio continuity on the deck. |
| **PRIME 4+ 5.4.0.6-r4: a custom boot scene could flash the stock wheat field.** Honor saved selections and the film switch; use the Miku start film without version sprites only for the JC11S default. | `pkg/webui/theme.go`, `tools/ui-mod/prime4plus_boot.py`, `bootvid_hook.h`, `tools/az01-packer/build-data-bundle.py` | 1696 | PRIME 4+ r4 integration | Repeat cold starts with custom, default and disabled film settings, and verify the handoff to Engine on hardware. |
| **PRIME 4+ 5.4.0.6-r4: a fallback to stock could leave users unsure why EngineX did not start.** Show a brief startup code only during a confirmed safe-mode transition and keep the read-only status page separate from report download and retry. | `rootfs-overlay/etc/enginex/engine-ui-guard`, `pkg/webui/boot_error.go`, `pkg/webui/boot_error.html`, `pkg/webui/index.html` | 1697 | PRIME 4+ r4 integration | Check the handoff on JC11S without delaying startup or drawing over a running interface. Verify the fallback-only link and manual status URL from the same network. |

## 1b. Deferred to the next update

Nothing recorded yet.

---

## 2. Verification & Release Gate Results

### 2.1 Automated suites

| Suite | Result | Notes |
| --- | --- | --- |
| `tools/dev/suites.py` on GitHub's x86 machines: Go with race detection, Python, JavaScript, shell, C | 385 units, 8,138 tests passed, 402 skipped, 1 failed | run 52642029758, on the build commit; `TestShadowFetchPerfTimesOut` failed next to other tests and passed when it ran again by itself in the same run; tests that need the official firmware are skipped there |
| The C tests on GitHub's ARM machines, 32 and 64 bit | 173 units, 173 tests passed, 1 skipped, 0 failed | run 52642029892, on the build commit |
| Everything that needs the official programs, on a test host that has them | 243 units, 2,842 tests passed, 25 skipped, 0 failed | on the build commit |
| Around the gates: `test_sclive4_bootstrap.sh` (SC LIVE 4, PRIME 4+, 64 bit) 26 of 26; `panel-sweep.sh` on SC5000, PRIME 4, SC LIVE 4 and PRIME 4 G2; `layer-switch-sandbox.sh`; `check_rb_browse.py` 6 of 6 loads; `tidal-stems-sandbox.sh` on SC5000 and PRIME 4+ 182 of 182; `check_mod_screens.py` with 16 Mods on a PRIME 4 112 of 112; `test_data_full_sandbox.sh` 338 of 338; `boot-safety-sandbox.sh` 3 of 3 | all passed | on the fifth build, which differs from the final one in one entry of the list of Mods and in one message of the Stems server (the UI hook is the same file to the byte); three Mods on a PRIME GO, SYSTEM ONE in the sweep and the Mods with row 1534 on 29 December |
| On the final images: `crash-log-sandbox.sh`, `test_timesync_sandbox.sh`, and the 32-bit tests of the Color FX module | crash notes on SC5000 and SC LIVE 4 passed; clock 8 of 8; Color FX 27 of 27 | GitHub leaves the last ones out |
| Behind a CDJ made of software, `link-beat-check.py` | SYNC on SC6000 and PRIME 4: 56 of 56; beats and MASTER both ways on PRIME 4: 32 of 33 | on the fifth build. The one that failed is No. 202 of `#610`: beats up to eight seconds late for a CDJ that comes back after more than ten seconds, the same in r10 |
| The headphones of a PRIME 4 when DVS goes off, `dvs-cue-back-check.py` | 11 of 11; with the hook of 29 December 5 of 11 fail | on the fifth build |
| Songs that play while they come in, in the real Engine of SC6000, SC LIVE 4 and PRIME 4 G2 | 20 of 20 cases; on SC LIVE 4 and PRIME 4 G2 the finished file to the last bit | on `5db46efa9`; nothing in that part of the code has changed since |
| Two linked SC5000, a set of 12 minutes with random hands, seed 906 | 17 loads, no stop, nothing that counts | on the fifth build |
| The code check (`#610`): everything that had changed since r10, read by AI models of several makers | 202 finds: 155 repaired, 40 left as they are, 7 not true | rows 1536 to 1676 |
| The key with Key Lock, by the phase of steady tones in the real Engine | SC5000, PRIME 4 and SYSTEM ONE at eleven tempos from -50 to +50 %: at most 0.0021 cents beside; three minutes at -50 % and at -20 %: no tick | on the candidate of 29 December; the Key Lock part of the hook has not changed since |
| The sound thread: its budget and the calls it may never make, alone on a quiet host | 4 of 4 | on the build commit |
| The last play tests in the real Engine, one tester, 100 runs | all 16 points of the list played: Auto Mix, handing over between two gains, Stems while they are made (loops, scratch, REVERSE), Beat FX, the filter knob, search, the Record screen, songs without a rekordbox grid | SC LIVE 4 and PRIME 4 G2 above all; also PRIME 4, SYSTEM ONE, SC5000, SC6000, Mixstream Pro Go, PRIME 4+ |
| Simulated DJ sets with random hands, and the tests around them | 93 faults found since r9, 92 repaired; the list with code and tests is #606 | all 16 models for 30 minutes and less; a PRIME 4 for 8 hours and 34 minutes, two linked SC5000 for 5 hours and 45 minutes, both without a stop. A run of 24 hours was not finished |

### 2.2 Regression checklist walk

All 1667 rows, walked against the runs on the final tree (Appendix A):

- **PASS 1492**: every test the row names passed on the final tree.
- **PASS\* 162**: every test that ran passed; the row also names something not run on the final tree.
- **GATE 0**.
- **NOT RUN 0**.
- **STALE 0**.
- **DECK ONLY 0**.
- **CHECK 12**: names no test, gate or deck step the walk can resolve. (rows 929, 976, 1092, 1125, 1240, 1298, 1340, 1346, 1347, 1384, 1385, 1413)
- **SUPERSEDED 1**: replaced by another row. (row 339)
- **FAIL 0**.
- Real-deck steps: 10 rows new or changed in 5.4.0.6 owe one (rows 1127, 1247, 1359, 1360, 1377, 1388, 1432, 1458, 1461, 1534); 431 older rows carry a deck step recorded when they shipped, not repeated here.

### 2.3 Upgrade gates (`v5.4.0.5-r10` → `v5.4.0.6`)

`release-gate.sh` (JP07, JP13, JC11) and `release-gate-gen2.sh` (JP21, JC11S, JP24, RMZ2), one at a time on each of two hosts, `GATE_RELEASE_TAG=v5.4.0.6`, `GATE_DEEMIXD_LAZY=1`, and `GATE_BACK=1`: after the second boot the unit goes back to `v5.4.0.5-r10` with the same data and forward again. Old images: the public `v5.4.0.5-r10` files. 3,274 checks passed, none failed.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 462 | 0 | 0 | 25 / 21 | 5 / 5 | 493 s |
| SC6000 JP13 | 0 | 462 | 0 | 0 | 25 / 21 | 5 / 5 | 494 s |
| PRIME 4 JC11 | 0 | 462 | 0 | 0 | 35 / 21 | 5 / 5 | 514 s |
| SC LIVE 4 JP21 | 0 | 472 | 0 | 0 | 37 / 21 | 5 / 5 | 554 s |
| PRIME 4+ JC11S | 0 | 472 | 0 | 0 | 37 / 21 | 5 / 5 | 504 s |
| PRIME 4 G2 JP24 | 0 | 472 | 0 | 0 | 29 / 21 | 5 / 5 | 510 s |
| SYSTEM ONE RMZ2 | 0 | 472 | 0 | 0 | 29 / 21 | 5 / 5 | 450 s |

### 2.4 Final images and splash

| Check | Result |
| --- | --- |
| Manifest | 21 lines, `sha256sum -c` OK; 16 images, 4 installers, `RELEASE-TAG.txt` = `v5.4.0.6`; one sha256 per first-generation group |
| First generation (JP07, JP13, JC11 unpacked) | `"verified": true`, `/etc/enginex/version.txt` `5.4.0.6`, release tag `v5.4.0.6`, the committed UI hook, no SSH key, the start film beside the packs, more than 16 MiB free |
| Second generation (all eight packages) | header, payload sha256, version, tag, opening clip; the 32-bit hook is the committed one, the 64-bit one equals a fresh build of the same tree; 23 to 26 MiB stay free after an installation |
| Start picture | upright, prints 5.4.0.6 on all three first-generation groups and in the second-generation packages |

---

## 3. Release Artifacts SHA-256 (`v5.4.0.6`, 20 Artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `db67809adb83d3973a7d4f2566af00af5e18a246f6875babc629b7f2070cabea` |
| `MIXSTREAMPROGO-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `825a505fbf9682bf18d531ed78c3a18fdbc80b8a1799ac7c388ce84835429c1d` |
| `MIXSTREAMPROPLUS-5.4.0.6-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `3d03e727d0d3193438d49362c6bd73863c3b05d6d4769630f1f3e067154825f5` |
| `PRIME2-5.4.0.6-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `db67809adb83d3973a7d4f2566af00af5e18a246f6875babc629b7f2070cabea` |
| `PRIME4-5.4.0.6-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `db67809adb83d3973a7d4f2566af00af5e18a246f6875babc629b7f2070cabea` |
| `PRIME4G2-5.4.0.6-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `038ac9e89efbc608049f7a503ec8cd261bad5d5ae78f8574991e93429f9f3a1e` |
| `PRIME4PLUS-5.4.0.6-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `5e05bbebb8fc3beed0ab8bf11aa1fef5173c0ca53129c04df8ee577eb942af3a` |
| `PRIMEGO-5.4.0.6-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `73dbf8bd1f6d2803ead35a2ee1c893fd05e8eb9ac4cac1b9263ce83259a06142` |
| `PRIMEGOPLUS-5.4.0.6-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `43e220c289f4701a8acb60ffcaed6d8551be57d66a70fafb9ffad3fd33fcd62b` |
| `SC5000-5.4.0.6-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `73dbf8bd1f6d2803ead35a2ee1c893fd05e8eb9ac4cac1b9263ce83259a06142` |
| `SC5000M-5.4.0.6-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `73dbf8bd1f6d2803ead35a2ee1c893fd05e8eb9ac4cac1b9263ce83259a06142` |
| `SC6000-5.4.0.6-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `5a6a02b65c65da7759857c6e44f86d8aa762344dc4a1aa1113f153fa817fa994` |
| `SC6000M-5.4.0.6-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `5a6a02b65c65da7759857c6e44f86d8aa762344dc4a1aa1113f153fa817fa994` |
| `SCLIVE2-5.4.0.6-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `e27bcda2219a2dd5c24192ad161e4afb5483bb402e3b5fcd9ca305ba5be411bd` |
| `SCLIVE4-5.4.0.6-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `a23590f04331d03858e713ed270f3e127c9d432a8e9cf2bbd21f68b4ac0d5a64` |
| `SYSTEMONE-5.4.0.6-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `aa50d2238b823ceb2215947122209f4eb24762ebe40f5b0eb12347f79ae0b4f9` |
| `EngineX-Installer-5.4.0.6-linux-amd64.tar.gz` | `5e2a055ca31f73e831dd8baf20b0a05e9181583abf7e015c07abeeeb0f538256` |
| `EngineX-Installer-5.4.0.6-macos-amd64.zip` | `7b4d55259f7d26e932ce2f0b8d0f1f5835a898475e3fd7906b692b9ff0c33316` |
| `EngineX-Installer-5.4.0.6-macos-arm64.zip` | `5b2bae5164a3d5eab5f177123f00a983919a6649ddce21c99cd83862a75fcff6` |
| `EngineX-Installer-5.4.0.6-windows-amd64.zip` | `6cff4a66b3cb785f6812943335678348bce88086f379eec371be1bc54cf1a3ab` |
| `RELEASE-TAG.txt` | `86be7a7ec44f3fbbb7a257dcb2853e2080d3b3dfe65af8b9ede7fcdb32d34e02` |

---

## 4. Physical verification scope

No real unit has run 5.4.0.6 before its release. The rows that need a real deck stay open.

## 5. Issues commented or closed

| Issue | Action |
| --- | --- |
| `#589`, `#590`, `#591`, `#592`, `#594`, `#601`, `#603` | answered and closed: what the reporter asked for is in 5.4.0.6, tried in the real software, not on a real unit |
| `#464`, `#506`, `#333`, `#579`, `#583`, `#593` | answered, left open until their reporters have tried it on their units |
| `#595`, `#596` | answered, left open: the Mod waits for its author's word on the licence, Czech screens are for later |
| `#323`, `#470`, `#505`, `#517`, `#571`, `#578`, `#582`, `#597` | commented after publication (all closed before) |
| Discussions 554 and 567 | commented after publication |
| `#613` | answered, left open until its reporter has tried the new installer |
| `#606` | the list of the simulated DJ sets: 92 of 93 repaired, all of them released with this version |
| `#610` | the list of the code check: 202 finds, 155 repaired, all of them released with this version |
| `#457`, `#586`, `#598`, `#600`, `#602`, `#604`, `#605`, `#607`, `#608`, `#611`, `#612` | not in this version |

## 6. Build-host cleanup

The build folders, the work folders of the gates and the first candidate are removed by name on both hosts after publishing. The lab baseline for the next gates becomes these images.


## 7. After the release

- 2026-12-30, Mod list only, no new images: **Automix DJ 3.3.4** by LoxlC (row 1679) in the place of the older versions: the author's own archive, the helper's source beside it (built from it with Go 1.24.7, the program is byte for byte the one in the archive). The list built into the images of this version still names 3.3.2: the Web Console there says that the download is not available, the website (enginexdj.com/#mods) has 3.3.4. The next build carries the present list.
- 2026-12-30, Mod list only, no new images: **Automix DJ 3.3.6** by LoxlC (row 1680) in the place of 3.3.4: the author's own archive; the helper in it is byte for byte the one of 3.3.4. New: the row `Mixer` in the panel, and a plain crossfade for two songs in half or double time.

---

## Appendix A. Regression checklist walk, per row

| Row | Status | Evidence in this run (final tree) | Notes |
| --- | --- | --- | --- |
| 1 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 2 | PASS | go:pkg/webui, test_ui_mod.py, test_shadow_master.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 3 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 4 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 5 | PASS\* | test_ui_mod.py | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 6 | PASS | go:pkg/providers, go:pkg/webui, test_az04_hook.c, test_rootfs_overlay.sh, test_stems_feature.c | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 7 | PASS | test_rootfs_overlay.sh, upgrade gates (7 gates), test_stems_feature.c | gate (5.4.0.6) |
| 8 | PASS | test_rootfs_overlay.sh | - |
| 9 | PASS | test_ui_mod.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 10 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 11 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 12 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 13 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 14 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 15 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 16 | PASS | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 17 | PASS | test_rootfs_audit.py, upgrade gates (7 gates) | gate (5.4.0.6) |
| 18 | PASS\* | go:pkg/webui, test_az01_packer.py, test_data_bundle.py, upgrade gates (7 gates) | gate (5.4.0.6); test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 19 | PASS | test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | - |
| 20 | PASS | test_ui_mod.py, upgrade gates (7 gates) | gate (5.4.0.6) |
| 21 | PASS\* | go:pkg/webui, test_ui_mod.py, upgrade gates (7 gates) | gate (5.4.0.6); doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 22 | PASS | test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 23 | PASS\* | test_dsp_smooth.c, test_flanger_scope.c, test_ms_master_hook.c, test_pioneer_selector.c, release-workflow step 2 suites (all units) | test_fx_selector_native.c: driver of a real-Engine sandbox; not rerun on the final tree; validate_fx_selector.sh: not part of suites.py; not rerun on the final tree |
| 24 | PASS\* | test_mixstream_hook.c, test_sclive4_bootstrap.sh, test_sclive_aux.c, release-workflow step 2 suites (all units) | mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree; sclive-aux-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 25 | PASS | go:cmd/enginex-installer, test_data_bundle.py, test_az04_hook.c, test_sclive4_bootstrap.sh, test_stems_feature.c, release-workflow step 2 suites (all units) | - |
| 26 | PASS | go:pkg/enginedb, go:pkg/prolink, go:pkg/rekordbox, test_rootfs_overlay.sh, upgrade gates (7 gates), test_edisksd_hook.c, release-workflow step 2 suites (all units) | gate (5.4.0.6) |
| 27 | PASS | go:pkg/mods, go:pkg/webui, test_mods.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 28 | PASS\* | go:pkg/webui, test_fx_ms_ui.py, test_fx_ms.c, test_ms_lazy.c, test_ms_master_hook.c, test_px_off_golden.c | test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 29 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 30 | PASS | test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.6) |
| 31 | PASS\* | go:internal/cli, go:pkg/webui, test_az01_packer.py, test_data_bundle.py, test_ui_mod.py, test_timesync_sandbox.sh, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 32 | PASS | go:internal/testlibrary, test_ui_mod.py, test_rootfs_overlay.sh, upgrade gates (7 gates) | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 33 | PASS | go:pkg/webui, test_ui_mod.py, test_boot_safety.sh, test_rootfs_overlay.sh | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 34 | PASS | go:internal/audioheader, go:pkg/compat, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 35 | PASS | test_ui_mod.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 36 | PASS | test_rootfs_overlay.sh, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 37 | PASS\* | go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree |
| 38 | PASS | test_ui_mod.py, test_sclive4_bootstrap.sh, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 39 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 40 | PASS | test_fx_ms_ui.py, test_ui_mod.py, test_ms_master_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 41 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 42 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 43 | PASS\* | go:docs/mods/src/dmx-studio, go:pkg/mods, go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 44 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 45 | PASS | go:pkg/webui, test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 46 | PASS | go:pkg/bridge, go:pkg/webui, test_ui_mod.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 47 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 48 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 49 | PASS | go:pkg/bridge, release-workflow step 2 suites (all units) | - |
| 50 | PASS | test_ui_mod.py, upgrade gates (7 gates), tools/az01-packer suite, release-workflow step 2 suites (all units) | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 51 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 52 | PASS | go:pkg/prolink, release-workflow step 2 suites (all units) | - |
| 53 | PASS | go:pkg/prolink, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 54 | PASS | go:pkg/prolink, go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 55 | PASS | go:pkg/webui, test_ui_mod.py | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 56 | PASS | go:pkg/providers, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 57 | PASS | go:cmd/enginex-installer, go:pkg/webui, test_sclive4_bootstrap.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 58 | PASS | test_splash_tool.py, tools/splash suite, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 59 | PASS | go:pkg/deemixclient, release-workflow step 2 suites (all units) | - |
| 60 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 61 | PASS | go:cmd/enginex-relay, go:internal/stems, release-workflow step 2 suites (all units) | - |
| 62 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 63 | PASS | test_worker.py, tools/stems suite, release-workflow step 2 suites (all units) | - |
| 64 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 65 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 66 | PASS | go:pkg/prolink, release-workflow step 2 suites (all units) | - |
| 67 | PASS | go:internal/stems, go:pkg/webui, test_worker.py, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 68 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 69 | PASS | test_ui_mod.py, upgrade gates (7 gates), test_stems_feature.c | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 70 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 71 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 72 | PASS | go:pkg/enginedb, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 73 | PASS | go:pkg/enginedb, go:pkg/prolink, release-workflow step 2 suites (all units) | - |
| 74 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 75 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 76 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 77 | PASS | go:pkg/webui, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 78 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 79 | PASS | go:pkg/webui, test_data_bundle.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 80 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 81 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 82 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all units) | - |
| 83 | PASS | test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | - |
| 84 | PASS | test_data_bundle.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 85 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 86 | PASS | test_data_bundle.py, test_gen2_img.c | gate (5.4.0.6) |
| 87 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 88 | PASS | go:cmd/enginex-installer, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 89 | PASS | test_data_bundle.py, test_sclive4_bootstrap.sh | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 90 | PASS | test_edisksd_hook.c | - |
| 91 | PASS | test_az04_hook.c, test_mixstream_hook.c, test_stems_feature.c | - |
| 92 | PASS | test_data_bundle.py | - |
| 93 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 94 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 95 | PASS | test_gen2_img.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 96 | PASS | test_rootfs_overlay.sh | - |
| 97 | PASS | test_data_bundle.py, test_sclive4_bootstrap.sh | - |
| 98 | PASS | test_az04_hook.c | - |
| 99 | PASS | go:pkg/broadcast | - |
| 100 | PASS | go:pkg/broadcast, test_rootfs_overlay.sh | - |
| 101 | PASS | go:pkg/dbhealer | - |
| 102 | PASS | go:pkg/enginedb | - |
| 103 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 104 | PASS | go:pkg/webui, test_rootfs_overlay.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 105 | PASS | test_edisksd_hook.c | - |
| 106 | PASS | test_edisksd_hook.c | - |
| 107 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 108 | PASS | test_edisksd_hook.c | - |
| 109 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 110 | PASS | test_edisksd_hook.c | - |
| 111 | PASS | go:pkg/enginedb | - |
| 112 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 113 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 114 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 115 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 116 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 117 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 118 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 119 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 120 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 121 | PASS | go:internal/stemsproc, release-workflow step 2 suites (all units) | - |
| 122 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 123 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 124 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 125 | PASS | go:internal/stemsd, release-workflow step 2 suites (all units) | - |
| 126 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 127 | PASS | go:internal/stemsproc, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 128 | PASS | test_bh2_a9.py, tools/stems suite, release-workflow step 2 suites (all units) | - |
| 129 | PASS | test_bh2_a9.py, tools/stems suite, release-workflow step 2 suites (all units) | - |
| 130 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 131 | PASS | go:cmd/enginex-relay, release-workflow step 2 suites (all units) | - |
| 132 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 133 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 134 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 135 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 136 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 137 | PASS | go:internal/deezer, release-workflow step 2 suites (all units) | - |
| 138 | PASS | go:pkg/bridge, release-workflow step 2 suites (all units) | - |
| 139 | PASS | go:pkg/bridge, go:pkg/enginedb, release-workflow step 2 suites (all units) | - |
| 140 | PASS | go:pkg/enginedb, release-workflow step 2 suites (all units) | - |
| 141 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 142 | PASS | go:internal/deemixd, release-workflow step 2 suites (all units) | - |
| 143 | PASS | go:pkg/rekordbox, release-workflow step 2 suites (all units) | - |
| 144 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 145 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 146 | PASS | test_ui_mod.py | - |
| 147 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all units) | - |
| 148 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all units) | - |
| 149 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | - |
| 150 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | - |
| 151 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | - |
| 152 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 153 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 154 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 155 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 156 | PASS | test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 157 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 158 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 159 | PASS | test_az01_packer.py, release-workflow step 2 suites (all units) | - |
| 160 | PASS | test_data_bundle.py, release-workflow step 2 suites (all units) | - |
| 161 | PASS | test_data_bundle.py, release-workflow step 2 suites (all units) | - |
| 162 | PASS | go:cmd/enginex-installer, release-workflow step 2 suites (all units) | - |
| 163 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 164 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 165 | PASS | test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 166 | PASS | go:pkg/rekordbox, release-workflow step 2 suites (all units) | - |
| 167 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 168 | PASS | go:pkg/webui, test_edisksd_hook.c, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 169 | PASS | go:internal/testfixture, go:pkg/bridge, go:pkg/compat, go:pkg/enginedb | - |
| 170 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 171 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 172 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 173 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 174 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 175 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 176 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 177 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 178 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 179 | PASS | test_ui_mod_bh2.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 180 | PASS | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 181 | PASS | test_fx_ms_ui.py, test_stems_feature.c, release-workflow step 2 suites (all units) | - |
| 182 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 183 | PASS | go:pkg/webui, test_shadow_review.py, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 184 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 185 | PASS | test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 186 | PASS | test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 187 | PASS | go:pkg/webui, test_bt_out.c, test_mixstream_hook.c, test_sclive_aux.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 188 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 189 | PASS | go:internal/cli, go:pkg/bridge, release-workflow step 2 suites (all units) | - |
| 190 | PASS | test_fx_ms_ui.py, test_rootfs_overlay.sh, test_ms_master_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 191 | PASS | go:pkg/bridge, go:pkg/compat, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 192 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 193 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 194 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 195 | PASS | go:pkg/enginedb, test_ui_mod.py, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 196 | PASS | go:pkg/enginedb, go:pkg/prolink | + deck step (recorded when the row shipped; not repeated in this release) |
| 197 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 198 | PASS | go:pkg/webui, test_shadow_review.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 199 | PASS | test_shadow_review.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 200 | PASS | test_ui_mod.py | - |
| 201 | PASS | test_data_bundle.py, test_ui_mod.py, test_rootfs_overlay.sh, test_qml_cache.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 202 | PASS | test_ui_mod.py, test_rootfs_overlay.sh | - |
| 203 | PASS | go:pkg/enginedb, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 204 | PASS\* | test_ui_mod.py, release-workflow step 2 suites (all units) | mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 205 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 206 | PASS | go:pkg/webui, test_tracklist.js | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 207 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/enginedb, test_data_bundle.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | gate (5.4.0.6) |
| 208 | PASS | go:internal/stemsd, test_ui_mod.py, test_worker.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 209 | PASS | test_edisksd_hook.c | - |
| 210 | PASS\* | go:pkg/webui, test_settings_copy_ui.py, test_settings_copy_profile.c | + deck step (recorded when the row shipped; not repeated in this release); settings-copy-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 211 | PASS | go:internal/cli | + deck step (recorded when the row shipped; not repeated in this release) |
| 212 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 213 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 214 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 215 | PASS | go:cmd/enginex-installer, go:cmd/enginex-sign, go:internal/releasesig, go:pkg/webui, test_release_manifest.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 216 | PASS | go:cmd/enginex-installer, go:internal/installer/usb, go:pkg/analyzer, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 217 | PASS | go:cmd/enginex-installer, test_data_bundle.py | - |
| 218 | PASS | go:cmd/enginex-installer, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 219 | PASS | go:pkg/bridge, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 220 | PASS | test_boot_safety.sh | - |
| 221 | PASS | test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 222 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 223 | PASS | go:pkg/broadcast, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 224 | PASS | test_az01_packer.py, test_data_bundle.py, test_sclive4_bootstrap.sh, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 225 | PASS | test_ui_mod_bh2.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 226 | PASS | go:cmd/enginex-relay, go:pkg/deemixclient, go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 227 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 228 | PASS | go:pkg/broadcast | + deck step (recorded when the row shipped; not repeated in this release) |
| 229 | PASS | test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 230 | PASS | test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 231 | PASS | test_az01_packer.py, test_data_bundle.py, test_rename234_names.py, test_upgrade_contract.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 232 | PASS | go:internal/leave, go:pkg/webui, test_data_bundle.py, test_gen2_img.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 233 | PASS | go:docs/mods/src/minimal-club-mode, release-workflow step 2 suites (all units) | - |
| 234 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 235 | PASS | test_az01_packer.py, upgrade gates (7 gates) | gate (5.4.0.6) |
| 236 | PASS | go:pkg/webui, test_upgrade_contract.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 237 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 238 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 239 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 240 | PASS | go:pkg/bridge, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 241 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 242 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 243 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 244 | PASS | go:internal/stems, go:internal/stemsproc, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 245 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 246 | PASS\* | test_ui_mod_bh2.py, test_fx_ms_ui.py, test_ui_perf.py, test_ui_mod.py | test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 247 | PASS\* | test_ui_mod.py | test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 248 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 249 | PASS\* | test_ui_mod.py | test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 250 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 251 | PASS\* | test_ui_mod.py | test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 252 | PASS | go:pkg/webui, test_data_bundle.py, test_ui_mod.py, test_rootfs_overlay.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 253 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 254 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 255 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 256 | PASS | test_az01_packer.py | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 257 | PASS | test_ui_mod.py | - |
| 258 | PASS | test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 259 | PASS | go:pkg/deemixclient, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 260 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 261 | PASS | go:pkg/webui, test_ui_mod_shift_view.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 262 | PASS | go:pkg/bridge, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 263 | PASS | test_ui_mod.py | - |
| 264 | PASS | go:internal/cli, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 265 | PASS | test_ui_mod.py | - |
| 266 | PASS | go:pkg/bridge, go:pkg/rekordbox, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 267 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 268 | PASS\* | test_reverb_time.c, test_stems_feature.c, release-workflow step 2 suites (all units) | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release); test_reverb_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 269 | PASS\* | go:pkg/webui, test_ui_mod.py, test_fx_ms.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c, test_jet_flanger.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 270 | PASS | test_ui_mod_shift_view.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 271 | PASS | go:docs/mods/src/minimal-club-mode, go:docs/mods/src/sampler-sequencer, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 272 | PASS | test_ui_mod.py, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 273 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 274 | PASS | test_spotify_review.py, test_ui_mod_bh2.py, test_ui_mod.py | - |
| 275 | PASS | test_ui_mod.py | - |
| 276 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 277 | PASS | test_shadow_review.py, test_ui_mod.py | - |
| 278 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 279 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 280 | PASS | go:cmd/enginex-installer, test_data_bundle.py | - |
| 281 | PASS\* | test_data_bundle.py, test_rootfs_overlay.sh, test_edisksd_hook.c | test_hfsplusx_qemu.sh: boots a kernel in an emulator; not rerun on the final tree |
| 282 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 283 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 284 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 285 | PASS | test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 286 | PASS | go:pkg/webui, test_data_bundle.py, test_sclive4_bootstrap.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 287 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 288 | PASS\* | test_data_bundle.py, test_edisksd_hook.c | test_lklfuse_qemu.sh: boots a kernel in an emulator; not rerun on the final tree |
| 289 | PASS | test_ui_mod.py | - |
| 290 | PASS | test_ui_mod.py | - |
| 291 | PASS | test_ui_mod.py | - |
| 292 | PASS | test_ui_mod.py | - |
| 293 | PASS\* | test_ui_mod.py | mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 294 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 295 | PASS | go:pkg/providers, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 296 | PASS | go:internal/cli, go:pkg/bridge, test_ui_mod.py, test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 297 | PASS | go:pkg/bridge, go:pkg/enginedb, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 298 | PASS | go:pkg/bridge, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 299 | PASS | go:internal/cli, test_edisksd_hook.c, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 300 | PASS | go:pkg/mods, test_mods.py | - |
| 301 | PASS | go:internal/cli, go:pkg/prolink, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 302 | PASS | go:pkg/prolink, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 303 | PASS\* | test_ui_mod.py | cc-fit-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 304 | PASS\* | go:pkg/webui, test_fx_ms_ui.py, test_sclive4_bootstrap.sh, test_color_fx_hook.c, test_ms_master_hook.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 305 | PASS | go:cmd/enginex-installer, test_backend.sh | - |
| 306 | PASS | go:pkg/prolink, go:pkg/webui, test_rekordbox_rows.py, test_rekordbox_unwind.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 307 | PASS | test_ui_mod.py | - |
| 308 | PASS | test_ui_mod.py | - |
| 309 | PASS | test_pioneer_selector.c, test_rt_callback.c | - |
| 310 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 311 | PASS | go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 312 | PASS | go:pkg/dbhealer, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 313 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); cue-countdown-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 314 | PASS | go:internal/cli, go:pkg/prolink, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 315 | PASS | test_settings_copy_ui.py | - |
| 316 | PASS\* | test_ui_mod.py, layer-switch-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release); mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 317 | PASS | test_ui_mod.py | - |
| 318 | PASS | go:pkg/dbhealer, go:pkg/webui, go:pkg/wifi, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 319 | PASS\* | go:pkg/webui, test_ui_mod.py | slot-icon-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 320 | PASS | test_profile_sso.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 321 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 322 | PASS | go:cmd/enginex-installer | - |
| 323 | PASS | test_ui_mod.py | - |
| 324 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); restore-bpm-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 325 | PASS | go:pkg/prolink, go:pkg/webui, test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 326 | PASS | test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 327 | PASS | go:pkg/webui, test_shadow_analysis.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 328 | PASS\* | test_ui_mod.py | cc-fit-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 329 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 330 | PASS | go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 331 | PASS | test_boot_safety.sh | - |
| 332 | PASS | test_hook_feature_coverage.py, test_hook_features.c, test_stems_feature.c | - |
| 333 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 334 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 335 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 336 | PASS | test_rekordbox_analysis.py | - |
| 337 | PASS | go:internal/audioheader, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 338 | PASS\* | test_ui_mod.py, test_ui_perf.py | cue-countdown-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 339 | SUPERSEDED | - | superseded by row 509 |
| 340 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 341 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 342 | PASS | test_rekordbox_analysis.py | - |
| 343 | PASS | test_stems_feature.c, test_rekordbox_analysis.py | - |
| 344 | PASS | test_shadow_analysis.c | - |
| 345 | PASS | test_hook_features.c, test_shadow_position_follow.c, test_stems_feature.c | - |
| 346 | PASS | go:internal/audioheader, go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 347 | PASS | go:pkg/enginedb, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 348 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 349 | PASS | go:internal/installer/usb | - |
| 350 | PASS | test_rt_callback.c | - |
| 351 | PASS | test_edisksd_hook.c | - |
| 352 | PASS | test_dsp_smooth.c | - |
| 353 | PASS | go:pkg/bridge | - |
| 354 | PASS | test_ui_mod.py | - |
| 355 | PASS | go:pkg/webui, test_fx_ms_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 356 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 357 | PASS | test_ui_mod.py | - |
| 358 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 359 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 360 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 361 | PASS | go:pkg/analyzer, go:pkg/webui, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 362 | PASS | go:pkg/enginedb, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 363 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 364 | PASS | go:pkg/prolink, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 365 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 366 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 367 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 368 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 369 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 370 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 371 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 372 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 373 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/rekordbox, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 374 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 375 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 376 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 377 | PASS | go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 378 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 379 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 380 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 381 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 382 | PASS | go:pkg/bridge, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 383 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 384 | PASS | go:internal/stems, test_worker.py, test_backend.sh, release-workflow step 2 suites (all units) | - |
| 385 | PASS | test_backend_private_flag.sh, release-workflow step 2 suites (all units) | - |
| 386 | PASS | go:internal/cli, go:internal/stemsproc, go:pkg/bridge, go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 387 | PASS | go:internal/cli, release-workflow step 2 suites (all units) | - |
| 388 | PASS | test_boot_safety.sh, release-workflow step 2 suites (all units) | - |
| 389 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 390 | PASS | go:pkg/deemixclient, release-workflow step 2 suites (all units) | - |
| 391 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 392 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 393 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 394 | PASS\* | test_color_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree; test_colorfx_property.c: driver of a real-Engine sandbox; not rerun on the final tree; test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 395 | PASS\* | test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_led_brightness_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 396 | PASS | test_data_bundle.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 397 | PASS | test_boot_safety.sh, release-workflow step 2 suites (all units) | - |
| 398 | PASS | go:docs/mods/src/jog-logo-studio, go:docs/mods/src/midi-controller-mapper, go:docs/mods/src/minimal-club-mode, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 399 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_console_link_sandbox.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 400 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_console_link_sandbox.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 401 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); browse-icon-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 402 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 403 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 404 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 405 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 406 | PASS | go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 407 | PASS | go:pkg/webui, test_az01_packer.py, test_rootfs_overlay.sh, test_data_full_sandbox.sh, release-workflow step 2 suites (all units) | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 408 | PASS | test_ui_mod.py | - |
| 409 | PASS\* | go:pkg/webui, test_ui_mod_shift_view.py, test_layout_notes.py, test_ui_mod.py | test_beatjump_pads_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 410 | PASS | go:pkg/bridge | - |
| 411 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 412 | PASS | go:pkg/bridge | - |
| 413 | PASS | go:pkg/bridge | - |
| 414 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/rekordbox, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 415 | PASS\* | test_boot_safety.sh, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | test_issue311_firstboot.sh: needs the assets of an old release (ISSUE311_RELEASE_ASSETS); not rerun on the final tree |
| 416 | PASS | go:pkg/rbstate, test_rekordbox_analysis.py, test_rekordbox_stage.py, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 417 | PASS\* | test_ui_mod_shift_view.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_beatjump_pads_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 418 | PASS | go:pkg/webui, test_integrate.sh, test_shadow_analysis.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 419 | PASS | go:pkg/webui, test_ui_mod.py, test_shadow_analysis.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 420 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); share-decks-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 421 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 422 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 423 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 424 | PASS\* | go:pkg/webui, test_ui_mod.py, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 425 | PASS | go:internal/cli, go:pkg/webui, go:pkg/wifi | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 426 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all units) | - |
| 427 | PASS | go:pkg/dbhealer, test_uuid_overview_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 428 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb | - |
| 429 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb | - |
| 430 | PASS | go:pkg/dbhealer, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 431 | PASS\* | test_rename234_names.py, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 432 | PASS | go:pkg/webui, test_hook_feature_coverage.py, test_ui_mod.py, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh, test_az04_hook.c, test_hook_features.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 433 | PASS | test_az04_hook.c, test_hook_features.c, test_profile_sso.c, test_rt_callback.c, test_hide_title_stems.c | - |
| 434 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s12_recorder_buffer.c | - |
| 435 | PASS | test_az04_hook.c, test_hook_features.c, test_profile_sso.c, test_rt_callback.c, test_s9_autoloop_sync.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 436 | PASS | test_hook_features.c, test_waveform_guard.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 437 | PASS | test_dsp_smooth.c, test_rt_budget.c, test_rt_callback.c, test_s13_audio_guards.c | - |
| 438 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s8_flac_guard.c | - |
| 439 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 448 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 449 | PASS | go:pkg/compat, go:pkg/providers, go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 450 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 451 | PASS\* | go:pkg/webui, test_fx_ms_ui.py, test_settings_click_e4.py, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_led_brightness_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_settings_click_restart_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_settings_click_sandbox.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 452 | PASS\* | go:pkg/webui, test_docs_audit.py, test_rename234_names.py, test_search_fields.py, test_settings_click_e4.py, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_search_fields_sandbox.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 453 | PASS | go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 454 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | + deck step (recorded when the row shipped; not repeated in this release) |
| 455 | PASS\* | go:pkg/webui, test_ui_mod.py | test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 456 | PASS | go:pkg/webui, test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rootfs_overlay.sh, test_rt_callback.c, test_s13_audio_guards.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 457 | PASS | go:internal/cli, go:internal/deemixd, go:internal/stemsproc, go:pkg/resourceguard, go:pkg/webui, test_data_bundle.py, test_rootfs_overlay.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 458 | PASS | go:pkg/webui, test_ui_mod.py, test_phase_meter.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 459 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 460 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 461 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 462 | PASS | go:internal/cli, go:pkg/dbhealer | + deck step (recorded when the row shipped; not repeated in this release) |
| 463 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 464 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 465 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | - |
| 466 | PASS | go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 467 | PASS | go:internal/stemsproc | - |
| 468 | PASS\* | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 469 | PASS | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 470 | PASS | go:internal/stems, go:internal/stemsproc, test_readahead.py | - |
| 471 | PASS\* | go:internal/datagrow, go:internal/leave, go:pkg/webui, test_data_bundle_backstop.py, test_data_bundle.py | test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 472 | PASS | go:pkg/webui, test_boot_safety.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 473 | PASS | go:cmd/enginex-installer, go:internal/installer/proto/azupdate | - |
| 474 | PASS | go:pkg/bridge, go:pkg/prolink, go:pkg/rbstate, test_rekordbox_browse.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 475 | PASS | go:internal/cli, go:pkg/bridge, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 476 | PASS | go:pkg/deemixclient, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 477 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 478 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/enginedb, go:pkg/rbstate, go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 479 | PASS | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 480 | PASS | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 481 | PASS | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 482 | PASS | go:pkg/bridge, test_eject_dialog.py, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 483 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 484 | PASS | go:pkg/bridge, go:pkg/dbhealer, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 485 | PASS | go:internal/stems, test_engine_aac.py, test_stems_encode.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 486 | PASS | go:internal/stems, go:internal/stemsd, test_engine_aac.py, test_worker.py, test_stems_encode.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 487 | PASS | go:internal/stems, test_engine_aac.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 488 | PASS | go:pkg/bridge, test_stems_folder_row.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 489 | PASS | go:pkg/webui, test_row_art.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 490 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 491 | PASS | test_dual_column.py, test_layout_notes.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 492 | PASS\* | test_layer_switch_sandbox.py, test_ui_perf.py, test_instant_double.py, test_layer_switch_fast.py, test_perf_telemetry.py, test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 493 | PASS\* | test_fx_assign_badge.py | + deck step (recorded when the row shipped; not repeated in this release); fx-assign-badge-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 494 | PASS\* | test_ui_mod.py | test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; stop-time-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 495 | PASS\* | go:pkg/broadcast, go:pkg/webui, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release); test_elf_loader_audit.sh: needs the unpacked stock rootfs of all three bases; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 496 | PASS | go:pkg/bridge, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 497 | PASS | go:pkg/webui, test_ui_mod.py, test_show_linked_player.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 498 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 499 | PASS | go:internal/audioheader, go:pkg/bridge, go:pkg/compat, go:pkg/enginedb, test_rekordbox_stage.py, test_rootfs_overlay.sh | - |
| 500 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 501 | PASS\* | test_az04_hook.c, test_dsp_smooth.c, test_flanger_scope.c, test_fx_ms.c, test_jet_flanger.c, test_ms_lazy.c, test_ms_master_hook.c, test_px_off_golden.c, test_rt_budget.c, test_rt_callback.c, test_sclive4_bootstrap.sh, test_stems_feature.c, test_rootfs_overlay.sh, test_color_fx_hook.c, test_pioneer_selector.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_property.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 502 | PASS\* | test_az01_packer.py, test_data_bundle.py, test_rootfs_audit.py, test_sclive4_bootstrap.sh, test_boot_safety.sh, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 503 | PASS | go:pkg/dbhealer, go:pkg/prolink, go:pkg/webui, test_battery_power_opt.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 504 | PASS\* | test_shadow_analysis.c, test_ui_perf.py, test_az04_hook.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_perf_optimizations.c | + deck step (recorded when the row shipped; not repeated in this release); test_beatjump_pads_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_led_brightness_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 505 | PASS\* | go:internal/cli, go:pkg/bridge, go:pkg/webui, test_data_bundle.py, upgrade gates (7 gates), test_data_full_sandbox.sh, test_sclive4_bootstrap.sh, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 506 | PASS\* | go:pkg/webui, test_phono_response.py, test_ui_mod.py, test_rootfs_overlay.sh, test_rt_budget.c, test_rt_callback.c, test_phono_output.c | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 507 | PASS\* | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh, test_az04_hook.c, test_color_fx_hook.c, test_rt_budget.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_property.c: driver of a real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 508 | PASS | tools/az01-packer suite | - |
| 509 | PASS | go:pkg/webui, test_docs_audit.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 510 | PASS | test_color_fx_hook.c, test_pioneer_selector.c, test_rt_callback.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 511 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 512 | PASS | go:internal/cli, go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 513 | PASS | go:internal/stems, test_rootfs_overlay.sh, tools/stems suite | - |
| 514 | PASS | test_sclive4_bootstrap.sh | - |
| 515 | PASS | go:pkg/bridge, go:pkg/compat, go:pkg/rbstate | - |
| 516 | PASS | go:pkg/webui, test_ui_mod.py, test_stems_import_only.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 517 | PASS | test_edisksd_hook.c | - |
| 518 | PASS | test_ui_mod.py | - |
| 519 | PASS | go:internal/cli | - |
| 520 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 521 | PASS | go:pkg/bridge, test_ui_mod.py | - |
| 522 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 523 | PASS | go:pkg/analyzer, go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 524 | PASS | go:pkg/webui, test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 525 | PASS | go:pkg/deemixclient, go:pkg/webui, test_ui_mod.py, test_shadow_analysis.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 526 | PASS | test_rt_budget.c, test_phono_output.c | - |
| 527 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 528 | PASS | test_shadow_loops.py, test_ui_mod.py | - |
| 529 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 530 | PASS | go:pkg/webui, test_ui_mod.py, test_mixstream_hook.c, test_roll_triplets.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 531 | PASS | go:pkg/webui, test_roll_triplets.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 532 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 533 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 534 | PASS | go:pkg/bridge, go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 535 | PASS | test_data_bundle.py | - |
| 536 | PASS | go:internal/baseupgrade, test_data_bundle.py | - |
| 537 | PASS | go:pkg/webui, test_ui_mod.py, test_color_fx_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 538 | PASS | test_ui_mod.py | - |
| 539 | PASS\* | test_az04_hook.c, test_px_off_golden.c, test_rt_callback.c, test_rootfs_overlay.sh, test_color_fx_hook.c | test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 541 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 542 | PASS | go:internal/cli, go:pkg/bridge | - |
| 543 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 544 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 545 | PASS | go:pkg/providers | - |
| 546 | PASS | go:pkg/lighting | + deck step (recorded when the row shipped; not repeated in this release) |
| 547 | PASS | go:pkg/history | + deck step (recorded when the row shipped; not repeated in this release) |
| 548 | PASS | go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 549 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 550 | PASS | go:pkg/webui, test_perf_telemetry.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 551 | PASS | go:pkg/enginedb | - |
| 552 | PASS | go:pkg/bridge | - |
| 553 | PASS | test_ui_mod.py | - |
| 554 | PASS | go:pkg/mods, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 555 | PASS | go:pkg/bridge | - |
| 556 | PASS | go:pkg/bridge | - |
| 557 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 558 | PASS | go:pkg/mods | - |
| 559 | PASS | go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 560 | PASS | test_engine_choice.py, test_shift_windows.py | - |
| 561 | PASS | go:internal/stemsproc, go:pkg/webui, test_mixstream_hook.c, test_stems_feature.c, test_az04_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 562 | PASS | go:pkg/bridge, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 563 | PASS | go:pkg/mods, test_az01_packer.py, test_data_bundle.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 564 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 565 | PASS | go:pkg/rekordbox | - |
| 566 | PASS | go:pkg/prolink | - |
| 567 | PASS | go:pkg/mods, test_mods.py | - |
| 568 | PASS | go:pkg/webui, test_ui_mod.py, test_dsp_smooth.c, test_rt_callback.c, test_color_fx_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 569 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 570 | PASS | go:cmd/enginex-relay | - |
| 571 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 572 | PASS | go:pkg/mods, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 573 | PASS | test_rt_budget.c, test_rt_callback.c, test_bt_out.c | - |
| 574 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 575 | PASS | test_rt_budget.c, test_rt_callback.c, test_mic_live.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 576 | PASS | tools/splash suite | - |
| 577 | PASS | test_ui_mod.py | - |
| 578 | PASS | go:pkg/webui, test_stagelinq_timeout_ui.py, test_stagelinq_wlan.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 579 | PASS | go:pkg/webui, test_remote_hint_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 580 | PASS | test_data_bundle.py | - |
| 581 | PASS | test_ui_mod.py | - |
| 582 | PASS | test_sc6000_touch.py, upgrade gates (7 gates), test_rootfs_overlay.sh | - |
| 583 | PASS | test_ui_mod.py, layer-switch-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 584 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 585 | PASS | go:docs/mods/src/cpu-ram-monitor, go:docs/mods/src/dmx-studio, go:docs/mods/src/dual-os-switch, go:docs/mods/src/helper, go:docs/mods/src/helper-template, go:docs/mods/src/jog-logo-studio, go:docs/mods/src/midi-controller-mapper, go:docs/mods/src/minimal-club-mode, go:docs/mods/src/sampler-pad-studio, go:docs/mods/src/sampler-sequencer, go:docs/mods/src/splash-manager, go:docs/mods/src/track-tags/src, go:docs/mods/src/track-tags/src/web, go:docs/mods/src/usb-4ch-mixer, go:pkg/mods, go:pkg/webui, test_mods.py, test_rt_budget.c, test_rt_callback.c, test_rootfs_overlay.sh, test_tap4_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 586 | PASS | go:internal/audioheader, go:pkg/analyzer, go:pkg/enginedb | - |
| 587 | PASS | go:pkg/offsetengine, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 588 | PASS | go:pkg/offsetengine | - |
| 589 | PASS | go:pkg/analyzer, go:pkg/offsetengine | + deck step (recorded when the row shipped; not repeated in this release) |
| 590 | PASS | test_mixstream_fx_amount.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 591 | PASS | go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxfrontend, go:pkg/beatgrid/internal/bgxmodel, go:pkg/beatgrid/internal/bgxsolver, go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 592 | PASS | go:pkg/bridge | - |
| 593 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 594 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 595 | PASS | go:cmd/enginex-relay, go:docs/mods/src/dmx-studio, go:internal/stems, go:pkg/analyzer, go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxmodel, go:pkg/broadcast, go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 596 | PASS | go:pkg/dbhealer, go:pkg/rekordbox, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 597 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 598 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 599 | PASS\* | go:docs/mods/src/splash-manager, go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree |
| 600 | PASS | go:pkg/providers, go:pkg/webui, test_data_bundle.py, test_rootfs_overlay.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 601 | PASS | go:cmd/enginex-relay, go:internal/deemixd, go:pkg/providers, go:pkg/webui, test_wifi_suppression.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 602 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 603 | PASS | go:pkg/prolink, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 604 | PASS | go:cmd/enginex-relay, go:internal/deemixd, go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 605 | PASS | go:pkg/webui, test_ui_mod.py, test_show_linked_player.py, test_rootfs_overlay.sh, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 606 | PASS | go:pkg/webui, test_ui_mod.py, test_flanger_scope.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 607 | PASS | go:pkg/webui, test_link_socket.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 608 | PASS | go:pkg/analyzer, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 609 | PASS | go:internal/cli, go:pkg/bridge, test_recording_ui_escape.py, test_battery_power_opt.sh, test_boot_safety.sh, test_rootfs_overlay.sh, test_edisksd_hook.c, test_recording_usb_guard.c, test_s12_recorder_buffer.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 610 | PASS | test_az01_packer.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 611 | PASS | test_ui_mod.py, test_ui_perf.py, test_rootfs_overlay.sh, test_qml_cache.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 612 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 613 | PASS | test_ui_mod.py | - |
| 614 | PASS | test_rootfs_overlay.sh, test_battery_brightness.c | - |
| 615 | PASS | test_ui_mod.py | - |
| 616 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 617 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 618 | PASS | go:pkg/webui, test_lc6000_usb_hub.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 619 | PASS | go:pkg/analyzer, go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxfrontend, go:pkg/beatgrid/internal/bgxmodel, go:pkg/beatgrid/internal/bgxsolver, go:pkg/webui, test_data_bundle.py, upgrade gates (7 gates) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 620 | PASS\* | test_az01_packer.py, test_data_bundle.py, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); build-release.sh: not part of suites.py; not rerun on the final tree; fetch-lab.sh: not part of suites.py; not rerun on the final tree |
| 621 | PASS | go:cmd/enginex-relay, go:internal/stems, go:internal/stemsd, go:internal/stemsproc, go:pkg/webui, test_docs_audit.py, test_ui_mod.py, test_official_backend.py, tools/stems suite | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 622 | PASS | go:internal/stems, go:internal/stemsd, go:internal/stemsproc, go:pkg/webui, tools/stems suite | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 623 | PASS | test_splash_tool.py, tools/splash suite | - |
| 624 | PASS | test_gen2_gate_guards.py, test_gen2_gate_tool.py, upgrade gates (7 gates), tools/az01-packer suite | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 625 | PASS | go:pkg/deemixclient, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 626 | PASS | test_stems_console_page.py | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 627 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 628 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 629 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 630 | PASS | go:internal/stems, go:pkg/webui, test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 631 | PASS | go:pkg/webui, test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 632 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_manager_qml.py, test_stems_reanalyze_qml.py | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 633 | PASS | go:internal/stems | + deck step (recorded when the row shipped; not repeated in this release) |
| 634 | PASS | go:internal/stems | + deck step (recorded when the row shipped; not repeated in this release) |
| 635 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 636 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 637 | PASS | go:pkg/webui, test_ui_mod.py, test_cfx_454.c, test_color_fx_hook.c, test_color_fx_new.c, test_color_fx_rate.c, test_rt_budget.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 638 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py, test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 639 | PASS | test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 640 | PASS | go:internal/stems, go:pkg/webui, test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 641 | PASS | test_stems_identity_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 642 | PASS | go:pkg/webui, test_stems_identity_qml.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 643 | PASS | go:pkg/webui, test_stems_console_page.py | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 644 | PASS\* | go:internal/audioheader, go:pkg/analyzer, go:pkg/rekordbox, go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_analyzer_conformance.sh: run by hand; its Go half is pkg/webui TestHookClientConformance; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 645 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 646 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 647 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 648 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 649 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_identity_qml.py, test_stems_console_pin_qml.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 650 | PASS | go:pkg/analyzer | + deck step (recorded when the row shipped; not repeated in this release) |
| 651 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 652 | PASS | test_ui_mod.py | - |
| 653 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 654 | PASS | test_ui_mod.py | - |
| 655 | PASS | go:pkg/webui, test_stems_console_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 656 | PASS | test_stems_deck_list_qml.py | - |
| 657 | PASS | test_stems_deck_list_qml.py, test_ui_mod.py | - |
| 658 | PASS | test_stems_reanalyze_qml.py | - |
| 659 | PASS | go:pkg/webui, test_stems_manager_qml.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 660 | PASS | go:pkg/bridge | - |
| 661 | PASS | go:pkg/bridge | - |
| 662 | PASS | go:pkg/bridge | - |
| 663 | PASS | test_ui_mod.py | - |
| 664 | PASS | go:pkg/webui, test_mods.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 665 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 666 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 667 | PASS | test_ui_mod.py, test_stems_feature.c | - |
| 668 | PASS | layer-switch-sandbox.sh | - |
| 669 | PASS | go:pkg/mods, test_mods.py | - |
| 670 | PASS | go:pkg/webui, test_analysis_takeover.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 671 | PASS | test_ui_mod.py | - |
| 672 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 673 | PASS | go:pkg/webui, test_edisksd_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 674 | PASS | test_ui_mod.py | - |
| 675 | PASS | go:pkg/bridge, go:pkg/prolink, test_edisksd_hook.c | - |
| 676 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/offsetengine, test_rekordbox_stage.py | - |
| 677 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 678 | PASS | go:pkg/beatgrid, go:pkg/resourceguard, test_analysis_takeover.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 679 | PASS | test_live_stems.py, test_ui_mod.py, test_live_stems.c, test_live_stems_hook.c, test_rt_callback.c | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 680 | PASS | go:internal/stems, go:pkg/webui, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 681 | PASS | go:pkg/analyzer, test_avdec_stereo.py | - |
| 682 | PASS | go:pkg/webui, test_ui_mod.py, test_az04_hook.c, test_rt_callback.c, test_trackgain.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 683 | PASS | test_ui_perf.py | - |
| 684 | PASS | go:pkg/providers, test_ui_mod.py | - |
| 685 | PASS | go:pkg/providers, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 686 | PASS | test_ui_mod.py | - |
| 687 | PASS\* | go:pkg/analyzer, go:pkg/webui, test_ui_mod.py, test_analysis_takeover.c, test_rt_budget.c, test_rt_callback.c | doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 688 | PASS | test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | - |
| 689 | PASS\* | go:pkg/webui, test_ui_mod.py, test_edisksd_hook.c | doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 690 | PASS\* | go:internal/apfsro, go:internal/shadowext4, go:internal/shadowmount, go:pkg/webui, test_data_bundle.py, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_mount.sh: needs the disk images made on a Mac; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 691 | PASS | test_ui_mod.py | - |
| 692 | PASS | test_stems_deck_list_qml.py | - |
| 693 | PASS | go:pkg/webui, test_az04_hook.c, test_lc6000_usb_hub.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 694 | PASS | test_engine_choice.py | - |
| 695 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_phono_output.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 696 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_reverb_time.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 697 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_jog_nudge.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 698 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_src_mode.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 699 | PASS\* | go:internal/cli, go:pkg/webui, test_ui_mod.py, test_ui_perf.py | doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 700 | PASS | go:pkg/webui, test_boot_safety.sh, test_rootfs_overlay.sh, test_hook_features.c, test_rt_budget.c, test_rt_callback.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 701 | PASS\* | test_gen1_turbo.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); turbo-stress.sh: not part of suites.py; not rerun on the final tree |
| 702 | PASS\* | go:pkg/webui, test_rt_budget.c, test_dvs_decoder.c, test_dvsd.c, test_dvs_rt.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 703 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 704 | PASS | go:pkg/mods, go:pkg/webui, test_mods.py, test_az01_packer.py, test_data_bundle.py, test_ui_mod.py, test_inspector_parity.cjs, test_qml_cache.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 705 | PASS | test_cfx_454.c, test_flanger_scope.c, test_jet_flanger.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 706 | PASS | test_mods.py, test_inspector_parity.cjs, test_rt_callback.c, test_enginex_rmxd.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 707 | PASS\* | go:pkg/stagelinq, go:pkg/tracklist, go:pkg/webui, test_ui_mod.py, test_tracklist.js, test_tracklist_enginex.js | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 708 | PASS | go:cmd/enginex-installer, go:internal/datagrow, go:internal/installer/azimg, go:internal/installer/ext4, go:internal/installer/proto, go:internal/installer/proto/azupdate, go:internal/installer/proto/fastboot, go:internal/installer/proto/rockchip, go:internal/installer/proto/sparse, go:internal/installer/usb, test_data_bundle.py | - |
| 709 | PASS\* | test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 710 | PASS | go:pkg/analyzer, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/webui, test_analysis_takeover.c, test_hook_features.c, test_overview_maxima.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_stream_overview.c, test_trackgain.c, test_rootfs_overlay.sh, test_az04_hook.c, test_overview_rgb_3band.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 711 | PASS\* | go:docs/mods/src/dual-os-switch, go:pkg/mods, go:pkg/webui, test_mods.py, test_inspector_parity.cjs, test_rkb_switch.sh | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 712 | PASS\* | go:pkg/providers, go:pkg/webui, test_spotify_review.py, test_ui_mod_bh2.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 713 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 714 | PASS\* | go:pkg/enginedb, go:pkg/prolink, go:pkg/webui, test_ui_mod.py, test_ui_mod_issue485.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 715 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 716 | PASS\* | go:pkg/webui, test_ui_perf.py, test_settings_copy_ui.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 717 | PASS | test_boot_anim.py, test_data_bundle.py, test_site_redesign.py, test_ui_mod.py, test_splash_tool.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 718 | PASS | go:pkg/enginedb | - |
| 719 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 720 | PASS | go:internal/cli, go:pkg/webui, test_ui_mod.py, test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 721 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 722 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 723 | PASS | go:pkg/webui, test_ui_mod.py | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 724 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 725 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 726 | PASS\* | test_color_fx_hook.c, test_color_fx_new.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 727 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_color_fx_new.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 728 | PASS | test_ui_perf.py, test_ui_mod.py | - |
| 729 | PASS | test_ui_mod.py | - |
| 730 | PASS | test_data_bundle.py, test_splash_tool.py, test_boot_anim.py, test_bootvid_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 731 | PASS | test_data_bundle.py | gate (5.4.0.6) |
| 732 | PASS | go:internal/installer/ext4, test_data_bundle.py | - |
| 733 | PASS | go:internal/installer/ext4 | - |
| 734 | PASS | test_data_bundle.py | - |
| 735 | PASS | test_data_bundle.py | - |
| 736 | PASS | test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 737 | PASS | test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 738 | PASS | go:pkg/webui, test_data_bundle.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 739 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 740 | PASS | test_ui_mod.py, test_rootfs_overlay.sh | - |
| 741 | PASS | test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 742 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree; jog-scratch-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 743 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); jog-scratch-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 744 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 745 | PASS | test_ui_mod.py | - |
| 746 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 747 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 748 | PASS\* | go:pkg/webui, test_az01_packer.py | test_gen1_ssh_password.sh: needs an unpacked release image; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 749 | PASS\* | test_data_bundle.py, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_gen2_ssh_hostkey.sh: needs an unpacked stock image; not rerun on the final tree |
| 750 | PASS | go:pkg/bridge, test_rekordbox_stage.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 751 | PASS | test_az01_packer.py, test_data_bundle.py | - |
| 752 | PASS | test_gen2_img.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 753 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 754 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree; jog-scratch-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 755 | PASS | go:pkg/webui, test_boot_safety.sh, crash-log-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 756 | PASS\* | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); log-copy-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 757 | PASS\* | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); pid1-stop-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 758 | PASS | test_64bit_board_lists.py, test_gen2_gate_guards.py, test_hook_feature_coverage.py, upgrade gates (7 gates), test_az04_hook.c | gate (5.4.0.6); + deck step (recorded when the row shipped; not repeated in this release) |
| 759 | PASS\* | test_ui_mod.py | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 760 | PASS\* | go:pkg/webui, test_ui_mod.py | doc-shots.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 761 | PASS | test_hook_feature_coverage.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 762 | PASS | test_64bit_board_lists.py, test_az04_hook.c | - |
| 763 | PASS | test_boot_anim.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 764 | PASS\* | go:internal/cli, go:pkg/webui, upgrade gates (7 gates) | + deck step (recorded when the row shipped; not repeated in this release); prolink-stop-replay.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 765 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 766 | PASS | test_ui_mod.py | - |
| 767 | PASS\* | test_lang_switch_compare.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 768 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 769 | PASS | test_rekordbox_stage.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 770 | PASS\* | test_flanger_scope.c, test_pioneer_selector.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 771 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 772 | PASS | go:docs/mods/src/usb-4ch-mixer | + deck step (recorded when the row shipped; not repeated in this release) |
| 773 | PASS | go:pkg/mods | + deck step (recorded when the row shipped; not repeated in this release) |
| 774 | PASS | go:pkg/mods | + deck step (recorded when the row shipped; not repeated in this release) |
| 775 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 776 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 777 | PASS | go:pkg/analyzer, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 778 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 779 | PASS | go:pkg/analyzer, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 780 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 781 | PASS\* | test_reverb_time.c, test_stems_feature.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); test_reverb_beatfx_540.c: driver of a real-Engine sandbox; not rerun on the final tree; test_reverb_beatfx_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 782 | PASS\* | test_flanger_scope.c, test_px_phase_bands.c | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 783 | PASS | go:docs/mods/src/track-tags/src, go:pkg/offsetengine, go:pkg/prolink, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 784 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 785 | PASS | test_rt_budget.c, test_rt_callback.c, test_hook_features.c, test_mixstream_hook.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 786 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 787 | PASS | go:pkg/analyzer, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 788 | PASS | go:internal/cli, go:pkg/enginedb, go:pkg/offsetengine, go:pkg/providers, go:pkg/traktor, go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 789 | PASS | go:cmd/enginex-relay, go:internal/stems, go:internal/stemsproc, go:pkg/webui, test_stems_deck_list_qml.py, test_quality507.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 790 | PASS | test_stems_manager_qml.py, test_stems_prepare507_qml.py, test_stems_reanalyze_qml.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 791 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 792 | PASS | go:pkg/webui, test_ui_mod.py, test_rest_hidden_waveforms.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 793 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 794 | PASS | go:cmd/enginex-installer | - |
| 795 | PASS | go:pkg/webui, test_ui_mod_issue513.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 796 | PASS | go:pkg/webui, test_mic_fx_hook.c, test_rt_budget.c, test_rt_callback.c, test_output_eq_mic_fx.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 797 | PASS | go:pkg/webui, test_output_eq_mic_fx.c, test_sclive_aux.c, test_mic_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 798 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 799 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 800 | PASS | test_ui_mod.py | - |
| 801 | PASS | test_pioneer_selector.c, test_px_off_golden.c, test_px_phase_bands.c | - |
| 802 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 803 | PASS | test_ui_mod_issue485.py, test_ui_mod_issue314.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 804 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 805 | PASS | test_ui_mod_issue513.py | - |
| 806 | PASS | test_ui_mod_issue513.py | - |
| 807 | PASS | test_ui_mod_issue513.py | - |
| 808 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 809 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 810 | PASS | go:internal/stems, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 811 | PASS | test_az01_packer.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 812 | PASS | test_az01_packer.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 813 | PASS | test_data_bundle.py | - |
| 814 | PASS | test_az04_hook.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 815 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 816 | PASS | go:pkg/enginedb | - |
| 817 | PASS | go:pkg/enginedb | - |
| 818 | PASS | go:pkg/enginedb, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 819 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 820 | PASS | go:pkg/enginedb | - |
| 821 | PASS | go:pkg/providers | + deck step (recorded when the row shipped; not repeated in this release) |
| 822 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 823 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 824 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 825 | PASS | go:pkg/deemixclient | - |
| 826 | PASS | go:internal/cli, go:pkg/deemixclient | + deck step (recorded when the row shipped; not repeated in this release) |
| 827 | PASS | go:pkg/deemixclient | + deck step (recorded when the row shipped; not repeated in this release) |
| 828 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 829 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 830 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 831 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 832 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 833 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 834 | PASS | go:docs/mods/src/dmx-studio | - |
| 835 | PASS | go:pkg/mods, test_mods.py | - |
| 836 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 837 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 838 | PASS | go:docs/mods/src/dmx-studio | - |
| 839 | PASS | go:docs/mods/src/dmx-studio, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 840 | PASS | go:docs/mods/src/dmx-studio | - |
| 841 | PASS | go:docs/mods/src/dmx-studio | - |
| 842 | PASS | go:docs/mods/src/dmx-studio | - |
| 843 | PASS | go:docs/mods/src/dmx-studio | - |
| 844 | PASS | test_ui_mod.py | - |
| 845 | PASS | test_az04_hook.c, test_hook_features.c, test_link_clock_start.c, test_stems_feature.c | - |
| 846 | PASS | go:pkg/stagelinq | - |
| 847 | PASS | test_checklist_citations.py | - |
| 848 | PASS | go:pkg/bridge, test_twin_scoped_kill.py, test_data_bundle.py, test_gen2_gate_tool.py, test_rekordbox_analysis.py | - |
| 849 | PASS | test_mic_fx_hook.c | - |
| 850 | PASS | test_mic_fx_hook.c | - |
| 851 | PASS | test_mic_fx_hook.c, test_rt_callback.c | - |
| 852 | PASS | go:pkg/webui, test_ui_mod.py, test_az04_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 853 | PASS\* | test_ui_mod.py | gate (5.4.0.6); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 854 | PASS | test_ui_mod.py | - |
| 855 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 856 | PASS | test_boot_anim.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 857 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 858 | PASS | test_engine_choice.py, test_quality507.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 859 | PASS\* | test_ui_monkey.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 860 | PASS | test_ui_monkey.py | - |
| 861 | PASS | test_ui_monkey.py | - |
| 862 | PASS | test_ui_monkey.py | - |
| 863 | PASS\* | test_ui_monkey.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 864 | PASS | test_deck_root.py, test_gen2_gate_guards.py, upgrade gates (7 gates) | - |
| 865 | PASS\* | go:pkg/webui, test_auto_tracklist_qml.py | auto-tracklist-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 866 | PASS | go:pkg/dbhealer | - |
| 867 | PASS | test_suites.py | - |
| 868 | PASS | go:pkg/webui, test_ui_mod_issue513.py, tidal-stems-sandbox.sh | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 869 | PASS | tidal-stems-sandbox.sh | - |
| 870 | PASS | go:pkg/webui, test_ui_mod_issue513.py | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 871 | PASS | test_ui_mod_issue513.py | gate (5.4.0.6) |
| 872 | PASS | test_ui_mod_issue513.py, tidal-stems-sandbox.sh | gate (5.4.0.6) |
| 873 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 874 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 875 | PASS | go:pkg/webui, test_ui_mod_issue513.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 876 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 877 | PASS | test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 878 | PASS | go:pkg/mods | - |
| 879 | PASS | go:pkg/mods | - |
| 880 | PASS\* | test_dvs_scratch_site.py, test_ui_mod.py, test_dvs_motion.c, test_dvs_route.c, test_rt_budget.c, test_rt_callback.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 881 | PASS\* | test_dvs_motion.c, test_dvs_route.c, test_dvs_rt.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 882 | PASS | test_dvsd.c, test_dvs_route.c | - |
| 883 | PASS\* | test_dvsd.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 884 | PASS | go:pkg/webui, test_ui_mod.py, tidal-stems-sandbox.sh | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 885 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 886 | PASS | go:pkg/webui, test_ui_mod.py, test_library_analyze.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 887 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 888 | PASS | go:pkg/dbhealer | - |
| 889 | PASS | test_fx_ramp_layout.py, test_dsp_smooth.c, test_fx_ramp_owner.c, test_rt_callback.c | gate (5.4.0.6) |
| 890 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 891 | PASS | test_ui_mod.py | - |
| 892 | PASS | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 893 | PASS | go:pkg/dbhealer | - |
| 894 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 895 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 896 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 897 | PASS | go:pkg/dbhealer | - |
| 898 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 899 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 900 | PASS | go:pkg/webui, test_shadow_analysis.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 901 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 902 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 903 | PASS | test_ui_mod.py | - |
| 904 | PASS | go:pkg/webui, test_ui_mod.py, test_shadow_line.c, test_shadow_position_follow.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 905 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 906 | PASS | test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 907 | PASS | go:pkg/webui, test_ui_mod_issue514.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 908 | PASS | go:pkg/bridge, go:pkg/webui, test_az04_hook.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 909 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 910 | PASS | go:pkg/bridge, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 911 | PASS | test_check_link_ondemand.py, test_ui_mod.py | - |
| 912 | PASS | test_ui_mod.py | - |
| 913 | PASS | go:pkg/bridge, go:pkg/webui, test_az04_hook.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 914 | PASS | test_az04_hook.c | - |
| 915 | PASS | test_integrate.sh | - |
| 916 | PASS | go:pkg/bridge | - |
| 917 | PASS | go:pkg/bridge | - |
| 918 | PASS | go:pkg/bridge, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 919 | PASS | go:pkg/bridge | - |
| 920 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 921 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 922 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 923 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 924 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 925 | PASS | go:pkg/webui | gate (5.4.0.6); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 926 | PASS | go:internal/cli, test_az04_hook.c, test_stems_folder_row.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 927 | PASS | test_az04_hook.c | - |
| 928 | PASS | upgrade gates (7 gates) | - |
| 929 | CHECK | - | - |
| 930 | PASS | upgrade gates (7 gates), test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 931 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 932 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 933 | PASS\* | go:pkg/webui, test_preview_button.py | + deck step (recorded when the row shipped; not repeated in this release); preview-sound-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 934 | PASS | test_edisksd_hook.c | - |
| 935 | PASS | go:pkg/bridge, go:pkg/rekordbox | + deck step (recorded when the row shipped; not repeated in this release) |
| 936 | PASS | go:pkg/bridge | - |
| 937 | PASS | go:pkg/bridge | - |
| 938 | PASS | go:pkg/webui, test_az04_hook.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 939 | PASS | go:pkg/webui, test_az04_hook.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 940 | PASS | test_integrate.sh | - |
| 941 | PASS | go:pkg/bridge | - |
| 942 | PASS | go:pkg/bridge | - |
| 943 | PASS | go:pkg/bridge | - |
| 944 | PASS | go:pkg/bridge | - |
| 945 | PASS | go:pkg/bridge | - |
| 946 | PASS | go:pkg/bridge | - |
| 947 | PASS | go:pkg/bridge | - |
| 948 | PASS | go:pkg/bridge, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 949 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 950 | PASS | test_preview_button.py | - |
| 951 | PASS | go:pkg/webui, test_preview_button.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 952 | PASS | test_ui_mod.py | - |
| 953 | PASS | go:internal/shadowmount, go:pkg/bridge, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 954 | PASS\* | test_ui_perf.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 955 | PASS | test_browser_lifetimes.py | - |
| 956 | PASS | test_browser_lifetimes.py | - |
| 957 | PASS | test_browser_lifetimes.py | - |
| 958 | PASS | test_browser_lifetimes.py | - |
| 959 | PASS | test_ui_mod.py | - |
| 960 | PASS | test_settings_copy_ui.py | - |
| 961 | PASS | test_ui_mod.py | - |
| 962 | PASS | test_rekordbox_browse.c | - |
| 963 | PASS | test_az04_hook.c | - |
| 964 | PASS | test_stems_feature.c | - |
| 965 | PASS | test_shadow_position_follow.c, test_tap4_hook.c | - |
| 966 | PASS | test_shadow_position_follow.c, test_stems_feature.c, test_trackgain.c | - |
| 967 | PASS | test_edisksd_hook.c | - |
| 968 | PASS | test_ui_monkey.py | - |
| 969 | PASS | test_ui_monkey.py | - |
| 970 | PASS | test_ui_monkey.py | - |
| 971 | PASS | test_ui_monkey.py | - |
| 972 | PASS | go:pkg/webui, test_ui_mod_old_numbers.py, tidal-stems-sandbox.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 973 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 974 | PASS\* | test_ui_perf.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 975 | PASS\* | test_browse_storm.py | browse-storm-short.sh: not part of suites.py; not rerun on the final tree |
| 976 | CHECK | - | - |
| 977 | PASS | test_list_row_cost.py | - |
| 978 | PASS | test_browser_lifetimes.py | - |
| 979 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 980 | PASS\* | go:pkg/webui, test_ui_mod.py, test_rt_budget.c, test_rt_callback.c, test_stem_fx.c, test_stem_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 981 | PASS\* | test_stem_fx_hook.c | test_reader.py: needs the disk images made on a Mac; not rerun on the final tree; stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 982 | PASS\* | test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 983 | PASS\* | test_ui_mod.py, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 984 | PASS\* | test_px_stock_controls.c | px-controls-sandbox.sh: not part of suites.py; not rerun on the final tree; test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 985 | PASS\* | test_fx_ms.c, test_px_stock_controls.c | px-controls-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 986 | PASS\* | test_fx_ms_ui.py | px-controls-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 987 | PASS | test_list_row_cost.py | - |
| 988 | PASS | test_ui_perf.py | - |
| 989 | PASS\* | test_ui_perf.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 990 | PASS\* | test_ui_perf.py | browse-storm.sh: not part of suites.py; not rerun on the final tree |
| 991 | PASS\* | test_browser_lifetimes.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 992 | PASS | test_color_fx_new.c, test_color_fx_threads.c, test_hook_memory.c, test_ms_lazy.c, test_px_off_golden.c, test_rt_callback.c | - |
| 993 | PASS | test_hook_memory.c | - |
| 994 | PASS | hook-static-memory | - |
| 995 | PASS\* | go:pkg/webui | ui-monkey.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 996 | PASS\* | go:pkg/webui, test_ui_perf.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 997 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 998 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 999 | PASS | go:pkg/providers | - |
| 1000 | PASS\* | test_live_stems.c, test_live_stems_hook.c, test_rt_callback.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1001 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1002 | PASS | go:internal/deemixd, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1003 | PASS | go:pkg/webui, test_row_art.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1004 | PASS | test_list_row_cost.py | - |
| 1005 | PASS\* | test_bt_out.c, test_rt_callback.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1006 | PASS | test_perf_optimizations.c | - |
| 1007 | PASS | test_ui_mod.py | - |
| 1008 | PASS\* | test_dvs_decoder.c, test_dvs_start.c, test_dvsd.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1009 | PASS | go:pkg/enginedb, go:pkg/traktor, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1010 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1011 | PASS\* | test_panel_identity.py, test_ui_mod.py | fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1012 | PASS | panel-sweep.sh | - |
| 1013 | PASS\* | test_live_stems_hook.c, test_stem_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1014 | PASS | go:pkg/deemixclient, tidal-stems-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 1015 | PASS | go:pkg/webui, test_ui_mod_issue513.py, test_stems_deck_list_qml.py, tidal-stems-sandbox.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1016 | PASS | tidal-stems-sandbox.sh | - |
| 1017 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_mixer_inputs.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1018 | PASS | test_launcher_certificates.py | - |
| 1019 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_mixer_inputs.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1020 | PASS\* | go:pkg/webui, test_mixer_inputs.c, test_dvsd.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1021 | PASS | test_dsp_smooth.c, test_mixer_inputs.c | - |
| 1022 | PASS\* | test_mixer_inputs.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1023 | PASS | test_mixer_inputs.c | - |
| 1024 | PASS | go:pkg/webui, test_mixer_inputs.c, test_dvsd.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1025 | PASS\* | test_stem_solo.c, test_rt_callback.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1026 | PASS\* | test_stem_fx_hook.c, test_live_stems_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1027 | PASS | test_edisksd_hook.c | - |
| 1028 | PASS | go:pkg/webui, test_ui_mod_issue485.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1029 | PASS | go:pkg/webui, test_boot_anim.py, test_bootvid_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1030 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1031 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1032 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1033 | PASS | test_source_bank_recall.py | - |
| 1034 | PASS | test_comment_column.py, test_dual_column.py | - |
| 1035 | PASS | go:pkg/webui, test_ui_mod.py, test_dsp_smooth.c, test_src_mode.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1036 | PASS\* | go:pkg/webui, test_ui_mod.py, test_dvs_motion.c, test_dvs_route.c, test_dvs_rt.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1037 | PASS | test_mic_live.c | - |
| 1038 | PASS | test_mods_hide_screens.py | - |
| 1039 | PASS\* | test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1040 | PASS | test_live_stems_hook.c, test_stem_fx_hook.c | - |
| 1041 | PASS\* | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); power-off-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1042 | PASS | go:pkg/bridge | - |
| 1043 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1044 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1045 | PASS | go:pkg/providers | - |
| 1046 | PASS\* | test_ui_mod.py | fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1047 | PASS | go:pkg/deemixclient, go:pkg/providers | - |
| 1048 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1049 | PASS | test_ui_mod.py | - |
| 1050 | PASS | go:pkg/webui, test_fx_ms_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1051 | PASS | test_ui_mod.py | - |
| 1052 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1053 | PASS | test_ui_perf.py | - |
| 1054 | PASS | go:pkg/bridge, go:pkg/compat | - |
| 1055 | PASS | test_stems_feature.c | - |
| 1056 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1057 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1058 | PASS | test_analysis_takeover.c | - |
| 1059 | PASS | test_ui_mod.py | - |
| 1060 | PASS | test_ui_mod.py | - |
| 1061 | PASS | test_ui_mod.py | - |
| 1062 | PASS | test_ui_perf.py | - |
| 1063 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 1064 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1065 | PASS | test_layout_notes.py | - |
| 1066 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 1067 | PASS | go:pkg/providers | - |
| 1068 | PASS | test_ui_mod.py | - |
| 1069 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1070 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1071 | PASS | test_ui_mod.py | - |
| 1072 | PASS | go:pkg/mods, test_mods.py | - |
| 1073 | PASS | go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1074 | PASS | go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1075 | PASS\* | go:pkg/mods, go:pkg/webui, test_mod_tiles.py, test_inspector_parity.cjs | + deck step (recorded when the row shipped; not repeated in this release); mod-tiles-review-sandbox.sh: not part of suites.py; not rerun on the final tree; mod-tiles-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1076 | PASS | go:pkg/mods | - |
| 1077 | PASS | test_stems_identity_qml.py, test_stems_manager_qml.py, test_stems_console_pin_qml.py | - |
| 1078 | PASS | go:pkg/webui, test_docs_5403_labels.py, test_stems_console_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1079 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1080 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1081 | PASS | test_ui_perf.py | - |
| 1082 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1083 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1084 | PASS | test_console_parity.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 1085 | PASS | test_console_parity.py | - |
| 1086 | PASS | test_console_parity.py | - |
| 1087 | PASS | test_console_parity.py | - |
| 1088 | PASS | test_console_parity.py | - |
| 1089 | PASS | test_console_parity.py | - |
| 1090 | PASS | test_console_parity.py | - |
| 1091 | PASS | go:pkg/webui, test_console_parity.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1092 | CHECK | - | - |
| 1093 | PASS | test_console_parity.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 1094 | PASS | test_console_parity.py | - |
| 1095 | PASS | test_console_parity.py | - |
| 1096 | PASS | test_console_parity.py | - |
| 1097 | PASS | test_console_parity.py | - |
| 1098 | PASS | test_console_parity.py | - |
| 1099 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1100 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1101 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1102 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 1103 | PASS | test_track_turns.py, test_track_turns.c | - |
| 1104 | PASS\* | test_ui_mod.py, test_dvs_tempo.c, test_dvsd.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1105 | PASS\* | test_ui_mod.py, test_dvs_needle.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1106 | PASS | test_dvs_needle.c | - |
| 1107 | PASS | test_ui_mod.py | - |
| 1108 | PASS | test_ui_mod.py | - |
| 1109 | PASS\* | test_ui_mod.py, test_dvs_needle.c, test_dvsd.c | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1110 | PASS | test_dvs_needle.c | - |
| 1111 | PASS | test_dvs_needle.c | - |
| 1112 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_mixer_inputs.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1113 | PASS | test_ui_mod.py | - |
| 1114 | PASS | test_dvsd.c, test_dvs_needle.c | - |
| 1115 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1116 | PASS | test_ui_mod.py | - |
| 1117 | PASS | test_ui_mod.py, test_dvs_needle.c | - |
| 1118 | PASS | go:pkg/webui, test_console_parity.py, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1119 | PASS | go:pkg/webui, test_ui_mod.py, test_edisksd_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1120 | PASS | go:pkg/webui, test_ui_mod.py, test_edisksd_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1121 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1122 | PASS | test_boot_anim.py | - |
| 1123 | PASS\* | test_data_bundle.py | gen2-start-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1124 | PASS\* | test_boot_anim.py | gen2-start-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1125 | CHECK | - | - |
| 1126 | PASS | test_boot_anim.py | - |
| 1127 | PASS\* | test_boot_anim.py | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release); gen2-start-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1128 | PASS\* | test_data_bundle.py, test_rootfs_overlay.sh | gen2-start-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1129 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1130 | PASS | test_console_parity.py | - |
| 1131 | PASS | go:pkg/webui, test_ui_mod.py, test_mic_fx_hook.c, test_rt_callback.c, test_mic2_fx_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1132 | PASS | test_input_wait.c, test_stems_feature.c | - |
| 1133 | PASS | test_ui_mod.py, test_start_later.py | - |
| 1134 | PASS | test_layer_switch_fast.py, test_start_later.py | - |
| 1135 | PASS | test_start_later.py | - |
| 1136 | PASS | go:pkg/webui, test_track_arrows.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1137 | PASS\* | go:pkg/webui, test_headphone_gain_row.py, test_console_parity.py, test_rt_callback.c, test_headphone_gain.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1138 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1139 | PASS\* | go:pkg/webui, test_rt_callback.c, test_stem_solo.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1140 | PASS | test_song_sound_hook.c, test_stem_solo.c | - |
| 1141 | PASS | test_stem_solo.c | - |
| 1142 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1143 | PASS\* | test_rt_callback.c, test_sync_phase.c | + deck step (recorded when the row shipped; not repeated in this release); stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1144 | PASS | test_az04_hook.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 1145 | PASS | test_rt_budget.c, test_rt_callback.c, test_song_reader.c, test_song_sound_hook.c | - |
| 1146 | PASS | test_rt_callback.c, test_keylock_curve.c | - |
| 1147 | PASS | test_song_sound_hook.c | - |
| 1148 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1149 | PASS | test_song_sound_hook.c | - |
| 1150 | PASS | go:pkg/webui, test_stems_home.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1151 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1152 | PASS | go:pkg/webui, test_az04_hook.c, test_stems_feature.c, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1153 | PASS | test_ui_mod.py | - |
| 1154 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1155 | PASS | go:pkg/webui, test_stems_home.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1156 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1157 | PASS | test_rt_callback.c, test_keylock_grid.c | - |
| 1158 | PASS | test_sync_phase.c | - |
| 1159 | PASS | go:pkg/webui, test_stems_home.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1160 | PASS | go:pkg/webui, test_stems_home.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1161 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_console_pin_qml.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1162 | PASS | test_keylock_grid.c | - |
| 1163 | PASS | test_sync_phase.c | - |
| 1164 | PASS | test_keylock_grid.c | - |
| 1165 | PASS | test_stem_solo.c | - |
| 1166 | PASS | test_ui_mod.py | - |
| 1167 | PASS | test_sync_phase.c | - |
| 1168 | PASS | test_keylock_grid.c | - |
| 1169 | PASS | test_ui_perf.py, test_stems_deck_list_qml.py | - |
| 1170 | PASS | go:pkg/mods, test_mods.py, test_mods_hide_screens.py | - |
| 1171 | PASS | test_ui_mod.py | - |
| 1172 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb | - |
| 1173 | PASS | go:internal/cli | - |
| 1174 | PASS | go:pkg/bridge | - |
| 1175 | PASS | go:pkg/dbhealer | - |
| 1176 | PASS | go:pkg/enginedb, go:pkg/webui, test_console_parity.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1177 | PASS | go:internal/stems, go:pkg/webui, test_stems_console_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1178 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1179 | PASS | test_edisksd_hook.c, test_folders_ahead.c | - |
| 1180 | PASS | test_perf_optimizations.c | - |
| 1181 | PASS\* | test_local_sources.c | no-internet-world.sh: not part of suites.py; not rerun on the final tree |
| 1182 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1183 | PASS | test_wifi_suppression.py | - |
| 1184 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1185 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1186 | PASS | go:internal/deezer | - |
| 1187 | PASS | go:internal/deemixd, go:pkg/deemixclient, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1188 | PASS | go:internal/stems | - |
| 1189 | PASS | go:internal/stems, go:internal/stemsproc, go:pkg/webui, test_stems_console_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1190 | PASS | go:internal/stemsd | - |
| 1191 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1192 | PASS | test_dvs_needle.c, test_dvs_spin.c | - |
| 1193 | PASS | test_dvs_tempo.c | - |
| 1194 | PASS | test_ui_mod.py, test_dvs_tempo.c | - |
| 1195 | PASS | go:internal/stems, go:pkg/webui, test_stems_console_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1196 | PASS | go:pkg/prolink | - |
| 1197 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1198 | PASS | go:pkg/webui, test_stagelinq_timeout_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1199 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1200 | PASS | test_ui_mod.py | - |
| 1201 | PASS | go:pkg/mods, test_console_parity.py | - |
| 1202 | PASS | test_ui_mod.py | - |
| 1203 | PASS | go:pkg/dbhealer | - |
| 1204 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1205 | PASS | test_launcher_python.py | - |
| 1206 | PASS | test_drive_stems.py | - |
| 1207 | PASS | test_launcher_python.py | - |
| 1208 | PASS\* | go:pkg/webui, test_computer_mode_start.sh | computer-mode-sandbox.sh: not part of suites.py; not rerun on the final tree; TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1209 | PASS | test_boot_safety.sh, test_computer_mode_start.sh | - |
| 1210 | PASS\* | test_computer_mode_start.sh | computer-mode-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1211 | PASS | test_computer_mode_start.sh | - |
| 1212 | PASS | test_drive_stems.py, test_launcher_drive.py, test_stems_plain.c | - |
| 1213 | PASS | test_drive_stems.py | - |
| 1214 | PASS | test_drive_stems.py | - |
| 1215 | PASS | go:internal/stems | - |
| 1216 | PASS\* | test_pack_delta.py, test_qml_cache.c | pack-tree-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1217 | PASS | test_dvs_scratch_site.py, test_dvs_read.c, test_dvs_route.c, test_rt_callback.c, test_dvs_run.c | - |
| 1218 | PASS | test_ui_mod.py | - |
| 1219 | PASS | go:internal/stems, go:pkg/webui, test_drive_stems.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1220 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1221 | PASS | go:internal/stems, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1222 | PASS | go:pkg/webui, test_stems_console_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1223 | PASS | go:pkg/webui, test_stems_computers_qml.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1224 | PASS | go:pkg/webui, test_custom_pads.py, test_custom_pads_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1225 | PASS\* | test_ui_mod.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 1226 | PASS | test_ui_mod.py, test_local_sources.c | - |
| 1227 | PASS | test_analysis_takeover.c, test_drive_protect.c | - |
| 1228 | PASS | go:pkg/prolink, go:pkg/webui, test_edisksd_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1229 | PASS | test_edisksd_hook.c | - |
| 1230 | PASS | go:pkg/bridge, go:pkg/prolink | - |
| 1231 | PASS\* | go:internal/driverest | power-off-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1232 | PASS | go:internal/driverest | - |
| 1233 | PASS | test_dvs_scratch_site.py, test_dvs_route.c, test_rt_callback.c, test_dvs_slip.c | - |
| 1234 | PASS | test_ui_mod.py | - |
| 1235 | PASS | go:pkg/webui, test_console_parity.py, test_console_pin_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1236 | PASS | go:pkg/webui, test_console_settings_file_page.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1237 | PASS | go:pkg/webui, test_ui_mod.py, test_mic_echo_beat.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1238 | PASS | test_mic_echo_beat.c | - |
| 1239 | PASS | test_mic_echo_beat.c | - |
| 1240 | CHECK | - | - |
| 1241 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1242 | PASS | test_custom_pads.py, test_ui_mod.py | - |
| 1243 | PASS | test_list_top_579.py | - |
| 1244 | PASS | test_list_top_579.py, test_ui_mod.py | - |
| 1245 | PASS | test_ui_mod.py | - |
| 1246 | PASS | test_auto_mix_ui.py, test_ui_mod.py, test_dvs_spin.c | - |
| 1247 | PASS | test_stems_track_screen_qml.py | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release) |
| 1248 | PASS | test_engine_choice.py | - |
| 1249 | PASS | go:pkg/rbstate, go:pkg/webui, test_rekordbox_browse.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1250 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1251 | PASS | go:internal/qmlpage, go:pkg/mods | - |
| 1252 | PASS | go:pkg/mods | - |
| 1253 | PASS | go:pkg/mods, test_boot_safety.sh | - |
| 1254 | PASS | go:pkg/mods, test_console_parity.py | - |
| 1255 | PASS | go:internal/qmlpage | - |
| 1256 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1257 | PASS | go:pkg/prolink, go:pkg/rekordbox, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1258 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1259 | PASS | go:pkg/webui, test_auto_mix_ui.py, test_auto_mix_hook.c, test_rt_budget.c, test_rt_callback.c, test_auto_mix.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1260 | PASS | test_auto_mix_ui.py, test_auto_mix.c | - |
| 1261 | PASS | test_auto_mix_ui.py | - |
| 1262 | PASS | test_auto_mix_ui.py | - |
| 1263 | PASS | test_auto_mix_ui.py, test_auto_mix.c, test_auto_mix_hook.c | - |
| 1264 | PASS | go:internal/qmlpage | - |
| 1265 | PASS | go:pkg/mods, test_boot_safety.sh | - |
| 1266 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1267 | PASS | test_ui_mod.py | - |
| 1268 | PASS | test_ui_mod.py | - |
| 1269 | PASS | test_auto_mix_ui.py | - |
| 1270 | PASS | test_auto_mix_ui.py | - |
| 1271 | PASS | go:pkg/prolink | - |
| 1272 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1273 | PASS | go:pkg/prolink, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1274 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1275 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1276 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1277 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1278 | PASS | go:pkg/prolink | - |
| 1279 | PASS | go:pkg/prolink | - |
| 1280 | PASS | go:pkg/prolink | - |
| 1281 | PASS | test_dvs_motion.c | - |
| 1282 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1283 | PASS | go:pkg/prolink, go:pkg/resourceguard | - |
| 1284 | PASS | test_mod_sound.c, test_mod_sound_hook.c, test_rt_budget.c, test_rt_callback.c | - |
| 1285 | PASS | go:pkg/mods, go:pkg/webui, test_console_parity.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1286 | PASS | test_mod_sound.c, test_mod_sound_hook.c | - |
| 1287 | PASS | test_inspector_parity.cjs | - |
| 1288 | PASS | test_drive_stems.py | - |
| 1289 | PASS | go:pkg/webui, test_dvs_motion.c, test_dvs_route.c, test_dvs_rt.c, test_rt_budget.c, test_rt_callback.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1290 | PASS | go:pkg/webui, test_ui_mod.py, test_dvs_missing.c, test_dvs_route.c, test_dvsd.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1291 | PASS | test_dvs_decoder.c | - |
| 1292 | PASS | test_dvs_route.c | - |
| 1293 | PASS | test_auto_mix_ui.py, test_ui_mod.py | - |
| 1294 | PASS | test_dvs_inputs.c | - |
| 1295 | PASS | go:pkg/webui, test_console_parity.py, test_dvs_route.c, test_dvs_rt.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1296 | PASS | test_dvs_inputs.c, test_dvs_rt.c, test_dvsd.c | - |
| 1297 | PASS | test_dvs_rt.c | - |
| 1298 | CHECK | - | - |
| 1299 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1300 | PASS | test_console_parity.py, test_ui_mod.py | - |
| 1301 | PASS | test_cue_light.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 1302 | PASS | test_cue_light.py, test_rootfs_overlay.sh | - |
| 1303 | PASS | test_song_sound_hook.c | - |
| 1304 | PASS | test_mic_live.c | - |
| 1305 | PASS | test_dvs_route.c | - |
| 1306 | PASS | test_ui_mod.py | - |
| 1307 | PASS | test_song_reader.c, test_dsp_smooth.c, test_mixer_inputs.c, test_rt_budget.c, test_rt_callback.c | - |
| 1308 | PASS | go:cmd/enginex-relay, go:internal/stems | - |
| 1309 | PASS | go:internal/stemsd, test_worker.py | - |
| 1310 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1311 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1312 | PASS | go:pkg/deemixclient, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1313 | PASS | test_s13_audio_guards.c | - |
| 1314 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1315 | PASS | go:pkg/deemixclient, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1316 | PASS | test_data_bundle.py, test_dvsd.c | - |
| 1317 | PASS | test_drive_stems.py | - |
| 1318 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1319 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1320 | PASS | test_dvs_change.c, test_dvs_inputs.c | - |
| 1321 | PASS | test_ui_mod.py, test_dvs_motion.c, test_dvs_route.c, test_dvsd.c | - |
| 1322 | PASS | test_official_bug_sites.py | - |
| 1323 | PASS | test_preview_deck.py | - |
| 1324 | PASS | test_engine_connect_ask.py | - |
| 1325 | PASS | test_ui_mod.py | - |
| 1326 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1327 | PASS | go:pkg/stagelinq, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1328 | PASS | test_dvs_needle.c | - |
| 1329 | PASS | test_dvs_change.c | - |
| 1330 | PASS | test_preview_deck.py | - |
| 1331 | PASS | test_track_turns.py, test_track_turns.c | - |
| 1332 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1333 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1334 | PASS | test_layer_colours.c | - |
| 1335 | PASS | go:pkg/webui, test_engine_connect_ask.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1336 | PASS | test_layer_colours.c | - |
| 1337 | PASS | go:pkg/webui, test_auto_mix_ui.py, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1338 | PASS\* | test_ui_mod.py, test_rt_budget.c, test_rt_callback.c, test_stem_fx.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1339 | PASS\* | test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1340 | CHECK | - | - |
| 1341 | PASS | test_launcher_drive.py, test_drive_stems.py | - |
| 1342 | PASS | go:pkg/prolink | - |
| 1343 | PASS | go:pkg/prolink | - |
| 1344 | PASS | go:pkg/prolink | - |
| 1345 | PASS | go:pkg/prolink | - |
| 1346 | CHECK | - | - |
| 1347 | CHECK | - | - |
| 1348 | PASS | go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb | - |
| 1349 | PASS | test_dvs_scratch_site.py, test_platter_join.py, test_ui_mod.py, test_dvs_rest.c, test_dvs_route.c, test_dvsd.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 1350 | PASS | test_ui_mod.py | - |
| 1351 | PASS | test_ui_mod.py | - |
| 1352 | PASS | test_ui_mod.py | - |
| 1353 | PASS | go:pkg/prolink | - |
| 1354 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1355 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1356 | PASS | go:pkg/prolink | - |
| 1357 | PASS | test_computer_mode_start.sh | - |
| 1358 | PASS | go:pkg/webui, test_ui_mod.py, test_dvs_why.c, test_dvsd.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1359 | PASS | go:pkg/webui, test_beat_place.py | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1360 | PASS | go:pkg/prolink, go:pkg/webui, test_link_follow.py | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1361 | PASS | go:pkg/prolink, test_link_follow.py | - |
| 1362 | PASS | go:pkg/analyzer, go:pkg/webui, test_play_along.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1363 | PASS | test_play_along.c | - |
| 1364 | PASS | go:pkg/analyzer | - |
| 1365 | PASS | go:pkg/webui, test_play_along.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1366 | PASS | go:pkg/webui, test_play_along.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1367 | PASS | go:pkg/analyzer | - |
| 1368 | PASS | go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1369 | PASS | go:pkg/webui, test_remote_hint_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1370 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1371 | PASS | go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1372 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1373 | PASS | go:internal/soundfile, go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1374 | PASS | go:internal/cli, go:pkg/dbhealer | - |
| 1375 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1376 | PASS | test_auto_mix_ui.py | - |
| 1377 | PASS | test_ui_mod.py, test_stems_import_only.c | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release) |
| 1378 | PASS | go:pkg/mods, test_mods.py | - |
| 1379 | PASS | go:pkg/bridge, go:pkg/webui, test_ui_mod.py, test_edisksd_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1380 | PASS | go:pkg/bridge | - |
| 1381 | PASS | go:pkg/bridge | - |
| 1382 | PASS | go:pkg/bridge | - |
| 1383 | PASS | go:pkg/bridge | - |
| 1384 | CHECK | - | - |
| 1385 | CHECK | - | - |
| 1386 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 1387 | PASS | go:pkg/prolink, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1388 | PASS | go:pkg/bridge | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release) |
| 1389 | PASS | test_stem_fx_hook.c | - |
| 1390 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1391 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1392 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1393 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1394 | PASS | test_auto_mix_ui.py | - |
| 1395 | PASS | test_auto_mix_ui.py | - |
| 1396 | PASS | go:pkg/webui, test_auto_mix_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1397 | PASS | test_az04_hook.c, test_stems_feature.c | - |
| 1398 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1399 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1400 | PASS | test_field_guard.c | - |
| 1401 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1402 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1403 | PASS | go:pkg/mods, test_mods.py | - |
| 1404 | PASS | go:internal/soundfile | - |
| 1405 | PASS | test_dvs_route.c, test_dvs_run.c, test_dvs_slip.c, test_dvs_dust.c | - |
| 1406 | PASS | test_song_reader.c, test_mixer_inputs.c, test_dsp_smooth.c | - |
| 1407 | PASS | test_rt_callback.c, test_mixer_inputs.c | - |
| 1408 | PASS | go:pkg/webui, test_rest_hidden_waveforms.c, test_screen_gap.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1409 | PASS | test_ui_mod.py | - |
| 1410 | PASS | go:pkg/bridge, go:pkg/webui, test_rekordbox_list_link.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1411 | PASS | go:pkg/webui, test_rekordbox_list_link.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1412 | PASS | test_rekordbox_list_link.c | - |
| 1413 | CHECK | - | - |
| 1414 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1415 | PASS | test_show_linked_player.py | - |
| 1416 | PASS | test_rekordbox_browse.c | - |
| 1417 | PASS | test_announce_ready.c | - |
| 1418 | PASS | go:pkg/deemixclient, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1419 | PASS | go:pkg/webui, test_folder_stems.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1420 | PASS | test_keylock_curve.c, test_keylock_grid.c | - |
| 1421 | PASS | go:pkg/enginedb, go:pkg/offsetengine, go:pkg/serato, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1422 | PASS | go:pkg/webui, test_stems_manager_qml.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1423 | PASS | test_stems_manager_qml.py | - |
| 1424 | PASS | test_console_drive_menus.py | - |
| 1425 | PASS | go:pkg/webui, test_ui_mod.py, test_mic_fx_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1426 | PASS | test_mic_fx_hook.c | - |
| 1427 | PASS | go:pkg/webui, test_stems_manager_qml.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1428 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1429 | PASS\* | test_stem_fx.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1430 | PASS | test_ui_mod.py | - |
| 1431 | PASS | test_keylock_curve.c, test_rt_budget.c, test_rt_callback.c, test_keylock_grid.c | - |
| 1432 | PASS | go:pkg/bridge, go:pkg/rekordbox | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release) |
| 1433 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 1434 | PASS | go:pkg/bridge | - |
| 1435 | PASS | go:pkg/webui, test_console_drive_menus.py, test_console_folder_browse.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1436 | PASS | go:pkg/enginedb | - |
| 1437 | PASS | test_auto_mix_ui.py | - |
| 1438 | PASS | go:pkg/webui, test_ui_mod.py, test_auto_mix_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1439 | PASS | go:pkg/webui, test_auto_mix_ui.py, test_rt_budget.c, test_rt_callback.c, test_auto_mix.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1440 | PASS | test_auto_mix_ui.py | - |
| 1441 | PASS | test_ui_mod.py | - |
| 1442 | PASS | go:pkg/webui, tidal-stems-sandbox.sh, test_stems_carry.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1443 | PASS | go:pkg/webui, test_auto_mix_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1444 | PASS | go:pkg/webui, test_auto_mix.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1445 | PASS | go:pkg/webui, test_auto_mix_ui.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1446 | PASS | go:pkg/webui, test_stems_streamed_delete_qml.py, tidal-stems-sandbox.sh | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1447 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1448 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1449 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1450 | PASS | test_rt_budget.c, test_rt_callback.c, test_s13_audio_guards.c | - |
| 1451 | PASS | go:pkg/webui, test_rekordbox_stage.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1452 | PASS | tidal-stems-sandbox.sh, test_stems_carry_hook.c | - |
| 1453 | PASS | go:pkg/webui, tidal-stems-sandbox.sh, test_stems_carry.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1454 | PASS | go:pkg/enginedb, go:pkg/webui, test_az04_hook.c, test_stems_feature.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1455 | PASS | test_auto_mix_ui.py | - |
| 1456 | PASS | test_auto_mix_ui.py | - |
| 1457 | PASS | test_auto_mix_ui.py | - |
| 1458 | PASS | test_knob_back.py, test_ui_monkey.py | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release) |
| 1459 | PASS | test_keyboard_letters.py | - |
| 1460 | PASS\* | test_ui_mod.py, test_start_stems.py | start-stems.sh: not part of suites.py; not rerun on the final tree |
| 1461 | PASS | go:pkg/webui, test_stems_track_screen_qml.py | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1462 | PASS | test_dvs_change.c, test_dvs_decoder.c, test_dvs_motion.c, test_dvs_needle.c, test_dvs_rest.c, test_dvs_spin.c, test_dvs_tempo.c | - |
| 1463 | PASS | test_dvs_change.c, test_dvs_inputs.c, test_dvs_route.c, test_dvs_rt.c, test_dvsd.c | - |
| 1464 | PASS\* | test_cue_light.py, test_mixer_inputs.c, test_rt_callback.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1465 | PASS | go:pkg/webui, test_data_bundle.py, test_release_manifest.py, test_release_version_strings.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1466 | PASS | go:cmd/enginex-installer | - |
| 1467 | PASS | go:pkg/dbhealer | - |
| 1468 | PASS | go:pkg/dbhealer | - |
| 1469 | PASS | go:pkg/dbhealer | - |
| 1470 | PASS | go:pkg/webui, test_ui_mod.py, test_playlist_buttons.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1471 | PASS | test_playlist_buttons.py | - |
| 1472 | PASS | test_playlist_buttons.py | - |
| 1473 | PASS | test_ui_mod.py | - |
| 1474 | PASS | test_rootfs_overlay.sh | - |
| 1475 | PASS | go:internal/qmlpage | - |
| 1476 | PASS | test_restart_keys.py | - |
| 1477 | PASS | test_restart_keys.py | - |
| 1478 | PASS | test_auto_gain_headroom.c, test_mixer_inputs.c | - |
| 1479 | PASS | test_dsp_smooth.c | - |
| 1480 | PASS | test_auto_gain_headroom.c | - |
| 1481 | PASS | test_px_stock_controls.c | - |
| 1482 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1483 | PASS | test_song_numbers_qml.py | - |
| 1484 | PASS | test_song_numbers_qml.py | - |
| 1485 | PASS | go:pkg/mods, test_mods.py | - |
| 1486 | PASS | go:pkg/dbhealer | - |
| 1487 | PASS | go:pkg/dbhealer, test_edisksd_hook.c | - |
| 1488 | PASS | test_stems_home.c | - |
| 1489 | PASS | go:pkg/bridge, test_edisksd_hook.c | - |
| 1490 | PASS | go:pkg/bridge | - |
| 1491 | PASS | test_fx_ms.c, test_px_off_golden.c, test_cfx_first_repeat.c, test_color_fx_hook.c, test_color_fx_new.c | - |
| 1492 | PASS | test_auto_gain_headroom.c | - |
| 1493 | PASS | test_song_numbers_qml.py | - |
| 1494 | PASS | test_az04_hook.c, test_stems_feature.c | - |
| 1495 | PASS | go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1496 | PASS | go:pkg/mods, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1497 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1498 | PASS\* | test_ui_mod.py, test_az04_hook.c, test_sclive_aux.c, test_hook_features.c | sound-check.sh: not part of suites.py; not rerun on the final tree |
| 1499 | PASS | test_link_socket.c | - |
| 1500 | PASS | go:pkg/webui, test_ui_mod_issue314.py, test_edisksd_hook.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1501 | PASS | go:pkg/webui, test_ui_mod_issue314.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1502 | PASS | go:pkg/enginedb | - |
| 1503 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1504 | PASS | go:pkg/dbhealer | - |
| 1505 | PASS | test_auto_gain_headroom.c, test_mixer_inputs.c, test_trackgain.c | - |
| 1506 | PASS | test_live_stems.c | - |
| 1507 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1508 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1509 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1510 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1511 | PASS | go:pkg/providers | - |
| 1512 | PASS | test_auto_mix_ui.py | - |
| 1513 | PASS | test_auto_mix_ui.py | - |
| 1514 | PASS | test_auto_mix_ui.py | - |
| 1515 | PASS | test_auto_mix_ui.py | - |
| 1516 | PASS | test_auto_mix_ui.py | - |
| 1517 | PASS | test_live_stems.c | - |
| 1518 | PASS | go:pkg/bridge, go:pkg/webui, test_rekordbox_stage.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1519 | PASS | test_trackgain.c | - |
| 1520 | PASS | go:internal/lazyre | - |
| 1521 | PASS\* | test_data_bundle.py, test_rootfs_overlay.sh | gen2-start-sandbox.sh: not part of suites.py; not rerun on the final tree; test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 1522 | PASS | test_recording_result.py | - |
| 1523 | PASS | go:internal/stems | - |
| 1524 | PASS | test_hold_echo_off.c | - |
| 1525 | PASS | test_filter_endstop.c | - |
| 1526 | PASS | test_ui_mod.py | - |
| 1527 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1528 | PASS | go:internal/stems, go:pkg/webui, test_ui_mod.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1529 | PASS | test_ui_mod.py | - |
| 1530 | PASS | test_live_stems_hook.c | - |
| 1531 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1532 | PASS | go:pkg/webui, test_unicode_like.c | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1533 | PASS | test_boot_anim.py | - |
| 1534 | PASS | go:pkg/webui | real-deck step OWED (row new or changed in 5.4.0.6; no deck run in this release); TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1535 | PASS | test_keylock_grid.c | - |
| 1536 | PASS | go:pkg/bridge | - |
| 1537 | PASS | go:pkg/dbhealer | - |
| 1538 | PASS | go:pkg/bridge | - |
| 1539 | PASS | go:pkg/bridge | - |
| 1540 | PASS | go:pkg/bridge | - |
| 1541 | PASS | go:pkg/bridge | - |
| 1542 | PASS | go:pkg/bridge | - |
| 1543 | PASS | go:pkg/dbhealer | - |
| 1544 | PASS | go:pkg/analyzer | - |
| 1545 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1546 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1547 | PASS | go:pkg/bridge, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1548 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1549 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1550 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1551 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1552 | PASS | test_dvs_decoder.c | - |
| 1553 | PASS | test_dvs_why.c | - |
| 1554 | PASS | test_screen_gap.c | - |
| 1555 | PASS | go:pkg/dbhealer | - |
| 1556 | PASS | go:pkg/dbhealer | - |
| 1557 | PASS | go:pkg/bridge | - |
| 1558 | PASS | go:pkg/bridge | - |
| 1559 | PASS | go:pkg/bridge | - |
| 1560 | PASS | go:pkg/bridge | - |
| 1561 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1562 | PASS | go:pkg/bridge | - |
| 1563 | PASS | go:pkg/analyzer, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1564 | PASS | test_mixer_inputs.c | - |
| 1565 | PASS | go:internal/cli, go:pkg/enginedb | - |
| 1566 | PASS | go:pkg/dbhealer | - |
| 1567 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1568 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1569 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1570 | PASS | go:pkg/bridge | - |
| 1571 | PASS | test_rekordbox_list_link.c | - |
| 1572 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1573 | PASS | go:pkg/dbhealer | - |
| 1574 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1575 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1576 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1577 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1578 | PASS | go:pkg/analyzer | - |
| 1579 | PASS | go:pkg/deemixclient, go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1580 | PASS | go:pkg/providers, go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1581 | PASS | go:internal/soundfile | - |
| 1582 | PASS | go:internal/soundfile | - |
| 1583 | PASS | go:pkg/providers | - |
| 1584 | PASS | go:pkg/providers | - |
| 1585 | PASS | go:pkg/dbhealer | - |
| 1586 | PASS | go:pkg/bridge | - |
| 1587 | PASS | go:pkg/enginedb | - |
| 1588 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1589 | PASS | go:pkg/prolink | - |
| 1590 | PASS | test_ui_mod.py | - |
| 1591 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1592 | PASS | go:pkg/webui, test_console_folder_browse.py | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1593 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1594 | PASS | test_cache_budget.c | - |
| 1595 | PASS | test_stem_fx_hook.c | - |
| 1596 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1597 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1598 | PASS | go:internal/stems | - |
| 1599 | PASS | test_song_numbers_qml.py | - |
| 1600 | PASS | test_song_numbers_qml.py | - |
| 1601 | PASS | test_stems_streamed_delete_qml.py | - |
| 1602 | PASS | test_edisksd_hook.c | - |
| 1603 | PASS | test_az04_hook.c, test_stems_carry_hook.c, test_stems_feature.c | - |
| 1604 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1605 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1606 | PASS | test_rekordbox_list_link.c | - |
| 1607 | PASS | test_rekordbox_list_link.c | - |
| 1608 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1609 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1610 | PASS | go:internal/cli | - |
| 1611 | PASS | go:internal/qmlpage | - |
| 1612 | PASS | test_auto_mix_ui.py | - |
| 1613 | PASS | test_auto_mix.c | - |
| 1614 | PASS | test_drive_stems.py, test_launcher_drive.py, test_launcher_mac.py | - |
| 1615 | PASS | test_launcher_mac.py | - |
| 1616 | PASS | test_release_version_strings.py | - |
| 1617 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1618 | PASS | test_start_stems.py | - |
| 1619 | PASS | test_show_linked_player.py | - |
| 1620 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1621 | PASS | test_battery_power_opt.sh | - |
| 1622 | PASS | test_computer_mode_start.sh | - |
| 1623 | PASS | test_az04_hook.c | - |
| 1624 | PASS | test_auto_mix_ui.py | - |
| 1625 | PASS | test_auto_mix_ui.py | - |
| 1626 | PASS | test_ui_mod_issue314.py | - |
| 1627 | PASS | test_ui_mod.py, test_link_follow.py | - |
| 1628 | PASS | test_ui_mod_issue314.py | - |
| 1629 | PASS | test_beat_place.py | - |
| 1630 | PASS | test_ui_mod.py, test_battery_power_opt.sh | - |
| 1631 | PASS | test_stems_manager_qml.py | - |
| 1632 | PASS | go:internal/stems | - |
| 1633 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1634 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1635 | PASS | test_stems_track_screen_qml.py | - |
| 1636 | PASS | test_ui_mod.py | - |
| 1637 | PASS | go:pkg/analyzer | - |
| 1638 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1639 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1640 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1641 | PASS | go:cmd/enginex-installer | - |
| 1642 | PASS | test_start_stems.py | - |
| 1643 | PASS | test_launcher_python.py, test_start_stems.py | - |
| 1644 | PASS | go:pkg/prolink | - |
| 1645 | PASS | go:pkg/dbhealer | - |
| 1646 | PASS | test_auto_mix_ui.py | - |
| 1647 | PASS | test_auto_mix_ui.py | - |
| 1648 | PASS | go:internal/audioheader | - |
| 1649 | PASS | go:pkg/id3tag, go:pkg/serato, go:pkg/traktor | - |
| 1650 | PASS | test_backend.sh | - |
| 1651 | PASS | go:internal/stems | - |
| 1652 | PASS | test_official_backend.py | - |
| 1653 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1654 | PASS | go:pkg/enginedb | - |
| 1655 | PASS | go:cmd/enginex-relay | - |
| 1656 | PASS | go:cmd/enginex-relay | - |
| 1657 | PASS | test_avdec_mixed.py | - |
| 1658 | PASS | go:pkg/rekordbox | - |
| 1659 | PASS | go:internal/apfsro | - |
| 1660 | PASS | go:pkg/id3tag, go:pkg/serato, go:pkg/traktor | - |
| 1661 | PASS | go:pkg/djay | - |
| 1662 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1663 | PASS | go:pkg/enginedb | - |
| 1664 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1665 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1666 | PASS | test_auto_mix_ui.py | - |
| 1667 | PASS | test_mixer_inputs.c | - |
| 1668 | PASS | test_mixer_inputs.c | - |
| 1669 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1670 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1671 | PASS | go:pkg/bridge | - |
| 1672 | PASS | test_dvs_start.c | - |
| 1673 | PASS | test_link_follow.py | - |
| 1674 | PASS | go:pkg/webui | TestShadowFetchPerfTimesOut failed once next to other tests and passed by itself |
| 1675 | PASS | go:cmd/enginex-installer | - |
| 1676 | PASS | go:internal/stemsd | - |
