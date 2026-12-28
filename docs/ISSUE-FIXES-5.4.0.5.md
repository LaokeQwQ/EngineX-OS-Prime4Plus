# EngineX OS 5.4.0.5 Release and Issue Fix Record

- **Published**: 2026-12-23 14:03:03 UTC on the maintainer's word ("before 10 p.m."), <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5>, titled "EngineX OS 5.4.0.5", Latest; tag `v5.4.0.5` = commit `06df8d741f4dfc5eb7c77a4b47d5a14db2689c4f`. Checked after the upload: 23 assets, every asset digest equal to `SHA256SUMS.txt` (and to the two signature files' own SHA-256); the downloaded `SHA256SUMS.txt`, `SHA256SUMS.txt.sig` and `RELEASE-TAG.txt` byte-identical to the build; `enginex-sign --verify --tag v5.4.0.5` exit 0, and the same list under the tag `v5.4.0.6` refused (exit 1).
- **Release tag in the manifest**: `v5.4.0.5` (new version; `newerVersion` sees `5.4.0.5` as newer than `5.4.0.4` and every `v5.4.0.4-rN`).
- **Scope**: `v5.4.0.4-r5` → `v5.4.0.5`. For decks on an earlier 5.4.0.4 build it also carries every r2 to r5 change (see `docs/ISSUE-FIXES-5.4.0.4.md`).
- **Build commit**: `06df8d741f4dfc5eb7c77a4b47d5a14db2689c4f`, a fresh worktree of the pushed branch `release/5405`, `RELEASE_TAG=v5.4.0.5` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`. Images, installers and tag are the same commit. It is the third build: the first (`b9a580ca3`, before the bug hunt) and the second (`f31c7fbac`, stopped for `#536` after two green gates) were never published. Between the tag and `main` lie only texts, films, test tools and tests.
- **Rollback point**: tag `v5.4.0.4-r5` (`955aa9e09a8ce10644e9eb13054474c4fa839416`).
- **Artifacts**: 20 release artifacts (`16 *-Update.img` [8 Gen-1 + 8 Gen-2] + `4 EngineX-Installer-5.4.0.5-*`), plus `RELEASE-TAG.txt`, `SHA256SUMS.txt` and `SHA256SUMS.txt.sig` (23 files).
- **Signature**: `SHA256SUMS.txt.sig` (Ed25519), made with the release key on the build host; verifies with the built-in key and under this tag only.

---

## 1. Change & Issue Fix Summary (`v5.4.0.4-r5` → `v5.4.0.5`)

The user-visible text is in the GitHub Release notes for `v5.4.0.5`. Row numbers refer to the integrated regression checklist.

| Topic / Issue | Scope | Regression row | Commit | Real-deck status |
| --- | --- | --- | --- | --- |
| **#333, #506 PRIME 4 / PRIME 4+ CH3: the raised level only while the mixer hardware is known to need it** | `mixer_inputs.h`, `engine_ui_hook.c` | 1019 | `977cb4bc5`, `1fa5e0752`, `8eb7d0f40`, `9b6da5d7d` | levels while CH3 comes and goes on a unit |
| **#333, #506 Zone on: Deck 4 stays on the Zone output, CH3 waits** | `mixer_inputs.h`, DVS status (`pkg/webui`, `tools/dvs`) | 1020 | `665b1a9e0` (real-Engine case `61546b28d`) | Zone and master sockets of a PRIME 4 / PRIME 4+ |
| **#333, #64 Auto-Gain rests while DVS uses CH3** | `mixer_inputs.h`, `engine_ui_hook.c` | 1021 | `2430eb54c` | the sound with Auto-Gain on |
| **#333, #506 A deck playing from its record goes on when DVS is switched for another deck** | `mixer_inputs.h`, `engine_ui_hook.c` | 1022 | `724ec0ebf` (real-Engine case `02fae62c2`) | two turntables: Deck 4 keeps its place |
| **#333 The light of the chosen effect survives DVS going off** | `engine_ui_hook.c` | 1023 | `b7182028b` | the button light on the unit |
| **#333, #506 The Web Console and the journal say why CH3 is not used** | `engine_ui_hook.c`, `pkg/webui`, `tools/dvs` | 1024 | `17816d219`, `b332436d0` | nothing beyond the text on a unit |
| **#513, #511 An EQ knob on Stems leaves the pad's echo** | `engine_ui_hook.c` (32-bit mixers) | 1025 | `f6f99b665`; at a load `616114591`; counted in what was heard `0dd84b503`; a slow turn stays a fade `5e8b4b91f` | the echo by ear with real knobs |
| **#513 An EQ knob takes its part out in time on slow storage too** | `engine_ui_hook.c` (32-bit mixers) | 1039 | `5e8b4b91f`, `20e9e2834` | slow real storage |
| **#513 No deck is used while Engine quits** (never seen on a deck) | `engine_ui_hook.c` | 1040 | `5e8b4b91f` | none (cannot be provoked) |
| **#513 A Stems pad takes its part out in time on PRIME 4 G2 and SYSTEM ONE** | `engine_ui_hook.c` (64-bit) | 1026 | `a70d15292` | slow real storage; SYSTEM ONE not run |
| **#466 A Mac (APFS) rekordbox drive has its tracks with Always read-only** | `edisksd_hook.c` | 1027 | `99768ab33` | a real Mac drive on a deck |
| **#485 Hot Cue comments are saved on a write-protected rekordbox drive** | `pkg/webui/hotcues.go`, `build_packs.py` | 1028 | `11e50c653` | editing in Track Info on a deck |
| **#475 The start-up film can be switched off** | `pkg/webui`, `bootvid_hook.h`, `splash_anim.py`, `enginex-bootvid.service` | 1029 | `eec73ea24`, `bba793c1c`, `0227ac355`, `1105b761c` | time saved and the still picture on real panels |
| **Tests: Pro DJ Link and DBServer port tests use loopback addresses of their own** | `pkg/webui` tests only | 1030 | `37076db99` | none (tests only) |
| **Tests: the server-close test counts only its own server's goroutines** | `pkg/webui` tests only | 1031 | `37076db99` | none (tests only) |
| **Tests: the SMB copy test waits for the copy instead of a fixed 10 s** | `pkg/webui` tests only | 1032 | `c29a92238` | none (tests only) |
| **Stock fault: a Playlist Bank button with a drive on it leaves the Prepare list** (Engine forum 72007) | `build_packs.py` | 1033 | `404397a7c` | the bank buttons on a deck |
| **Stock fault: a list sorted by Comment shows the comment** (Engine forum 72065) | `build_packs.py` | 1034 | `eb1aa8db2`; first line only `d05f0441e` | readability on a deck screen |
| **#508 Switching off during a Wi-Fi Music Drop upload leaves no half file** | `pkg/webui/drop.go` | 1041 | `ed04f97dd` | none beyond the row's own step |
| **#464 48 kHz straight out on SC5000, SC5000M, SC6000 and SC6000M** (`Output Resampler` → `48 kHz Direct`, off by default) | `src_mode.h`, `engine_ui_hook.c`, `master_limiter.h`, `pkg/webui`, `build_packs.py` | 1035 | `c59b27438`; not copied to other players `349810e0a` | S/PDIF, converters and Computer Mode at 48 kHz |
| **#333, #506 DVS model by model: two turntables on PRIME 4 G2, AUX on SYSTEM ONE, no setting where no turntable is heard** | `dvs_rt.h`, `engine_ui_hook.c`, `pkg/webui`, `build_packs.py` | 1036 | `9513f4ccc`; hint `ed5792461` | turntables on a real PRIME 4 G2 and SYSTEM ONE, and SYSTEM ONE's motor platters meanwhile |
| **#390 Live stream on SC LIVE 2 and the Mixstreams keeps the music while somebody speaks** | `engine_ui_hook.c` | 1037 | `64ded1506` | the stream of a real unit |
| **#530 Release check: a Mod of the registry never hides a line of ours unnoticed** | `test_mods_hide_screens.py` only | 1038 | `bd7b0ebba` | none (tests only) |
| **#499 A whole evening of browsing and loading as a test, and what grows in it** | sandbox tools only (`soak-evening.sh`, `browse_soak.py`, `soak_compare.py`) | none | `ee54b8108` to `99114e98b` | none (tests only) |
| **#381 Hot cue changes are written back also on tracks with a loop or cue past their end** | `pkg/enginedb/display.go` | 1042 | `2bac040d2` | the change seen in rekordbox |
| **#333 DVS rows only for decks with a turntable input (SC LIVE 4, SYSTEM ONE: Deck 1)** | `pkg/webui`, `build_packs.py` | 1043 | `87773fd1a` | the rows on the units |
| **#49 A hot cue on a streamed track no longer reloads it on the linked player** | `pkg/webui/shadow_analysis.go` | 1044 | `3d163b2fb` | two linked players with streaming |
| **SoundCloud, Beatport and Spotify logins survive a cancelled renewal** | `pkg/providers` | 1045 | `189674f9f` | an evening on a slow line |
| **#413 Second mode of a pad mode button on PRIME 4 G2 and SYSTEM ONE beside a reassigned one** | `build_packs.py` | 1046 | `442500d3c` | the buttons on the units |
| **A load goes on after a short loss of the network or a busy server** | `pkg/deemixclient`, `pkg/providers`, `pkg/webui/jobs.go` | 1047 | `31b350f41`; after a second reading `6dee7ac17` | a real access point change |
| **The Web Console is silent while hidden** | `pkg/webui/index.html` | 1048 | `b7f5563b9` | none |
| **#413 SYSTEM ONE pad displays in Beat Jump mode** | `build_packs.py` | 1049 | `38d017296` | the pad displays |
| **#52 Fader FX starts off on PRIME 4 G2 and SYSTEM ONE** | `build_packs.py`, `pkg/webui` | 1050 | `d747c9d3c` | the button lights |
| **The lit pad mode button leaves the Beat Jump bank to its own mode** | `build_packs.py` | 1051 | `cd692f22f` | the pad mode buttons |
| **A streaming search that got no answer says so** | `pkg/webui/tidal_gateway.go` | 1052 | `2de8d2520` | a search on a slow line |
| **#508 A finger on the track list is browsing too** | `build_packs.py` | 1053 | `e815287f9` | flinging a long list during a loudness run |
| **ALAC tracks on rekordbox sticks use rekordbox's own large waveform, not calculated again at each load** | `pkg/compat` | 1054 | `786c5b325` | an ALAC track on a unit |
| **A song analysed again draws its small waveform once, not a thousand times** | `engine_ui_hook.c` | 1055 | `fb3ba2967` | loading songs with an older analysis |
| **A track of the DJ's own TIDAL account shows on the linked player** | `pkg/webui/shadow.go`, `shadow_display.go` | 1056 | `da889d7f3`, `8213db7e7`, `29edb36c6` | two linked players with a real TIDAL account |
| **The names of our own streaming lists follow the language** | `pkg/webui/list_names.go`, `pkg/providers` | 1057 | `e1e462051`, `513ec6a92` | the names on the units |
| **#55 The song a deck waits for is analysed as fast as on the official software** | `engine_ui_hook.c` | 1058 | `e37714d9a`; one watch with the small stack `6b3abd579` | the time of an analysis on a unit under load |
| **#533 The screen shows what the pads do in Beat Jump** | `build_packs.py` | 1059 | `8decd7d54` | the pads and the screen of a Mixstream Pro Go |
| **Swap Loop / Beat Jump and Pitch Bend → Beat Jump work at once** | `build_packs.py` | 1060 | `b05df0a0e` | the knob right after the switch |
| **#305, #438 A streamed row shows its own service, tempo and key on Engine 5.4.0** | `build_packs.py` | 1061 | `6ccb3a31a`, `3567b27e9` | lists with real accounts |
| **A playing deck and the pitch fader cost no more than what is seen** | `build_packs.py` | 1062 | `2f1b72062`, `b6ceab373`, `111777d30` | the feel on a busy unit |
| **#381 A long cue comment stays whole in rekordbox** | `pkg/bridge/writeback.go` | 1063 | `87cbdf6a7` | the comment seen in rekordbox |
| **#336 One busy answer of TIDAL's login server does not end the login** | `pkg/webui/tidal_auth.go` | 1064 | `0215fc1d8`; after a second reading `1ca558780` | an evening on a poor line |
| **The Beat Jump bank's note names SYSTEM ONE's own button** | `build_packs.py`, `i18n.tsv` | 1065 | `f52734364` | the note and the button on a SYSTEM ONE |
| **#321 A write-back that cannot be finished leaves no hidden copies on the stick** | `pkg/bridge/writeback_files.go` | 1066 | `d20da0449` | a full stick on a unit |
| **Invisible files and a server's own folders are not songs and playlists over WebDAV** | `pkg/providers/selfhosted.go` | 1067 | `6f0ffb61a` | a NAS that a Mac has copied songs to |
| **The Stems EQ knobs work after every load** | `build_packs.py` | 1068 | `5e358441c`, `56e3fa17d` | sixteen loads in a row with Stems EQ Mode on |
| **#468 FX Off on Track Load is offered only where a channel has its own effect** | `pkg/webui`, `build_packs.py` | 1069 | `b5e72ee5e` | the row on SYSTEM ONE, none on a PRIME 4 |
| **A load with Track Gain on does not read through the whole library** | `pkg/webui/track_gain.go` | 1070 | `a15746806` | loads from a stick with some ten thousand songs |
| **#536 A tap in the streaming downloads never takes the playing song off a deck** | `build_packs.py` | 1071 | `1c8245978` | a playing deck with Lock Playing Deck on, D1 in the Offline Library |
| **After the release: #457 theme 3.1.3 in the Mod Hub of the website, and the file that published units fetch stays there** | `docs/mods/registry.json`, `docs/mods/packages/`, `docs/mods/test_mods.py` | 1072 | `ff294a353` | Install in the Mod Hub on a unit with 5.4.0.4 or 5.4.0.5 |
| **r2: The streaming lists saved on the deck are found again after a restart, and belong to one login** | `pkg/webui/browse_cache.go`, account names | 1073 | `460dcb69a`, `9f670dcb5` | lists after a start without a network |
| **r2: WebDAV: folders inside folders are lists, and a search knows every song** | `pkg/providers/webdav_walk.go`, `pkg/webui` | 1074 | `1e433488b`, `765868b21` | a real server with many folders on a slow line |
| **r2: #534 A Mod adds its own tiles to the Control Center** | `pkg/mods`, `build_packs.py`, `docs/site/mods.js`, guide for Mod authors | 1075 | `074a7114a`, `9cf16f3cb`, `77a01eb64`, `31a7e99ec`, `170e1fe96`, `ac719306b` | eight tiles on a slow unit, the first opening after a start |
| **r2: #534 A Mod on a stick cannot hold up the list of Mods** | `pkg/mods` | 1076 | `156bd581c`, `c65c47db7`, `363998f6a` | nothing beyond the list on a unit |
| **r2: #538 The Stems Manager reaches every drive in the unit** | `build_packs.py` | 1077 | `d84396522` | two sticks that were never opened on the unit |
| **r2: #538 Stems files without a song can be deleted** | `internal/stems/claims.go`, `pkg/webui/stems_manager*.go`, Web Console | 1078 | `30e05188a`, `55d7b1d7e`, `b63bfa0f3` | one left-over file on a real stick |
| **r2: The row of a source that failed and Beatport's notices speak the deck's language** | `pkg/webui/tidal_gateway.go` | 1079 | `004d08b66` | a deck in Spanish with a service that is signed out |
| **r2: Settings Copy sends only what the source model uses** | `pkg/webui/settings_copy.go` | 1080 | `0e4a56cc4` | from a PRIME 4 G2 to a PRIME 4 |
| **r2: Linked players do less for each other's screens** | `build_packs.py` | 1081 | `c9ca02dc4` | two linked players, an hour, the interface stays quick |
| **r2: The lane of a new track no longer stays empty** | `pkg/webui/shadow.go` | 1082 | `740540e6c` | two linked players, twenty tracks never analysed |
| **r2: TIDAL stays signed in when TIDAL is busy at the moment the unit takes over Engine's sign-in** | `pkg/webui/tidal_engine_login.go`, `tidal_auth.go` | 1083 | `68ad61cf3` | a second-generation unit on a bad line |
| **r2: A new Web Console in the look of the logo** | `pkg/webui/index.html`, `server.go`, `icons.go` | 1084, 1085, 1086, 1087, 1088, 1089, 1090, 1091, 1092, 1093, 1094, 1095, 1096, 1097 | `eb5e7f638`, `2fc022b1b`, `43e9c5e15` | a real iPhone and Android phone, a stream on air, real accounts |
| **r2: The console asks before a stream is stopped, and is sent packed; broken uploads leave nothing** | `pkg/webui/index.html`, `drop.go`, `server.go` | 1098, 1099, 1100 | `da34f0bcb`, `0bc8986af` | a stream on air |
| **r2: #470 Track Gain on Load works for streamed tracks, and for TIDAL's own** | `pkg/webui/track_gain_stream.go`, `stream_overview.go`, `tidal_gateway.go` | 1101 | `a8593b758`, `de65a0b04`, `e581c72c6` | the first and the second load of a Deezer and of a TIDAL track |
| **r2: A steady track of an older rekordbox stick loads with one tempo** | `pkg/enginedb/performance.go`, `pkg/bridge/rules_reset.go` | 1102 | `d94935668`, `9082ff7fb`, `8a12c7f94` | an older export on a real stick |
| **r2: A song that was just analysed stays analysed** | `track_turns.h`, `engine_ui_hook.c` (`sqlite-tuning`) | 1103 | `9ff8204f0`, `32ca1a301`, `9483936a3` | twenty new songs, then each once more |
| **r2: #537 BPM and % of a deck that follows a control record are the record's** | `tools/dvs/dvs_tempo.h`, `dvs_decoder.c`, `dvsd.c`, `build_packs.py` (BpmInfo, Bpm, SpeedInfo) | 1104 | `b1726d4b8`, `8973ec998`, `b8edba8b0`, `433c840c7` | the pitch slider of a turntable to +4 % |
| **r2: #506, #333 "Track start": the first seconds of a control vinyl are the start of the track, 0 to 30 for each deck** | `build_packs.py` (`scDvsDriveDeck`, the rows under DVS), `pkg/webui/ui_settings.go`, `index.html` | 1105, 1107, 1108, 1118 | `b1726d4b8`, `f70729a83`, `ba32eb244`, `882cf9433` | the needle in the outermost millimetre; 0, 10 and 30 seconds |
| **r2: #506 a hand, a skipped groove, hum or a slow rock is no needle drop** | `tools/dvs/dvs_decoder.c`, `dvs_tempo.h` | 1106, 1109, 1110, 1111, 1114, 1117 | `99ed7600d`, `db462dbf3`, `a450ce2a7`, `20118ee7b` | start in the lead-in, scratch, knock the needle over a groove |
| **r2: #333, #506 the waveforms no longer stop every few seconds while DVS is on** | `pkg/webui/ui_settings.go` (`dvsStatusGet`), `build_packs.py` (`scDvsPollStatus`) | 1115 | `99e7c10f5`, `01439ee26` | one record plays for two minutes, then two |
| **r2: #506 DVS on PRIME 4 / PRIME 4+ goes off without a step of 6 dB** | `mixer_inputs.h`, `engine_ui_hook.c` | 1112 | `73f85250f` | MASTER up by 6 dB, then DVS off |
| **r2: #506 the unit's own platter leaves a deck alone that a record drives, and its waveform is as wide as the record is fast** | `build_packs.py` (JogWheel, the waveform's `zoom`) | 1113, 1116 | `03e00ad70`, `d35d33243`, `bc9b14ac5` | brush the platter while the record plays; fader at +6 % |
| **r2: #466 The read-only question is seen, asked only when chosen, and its answer kept** | `build_packs.py` (`USB_PREPARING_BANNER`, `scReadOnlyLook`), `pkg/webui/media_prompt.go`, `ui_settings.go`, `edisksd_hook.c` | 1119, 1120, 1121 | `a0ac5b1a4`, second reader `abc582108`, `b8afdb433`, `ea5244240` | a stick at once by default; with `Ask when inserted` the question, the answer after power-on, the label |
| **r2: #475 The start: our picture and film from our first moment of control, the official Engine makes room at once, the first tap works** | `engine_ui_hook.c` (`start_wait`), `bootvid_hook.h`, `tools/bootvid/start_film.h`, `splash_anim.py`, `build_packs.py` (`SPLASH_GOES`), `build-data-bundle.py` | 1122, 1123, 1124, 1125, 1126, 1127, 1128, 1129 | `bc24f4b2a`, `82ba08e4f`, `eef6552f3`, `7ad1983ce`, `e1db11b95`, `0b30e6f72`, `f0de38515`, `607f87826`, `46116d586`, `2a899f69a`, `549f079ad`, `5ca502eef`, `8174e4bda` | film and still picture seen on a real SC LIVE 4; still owed: PRIME 4 G2, SYSTEM ONE, a first-generation unit |
| **r2: The Web Console's search on the first screen** | `pkg/webui/index.html` | 1130 | `3136f907b` | an iPhone: the keyboard opens with the tap |
| **r2: #493 Mic 2 has a Mic FX setting of its own (SC LIVE 4)** | `tools/ui-mod/engine_ui_hook.c`, `build_packs.py`, `i18n.tsv`, `pkg/webui/{sound_settings,ui_settings,settings_copy}.go`, `index.html` | 1131 | `0bb287810`, `23655f5eb`, `3c111d9df`, `eed745bbd`, `47596cea1`, `39c7c7389` | two real microphones on an SC LIVE 4: one with reverb, one dry |
| **r2: The decks are ready sooner: no standing still for the sound input, every waveform built once, what nobody sees yet comes after the start** | `engine_ui_hook.c` (`input-wait`), `build_packs.py` (`START_LATER`, `later_loader`) | 1132, 1133, 1134, 1135 | `459c78e97`, `41d89036e`, `7a1beef3b`, `8f39230a1`, `d93a34778`, `467e7d925` | PRIME 4: power-on to the first touch, Record pressed at once, a turntable with DVS |
| **r2: #542 The track name has the whole line while a deck plays, and the previous / next arrows can be switched off** | `build_packs.py` (`skip_keys_rest`), `pkg/webui` | 1136 | `1a2fb897c` | PRIME GO, a Mixstream | |
| **r2: #540 Headphone Gain on every unit whose headphones Engine mixes itself** | `engine_ui_hook.c` (`headphone_pair_of`, `hp_gain_block`), `build_packs.py`, `pkg/webui` | 1137 | `b77b82255`, `d6cbf8912`, `74f3e49b2`, `26cc3939f`, `2231fee68`, `bc0363a6e` | SC LIVE 4, PRIME GO, a Mixstream, PRIME 4 G2 | |
| **r2: a slider of the Web Console kept its old place when the unit changed the value (found by the second reading of #540)** | `pkg/webui/index.html` | 1138 | `bc0363a6e` | none | |
| **r2: #541 Stems on the EQ knobs: past 12 o'clock only this part, if you choose it** | `stem_solo.h`, `engine_ui_hook.c` (`stem_solo_settings`, `solo_amounts`, `solo_see_to`), `pkg/webui` (`stemsEqPast`) | 1139, 1140, 1141, 1142 | `fba39e514`, `a6088426d`, `36f72d19e`, `883d3000b` | a mixer with Stems EQ Mode on | |
| **r2: two synced decks a few milliseconds apart after a jump of the leading deck, or after SYNC** | `engine_ui_hook.c` (`install_sync_phase`), `sync_phase.h` | 1143 | `e45acd8bf`, `1e98f20c2`, `5e42683cf`, `b1cc829d3`, `6e1327a6a` | five models in the sound; a real unit still to hear | |
| **r2: one song, two different large waveforms: the loudest hits were missing from the second load on** | `engine_ui_hook.c` (`wf_keep_loudest`) | 1144 | `1f8930734`, `ddf5b47dd` | two linked SC5000 in the sandbox | |
| **r3: #544 Songs stay clean when their tempo is changed, with Key Lock on and off (Track Sound)** | `song_reader.h`, `song_guard.h`, `keylock_curve.h`, `engine_ui_hook.c`, `live_stems.h`, `pkg/webui`, Profile → Playback | 1145, 1146, 1147, 1148, 1149 | `19b6149ac`, `afafcb681` | every model: nobody has heard it on a unit yet | |
| **r3: #545 Stems made on the deck can survive Engine DJ's "Export Stems"** | `stems_home.h`, `engine_ui_hook.c`, `internal/stems`, `pkg/webui` | 1150 | `9829dc4a3` | a sync by the real Engine DJ Desktop with Export Stems on | |
| **r3: #546 The Stems Manager finds the tracks whose Stems can get better, and checks all of them at once** | `pkg/webui/index.html` | 1151 | `c508815dd` | - | |
| **r3: The shadow of a new song shows the source's own waveform within seconds** | `wave_share.h`, `engine_ui_hook.c`, `pkg/webui` (`shadow_engine_wave.go`, `shadow_engine_wave_draw.go`), `build_packs.py` | 1152, 1153, 1154 | `7f0661034`, `c591fb2b5` | two real linked players, a song in no library | |
| **r3: #549 Recalculating many songs no longer costs the old Stems** | `stems_old.go`, `stems_manager.go`, `stems_home.h`, `engine_ui_hook.c`, `build_packs.py` (`scMgrPoll`) | 1155 | `5981fc86b` | a big recalculation with a restart in the middle | |
| **r3: About and the Web Console show which re-release is installed** | `pkg/webui/update.go` (`installedReRelease`), `build_packs.py`, `index.html` | 1156 | `409f32fd3` | About / Update on a deck | |
| **r3: #543/#544 The same song on two synced decks no longer sounds like a flanger** | `keylock_grid.h`, `keylock_curve.h`, `engine_ui_hook.c` (`hook_keylock_begin`, `install_sync_near`) | 1157, 1158 | `b7ffbb72f` | the same song on two decks, with and without Key Lock | |
| **r3: #545/#549 What the second reading of both Stems changes found** | `engine_ui_hook.c`, `stems_old.go`, `internal/stems/catalog.go` | 1159, 1160 | `f472abe18`, `01834ec5a`, `7a9803071` | a power cut while a song is finished | |
| **r3: #549 Songs without Stems are listed, and the deck makes them** | `internal/stems/missing.go`, `pkg/webui/stems_missing.go`, `stems_old.go` (`endFirst`), `build_packs.py` (`scMgrStart`) | 1161 | `58090fbc9`, `119c4f908`, `8a222efb3` | songs without Stems, one of them mono | |
| **r3: #544 The same song on two decks: the players' resampler, and the leader's tempo moved by hand** | `engine_ui_hook.c` (`hook_keylock_anew`), `sync_phase.h` (`sp_lay`) | 1162, 1163 | `2f3a9dbcd`, `66fd2715a`, `eb13212ed` | an SC5000 with a 44.1 kHz song, Instant Double | |
| **r3: #544 A deck with Key Lock does not skip a sample every few seconds after a small last step of its tempo** | `engine_ui_hook.c` (`hook_keylock_tempo`) | 1164 | `0b9ef35ce` | Instant Double at +1.5 % on an SC5000 | |
| **r4: #551 Stems on the EQ knobs, "Only this part": a second part comes back by how far its knob is turned** | `stem_solo.h`, `pkg/webui/index.html` | 1165 | `e561143fa` | a mixer with Stems EQ Mode on, two knobs past 12 | |
| **r4: #550 A song with Stems does not keep the EQ of the one before it in Stems EQ Mode** | `build_packs.py` (`scStemsEqNew`) | 1166 | `f631106ff`, `1cd742d6c` | a song without Stems with its treble cut, then one with Stems | |
| **r4: #544 An Instant Double lands on the very sample without SYNC, too** | `sync_phase.h` (`sp_double`), `engine_ui_hook.c` (`install_double`) | 1167 | `9d6d5d1a5` | LOAD pressed twice with SYNC off | |
| **r4: #544 A song played from its very first sample with Key Lock does not tick** | `engine_ui_hook.c` (`hook_keylock_begin`) | 1168 | `804f43840`, `18ea685b6` | a quiet long note at the start of a song, +2 % | |
| **r4: With Stems List off our Stems row at the top of the rekordbox folders goes, too** | `build_packs.py` (`BreadcrumbStackView.qml`) | 1169 | `e1d9d7f95`, `7a58bcac0`, `db233bc5d`, `11280e52e` | a rekordbox drive with Three Folders | |
| **r4: #544 A tempo that goes to and fro is not taken for one that stands (found by the second reading of row 1164)** | `engine_ui_hook.c` (`hook_keylock_tempo`), `keylock_curve.h` | 1164 | `a27891113` | none | |
| **r4: #517 Automix DJ 3.0.2 for the PRIME GO in the Mod Hub, a community Mod by Loris Linic** | `docs/mods/registry.json`, `docs/mods/packages`, `docs/mods/src/automix-go`, `tools/mods/build_official_mods.py` | 1170 | `d1bc51d8f` | a PRIME GO, MIX NOW | |
| **r5: #553 SHIFT + tap on the small waveform moves a playing deck, too** | `build_packs.py` (Needle Lock's guard) | 1171 | `a7b7980d9`, `612285c26` | Needle Lock on, a deck playing: hold SHIFT and tap |
| **r5: #505 Edits the DJ asked for are written at the first insertion, before the drive's upkeep** | `internal/cli/guardian_edits.go`, `pkg/enginedb/pending.go`, `pkg/dbhealer/db.go` | 1172 | `cf7ea3a97` | a Traktor import of a large card, eject, insert |
| **r5: #505 Edits queued for the internal library are written at Engine's start** | `internal/cli/guardian.go` | 1173 | `cf7ea3a97` | a comment changed in the Web Console, restart |
| **r5: #505 Queued edits of a stick with a rekordbox library have the insertion's time** | `pkg/bridge/mount.go` | 1174 | `cf7ea3a97` | a new export and a hot cue from the Web Console |
| **r5: #505 The rest of a drive's upkeep does not wait for the check of the songs' places** | `pkg/dbhealer/db.go`, `pkg/rbstate/readahead.go` | 1175 | `cf7ea3a97` | a card with 1,000 songs |
| **r5: #505 The Web Console shows waiting edits and why they wait; the Traktor import names what it leaves out** | `pkg/webui/queued_edits.go`, `pkg/webui/index.html` | 1176 | `5398dd605` | edit a song of a drive in use |
| **r5: #549 The Stems Manager says that it is still looking, and looks faster** | `pkg/webui/stems_look.go`, `internal/stems/folder.go` | 1177 | `a5f392032` | a drive with thousands of songs in one folder |
| **r5: #576 The Stems Manager shows songs made, left, and about how long** | `pkg/webui/stems_progress.go` | 1178 | `a3a49f341` | Stems of five songs |
| **r5: #508 A folder opens while Engine looks through the drive: the folders are read ahead at the mount** | `tools/edisksd-hook/folders_ahead.h`, `edisksd_hook.c` | 1179 | `abcd238f7`, `079d83d51`, `44e42c07c` | a large exFAT card with many folders, right after a start |
| **r5: #508 The journal of Engine's throw-away folder list is in RAM** | `engine_ui_hook.c` (`folder_list_journal`) | 1180 | `1627458f4`, `ade850949` | the same folder a second and a third time |
| **r5: #570 A CDJ, rekordbox, a NAS and WebDAV open and load without internet** | `tools/ui-mod/local_sources.h`, `engine_ui_hook.c` | 1181 | `18992d960`, `20a5f6b64`, `ec827f8be`, `e86ea0630` | only the cable to a CDJ |
| **r5: #570 A TIDAL login does not hold everything up on Wi-Fi without internet** | `pkg/webui/tidal_dial.go` | 1182 | `fc7ddcf6c` | a router without internet, TIDAL signed in |
| **r5: #570 A tap on a service that needs the internet says so again** | `build_packs.py` | 1183 | `db4edeae3`, `26807c358` | tap Deezer without internet |
| **r5: #570 WAV, AIFF, ALAC and Ogg songs from the network load** | `pkg/webui/tidal_gateway.go` (`carrierCodec`) | 1184 | `755bba932` | a WAV and an AIFF from a CDJ's stick |
| **r5: #570 OmniSource's lists of the drives wait once for a dead network** | `pkg/webui/tidal_gateway.go`, `pkg/providers/deezer.go` | 1185 | `b5d79db88`, `e86ea0630`, `f318abc0f` | none |
| **r5: #475 A Deezer song goes on where a weak line broke** | `internal/deezer/deezer.go` | 1186 | `9e7dfe55e` | a long FLAC at the edge of the Wi-Fi |
| **r5: #475 A LOAD from Deezer does not begin with a sign-in** | `internal/deemixd/deemixd.go`, `pkg/deemixclient/client.go` | 1187 | `9e7dfe55e` | after a restart: a Deezer list, then LOAD |
| **r5: #576 Songs of up to a minute whose Stems a computer makes have their whole sound** | `internal/stems/pipeline.go`, `aac.go` | 1188 | `55953d529` | a song of 40 seconds with LAN Computer |
| **r5: #576 A song goes on where its computer went away, and a list waits for it** | `internal/stems/stems.go`, `internal/stemsproc/away.go`, `pkg/webui/stems_away.go` | 1189 | `55953d529`, `f0f7fe182`, `fc28520f2` | close the laptop in the middle of a list |
| **r5: #576 A computer does not go to sleep while it makes Stems** | `internal/stemsd/awake.go` | 1190 | `3c3c4543e` | ten songs on a Mac nobody touches |
| **r5: #576 A song of a list is not lost because the DJ was loading another one** | `pkg/webui/stems_away.go` (`askAgain`) | 1191 | `f0f7fe182` | load songs while a list is made |
| **r5: #333 A record spun back fast by hand does not make the track jump** | `tools/ui-mod/dvs_motion.h`, `tools/dvs/dvs_decoder.c` | 1192 | `1943088ab` | a first-generation Traktor record, spun back as hard as you can |
| **r5: #333 The BPM of a deck on a record follows a record that runs out down to 0.00** | `tools/dvs/dvs_tempo.h` (`dvs_tempo_coast`) | 1193 | `293a82464` | motor off with the needle on the record |
| **r5: #333 #506 The BPM is right half a second after the pitch slider was moved, and the waveform glides** | `tools/dvs/dvs_tempo.h` (`dvs_tempo_learn`), `build_packs.py` (`scDvsGlide1` to `4`) | 1194 | `293a82464` | the slider from 0 to +4 % in one go |
| **r5: #576 The Stems Manager marks Stems that end after a few seconds** | `internal/stems/catalog.go` (`isCut`), `pkg/webui/index.html` | 1195 | `713744ef3` | short songs whose Stems a computer made with r4 | |
| **r6: #577 Pro DJ Link and Engine Link through a network adapter on a USB socket** | `pkg/prolink/export.go`, `pkg/webui/radios.go`; the cable before Wi-Fi, whatever its name; `StageLinQ Timeout` on the SC LIVE 2 | 1196-1198 | `d60944b07` | a real adapter on a real SC LIVE 2 (the reporter runs the same idea) |
| **r6: #511 One Output EQ on PRIME 4 G2 and SYSTEM ONE** | `pkg/webui/ui_settings.go`, `tools/ui-mod/build_packs.py` | 1199 | `6eca650b2`, `4d8ffb880` | by ear |
| **r6: #513 Stems Quality on the unit's screen** | `tools/ui-mod/build_packs.py` | 1200 | `c7f1cfcb2` | - |
| **r6: Small things: a hidden Mod says so, Layer Output in Chinese, edits put back twice, lane pictures that wait** | `pkg/mods`, `pkg/dbhealer`, `pkg/webui/shadow_display.go`, `i18n.tsv` | 1201-1204 | `3981a2400`, `0aa0e0de0`, `014dda1a9`, `daad34073` | - |
| **r6: #576 The Stems helper on real computers** | `tools/stems/run-home-worker.ps1`, `run-home-worker.sh`, `drive_stems.py`, `.github/workflows/stems-helper.yml`, `real_run.py` | 1205-1207 | `81620f6a4`, `c371ca9b5`, `3901cff2f` | an NVIDIA card on Windows with the newest Python |
| **r6: #571 Start straight in the official Computer Mode** | `rootfs-overlay/etc/enginex/engine-ui-guard` (`cm_*`), `pkg/webui/computer_mode.go`, `pkg/webui/index.html`, `tools/az01-packer/build-data-bundle.py` | 1208-1211 | `251d4cf3c`, `b69f4e62a`, `7e887171d` | the official Computer Mode program itself, VIEW on a real panel |
| **r6: #576 Stems for a drive that is plugged into the computer** | `tools/stems/drive_stems.py`, the starters, `tools/ui-mod/stems_plain.h`, `av_aes_crypt` in the hook, `internal/stems/computer.go` | 1212-1215 | `54c1c77a5`, `9fc905f2b`, `34026b588` | a stick with several hundred songs, pads on the panel |
| **r6: The screen files stand on the unit once** | `tools/ui-mod/pack_delta.py`, `build_packs.py`, `engine_ui_hook.c` (`pack_delta`), both gates | 1216 | `c7513fb9d` | the time of an update on real storage |
| **r6: #333 #506 Key Lock on a deck that a record drives; a needle that skips on a busy unit** | `tools/ui-mod/dvs_run.h`, `dvs_read.h`, `engine_ui_hook.c` (`dvs_key_hold`, `hook_scratch_fill`, `hook_keylock_read`), `build_packs.py` (`scDvsGo`, `scDvsArrive`) | 1217-1218 | `414d411f4`, `c9c66fa18`, `6197b170f`, `5b987a07f` | a real record under a hand, a real turntable's flutter, four decks on a real processor |
| **r6: #548 #576 All computers of the network make the Stems of a list at once** | `internal/stems/songs*.go`, `pkg/webui/stems_computers.go`, `stems_disk.go`, `tools/stems/drive_stems.py`, `real_song.py`, `index.html` | 1219-1223 | `9c8728272`, `4700d2988` | two or three real computers with a real unit, two decks playing from a real stick meanwhile |
| **r6: #573 A pad mode of the DJ's own, `Custom`** | `tools/ui-mod/build_packs.py` (`scPadJobOf`, `scPadJobPress`), `pkg/webui/ui_settings.go`, `settings_copy.go`, `index.html` | 1224 | `5ab96205b` | the feel of the pads and their colours on a real unit |
| **r6: #493 Step buttons and longer sliders for our own settings** | `tools/ui-mod/build_packs.py` (`PrefsSliderEntry.qml`, `slider_entry`) | 1225 | `e278a1005`, `8481c6719` | - |
| **r6: #570 A CDJ, rekordbox, NAS, WebDAV open at the first tap without internet, also straight after the start and after a USB drive** | `tools/ui-mod/engine_ui_hook.c` (`hook_net_current`), `tools/ui-mod/build_packs.py` (`scOpen`), `tools/az01-packer/no-internet-driver.py` | 1226 | `27d522108`, `3fd85eca0`, `9b0a1b1f4` | a real CDJ-3000 on a unit that starts without internet (the reporter) |
| **r7: discussion 554, a drive can be ejected with Stems songs on the decks, after a preview and while a song is analysed** | `tools/ui-mod/drive_protect.h`, `engine_ui_hook.c` (`hook_eject_blocker`, `dp_leave_drive`, `oa_eject_look`) | 1227 | `7aa03b97b`, `320bce71c` | the card of a real SC LIVE 4 after a set |
| **r7: discussion 554, our own readers let go of a drive that is ejected** | `pkg/webui/eject.go`, `library_analysis.go`, `track_gain_queue.go`, `pkg/prolink/engine_bridge.go` | 1228 | `6931e7895` | Eject while Analyze runs over the drive |
| **r7: discussion 554, the log names who holds a drive** | `tools/edisksd-hook/edisksd_hook.c` | 1229 | `5c5603164`, `b53b2430f` | - |
| **r7: discussion 554, songs and linked players after an Eject that failed** | `pkg/bridge/ondemand.go`, `pkg/prolink/nfs_server.go` | 1230 | `620a2cefa` | - |
| **r7: discussion 554, a card is let go of at once at Turn Off and carries no "in use" mark at rest** | `internal/driverest`, `internal/cli/streamsync.go`, `tools/az01-packer/power-off-sandbox.sh` | 1231-1232 | `3e50c23a1`, `5632c9e82`, `c0abc15dc`, `d4cf2a938` | the reporter's card: Turn Off, card out, Windows |
| **r7: #506 SLIP and loop rolls on a deck that a record drives** | `tools/ui-mod/dvs_slip.h`, `engine_ui_hook.c` (`dvs_slip_drive`, `dvs_slip_rest`) | 1233 | `d491fc4d4`, `730d1bcd5`, `4fae5fa2e` | scratches with SLIP on a real turntable |
| **r7: #506 A needle that hops twice** | `tools/ui-mod/build_packs.py` (`scDvsHeard`) | 1234 | `e6030c105` | a real turntable that hops |
| **r7: #470 A phone stays signed in at the Web Console, a PIN of one's own** | `pkg/webui/console_pin.go`, `console_session.go`, `server.go`, `index.html` | 1235 | `554eb84bb`, `b318e5d64`, `cd1950766` | the PIN on a second phone, over the public link too |
| **r7: discussion 554, the settings as a file on the phone** | `pkg/webui/settings_file.go`, `index.html` | 1236 | `77dc35eed` | save and load on an iPhone |
| **r7: #547 The official microphone echo of PRIME 4 G2 and SYSTEM ONE on the beat of the lead deck** | `tools/ui-mod/mic_echo_beat.h`, `engine_ui_hook.c` (`hook_mic_echo_on`, `hook_mic_echo_off`, `install_mic_echo`), `build_packs.py` (`MIC_ECHO_BEATS`), `pkg/webui` (`mic_echo_beats=`) | 1237, 1238, 1239, 1240 | `c86b70922`, `c294e711e`, `e9b168218`, `54b353a24` | a real microphone in a loud room |
| **r7: #579 Lists of a CDJ and of TIDAL follow the sort menu** | `pkg/prolink`, `pkg/webui/rekordbox_*.go`, `tidal_order.go` | 1241 | `00e8ad25d`, `0e082810d` | a CDJ-3000 with a real stick (the reporter) |
| **r7: #511 The Stems FX pads in Engine's own colour** | `tools/ui-mod/build_packs.py` (`scStemsFxWent`, `scStemsFxIsOut`, `scStemsFxBack`), no hook change | 1242 | `a15349232`, `9976205c6` | the two oranges on the glass of a real unit |
| **r7: #579 A list sorted at its top stays there** | `tools/ui-mod/build_packs.py` (`list_top`: `TrackList.qml`, `ContentListPane.qml`, `scListSorts`) | 1243 | `c5718b02c`, `0a6e5c10d` | a playlist of some thousand songs on a real unit |
| **r7: #579, #438 Lists of services and of a CDJ are loaded again at the first tap in the sort menu** | `scReloadStreamList`, `scSortAgain` in `EmbeddedMain.qml` | 1244 | `ca494d3df`, `2b8e0f3e3` | a CDJ-3000 with a real stick, a long TIDAL and Deezer list |
| **r7: discussion 554, "Loading…" for sticks and cards** | `scUsbLoadingText` in `tools/ui-mod/build_packs.py`, `i18n.tsv` | 1245 | `49802ee53` | an SC LIVE 4 with a card |
| **r8: #333, no jump after a fast backspin** | `tools/ui-mod/dvs_motion.h`, `tools/dvs/dvs_decoder.c`, `dvs_tempo.h` | 1246 | `c1be579ba` | the reporter's turntable, the log lines of `enginex-dvsd` |
| **r8: #545, Delete Stems on the held track's screen** | `tools/ui-mod/build_packs.py` | 1247 | `a1484f1df` | a finger on the SC LIVE 4 |
| **r8: the Stems helper on a slow Mac** | `tools/stems/worker.py` | 1248 | `46831869a` | an M1 with 8 GB |
| **r8: discussion 567, the larger covers of a rekordbox stick** | `tools/ui-mod/rekordbox_browse.h`, `rbstate.LargeCoverPath`, `pkg/webui` | 1249 | `7ed92de66` | the jog wheels of a unit |
| **r8: discussion 567, Waveform Style Blue** | `tools/ui-mod/build_packs.py`, `pkg/webui/ui_settings.go`, `views.go`, `settings_copy_extras.go` | 1250 | `287da4c7b` | daylight, a real panel |
| **r8: a Mod made for an older version keeps working in every later one, two Mods share a screen** | `internal/qmlpage`, `pkg/mods/carry.go`, `internal/cli/mods_overlay.go`, `engine-ui-guard`, `tools/ui-mod/page_history.py`, `build_packs.py --history`, `build-release.sh` (`PAGE_HISTORY`) | 1251-1254 | `4c367a1a6`, `0208329f4`, `b8844d80d` | a unit with a theme Mod through an update |
| **r8: `usb-4ch-mixer` 1.2.1, its page opens again** | `docs/mods/src/usb-4ch-mixer/Panel.qml` | 1255 | `89edf53b9`, `daa8ea63e` | the panel on a unit |
| **r8: #581 (sklempert), Glide to Original Tempo** | `tools/ui-mod/build_packs.py`, `pkg/webui/ui_settings.go`, `settings_descriptors.go` | 1256 | `dc1270adb`, `d46661352` | a deck that others follow, a long pitch fader |
| **r8: #579, every entry of the sort menu on a linked player's lists** | `pkg/webui/rekordbox_sort.go`, `rekordbox_source.go`, `pkg/prolink/rekordbox_link.go`, `pkg/rekordbox`, `tools/ui-mod/build_packs.py` | 1257 | `93a8b8fc4`, `a914a2441` | a real CDJ-3000 and its stick |
| **r8: #580, the search finds a linked player's and a computer's library** | `pkg/webui/rekordbox_search.go`, `pkg/prolink/rekordbox_catalog.go` | 1258 | `015e4cc70`, `182f8d355` | a real CDJ-3000, a large collection on a computer |
| **r8: #578, Auto Mix beside Continue on every model** | `tools/ui-mod/auto_mix.h`, `auto_mix.qml`, `engine_ui_hook.c`, `build_packs.py`, `pkg/webui/auto_mix.go`, `ui_settings.go` | 1259-1263 | `84a12c6b6` | real faders and knobs under a hand, motor platters beside it, real music in a room, a player with a mixer of its own |
| **r8: Mods, what a second reader found** | `internal/qmlpage`, `pkg/mods/mods.go`, `docs/site/mods.js`, `engine-ui-guard`, `pkg/webui/track_gain_queue.go` | 1264-1266 | `4279e886c`, `9d251127f`, `3928a7a7c` | - |
| **r8: #511, only the tile of the pressed Stems pad blinks** | `tools/ui-mod/build_packs.py` (`scStemsFxTap`, `Pad.qml`) | 1267 | `3adec7132` | the half second on the glass |
| **r8: #581, the glide on an upright screen and with a fader that has not moved** | `tools/ui-mod/build_packs.py`, `tools/shadow-twin/check_glide.py` | 1268 | `956407d90`, `7553eb9b5` | SYSTEM ONE |
| **r8: #578, the full level of a deck while the service starts anew** | `tools/ui-mod/auto_mix.qml` | 1269 | `6c9daa4cb` | - |
| **r8: #578, Sync Mode at Turn Off** | `tools/ui-mod/auto_mix.qml` | 1270 | `23a13b852` | Turn Off in the middle of a transition |
| **r8: #579, a CDJ-3000 opens the library in our unit** | `pkg/prolink/dbserver.go`, `dbsession.go`, `dbanswers.go`, `linknote.go`, `nfs_server.go` | 1271 | `b5e80b899`, `fa8ac5521` | a CDJ-3000 on the cable |
| **r8: #579, a CDJ sees our decks: song, tempo, beat, place and MASTER, in every layout** | `pkg/prolink/export.go`, `export_song.go`, `pkg/webui/link_unit.go` | 1272 | `46043cfad` | the same, in the Stock layout |
| **r8: #579, beats with the sound, once each** | `pkg/prolink/export_song.go`, `pkg/webui/link_unit.go`, `tools/az01-packer/link-beat-check.py` | 1273 | `fce89d045`, `9666aa0c1`, `662716576`, `b967cc558` | BEAT SYNC on the CDJ |
| **r8: #579, the streaming songs on the unit as an SD card of our player** | `pkg/webui/cdj_streams.go`, `pkg/prolink/streams.go` | 1274, 1275 | `fe874b09d`, `9eb7e78e8`, `62dc49d69`, `fec95eb5e`, `85fe8d026`, `b8de70bfb` | an XDJ-AZ or XZ |
| **r8: #579, analysis files and covers beside the readings, the end of the service** | `pkg/webui/cdj_streams.go`, `pkg/prolink` | 1276, 1277 | `e308c7aa1`, `4b29f3a36`, `8c5612075` | - |
| **r8: #579, one reading of a song for all, heights of the waveforms, a named encrypted link** | `pkg/prolink/dbanswers.go`, `engine_bridge.go`, `linknote.go` | 1278, 1279, 1280 | `0839ffb70`, `f48890c5e` | firmware 3.64 |
| **r8: #333, the angle of nothing** | `tools/ui-mod/dvs_motion.h` | 1281 | `4732b7296` | - |
| **r8: #579, beats on time while the unit analyses songs** | `pkg/resourceguard`, `pkg/prolink/export.go`, `pkg/webui/link_unit.go` | 1282, 1283 | `842d4ec6b`, `3a017ecc2`, `6d801eaba` | BEAT SYNC on the CDJ in the first minutes, while the unit prepares its streaming songs |
| **r8: #534, a Mod plays into the headphones and nowhere else** | `tools/ui-mod/mod_sound.h`, `mod_sound_reader.h`, `engine_ui_hook.c`, `pkg/mods/sound.go`, `pkg/webui` | 1284, 1285, 1286 | `ceb57639f`, `255f3e69b`, `3a6522917` | a browser Mod in the headphones while a deck plays to the room |
| **r8: #534, guide and packer for Mods with a sound** | `docs/site/mods.js`, `docs/mods/src/helper-template` | 1287 | `255f3e69b` | - |
| **r8: #576, High Stems for a drive** | `tools/stems/drive_stems.py` | 1288 | `fb9a6a68b` | - |
| **r8: #333, a second turntable on SC LIVE 4, on the two microphone inputs** | `tools/ui-mod/dvs_rt.h`, `dvs_missing.h`, `engine_ui_hook.c`, `build_packs.py`, `pkg/webui/update.go` | 1289, 1290 | `fe9a139d7`, `caa68834e` | both records at both places of the MIC 2 / AUX switch |
| **r8: #333, loud records are read, no block gets through at a change of the choice** | `third_party/xwax`, `tools/ui-mod/dvs_rt.h`, `engine_ui_hook.c` | 1291, 1292 | `616e3b812`, `62a5d36b7` | - |
| **r8: #578, #333, Auto Mix and the glide leave a deck with a control record alone** | `tools/ui-mod/auto_mix.qml`, `build_packs.py` | 1293 | `927b56b9a` | - |
| **r8: #333, a record that runs backwards at a microphone input** | `tools/dvs/dvs_decoder.c` | 1294 | `2c511f1e2` | a Traktor MK2 record played backwards |
| **r8: #333, a second turntable on RANE SYSTEM ONE, on the two microphone inputs** | `tools/ui-mod/dvs_rt.h`, `engine_ui_hook.c`, `build_packs.py`, `pkg/webui/update.go` | 1295, 1298 | `3a8d5226a`, `eda0aca66`, `7d188f581` | two different records, both microphones on and up |
| **r8: #333, a cartridge without a phono preamp at the microphone inputs** | `tools/dvs/dvs_curve.h`, `dvs_decoder.c`, `dvsd.c`, `tools/ui-mod/dvs_rt.h` | 1296, 1297 | `7d3105c78`, `16e2ec579` | a turntable on PHONO straight into MIC 1 / MIC 2 |
| **r8: #333, the pages say that a record is too loud, and ask for a check for 0 V first** | `pkg/webui/index.html`, `tools/ui-mod/build_packs.py` | 1299, 1300 | `0287f11cd`, `d4b16a670` | - |
| **r8: #506, the CUE lights of PRIME 4 and 4+, also on LINE** | `rootfs-overlay/etc/enginex/engine-ui-guard`, `docs/OFFICIAL-BUGS.md` | 1301, 1302 | `1921918a7`, `35d8189ea` | CH4 on LINE, CUE, Shift + CUE, a new start of Engine |
| **r8: #506, #544, Track Sound's guard goes by the real length of a block and stays down for a while** | `tools/ui-mod/song_guard.h`, `engine_ui_hook.c` | 1303 | `6e2978fbe` | two decks, Track Sound on Clean, the log stays quiet |
| **r8: #506, the rate of the sound on PRIME 4 and 4+** | `tools/ui-mod/engine_ui_hook.c` | 1304 | `ea694fd68` | the Soft Clipper by ear, `rate=44100` in the log |
| **r8: #506, #333, a record with Key Lock on stays clean at every step of Track Sound's guard** | `tools/ui-mod/engine_ui_hook.c` | 1305 | `f4a5f3d3f` | a turntable, Key Lock on, by ear |
| **r8: #534, the Mod sound test runs in an emulator too** | `tools/ui-mod/test_mod_sound_hook.c` | - | `a3593c8dd` | - |
| **r8: #506, Track start: the track begins where the record is so many seconds in, and waits until then** | `tools/ui-mod/build_packs.py`, `i18n.tsv`, `pkg/webui/index.html` | 1306 | `0a47a4373`, `eb5188f80`, `faff05498` | a control record, 5, 10 and 20 s, the needle near the edge; DVS off and on |
| **r8: #506, a mix that is too loud for the PRIME 4 mixer in its DVS way is turned down, not bent** | `tools/ui-mod/mixer_inputs.h`, `master_limiter.h`, `engine_ui_hook.c` | 1307 | `5f6c2c42b`, `8d153a499` | DVS on Deck 3, gain past 2 o'clock |
| **r8: discussion 554, the Stems computer at home for a unit somewhere else: through Cloudflare, on Windows and Mac too** | `internal/stems/stream.go`, `client.go`, `stems.go`, `internal/stemsd/tunnel.go`, `cmd/enginex-relay`, `tools/stems/run-home-worker.*` | 1308, 1309 | `631efc9e0`, `0f946a5a2` | a phone's hotspot, a computer at home |
| **r8: discussion 554, #507, what a Stems server says is kept, and it gets no sign-ins** | `pkg/webui/relay_config.go`, `relay.go`, `ui_login.go`, `internal/stems/client.go` | 1310, 1311 | `922c52480`, `468abfb5d` | Instant Stems with Server |
| **r8: #579, AAC songs that came in pieces are on the CDJ's card** | `pkg/deemixclient/mp4_plain.go`, `pkg/webui/cdj_streams.go` | 1312 | `9b0ea3953`, `e9d56efeb` | a SoundCloud song on a CDJ |
| **r8: #506, what was late at a gap in the sound** | `tools/ui-mod/sound_gap.h`, `engine_ui_hook.c` | 1313 | `73990056d` | the line in the log after a drop-out |
| **r8: #579, a CDJ loads songs of SoundCloud, NetEase and the DJ's own servers that are not on the unit yet** | `pkg/webui/cdj_lists.go`, `cdj_streams.go`, `jobs.go`, `pkg/prolink`, `pkg/providers` | 1314, 1315 | `7bf1ef7ba`, `a45bb4108`, `7f8f0fad4`, `5c6486be4`, `0e0070018`, `b86b79f20` | a CDJ: a song far down in a list of an own server, a SoundCloud song, both twice |
| **r8: #506, #333, the DVS service keeps off the core of Engine's sound output** | `tools/dvs/dvsd.c`, `tools/dvs/dvs_cores.h`, `tools/az01-packer/build-data-bundle.py` | 1316 | `cd8b379b9`, `a4f174877` | two records for an hour, no drop-outs; the line `runs on core ...` in the log |
| **r8: #576, #548, Stems of an iTunes `.m4a` made on a computer lie on the song** | `tools/stems/drive_stems.py` | 1317 | `3296a4784` | a song bought in iTunes: one part alone and back, no jump |
| **r8: discussion 554, the console asked for the code after every QR code, and for ever after HTTPS** | `pkg/webui/server.go`, `pkg/webui/index.html`, `pkg/webui/console_pin.go` | 1318, 1319 | `e5ddc77ab`, `d0549b546` | an iPhone that scans the code three times; HTTPS and then the usual address |
| **r8: #333, a dusty record and another maker's record at the microphone inputs** | `tools/dvs/dvs_decoder.c` | 1320 | `90ed23bc8` | a well-used Traktor MK2 record on Deck 2, then one of another maker |
| **r9: #506, a song loaded while its record runs is heard at once (r8: up to two seconds of silence)** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/dvs_motion.h`, `tools/ui-mod/dvs_rt.h`, `tools/dvs/dvsd.c` | 1321 | `8357424a4` | ten LOADs in a row while the record runs; both decks at the same time |
| **r9: #506, numbers too small to be normal count as zero in Engine and in the record service** | `tools/ui-mod/flush_zero.h`, `tools/ui-mod/engine_ui_hook.c`, `tools/dvs/dvsd.c`, `tools/az01-packer/release-gate.sh`, `tools/az01-packer/release-gate-gen2.sh` | 1322 | `88f578f4a`, `a9131fd9b` | the missing line in a journal; an hour with two records |
| **r9: #583, the preview on two linked players** | `tools/ui-mod/build_packs.py` (`scStartPreview`, `scHandFaders`) | 1323 | `9376566fc` | preview from each of the four layers, `Show Linked Player` on and off |
| **r9: #583, the channels of an X1800 / X1850** | `tools/ui-mod/build_packs.py` (`scAskMixer`), `pkg/webui/tracklist.go`, `pkg/stagelinq/stagelinq.go` | 1324, 1325, 1326, 1327 | `a3d3e821f`, `4ff50d0f4`, `d660ca897`, `4d348333a` | players on first, the mixer last: channels can be chosen on both |
| **r9: #506, a needle put down near its old place** | `tools/dvs/dvs_decoder.c` | 1328 | `8776b3489` | ten needle drops two seconds beside the old place |
| **r9: #333, quick changes of record at the microphone inputs** | `tools/dvs/dvs_decoder.c` | 1329 | `649498bae` | a Traktor MK2 and a Serato record in quick turn on Deck 2 |
| **r9: #583, the sampler on two linked players** | `tools/ui-mod/build_packs.py` (`scSamplerOutput`) | 1330 | `a96912479` | `Show Linked Player` on: a sample from each player with Layer A and with Layer B |
| **r10: #584, the cover of a new song is lost after the first load** | `tools/ui-mod/track_turns.h` | 1331 | `ec087a8c8`, `418dfc9a4` | twenty new songs with 3000 x 3000 covers, loaded twice |
| **r10: #584, covers that are a PNG** | `pkg/webui/tidal_gateway.go` | 1332 | `b191ea6cc`, `418dfc9a4` | ten NetEase songs, cover on the jog wheel |
| **r10: #584, covers that were lost before come back** | `pkg/dbhealer/lost_covers.go`, `pkg/webui/lost_covers.go` | 1333 | `b211c03ba`, `50e1f3b56` | the stick with lost covers, plugged in twice |
| **r10: #583, a player answers all of an X1800's / X1850's questions with `Show Linked Player` on** | `tools/ui-mod/engine_ui_hook.c` (`layer_colours`) | 1334 | `14f797524` | two players and an X1850, tried by its owner with `test-583-2` and `test-583-3` |
| **r10: #583, the unit's log says how far the player and the mixer have come** | `tools/ui-mod/build_packs.py`, `pkg/webui/logs_export.go` | 1335 | `6bc4b52a5` | - |
| **r10: #583, the mixer hears tempo, play, loop and beat of the player's own two layers** | `tools/ui-mod/engine_ui_hook.c` (`mixer_question`, `mixer_beat`) | 1336 | `99ca32f32`, `c955ae37e`, `afd4d70b0` | an effect of the mixer that follows the tempo, on each of the four channels |
| **r10: #578, Glide at 10 and 15 BPM per bar, 4 / 8 / 16 bars for the way back after an Auto Mix** | `tools/ui-mod/build_packs.py`, `tools/ui-mod/auto_mix.qml`, `pkg/webui/auto_mix.go`, `pkg/webui/ui_settings.go` | 1337 | `7dd6ebeac`, `8371ee56c`, `8e736f1d6` | two songs 20 BPM apart, 4 bars |
| **r10: #582, Shift + an arrow in the Stems pads with one echo** | `tools/ui-mod/stem_fx.h`, `engine_ui_hook.c`, `build_packs.py` | 1338 | `ae796eb04` | Shift + left and Shift + right with Stems FX Pads on |
| **r10: #513, #582, a plain arrow in time on a slow drive** | `tools/ui-mod/engine_ui_hook.c` | 1339 | `5b2ebb2a0` | left arrow on a slow stick |
| **r10: #585, On Air Mode: the platter has the deck's colour from a fifth of the fader's way on** | `tools/ui-mod/engine_ui_hook.c` (`install_on_air`), `tools/ui-mod/hook_features.h`, `pkg/webui/hook_features.go`, `pkg/webui/index.html` | 1340 | `f98710082` | the light on a G2; a player with a real mixer |
| **r10: discussion 554, Stems of a drive for only some playlists** | `tools/stems/drive_stems.py`, `run-home-worker.sh`, `run-home-worker.ps1` | 1341 | `7195b00e0`, `8e736f1d6` | two playlists of a card, then the rest |
| **r10: #579, the library of a CDJ that plays is read once** | `pkg/prolink/media.go`, `nfs_read.go` | 1342 | `c14292864`, `bb39eae22` | a CDJ with some thousand songs plays beside the unit |
| **r10: #579, the length of a song on a CDJ-3000's deck** | `pkg/prolink/prolink.go` | 1343 | `4c595e1b4` | the whole waveform of the CDJ's deck fits |
| **r10: #579, a CDJ browses the unit by the categories of the stick** | `pkg/prolink/dbcategories.go`, `dbsession.go`, `pkg/rekordbox/pdb.go` | 1344 | `337aa64c5`, `e2de2882b` | the same categories as in the CDJ's own port |
| **r10: #579, stars, year, bit rate and day of an Engine library on a CDJ** | `pkg/prolink/engine_bridge.go` | 1345 | `8859533e8`, `2dd8eafb1` | three stars given on the unit, seen on the CDJ |
| **r10: #506, less work for the same sound on the 32-bit models** | `tools/ui-mod/lean_mix.h`, `tools/ui-mod/engine_ui_hook.c` | 1346 | `842f8863e`, `6cb2b3699`, `635bfdbff`, `a11743dfd` | an hour with two records on a PRIME 4 |
| **r10: #506, the record service built for the decks' processor** | `tools/dvs/build.sh` | 1347 | `4f6ac6df5` | - |
| **r10: discussion 567, the stars of a rekordbox stick** | `pkg/enginedb/library.go`, `pkg/bridge/stars.go`, `pkg/bridge/mount.go`, `pkg/dbhealer/stars.go` | 1348 | `32bf57bcb`, `9ad9fb595`, `9be81b5f3` | the owner of the two SC6000 with their own stick |
| **r10: #506, a held record's first beat is whole, SLIP goes on underneath (discussion 565)** | `tools/ui-mod/engine_ui_hook.c`, `tools/ui-mod/dvs_motion.h`, `tools/ui-mod/dvs_rt.h`, `tools/dvs/dvsd.c`, `tools/ui-mod/build_packs.py` | 1349 | `20ffab16a` | hold the record 5 to 60 s at the first beat, with and without SLIP; the deck's own controls meanwhile |
| **r10: #506, songs in quick succession are heard at once** | `tools/ui-mod/build_packs.py` (`scDvsSongGone`) | 1350 | `1a0540545` | ten LOADs in a row while the record runs |
| **r10: #506, Track start keeps its mark when the needle slides, and does not go by one late reading** | `tools/ui-mod/build_packs.py` (`scDvsRecordIs`, `scDvsPlaced`, `scDvsWaits`) | 1351, 1352 | `4e1873d6d` | needle to and fro over the first grooves; ten drops before the beginning |
| **r10: #579, MASTER both ways beside a CDJ-3000** | `pkg/prolink/export.go`, `export_song.go`, `prolink.go`, `pkg/webui/prolink.go`, `shadow.go` | 1353, 1354, 1355, 1356 | `c8d6b365f`, `01d39a80e`, `f31be5081`, `d8ae0f609`, `21001e3db` | a real CDJ-3000 beside the unit: MASTER both ways, BEAT SYNC on the CDJ. SYNC on our deck does not follow a CDJ yet |
| **PRIME 4+ r11: preserve the JC11S skin and boot screens** | DreamSkin crop, watch updates, integer QML dimensions, startup animation and Key Shift pads | 1357, 1358, 1361, 1362 | PRIME 4+ integration | Check framing, switching and physical pads on a unit; no device timings claimed |
| **PRIME 4+ r11: update discovery and playback-aware scheduling** | Retain same-version revision handling, audio telemetry, memory pressure and thermal limits | 1359, 1360 | PRIME 4+ integration | Confirm on a unit under load; an absent activity signal is not proof of idle |
| **PRIME 4+ r11: bounded browse warmup, an incremental disk index and shared cold reads** | `pkg/webui/browse_cache.go` and its regression and benchmark suites | 1363–1364 | `2ed9cf45` | ARM runner numbers are not hardware latency measurements |

## 1b. Deferred to the next update

Found while every earlier "not possible" was checked again; none of it is a regression:

- **#113 A USB sound card on the deck** was closed as done, but `enginex-usb-audio route-dac` never carried sound on any unit, and no page offers it any more. The path of the DJM-450 Mod (`usb-4ch-mixer`) could serve any class-compliant sound card; its input would also give the players a way to DVS.
- **#295 AUX and microphones in the PRIME GO's headphones** while they play for the audience: the software gets the finished mix, so our own part could be taken out of it, about 30 ms late. It needs measurements on a real PRIME GO first. Hearing them before the audience does stays impossible.
- **A notice on the deck that a new version exists** (today the deck shows it only on About / Update).

Found by the simulated DJ sets of 2026-12-23, none of it new in this version:

- **Second-generation units start 2 to 4 s later than with the official software**: the official Engine starts first and takes its time to stop. A first version exists and was left out: an Engine that is ended too early may be writing.
- **A rekordbox stick filled to its last megabytes shows no rekordbox tracks**, and **tracks without a beat grid get no hot cues and loops**.
- **Songs of SoundCloud, Beatport, NetEase and the DJ's own server have to be here whole before they play**; a WebDAV server is read one folder deep; the lists saved on the deck are not found again after a restart.
- **DVS: the BPM and speed numbers of the deck do not follow the record** (they show the song's tempo and the pitch fader, #537), and the song begins at the record's outermost groove: a lead-in of about 10 s is wanted (#506).
- **The Stems Manager cannot delete a Stems file whose song the deck does not find** (#538).
- **The echo of a Stems FX pad outlives a pause of less than half a second** on models with longer sound blocks.
- **A steady track from an older rekordbox stick has a tempo that flickers** by some hundredths of a BPM, since `v5.4.0.4` (`c7ec55a00`: the smoothing of row 718 does not run when tracks are read on demand). The same commit has a second effect, found on release day: a track of such a stick that the DJ had edited on a unit with 5.4.0.3 or older is taken for one with an unknown grid, and new cues are no longer written into rekordbox's own files (0 of 4 in the test); they stay in the stick's Engine library. Both are in the release notes under "Known open"; the fix is under test.
- **A Mod that brings a screen file of its own hides our newer lines in it**; tiles of their own for Mods would end that (#534).

---

## 2. Verification & Release Gate Results

### 2.1 Automated suites

| Suite | Result | Notes |
| --- | --- | --- |
| `tools/dev/suites.py`, everything (Go with race detection, Python, JavaScript, shell, C on 64-bit and 32-bit ARM) | 6,693 tests in 459 units passed, 315 skipped, 3 failed at first; the 142 Python, JavaScript and shell units again on the host with the official files: 2,000 passed, 6 skipped, 0 failed; the Go web and small packages once more there: 3,066 passed, 16 skipped, 0 failed | on `2eda67648` and `04de8b347`: the build commit plus texts, pictures and test tools, no file that goes into an image or an installer. The three: the live-tap test under the address checker and `TestTidalLoginSurvivesABusyRenewal` stumbled on a full host and pass alone (the second 10 of 10); `TestMainFailsOnceAtStartupWithSiblingWorkerAndBadPython` fails on one test host with every version, because a real Stems service lives there, and passes on the others |
| GitHub's own run on x86 | pass (run 51350958677) | on `04de8b347`; tests that need the official firmware are skipped there |
| Start-up tests on official 5.4.0 systems, `test_sclive4_bootstrap.sh` | pass on all three | SC LIVE 4 and PRIME 4+, and `AZ04=1` for PRIME 4 G2 |
| Simulated DJ sets in the real Engine, ours beside the official software | 29 faults found and fixed (rows 1042 to 1070), the last sets without a difference | two linked SC5000: 58 minutes in runs of up to 7; PRIME 4: 18 minutes, 94 steps; PRIME 4 G2 and SYSTEM ONE: 9.5 minutes in each arm; SC5000 with 50,000 songs. Less than the hours that were planned; what was not reached is in 1b |
| Memory guard in the real Engine (`heap-guard.c`) | nothing written past a block, nothing used after it was freed | songs loaded in every way, six minutes in lists |
| `check_locked_deck.py`, PRIME 4 G2 | old page: the playing song is thrown out and the deck stops; new page: 5 of 5 steps right | `#536`, row 1071 |
| Button sweep, `panel-sweep.sh` | pass on nine boards: JC11, JP21, NH08, JP24, RMZ2, JP07, JP11, JP20, JC16 | stock files against the pack |
| Browsing a rekordbox stick, `check_rb_browse.py`, SC5000 | 6 loads, 0 failures | real Engine |
| Changing layers, `layer-switch-sandbox.sh`, SC5000: four decks, first start, fast, while playing | every switch arrives; 12 ms of work per switch, the official screen 56 to 62 ms | on an overloaded host two of the four runs ended in the tool's own evaluation (no picture in the 0.9 s before a switch); the raw numbers were read by hand and the tool was repaired (`dba7f0567`) |
| Long storm and evening | not repeated | last run for `v5.4.0.4-r4` and `-r5` |

### 2.2 Regression checklist walk

All 1062 rows, walked against the runs on the final tree (Appendix A):

- **PASS 920**: every test the row names passed on the final tree.
- **PASS\* 139**: every test that ran passed; the row also names something not run on the final tree.
- **GATE 0**.
- **NOT RUN 0**.
- **STALE 0**.
- **DECK ONLY 0**.
- **CHECK 2**: names no test, gate or deck step the walk can resolve. (rows 929, 976)
- **SUPERSEDED 1**: replaced by another row. (row 339)
- **FAIL 0**.
- Real-deck steps: 8 rows new or changed in 5.4.0.5 owe one (rows 1013, 1017, 1019, 1020, 1022, 1041, 1063, 1066); 411 older rows carry a deck step recorded when they shipped, not repeated here.

### 2.3 Upgrade gates (`v5.4.0.4-r5` → `v5.4.0.5`)

`release-gate.sh` (JP07, JP13, JC11) and `release-gate-gen2.sh` (JP21, JC11S, JP24, RMZ2), each alone on the build host, `GATE_RELEASE_TAG=v5.4.0.5`, `GATE_DEEMIXD_LAZY=1`. Old images: the public `v5.4.0.4-r5` files. No patch place is on by default that r5 did not have, so the expected patch counts are r5's.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 353 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 351 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 31 / 21 | 5 / 5 | 440 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 460 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 33 / 21 | 5 / 5 | 456 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 476 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 397 s |

### 2.4 Final images and splash

| Check | Result |
| --- | --- |
| Manifest | 21 lines, `sha256sum -c` OK; 16 images, 4 installers, `RELEASE-TAG.txt` = `v5.4.0.5`; one sha256 per first-generation group |
| First generation (JP07, JP13, JC11 unpacked) | `"verified": true`, `/etc/enginex/version.txt` `5.4.0.5`, release tag `v5.4.0.5`, the committed UI hook, no SSH key |
| Second generation (all eight packages) | header, payload sha256, version, tag, opening clip; the 32-bit hook is the committed one, the 64-bit one equals a fresh build of the same tree |
| Start picture | upright, prints 5.4.0.5 on all three first-generation groups and in the second-generation packages |

---

## 3. Release Artifacts SHA-256 (`v5.4.0.5`, 20 Artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `07894ad0468ee01a670d195e21368bcb6a82ea78097a04af747d94d1d02caad4` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `b5377b20ad3de794cb6764fd455fae3e1b56302f5226262b1603b5ba40741202` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `1174c0b4753f7442defe0f946bc740db25f6af2dbca0b872e2cc76fa7b0194f5` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `07894ad0468ee01a670d195e21368bcb6a82ea78097a04af747d94d1d02caad4` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `07894ad0468ee01a670d195e21368bcb6a82ea78097a04af747d94d1d02caad4` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `2704269d762296506e413aee747392c7de1fb2bf0099ea74eb21fa45441af7b5` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `46cecbefa65e35dcc2151c38be3c48b35fc65bcb1fbce88b164a6d79330cdce2` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `351e4552ae35cd2e555029c9e52e565124f02f5f423db507b3d969d9db725a65` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `4aafb19c633526338f14f70ad06a89bc2ff8cfe10026aa0986586c081727bc61` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `351e4552ae35cd2e555029c9e52e565124f02f5f423db507b3d969d9db725a65` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `351e4552ae35cd2e555029c9e52e565124f02f5f423db507b3d969d9db725a65` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `ef51518e5b516122b98635f6026a65d1e868bbd9ead678e5089c7c014a17fa84` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `ef51518e5b516122b98635f6026a65d1e868bbd9ead678e5089c7c014a17fa84` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `fbbe17ff790e337e74ce1b936a90de63786bd9e6fce999c497e85948d93b4e06` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `adc10da820da46e507f8b610d5dfaba396ae759b95b81283e791086c99b5988d` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `98cbd0e342654b2d7a93c3cf694a6a8f23368d4fb13ebf0846fe509d5ff26d39` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `c63e2609a24a12205488a7d4d9e887293720a44585e2bcd1a79b37ea7394269f` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `946127faa5b7b0cf3a40a7c071894f7ede30a7c1cdedf0dd70f0590019ef3c0d` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `a120a778c0a80d23d1edefe5ea1d72fc06dd2be5afdcf804e107ea3fc9b2a696` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `b9e5db855a08edfc3b56f01c0901c74c9730df2df4a202a39942b7c32e2c4ee6` |
| `RELEASE-TAG.txt` | `168bd9b0b8d9aaa83605e7a2ccad653c3ffd32817eff404af003773e8256bde6` |

---

## 4. Physical verification scope

No real unit had run 5.4.0.5 before its release. First report from a real unit: `#536`'s reporter, PRIME 4 G2, 2026-12-23 14:21 UTC, updated, and the playing song stays on its deck (row 1071). Two turntables on CH3 and CH4 (row 1017) are confirmed on a real PRIME 4 with `v5.4.0.4-r5` (`#506`, 2026-12-23 10:17 UTC). The live stream's titles and Auto Tracklist (row 865) are confirmed on a real PRIME GO+ with `v5.4.0.4-r4` (`#531`, 2026-12-23 21:53 UTC). Rows 1 to 1018 and the new rows 1019 to 1071 that need a real deck stay open; what only a unit can show for the new ones is in entries 86 to 94 of the checklist's list of open deck checks. Rows 1030 to 1032 and 1038 are tests only, and row 1040 cannot be provoked on a deck.

## 5. Issues commented or closed

| Issue | Action |
| --- | --- |
| `#333`, `#506`, `#464`, `#511`, `#513`, `#475`, `#466`, `#485`, `#390`, `#508` | commented after publication: what 5.4.0.5 brings, and what no real unit has shown yet (all closed before) |
| `#345`, `#295`, `#324` | corrected answers to earlier questions (all closed before) |
| `#533` | closed: Beat Jump shows on the screen |
| `#536` | closed: the playing song stays on its deck |
| `#537` | open: works on the reporter's PRIME 4 since 13:10Z; the BPM number does not follow the record (known, a later version) |
| `#457` | theme 3.1.2 reviewed: it brought the old Offline Library page back, so the exact lines were sent to its author; 3.1.3 with them came at 14:31 UTC, checked line by line, in the Mod Hub list of the website since 2026-12-23. Units offer it from the next version on (their list is built in), and the file their list names stays online (row 1072) |
| `#534` | open: tiles for Mods, planned |
| `#517` Automix | left open, waits for its author |
| `#530` Practice Mode | left open, handled by the maintainer |

## 6. Build-host cleanup

Removed by name after publishing, on all three hosts: the second and the third build, their checkouts, logs and work folders of the gates, the comparison runs, the sandboxes of `#536`. The seven gate logs are kept with the release's working notes. The lab baseline for the next version's gates is `release-5.4.0.5`: seven images, each equal to the public file. `release-5.4.0.4` stays until the running work on the next version no longer compares with it.

---

## Appendix A. Regression checklist walk, per row

| Row | Status | Evidence in this run (final tree) | Notes |
| --- | --- | --- | --- |
| 1 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 2 | PASS | go:pkg/webui, test_ui_mod.py, test_shadow_master.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 3 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 4 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 5 | PASS\* | test_ui_mod.py | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 6 | PASS | go:pkg/providers, go:pkg/webui, test_az04_hook.c, test_rootfs_overlay.sh, test_stems_feature.c | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 7 | PASS | test_rootfs_overlay.sh, upgrade gates (7 gates), test_stems_feature.c | gate (5.4.0.5) |
| 8 | PASS | test_rootfs_overlay.sh | - |
| 9 | PASS | test_ui_mod.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 10 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 11 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 12 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 13 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 14 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 15 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 16 | PASS | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 17 | PASS | test_rootfs_audit.py, upgrade gates (7 gates) | gate (5.4.0.5) |
| 18 | PASS\* | go:pkg/webui, test_az01_packer.py, test_data_bundle.py, upgrade gates (7 gates) | gate (5.4.0.5); test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 19 | PASS | test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | - |
| 20 | PASS | test_ui_mod.py, upgrade gates (7 gates) | gate (5.4.0.5) |
| 21 | PASS\* | go:pkg/webui, test_ui_mod.py, upgrade gates (7 gates) | gate (5.4.0.5); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 22 | PASS | test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 23 | PASS\* | test_dsp_smooth.c, test_flanger_scope.c, test_ms_master_hook.c, test_pioneer_selector.c, release-workflow step 2 suites (all units) | test_fx_selector_native.c: driver of a real-Engine sandbox; not rerun on the final tree; validate_fx_selector.sh: not part of suites.py; not rerun on the final tree |
| 24 | PASS\* | test_mixstream_hook.c, test_sclive4_bootstrap.sh, test_sclive_aux.c, release-workflow step 2 suites (all units) | mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree; sclive-aux-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 25 | PASS | go:cmd/enginex-installer, test_data_bundle.py, test_az04_hook.c, test_sclive4_bootstrap.sh, test_stems_feature.c, release-workflow step 2 suites (all units) | - |
| 26 | PASS | go:pkg/enginedb, go:pkg/prolink, go:pkg/rekordbox, test_rootfs_overlay.sh, upgrade gates (7 gates), test_edisksd_hook.c, release-workflow step 2 suites (all units) | gate (5.4.0.5) |
| 27 | PASS | go:pkg/mods, go:pkg/webui, test_mods.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 28 | PASS\* | go:pkg/webui, test_fx_ms_ui.py, test_fx_ms.c, test_ms_lazy.c, test_ms_master_hook.c, test_px_off_golden.c | test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 29 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 30 | PASS | test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.5) |
| 31 | PASS\* | go:internal/cli, go:pkg/webui, test_az01_packer.py, test_data_bundle.py, test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | test_timesync_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 32 | PASS | go:internal/testlibrary, test_ui_mod.py, test_rootfs_overlay.sh, upgrade gates (7 gates) | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 33 | PASS | go:pkg/webui, test_ui_mod.py, test_boot_safety.sh, test_rootfs_overlay.sh | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 34 | PASS | go:internal/audioheader, go:pkg/compat, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 35 | PASS | test_ui_mod.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 36 | PASS | test_rootfs_overlay.sh, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 37 | PASS\* | go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree |
| 38 | PASS | test_ui_mod.py, test_sclive4_bootstrap.sh, test_az04_hook.c, test_stems_feature.c | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 39 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 40 | PASS | test_fx_ms_ui.py, test_ui_mod.py, test_ms_master_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 41 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 42 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 43 | PASS\* | go:docs/mods/src/dmx-studio, go:pkg/mods, go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree |
| 44 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 45 | PASS | go:pkg/webui, test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 46 | PASS | go:pkg/bridge, go:pkg/webui, test_ui_mod.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 47 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 48 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 49 | PASS | go:pkg/bridge, release-workflow step 2 suites (all units) | - |
| 50 | PASS | test_ui_mod.py, upgrade gates (7 gates), tools/az01-packer suite, release-workflow step 2 suites (all units) | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 51 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 52 | PASS | go:pkg/prolink, release-workflow step 2 suites (all units) | - |
| 53 | PASS | go:pkg/prolink, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 54 | PASS | go:pkg/prolink, go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 55 | PASS | go:pkg/webui, test_ui_mod.py | gate (5.4.0.5) |
| 56 | PASS | go:pkg/providers, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 57 | PASS | go:cmd/enginex-installer, go:pkg/webui, test_sclive4_bootstrap.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 58 | PASS | test_splash_tool.py, tools/splash suite, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 59 | PASS | go:pkg/deemixclient, release-workflow step 2 suites (all units) | - |
| 60 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 61 | PASS | go:cmd/enginex-relay, go:internal/stems, release-workflow step 2 suites (all units) | - |
| 62 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 63 | PASS | test_worker.py, tools/stems suite, release-workflow step 2 suites (all units) | - |
| 64 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 65 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 66 | PASS | go:pkg/prolink, release-workflow step 2 suites (all units) | - |
| 67 | PASS | go:internal/stems, go:pkg/webui, test_worker.py, release-workflow step 2 suites (all units) | - |
| 68 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 69 | PASS | test_ui_mod.py, upgrade gates (7 gates), test_stems_feature.c | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 70 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 71 | PASS | test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 72 | PASS | go:pkg/enginedb, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 73 | PASS | go:pkg/enginedb, go:pkg/prolink, release-workflow step 2 suites (all units) | - |
| 74 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 75 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 76 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 77 | PASS | go:pkg/webui, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 78 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 79 | PASS | go:pkg/webui, test_data_bundle.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 80 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 81 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 82 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all units) | - |
| 83 | PASS | test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | - |
| 84 | PASS | test_data_bundle.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 85 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 86 | PASS | test_data_bundle.py, test_gen2_img.c | gate (5.4.0.5) |
| 87 | PASS | go:cmd/enginex-installer | + deck step (recorded when the row shipped; not repeated in this release) |
| 88 | PASS | go:cmd/enginex-installer, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 89 | PASS | test_data_bundle.py, test_sclive4_bootstrap.sh | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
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
| 103 | PASS | go:pkg/webui | - |
| 104 | PASS | go:pkg/webui, test_rootfs_overlay.sh | - |
| 105 | PASS | test_edisksd_hook.c | - |
| 106 | PASS | test_edisksd_hook.c | - |
| 107 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 108 | PASS | test_edisksd_hook.c | - |
| 109 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 110 | PASS | test_edisksd_hook.c | - |
| 111 | PASS | go:pkg/enginedb | - |
| 112 | PASS | go:pkg/webui | - |
| 113 | PASS | go:pkg/webui | - |
| 114 | PASS | go:pkg/webui | - |
| 115 | PASS | go:pkg/webui | - |
| 116 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 117 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 118 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 119 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 120 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 121 | PASS | go:internal/stemsproc, release-workflow step 2 suites (all units) | - |
| 122 | PASS | go:internal/stems, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 123 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 124 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 125 | PASS | go:internal/stemsd, release-workflow step 2 suites (all units) | - |
| 126 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | - |
| 127 | PASS | go:internal/stemsproc, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 128 | PASS | test_bh2_a9.py, tools/stems suite, release-workflow step 2 suites (all units) | - |
| 129 | PASS | test_bh2_a9.py, tools/stems suite, release-workflow step 2 suites (all units) | - |
| 130 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 131 | PASS | go:cmd/enginex-relay, release-workflow step 2 suites (all units) | - |
| 132 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 133 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 134 | PASS | test_docs_audit.py, tools/az01-packer suite, release-workflow step 2 suites (all units) | - |
| 135 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 136 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 137 | PASS | go:internal/deezer, release-workflow step 2 suites (all units) | - |
| 138 | PASS | go:pkg/bridge, release-workflow step 2 suites (all units) | - |
| 139 | PASS | go:pkg/bridge, go:pkg/enginedb, release-workflow step 2 suites (all units) | - |
| 140 | PASS | go:pkg/enginedb, release-workflow step 2 suites (all units) | - |
| 141 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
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
| 154 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 155 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 156 | PASS | test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 157 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 158 | PASS | go:pkg/broadcast, release-workflow step 2 suites (all units) | - |
| 159 | PASS | test_az01_packer.py, release-workflow step 2 suites (all units) | - |
| 160 | PASS | test_data_bundle.py, release-workflow step 2 suites (all units) | - |
| 161 | PASS | test_data_bundle.py, release-workflow step 2 suites (all units) | - |
| 162 | PASS | go:cmd/enginex-installer, release-workflow step 2 suites (all units) | - |
| 163 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 164 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 165 | PASS | test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 166 | PASS | go:pkg/rekordbox, release-workflow step 2 suites (all units) | - |
| 167 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 168 | PASS | go:pkg/webui, test_edisksd_hook.c, test_ui_mod.py | - |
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
| 180 | PASS | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 181 | PASS | test_fx_ms_ui.py, test_stems_feature.c, release-workflow step 2 suites (all units) | - |
| 182 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 183 | PASS | go:pkg/webui, test_shadow_review.py, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 184 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 185 | PASS | test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 186 | PASS | test_ui_mod.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 187 | PASS | go:pkg/webui, test_bt_out.c, test_mixstream_hook.c, test_sclive_aux.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 188 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 189 | PASS | go:internal/cli, go:pkg/bridge, release-workflow step 2 suites (all units) | - |
| 190 | PASS | test_fx_ms_ui.py, test_rootfs_overlay.sh, test_ms_master_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 191 | PASS | go:pkg/bridge, go:pkg/compat, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 192 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 193 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 194 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 195 | PASS | go:pkg/enginedb, test_ui_mod.py, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 196 | PASS | go:pkg/enginedb, go:pkg/prolink | + deck step (recorded when the row shipped; not repeated in this release) |
| 197 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 198 | PASS | go:pkg/webui, test_shadow_review.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 199 | PASS | test_shadow_review.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 200 | PASS | test_ui_mod.py | - |
| 201 | PASS | test_data_bundle.py, test_ui_mod.py, test_rootfs_overlay.sh, test_qml_cache.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 202 | PASS | test_ui_mod.py, test_rootfs_overlay.sh | - |
| 203 | PASS | go:pkg/enginedb, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 204 | PASS\* | test_ui_mod.py, release-workflow step 2 suites (all units) | mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 205 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 206 | PASS | go:pkg/webui, test_tracklist.js | - |
| 207 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/enginedb, test_data_bundle.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | gate (5.4.0.5) |
| 208 | PASS | go:internal/stemsd, test_ui_mod.py, test_worker.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 209 | PASS | test_edisksd_hook.c | - |
| 210 | PASS\* | go:pkg/webui, test_settings_copy_ui.py, test_settings_copy_profile.c | + deck step (recorded when the row shipped; not repeated in this release); settings-copy-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 211 | PASS | go:internal/cli | + deck step (recorded when the row shipped; not repeated in this release) |
| 212 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 213 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 214 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 215 | PASS | go:cmd/enginex-installer, go:cmd/enginex-sign, go:internal/releasesig, go:pkg/webui, test_release_manifest.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 216 | PASS | go:cmd/enginex-installer, go:internal/installer/usb, go:pkg/analyzer, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 217 | PASS | go:cmd/enginex-installer, test_data_bundle.py | - |
| 218 | PASS | go:cmd/enginex-installer, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 219 | PASS | go:pkg/bridge, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 220 | PASS | test_boot_safety.sh | - |
| 221 | PASS | test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 222 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 223 | PASS | go:pkg/broadcast, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 224 | PASS | test_az01_packer.py, test_data_bundle.py, test_sclive4_bootstrap.sh, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 225 | PASS | test_ui_mod_bh2.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 226 | PASS | go:cmd/enginex-relay, go:pkg/deemixclient, go:pkg/providers, go:pkg/webui | - |
| 227 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 228 | PASS | go:pkg/broadcast | + deck step (recorded when the row shipped; not repeated in this release) |
| 229 | PASS | test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 230 | PASS | test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 231 | PASS | test_az01_packer.py, test_data_bundle.py, test_rename234_names.py, test_upgrade_contract.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 232 | PASS | go:internal/leave, go:pkg/webui, test_data_bundle.py, test_gen2_img.c | - |
| 233 | PASS | go:docs/mods/src/minimal-club-mode, release-workflow step 2 suites (all units) | - |
| 234 | PASS | go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 235 | PASS | test_az01_packer.py, upgrade gates (7 gates) | gate (5.4.0.5) |
| 236 | PASS | go:pkg/webui, test_upgrade_contract.py | - |
| 237 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 238 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 239 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 240 | PASS | go:pkg/bridge, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 241 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 242 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 243 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 244 | PASS | go:internal/stems, go:internal/stemsproc, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 245 | PASS | go:internal/stems, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 246 | PASS\* | test_ui_mod_bh2.py, test_fx_ms_ui.py, test_ui_perf.py, test_ui_mod.py | test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 247 | PASS\* | test_ui_mod.py | test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 248 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 249 | PASS\* | test_ui_mod.py | test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 250 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 251 | PASS\* | test_ui_mod.py | test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 252 | PASS | go:pkg/webui, test_data_bundle.py, test_ui_mod.py, test_rootfs_overlay.sh | - |
| 253 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 254 | PASS | go:pkg/webui | - |
| 255 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 256 | PASS | test_az01_packer.py | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 257 | PASS | test_ui_mod.py | - |
| 258 | PASS | test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 259 | PASS | go:pkg/deemixclient, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 260 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 261 | PASS | go:pkg/webui, test_ui_mod_shift_view.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 262 | PASS | go:pkg/bridge, go:pkg/webui | - |
| 263 | PASS | test_ui_mod.py | - |
| 264 | PASS | go:internal/cli, go:pkg/webui, test_ui_mod.py | - |
| 265 | PASS | test_ui_mod.py | - |
| 266 | PASS | go:pkg/bridge, go:pkg/rekordbox, go:pkg/webui | - |
| 267 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 268 | PASS\* | test_reverb_time.c, test_stems_feature.c, release-workflow step 2 suites (all units) | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release); test_reverb_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 269 | PASS\* | go:pkg/webui, test_ui_mod.py, test_fx_ms.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c, test_jet_flanger.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 270 | PASS | test_ui_mod_shift_view.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 271 | PASS | go:docs/mods/src/minimal-club-mode, go:docs/mods/src/sampler-sequencer, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 272 | PASS | test_ui_mod.py, test_overview_maxima.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 273 | PASS | go:pkg/webui, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 274 | PASS | test_spotify_review.py, test_ui_mod_bh2.py, test_ui_mod.py | - |
| 275 | PASS | test_ui_mod.py | - |
| 276 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 277 | PASS | test_shadow_review.py, test_ui_mod.py | - |
| 278 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 279 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 280 | PASS | go:cmd/enginex-installer, test_data_bundle.py | - |
| 281 | PASS\* | test_data_bundle.py, test_rootfs_overlay.sh, test_edisksd_hook.c | test_hfsplusx_qemu.sh: boots a kernel in an emulator; not rerun on the final tree |
| 282 | PASS | go:pkg/webui | - |
| 283 | PASS | go:pkg/webui | - |
| 284 | PASS | go:pkg/webui | - |
| 285 | PASS | test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 286 | PASS | go:pkg/webui, test_data_bundle.py, test_sclive4_bootstrap.sh | - |
| 287 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 288 | PASS\* | test_data_bundle.py, test_edisksd_hook.c | test_lklfuse_qemu.sh: boots a kernel in an emulator; not rerun on the final tree |
| 289 | PASS | test_ui_mod.py | - |
| 290 | PASS | test_ui_mod.py | - |
| 291 | PASS | test_ui_mod.py | - |
| 292 | PASS | test_ui_mod.py | - |
| 293 | PASS\* | test_ui_mod.py | mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 294 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 295 | PASS | go:pkg/providers, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 296 | PASS | go:internal/cli, go:pkg/bridge, test_ui_mod.py, test_edisksd_hook.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 297 | PASS | go:pkg/bridge, go:pkg/enginedb, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 298 | PASS | go:pkg/bridge, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 299 | PASS | go:internal/cli, test_edisksd_hook.c, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 300 | PASS | go:pkg/mods, test_mods.py | - |
| 301 | PASS | go:internal/cli, go:pkg/prolink, test_ui_mod.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 302 | PASS | go:pkg/prolink, go:pkg/webui, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 303 | PASS\* | test_ui_mod.py | cc-fit-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 304 | PASS\* | go:pkg/webui, test_fx_ms_ui.py, test_sclive4_bootstrap.sh, test_color_fx_hook.c, test_ms_master_hook.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 305 | PASS | go:cmd/enginex-installer, test_backend.sh | - |
| 306 | PASS | go:pkg/prolink, go:pkg/webui, test_rekordbox_rows.py, test_rekordbox_unwind.sh | - |
| 307 | PASS | test_ui_mod.py | - |
| 308 | PASS | test_ui_mod.py | - |
| 309 | PASS | test_pioneer_selector.c, test_rt_callback.c | - |
| 310 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 311 | PASS | go:pkg/providers, go:pkg/webui | - |
| 312 | PASS | go:pkg/dbhealer, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 313 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); cue-countdown-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 314 | PASS | go:internal/cli, go:pkg/prolink, go:pkg/webui, test_ui_mod.py | - |
| 315 | PASS | test_settings_copy_ui.py | - |
| 316 | PASS\* | test_ui_mod.py, layer-switch-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release); mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 317 | PASS | test_ui_mod.py | - |
| 318 | PASS | go:pkg/dbhealer, go:pkg/webui, go:pkg/wifi, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 319 | PASS\* | go:pkg/webui, test_ui_mod.py | slot-icon-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 320 | PASS | test_profile_sso.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 321 | PASS | go:pkg/webui | - |
| 322 | PASS | go:cmd/enginex-installer | - |
| 323 | PASS | test_ui_mod.py | - |
| 324 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); restore-bpm-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 325 | PASS | go:pkg/prolink, go:pkg/webui, test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 326 | PASS | test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 327 | PASS | go:pkg/webui, test_shadow_analysis.c, test_stems_feature.c | - |
| 328 | PASS\* | test_ui_mod.py | cc-fit-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 329 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 330 | PASS | go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 331 | PASS | test_boot_safety.sh | - |
| 332 | PASS | test_hook_feature_coverage.py, test_hook_features.c, test_stems_feature.c | - |
| 333 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 334 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 335 | PASS | go:pkg/webui | - |
| 336 | PASS | test_rekordbox_analysis.py | - |
| 337 | PASS | go:internal/audioheader, go:pkg/webui | - |
| 338 | PASS\* | test_ui_mod.py, test_ui_perf.py | cue-countdown-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 339 | SUPERSEDED | - | superseded by row 509 |
| 340 | PASS | go:pkg/webui | - |
| 341 | PASS | go:pkg/webui | - |
| 342 | PASS | test_rekordbox_analysis.py | - |
| 343 | PASS | test_stems_feature.c, test_rekordbox_analysis.py | - |
| 344 | PASS | test_shadow_analysis.c | - |
| 345 | PASS | test_hook_features.c, test_shadow_position_follow.c, test_stems_feature.c | - |
| 346 | PASS | go:internal/audioheader, go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 347 | PASS | go:pkg/enginedb, go:pkg/webui | - |
| 348 | PASS | go:pkg/webui | - |
| 349 | PASS | go:internal/installer/usb | - |
| 350 | PASS | test_rt_callback.c | - |
| 351 | PASS | test_edisksd_hook.c | - |
| 352 | PASS | test_dsp_smooth.c | - |
| 353 | PASS | go:pkg/bridge | - |
| 354 | PASS | test_ui_mod.py | - |
| 355 | PASS | go:pkg/webui, test_fx_ms_ui.py | - |
| 356 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 357 | PASS | test_ui_mod.py | - |
| 358 | PASS | go:pkg/webui | - |
| 359 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 360 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 361 | PASS | go:pkg/analyzer, go:pkg/webui, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 362 | PASS | go:pkg/enginedb, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 363 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 364 | PASS | go:pkg/prolink, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 365 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 366 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 367 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 368 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 369 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 370 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 371 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | - |
| 372 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 373 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/rekordbox, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 374 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 375 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 376 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/webui | - |
| 377 | PASS | go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 378 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 379 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 380 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 381 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 382 | PASS | go:pkg/bridge, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 383 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 384 | PASS | go:internal/stems, test_worker.py, test_backend.sh, release-workflow step 2 suites (all units) | - |
| 385 | PASS | test_backend_private_flag.sh, release-workflow step 2 suites (all units) | - |
| 386 | PASS | go:internal/cli, go:internal/stemsproc, go:pkg/bridge, go:pkg/broadcast, go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 387 | PASS | go:internal/cli, release-workflow step 2 suites (all units) | - |
| 388 | PASS | test_boot_safety.sh, release-workflow step 2 suites (all units) | - |
| 389 | PASS | go:pkg/providers, release-workflow step 2 suites (all units) | - |
| 390 | PASS | go:pkg/deemixclient, release-workflow step 2 suites (all units) | - |
| 391 | PASS | go:pkg/webui, release-workflow step 2 suites (all units) | - |
| 392 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 393 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 394 | PASS\* | test_color_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree; test_colorfx_property.c: driver of a real-Engine sandbox; not rerun on the final tree; test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 395 | PASS\* | test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_led_brightness_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 396 | PASS | test_data_bundle.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 397 | PASS | test_boot_safety.sh, release-workflow step 2 suites (all units) | - |
| 398 | PASS | go:docs/mods/src/jog-logo-studio, go:docs/mods/src/midi-controller-mapper, go:docs/mods/src/minimal-club-mode, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 399 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_console_link_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 400 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_console_link_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 401 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); browse-icon-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 402 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 403 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 404 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 405 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 406 | PASS | go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 407 | PASS\* | go:pkg/webui, test_az01_packer.py, test_rootfs_overlay.sh, release-workflow step 2 suites (all units) | test_data_full_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 408 | PASS | test_ui_mod.py | - |
| 409 | PASS\* | go:pkg/webui, test_ui_mod_shift_view.py, test_layout_notes.py, test_ui_mod.py | test_beatjump_pads_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 410 | PASS | go:pkg/bridge | - |
| 411 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 412 | PASS | go:pkg/bridge | - |
| 413 | PASS | go:pkg/bridge | - |
| 414 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/rekordbox, go:pkg/webui, test_ui_mod.py | - |
| 415 | PASS\* | test_boot_safety.sh, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh | test_issue311_firstboot.sh: needs the assets of an old release (ISSUE311_RELEASE_ASSETS); not rerun on the final tree |
| 416 | PASS | go:pkg/rbstate, test_rekordbox_analysis.py, test_rekordbox_stage.py, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 417 | PASS\* | test_ui_mod_shift_view.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_beatjump_pads_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 418 | PASS | go:pkg/webui, test_integrate.sh, test_shadow_analysis.c | - |
| 419 | PASS | go:pkg/webui, test_ui_mod.py, test_shadow_analysis.c, test_stems_feature.c | - |
| 420 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); share-decks-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 421 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 422 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 423 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 424 | PASS\* | go:pkg/webui, test_ui_mod.py, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 425 | PASS | go:internal/cli, go:pkg/webui, go:pkg/wifi | + deck step (recorded when the row shipped; not repeated in this release) |
| 426 | PASS | go:pkg/dbhealer, release-workflow step 2 suites (all units) | - |
| 427 | PASS | go:pkg/dbhealer, test_uuid_overview_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 428 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb | - |
| 429 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb | - |
| 430 | PASS | go:pkg/dbhealer, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 431 | PASS\* | test_rename234_names.py, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 432 | PASS | go:pkg/webui, test_hook_feature_coverage.py, test_ui_mod.py, test_rootfs_overlay.sh, test_sclive4_bootstrap.sh, test_az04_hook.c, test_hook_features.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 433 | PASS | test_az04_hook.c, test_hook_features.c, test_profile_sso.c, test_rt_callback.c, test_hide_title_stems.c | - |
| 434 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s12_recorder_buffer.c | - |
| 435 | PASS | test_az04_hook.c, test_hook_features.c, test_profile_sso.c, test_rt_callback.c, test_s9_autoloop_sync.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 436 | PASS | test_hook_features.c, test_waveform_guard.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 437 | PASS | test_dsp_smooth.c, test_rt_budget.c, test_rt_callback.c, test_s13_audio_guards.c | - |
| 438 | PASS | test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rt_callback.c, test_s8_flac_guard.c | - |
| 439 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | - |
| 448 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 449 | PASS | go:pkg/compat, go:pkg/providers, go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 450 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 451 | PASS\* | go:pkg/webui, test_fx_ms_ui.py, test_settings_click_e4.py, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_fx_selector_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_led_brightness_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_settings_click_restart_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_settings_click_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 452 | PASS\* | go:pkg/webui, test_docs_audit.py, test_rename234_names.py, test_search_fields.py, test_settings_click_e4.py, test_ui_mod.py, test_ui_perf.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_search_fields_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 453 | PASS | go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 454 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | + deck step (recorded when the row shipped; not repeated in this release) |
| 455 | PASS\* | go:pkg/webui, test_ui_mod.py | test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 456 | PASS | go:pkg/webui, test_az04_hook.c, test_hook_features.c, test_rt_budget.c, test_rootfs_overlay.sh, test_rt_callback.c, test_s13_audio_guards.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 457 | PASS | go:internal/cli, go:internal/deemixd, go:internal/stemsproc, go:pkg/resourceguard, go:pkg/webui, test_data_bundle.py, test_rootfs_overlay.sh | - |
| 458 | PASS | go:pkg/webui, test_ui_mod.py, test_phase_meter.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 459 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 460 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 461 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 462 | PASS | go:internal/cli, go:pkg/dbhealer | + deck step (recorded when the row shipped; not repeated in this release) |
| 463 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 464 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 465 | PASS | go:internal/cli, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate | - |
| 466 | PASS | go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 467 | PASS | go:internal/stemsproc | - |
| 468 | PASS\* | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 469 | PASS | test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 470 | PASS | go:internal/stems, go:internal/stemsproc, test_readahead.py | - |
| 471 | PASS\* | go:internal/datagrow, go:internal/leave, go:pkg/webui, test_data_bundle_backstop.py, test_data_bundle.py | test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 472 | PASS | go:pkg/webui, test_boot_safety.sh | - |
| 473 | PASS | go:cmd/enginex-installer, go:internal/installer/proto/azupdate | - |
| 474 | PASS | go:pkg/bridge, go:pkg/prolink, go:pkg/rbstate, test_rekordbox_browse.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 475 | PASS | go:internal/cli, go:pkg/bridge, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 476 | PASS | go:pkg/deemixclient, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 477 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 478 | PASS | go:internal/cli, go:pkg/bridge, go:pkg/enginedb, go:pkg/rbstate, go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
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
| 489 | PASS | go:pkg/webui, test_row_art.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 490 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 491 | PASS | test_dual_column.py, test_layout_notes.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 492 | PASS\* | test_layer_switch_sandbox.py, test_ui_perf.py, test_instant_double.py, test_layer_switch_fast.py, test_perf_telemetry.py, test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); mixstream-sandbox.sh: not part of suites.py; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_prime4_views_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 493 | PASS\* | test_fx_assign_badge.py | + deck step (recorded when the row shipped; not repeated in this release); fx-assign-badge-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 494 | PASS\* | test_ui_mod.py | test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; stop-time-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 495 | PASS\* | go:pkg/broadcast, go:pkg/webui, test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release); test_elf_loader_audit.sh: needs the unpacked stock rootfs of all three bases; not rerun on the final tree |
| 496 | PASS | go:pkg/bridge, go:pkg/webui, test_ui_mod.py | - |
| 497 | PASS | go:pkg/webui, test_ui_mod.py, test_show_linked_player.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 498 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 499 | PASS | go:internal/audioheader, go:pkg/bridge, go:pkg/compat, go:pkg/enginedb, test_rekordbox_stage.py, test_rootfs_overlay.sh | - |
| 500 | PASS | test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 501 | PASS\* | test_az04_hook.c, test_dsp_smooth.c, test_flanger_scope.c, test_fx_ms.c, test_jet_flanger.c, test_ms_lazy.c, test_ms_master_hook.c, test_px_off_golden.c, test_rt_budget.c, test_rt_callback.c, test_sclive4_bootstrap.sh, test_stems_feature.c, test_rootfs_overlay.sh, test_color_fx_hook.c, test_pioneer_selector.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_property.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 502 | PASS\* | test_az01_packer.py, test_data_bundle.py, test_rootfs_audit.py, test_sclive4_bootstrap.sh, test_boot_safety.sh, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 503 | PASS | go:pkg/dbhealer, go:pkg/prolink, go:pkg/webui, test_battery_power_opt.sh | - |
| 504 | PASS\* | test_shadow_analysis.c, test_ui_perf.py, test_az04_hook.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_perf_optimizations.c | + deck step (recorded when the row shipped; not repeated in this release); test_beatjump_pads_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree; test_led_brightness_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 505 | PASS\* | go:internal/cli, go:pkg/bridge, go:pkg/webui, test_data_bundle.py, upgrade gates (7 gates), test_sclive4_bootstrap.sh, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); test_data_full_sandbox.sh: real-Engine sandbox; not rerun on the final tree; test_gen2_systemd_activate.sh: boots a real systemd; not rerun on the final tree |
| 506 | PASS\* | go:pkg/webui, test_phono_response.py, test_ui_mod.py, test_rootfs_overlay.sh, test_rt_budget.c, test_rt_callback.c, test_phono_output.c | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 507 | PASS\* | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh, test_az04_hook.c, test_color_fx_hook.c, test_rt_budget.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_property.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 508 | PASS | tools/az01-packer suite | - |
| 509 | PASS | go:pkg/webui, test_docs_audit.py | - |
| 510 | PASS | test_color_fx_hook.c, test_pioneer_selector.c, test_rt_callback.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 511 | PASS | go:pkg/prolink, go:pkg/webui | - |
| 512 | PASS | go:internal/cli, go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 513 | PASS | go:internal/stems, test_rootfs_overlay.sh, tools/stems suite | - |
| 514 | PASS | test_sclive4_bootstrap.sh | - |
| 515 | PASS | go:pkg/bridge, go:pkg/compat, go:pkg/rbstate | - |
| 516 | PASS | go:pkg/webui, test_ui_mod.py, test_stems_import_only.c | - |
| 517 | PASS | test_edisksd_hook.c | - |
| 518 | PASS | test_ui_mod.py | - |
| 519 | PASS | go:internal/cli | - |
| 520 | PASS | go:pkg/webui | - |
| 521 | PASS | go:pkg/bridge, test_ui_mod.py | - |
| 522 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 523 | PASS | go:pkg/analyzer, go:pkg/dbhealer, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 524 | PASS | go:pkg/webui, test_rekordbox_analysis.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 525 | PASS | go:pkg/deemixclient, go:pkg/webui, test_ui_mod.py, test_shadow_analysis.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 526 | PASS | test_rt_budget.c, test_phono_output.c | - |
| 527 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 528 | PASS | test_shadow_loops.py, test_ui_mod.py | - |
| 529 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 530 | PASS | go:pkg/webui, test_ui_mod.py, test_mixstream_hook.c, test_roll_triplets.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 531 | PASS | go:pkg/webui, test_roll_triplets.c | - |
| 532 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_controller_qml_compile.sh: real-Engine sandbox; not rerun on the final tree |
| 533 | PASS | go:pkg/webui | - |
| 534 | PASS | go:pkg/bridge, go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 535 | PASS | test_data_bundle.py | - |
| 536 | PASS | go:internal/baseupgrade, test_data_bundle.py | - |
| 537 | PASS | go:pkg/webui, test_ui_mod.py, test_color_fx_hook.c | - |
| 538 | PASS | test_ui_mod.py | - |
| 539 | PASS\* | test_az04_hook.c, test_px_off_golden.c, test_rt_callback.c, test_rootfs_overlay.sh, test_color_fx_hook.c | test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 541 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 542 | PASS | go:internal/cli, go:pkg/bridge | - |
| 543 | PASS | go:pkg/webui | - |
| 544 | PASS | go:pkg/webui | - |
| 545 | PASS | go:pkg/providers | - |
| 546 | PASS | go:pkg/lighting | + deck step (recorded when the row shipped; not repeated in this release) |
| 547 | PASS | go:pkg/history | + deck step (recorded when the row shipped; not repeated in this release) |
| 548 | PASS | go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 549 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 550 | PASS | go:pkg/webui, test_perf_telemetry.py | - |
| 551 | PASS | go:pkg/enginedb | - |
| 552 | PASS | go:pkg/bridge | - |
| 553 | PASS | test_ui_mod.py | - |
| 554 | PASS | go:pkg/mods, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 555 | PASS | go:pkg/bridge | - |
| 556 | PASS | go:pkg/bridge | - |
| 557 | PASS | go:pkg/webui | - |
| 558 | PASS | go:pkg/mods | - |
| 559 | PASS | go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 560 | PASS | test_engine_choice.py, test_shift_windows.py | - |
| 561 | PASS | go:internal/stemsproc, go:pkg/webui, test_mixstream_hook.c, test_stems_feature.c, test_az04_hook.c | - |
| 562 | PASS | go:pkg/bridge, go:pkg/enginedb | + deck step (recorded when the row shipped; not repeated in this release) |
| 563 | PASS | go:pkg/mods, test_az01_packer.py, test_data_bundle.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 564 | PASS | go:pkg/webui | - |
| 565 | PASS | go:pkg/rekordbox | - |
| 566 | PASS | go:pkg/prolink | - |
| 567 | PASS | go:pkg/mods, test_mods.py | - |
| 568 | PASS | go:pkg/webui, test_ui_mod.py, test_dsp_smooth.c, test_rt_callback.c, test_color_fx_hook.c | - |
| 569 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 570 | PASS | go:cmd/enginex-relay | - |
| 571 | PASS | go:pkg/webui | - |
| 572 | PASS | go:pkg/mods, go:pkg/webui, test_ui_mod.py | - |
| 573 | PASS | test_rt_budget.c, test_rt_callback.c, test_bt_out.c | - |
| 574 | PASS | go:pkg/webui | - |
| 575 | PASS | test_rt_budget.c, test_rt_callback.c, test_mic_live.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 576 | PASS | tools/splash suite | - |
| 577 | PASS | test_ui_mod.py | - |
| 578 | PASS | go:pkg/webui, test_stagelinq_timeout_ui.py, test_stagelinq_wlan.c | - |
| 579 | PASS | go:pkg/webui, test_remote_hint_ui.py | - |
| 580 | PASS | test_data_bundle.py | - |
| 581 | PASS | test_ui_mod.py | - |
| 582 | PASS | test_sc6000_touch.py, upgrade gates (7 gates), test_rootfs_overlay.sh | - |
| 583 | PASS | test_ui_mod.py, layer-switch-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 584 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 585 | PASS | go:docs/mods/src/cpu-ram-monitor, go:docs/mods/src/dmx-studio, go:docs/mods/src/dual-os-switch, go:docs/mods/src/helper, go:docs/mods/src/jog-logo-studio, go:docs/mods/src/midi-controller-mapper, go:docs/mods/src/minimal-club-mode, go:docs/mods/src/sampler-pad-studio, go:docs/mods/src/sampler-sequencer, go:docs/mods/src/splash-manager, go:docs/mods/src/usb-4ch-mixer, go:pkg/mods, go:pkg/webui, test_mods.py, test_rt_budget.c, test_rt_callback.c, test_rootfs_overlay.sh, test_tap4_hook.c | - |
| 586 | PASS | go:internal/audioheader, go:pkg/analyzer, go:pkg/enginedb | - |
| 587 | PASS | go:pkg/offsetengine, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 588 | PASS | go:pkg/offsetengine | - |
| 589 | PASS | go:pkg/analyzer, go:pkg/offsetengine | + deck step (recorded when the row shipped; not repeated in this release) |
| 590 | PASS | test_mixstream_fx_amount.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 591 | PASS | go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxfrontend, go:pkg/beatgrid/internal/bgxmodel, go:pkg/beatgrid/internal/bgxsolver, go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 592 | PASS | go:pkg/bridge | - |
| 593 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui | - |
| 594 | PASS | go:pkg/analyzer, go:pkg/webui | - |
| 595 | PASS | go:cmd/enginex-relay, go:docs/mods/src/dmx-studio, go:pkg/analyzer, go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxmodel, go:pkg/broadcast, go:pkg/providers, go:pkg/webui | - |
| 596 | PASS | go:pkg/dbhealer, go:pkg/rekordbox, go:pkg/webui | - |
| 597 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 598 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 599 | PASS\* | go:docs/mods/src/splash-manager, go:pkg/mods, test_mods.py | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree |
| 600 | PASS | go:pkg/providers, go:pkg/webui, test_data_bundle.py, test_rootfs_overlay.sh | - |
| 601 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, test_wifi_suppression.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 602 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 603 | PASS | go:pkg/prolink, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 604 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui | - |
| 605 | PASS | go:pkg/webui, test_ui_mod.py, test_show_linked_player.py, test_rootfs_overlay.sh, test_stems_feature.c | - |
| 606 | PASS | go:pkg/webui, test_ui_mod.py, test_flanger_scope.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 607 | PASS | go:pkg/webui, test_link_socket.c | - |
| 608 | PASS | go:pkg/analyzer, go:pkg/webui, test_ui_mod.py | - |
| 609 | PASS | go:internal/cli, go:pkg/bridge, test_recording_ui_escape.py, test_battery_power_opt.sh, test_boot_safety.sh, test_rootfs_overlay.sh, test_edisksd_hook.c, test_recording_usb_guard.c, test_s12_recorder_buffer.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 610 | PASS | test_az01_packer.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 611 | PASS | test_ui_mod.py, test_ui_perf.py, test_rootfs_overlay.sh, test_qml_cache.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 612 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 613 | PASS | test_ui_mod.py | - |
| 614 | PASS | test_rootfs_overlay.sh, test_battery_brightness.c | - |
| 615 | PASS | test_ui_mod.py | - |
| 616 | PASS | go:cmd/enginex-relay, go:pkg/providers, go:pkg/webui, test_ui_mod.py | - |
| 617 | PASS | go:pkg/bridge, go:pkg/enginedb | - |
| 618 | PASS | go:pkg/webui, test_lc6000_usb_hub.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 619 | PASS | go:pkg/analyzer, go:pkg/beatgrid, go:pkg/beatgrid/internal/bgxfrontend, go:pkg/beatgrid/internal/bgxmodel, go:pkg/beatgrid/internal/bgxsolver, go:pkg/webui, test_data_bundle.py, upgrade gates (7 gates) | + deck step (recorded when the row shipped; not repeated in this release) |
| 620 | PASS\* | test_az01_packer.py, test_data_bundle.py, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); build-release.sh: not part of suites.py; not rerun on the final tree; fetch-lab.sh: not part of suites.py; not rerun on the final tree |
| 621 | PASS | go:cmd/enginex-relay, go:internal/stems, go:internal/stemsd, go:internal/stemsproc, go:pkg/webui, test_docs_audit.py, test_ui_mod.py, test_official_backend.py, tools/stems suite | + deck step (recorded when the row shipped; not repeated in this release) |
| 622 | PASS | go:internal/stems, go:internal/stemsd, go:internal/stemsproc, go:pkg/webui, tools/stems suite | + deck step (recorded when the row shipped; not repeated in this release) |
| 623 | PASS | test_splash_tool.py, tools/splash suite | - |
| 624 | PASS | test_gen2_gate_guards.py, test_gen2_gate_tool.py, upgrade gates (7 gates), tools/az01-packer suite | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 625 | PASS | go:pkg/deemixclient, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 626 | PASS | test_stems_console_page.py | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 627 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 628 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 629 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 630 | PASS | go:internal/stems, go:pkg/webui, test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 631 | PASS | go:pkg/webui, test_stems_console_page.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 632 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_manager_qml.py, test_stems_reanalyze_qml.py | gate (5.4.0.5) |
| 633 | PASS | go:internal/stems | + deck step (recorded when the row shipped; not repeated in this release) |
| 634 | PASS | go:internal/stems | + deck step (recorded when the row shipped; not repeated in this release) |
| 635 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 636 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 637 | PASS | go:pkg/webui, test_ui_mod.py, test_cfx_454.c, test_color_fx_hook.c, test_color_fx_new.c, test_color_fx_rate.c, test_rt_budget.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 638 | PASS | test_stems_manager_qml.py, test_stems_reanalyze_qml.py, test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 639 | PASS | test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 640 | PASS | go:internal/stems, go:pkg/webui, test_stems_deck_list_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 641 | PASS | test_stems_identity_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 642 | PASS | go:pkg/webui, test_stems_identity_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 643 | PASS | go:pkg/webui, test_stems_console_page.py | gate (5.4.0.5) |
| 644 | PASS\* | go:internal/audioheader, go:pkg/analyzer, go:pkg/rekordbox, go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); test_analyzer_conformance.sh: run by hand; its Go half is pkg/webui TestHookClientConformance; not rerun on the final tree |
| 645 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 646 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_manager_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 647 | PASS | go:pkg/webui | - |
| 648 | PASS | go:pkg/webui | - |
| 649 | PASS | go:pkg/webui, test_stems_console_page.py, test_stems_identity_qml.py, test_stems_console_pin_qml.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 650 | PASS | go:pkg/analyzer | + deck step (recorded when the row shipped; not repeated in this release) |
| 651 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 652 | PASS | test_ui_mod.py | - |
| 653 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 654 | PASS | test_ui_mod.py | - |
| 655 | PASS | go:pkg/webui, test_stems_console_page.py | - |
| 656 | PASS | test_stems_deck_list_qml.py | - |
| 657 | PASS | test_stems_deck_list_qml.py, test_ui_mod.py | - |
| 658 | PASS | test_stems_reanalyze_qml.py | - |
| 659 | PASS | go:pkg/webui, test_stems_manager_qml.py | - |
| 660 | PASS | go:pkg/bridge | - |
| 661 | PASS | go:pkg/bridge | - |
| 662 | PASS | go:pkg/bridge | - |
| 663 | PASS | test_ui_mod.py | - |
| 664 | PASS | go:pkg/webui, test_mods.py | - |
| 665 | PASS | go:pkg/analyzer, go:pkg/webui | - |
| 666 | PASS | go:pkg/webui | - |
| 667 | PASS | test_ui_mod.py, test_stems_feature.c | - |
| 668 | PASS | layer-switch-sandbox.sh | - |
| 669 | PASS | go:pkg/mods, test_mods.py | - |
| 670 | PASS | go:pkg/webui, test_analysis_takeover.c, test_stems_feature.c | - |
| 671 | PASS | test_ui_mod.py | - |
| 672 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 673 | PASS | go:pkg/webui, test_edisksd_hook.c | - |
| 674 | PASS | test_ui_mod.py | - |
| 675 | PASS | go:pkg/bridge, go:pkg/prolink, test_edisksd_hook.c | - |
| 676 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/offsetengine, test_rekordbox_stage.py | - |
| 677 | PASS | go:pkg/analyzer, go:pkg/webui | - |
| 678 | PASS | go:pkg/beatgrid, go:pkg/resourceguard, test_analysis_takeover.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 679 | PASS | test_live_stems.py, test_ui_mod.py, test_live_stems.c, test_live_stems_hook.c, test_rt_callback.c | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 680 | PASS | go:internal/stems, go:pkg/webui, test_stems_feature.c | - |
| 681 | PASS | go:pkg/analyzer, test_avdec_stereo.py | - |
| 682 | PASS | go:pkg/webui, test_ui_mod.py, test_az04_hook.c, test_rt_callback.c, test_trackgain.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 683 | PASS | test_ui_perf.py | - |
| 684 | PASS | go:pkg/providers, test_ui_mod.py | - |
| 685 | PASS | go:pkg/providers, go:pkg/webui, test_ui_mod.py | - |
| 686 | PASS | test_ui_mod.py | - |
| 687 | PASS\* | go:pkg/analyzer, go:pkg/webui, test_ui_mod.py, test_analysis_takeover.c, test_rt_budget.c, test_rt_callback.c | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 688 | PASS | test_ui_mod.py, test_az04_hook.c, test_stems_feature.c | - |
| 689 | PASS\* | go:pkg/webui, test_ui_mod.py, test_edisksd_hook.c | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 690 | PASS\* | go:internal/apfsro, go:internal/shadowext4, go:internal/shadowmount, go:pkg/webui, test_data_bundle.py, test_edisksd_hook.c | + deck step (recorded when the row shipped; not repeated in this release); test_mount.sh: needs the disk images made on a Mac; not rerun on the final tree |
| 691 | PASS | test_ui_mod.py | - |
| 692 | PASS | test_stems_deck_list_qml.py | - |
| 693 | PASS | go:pkg/webui, test_az04_hook.c, test_lc6000_usb_hub.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 694 | PASS | test_engine_choice.py | - |
| 695 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_phono_output.c | - |
| 696 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_reverb_time.c | - |
| 697 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_jog_nudge.c | - |
| 698 | PASS | go:pkg/webui, test_rt_budget.c, test_rt_callback.c, test_ui_mod.py, test_src_mode.c | - |
| 699 | PASS\* | go:internal/cli, go:pkg/webui, test_ui_mod.py, test_ui_perf.py | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 700 | PASS | go:pkg/webui, test_boot_safety.sh, test_rootfs_overlay.sh, test_hook_features.c, test_rt_budget.c, test_rt_callback.c | - |
| 701 | PASS\* | test_gen1_turbo.py, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release); turbo-stress.sh: not part of suites.py; not rerun on the final tree |
| 702 | PASS\* | go:pkg/webui, test_rt_budget.c, test_dvs_decoder.c, test_dvsd.c, test_dvs_rt.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 703 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 704 | PASS | go:pkg/mods, go:pkg/webui, test_mods.py, test_az01_packer.py, test_data_bundle.py, test_ui_mod.py, test_inspector_parity.cjs, test_qml_cache.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 705 | PASS | test_cfx_454.c, test_flanger_scope.c, test_jet_flanger.c, test_pioneer_selector.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 706 | PASS | test_mods.py, test_inspector_parity.cjs, test_rt_callback.c, test_enginex_rmxd.c, test_rt_budget.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 707 | PASS\* | go:pkg/stagelinq, go:pkg/tracklist, go:pkg/webui, test_ui_mod.py, test_tracklist.js, test_tracklist_enginex.js | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 708 | PASS | go:cmd/enginex-installer, go:internal/datagrow, go:internal/installer/azimg, go:internal/installer/ext4, go:internal/installer/proto, go:internal/installer/proto/azupdate, go:internal/installer/proto/fastboot, go:internal/installer/proto/rockchip, go:internal/installer/proto/sparse, go:internal/installer/usb, test_data_bundle.py | - |
| 709 | PASS\* | test_ui_mod.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 710 | PASS | go:pkg/analyzer, go:pkg/bridge, go:pkg/dbhealer, go:pkg/enginedb, go:pkg/webui, test_analysis_takeover.c, test_hook_features.c, test_overview_maxima.c, test_rt_budget.c, test_rt_callback.c, test_stems_feature.c, test_stream_overview.c, test_trackgain.c, test_rootfs_overlay.sh, test_az04_hook.c, test_overview_rgb_3band.c | - |
| 711 | PASS\* | go:docs/mods/src/dual-os-switch, go:pkg/mods, go:pkg/webui, test_mods.py, test_inspector_parity.cjs, test_rkb_switch.sh | + deck step (recorded when the row shipped; not repeated in this release); test_mods_chroot.sh: needs an unpacked rootfs and the built Mod packages; not rerun on the final tree |
| 712 | PASS\* | go:pkg/providers, go:pkg/webui, test_spotify_review.py, test_ui_mod_bh2.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 713 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 714 | PASS\* | go:pkg/enginedb, go:pkg/prolink, go:pkg/webui, test_ui_mod.py, test_ui_mod_issue485.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 715 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 716 | PASS\* | go:pkg/webui, test_ui_perf.py, test_settings_copy_ui.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 717 | PASS | test_boot_anim.py, test_data_bundle.py, test_site_redesign.py, test_ui_mod.py, test_splash_tool.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 718 | PASS | go:pkg/enginedb | - |
| 719 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/rbstate, go:pkg/webui | - |
| 720 | PASS | go:internal/cli, go:pkg/webui, test_ui_mod.py, test_instant_double.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 721 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 722 | PASS | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 723 | PASS | go:pkg/webui, test_ui_mod.py | gate (5.4.0.5) |
| 724 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 725 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 726 | PASS\* | test_color_fx_hook.c, test_color_fx_new.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 727 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_color_fx_new.c | + deck step (recorded when the row shipped; not repeated in this release); test_colorfx_native.c: driver of a real-Engine sandbox; not rerun on the final tree |
| 728 | PASS | test_ui_perf.py, test_ui_mod.py | - |
| 729 | PASS | test_ui_mod.py | - |
| 730 | PASS | test_data_bundle.py, test_splash_tool.py, test_boot_anim.py, test_bootvid_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 731 | PASS | test_data_bundle.py | gate (5.4.0.5) |
| 732 | PASS | go:internal/installer/ext4, test_data_bundle.py | - |
| 733 | PASS | go:internal/installer/ext4 | - |
| 734 | PASS | test_data_bundle.py | - |
| 735 | PASS | test_data_bundle.py | - |
| 736 | PASS | test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 737 | PASS | test_data_bundle.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 738 | PASS | go:pkg/webui, test_data_bundle.py | - |
| 739 | PASS | go:pkg/webui | - |
| 740 | PASS | test_ui_mod.py, test_rootfs_overlay.sh | - |
| 741 | PASS | test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 742 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree; jog-scratch-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 743 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); jog-scratch-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 744 | PASS | go:pkg/bridge | + deck step (recorded when the row shipped; not repeated in this release) |
| 745 | PASS | test_ui_mod.py | - |
| 746 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 747 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 748 | PASS\* | go:pkg/webui, test_az01_packer.py | test_gen1_ssh_password.sh: needs an unpacked release image; not rerun on the final tree |
| 749 | PASS\* | test_data_bundle.py, test_sclive4_bootstrap.sh | + deck step (recorded when the row shipped; not repeated in this release); test_gen2_ssh_hostkey.sh: needs an unpacked stock image; not rerun on the final tree |
| 750 | PASS | go:pkg/bridge, test_rekordbox_stage.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 751 | PASS | test_az01_packer.py, test_data_bundle.py | - |
| 752 | PASS | test_gen2_img.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 753 | PASS | go:pkg/webui | - |
| 754 | PASS\* | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree; jog-scratch-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 755 | PASS\* | go:pkg/webui, test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release); crash-log-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 756 | PASS\* | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); log-copy-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 757 | PASS\* | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release); pid1-stop-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 758 | PASS | test_64bit_board_lists.py, test_gen2_gate_guards.py, test_hook_feature_coverage.py, upgrade gates (7 gates), test_az04_hook.c | gate (5.4.0.5); + deck step (recorded when the row shipped; not repeated in this release) |
| 759 | PASS\* | test_ui_mod.py | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 760 | PASS\* | go:pkg/webui, test_ui_mod.py | doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 761 | PASS | test_hook_feature_coverage.py, test_az04_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 762 | PASS | test_64bit_board_lists.py, test_az04_hook.c | - |
| 763 | PASS | test_boot_anim.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 764 | PASS\* | go:internal/cli, go:pkg/webui, upgrade gates (7 gates) | + deck step (recorded when the row shipped; not repeated in this release); prolink-stop-replay.sh: not part of suites.py; not rerun on the final tree |
| 765 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 766 | PASS | test_ui_mod.py | - |
| 767 | PASS\* | test_lang_switch_compare.py, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 768 | PASS | go:pkg/bridge, go:pkg/enginedb, go:pkg/rekordbox, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 769 | PASS | test_rekordbox_stage.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 770 | PASS\* | test_flanger_scope.c, test_pioneer_selector.c, test_rt_callback.c | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 771 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 772 | PASS | go:docs/mods/src/usb-4ch-mixer | + deck step (recorded when the row shipped; not repeated in this release) |
| 773 | PASS | go:pkg/mods | + deck step (recorded when the row shipped; not repeated in this release) |
| 774 | PASS | go:pkg/mods | + deck step (recorded when the row shipped; not repeated in this release) |
| 775 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 776 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 777 | PASS | go:pkg/analyzer, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 778 | PASS | go:pkg/webui | - |
| 779 | PASS | go:pkg/analyzer, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 780 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 781 | PASS\* | test_reverb_time.c, test_stems_feature.c, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release); test_reverb_beatfx_540.c: driver of a real-Engine sandbox; not rerun on the final tree; test_reverb_beatfx_sandbox.sh: real-Engine sandbox; not rerun on the final tree |
| 782 | PASS\* | test_flanger_scope.c, test_px_phase_bands.c | + deck step (recorded when the row shipped; not repeated in this release); test_fx_selector.sh: its programs are in c-tests.txt one by one; not rerun on the final tree |
| 783 | PASS | go:pkg/offsetengine, go:pkg/prolink, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 784 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 785 | PASS | test_rt_budget.c, test_rt_callback.c, test_hook_features.c, test_mixstream_hook.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 786 | PASS\* | go:pkg/webui, test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release); fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 787 | PASS | go:pkg/analyzer, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 788 | PASS | go:internal/cli, go:pkg/enginedb, go:pkg/offsetengine, go:pkg/providers, go:pkg/traktor, go:pkg/webui, test_rootfs_overlay.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 789 | PASS | go:cmd/enginex-relay, go:internal/stems, go:internal/stemsproc, go:pkg/webui, test_stems_deck_list_qml.py, test_quality507.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 790 | PASS | test_stems_manager_qml.py, test_stems_prepare507_qml.py, test_stems_reanalyze_qml.py, release-workflow step 2 suites (all units) | + deck step (recorded when the row shipped; not repeated in this release) |
| 791 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 792 | PASS | go:pkg/webui, test_ui_mod.py, test_rest_hidden_waveforms.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 793 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 794 | PASS | go:cmd/enginex-installer | - |
| 795 | PASS | go:pkg/webui, test_ui_mod_issue513.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 796 | PASS | go:pkg/webui, test_mic_fx_hook.c, test_rt_budget.c, test_rt_callback.c, test_output_eq_mic_fx.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 797 | PASS | go:pkg/webui, test_output_eq_mic_fx.c, test_sclive_aux.c, test_mic_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 798 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 799 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 800 | PASS | test_ui_mod.py | - |
| 801 | PASS | test_pioneer_selector.c, test_px_off_golden.c, test_px_phase_bands.c | - |
| 802 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 803 | PASS | test_ui_mod_issue485.py, test_ui_mod_issue314.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 804 | PASS | go:pkg/enginedb, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 805 | PASS | test_ui_mod_issue513.py | - |
| 806 | PASS | test_ui_mod_issue513.py | - |
| 807 | PASS | test_ui_mod_issue513.py | - |
| 808 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 809 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 810 | PASS | go:internal/stems, go:pkg/webui | - |
| 811 | PASS | test_az01_packer.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 812 | PASS | test_az01_packer.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 813 | PASS | test_data_bundle.py | - |
| 814 | PASS | test_az04_hook.c, test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 815 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 816 | PASS | go:pkg/enginedb | - |
| 817 | PASS | go:pkg/enginedb | - |
| 818 | PASS | go:pkg/enginedb, go:pkg/webui | - |
| 819 | PASS | go:pkg/webui | - |
| 820 | PASS | go:pkg/enginedb | - |
| 821 | PASS | go:pkg/providers | + deck step (recorded when the row shipped; not repeated in this release) |
| 822 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 823 | PASS | go:pkg/webui | - |
| 824 | PASS | go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 825 | PASS | go:pkg/deemixclient | - |
| 826 | PASS | go:internal/cli, go:pkg/deemixclient | + deck step (recorded when the row shipped; not repeated in this release) |
| 827 | PASS | go:pkg/deemixclient | + deck step (recorded when the row shipped; not repeated in this release) |
| 828 | PASS | go:pkg/webui | - |
| 829 | PASS | go:pkg/webui | - |
| 830 | PASS | go:pkg/webui | - |
| 831 | PASS | go:pkg/webui | - |
| 832 | PASS | go:pkg/webui | - |
| 833 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 834 | PASS | go:docs/mods/src/dmx-studio | - |
| 835 | PASS | go:pkg/mods, test_mods.py | - |
| 836 | PASS | go:pkg/webui | - |
| 837 | PASS | go:pkg/webui | - |
| 838 | PASS | go:docs/mods/src/dmx-studio | - |
| 839 | PASS | go:docs/mods/src/dmx-studio, go:pkg/webui | - |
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
| 852 | PASS | go:pkg/webui, test_ui_mod.py, test_az04_hook.c | - |
| 853 | PASS\* | test_ui_mod.py | gate (5.4.0.5); doc-shots.sh: not part of suites.py; not rerun on the final tree |
| 854 | PASS | test_ui_mod.py | - |
| 855 | PASS | test_ui_mod.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 856 | PASS | test_boot_anim.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 857 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 858 | PASS | test_engine_choice.py, test_quality507.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 859 | PASS\* | test_ui_monkey.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 860 | PASS | test_ui_monkey.py | - |
| 861 | PASS | test_ui_monkey.py | - |
| 862 | PASS | test_ui_monkey.py | - |
| 863 | PASS\* | test_ui_monkey.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 864 | PASS | test_deck_root.py, test_gen2_gate_guards.py, upgrade gates (7 gates) | - |
| 865 | PASS\* | go:pkg/webui, test_auto_tracklist_qml.py | auto-tracklist-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 866 | PASS | go:pkg/dbhealer | - |
| 867 | PASS | test_suites.py | - |
| 868 | PASS | go:pkg/webui, test_ui_mod_issue513.py, tidal-stems-sandbox.sh | gate (5.4.0.5) |
| 869 | PASS | tidal-stems-sandbox.sh | - |
| 870 | PASS | go:pkg/webui, test_ui_mod_issue513.py | gate (5.4.0.5) |
| 871 | PASS | test_ui_mod_issue513.py | gate (5.4.0.5) |
| 872 | PASS | test_ui_mod_issue513.py, tidal-stems-sandbox.sh | gate (5.4.0.5) |
| 873 | PASS | go:pkg/webui | - |
| 874 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 875 | PASS | go:pkg/webui, test_ui_mod_issue513.py | - |
| 876 | PASS | go:pkg/webui | - |
| 877 | PASS | test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 878 | PASS | go:pkg/mods | - |
| 879 | PASS | go:pkg/mods | - |
| 880 | PASS\* | test_dvs_scratch_site.py, test_ui_mod.py, test_dvs_motion.c, test_dvs_route.c, test_rt_budget.c, test_rt_callback.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 881 | PASS\* | test_dvs_motion.c, test_dvs_route.c, test_dvs_rt.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 882 | PASS | test_dvsd.c, test_dvs_route.c | - |
| 883 | PASS\* | test_dvsd.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 884 | PASS | go:pkg/webui, test_ui_mod.py, tidal-stems-sandbox.sh | gate (5.4.0.5) |
| 885 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 886 | PASS | go:pkg/webui, test_ui_mod.py, test_library_analyze.c | - |
| 887 | PASS | go:pkg/webui | - |
| 888 | PASS | go:pkg/dbhealer | - |
| 889 | PASS | test_fx_ramp_layout.py, test_dsp_smooth.c, test_fx_ramp_owner.c, test_rt_callback.c | gate (5.4.0.5) |
| 890 | PASS | go:pkg/webui | - |
| 891 | PASS | test_ui_mod.py | - |
| 892 | PASS | go:pkg/webui, test_ui_mod.py, test_rootfs_overlay.sh | - |
| 893 | PASS | go:pkg/dbhealer | - |
| 894 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 895 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 896 | PASS | go:pkg/analyzer, go:pkg/webui | - |
| 897 | PASS | go:pkg/dbhealer | - |
| 898 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 899 | PASS | go:pkg/analyzer, go:pkg/webui | - |
| 900 | PASS | go:pkg/webui, test_shadow_analysis.c, test_stems_feature.c | - |
| 901 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 902 | PASS | go:pkg/webui | - |
| 903 | PASS | test_ui_mod.py | - |
| 904 | PASS | go:pkg/webui, test_ui_mod.py, test_shadow_line.c, test_shadow_position_follow.c, test_stems_feature.c | - |
| 905 | PASS | go:pkg/webui | - |
| 906 | PASS | test_boot_safety.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 907 | PASS | go:pkg/webui, test_ui_mod_issue514.py | + deck step (recorded when the row shipped; not repeated in this release) |
| 908 | PASS | go:pkg/bridge, go:pkg/webui, test_az04_hook.c, test_stems_feature.c | - |
| 909 | PASS | go:pkg/webui | - |
| 910 | PASS | go:pkg/bridge, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 911 | PASS | test_check_link_ondemand.py, test_ui_mod.py | - |
| 912 | PASS | test_ui_mod.py | - |
| 913 | PASS | go:pkg/bridge, go:pkg/webui, test_az04_hook.c, test_stems_feature.c | - |
| 914 | PASS | test_az04_hook.c | - |
| 915 | PASS | test_integrate.sh | - |
| 916 | PASS | go:pkg/bridge | - |
| 917 | PASS | go:pkg/bridge | - |
| 918 | PASS | go:pkg/bridge, go:pkg/webui | - |
| 919 | PASS | go:pkg/bridge | - |
| 920 | PASS | go:pkg/webui | - |
| 921 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 922 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | gate (5.4.0.5) |
| 923 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 924 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 925 | PASS | go:pkg/webui | gate (5.4.0.5) |
| 926 | PASS | go:internal/cli, test_az04_hook.c, test_stems_folder_row.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 927 | PASS | test_az04_hook.c | - |
| 928 | PASS | upgrade gates (7 gates) | - |
| 929 | CHECK | - | - |
| 930 | PASS | upgrade gates (7 gates), test_stems_feature.c | + deck step (recorded when the row shipped; not repeated in this release) |
| 931 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 932 | PASS | go:pkg/webui | - |
| 933 | PASS\* | go:pkg/webui, test_preview_button.py | + deck step (recorded when the row shipped; not repeated in this release); preview-sound-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 934 | PASS | test_edisksd_hook.c | - |
| 935 | PASS | go:pkg/bridge, go:pkg/rekordbox | + deck step (recorded when the row shipped; not repeated in this release) |
| 936 | PASS | go:pkg/bridge | - |
| 937 | PASS | go:pkg/bridge | - |
| 938 | PASS | go:pkg/webui, test_az04_hook.c, test_stems_feature.c | - |
| 939 | PASS | go:pkg/webui, test_az04_hook.c, test_stems_feature.c | - |
| 940 | PASS | test_integrate.sh | - |
| 941 | PASS | go:pkg/bridge | - |
| 942 | PASS | go:pkg/bridge | - |
| 943 | PASS | go:pkg/bridge | - |
| 944 | PASS | go:pkg/bridge | - |
| 945 | PASS | go:pkg/bridge | - |
| 946 | PASS | go:pkg/bridge | - |
| 947 | PASS | go:pkg/bridge | - |
| 948 | PASS | go:pkg/bridge, go:pkg/webui | - |
| 949 | PASS | go:pkg/webui | - |
| 950 | PASS | test_preview_button.py | - |
| 951 | PASS | go:pkg/webui, test_preview_button.py | - |
| 952 | PASS | test_ui_mod.py | - |
| 953 | PASS | go:internal/shadowmount, go:pkg/bridge, go:pkg/webui, test_ui_mod.py | - |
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
| 972 | PASS | go:pkg/webui, test_ui_mod_old_numbers.py, tidal-stems-sandbox.sh | - |
| 973 | PASS | go:pkg/webui, tidal-stems-sandbox.sh | - |
| 974 | PASS\* | test_ui_perf.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 975 | PASS\* | test_browse_storm.py | browse-storm-short.sh: not part of suites.py; not rerun on the final tree |
| 976 | CHECK | - | - |
| 977 | PASS | test_list_row_cost.py | - |
| 978 | PASS | test_browser_lifetimes.py | - |
| 979 | PASS | go:pkg/webui | - |
| 980 | PASS\* | go:pkg/webui, test_ui_mod.py, test_rt_budget.c, test_rt_callback.c, test_stem_fx.c, test_stem_fx_hook.c | + deck step (recorded when the row shipped; not repeated in this release); stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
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
| 995 | PASS\* | go:pkg/webui | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 996 | PASS\* | go:pkg/webui, test_ui_perf.py | ui-monkey.sh: not part of suites.py; not rerun on the final tree |
| 997 | PASS | go:pkg/webui | - |
| 998 | PASS | go:pkg/webui | - |
| 999 | PASS | go:pkg/providers | - |
| 1000 | PASS\* | test_live_stems.c, test_live_stems_hook.c, test_rt_callback.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1001 | PASS | go:pkg/webui | - |
| 1002 | PASS | go:internal/deemixd, go:pkg/webui | + deck step (recorded when the row shipped; not repeated in this release) |
| 1003 | PASS | go:pkg/webui, test_row_art.py | - |
| 1004 | PASS | test_list_row_cost.py | - |
| 1005 | PASS\* | test_bt_out.c, test_rt_callback.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1006 | PASS | test_perf_optimizations.c | - |
| 1007 | PASS | test_ui_mod.py | - |
| 1008 | PASS\* | test_dvs_decoder.c, test_dvs_start.c, test_dvsd.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1009 | PASS | go:pkg/enginedb, go:pkg/traktor, go:pkg/webui | - |
| 1010 | PASS | go:pkg/webui | - |
| 1011 | PASS\* | test_panel_identity.py, test_ui_mod.py | fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1012 | PASS | panel-sweep.sh | - |
| 1013 | PASS\* | test_live_stems_hook.c, test_stem_fx_hook.c | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release); stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1014 | PASS | go:pkg/deemixclient, tidal-stems-sandbox.sh | + deck step (recorded when the row shipped; not repeated in this release) |
| 1015 | PASS | go:pkg/webui, test_ui_mod_issue513.py, test_stems_deck_list_qml.py, tidal-stems-sandbox.sh | - |
| 1016 | PASS | tidal-stems-sandbox.sh | - |
| 1017 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_mixer_inputs.c | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1018 | PASS | test_launcher_certificates.py | - |
| 1019 | PASS\* | test_rt_budget.c, test_rt_callback.c, test_mixer_inputs.c | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1020 | PASS\* | go:pkg/webui, test_mixer_inputs.c, test_dvsd.c | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1021 | PASS | test_dsp_smooth.c, test_mixer_inputs.c | - |
| 1022 | PASS\* | test_mixer_inputs.c | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release); dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1023 | PASS | test_mixer_inputs.c | - |
| 1024 | PASS | go:pkg/webui, test_mixer_inputs.c, test_dvsd.c | - |
| 1025 | PASS\* | test_rt_callback.c, test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1026 | PASS\* | test_stem_fx_hook.c, test_live_stems_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1027 | PASS | test_edisksd_hook.c | - |
| 1028 | PASS | go:pkg/webui, test_ui_mod_issue485.py | - |
| 1029 | PASS | go:pkg/webui, test_boot_anim.py, test_bootvid_hook.c | - |
| 1030 | PASS | go:pkg/webui | - |
| 1031 | PASS | go:pkg/webui | - |
| 1032 | PASS | go:pkg/webui | - |
| 1033 | PASS | test_source_bank_recall.py | - |
| 1034 | PASS | test_comment_column.py, test_dual_column.py | - |
| 1035 | PASS | go:pkg/webui, test_ui_mod.py, test_dsp_smooth.c, test_src_mode.c, test_stems_feature.c | - |
| 1036 | PASS\* | go:pkg/webui, test_ui_mod.py, test_dvs_motion.c, test_dvs_route.c, test_dvs_rt.c | dvs-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1037 | PASS | test_mic_live.c | - |
| 1038 | PASS | test_mods_hide_screens.py | - |
| 1039 | PASS\* | test_stem_fx_hook.c | stem-fx-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1040 | PASS | test_live_stems_hook.c, test_stem_fx_hook.c | - |
| 1041 | PASS\* | go:pkg/webui | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release); power-off-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1042 | PASS | go:pkg/bridge | - |
| 1043 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 1044 | PASS | go:pkg/webui | - |
| 1045 | PASS | go:pkg/providers | - |
| 1046 | PASS\* | test_ui_mod.py | fx-led-sandbox.sh: not part of suites.py; not rerun on the final tree |
| 1047 | PASS | go:pkg/deemixclient, go:pkg/providers | - |
| 1048 | PASS | go:pkg/webui | - |
| 1049 | PASS | test_ui_mod.py | - |
| 1050 | PASS | go:pkg/webui, test_fx_ms_ui.py | - |
| 1051 | PASS | test_ui_mod.py | - |
| 1052 | PASS | go:pkg/webui | - |
| 1053 | PASS | test_ui_perf.py | - |
| 1054 | PASS | go:pkg/bridge, go:pkg/compat | - |
| 1055 | PASS | test_stems_feature.c | - |
| 1056 | PASS | go:pkg/webui | - |
| 1057 | PASS | go:pkg/webui | - |
| 1058 | PASS | test_analysis_takeover.c | - |
| 1059 | PASS | test_ui_mod.py | - |
| 1060 | PASS | test_ui_mod.py | - |
| 1061 | PASS | test_ui_mod.py | - |
| 1062 | PASS | test_ui_perf.py | - |
| 1063 | PASS | go:pkg/bridge | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release) |
| 1064 | PASS | go:pkg/webui | - |
| 1065 | PASS | test_layout_notes.py | - |
| 1066 | PASS | go:pkg/bridge | real-deck step OWED (row new or changed in 5.4.0.5; no deck run in this release) |
| 1067 | PASS | go:pkg/providers | - |
| 1068 | PASS | test_ui_mod.py | - |
| 1069 | PASS | go:pkg/webui, test_ui_mod.py | - |
| 1070 | PASS | go:pkg/webui | - |
| 1071 | PASS | test_ui_mod.py | - |

## 7. Re-release `v5.4.0.5-r2`

- **Published**: 2026-12-24 08:08 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r2>, titled "EngineX OS 5.4.0.5 r2", Latest; tag `v5.4.0.5-r2` = commit `8e67e66246e5ca03af59c3e5dea978d7dcbd18d6`. All 23 files match the signed list by their digests; the list and its signature, downloaded again, equal the built ones; the signature verifies for the tag `v5.4.0.5-r2` and is refused for another one. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest.
- **Why**: what users reported in the first hours of 5.4.0.5 (2026-12-23, 14:03 UTC on), what we found ourselves while it was new, and the maintainer's word: all open reports that can be fixed and proven go in, the start gets faster on every model, and the start-up screen of the second generation starts with our first moment of control. DVS as three owners described it (`#333`, `#506`, `#537`), USB drives that came ten seconds late because of a question outside the screen (`#466`), Track Gain on Load that did nothing for streamed tracks (`#470`), the Stems Manager (`#538`), tiles of Mods (`#534`), a new Web Console. On 2026-12-24 the maintainer reported two synced decks a few milliseconds apart: an old bug of the official software (5.0.3, 5.0.4, 5.3.0 and 5.4.0 have it, measured), repaired for all models before the final build (`#543`, row 1143, `docs/OFFICIAL-BUGS.md`), and the loudest hits missing in the large waveform (row 1144).
- **Release tag**: `v5.4.0.5-r2` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` sees `v5.4.0.5-r2` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `8e67e66246e5ca03af59c3e5dea978d7dcbd18d6`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r2` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5`, tag commit and images as published on 2026-12-23 (the lab keeps them under `release-5.4.0.5/`; the public files of `v5.4.0.5` are the r2 set since the clobber).
- **Not in r2**: `#544` the sound of the official 5.4.0 (being measured for all models), the shadow of a song that nobody has analysed yet (15 to 30 s of "Waiting for source analysis"), `#539` the players as a sound card of a computer (looked at after this release), `#517` Automix (waits for its author), key lock and slip while a record drives a deck (`#506`: measured, not yet proven under a hand).

### 7.1 Scope

Rows marked "r2:" in section 1, checklist rows 1073 to 1144.

### 7.2 Verification

- **Every part has been read by a second person** who had not written it, with a bench of their own; what they found went in with a test that fails without it: DVS (a deck that stayed dead after a layer change with a hand on the platter; a skip between two scratches), the read-only question (its label read a file a real unit does not let it read; two drives at once; one plug asked twice), the new Web Console, Track Gain on streamed tracks, the steady tempo, the analysed mark, the start-up screen (a crash loop with a Mod that ended in a dark unit; a false "Last crash"), the microphones, the quicker start.
- **A real unit before the release**: an SC LIVE 4, two test builds (`test-475-1`, `test-475-2`, handed out on 2026-12-23 at 23:22 UTC, no answer yet), see 7.5.
- **Complete x86 suites** on GitHub for every state that was pushed (six parts); ARM, stock Engine and page suites on two ARM hosts: x86 (GitHub, `366c2f142`, the build commit plus documents): 317 units, 6,739 tests, no new failure (one timing test of `pkg/bridge` failed beside others and passed by itself). ARM (the build commit): 310 units, 2,446 tests; three timing tests (`test_clip_clock`, `test_console_parity`, `test_twin_scoped_kill`) failed beside others on a busy host and passed by themselves; `test_checklist_citations` found a wrong file name in row 1143, corrected in the documents' commit. Stems, EQ knobs, Headphone Gain and Stems FX together in the real SC LIVE 4 and PRIME 4 G2 software: 291 checks passed; two that count untouched places in Engine expected nine and found seven, because Stems FX pads keep two of them by design (the bench's fault, corrected for the next version).
- **DVS**: the real PRIME 4, PRIME 4+, PRIME 4 G2 and SC LIVE 4 software with computed records on their own inputs. A record at 0, +4 and -2.5 % reads +0.01 to +0.02, +4.01 and -2.50 %; no stop of the waveforms in 60 s on PRIME 4+ (four before).
- **Read-only question**: two linked real SC5000 Engines on panels that stand on their side, a finger on the screen: 11 faults before, none now; not one byte of a drive used read-only changed.
- **Start speed**, real Engines, seconds until Engine takes a command, official / 5.4.0.5 r2 without / with it: SC5000 3.46 / 4.04 / 3.40, PRIME 4 8.99 / 9.83 / 3.83, SC LIVE 4 4.01 / 4.80 / 3.89, PRIME 4 G2 4.17 / 4.53 / 3.76. The recorder's sound input still starts 5.01 s after the output.
- **Buttons and settings**: every control of the panel and every setting, one after the other, through the models' own controller files in the real software of 15 models: nothing reached a panel that the official software does not send.
- **Layer switch** on SC5000, processor time per switch, ours / official: 26 and 17 / 62 and 44 thousandths of a second with two decks shown, 9 to 13 / 41 to 89 with four.
- **Headphone Gain** (`#540`): measured at the sound card of all ten models: the headphones follow the setting to 0.12 dB, the other outputs stay within 0.11 dB. A second person compared 6,000 random scenes with the setting off bit by bit, and 6,072 settings lines between the sound part and the service.
- **Stems on the EQ knobs, "Only this part"** (`#541`): 80 of 80 turns on each of PRIME 4, SC LIVE 4, PRIME 4 G2 and SYSTEM ONE; 96 of 96 with a song loaded from a slow drive while a knob stood past 12 o'clock.
- **SYNC** (`#543`): the same song on both decks, cross-correlation of the recorded outputs. Repaired: 569 of 569 moves of the leading deck and 704 of 704 presses of SYNC within 0.5 ms on SC5000, SC6000, Mixstream Pro, SC LIVE 4 and PRIME 4 G2; official: 83 of 112 and 190 of 204. Two linked SC5000 (`8e67e6624` on both, 1:53 of play, 18 moves of the leading player): all 28 readings within 0.19 ms; official software on both: 9.1 to 9.4 ms late after each of six beat jumps, 7.4 after each of three hot cues, up to 7.4 in a loop. Different versions on the two: the leading player decides (r2 leads: all within 0.34 ms; the official software leads: 8.9 to 9.3 ms after each beat jump), so a mixed pair is never worse than the official one. In plain play two linked players stay within half a millisecond in the official software and in ours, also with one sound card 50 ppm fast.
- **Waveforms and grids of two linked players**: 14 kinds of songs, new and loaded again, block by block the same; both grids on the kicks as they are drawn (`check_shadow_waves.py`).
- **Start-up screen**: 113 starts in a row under the units' own systemd on a real display device, 30 of them right after a pulled plug, and 28 with a systemd frozen for up to 3 s: every one ended with a picture from our Engine, none powered the unit off.

### 7.3 Upgrade gates (`v5.4.0.5` images -> `v5.4.0.5-r2`)

Old images: the public `v5.4.0.5` assets of 2026-12-23; `GATE_RELEASE_TAG=v5.4.0.5-r2`, `GATE_DEEMIXD_LAZY=1`. New images: the published set. Engine edits per model as in 5.4.0.5: 24 on the players, 34 on PRIME 4, 36 on SC LIVE 4 and PRIME 4+, 28 on PRIME 4 G2 and SYSTEM ONE, sound guards 21 (read from the gates below); the sync repair is not one of the counted edits.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 340 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 355 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 34 / 21 | 5 / 5 | 400 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 421 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 410 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 421 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 368 s |

### 7.4 Artifacts SHA-256 (`v5.4.0.5-r2`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `a262db6ebc56f440aa0db8a2359fdf410d3f046c8e697cb2e305853f4f039b55` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `be116f044e9bc315c0ad819ecaa1b36a6d9bd3ed25fb7dbd2a7a323ed28b0abf` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `f6846cd7c8a3f6b0211a8cf3da99b3d497ad3ce210870f211231dc4e0d008f28` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `a262db6ebc56f440aa0db8a2359fdf410d3f046c8e697cb2e305853f4f039b55` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `a262db6ebc56f440aa0db8a2359fdf410d3f046c8e697cb2e305853f4f039b55` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `9dfec58c29a36b46085d6d1c1f231a08d1ef80a64214456d6f038e00fdb4b527` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `6e587a5975ea24beaa790d2afa76827c828691b720bda6d771877828eb27f0a1` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `6197edc5e14b65d224f7a6f5e007951ad2c816523cce6af73276a43f5df4c762` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `9ba979ade8ff905ea467d5537dc59e6791ef96e7272896ea2d54c101a83a9dad` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `6197edc5e14b65d224f7a6f5e007951ad2c816523cce6af73276a43f5df4c762` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `6197edc5e14b65d224f7a6f5e007951ad2c816523cce6af73276a43f5df4c762` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `3f2a02550895b614cbdf0549b15fa114b208a1c1ea786f50686909b5953b0c05` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `3f2a02550895b614cbdf0549b15fa114b208a1c1ea786f50686909b5953b0c05` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `f4d9d8ef46363638a07a3d14870b743b2e54b20364c55f819c0302ed31a8fc79` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `24efa0c3726ac1da62884750c9252ea9696a97ebf4219819f4459101deca562e` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `3f60b6e12497c405883b140cf6b9db079a3f0c4a6d0340dfbacc09462a97f7a5` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `b2c524a04296adc7abcaa9f863c3cf19d401d8e152bef6b74204bfd9963f090a` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `934fb339a2626b1b348dc86d3117e2ddf465cdb3d1ad01cef2e92baf5c20c434` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `1113e99aa54d483a20abb5abae69c50b1fef3175872da31861373edff228fc9f` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `a01dd59b33f64c1b66d7476edd4a56a4f6306a389d87868004ddee36d4d59c6c` |
| `RELEASE-TAG.txt` | `595eb95f8c0ccff96db5879d3b66e192d28576d0386708dd03066f67a2dc4f23` |

### 7.5 Real-deck impact and regression checklist walk

One real unit has run a state of r2 before its release: an SC LIVE 4 with the test build `test-475-1` (`#475`, commit `92166c958`: r2 as of 2026-12-23 20:51 UTC with the quicker start and the new start-up screen). From the power button, read from its owner's films: the official logo at 2.3 s, our picture at 14.5 s, the first page at 34.1 s with the film off and at 38.3 s with it on (5.4.0.5, film off: 36.5 and 40.8 s); upright, no black moment. The film cost 3.4 to 3.9 s there. Since then it writes only what changes on the panel and fewer pictures (195 whole pictures instead of 461 until the decks are ready); `test-475-2` has it, and its owner had not answered when r2 was published, so what it still costs on a unit is not measured. Everything else of r2 has not been on a unit, and the release notes say so. Owed, each row's own deck step: rows 1073 to 1144; first of all the question of row 1119 on any unit whose panel stands on its side, the waveforms with DVS on a real PRIME 4+ or PRIME 4 (row 1114), and the start of a second-generation unit (rows 1122 to 1129 and 1132 to 1135). Reports on 5.4.0.5 so far: a PRIME 4 G2 (`#536`), two SC5000M (`#466`), one of them with 48 kHz Direct (`#464`: S/PDIF locks at 48 kHz, no glitch; row 1035 confirmed), DVS on a PRIME 4+ with one and two decks (`#333`).

Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above. The deck's own steps are owed, there is no unit to run them on; the release notes say what no real unit has shown. First on the list: row 1143 (the same song on both decks, SYNC, jumps on the leading deck: never hollow).

### 7.6 Issues

At the release nothing was closed. `#543` (SYNC) and `#544` (the sound at a changed tempo) are our own records of official bugs, opened on 2026-12-24 with the label `official-bug`; the lasting record is `docs/OFFICIAL-BUGS.md`. `#543` was closed at 09:00 UTC with a link to this release; `#544` stays open until its repair is out. The answers to the reporters of `#333`, `#457`, `#466`, `#470`, `#475`, `#493`, `#506`, `#534`, `#537`, `#538`, `#540`, `#541` and `#542` are written and wait for the maintainer's word.

## 8. Re-release `v5.4.0.5-r3`

- **Published**: 2026-12-24 14:19 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r3>, titled "EngineX OS 5.4.0.5 r3", Latest; tag `v5.4.0.5-r3` = commit `2cffaae451284ae8cd10ae28c4f7f4355ca2f6f8`. All 23 files downloaded again or compared by their digests, the signature verified with the built-in key, a wrong tag refused. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` keeps its own files.
- **Why**: the sound. The maintainer heard that 5.4 sounds harsher than what came before it; measured with the official software of three versions, songs are not clean as soon as they do not play at their own speed, and never were (`#544`, `docs/OFFICIAL-BUGS.md` entry 3). And they tried 5.4.0.5 on a real unit: the same song on two decks, most of all after an Instant Double, sounded like a flanger turned all the way up, also with the official 5.3, not with 5.0.4 (`#543`, `#544`, entry 4). The maintainer's word: repair all of it, on every model, with a setting to compare. With it go the picture of a new song on a linked player, two wishes about Stems (`#545`, `#546`), and a fault of ours that cost a DJ the Stems of 235 songs (`#549`).
- **Release tag**: `v5.4.0.5-r3` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `v5.4.0.5-r2` sees `v5.4.0.5-r3` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `2cffaae451284ae8cd10ae28c4f7f4355ca2f6f8`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r3` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r2`, tag commit `8e67e66246e5ca03af59c3e5dea978d7dcbd18d6` and its images as published on 2026-12-24.
- **Not in r3**: `#539` the players as a sound card of a computer (dropped by the maintainer: too complicated), `#547` microphone effects on PRIME 4 G2 and SYSTEM ONE, `#548` several computers that make Stems at once, `#517` Automix (its author sent the new version while r3 was being tested), key lock and slip while a record drives a deck (`#506`).

### 8.1 Scope

Rows marked "r3:" in section 1, checklist rows 1145 to 1164.

### 8.2 Verification

- **Every repair has been read by a second reader** who had not written it, with a bench of their own; what they found went in with a test that fails without it. Sound: Engine's block read says "yes" to a piece of a song that is not there, and reads behind a short one (now one frame at a time, as Engine does); a first repair for Key Lock that chose the block lengths itself made two decks with the same song wander against each other (thrown away; the present one leaves the lengths to Engine); the audio test found a copy that was too large; the guard never stepped down when only decks with Key Lock played. The same song on two decks: only the very first start after a load was on the grid (the stretcher was asked for its first length before it had begun anew, and answers 0 then), high notes trembled while the tempo moved, and the players' resampler was brought to its place with buffers of Engine that hold 32 samples, 157 were written: Engine crashed at the third start, in the real Engine only, because the test had given it larger ones. The first candidate (`89f5e661b`, images built, four gates run) was given up for one more: +6.0 dB on the average, but on SC5000 and SC6000 the second deck went one sample beside the first every 2.46 s and came back within 0.2 s (row 1164); an average hides that, the recording second by second showed it. Linked players: a song whose length changed with its analysis had no lane at all, and a song replaced on the drive under the same name showed the old picture. Stems: a unit switched off at the very moment a song was finished had neither the new nor the old file (FAT32), and a removal that came late in a long queue was forgotten.
- **The sound, real official software with our hook, one steady tone, strongest false tone in dB, Stock / Clean**: Key Lock off, 15 kHz: PRIME 4 +2 % -13.8 / -101.5, SC5000 0 % -13.8 / -106.8, Mixstream Pro +2 % -13.8 / -101.4, SC LIVE 4 +2 % -13.8 / -101.3, PRIME 4 G2 +2 % -13.8 / -101.7; the tone itself -1.65 / 0.00. Key Lock on, 15 kHz at three tempos: Mixstream Pro -13.5 / -106.2, SC5000 -16.7 / -95.4.
- **Moves** (scratch, reverse, tempo, stop and start, jumps, loops down to 30 ms, Key Lock and Track Sound switched while a song plays): no click that Stock does not have. The end of a song: 1250.31 ms with both. SYNC between a deck with and one without Key Lock stands to 0.001 ms with both.
- **Cost**: four decks with their Stems and both effect units on PRIME 4, blocks of 2,666 us on the test host: Stock 738 to 745 us, Clean 742 to 780 with Key Lock off, 767 to 784 and 724 to 886 with it on; the filter for four stretched decks alone 0.12 ms. `rt-callback` and `rt-budget` alone on the host: no miss, no forbidden call, 32 and 64 bit.
- **The same song on two decks**, each recorded on its own output, how loud the two are together over one of them at 100 Hz, 1, 3, 8, 12 kHz (+6.0 is one sound twice, +3 two strangers). Official 5.4.0, Mixstream Pro, Key Lock on, +1.5 %, a minute: +6.0 +4.5 +4.2 +0.3 -0.5, at its weakest +5.9 +0.7 +0.1 -4.1 -5.7, from one fifth of a second to the next up to 4.4 dB; `v5.4.0.5-r2` +6.0 +4.7 +3.5 0.0 +5.1, at its weakest -3.1 at 8 kHz, up to 2.7 dB. With r3 +6.0 in every band at every moment: Mixstream Pro, SC5000 and SC LIVE 4, +1.5 and -6 %, and PRIME 4 G2 (64 bit), +1.5 %, after SYNC, a hot cue, a beat jump, moves of the leader's tempo; on that PRIME 4 G2 `Stock` gives +6.0 +4.5 +4.5 +5.3 +5.1, at its weakest -1.7 at 1 kHz. Key Lock off: official 3 to 5 samples apart, r3 0.00.
- **Instant Double**, SC5000 software, Key Lock and SYNC on, 0, +1.5 and -3 %, four times each: official 5.0.4 and 5.3.0 0 to 2 samples behind (one of 24 by 63), official 5.4.0 one whole sound block late in 3 of 12; at +1.5 % the treble at its weakest 16, 13 and 4 dB below one deck. r3 at +1.5 %: 4 of 4 on the same sample, +6.0 in every band; on the release commit the same with and without Key Lock, 4 of 4 each on SC5000, SC6000, PRIME 4, SC LIVE 4, PRIME 4 G2 and SYSTEM ONE; and a whole minute after a double at +1.5, +0.7, +4.1 and -3.3 % on SC5000 and PRIME 4: no sample apart in any twentieth of a second. With SYNC off a double is exactly one sample behind, official and ours.
- **A deck in SYNC does not hunt** with the nearer limit: no change of its speed in 15 seconds; two linked players, one sound card 40 millionths faster: still for ten seconds and more, then one correction of the clock, as officially. `rt-callback` with all of it, alone on the host: no miss in 8,400 blocks, slowest 0.39 of 0.67 ms (64 bit) and 0.47 ms (32 bit).
- **Linked players**, two real SC5000 Engines at a unit's speed, both screens dot by dot (`check_shadow_cover.py`): WAV, MP3, M4A and two real songs, 3-Band and RGB: 0 failures; the picture of the source 1.4 to 4 s after its load, nothing goes blank at the hand-over. The same check on r2: the lane empty for 11 s.
- **Stems and "Export Stems"** (`#545`), the real Engine from end to end on PRIME 4, SC LIVE 4 and PRIME 4 G2: made on the deck, listed, Engine's folder emptied as the computer does it, started again, listed, played, made again. The computer's sync was imitated; Engine DJ Desktop itself was not run. Our loudness data, in the folder beside it, comes through the reporter's syncs.
- GitHub's machines (x86): the complete Go, Python, C and page tests, all six parts green on this commit. An ARM machine: 193 more C programs, run with the three official Engine programs, and every Python test, on the commit right before it (this one only makes a value atomic for a test and corrects a count in a document); the two tests that were red there, that count and one that measures time on a busy machine, pass on this commit. The test of the sound thread, alone on the machine and with this commit's code, four decks, Key Lock and Stems: no block late, no forbidden call.

### 8.3 Upgrade gates (`v5.4.0.5-r2` images -> `v5.4.0.5-r3`)

All seven on one machine, one after the other. Old images: `v5.4.0.5-r2`; `GATE_RELEASE_TAG=v5.4.0.5-r3`, `GATE_DEEMIXD_LAZY=1`. New images: the published set. Engine edits per model as in r2; the sound's changes are entries of tables, not counted edits.

The gate scripts are newer than the images by one repair (`0b55f78f4`): with the first candidate two checks of JP07 failed, because Engine's screen saved the playhead in the same twentieth of a second in which the gate took its mock repository out of `settings.conf`; the save brought the line back. The gate looks again now until the line stays as it wants it.

| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 371 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 363 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 34 / 21 | 5 / 5 | 412 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 429 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 431 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 446 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 374 s |

### 8.4 Artifacts SHA-256 (`v5.4.0.5-r3`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `445ed28ff26bd62bdf8625dfa8eaca5d3cb3305d6f1b0d4d40073d58988ba02f` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `bac4eb322bb17dc33872edf2fd3f8ba8828a471265a2de0ac3c4d0b235f8bc00` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `007064fb9be6325f04e113e4fcfb50be4a9cf6ae2f884f39324ca78d76d411f3` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `445ed28ff26bd62bdf8625dfa8eaca5d3cb3305d6f1b0d4d40073d58988ba02f` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `445ed28ff26bd62bdf8625dfa8eaca5d3cb3305d6f1b0d4d40073d58988ba02f` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `41c46fa17a7fbe1910b68bebb381ab64fb0e07fa3bfa834ea90e2ff702bcc67b` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `fefe8b6c85027ff216e132113da4a2b1403dd7bec0cec7ebec18cde05a696e4a` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `2339e8276dc319b9c4565b6a0159d4a77a51d8381511d11aaa0c4927208820c7` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `7d3f89dc2aca848bff2a088d8a3dbf126a49a7567154cdf19d13eb9309a9776b` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `2339e8276dc319b9c4565b6a0159d4a77a51d8381511d11aaa0c4927208820c7` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `2339e8276dc319b9c4565b6a0159d4a77a51d8381511d11aaa0c4927208820c7` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `9ed9ea166298e830fd8c72ef585ef0210caa301e2840024e408b17e48c6f92cc` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `9ed9ea166298e830fd8c72ef585ef0210caa301e2840024e408b17e48c6f92cc` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `2318f2e82d7837ffed763d8c8e28dc874b408b6df148639d8e82813bac284fc2` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `03dca686caff74292b86a12191fd068062a23cedbf104db3fcdbba489444405d` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `9bf0c9f6bc07c57f8f63daee125ec8871aac7705e92cf6c975f573e91ed8fdf2` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `b657c2871392228d6018c72e82e3a0667beb96325526f305985557dff446eba0` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `73f5207ddc3e6b8bddb50fe9fb542e16ba46aba6ecba240df80f44528f024ed5` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `9de65a57098a21ce01f98e921983e58f28cf55d4c398a4567cd66099f45359fe` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `2c65050b580923ddb025ad0709a5aa7b46a872ccff3a3fe335e4793d58fb8bac` |
| `RELEASE-TAG.txt` | `fd4ff65949ba9db9ce14abf971d5be55f74f25f4da88b672dc53a30d68439cca` |

### 8.5 Real-deck impact and regression checklist walk

No real unit has run r3 before its release. What only one can tell: how the clean sound is heard in a room, and what the filter costs the oldest processor (calculated: at most four points of a block more; the guard steps back by itself, with one line in the log). Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: rows 1157, 1162 and 1164 (Instant Double with Key Lock at +1.5 %: no flanger), then 1145 and 1146 (a song with cymbals at +2 %, Track Sound between Clean and Stock).

### 8.6 Issues

- `#544` closed with a link to r3 (records of official bugs are closed when our repair is out); `#543` had been closed with r2.
- `#545`, `#546`, `#549`: answers written, not posted yet.
- New since r2, repaired for the version after r3: `#550` (the EQ of a song without Stems stayed cut under the next one with Stems), `#551` (`Only this part` with two knobs).

## 9. Re-release `v5.4.0.5-r4`

- **Published**: 2026-12-24 18:13 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r4>, titled "EngineX OS 5.4.0.5 r4", Latest; tag `v5.4.0.5-r4` = commit `ae29f0faa63b3cebd73ed32a659838c335a7fe1c`. All 23 assets match the build's digests, the signature verifies from a fresh download and is refused for another tag. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` and `v5.4.0.5-r3` keep their own files.
- **Why**: the maintainer tried r3 the same evening: with `Stems List` off, the rekordbox folders still began with a Stems row. That one is ours, a playlist of the drive, and only Engine's own row followed the switch. With it go the rest of the same song on two decks (`#544`: a double without SYNC was one sample behind, as officially, and r3 had said so in its notes), a tick at the start of a song with Key Lock, two wishes about Stems on the EQ knobs (`#550`, `#551`), and the first community Mod for the PRIME GO (`#517`).
- **Release tag**: `v5.4.0.5-r4` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5`, `-r2` or `-r3` sees `v5.4.0.5-r4` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `ae29f0faa63b3cebd73ed32a659838c335a7fe1c`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r4` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r3`, tag commit `2cffaae451284ae8cd10ae28c4f7f4355ca2f6f8` and its images as published on 2026-12-24.
- **Not in r4**: `#547` microphone effects on PRIME 4 G2 and SYSTEM ONE, `#548` several computers that make Stems at once, `#534` tiles for Mods, key lock and slip while a record drives a deck (`#506`).

### 9.1 Scope

Rows marked "r4:" in section 1, checklist rows 1165 to 1170, and row 1164 (a tempo that goes to and fro).

### 9.2 Verification

- **Every repair in this version was checked by a second reader** who had not written it, with a test bench of their own. They found that the first repair of the tick was good for 44 seconds only, that a page up and a playlist dragged to the top still met the hidden Stems row, and that a song loaded behind a turntable moved the turntable's EQ. All of it was repaired before this release, each with a test that fails without the repair.
- **LOAD pressed twice with SYNC off**, each deck recorded and the two added up; +6 dB is one sound twice. Real software of SC5000, SC LIVE 4 and PRIME 4 G2, at +1.5 %, plain, out of a loop, in slip and after a beat jump, with and without Key Lock: +6.0 dB at 100 Hz, 1, 3, 8 and 12 kHz, 0.00 samples apart, every time. The same on a PRIME 4 from deck 1 to 2 and 3 and from 2 to 4. The official 5.4.0 in the same test: one sample apart, +2.3 dB at 12 kHz.
- **A song from its first sample on, with Key Lock:** real SC5000 software, +1.5 %, a steady tone for 12 minutes: no tick. Reckoned with Engine's own numbers, 288 songs of 15 minutes each: no tick; the official way ticks in every one of them.
- **The Stems row:** the real PRIME 4 and PRIME 4 G2 software with a rekordbox drive, by touch and with the browse knob, the switch off, on and off again.
- **Stems on the EQ knobs** (`#551`, real PRIME 4 software, HIGH at the far right): the drums at -29.7 dB with LOW just past 12 o'clock, -8.2 dB at 90, -2.2 dB at 112, whole at 127 of 127. `#550`: the case `eqstay` on SC LIVE 4 and PRIME 4 software, and the same with channel 1 on LINE.
- **Automix DJ** (`#517`, real PRIME GO software): tempo taken over, SYNC, eight bars, no clipped sample, no more load than without it; the library read 83 s after the last deck stopped, never while one plays, and the same byte for byte afterwards. The program built from its author's source is the one in the archive.
- **r3 on a real unit**: an SC LIVE 4, 2026-12-24, 20 minutes of mixing, `audio-xruns ... xruns=0` in its log (`#470`); a PRIME GO with the arrows off (`#542`).
- Suites on the release commit: GitHub x86 6 of 6 parts; an ARM machine 323 units, 2,489 tests passed, 6 skipped, one that measures time (`test_clip_clock.py`) failed beside the others and passed three times by itself; the audio thread's test alone on the machine (`rt-callback`, 64 and 32 bit): no miss, no forbidden call.

### 9.3 Upgrade gates (`v5.4.0.5-r3` images -> `v5.4.0.5-r4`)

All seven on one machine, one after the other. Old images: `v5.4.0.5-r3`; `GATE_RELEASE_TAG=v5.4.0.5-r4`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 355 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 354 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 34 / 21 | 5 / 5 | 412 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 420 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 423 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 426 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 362 s |

### 9.4 Artifacts SHA-256 (`v5.4.0.5-r4`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `dfd09b99c830b3c5c3b80131c69f9300da15634ec816476df7c39bfcfa8f47a5` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `2d1552c280f2e33ba93fc96721a0e588d3db8a8af1d38d74347f75937bcc6d84` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `98275489c416ea4ef3c30437dc21ea965594cda903444ed1751adc9aea953d69` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `dfd09b99c830b3c5c3b80131c69f9300da15634ec816476df7c39bfcfa8f47a5` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `dfd09b99c830b3c5c3b80131c69f9300da15634ec816476df7c39bfcfa8f47a5` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `50b8f44d0d55be5457e71e04b9db1aa2e5be9b90dedcea4e1f8eaad667c1361e` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `279b93c724e2f93878f385c4d22151a79188c97efa292ec7b70e184f3c706fe3` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `3c170e212b77d5d27d4610730b40bfc06076c3c69fc7324f5c92f2b5c2b39950` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `5712619b17b1c104ba42bbacf04f0f45fe27c4e43477c0343d8de6ec9ebeef05` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `3c170e212b77d5d27d4610730b40bfc06076c3c69fc7324f5c92f2b5c2b39950` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `3c170e212b77d5d27d4610730b40bfc06076c3c69fc7324f5c92f2b5c2b39950` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `508000a622d7e15345d0db00dda07423eda4b7e2179adb392c00757ad8f58b67` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `508000a622d7e15345d0db00dda07423eda4b7e2179adb392c00757ad8f58b67` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `c2ad57e59597dcefd3c5e0feeaa93e3b34236a1be8053e8e0f47e3e18a2dde2a` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `462655704c210d235d0d07767f6fb29779fa25ec98d85d175967897a6e8cb664` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `475ce25846558a7efa29a0e5294ec78f3677941a537bf20b98ed12b9cbb4ddf1` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `1d5249234f854c2e95706f1b21d46a2b49342a5fa396962f460147594f6e52bd` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `cc6fae25f7c925a72c96984729eb4fc16908428824f2b27817c4bc97bafb651f` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `8cf334a261b53c743ed2315a45ef9d15a59946ad7314b7e63bbd9c9f582af75e` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `b9473b740eb83bf32782f6c3ba1753379b29b2e9be1ea83be04865306964ff97` |
| `RELEASE-TAG.txt` | `7e3717513acbe79ab0e4959db33d15927afd6eae2527b44ee8a92c65efc4c830` |

### 9.5 Real-deck impact and regression checklist walk

No real unit has run r4 before its release. Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: row 1167 (LOAD pressed twice with SYNC off), row 1169 (a rekordbox drive with `Stems List` off, with the knob and by touch), rows 1165 and 1166 (Stems on the EQ knobs).

### 9.6 Issues

`#517`, `#550`, `#551` answered and closed with this release. Before it, on the maintainer's word: `#470`, `#537`, `#538`, `#540`, `#541`, `#542`, `#545`, `#546`, `#549` (done in r2 and r3), and `#552`: every model has a thread in the new Discussions.

## 10. Re-release `v5.4.0.5-r5`

- **Published**: 2026-12-25 07:11:58 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r5>, titled "EngineX OS 5.4.0.5 r5", Latest; tag `v5.4.0.5-r5` = commit `a80e9f97cc2793b5d82a9755ad4a6699eb342a55`. All 23 assets have the digests of the build, the signature verifies against the built-in key and is refused for another tag, all 20 download links of the README answer 200. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` to `v5.4.0.5-r4` keep their own files.
- **Why**: what users reported after r4. The largest: a folder with 632 songs that took 110 seconds on a real PRIME 4+ (`#508`, the cause is in the official software and in the unit's kernel), a CDJ or a server that does not open without internet (`#570`, official 5.4.0), Stems of short songs made by a computer that were silent after three seconds and still counted as done (found while looking for the broken sessions of `#576`, ours), and three of the four points of a DJ with turntables (`#333`).
- **Release tag**: `v5.4.0.5-r5` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `-r2` to `-r4` sees `v5.4.0.5-r5` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `a80e9f97cc2793b5d82a9755ad4a6699eb342a55`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r5` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r4`, tag commit `ae29f0faa` and its images as published on 2026-12-24.
- **Not in r5**: Key Lock on a deck that a record drives (`#333`, `#506`: it holds the key, but the deck stands still after PLAY was pressed on and off while the record turns), `#548` several computers that make Stems at once, Stems straight from a drive that is plugged into the computer (`#576`), `#571` a unit that starts in Computer Mode, `#573` buttons for jobs, `#534` tiles for Mods.

### 10.1 Scope

Rows marked "r5:" in section 1 and checklist rows 1171 to 1195.

Not a function: SYSTEM ONE's package is 77.03 MiB unpacked, and the build stopped at 77. 8 MiB have to stay free after an installation over USB; the limit had been reckoned with 85 MiB for an image that holds 85.97 (22,007 blocks). It goes by the real number now, a test holds it to the installer's own image, and the finished packages were installed with the installer's code: 8.90 MiB stay free on SYSTEM ONE, 10 to 12 on the other seven (row 708).

### 10.2 Verification

- **Every repair in this version was read by a second reader** who had not written it. What readers and the race detector found was repaired before the release: a list of songs that would have gone on waiting after the service that made it had crashed, and a last block of Stems that could still be on its way when its session ended. Left as it is, a double fault: when a library is found damaged right after waiting edits were written into it, and the drive refuses the queue at that same moment, the older copy is restored without them (the damaged file is kept aside).
- **Folders on a large card** (`#508`): the real Engine software on a 476 GiB exFAT card that gives one piece at a time, internal memory with a unit's speed, the first opening of 632 songs, r4 / r5: PRIME 4+ 43.1 / 2.8 s, SC5000 49.1 / 3.5 s, PRIME 4 G2 50.3 / 3.2 s. The unit's kernel version (6.18.57) in a virtual machine with a card at the reporter's speed, songs opened beside Engine's own look through 1,300 folders: 124.0 / 4.4 s; the reporter had measured 110 s.
- **Without internet** (`#570`): the real software of SC6000, SC LIVE 4, PRIME 4, PRIME 4 G2 and SYSTEM ONE beside a computed CDJ-3000 and a WebDAV server, with nothing but the cable and with Wi-Fi that leads nowhere: lists and songs open, and WAV, AIFF, ALAC, AAC and Ogg play. With the software of r4 the CDJ never opened. TIDAL and Deezer say "No connection".
- **LOAD from a stick** (`#475`), the real SC LIVE 4 software, official 5.4.0 / 5.4.0.4 r4 / 5.4.0.5 / r4 / r5, from the press to a song that can be played: WAV 202 / 175 / 260 / 197 / 194 ms, MP3 of 10 MB 1017 / 1043 / 1081 / 1044 / 1024 ms, FLAC 161 / 178 / 238 / 248 / 158 ms: no version of ours slows it down.
- **Turntables** (`#333`), computed records through a modelled pickup and sound input, the real software of PRIME 4, PRIME 4+ and PRIME 4 G2: backspins over 2 to 10 turns at 2 to 15 times the speed end within 0.04 s of the record's place, up to 14 s off before; the BPM needs at most three corrections of under 0.1 after the slider stops, 23 of up to 0.7 before; the width of the waveform changes by 0.03 % at the most after that, 1.08 % in eight to ten jerks before.
- **Stems made by a computer** (`#576`), the real SC LIVE 4 software with a computer in the network: three songs of 60 s have 4.8 MB each, 0.33 MB with r4; a computer that stands still for 200 s in the middle of a song, and one that appears after 100 s: every song complete in High quality.
- GitHub's machines (x86): the complete Go, Python, C and page tests, all six parts green on this commit. An ARM machine: 325 units with 2,494 tests, among them 195 C programs built for the decks' processors and run with the three official Engine programs, and every Python test with the official screens; one timing test stumbled beside the others and passed by itself. That run was on `b13a38cca`; after it only the size check of the packages, the Stems Manager's mark for incomplete Stems and two tests changed.

### 10.3 Upgrade gates (`v5.4.0.5-r4` images -> `v5.4.0.5-r5`)

Old images: `v5.4.0.5-r4`; `GATE_RELEASE_TAG=v5.4.0.5-r5`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 350 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 350 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 34 / 21 | 5 / 5 | 400 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 418 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 417 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 429 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 386 s |

### 10.4 Artifacts SHA-256 (`v5.4.0.5-r5`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `39a71c03a0d4278d9275254eca0872542be747a008da953c5d296aa4a5bc1033` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `e42959fb29acebda50c2b4488c5495e140a79aecc1cab1377306e19590880771` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `174b54bac42e049db5ac61e10ad385bafeb2d4e97a1e26e9ccca1630c5f32c95` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `39a71c03a0d4278d9275254eca0872542be747a008da953c5d296aa4a5bc1033` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `39a71c03a0d4278d9275254eca0872542be747a008da953c5d296aa4a5bc1033` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `0e7287b3748fa62504f335006419af8fef1131db2c334867ec54f2a5147040ab` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `f7bc3eb6d8f2a4cf7d4e1f61dcf321a30dd38d1eda8ae82b4e2ab4da423e3b8e` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `0c3e8f3c7914bce310b70cf829641af791a579a3604d3f7c7894333580b87188` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `6e7489ea50f945175391836366c537373cd77e0367b19cedebd57625da04c1e8` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `0c3e8f3c7914bce310b70cf829641af791a579a3604d3f7c7894333580b87188` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `0c3e8f3c7914bce310b70cf829641af791a579a3604d3f7c7894333580b87188` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `a8bc9b55bbe2ab354e5bad21e4ed68f1cedb154833ecca0c5f56c53e736bab4f` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `a8bc9b55bbe2ab354e5bad21e4ed68f1cedb154833ecca0c5f56c53e736bab4f` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `0c98e39cc4eb928435b1615a8a25a76d3635ad5458acc59b5aea09dd25794dd9` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `f057c2416c922aba87917fc848892eaab6894b810be9b77f327dfc9885e6dc57` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `97d22bed8c085d9be43634083cfaa12132bfe51235a623ee70f18cb9408bbaf3` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `13404c24b76ea06a0b31c3eb4a8e3b0b56a66f3bc537105cfd6d62b49079f917` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `ea5fc49ccdf63386b2f322b16959efbb18518101056cb5e359823f3b96ccd430` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `bfd475d1833bacf499c6d9ee07293d118db24c2e85e35ac6884f72f70c9689e2` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `3fde635a396ec75f0a8b6426e933fa66746b97a121a3ffcc55044ad799083b21` |
| `RELEASE-TAG.txt` | `9ef1d863139f89892e70b3daf6c0cdefbd5dfe36e25c8473ab7961df3b9f8c00` |

### 10.5 Real-deck impact and regression checklist walk

No real unit has run r5 before its release. Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: a large exFAT card with many folders right after a start (`#508`), a CDJ with only the cable (`#570`), a fast backspin on a real turntable (`#333`), a list of songs with a computer (`#576`).

### 10.6 Issues

Closed with the release, each with an answer to its reporter: `#508`, `#505`, `#570`, `#553`. Answered, closed before: `#549`, `#475`. Answered and open: `#576` (Stems straight from a drive that is plugged into the computer), `#333` and `#506` (Key Lock and Slip on a deck that a record drives). Untouched: `#571`, `#573`, `#548`, `#534`.

## 11. Re-release `v5.4.0.5-r6`

- **Published**: 2026-12-25 11:33:12 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r6>, titled "EngineX OS 5.4.0.5 r6", Latest; tag `v5.4.0.5-r6` = commit `e51b2c3400d2efc67011c9fe045764dc553c4355`. All 23 assets have the digests of the build, the signature verifies against the built-in key and is refused for another tag, all 20 download links of the README answer 200. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` to `v5.4.0.5-r5` keep their own files.
- **Why**: the wishes that were left open after r5. Key Lock on a deck that a record drives (`#333`, `#506`), Stems for a drive that is plugged into the computer (`#576`, `#548`), all computers of the network at once (`#548`), a pad mode of one's own (`#573`), a start straight into the official Computer Mode (`#571`), Pro DJ Link through a network adapter on a USB socket (`#577`). And a repair of r5 that was not complete: a CDJ, rekordbox, a NAS or WebDAV without internet opened only once the unit had been online since its start (`#570`). Found on the way: the Stems helper could not be installed on Windows with the newest Python (3.15), in every version of ours.
- **Release tag**: `v5.4.0.5-r6` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `-r2` to `-r5` sees `v5.4.0.5-r6` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `e51b2c3400d2efc67011c9fe045764dc553c4355`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r6` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r5`, tag commit `a80e9f97cc2793b5d82a9755ad4a6699eb342a55` and its images as published on 2026-12-25.
- **Not in r6**: Slip and loop rolls that go on under a record (`#506`), the sound of a Mod in the headphones or on a mixer channel (`#534`), an echo on the microphone of PRIME 4 G2 and SYSTEM ONE that follows the tempo (`#547`), auto mix (`#578`). Reported while r6 was being tested (discussion 554, SC LIVE 4): Windows offers to repair a card after every use, because the unit lets go of its drives later than the official software when it is turned off, and Eject sometimes fails after a long set; both are named under "Known open" and go into the next version.

### 11.1 Scope

Rows marked "r6:" in section 1 and checklist rows 1196 to 1226.

Not a function, but noticed at every update: the screen files stand on the unit once, the other languages are one difference file each. SYSTEM ONE's package goes from 77.03 to 60.12 MiB of the 77.97 that fit, the first generation writes 12.0 instead of 29.3 MB and 611 instead of 2,210 files.

### 11.2 Verification

- **Every change in this version was read by a second reader** who had not written it. Key Lock: the correction of the reading outlived a new song on the same reader, and only two decks kept the key in the audio-thread test (both taken, four decks now). The helper's installation: the basics came before the choice of another Python, two windows at once, the old folder thrown away before the new one stood, a damaged setting read as a wish (all taken). All computers at once: the finished file did not say which song it was made from (now its SHA-256), finished files did not count against the memory limit, and the list that was to hold back while decks play had never been told that they play (taken, and measured with a slow stick). Custom pads: SHIFT on a Stem pad of a deck with four pads, a timer that ran without the mode (taken). Without internet: no fault in the repair, two weak places in its bench (taken); a service that is opened without internet while OmniSource is on shows the drives, as decided in r5.
- **Key Lock on a record** (`#333`, `#506`), computed records, the output of the real Engine of PRIME 4, PRIME 4+, SC LIVE 4 (32 bit), PRIME 4 G2 and SYSTEM ONE (64 bit): a 440 Hz tone stays at 439.9 Hz at +3 and +8 % (without Key Lock 453 and 475 Hz), while the slider is thrown at 441.4 Hz at the most; a hand that stops the record in 50 ms brings the tone to half after 26 to 38 ms; after ten hands the song is within 0.02 to 0.38 ms of its place. Beside a tone of 5 kHz: -44.7 dB (Key Lock off -45.5; the first version -33.7, on a record off its centre -18). Every button from PLAY to Instant Double on a turning record, Key Lock off against on, gives the same. 50 loads each on three models under the heap guard: nothing reported. Four decks on records with Key Lock and Stems: 4.0 % of a block on 32 bit, 2.8 % on 64 bit. `v5.4.0.5-r5` fails seven of these checks.
- **Stems for a drive in the computer** (`#576`): the real software of SC LIVE 4, SC5000, PRIME 4 G2 and SYSTEM ONE plays them, all four pads; seven kinds of files lie on the same sample as Engine's own (null test), of 62 kinds 56 are decoded to the same samples and 4 M4A differ by AAC's own noise only; power cuts in the middle on FAT32 and exFAT images leave finished files whole and the library untouched. **From nothing to finished Stems on real computers** (GitHub's): a Windows PC with Windows PowerShell 5.1 and Python 3.15 (9 s for a song of 15 s without a graphics card), a Mac with Apple's chip (2 s), Linux; with the newest Python and with 3.13.
- **Without internet** (`#570`): the reporter's film, tap for tap, in the real SC6000 software (never online since the start, a finger on the row): r5 does nothing, r6 opens and loads; also a CDJ, a drive and the CDJ again. Engine asks a second time whether there is internet (`the current source?`), which r5's repair did not cover; r5's bench had an account that was refused and so went another way.
- **All computers at once** (`#548`): 30 one-minute songs from a slow stick (20 MB/s reading, 6 writing), three computers of simulated speed: 288 s with one as before, 149 s with three; two decks playing and a third loading every 12 s: 309 against 228 s, no gap. A computer without its cable, one that comes late and one that answers rubbish: 30 of 30 songs made by the computers. An older helper with the new unit, r5 with the new helper, both kinds together. On GitHub's Windows, Mac and Linux: two songs at once over the network, from an empty computer.
- **A pad mode of one's own** (`#573`): with `Custom` not chosen 976 presses on four models give the same commands and lights at rest as before; with it every job equals its own pad mode on five models (light, SHIFT, number of messages); the page's sixteen values are written only while a slot has `Custom`.
- **Step buttons** (`#493`): real touches in the real Engine of SC LIVE 4, PRIME 4 and PRIME GO: three taps, one back, a finger that stays, a swipe that begins on a button; the same buttons in the console, in a real browser.
- **Start in Computer Mode** (`#571`): the image's own systemd, the official scripts and the real Engine of SC5000, SC LIVE 4 and Mixstream Pro Go, with a stand-in for the official Computer Mode program, which runs on units only: `Off`, `Always`, `Next start only`, a power cut, a program that crashes: 66 checks, 66 passed.
- **Network adapter** (`#577`): Wi-Fi first in the kernel's list and a cable in an adapter behind it, in network namespaces: `v5.4.0.5-r5` is heard on Wi-Fi and by nobody on the cable, r6 on the cable.
- **Screen files once**: what the real Engine of SYSTEM ONE, PRIME 4+ and SC5000 is handed, old packs against new: 48 of 48 cases the same each (four languages, three performance modes, with and without a Mod, loose and indexed), also with the new files written over an old pack; four hooks that were made wrong on purpose are caught.
- GitHub's machines, all green on this commit: the complete Go, Python, C and page tests (x86, six parts) and the programs built for the decks' processors (ARM, three parts). An ARM machine of our own with the official programs: 201 units with 2,440 tests; one stumbled beside the others and passed by itself, and one that has to download Python packages within ten seconds was too slow there (it passes at GitHub). That run was on `7f9fa12df`; after it came the last part of the repair for a CDJ without internet, which was then tested by itself on the final code, and changes to tests.

### 11.3 Upgrade gates (`v5.4.0.5-r5` images -> `v5.4.0.5-r6`)

Old images: `v5.4.0.5-r5`; `GATE_RELEASE_TAG=v5.4.0.5-r6`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 347 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 346 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 34 / 21 | 5 / 5 | 393 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 420 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 416 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 428 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 378 s |

### 11.4 Artifacts SHA-256 (`v5.4.0.5-r6`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `1b90364e839fe89a3e870e2b0315baa2c516f69882b0ff33a8abdd2dd0139ada` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `7b6ba9cfbc3715eacb1a047d844af53e69acb9492b763376c2bbf257cbdb29e8` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `f027f1652eb3089d510cca462decd4411f1cbe8d1f2d7f54ee1bb0bf09e5b063` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `1b90364e839fe89a3e870e2b0315baa2c516f69882b0ff33a8abdd2dd0139ada` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `1b90364e839fe89a3e870e2b0315baa2c516f69882b0ff33a8abdd2dd0139ada` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `12d3bbb3f80b0389f0271eafe75dc6452c8d5e68bf8dc37191356ac75cbfa185` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `fc13b888a7732770157052bf7d2e5af6c4937794e7d4d4eb22e575dd4ac401ed` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `1e611af516aef47b3d9b42305522fc0d5bf3f606d4b335d01e2f1d1176ff0516` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `c0be7f93655532274bf492d738c9f8b25daeadc0b47f887d65c669a9ac5aa5bb` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `1e611af516aef47b3d9b42305522fc0d5bf3f606d4b335d01e2f1d1176ff0516` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `1e611af516aef47b3d9b42305522fc0d5bf3f606d4b335d01e2f1d1176ff0516` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `7b6f7f0d0d12eb755cac708c71189868029fce325afcf40dabffc63f7ee57c8c` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `7b6f7f0d0d12eb755cac708c71189868029fce325afcf40dabffc63f7ee57c8c` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `5685dd1bf3263f92772bfbb4211caccd5c10e0a038294e05563b3512193b3369` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `8b7ea47d6baf591348c96cf6a7d317de1289892871841b376c5d5fcb1dc0a351` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `2b84546e2799bcacbe7416ff57d9a8d6642d79f3cb8da107bf77cf05feafa465` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `c5476e81d07c5efb322c19ea52a030ce2089f6c28f5e719197b1ac1cf8cbec7c` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `fb209471f1d76a2f1a97d5d8a0178ab020e7c0734f4ef451bd26ecd1f15b5bf9` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `39a5cd586de6e6ab2f4209e847bba3e3575b3cc65ee3e6c091ff7068e3f182c3` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `8bf1f683d4f0cd06c1fc4c69d9c2ad1d36b252603447eaacfcf0d36172172661` |
| `RELEASE-TAG.txt` | `c9ec96ade37c76e942aaef0e01028b6aefe96479a857eacf9f4883507ac5dcde` |

### 11.5 Real-deck impact and regression checklist walk

No real unit has run r6 before its release. Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: Computer Mode at the start with a computer on the cable (`#571`), Key Lock on a real turntable (`#333`), a stick whose Stems a computer made (`#576`), an adapter on an SC LIVE 2 (`#577`).

### 11.6 Issues

Closed with the release, each with an answer to its reporter: `#576`, `#548`, `#573`, `#333`. Answered and open until their reporters have tried it on a real unit: `#570`, `#577`, `#571`. Answered and open: `#506` (Slip, and loop rolls that go on under a record), `#547` (the microphone echo of PRIME 4 G2 and SYSTEM ONE in time with the song), `#578` (auto mix), `#534` (the sound of a Mod in the headphones or on a mixer channel). Answered, closed before: `#493`, `#553`.

## 12. Re-release `v5.4.0.5-r7`

- **Published**: 2026-12-25 14:22 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r7>, titled "EngineX OS 5.4.0.5 r7", Latest; tag `v5.4.0.5-r7` = commit `dba8c158d284fd4eb210c59728a2623f5c58a670`. 23 assets; every digest equals the build output; the list downloaded from the Release verifies with the release key and is refused under another tag; `releases/latest` answers `v5.4.0.5-r7`. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` to `v5.4.0.5-r6` keep their own files.
- **Why**: the reports of the hours after r6 and what r6 had left open. A real SC LIVE 4 (discussion 554): a card could not be ejected after a set, Windows offered to repair it every time, the Web Console asked for its access code every time (`#470`), and the wish to keep the settings on the phone. Lists of a CDJ that did not follow the sort menu and jumped (`#579`); found on the way that no streamed list did (`#438`). SLIP and loop rolls on a deck that a record drives, and a needle that hops twice (`#506`). The official microphone echo of PRIME 4 G2 and SYSTEM ONE in time with the song (`#547`). The Stems FX pads in Engine's own colour (`#511`).
- **Release tag**: `v5.4.0.5-r7` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `-r2` to `-r6` sees `v5.4.0.5-r7` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `dba8c158d284fd4eb210c59728a2623f5c58a670`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r7` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r6`, tag commit `e51b2c3400d2efc67011c9fe045764dc553c4355` and its images as published on 2026-12-25.
- **Not in r7**: the jump after a fast backspin with a real needle (`#333`, reported on 2026-12-25 13:45Z from a PRIME 4+ with r5: above three to four times the speed the needle reads noise and lands some grooves further out, and the r5 repair only knew a tone too high to be heard), auto mix (`#578`), the sound of a Mod in the headphones or on a mixer channel (`#534`).

### 12.1 Scope

Rows marked "r7:" in section 1 and checklist rows 1227 to 1245.

### 12.2 Verification

- **Every change in this version was read by a second reader** who had not written it. Drives: the unmounts at Turn Off were asked for one after the other, so a slow drive kept the next one (side by side now, and one with a folder mounted in it is left to systemd); that a card's owner and masks survive the reconfigure had no test (every setting has one now). Found while his questions were checked: after an Eject that failed, rekordbox songs came without cues and linked players had lost the drive until it was put in again (taken). Console and lists: the cookie of a sign-in that came by HTTPS was not marked for HTTPS only (taken); that the wait for a list ends had no test (it has). Sound: no fault found; that the place of the pointer to the second position is asked for in the official program was missing in a test (added). Not taken, because the lines say otherwise: a list asked for without end, a clock that jumps in the middle of an Eject, a library call in the sound thread (the compiler makes one register move of it).
- **Eject** (discussion 554): the real Engine of SC LIVE 4, an exFAT card with songs and Stems, a sampler of open files ten times a second. r6 with Stems songs on the decks: 0 of 9, all 270 unmounts refused. r7: 123 of 123 in seven states (playing, paused, right after the loads, a preview, listened to only, empty, analysis), no try refused, 0.2 to 1.4 s after the last tap, the decks play on; FAT32 15 of 15, a rekordbox stick 10 of 10, a write-protected card 2 of 2, Stems being made 3 of 3, PRIME 4 G2 22 of 22, two linked SC5000 20 of 20. With an analyzer as slow as on a unit the card comes after 13 to 15 s (before 30 to 32). These runs had the same code in a hook built without `#506` and `#547`.
- **SLIP on a record** (`#506`): a song whose ticks code the place, recorded at the output of the real Engine of PRIME 4, SC LIVE 4 (32 bit) and PRIME 4 G2 (64 bit), records with wow 0.10 % and flutter 0.06 %, at -6, 0 and +8 %, Key Lock on and off: 28 of 28 points each. Loop rolls of all lengths, a slicer pad, a held hot cue with SLIP 0.0 to 0.2 ms from where the song would have been, a scratch 0.3, a hand that holds the record 0.6. The yardstick is the same deck without a record: there a plain loop does not slip either. The base: 12 of these points failed (rolls lose 1.0 to 2.0 s, the scratch 1.6 s). Fifty loads with SLIP on under the heap guard: nothing.
- **The microphone echo** (`#547`): the real Engine of PRIME 4 G2 and SYSTEM ONE, a click into MIC 1, the repeats in what the sound card was given: 24 combinations at most 0.06 ms beside the beat; the official speeds 1000.00, 500.00 and 250.00 ms at 90 and at 128 BPM; never touched: 207,542 and 206,318 samples in a row equal to the official software; the tempo changes while somebody speaks: no steeper bend than a tap on another official speed.
- **Lists** (`#579`, `#438`): real taps and the knob's own bytes in the real Engine of SC6000, SC LIVE 4 and SYSTEM ONE: 12 of 12 each, search results 11 of 11. A computed CDJ-3000 on the SC6000, title, BPM and its own order both ways: r6 0 of 5 choices, r7 6 of 6.
- **Stems FX pads** (`#511`): the panel's bytes of SC LIVE 4 (59 of 59), Mixstream Pro (40 of 40) and PRIME 4 (58 of 59, the last one asks for mixer hardware the bench does not have); with the setting off 424 presses, no difference to r6.
- **Sign-in, PIN, settings file** (`#470`, discussion 554): the Go tests with the race detector, the console's pages in Chrome at the width of a phone.
- **Turn Off** (discussion 554): the image's own systemd with an exFAT drive, from the end of Engine to the end of the mount: official 0.10 s, r6 0.62 and 0.58 s, r7 0.05 to 0.18 s (the higher ones on a host with load 10); the volume is clean at power-off in all three. Also a restart while Engine runs, a write that goes on, a card that came with the mark, and a program that ignores the end (90 s, as before: systemd ends it).
- **The mark at rest**: Linux 6.18.57 with the real-time patches in a virtual machine, an exFAT card behind the kernel's SD host: a write, `fsync`, `syncfs` and seven seconds leave the mark on; the reconfigure takes it off in about 5 ms, `/proc/mounts` reads the same before and after, open files go on, a mark that was there at the mount stays, `fsck.exfat` finds the volume clean.
- **Tests**: GitHub's machines on the build commit, x86 in six parts and ARM in three, all green (runs 51790352735 and 51790352778); on an ARM machine with the official programs and the lab's files 207 units, 2,464 tests passed, 20 skipped, 0 failed; `rt-callback` and `rt-budget`, 32 and 64 bit, once more alone on their host: 4 of 4.

### 12.3 Upgrade gates (`v5.4.0.5-r6` images -> `v5.4.0.5-r7`)

Old images: `v5.4.0.5-r6`; `GATE_RELEASE_TAG=v5.4.0.5-r7`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 349 s |
| SC6000 JP13 | 0 | 223 | 0 | 0 | 24 / 21 | 5 / 5 | 346 s |
| PRIME 4 JC11 | 0 | 223 | 0 | 0 | 34 / 21 | 5 / 5 | 393 s |
| SC LIVE 4 JP21 | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 409 s |
| PRIME 4+ JC11S | 0 | 219 | 0 | 0 | 36 / 21 | 5 / 5 | 398 s |
| PRIME 4 G2 JP24 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 417 s |
| SYSTEM ONE RMZ2 | 0 | 216 | 0 | 0 | 28 / 21 | 5 / 5 | 352 s |

### 12.4 Artifacts SHA-256 (`v5.4.0.5-r7`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `1a7df2d35b8e1f8b18873ffbe8651de59307fed7e22089b7b37a34fac6ce7e15` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `5112e9e3fdd35037d6f82e445b5b87d3fea55cae13a083a475a4fabba737a288` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `53e49e629de0a825a883ddcfa2884cafb1dad8d5cbe3d990f951aae6bf6f9412` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `1a7df2d35b8e1f8b18873ffbe8651de59307fed7e22089b7b37a34fac6ce7e15` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `1a7df2d35b8e1f8b18873ffbe8651de59307fed7e22089b7b37a34fac6ce7e15` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `28680dcfe8cd76051e17afcf4301d934b7b0fe69616d7fa2be2d1ee468c78402` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `82cc0d19e8fe151b402907d182b00df113a54b4dc36fec12a3b27a38992644c5` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `f1d296685254c4a720b07bc73d5bb6206e7a6008efec253bde8033b759e1d2f7` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `baebe8e2a7f2533d4a7e92f573e0bf957601f8a4d3f3e51565a4ae5e2f976860` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `f1d296685254c4a720b07bc73d5bb6206e7a6008efec253bde8033b759e1d2f7` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `f1d296685254c4a720b07bc73d5bb6206e7a6008efec253bde8033b759e1d2f7` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `8942b1801a729be059ff207bf05c5d18010c55a50f30f5c02dd69d897b629e99` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `8942b1801a729be059ff207bf05c5d18010c55a50f30f5c02dd69d897b629e99` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `304167246d8f405fe0b9c909abb86cdc4995d900696d1c9f7124bc09059d885e` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `1c10f1448e2d997a228c80852252a31b1c9f3eeb4415362a08d0ad2038ae9f84` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `96156717fa4da691b448fae4e29021cbaa39ad9a10ff64c476855feddadabae6` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `611465f71945d96975fa130fcf85e234e9143ab3e93edbf5abe6e340dd1f07b1` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `33f1db8297b809fda1e621ab7f4f36590221298c0a6ecec5dc292659dac87f3c` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `85eb9e6ce0ba2d6d475640eb7ec26dd627e7dce887ae256710b5d3bec29102b7` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `7386ffd29c6f00946449718aa76ca6b654f98d3307d14628a46ebdc5f9aa96c1` |
| `RELEASE-TAG.txt` | `02d23683c48e79923b4a7a1cd4282b5057464f9b5164d3b7553fc486579deafb` |

### 12.5 Real-deck impact and regression checklist walk

No real unit has run r7 before its release. Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: a card out of an SC LIVE 4 after a set, by Eject and by Turn Off, into a Windows PC (discussion 554), a scratch with SLIP on a real turntable (`#506`), the echo with a real microphone (`#547`), a CDJ-3000's playlists (`#579`).

### 12.6 Issues

Closed with the release, each with an answer to its reporter: `#579`, `#506`, `#547`. Answered, closed before: `#470` (sign-in and PIN), `#511` (colour of the Stems FX pads). Answered in the SC LIVE 4 thread (discussion 554): Eject, the card in Windows, the settings on the phone, "Loading…". Open: `#333` (reopened: the jump after a fast backspin, next version), `#578` (auto mix, in work for the next version), `#571` and `#577` (wait for a first word from a real unit), `#534` (the sound of a Mod in the headphones or on a mixer channel).

## 13. Re-release `v5.4.0.5-r8`

- **Published**: 2026-12-26 00:56 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r8>, titled "EngineX OS 5.4.0.5 r8", Latest; tag `v5.4.0.5-r8` = commit `8674a23d1577d315be0a8ead3f335d2e3225c917`. 23 assets; every digest equals the build output; the list downloaded from the Release verifies with the release key and is refused under another tag; `releases/latest` answers `v5.4.0.5-r8`. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` to `v5.4.0.5-r7` keep their own files.
- **Why**: a CDJ-3000 beside an SC6000 got nothing from it but "Waiting.." (`#579`, `#580`), and the question whether a CDJ can read our streaming songs. A second turntable on SYSTEM ONE and SC LIVE 4, which had been called impossible without proof (`#333`). Continue that mixes by itself (`#578`). Mods that had to be made anew for every version. The glide back to a song's own tempo (`#581`), a Mod's sound in the headphones (`#534`), Delete Stems on the held track's screen (`#545`), the blue look and sharper covers (discussion 567). The jump after a fast backspin with a real needle (`#333`), the blink of the Stems tiles on a real SC LIVE 4 (`#511`). Stems made for a drive on a computer were always Standard ones, also where High was installed (`#576`). A PRIME 4 owner with two turntables and seven logs in two days (`#506`): short drop-outs, up to several a minute (one cause gone, perhaps not all of it); distortion with the gain turned up while Deck 3 has DVS, a CUE light the wrong way round on LINE, a Track start that changed nothing at the record's edge, Track Sound that went to and fro 73 times. A console that asked an SC LIVE 4 owner's phone for the code at every scan (discussion 554), and Stems of iTunes songs 48 ms beside the song. And a way we had told somebody to take without trying it, the Stems computer at home for a unit somewhere else, which could not work through Cloudflare (discussion 554).
- **Release tag**: `v5.4.0.5-r8` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `-r2` to `-r7` sees `v5.4.0.5-r8` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `8674a23d1577d315be0a8ead3f335d2e3225c917`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r8` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r7`, tag commit `dba8c158d284fd4eb210c59728a2623f5c58a670` and its images as published on 2026-12-25.
- **One part of it was out before**: `test-579-1`, a pre-release with one SC6000 image (r7 and the Pro DJ Link part of r8), for the owner who had reported `#579`.
- **Not in r8**: what else may be behind the drop-outs with two records on that PRIME 4; the short filter for a deck with a record while Track Sound is on `Stock`; the choice of playlists when a computer makes Stems for a drive; a sound of a Mod on a mixer channel or in one ear only (`#534`), a small waveform that can be missing in the list for a loaded song after a change to RGB on a drive's first use (older than r8, found on the way).

### 13.1 Scope

Rows marked "r8:" in section 1 and checklist rows 1216 to 1320.

### 13.2 Verification

- **Every change in this version was read by a second reader** who had not written it. Auto Mix: a deck could stay faded for up to a minute when the background service started anew in that moment (it comes back to its full level now). A CDJ beside the unit: a streaming song that was deleted broke off on the CDJ that had it, the end of the service could wait for an analysis without an end, files were read and packets sent while locks were held, lists only grew, and a number that is none could have gone out in a beat (all taken). Songs a CDJ loads before they are on the unit: those that nobody wanted any more still came in, any number came in at once, and one that a deck of ours had begun to fetch could not be read along (all taken). Two turntables: the first text sent a cartridge into a socket whose voltage nobody has measured (the guide, the console and the unit say to measure first), and the missing phono curve went on from its old state after a change of input (taken). Mods: a page nested without an end could end the program that fits it, one Mod's mistake could take the screens of all, and a full disk could leave half a page (all taken). DVS: a speed that is no number, a too loud mix that one broken sample could have brought back at full level, the CUE files bound over official files of a later version, `Track start` forgotten after DVS off and on, the first beat heard before the record's place was known (all taken). The computer at home: any file in the place of the tunnel's program would have been started (only a whole one of our own, fetched anew twice a year). Read and left: two questions of the sound thread to the kernel for the new line about gaps in the sound (0.46 and 0.22 microseconds each, a block lasts 5,800). The last repairs: the first version of the one for dusty records took a turntable that is switched off for another maker's record and let go of it for up to four seconds (found by playing it, repaired, and part of the test now); the service that reads the records could not have left its core on the models whose kernel enforces our group (looked up in the kernel of every model; the group allows it there now); a guess about the cables on a very worn record (measured with clicks every 50 ms to 1 s on five kinds of record: 1 of 300 runs lost, 31 with the version before).
- **A CDJ beside the unit** (`#579`): a recorded session of a real CDJ-3000, all 97 requests answered as they were answered there. The real Engine of SC6000 and SC5000 with a computed CDJ on the link, clicks in the sound: beats 0 to 3 ms beside the sound in steady parts, none missing, none doubled, also while the screen stands still for 150, 400 and 900 ms; the first beat after PLAY, a load, a jump or a new player after 0.3 to 1.3 s. MASTER both ways in 0.3 s. A streaming song that was never analysed: waveform 2.1 s, grid 3.2 s after the load (24 s of music on a build host). While the unit analyses songs, with the service on one core at the lowest priority as on a unit: half of the beats within 2.2 ms and nine of ten within 5.1 ms of the sound (30.9 and 109 ms before).
- **The lists of a linked player** (`#579`, `#580`): the real SC6000 program, real taps, a stick that gives eleven different orders: 55 of 55, on r7 35 of them fail.
- **Two turntables** (`#333`): the real Engine of SYSTEM ONE and SC LIVE 4 with a Serato record on AUX and a Traktor record on MIC 1 / MIC 2 at the same time, every four seconds something else on each (+8 / -8 %, a stop, backwards, double speed backwards, half speed beside a third more, four times the speed, a needle drop, the end of a record): each deck within 0.4 % (SYSTEM ONE) and 1 % (SC LIVE 4) of its own record. With DVS off the records are at full level at the outputs; with DVS on no sample in 4,137 and 1,036 blocks at any of the eight channels, none after it is switched off either. The settings changed at every place inside a block: none gets through. SYSTEM ONE's motor platters stand in the same captured frame and are never touched. SLIP, held hot cues, all eight loop rolls and scratches on Deck 2 within 2 ms, Key Lock in key, 2.0 ms from the needle to the sound; a set of ten minutes with 120 button presses. A bare cartridge on the microphone inputs (3, 6 and 10 mV of the 110 mV they take, without the phono curve, with an open input's hiss), beside a loud record on AUX: recognised in 0.2 s (Traktor MK2 0.9 s), within 0.53 % of the record. By reading: what each sound channel is, from the programs of the control chips, the device trees and the drivers. By nobody yet: the level of a real cartridge on the microphone sockets, and whether the MIC 2 / AUX switch of an SC LIVE 4 cuts a wire.
- **A PRIME 4 with two turntables** (`#506`): the real Engine and the simulated mixer chip, the gain knob at five places, one deck and two: distortion of the finished mix 9 % before and 0.4 % now at 2 o'clock with DVS on Deck 3; without DVS as clean as the official software, to its own full scale. Track start by the sound at the output: 42 of 42 places (six choices, seven needle places, 0.3 to 5 s in the hand), 16 of 16 for what hands do meanwhile, 0 of 16 before. CUE: hardware, Engine and light agree after every kind of press, a new start and a press by Engine itself, on both models. Track Sound's guard with the pattern of the log: one step instead of eleven in 24 seconds. A record with Key Lock on at every step of it: 411 of 826 pieces of 6 ms had a jump, now none. The owner has confirmed the cause of the distortion on the unit (clean with DVS Deck 3 off).
- **Two records at once** (`#506`): all 77 gaps in the owner's eight logs came with two decks on records (169 minutes), none in 147 minutes with one or none, 22 of them in the mixer's other way with Deck 3 alone. One cause is found and gone: the record service ran on the core of Engine's sound output, and when real-time work fills a core above about 95 % for a second, Linux gives the waiting ordinary tasks 50 ms above every real-time thread (`fair_server`, since 6.12; the unit's 6.18.57 has it switched on). On the bench with the real `enginex-dvsd` at a unit's proportions: with `Auto` and one record that cannot be read, beside an output that needs 62 % of the core, 19 stops of 57.7 ms in 20 seconds before; after, beside one of 67 %, ten minutes without a stop (longest block 7.5 ms, a gap needs 14). With `Serato` chosen it takes an output of about 80 % (one stop a second before, none after). The reporter had `Serato` chosen, so **this may not be the whole cause of their drop-outs**; the new line for each gap (row 1313) will tell on r8. On PRIME 4 G2 and SYSTEM ONE the real Engine puts its sound on core 3 too, also when it finds eight; their kernel enforces the group's `AllowedCPUs`, so the group allows the fast cores there (shown on a kernel with cpusets; no host has eight such cores). Not the mixer's other way, the USB sound chip or the mixer chip: their programs were read and run, nothing in them changes with it.
- **A dusty record at a microphone input** (`#333`), a bare cartridge of 6 mV: clicks of 5 to 10 ms every 0.5 to 1.5 s, 160 runs of 26 s with eight kinds of record: 0 lost, never the wrong way (the decoder a day before: 23 of 60 Traktor MK2 runs lost for good). All 512 wrong beliefs about curve and cables read again, 2 s on average and 9.2 at most (before: 128 of 384 never). A platter that is switched off, brought to 45 or 78, held at a third of its speed or drawn back: 180 runs, no record given up that was read before. An ordinary input: 71,904 blocks, every state of the decoder the same as before. The real Engine of SYSTEM ONE: both sides of a dusty Traktor MK2, then 25 changes of record, all known within 0.7 s.
- **The console's sign-in** (discussion 554): Chromium and the unit's own program at an address of a home network. Opened by another site, as from a QR code, three times: asked for the code each time before, never now. Signed in at the HTTPS address and then at the usual one: never let in before, now both stay. By nobody yet: an iPhone.
- **Our Stems beside the official ones** (`#545`): the same twelve places of four official songs, recorded in the real Engine of SC LIVE 4: the vocals alone 0 to 1.0 dB louder than the official ones, never quieter, 0 to 11 dB below the song with either. Found on the way: Stems made for a drive from an `.m4a` of iTunes lay 2,112 samples beside the song; now they lie as the official ones do.
- **SoundCloud's AAC on a CDJ** (`#579`): the sound of the `.m4a` that is put together while it is read is the same to the last bit as that of the file it is made of, 47 seconds and 15 minutes long, with and without an edit list. By nobody yet: a real CDJ that plays it.
- **Songs a CDJ loads before they are on the unit** (`#579`): the real Engine of SC6000 with a computed CDJ and a music server at 2 MB/s, one deck playing: length known after 13 and 63 ms, first sound after 15 and 163 ms, whole after 4.8 s, a song fetched ahead 1 ms; a song the server does not have ends as "cannot be loaded" and the list works on; 192 beats, half within 1.5 ms, nine of ten within 6, none over 15. Each of the twelve rules for letting go, the limit of two and the shared download was taken out once: a test fails each time. Not tried: a real CDJ, and SoundCloud and NetEase with a real account (stand-ins).
- **The Stems computer at home** (discussion 554): the unit's own `stems-processor` through a real Quick Tunnel to a renderer: seven minutes of music there and back in 24 seconds, every frame; the code before gives up after 32 seconds and separates the song itself. On GitHub's Windows, macOS and Linux computers the installer's helper opens the tunnel, says address and password, is reached with both and with nothing less.
- **Auto Mix** (`#578`): the real Engine of SC6000, SC LIVE 4, PRIME 4, PRIME 4 G2 and SYSTEM ONE, ten songs each, the sum of the outputs recorded: 9 of 9 transitions, beats at most 2.1 ms apart, level -0.9 to +1.1 dB. 11 to 14 touches in the middle of a mix on each: both decks at exactly 1 within 0.5 s, nothing else stopped, no click. 60 songs in a row: 59 of 59, memory 707 and 709 MB. What Engine writes down at Turn Off in the middle of a transition: the DJ's own Sync Mode, `Beat` without the repair.
- **Mods**: every page of every Mod on offer fitted to this version and read by Qt's own `qmllint`; the real Engine of PRIME 4 G2 with the largest theme, made of 5.4.0.1 pages (22 pages): it comes up with what is new since then on its screens (r7 did not come up with it at all); on SC LIVE 4 two Mods that change the same screens, both seen.
- **The glide** (`#581`): a finger on the pitch value in every layout of SC LIVE 4 (wide and upright), SC6000 and SYSTEM ONE; 93.15 to 89.98 BPM in 8.3 to 9.0 s at 1 BPM per bar (8.3 s is right), always the same way, exactly 0 % at the end.
- **A Mod's sound in the headphones** (`#534`): the real Engine of SC LIVE 4, PRIME 4, PRIME GO and PRIME 4 G2, noise at full level from a Mod while two decks play: every other output, the recording and the live stream are the same to the last bit as without it; the four players have no headphone output. Silence after a fade of 5 ms when the Mod stops, is late or is taken away.
- **High Stems for a drive** (`#576`): on GitHub's Windows, macOS and Linux computers the installer's helper, High installed, a stick with three songs: `Quality: High`, three High files; the version before refuses.
- **Stems tiles** (`#511`): the panel's bytes of SC LIVE 4 and Mixstream Pro in the real Engine: only the tile of the pressed pad blinks.
- **Tests**: GitHub's machines on the build commit, x86 in six parts, all green (run 51868387157), ARM in three (run 51868387180): 184 of 185 units green, one ended by its time limit of 900 s, `dvs-change-armhf`, because that machine only imitates 32-bit programs; on an ARM machine that runs them itself it passes, and the test has a short run for such machines now. The Stems helper on Windows, macOS and Linux (run 51867930730). On an ARM machine with the official programs and the lab's files 211 units, 2,571 tests passed, 21 skipped, none failed for good (one test of the film recorder failed next to others and passed by itself, as it does when the machine is full); `rt-callback` and `rt-budget`, 32 and 64 bit, once more alone on their host: 4 of 4.

### 13.3 Upgrade gates (`v5.4.0.5-r7` images -> `v5.4.0.5-r8`)

Old images: `v5.4.0.5-r7`; `GATE_RELEASE_TAG=v5.4.0.5-r8`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 224 | 0 | 0 | 24 / 21 | 5 / 5 | 362 s |
| SC6000 JP13 | 0 | 224 | 0 | 0 | 24 / 21 | 5 / 5 | 354 s |
| PRIME 4 JC11 | 0 | 224 | 0 | 0 | 34 / 21 | 5 / 5 | 415 s |
| SC LIVE 4 JP21 | 0 | 220 | 0 | 0 | 36 / 21 | 5 / 5 | 412 s |
| PRIME 4+ JC11S | 0 | 220 | 0 | 0 | 36 / 21 | 5 / 5 | 421 s |
| PRIME 4 G2 JP24 | 0 | 217 | 0 | 0 | 28 / 21 | 5 / 5 | 446 s |
| SYSTEM ONE RMZ2 | 0 | 217 | 0 | 0 | 28 / 21 | 5 / 5 | 361 s |

### 13.4 Artifacts SHA-256 (`v5.4.0.5-r8`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `e305ce94e24090cc611085c8a9d2b7b68ce3bcb29914f807370b6473c94e3e88` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `38c104459fdb7791c228bc8ba17164b093ba4ba83dcd6ad18c9bdc526b07cdb5` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `9df422c41df8e6508f9bc3fde5bd4faba5a2d91c02b72c46e506b28a10883969` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `e305ce94e24090cc611085c8a9d2b7b68ce3bcb29914f807370b6473c94e3e88` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `e305ce94e24090cc611085c8a9d2b7b68ce3bcb29914f807370b6473c94e3e88` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `d745a3ac071db3f2c8543f5934714148dcefd1a01405040bc49ad3f666082a0b` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `7b4b6ae565406b29378c21271a20a8a2fa7283a1a1179ff60615989170e5ac18` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `001772ac36142ffa83e4e63f6632c028b701a8a08a120483faa2f67f38692c59` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `5a480182e893bed529639bba6ad6d8a0436276bbd5dcb9d2387873fe76b61c57` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `001772ac36142ffa83e4e63f6632c028b701a8a08a120483faa2f67f38692c59` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `001772ac36142ffa83e4e63f6632c028b701a8a08a120483faa2f67f38692c59` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `af95f80d97df0e9f0edba96712ad76145b935bbe5d59648e0bade98b7bf2677e` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `af95f80d97df0e9f0edba96712ad76145b935bbe5d59648e0bade98b7bf2677e` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `a0e46e79d79c1e32382e29bf68a9b57edd7ac4ca941e9339013eb7706f87ca1b` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `bfed8a16c8a9d9c2ad65ff7867e18ccaca27412b86e206b781b30a7303de24b0` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `72acf6c5534fc3a896ad79e7b4de6207dd06cf95334a95365cac9d8345b0d2e8` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `397292c96b740edb9fe810e063093e58ea30b9b1afdf6bdbb5502f148097430c` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `b75ae90cea0cd2c076d59059b6a732ae48ae1bdfe7bd80a78053362c03304cf0` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `17c3847dee1c7a370a5528fe07adcd26c98beebf2ff8273ee191609a888f050d` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `b9b996c852f7a1ce99dbf11bb3b7d9412c2c1b61141df3fb1ce732bc32684b6e` |
| `RELEASE-TAG.txt` | `b9b1947c65e72147795db51fb2ed2e9ac1044ba51dd4f66201aa54a89b5f6126` |

### 13.5 Real-deck impact and regression checklist walk

No real unit has run r8 as a whole before its release. r7 ran on a real SC LIVE 4 (films in discussion 554: the lights of the Stems FX pads; Eject with a playing song, and Turn Off with songs on the decks and the card out at once, Windows clean both times; the settings file saved to an iPhone) and on a real PRIME 4 with two turntables (`#506`: Key Lock, SLIP and loop rolls "working absolutely perfectly"). Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: a CDJ-3000 and an XDJ-AZ beside a unit (`#579`), two turntables on SYSTEM ONE and SC LIVE 4 (`#333`, discussions 555 and 554), Auto Mix in a room (`#578`), a fast backspin with a real needle (`#333`).

### 13.6 Issues

Closed with the release, each with an answer to its reporter: `#576` (High Stems for a drive), `#578`, `#580`, pull request `#581`. Answered, closed before: `#545` (Delete Stems on the held track's screen). Answered and open: `#333` (the jump after a fast backspin waits for the reporter's word), `#506` (the drop-outs with two records, perhaps not all of it), `#579` (a CDJ-3000 beside a unit waits for a first word from a real one), `#534` (a Mod's sound on a mixer channel). Answered in the discussions: 554 (console code, Stems at home, second turntable), 555 (second turntable on SYSTEM ONE), 565 and 567 (blue look, covers). Open: `#571` and `#577` (wait for a first word from a real unit), `#582` (a wish), `#583` (preview and channels with an X1850, in work for the next version).

## 14. Re-release `v5.4.0.5-r9`

- **Published**: 2026-12-26 03:51 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r9>, titled "EngineX OS 5.4.0.5 r9", Latest; tag `v5.4.0.5-r9` = commit `5980fcee5a8102d97c2bfb33b30e46ddda4f03e3`. 23 assets; every digest equals the build output; the list downloaded from the Release verifies with the release key and is refused under another tag; `releases/latest` answers `v5.4.0.5-r9`. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` to `v5.4.0.5-r8` keep their own files.
- **Why**: a fault of r8, found by ourselves four hours after its release: another song loaded on a deck whose record turns could stay silent for 0.6 to 2 seconds, by the moment (10 to 15 of 24 loads were quick, by luck), because the page wants the needle's place first and the service held its last question. Two SC6000M with an X1850 (`#583`, r7): Player 2's preview silent on every channel, and channels that could not be assigned. And the official software's own warning "Flush to zero not applied. This may lead to audio dropouts and/or freezes.", which stands in the log of every unit since 5.0.4 at the latest: it looks whether the protection is there, and never switches it on (found while looking for the drop-outs of `#506`).
- **Release tag**: `v5.4.0.5-r9` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `-r2` to `-r8` sees `v5.4.0.5-r9` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `5980fcee5a8102d97c2bfb33b30e46ddda4f03e3`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r9` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r8`, tag commit `8674a23d1577d315be0a8ead3f335d2e3225c917` and its images as published on 2026-12-26.
- **One part of it was out before**: `test-583-1`, a pre-release with the SC6000 group's image (r8 and the repairs of `#583`), for the owner who had reported it.
- **Not in r9**: streamed songs that play while they come in (proven on the bench, not finished); a record that is held for longer than two seconds and then loses some hundredths of a second of its first beat (measured, being repaired); the wishes the maintainer said yes to on 2026-12-26 (`#578` slower and faster tempo matching and a shorter way back after Auto Mix, `#582` echo on a pad, discussion 554 chosen playlists for a card), they are for the version after it; what else may be behind the drop-outs with two records on that PRIME 4.

### 14.1 Scope

Rows marked "r9:" in section 1 and checklist rows 1321 to 1330.

### 14.2 Verification

- **Every change in this version was read by a second reader** who had not written it. What they found was repaired before the build: the end of one set could close the next one's connection to the mixer; the sound input's second way was not looked at for flush to zero (no official Engine takes it, it is covered now); a deck could believe of a new record how the last one had fallen silent, after its input was changed or DVS had been off; and a question to the service that nobody answers was waited for without an end.
- **A song loaded while the record turns** (`#506`, `#333`, discussion 565): 24 loads in one session, every way a song gets onto a deck whose record runs (one after the other, both decks at once, SLIP, Key Lock, a hand on the record, near its edge, a slow drive, the first song of an evening), by the recorded sound of the real Engine, from the moment Engine has the song. More than 0.2 s late, PRIME 4: r7 1 of 24 (the slow drive, 0.66 s, which all versions need), r8 9 and 14 of 24 in two sessions, up to 1.65 s, and one song not at all within 2.3 s; r9 1 of 24 (the slow drive, 0.67 s). PRIME 4 G2, 64 bit: r8 14 of 24, up to 1.8 s, one not at all; r9 1 of 24 (the slow drive, 0.78 s). With "Track start" the track waits for its moment as in r8, within 0.03 s. One case is left: the record stands, the needle is moved to another place on it, another song is loaded; then 0.2 to 0.4 s of the song are heard before the track goes back and waits (r7 played on for 8 s there and never went back). Questions to the service: 0.3 a second with no needle down, 0.5 while a record runs, 4 while a deck waits, 20 in its last second, as in r8.
- **Flush to zero** (`#506`): the hook sets it in the one thread that exists before Engine looks, and the kernel hands it to every thread that is started from there; each sound thread sets it once more when it names itself, and output and input look at it in every block, because FFmpeg and the C library write that register. In the real PRIME 4 Engine Engine's own warning is gone. Counted on a sound thread with a deck that stands or whose record is held: 24,000 to 37,000 calculations a block with numbers below the normal range before, with Echo on 50,000, none now; with music none before either. The sound is the same: recordings of the real PRIME 4 and SC LIVE 4 Engines with an Echo that rings out agree in every sample; on the PRIME 4 G2 two runs of the same setting differ by one step of 32,768 at the most, and with and without it do not differ by more. A program that Engine starts begins with a clean register, so the analysis of a song (tempo, key, waveforms, loudness) is calculated as before. What such a calculation costs on a unit's processor is not known: Arm publishes no number, and a build host's processor does them at full speed.
- **The preview on linked players** (`#583`): the real 5.4.0 Engines of SC6000, SC6000M and SC5000, two players and Engine's own network mixer under the name of an X1850, by the sound at both outputs: 280 of 280 (every role, both layers, playing decks, faders up and down in every combination, four songs quickly after each other, the layer changed while a preview runs). r8: Player 2 silent on both outputs with roles 1+3 / 2+4, Layer B's preview on Layer A in the stock layout.
- **The sampler on linked players** (`#583`): two SC6000 Engines, `Show Linked Player` on, by the sound at both outputs: 41 of 41 on the right output (r8: Player 1 silent with Layer B, Player 2 silent with Layer A and its Layer B on output A). One earlier run had read silence on Player 1: another sample had been loaded, and the check listened for one tone only. The stored setting after a Turn Off is the official one (read on Player 2).
- **The mixer's channels** (`#583`): players on first, all at once, the mixer off and on twice, the players restarted one after the other: answered every time; before, 0 of 5 whenever it was not the mixer that was on first, with the official software too. The reporter's units had them at once with `Show Linked Player` off. The reporter has had a test version with this repair since 01:57 UTC; no answer yet when r9 was published.
- **A needle near its old place, and quick changes of record** (`#506`, `#333`): 72 lifts for each kind of record, none taken for a skip; 348 quick changes at the microphone inputs, 31 not read before, none now; 6,400 changes with eight kinds of record and all eight ways of cabling, dust, a turntable that is switched off and an ordinary input (71,904 blocks, every state of the decoder) as in r8.
- **Tests**: GitHub's machines on the build commit, x86 in six parts (run 51886213641) and ARM in three (run 51886213630), all nine green. On the ARM machines with the official programs and the lab's files 213 units: 2,587 tests passed, 23 skipped, one (the film recorder's clock) failed next to others and passed three times by itself; `rt-callback` and `rt-budget`, 32 and 64 bit, once more alone on their host: 4 of 4. A simulated DJ set (8 minutes, seed 9009, two linked SC5000) reported one load that the deck did not take. That was the set's own mistake (as in one set of r8): it switched `Lock Playing Deck` off through an object that has no translator, so the lock stayed on and Engine refused, as it should. With the lock really off the official software and r9 both take a song over a playing deck, in 0.3 to 0.7 s; with it on both refuse (seven steps each).

### 14.3 Upgrade gates (`v5.4.0.5-r8` images -> `v5.4.0.5-r9`)

Old images: `v5.4.0.5-r8`; `GATE_RELEASE_TAG=v5.4.0.5-r9`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 226 | 0 | 0 | 24 / 21 | 5 / 5 | 348 s |
| SC6000 JP13 | 0 | 210 | 0 | 0 | 24 / 21 | 5 / 5 | 345 s |
| PRIME 4 JC11 | 0 | 226 | 0 | 0 | 34 / 21 | 5 / 5 | 396 s |
| SC LIVE 4 JP21 | 0 | 222 | 0 | 0 | 36 / 21 | 5 / 5 | 409 s |
| PRIME 4+ JC11S | 0 | 222 | 0 | 0 | 36 / 21 | 5 / 5 | 400 s |
| PRIME 4 G2 JP24 | 0 | 219 | 0 | 0 | 28 / 21 | 5 / 5 | 441 s |
| SYSTEM ONE RMZ2 | 0 | 219 | 0 | 0 | 28 / 21 | 5 / 5 | 370 s |

JP13 counts 210 instead of 224 as with r8: only the seven images of the gates lay on its machine, so the 16 file checks of the other second-generation packages ran in the gates of JP07 and JC11 alone; two checks for flush to zero are new.

### 14.4 Artifacts SHA-256 (`v5.4.0.5-r9`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `7b96b762c560e2b56124d6801524f32c3152c926e73c0d174b1ede17a3bc6b24` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `4cd082602107c42f1626eaf376c91a49f672caef044f33cfb87f3b141d42981d` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `0847a28ccc791447cedbb87a7d2366293e03f8e6de0236377563b63b537dca69` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `7b96b762c560e2b56124d6801524f32c3152c926e73c0d174b1ede17a3bc6b24` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `7b96b762c560e2b56124d6801524f32c3152c926e73c0d174b1ede17a3bc6b24` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `b5f9c5a383d9a391fa77beb5c9794bb4ed90639665b71e83d3609966dbb862ef` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `577acb4ed00d076f888b660ecbf651ecdb7b88ba8d932d98155f4a99f30a5ec9` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `1847694f49800b33fe77cbbc6a0ee6302233b7d4833d457bed4111d171cf7cfc` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `4dc5f14fccd970882dcbcb7a2872c31c11c6d883d42f4d1160db611c42f2e9bc` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `1847694f49800b33fe77cbbc6a0ee6302233b7d4833d457bed4111d171cf7cfc` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `1847694f49800b33fe77cbbc6a0ee6302233b7d4833d457bed4111d171cf7cfc` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `d8223251b514ce55a4d889090b3e2ab9a148de7420667434f38b100bb4dec5e2` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `d8223251b514ce55a4d889090b3e2ab9a148de7420667434f38b100bb4dec5e2` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `adf6d94e65a50afbadc24f9a215f220aac7e783f5c3f78d45788bbaca74d8136` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `0360a80f401b21f7b28d5691d8273fe032a5b63f2f13cb0bf60ed3adeb399e54` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `36f90552db543e0d447d9f36543aeb1a3143a19533af789d5d93c7abcb4a940a` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `81dc087a35c2beeda14eb2cff01ba4997c6b364c01d9f879aef6fbf80717e18c` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `3b7579ed02890a2ccc74fb3a092e9a5ebd2eb33a68cd55580fac6f83252161dd` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `4990da3a6d562ea0ef54422a16e04b83b86a1a9a3d3ef0887b8e53fc7710b8e7` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `734ed277e2eb75794f05d8e910824905737243ed57d2e343760cc2afd8f9f106` |
| `RELEASE-TAG.txt` | `17948eb560843a621e1c4683d6167208cfd22ccd344c64706d7801ab1ae45092` |

### 14.5 Real-deck impact and regression checklist walk

No real unit has run r9 as a whole before its release. Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: another song on a deck whose record turns (`#506`), the preview on all four layers with a real X1850 (`#583`), an evening with two records on the PRIME 4 whose owner reported the drop-outs (`#506`).

### 14.6 Issues

Closed with the release, each with an answer to its reporter: `#583` (preview, sampler and channels with an X1850) and `#577` (confirmed by the owner of a real SC LIVE 2: a USB hub with a network socket links it with rekordbox; repaired in r6). Answered and open: `#506` (the drop-outs with two records). Answered in the discussions: 554 and 555 (two turntables: take r9), 565 (records). Open, for the version after it: `#578` and `#582` (the maintainer said yes), `#584` (covers after a second LOAD), `#585` (On Air, a wish). Open: `#571`, `#579`, `#333` (wait for a word from a real unit).

## 15. Re-release `v5.4.0.5-r10`

- **Published**: 2026-12-26 10:28 UTC, <https://github.com/Cd1s/EngineX-OS/releases/tag/v5.4.0.5-r10>, titled "EngineX OS 5.4.0.5 r10", Latest; tag `v5.4.0.5-r10` = commit `306799f2d6202a84294104e3c5358f3777554be7`. 23 assets; every digest equals the build output; the list downloaded from the Release verifies with the release key and is refused under another tag; `releases/latest` answers `v5.4.0.5-r10`. `v5.4.0.5` (tag unchanged) gets the same 23 files with `--clobber` and a note at the top of its notes, and is not Latest; `v5.4.0.5-r2` to `v5.4.0.5-r9` keep their own files.
- **Why**: an original CDJ-3000 beside a unit (the maintainer's wish of 2026-12-26: the lists a CDJ gets from our unit, and our unit that read a playing CDJ without an end); wishes of users the maintainer said yes to (`#582` one echo for all parts an arrow takes out, `#585` the platter's colour in On Air Mode, `#578` 10 and 15 BPM per bar and a shorter way back after Auto Mix, discussion 554 chosen playlists when a computer makes the Stems of a drive); and faults: two SC6000M whose X1850 gave no channels with `Show Linked Player` on and heard the tempo of the wrong layer (`#583`), covers of new songs that the official software loses (`#584`), the stars of a rekordbox stick that were never shown (discussion 567).
- **Release tag**: `v5.4.0.5-r10` (release-workflow section 0 "-rN": version, file names, `version.txt` and About stay `5.4.0.5`; a deck on `v5.4.0.5` or `-r2` to `-r9` sees `v5.4.0.5-r10` as newer, is not offered it again once installed, and still sees the next version).
- **Build commits**: images and installer packages from `306799f2d6202a84294104e3c5358f3777554be7`, a fresh worktree, `RELEASE_TAG=v5.4.0.5-r10` right before `build-release.sh 5.4.0.5 ... none ...`, then `build-installer.sh`, signed last with `sign-release.sh`.
- **Rollback point**: `v5.4.0.5-r9`, tag commit `5980fcee5` and its images as published on 2026-12-26.
- **Parts of it were out before**: `test-583-2` and `test-583-3`, pre-releases with the SC6000 group's image (r9 and the repairs of `#583`), for the owner of the X1850.

### 15.1 Scope

Rows marked "r10:" in section 1 and checklist rows 1331 to 1356.

### 15.2 Verification

- **Every change in this version was read by a second reader of another model family** who had not written it. What they found was repaired before the build or answered with a measurement.
- GitHub's machines ran every test on the build commit, x86 in six parts ([x86](https://github.com/Cd1s/EngineX-OS/actions/runs/51927468248)) and ARM in three ([ARM](https://github.com/Cd1s/EngineX-OS/actions/runs/51927468194)): all green. Our ARM machines ran everything that needs the official Engine programs and their files, and all Python tests, on the state before the last small CDJ repairs: all passed, two of them only when they ran alone (time limits on a busy machine). The tests of the sound thread ran once more alone: no block of sound came too late.

### 15.3 Upgrade gates (`v5.4.0.5-r9` images -> `v5.4.0.5-r10`)

Old images: `v5.4.0.5-r9`; `GATE_RELEASE_TAG=v5.4.0.5-r10`, `GATE_DEEMIXD_LAZY=1`. New images: the published set.

| Gate | Exit | PASS | FAIL | WARN | Patches / DSP | Refusals | Time |
| --- | --- | --- | --- | --- | --- | --- | --- |
| SC5000 JP07 | 0 | 226 | 0 | 0 | 24 / 21 | 5 / 5 | 350 s |
| SC6000 JP13 | 0 | 210 | 0 | 0 | 24 / 21 | 5 / 5 | 343 s |
| PRIME 4 JC11 | 0 | 226 | 0 | 0 | 34 / 21 | 5 / 5 | 407 s |
| SC LIVE 4 JP21 | 0 | 222 | 0 | 0 | 36 / 21 | 5 / 5 | 418 s |
| PRIME 4+ JC11S | 0 | 222 | 0 | 0 | 36 / 21 | 5 / 5 | 415 s |
| PRIME 4 G2 JP24 | 0 | 219 | 0 | 0 | 28 / 21 | 5 / 5 | 432 s |
| SYSTEM ONE RMZ2 | 0 | 219 | 0 | 0 | 28 / 21 | 5 / 5 | 374 s |

### 15.4 Artifacts SHA-256 (`v5.4.0.5-r10`, 20 artifacts + `RELEASE-TAG.txt`)

| File | SHA-256 |
| --- | --- |
| `MIXSTREAMPRO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-NH08-Update.img` | `ebfab3aac786c68fc55c90a38fc13159c969e30927e825d9b70e5d4bc8444822` |
| `MIXSTREAMPROGO-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Go-NH10-Update.img` | `7fb40c1d0425bebbcb182b4ca1cc9ca7edcf6767e317daae1fc60c064b245565` |
| `MIXSTREAMPROPLUS-5.4.0.5-EngineX-OS-Numark-Mixstream-Pro-Plus-NH08S-Update.img` | `d2bb12a294c2c57c2c03a6380605eb11452367c120db4ad41081e514c3479155` |
| `PRIME2-5.4.0.5-EngineX-OS-Denon-PRIME-2-JC16-Update.img` | `ebfab3aac786c68fc55c90a38fc13159c969e30927e825d9b70e5d4bc8444822` |
| `PRIME4-5.4.0.5-EngineX-OS-Denon-PRIME-4-JC11-Update.img` | `ebfab3aac786c68fc55c90a38fc13159c969e30927e825d9b70e5d4bc8444822` |
| `PRIME4G2-5.4.0.5-EngineX-OS-Denon-PRIME-4-G2-JP24-Update.img` | `281e58da33613081afa448f9509f2c79cec6a5f5babec64d263af924273b21a2` |
| `PRIME4PLUS-5.4.0.5-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img` | `116eec7e158954ead0051345631fe8aefff6e09b7c38d6ff5ce2add7f980ecc8` |
| `PRIMEGO-5.4.0.5-EngineX-OS-Denon-PRIME-GO-JP11-Update.img` | `7a5b9e7698bba1daf7ad4f5579f3ea1eaa3760f30b1ee0bd90118ada79e05e85` |
| `PRIMEGOPLUS-5.4.0.5-EngineX-OS-Denon-PRIME-GO-Plus-JP11S-Update.img` | `b0843c6a99aeb904f07cd77afb4483256966ba5304b9c90a2e6b9eef8d7c79cf` |
| `SC5000-5.4.0.5-EngineX-OS-Denon-SC5000-Prime-JP07-Update.img` | `7a5b9e7698bba1daf7ad4f5579f3ea1eaa3760f30b1ee0bd90118ada79e05e85` |
| `SC5000M-5.4.0.5-EngineX-OS-Denon-SC5000M-Prime-JP08-Update.img` | `7a5b9e7698bba1daf7ad4f5579f3ea1eaa3760f30b1ee0bd90118ada79e05e85` |
| `SC6000-5.4.0.5-EngineX-OS-Denon-SC6000-Prime-JP13-Update.img` | `c924f75f99e1cfa6708793b1bd53a654aceee29d6f1f276fb3c2ccfebe1bfd27` |
| `SC6000M-5.4.0.5-EngineX-OS-Denon-SC6000M-Prime-JP14-Update.img` | `c924f75f99e1cfa6708793b1bd53a654aceee29d6f1f276fb3c2ccfebe1bfd27` |
| `SCLIVE2-5.4.0.5-EngineX-OS-Denon-SC-LIVE-2-JP20-Update.img` | `9547772854473c56a0055084b1139a0b5f8ee524d333a0228c2e3e262bd0c9c4` |
| `SCLIVE4-5.4.0.5-EngineX-OS-Denon-SC-LIVE-4-JP21-Update.img` | `d26ceac01af737e34b984611490721b9f16ce363424de94e7819baaebec719ac` |
| `SYSTEMONE-5.4.0.5-EngineX-OS-Rane-SYSTEM-ONE-RMZ2-Update.img` | `1452a11a239635a7224576d03eb4105dcf6008c1b41ff56025128b80b25815b9` |
| `EngineX-Installer-5.4.0.5-linux-amd64.tar.gz` | `edf321af9ab48061d6422e56d4efd72dbe8f19c05d4bfaf4b25dddb1b3f78113` |
| `EngineX-Installer-5.4.0.5-macos-amd64.zip` | `9d7f4d04e216f9398dd162e25c9f1240070733ea2ff9ac1d61e1aec57cd8adfe` |
| `EngineX-Installer-5.4.0.5-macos-arm64.zip` | `e15124c0ee1660c0ade89683ad219f048a4d8e11cdfcc6edec1dfcfc5ce5bf0a` |
| `EngineX-Installer-5.4.0.5-windows-amd64.zip` | `0f3c854fee18df41767aab36f731edb1cabaebb0c0d55afc164742a655c1c430` |
| `RELEASE-TAG.txt` | `cc5641160aeae1607c6884056b8ed8550229b89c6145432eb3b69bc97da15891` |

### 15.5 Real-deck impact and regression checklist walk

No real unit has run r10 as a whole before its release. Regression checklist walk: every row with an automated test is covered by the suites and the seven gates above; the deck's own steps are owed. First on the list: an original CDJ-3000 beside a unit (`#579`), two players with an X1850 (`#583`), a rekordbox stick with stars.

### 15.6 Issues

Closed with the release, each with an answer to its reporter: `#578` (10 and 15 BPM per bar, 4, 8 or 16 bars back), `#582` (one echo for all parts an arrow takes out) and `#585` (the platter's colour in On Air Mode). Answered and open until their owners have tried it: `#583` (the channels of an X1850 with `Show Linked Player` on), `#584` (covers after a second LOAD), `#579` (a CDJ-3000 beside a unit; SYNC on our deck does not follow it yet). Answered in the discussions: 554 (chosen playlists, two turntables on an SC LIVE 4), 565 (records and SLIP on a real PRIME 4), 567 (stars). Open: `#506` (short drop-outs; a record on Deck 4 that stayed unknown for nine minutes on 2026-12-26 with r9, cause not known), `#333`, `#571` (wait for a word from a real unit).
