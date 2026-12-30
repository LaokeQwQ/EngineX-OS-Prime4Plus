# `tools/shadow-twin` — Dual-Deck SC5000 (JP07) Shadow-Track Sandbox

`shadow-twin` runs two complete SC5000 (`JP07`) instances (`A` and `B`) side by side on the build host without touching physical decks. Both instances execute the stock ARM32 (`armhf`) Engine 5.4.0 binary, `libengine-ui-hook.so`, `OfflineAnalyzer`, and `stream-sync` inside isolated Linux namespaces, render full 1280×800 OpenGL scenes via `eglfs_kms` + Mesa `llvmpipe` (LLVM 19 NEON JIT), and communicate over a virtual Ethernet (`veth`) link shaped by `tc netem` to match real hardware latency.

---

## 1. Architecture

| Component | Instance `A` (Left / Player 1) | Instance `B` (Right / Player 2) |
|---|---|---|
| Network namespace | `shadow-twin-a` | `shadow-twin-b` |
| Link IP (`eth0` veth) | `192.168.100.1/24` | `192.168.100.2/24` |
| `four_deck_role` | `13` (owns Deck 1 & 3; shadows Deck 2 & 4) | `24` (owns Deck 2 & 4; shadows Deck 1 & 3) |
| Default test track | `/data/music/track-a.wav` (128.00 BPM, 90s) | `/data/music/track-b.wav` (132.00 BPM, 90s) |
| Rootfs stack | Unpacked 5.4.0 `rootfs.ext2` (ro) + `rootfs-overlay` + instance `upper` | Same |
| OpenGL QPA | `eglfs` (`eglfs_kms`, `"headless": "1280x800"`, `/dev/dri/card0`, `llvmpipe`) | Same |

### Network Link (`veth` + `tc netem`)
- Physical SC5000 inter-deck RTT, measured read-only with `ping -c 50` between two decks on the same LAN:
  `min/avg/max/mdev = 1.815 / 4.201 / 23.819 / 3.412 ms` (0% loss).
- Each side of the `veth` pair applies `tc qdisc replace dev eth0 root netem delay 2.0ms 1.1ms distribution paretonormal`, producing a ~4 ms RTT with a realistic pareto-normal tail across Engine Link (TCP/UDP) and `stream-sync` (`/peer/decks`, `/peer/file`, `/peer/display`).

### Dual Headless `eglfs_kms` OpenGL Rendering & Screenshot Capture
- Setting `"headless": "1280x800"` in `/usr/Engine/ScreenConfiguration/Default/ScreenConfiguration.json` activates `QEglFSKmsGbmDevice::createHeadlessScreen()` in Qt 6.7.2 (`libQt6EglFsKmsGbmSupport.so.6.7.2`), which creates a 1280×800 GBM surface on `/dev/dri/card0` without acquiring DRM master (`drmModeSetCrtc` / `drmModePageFlip`).
- Both instances `A` and `B` render simultaneously with Mesa `llvmpipe` (LLVM 19 JIT) and pace `_ZN19QEGLPlatformContext11swapBuffersEP16QPlatformSurface` at 60 Hz (`SBX_HEADLESS_VSYNC=1`).
- Screenshots grab `root.parent` (`QQuickRootItem`), capturing both `EmbeddedMainWindow` and `QQuickOverlay` (Control Center drawer, `Layout → View`, `Preferences → Display`, and modal dialogs).
- **The units' panels stand on their side** (every model but SYSTEM ONE): `SHADOW_TWIN_PANEL=270` (players, SC LIVE, PRIME GO) or `90` (PRIME 4, PRIME 2, Mixstream Pro, PRIME 4 G2) gives both instances such a panel, 800x1280, and Engine turns its picture back. Only there it shows that something is placed by the window (`root`) and not by the picture (`#466`). `grabToImage` draws an item once more, upright and whole; `panel_shot.c` takes the frame the panel really gets (`check_read_only_drive.py` uses both).
- Every screenshot is saved with the active development line and commit hash in its filename (`<name>-<line_slug>-<commit>-<side>.png`) and a bottom-right corner overlay (`<line> @ <commit> | <side> (role <role>) | mode=<mode> | <name>`).

### Audio Playback Clock Evaluation (`alsa_null_fixture.c`)
We evaluated three ALSA clock options on the build host (`Linux 7.2.9+deb13-arm64`):
1. **`snd-dummy`**: Not built in the host kernel (`/lib/modules/7.2.9+deb13-arm64` has no `snd-dummy.ko`).
2. **`snd-aloop`**: Present in the kernel, but its card name (`Loopback`) does not match `Engine`'s `ALSADevice` USB card filter (`"JP07"` / `"USB15e4:0001"`), so `Engine` refuses to attach it without an ALSA control shim.
3. **ALSA `null` PCM + `CLOCK_MONOTONIC` `TIMER_ABSTIME` fixture (`alsa_null_fixture.c`) — Selected**:
   - Presents card 0 as `"JP07"` (`USB15e4:0001`) with 4 playback channels and 2 capture channels (`S32_LE`).
   - Paces both `AudioOut` (`snd_pcm_writei`, stream 0) and `AudioIn` (`snd_pcm_readi`, stream 1) against per-stream absolute `CLOCK_MONOTONIC` deadlines (`clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, ...)`) at 48,000 frames/s (`450` frames = `9.375 ms` per DSP block).
   - **Clock accuracy**: Writes telemetry to `/tmp/alsa-clock.txt` (exposed in `shadow-twin.sh status`). Measured long-window drift is **`< 2 ppm`** (`-0.04` to `-1.6 ppm`), and `TrackPosition` advances at **`1.000x`** real-time speed (`59.128` track seconds over `59.118` wall seconds).

---

## 2. Two Development Lines & Version Tracking

- **Default sandbox line**: `origin/agent/sandbox-main-20261110`
- **Hardware comparison line**: `origin/agent/shadow-grid-halfwave-20261110`

`shadow-twin.sh update [ref]` maintains a dedicated detached git worktree at `/var/tmp/shadow-twin/src` so switching between branches or historical commits never clobbers `tools/shadow-twin/` in the main checkout.

```bash
# Fetch origin, build and deploy latest default sandbox line (origin/agent/sandbox-main-20261110)
tools/shadow-twin/shadow-twin.sh update

# Switch to the hardware line or any specific commit to reproduce/compare issues
tools/shadow-twin/shadow-twin.sh update agent/shadow-grid-halfwave-20261110
tools/shadow-twin/shadow-twin.sh update 8f5bbdb --mode engine
tools/shadow-twin/shadow-twin.sh update 44f5ede --mode display

# Check running line/commit on A & B vs upstream sandbox-main and shadow-grid-halfwave
tools/shadow-twin/shadow-twin.sh status --fetch
```

---

## 3. Single-Command Operations

```bash
# 1. Start both instances (display mode: shadow_legacy_engine=0, engine mode: =1,
#    auto: shadow_mode=auto, the default of Shadow Deck Mode)
tools/shadow-twin/shadow-twin.sh up --mode display
tools/shadow-twin/shadow-twin.sh up --mode engine
tools/shadow-twin/shadow-twin.sh up --mode auto

# 2. Hot-redeploy after editing Go or QML/C code (~26s for both instances)
tools/shadow-twin/shadow-twin.sh deploy --local
tools/shadow-twin/shadow-twin.sh deploy --mode engine

# 3. Synthesize (if needed), load, and analyze non-copyright tracks on A (Deck 1) and B (Deck 2)
tools/shadow-twin/shadow-twin.sh load

# 4. Start/stop playback, Master/Sync, and pitch-bend nudge
tools/shadow-twin/shadow-twin.sh play start
tools/shadow-twin/shadow-twin.sh sync A
tools/shadow-twin/shadow-twin.sh nudge A:Forward:120 B:Backward:80
tools/shadow-twin/shadow-twin.sh play stop

# 5. Switch views or open Control Center / Layout / Preferences pages
tools/shadow-twin/shadow-twin.sh view 4deck AB
tools/shadow-twin/shadow-twin.sh view control-center A
tools/shadow-twin/shadow-twin.sh view layout A
tools/shadow-twin/shadow-twin.sh view layout-4deck A
tools/shadow-twin/shadow-twin.sh view preferences-display A

# 6. Capture eglfs OpenGL screenshots (individual A/B + side-by-side AB + JSON metadata)
tools/shadow-twin/shadow-twin.sh shot display-only AB --ui 4deck
tools/shadow-twin/shadow-twin.sh shot control-center A --ui control-center
tools/shadow-twin/shadow-twin.sh shot layout-view A --ui layout
tools/shadow-twin/shadow-twin.sh shot preferences-display A --ui preferences-display

# 7. Run a 60-second performance window (frame swap intervals >33ms, EMain CPU %, GC count)
tools/shadow-twin/shadow-twin.sh perf window-60s --seconds 60

# 8. Measure veth netem ping RTT between A and B
tools/shadow-twin/shadow-twin.sh ping -c 50

# 9. Stop sandbox and clean up all mounts, namespaces, worktrees, and scratch files
tools/shadow-twin/shadow-twin.sh down --clean
```

### How long a shadow track takes: `check_load_times.py`

The time from a load on unit A to the finished track on unit B, step by step, with limits. Build outside the host's
slot, then hold the slot for the run only (about 3 minutes for `basic`):

```bash
export SHADOW_TWIN_WORK=/var/tmp/<fresh> SHADOW_TWIN_HEADLESS=640x400
python3 tools/shadow-twin/twin.py build --local
enginex-run sandbox -- sh -c 'python3 tools/shadow-twin/twin.py up --local --prebuilt --mode auto &&
    python3 tools/shadow-twin/check_load_times.py --groups basic'       # also: formats, sticks
SHADOW_TWIN_SETTINGS=waveform=rgb ...                                   # the same with RGB waveforms
```

Each `LOADTIMES` line is one load, in milliseconds after A's Engine names the track: `A_*` are A's Engine, `go_*`
`stream-sync` on B (`heard`, the copy's `analysis` and `audio`, `ready`), `B_*` B's screen and Engine (`title`,
`overview`, `path` handed to Engine, `loaded`, `ready`, `follows`). `tick_*` is the longest gap between two looks at a
unit's screen thread (`STALLS` lists them all): three times it is added to every limit, and a run with a gap above
1.5 s is not judged (exit code 2).
`B_own_analysis` must be 0: the receiving Engine never analyses a track the source has analysed or is analysing.

---

## 4. A rekordbox track is never analysed again (`check_rb_no_reanalysis.py`)

One player with rekordbox sticks it builds itself (`rb_stick.py`: audio, `export.pdb`, `.DAT` / `.EXT` / `.2EX` on FAT32, exFAT or HFS+), loads from the track list as a DJ does. It fails when Engine analyses a track rekordbox has analysed, cannot load one, or calculates a large waveform the stick has.

```bash
SHADOW_TWIN_WORK=/var/tmp/rb-check enginex-run sandbox -- python3 tools/shadow-twin/check_rb_no_reanalysis.py --groups why,styles --seconds 20   # as tools/dev/integrate.sh runs it
SHADOW_TWIN_WORK=/var/tmp/rb-check enginex-run sandbox -- python3 tools/shadow-twin/check_rb_no_reanalysis.py --full                             # the whole matrix
```

`SHADOW_TWIN_BOARD` selects another model: `JP13`, `JC11` (PRIME 4), `JP11` (PRIME GO), `JP21` (SC LIVE 4), `JP24` (PRIME 4 G2, 64-bit) or `RMZ2` (SYSTEM ONE, 64-bit); `JP07` is the default. The second-generation models draw offscreen, on a screen of the unit's own size, so there are no screenshots of them; `SHADOW_TWIN_CARD=card0` makes the two 64-bit ones draw on that card for screenshots (slow: their Mesa only has softpipe).

---

## 5. What a DJ sees of a rekordbox stick (`check_rb_browse.py`)

The lists and their BPM and keys, sorting, a search, the Stems rows, cues, loops and the waveform of loaded tracks, a stick with thousands of tracks, the stick pulled and put back. The same steps on every board; `--compare` says where two runs differ.

```bash
SHADOW_TWIN_WORK=/var/tmp/b24 SHADOW_TWIN_BOARD=JP24 enginex-run sandbox -- python3 tools/shadow-twin/check_rb_browse.py
SHADOW_TWIN_WORK=/var/tmp/b24 SHADOW_TWIN_BOARD=JP24 SHADOW_TWIN_CARD=card0 enginex-run sandbox -- python3 tools/shadow-twin/check_rb_browse.py --tracks 60 --shots
```

---

### The stars of a rekordbox stick (`check_rb_stars.py`)

A stick with songs of 0 to 5 stars, as an earlier version left it, goes in again, gets other stars from a finger, and is exported anew. It reads the rows and the stars that Engine draws. `--old` takes the `enginex-suite` out of an earlier release; `--pictures` with `SHADOW_TWIN_CARD=card0`.

```bash
SHADOW_TWIN_WORK=/var/tmp/<fresh> SHADOW_TWIN_BOARD=JP13 enginex-run sandbox -- python3 tools/shadow-twin/check_rb_stars.py
```

---

## 5b. The playing song stays on its deck (`check_locked_deck.py`)

Presses the buttons of the page Offline Library on a playing deck, with "Lock Playing Deck" on and off (#536), and then PLAY 20 to 1000 ms after our load command, while Engine still imports the song (`ONLY_LAST=1`: that part alone; `slow_import_fixture.c` makes the import slow): the song that was started stays. It can also keep one unit of any board up and put questions to its running screen; see the head of the file.

```bash
SHADOW_TWIN_WORK=/var/tmp/<fresh> SHADOW_TWIN_BOARD=JP24 enginex-run sandbox -- python3 tools/shadow-twin/check_locked_deck.py
```

---

## 5c. A song nobody has analysed, on both screens (`check_shadow_cover.py`)

Loads new songs on player A at a unit's speed and compares the large waveforms of both screens dot by dot, from the load until player B's Engine has its copy: A's own picture has to be there within four seconds of A's, without a gap or a change afterwards.

```bash
SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/twin.py build --local
SHADOW_TWIN_WORK=<same> enginex-run sandbox -- python3 tools/shadow-twin/check_shadow_cover.py                # 3-Band; --style rgb for the RGB style
```

---

## 6. A DJ set on both players (`dj_set.py`)

Plays both players as a DJ does, from a seed: loads from the own and the other player's stick, MASTER handed over, pitch, jog, cues, loops, jumps, slip, reverse, scratches, layers; now and then a stick is changed, the cable is out for ten seconds or a player starts again. Every deviation between a deck and its lane on the other player, a slow load, a second analysis or a lost beat is one `LEAD` line; the last lines count them.

```bash
SHADOW_TWIN_WORK=/var/tmp/<fresh> python3 tools/shadow-twin/twin.py build --local
SHADOW_TWIN_WORK=<same> enginex-run sandbox -- python3 tools/shadow-twin/dj_set.py --minutes 20 --seed 1 --stream   # --stock: the official software
SHADOW_TWIN_WORK=<same> SHADOW_TWIN_NO_DRAW=0 enginex-run sandbox -- python3 tools/shadow-twin/dj_set.py --stream --only stream-lane   # with pictures
```

---

## 6. A drive used read-only (`check_read_only_drive.py`)

Two linked players on panels that stand on their side. A USB drive goes in at a drive service on the system bus, Engine asks for the mount, the mount hook asks "Use <drive> read-only?" on the screen, a finger answers. Then: what both players say under the drive, what happens when the player is switched on with the drive in, what going to TIDAL says, and whether one byte of the drive changed. About 6 minutes, `--reuse` afterwards.

```bash
SHADOW_TWIN_WORK=/var/tmp/row enginex-run sandbox -- python3 tools/shadow-twin/check_read_only_drive.py --shots
```

## 7. Can a drive be ejected in every state, and who holds it if not? (`check_eject.py`)

One player with the real Engine, stream-sync, the mount hook and the model's own `umount`, and an exFAT card with the demo library that every
unit has (13 analysed songs with Stems). The drive service unmounts as edisksd does: it fails when somebody has something of the card open, and
Engine asks again once a second, 30 times. A sampler reads every process's open files ten times a second.

```sh
SHADOW_TWIN_WORK=/var/tmp/ej SHADOW_TWIN_BOARD=JP21 enginex-run sandbox -- python3 tools/shadow-twin/check_eject.py --states idle,playing,stems --times 3
```

For many runs keep one Engine: `--up` starts it, `--attach --states ... --times 20` uses it, `--attach --restart` starts Engine again with the hook that
lies in the overlay now. `--stock program` is the official program with our screens (every other feature of the hook off, stream-sync stopped),
`--stock screens` the official screens as well, which take minutes to compile here. `--pair` is a second linked player (state `linked`), `--card kinds` a
card with one song of each kind of file that nobody has analysed, `--card rekordbox` an export, `--fs vfat` a FAT32 card, `--drive protected` one whose write protection is on, `--drive internal` a built-in drive, `--demo` another model's demo
library (that of the first players has two songs and no Stems). `--slow-analyzer 12` makes Engine's analyzer about as slow as on a unit.
States: `idle`, `paused`, `playing`, `one`, `stems`, `just` (right after the loads), `many`, `after` (unloaded before), `preview` (one song plays, another
is listened to), `listen` (only that), `search`, `slip`, `analysis` (Engine analyses the songs of the decks), `loudness`, `analyze`, `making` (Engine makes
Stems of the card's songs, with a stand-in for the program that takes them apart), `linked`, and `held`: somebody else keeps a file open, so the Eject has to fail and the log has to say who it was.

## 8. The Mod "Open Decks Manager" on every kind of screen (`check_open_decks.py`)

Uses the Mod as a DJ does, with a finger: the manager from the clock, a name with Engine's keyboard up, a lineup that runs, the warnings, another start of Engine, UI Scale, the Mod off again. A line fails when something in the bar at the top lies on something else, when a name or the time is lost, or when a touch does nothing.

```sh
SHADOW_TWIN_WORK=/var/tmp/<fresh> SHADOW_TWIN_BOARD=JC11 SHADOW_TWIN_CARD=card0 SHADOW_TWIN_PANEL=90 enginex-run sandbox -- \
    python3 tools/shadow-twin/check_open_decks.py --pictures <folder> docs/mods/packages/open-decks-1.1.0.tar.gz
```

`SHADOW_TWIN_PANEL`: 270 on the players and PRIME GO, 90 on PRIME 4 and PRIME 4 G2; SYSTEM ONE takes 180 and `SHADOW_TWIN_HEADLESS=800x1280`.

## 9. After a restart, does every button still reach the deck on the screen? (`check_restart_keys.py`)

Two linked players, each with a drive of its own and the stand-in for its control surface. Both start as player 1 with Deck Role on Auto, as units nobody set; one gets number 2 while it runs; one restarts (by its service, after a changed setting, after a power cut, and while the other browses its drive) as the other plays; the cable is out for ten seconds. After each, on both units: BACK and the knob alone, then PLAY, CUE, SYNC, the platter's touch, the pad mode, a hot cue pad, LAYER, LOAD with the knob, Shift + Eject and BACK in the library. Every press has to reach the deck that the screen shows, the deck has to move where it plays, and the PLAY light has to belong to it.

```sh
SHADOW_TWIN_WORK=/var/tmp/<fresh> SHADOW_TWIN_NO_DRAW=1 enginex-run sandbox -- python3 -I tools/shadow-twin/check_restart_keys.py
```

The `browse` case also judges what a unit shows once the other one has gone while its drive was browsed: the Source screen opens by itself; BACK, BACK has to leave the knob where it turns something (the official software can leave it in the empty list of the gone drive, `docs/OFFICIAL-BUGS.md`). Whether that list is left "updating" depends on the moment the other unit goes, so a passing run does not say the stuck list was there: the row prints it (`list updating=1, knob places=1` is the repair at work).

`--linked-off`: Show Linked Player off on both. `--only 'one|number|service|setting|power|browse|cable'` picks scenarios. The single unit's side of the same question, every control of the panel across restarts, is `tools/az01-packer/restart-keys-probe.qml` (see the README there).

## Do the beats of a rekordbox stick's songs lie on the music? (`check_rb_sound_place.py`)

The same music as WAV, AIFF, FLAC, MP3 (with and without the encoder's head) and M4A (ffmpeg's encoder, and with `--apple FILE` Apple's), each with rekordbox's analysis. A WAV
plays on Layer A of one player, each of the others on Layer B in SYNC with it, and the beats are compared by what the sound card was given. An encoder's lead-in that is
counted wrongly is heard as a song that comes too early or too late by just that much. `late` is a WAV whose grid was written 5 ms behind its music: it has to be found.

```sh
SHADOW_TWIN_WORK=/var/tmp/<built> enginex-run sandbox -- python3 tools/shadow-twin/check_rb_sound_place.py [--only m4a,mp3] [--apple FILE]
```

## Long-run bench

The long-run helpers keep the soak outside `enginex-run` because a 24-hour job must not hold the host-exclusive lock. They pin the two-player run to two cores, lower its priority, and record resource samples once a minute.

```sh
tools/shadow-twin/long2.sh <name> <ref> <minutes> <seed>
tools/shadow-twin/long1.sh <name> <board> <minutes> <seed>
python3 tools/shadow-twin/growth.py $SOAK_DIR/runs/long-<name>.tsv
```

`growth.py` reports the first value at or after ten minutes, the least-squares slope per hour, the spread of interval slopes, and the 24-hour projection. A missing post-ten-minute sample is reported as `n/a`.

## Song numbers after many insertions (#606)

`check_song_numbers.py` puts a drive in until its library has a high number inside Engine (16, 40, 200: the fifth insertion is 32, the first
that a screen's script cannot hold) and then ticks, drags, swipes and deletes with a finger, checked on the drive:

    SHADOW_TWIN_WORK=/var/tmp/numbers SHADOW_TWIN_BOARD=JP21 enginex-run sandbox -- python3 tools/shadow-twin/check_song_numbers.py
    ... --cases manager,folder --numbers 40    a request of the Web Console's Stems Manager, and Stems from the Folder view
    ... --cases waiting --numbers 16           #593: old Stems wait while Engine's Stems list is on screen, the drive goes, the unit goes off
