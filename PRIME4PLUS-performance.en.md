# PRIME 4+ performance tools (5.4.0.6-r4)

[简体中文](./PRIME4PLUS-performance.zh-CN.md) · **English** · [PRIME 4+ release guide](./README.en.md)

> **Denon DJ PRIME 4+ (JC11S) only.** Choose a group directly in Control Center. There is no separate panel or master switch. The update keeps your pad layout. This guide is not a hardware acceptance report.

## Set up directly on the PRIME 4+

Open **Control Center → Profile → Playback**. The first visit starts in **General**. Select **Roll** or **A/B Radar** at the top. You do not need the Web Console or a Custom pad to try either one.

![Profile → Playback → Roll on the PRIME 4+](./docs/assets/screenshots/en/prime4plus-performance-tools.png)

*Roll settings in the ARM simulator.*

| In Control Center | What to set |
| --- | --- |
| **Profile → Playback → Roll** | Keep **Original** (default) or use the **Shift layer** for Vocal Roll, Drum Roll and AutoBuildUp. |
| **Profile → Playback → A/B Radar** | Preview vocals, choose the deck pair, set the look-ahead, relay latch and Double Drop target cues. |
| **Profile → Playback → Key Play** | Key Shift, target Hot Cue, hold, scale, glide and vocal-only pitch. |
| **Profile → Playback → Stem FX** | Stems FX Pads for Echo, Custom stem effects and vocal-only pitch. Adjust build curve, space, last-word pitch and decay. |
| **Profile → Playback → Mix History** | Turn automatic transition and track logging on or off independently. |
| **Profile → Library → Stems** | Instant Stems, Auto Stems for streaming, processing method and quality. |
| **Layout → Mode keys** or **Custom pads** | Change a mode button or assign an individual pad. Both are optional. |
| **Settings → Device → Performance** | Select **Standard** for the full controls and effects. |

### Try Roll and AutoBuildUp without remapping

1. In **Profile → Playback → Roll**, select **Shift layer**. The default, **Original**, leaves the shortcut alone. Pressing **ROLL** without Shift still uses your usual mapping. The layer needs neither **Stems FX Pads** nor Echo. Echo in regular Stems mode is unchanged.
2. Use **Standard** performance mode with **Stems** and **DSP Guards** on. Play a track with ready Stems and unmute the part you want to hear. **Official Engine DJ Stems** that already play on the unit work directly. No new export is needed.
3. Hold **Shift**, tap the physical **ROLL** button on that deck, then **release Shift**. Hold a pad to repeat just one part while the others keep playing. Release the pad to rejoin that part at the current playhead.

| Fixed length in beats | 1/8 | 1/4 | 1/2 | 1 |
| --- | --- | --- | --- | --- |
| **Vocal Roll** · top row | 1 | 2 | 3 | 4 |
| **Drum Roll** · bottom row | 5 | 6 | 7 | 8 |

**Try a Roll:** Hold pad 2 for a quarter-beat vocal repeat. Release it, then try pad 6 for the same length on drums. Switching pads for the same part ends the previous effect.

**Try AutoBuildUp:** Stay in the layer. **Hold Shift again, then hold one bottom pad.** Pads **5 / 6 / 7 / 8** tighten the drums over **4 / 8 / 16 / 32 beats**, respectively. For example, hold Shift + 6 eight beats before a drop. You can release Shift first. **Release the pad to end the build.** Set the curve and Space under **Profile → Playback → Stem FX**. Press **Shift + ROLL** again or select a pad mode to exit the layer.

**Timing:** With **Quantize** on and a valid beat grid, both Roll and AutoBuildUp follow **Cue/Loop Quantization**. A slightly late press can snap to the preceding grid line. Timing uses the track’s source sample frames. Quantization sets the start, not the number of beats. With Quantize off or no valid grid, the trigger is immediate. A paused deck no longer prompts you to play; it stays silent. Press the pad during playback to hear the effect.

**Missing controls or no effect?**

- **OTA:** Check **Settings → About / Update → Updates** on the unit or open `http://<deck-ip>:8080` and select **? (Help) → Firmware updates → Check for updates**. Confirm this fork’s full tag **v5.4.0.6-r4**. The base version alone does not identify the revision. No factory reset is needed.
- **Stop playback before switching back.** In Club or Minimal, open **Settings → Device → Performance → Performance Mode**. Ultra has no group tabs: use **Performance Mode** in the first row of **Settings → Device**. Choose **Standard** and follow any restart prompt. If Stems remains inactive after leaving Club, restart Engine after your set.
- Check the deck layer and pad hints. Start playback, wait for Stems and unmute the requested part. Keep **DSP Guards** enabled (**Web Console → EngineX features → Audio and system → dsp-guards**).
- For Vocal Radar, [check the status of each deck](#vocal-radar). Audible Stems do not always contain vocal analysis.

### Optional: assign a Custom pad on the unit

Stop all decks, release the pads and note your old assignments first. Under **Layout → Custom pads**, choose the physical mode button, side and pad, then select **AutoBuildUp** for **8 beats**. Check the change and tap **Assign pad**. If the button is not already set to Custom, **Set Custom + assign** also changes the button’s mode. Use **Layout → Mode keys** to change the mode alone. All Custom buttons share a map. The sides share it too unless you split them.

Under **Profile → Playback → Stem FX**, turn on **Stems FX Pads**. Play a track with prepared Stems and audible drums. With Shift released, tap your chosen physical mode button and hold the assigned physical pad. The on-screen tiles are indicators. Release the pad to return to the live drums.

<a id="menu-map"></a>

### Where did the old settings go?

Older screenshots and the upstream guide may show different paths. Choose a group at the top of the page.

| Familiar control | PRIME 4+ r4 location |
| --- | --- |
| Instant Stems from Services, Stems downloads from Device | **Profile → Library → Stems** |
| DVS, Track Gain on Load and loudness analysis from Playback | **Settings → Mixer → DVS** for deck assignments; **Gain** for gain, loudness and Track Sound |
| EQ type, crossovers and Output EQ | **Settings → Mixer → EQ** |
| Fader Echo and Playlist Deck Crossfade Time | **Settings → Mixer → Faders** |
| Auto Mix, speed range, Color FX | **Profile → Playback**: **Mix History**, **Tempo** and **FX**, respectively |
| Key Shift and Hide Roll Triplets from Layout | **Profile → Playback → Key Play** and **Roll** |
| Deck arrangement, Cue Countdown, pad mode buttons | **Layout**: **Decks**, **Display** and **Mode keys**, respectively |
| Date, clock format and time zone | **Settings → Device → Date & time** |
| Theme, Performance Mode, network, copying settings from another deck | **Settings → Device**: **Appearance**, **Performance**, **Connections** and **Transfer**, respectively |
| Pro DJ Link, StageLinQ, recording and lighting | **Settings → Services → Link** or **Record & lights** |
| Check for updates, Web Console QR code | **Settings → About / Update → Updates** or **Console** |

**Control Center gestures:** In Standard mode, swipe down to open or up to dismiss. The menu follows your finger, then settles based on the distance left. Tapping to close uses a short transition. Other performance modes retain their original timing.

## Web Console

Connect a phone or computer to the same network as the unit and open `http://<deck-ip>:8080`. These are **Web Console** paths. Look under **Performance & Stems** on the **Deck** page. Instructions marked “on the unit” refer to the PRIME 4+ itself.

| To… | Open in the Web Console |
| --- | --- |
| Enable the Roll shortcut | **Deck → Pads, jog wheels & tempo → Shift + ROLL stem layer** (off by default) |
| Assign pads, set the build curve, pitch a vocal repeat or configure Key Play | **Deck → Pads, jog wheels & tempo** |
| Check the current vocal level or preview analyzed bars | **Deck → Vocal Radar & history → Vocal Radar** (first tab) |
| Select two decks, set the relay mode and target cues | **Deck → Vocal Radar & history → Deck pair** |
| Find another track, enable logging or review a set | **Deck → Vocal Radar & history**, then **Next Track**, **Mix History** or **Gig Memory** |
| Save, preview or apply a layout | Expand **Performance scenes** at the bottom of **Deck → Vocal Radar & history** |
| Set up a computer for live Stems and personal streams | **Deck → Stems** |

**Built-in start-up film:** The PRIME 4+ (JC11S) defaults to the **EngineX PRIME 4+ Hatsune Miku theme** without the old version overlay. The silent H.264 film is 1280 × 800 at 20 fps and runs for 9.4 seconds. The main interface can take over as soon as it is ready, before the film ends. Updating keeps your custom selection or disabled film setting. To switch back to the built-in film, choose **Deck → DreamSkin & Boot Animation Studio → Boot Animation → Built-in · Hatsune Miku** in the Web Console, then turn on **Deck → Screen and language → Start-up film**. The change takes effect at the next start.

**Custom start-up image:** In **Deck → DreamSkin & Boot Animation Studio → Boot Animation**, select **Upload Boot Media**. Use **GIF or animated WebP** for motion and **PNG, JPEG or WebP** for stills. The limit is **12 MiB per file**. MP4 and MOV are not accepted. Aim for **1280 × 800 (16:10)** and center important details to allow for cropping. Check that **Custom Upload** is selected. **Preview on Deck** runs for about **4.5 seconds**; touch the screen to stop it early. This is not a file duration limit. Actual display time depends on start-up progress. Revision r4 fixes intermittent flashes of the stock wheat field during a cold start with a custom scene selected.

**On-deck startup error screen:** On the PRIME 4+ (JC11S), this static screen can appear only when the startup guard has decided to switch to the original Engine software in safe mode. Note the code if you see it:

| Code | Meaning |
| --- | --- |
| E01 | The interface did not become ready in time. |
| E02 | Startup failed repeatedly. |
| E03 | Safe fallback: startup protection could not be enabled. The code does not identify the underlying cause. |

The display must be available and still show the boot image or a black background. Startup does not pause for confirmation. The screen disappears as soon as the original interface takes over and may not reappear on subsequent starts after fallback. Turning off the film, missing film assets or the first retry after isolating a Mod do not by themselves trigger this screen.

**Check status and save the report:** On the same network, open `http://<deck-ip>:8080/boot-error`. The console shows **Startup details** only after fallback, but you can open that address directly at any time. It shows startup status and, after fallback, whether a report was saved. It does not show logs or the specific error code. Select **Open console**, sign in and choose **Download boot report** if available before deciding whether to retry. The page does not reset anything automatically. To retry, stop playback, select **Retry EngineX** and confirm. This restarts Engine.

**Optional: apply a full layout.** Stop all decks and release the pads. Under **Performance scenes**, name and save your current settings so you can restore them. Choose **Festival → Preview changes → Apply scene** and confirm. This sets slot 4 to Custom with the same layout on both sides. It also sets Last Word to +7 semitones with Fade out enabled. The defaults below refer to initial settings before applying a scene. Prepare Stems as described below, select that mode on the unit and hold pad 1 for an eight-beat drum build. Release it to hear the live drums again. Applying a scene does not generate Stems.

## Prepare Custom pads from the Web Console

1. **On the unit**, enable Stems and **Profile → Playback → Stem FX → Stems FX Pads**. In the Web Console, leave DSP Guards (`dsp-guards`) on under **EngineX features → Audio and system**.
2. Under **Deck → Pads, jog wheels & tempo**, set a **Pad mode slot** (1–4) to **Custom**. Under **Pads in Custom**, tap a pad and choose its job and length or stem. Both sides share eight assignments unless you turn on **Left and right different**. Multiple Custom slots use the same layout.
3. **On the unit**, load a track with usable Stems and select the corresponding Custom mode. Start playback, unmute the part you want to process and press the pad without Shift. If a pad is dim, check the explanation in the Web Console. Length is per pad; the extra settings apply to all pads of that type.

Build and capture lengths are in **beats**, not bars. With **Quantize** on and a valid grid, the trigger follows **Cue/Loop Quantization**. A slightly late press can snap to the preceding grid line. With Quantize off, the trigger is immediate. Check the track BPM first. Avoid stacking effects on the same part: a new operation can replace the active effect, and a busy part can prevent a relay.

## Stem effects in detail

### AutoBuildUp

Use **Shift + a bottom pad** in the layer, or use a separately assigned Custom pad without Shift. Hold the pad to tighten the drum roll through **1/2 → 1/4 → 1/8 → 1/16 → 1/32 beat**. The other parts keep playing. Choose **4, 8, 16 or 32 beats** for the build. Once it reaches 1/32, it stays there until you release the pad. Release at any point to rejoin the drums at the current playhead.

| Acceleration | Elapsed beats at each change in an eight-beat build |
| --- | --- |
| Even (default) | 2, 4, 6, 8 |
| Late | 4, 6, 7, 8 |
| Early | 1, 2, 4, 8 |

**Space** is off by default. It brings the processed drums up from about 80% level, with a gentle bass cut and short reflections. The effect fades out on release. **Example:** For two bars of drums before a drop in 4/4, select 8 beats and Late. Hold the pad two bars before the drop and release on the downbeat.

### Last Word

Last Word loops the vocal immediately **before** the trigger. It does not detect lyrics or word boundaries. Choose **1/4, 1/2, 1, 2, 3 or 4 beats**. Hold to repeat; release to return to the live vocal.

- **Semitones:** 0 (default), +12, −12, +7 or −5. Only the repeat changes pitch.
- **Fade out:** Off by default. When on, each repeat is about 6 dB quieter. The live vocal returns after six repeats, even if you keep holding. Release earlier to end it sooner.
- **Example:** To catch the last beat of a vocal line, choose 1 beat. Let the singer finish, then press on the next beat. Adjust the trigger or shorten the capture if it catches the wrong syllable.
- **No repeat?** Allow enough uninterrupted playback after a load or seek. Last Word can capture up to 192,000 source sample frames; the first loop of AutoBuildUp can hold up to 96,000. If history is insufficient or a period is too long, the original audio plays instead of a shortened loop.

### Stem Relay

On the unit, open **Profile → Playback → A/B Radar**. In the Web Console, use **Deck → Vocal Radar & history → Deck pair**. Choose two different decks, A and B (D1–D4; default D1/D2). Stem Relay, Double Drop Guide and Vocal Radar share this pair. Start from either deck. “This deck” means the one whose pad you press.

| Assignment | While active |
| --- | --- |
| Vocal, Drums, Bass or Melody | Opens that part on the other deck and mutes it here. The part must be audible here to begin with. Other parts are unchanged. |
| Mashup | Keeps only this deck’s vocal and the other deck’s backing track. Both decks need all four parts. |

Play both internal decks in sync with usable Stems. Both channel faders and the crossfader must let the decks through. The tempos must be within **0.5 BPM** and the beat phases within **1/8 beat**. Avoid scratching or using another effect on a required part. With Quantize on, a relay can wait for the grid. Releasing a momentary pad before that point cancels the pending relay.

By default, hold to switch and release to restore. With **Stem Relay · Latch** on, tap once to start and tap the original pad again to finish. Only one relay can run at a time. Loading another track, stopping playback, losing sync or leaving Custom mode can end it. The relay only tries to restore parts it changed and still controls. It never moves the faders or syncs the decks for you.

## Key Play: play a scale in Key Shift

Enable Key Shift under **Profile → Playback → Key Play** on the unit, or turn on **Shift + HOT CUE: Key Shift** under **Deck → Pads, jog wheels & tempo** in the Web Console. On the unit, press **Shift + HOT CUE** to toggle the mode. Use the physical or on-screen pads. Set **Key Shift Designated Hot Cue** to **Off (Key Only)** to avoid jumping. In whole-track mode, selecting a stored Cue 1–8 also triggers that Hot Cue on pad press.

| Setting | What it does |
| --- | --- |
| Hold | Off by default: a press sets a new key. When on, the newest held pad wins. Release it to return to the previous held note, then release all pads to restore the starting key. |
| Chromatic (default) | Use Parameter or the on-screen arrows for the four existing banks: −7…0, −3…+4, 0…+7 and 0…+8. In the last bank, pads 1–8 give +1…+8; CUE returns to 0 while retaining its transport action. |
| Major / Minor | Pads 1–8 give `0 2 4 5 7 9 11 12` or `0 2 3 5 7 8 10 12` semitones respectively. Chromatic bank changes are disabled in these fixed scales. |
| Glide | Off (default), Short or Long. Whole-track changes step through semitones. In vocal mode only the vocal glides. |
| Vocals only | Off by default. Keeps the backing track in key. Requires the Stems FX pad prerequisites, playback and an unmuted vocal. The designated Hot Cue is ignored until you switch back to whole-track mode. If the vocal is unavailable, it does not shift the whole track instead. |

**Example:** Choose Minor, Hold and Short glide. Disable the target Hot Cue. Hold pad 1, press pad 5 and release it to return to pad 1. To reset pitch without moving the playhead, use the on-screen reset. **Physical CUE still performs its normal transport action.**

## Two-deck guides: you make the launch

### Double Drop Guide

Turn on **Double Drop guide** under **Profile → Playback → A/B Radar** (off by default). Save a Hot Cue at the intended drop on each analyzed track. Set **A · Hot Cue** and **B · Hot Cue** separately (1–8; both default to 1). Play A and leave B paused at its intended start. The unit compares time to the two targets at the current tempos. It uses the local deck header’s Cue Countdown space; the regular countdown need not be enabled.

| Example on screen | Meaning |
| --- | --- |
| D2 in 4b / D2 NOW | Launch D2 in four beats, or now. |
| D2 late 2b | Launching from D2’s current position would be two beats late. Adjust the start point and check again. |
| D2 early / late / SYNC | When both decks play, B will reach its cue early, late or close to A’s cue. This does not engage SYNC. |

**Example:** At 120 BPM on both decks, A has 16 beats left before its drop and B has 8. Wait 8 beats to launch B. The guide does not detect drops, start playback, jump to a cue or change tempo.

### Vocal Radar

Go to **Profile → Playback → A/B Radar** and turn on **Vocal Radar** (off by default). Check the selected decks: D1/D2 by default. If the track is on D3 or D4, select that deck as A or B. Leave vocals unmuted. No Hot Cue or second track is required.

**Official Engine DJ Stems: current level.** During playback, Radar shows a **0–100** vocal level once it can read the current vocal audio. This is neither a probability nor a forecast. A missing reading while paused or waiting for audio is not a measured zero. Radar never edits the official files.

**Matching EngineX analysis: look ahead.**

1. Select **8, 16 (default) or 32 bars**.
2. On either selected deck, load a track with a beat grid and matching vocal analysis. **You can leave the track paused.** Each row shows the available bars or explains what is missing.
3. Read left to right from the current playhead. Each cell covers four beats of A, or of B when only B has data. **Teal** shows vocal activity. Load a second analyzed track to see **red** where vocals overlap strongly. Only bars measured on both decks count toward overlap. Empty cells mean **unknown**, not silence.
4. Close Control Center to see the strip in the existing Cue slot above the waveforms. Narrow headers may show only the strip. **VOX 3 bars** means three bars of analysis are available. **VOX × 1/2** means strong overlap in one of two comparable bars.

**Where the data comes from**

- New EngineX Stems made with this edition’s computer tool include vocal levels every 125 ms. A stock Stems file takes priority; Radar does not borrow analysis from another render.
- For older compatible EngineX files, back up the drive, connect it to your computer and close Engine DJ. Follow the [computer helper instructions](./tools/stems/README.md) to run `drive_stems.py --drive <drive> --radar`. This adds a small `.stems.exvr` file beside each eligible render without replacing the audio or editing the library. Eject the drive before reconnecting it to the PRIME 4+.
- With **Instant Stems**, keep the paired computer online. Only complete bars in the rendered section appear. If you see **Waiting for live Stems**, give the computer time to process the track.

**Web preview:** In **Deck → Vocal Radar & history → Vocal Radar**, use **Refresh** for a snapshot. Refreshing does not turn on the unit’s radar. Expand **Preview only · no changes saved** to try another pair or window without changing your settings. Striped cells mark unknown bars.

**Example:** A is playing, B is paused and their tempos are within 0.5 BPM. With enough analysis for the whole window and a clearer start ahead, **VOX +2 bars** suggests waiting two more bars to launch B. Radar tries delays of up to eight bars. No suggestion does not mean the vocals are clear.

**No header hint?** Return to a local deck view, close the browser or Control Center and exit Loop, Slip, scratching or Cue preview. Reduced visuals can hide hints. For Radar, check the per-deck messages in **A/B Radar**, unmute vocals and check the tempo (40–300 BPM). For Double Drop Guide, both tracks need valid timing, both target cues must still be ahead or at the playhead, and at least one deck must be playing.

## Session history: Mix History and Gig Memory

Open **Profile → Playback → Mix History** on the unit. Both switches default to on and work independently. Only tracks audible on the main output count, not headphone cueing. In the Web Console, open **Deck → Vocal Radar & history → Mix History** or **Gig Memory**, press **Refresh** and expand a record. These are event summaries, not audio recordings or a way to replay commands.

| Tool | When a record qualifies | What you get |
| --- | --- | --- |
| Mix History (Mix Memory) | The outgoing track has played for 8 seconds before a different track enters. They overlap for at least 1 second. The incoming track must reach 8 continuous audible seconds and the outgoing track must stay out for at least one second. | Up to 128 transitions with start/end positions, duration, bars when available, BPM and key. Up to 24 observed changes per mix, including key, loops, Stems, Roll and FX. If recording on the unit, a recording position may appear. |
| Gig Memory | A track with a title plays through the main output for 8 continuous seconds. | Up to 256 plays. In the upper-right corner of library artwork: ● played, ■ another version, ○ recent artist. Matching uses title and artist; missing tags or inconsistent version names can cause misses. |

Mix capture is not limited to the selected A/B pair. Seeking, scratching, reloading or gaps in deck data can interrupt a transition. Old records roll off at the limits. While **Waiting to save…** appears, the write is still pending. Refresh and check **Kept across restarts / Not saved across restarts** for storage status. Delete a single record or clear each list independently. **New set permanently clears both histories.** It does not archive them first.

## Next Track

In the Web Console, open **Deck → Vocal Radar & history → Next Track**. Choose **Auto** for the reference deck (audible first, then playing, then loaded) or D1–D4. To override the reference, expand **Override BPM or key**, enter 30–300 BPM or a key such as `8A` or `Am`, and press **Find tracks**. Overrides affect suggestions only.

| Match by | Relative to the reference |
| --- | --- |
| Faster / Steady / Slower | 0.5–8 BPM higher / within 2 BPM / 0.5–8 BPM lower. Steady is the initial choice. |
| Harmonic | Requires a known key. Matches the same or a compatible key, within ±6 BPM if reference tempo is known. |
| Local | No reference BPM or key required. All modes use local Engine libraries only. |

You get up to five suggestions. The tool checks local files, excludes recognized loaded and played tracks, and ranks repeat artists or other versions lower. Only analyzed, available local tracks qualify. Large libraries use a sampled index of up to 2,048 rows. Scanning can pause when the unit is busy; retry later if you see **Indexing…** or **Partial results**. It does not search online or load a deck. Tempo is not a measure of musical energy.

## Performance scenes

**Save current settings** stores the scene only in the current browser (name: 1–40 characters, up to 16 local scenes). Use **Export JSON** before changing computers, browsers or console addresses. Use **Import JSON** on the other end (16 KB maximum). Import does not apply the scene.

| Preset | Custom pad examples |
| --- | --- |
| Club | Loops, Drum and Vocal Roll, Beat Jump, AutoBuildUp and Last Word |
| Festival | Pads 1–3: 8/16/32-beat builds; 4: Drum Roll; 5–6: Last Word; 7–8: vocal and drum relays |
| Wedding | Hot Cues 1–4, 4- and 8-beat loops, four-beat jumps |
| Scratch | Hot Cues 1–4, whole-track Roll, one-beat jumps |
| Practice | 1-, 2-, 4- and 8-beat loops, 4- or 16-beat jumps; Drop Guide targets Cue 1 and Cue 2 |

Scenes include mode slots, left/right pad assignments, Key Shift / Key Play, build, capture, relay latch, deck pair and the two visual guides. Scenes do not change the **Shift + ROLL** setting. They do not include songs, actual Hot Cue positions, faders, transport, session logs or streaming Stems services. **The Club scene is not the Club performance mode.**

Stop every deck and release all pads. Select **Preview changes → Apply scene** and confirm the differences. If idle is not confirmed, wait a few seconds before retrying. Preview again if settings changed. To return to your original layout, apply the scene you saved earlier.

## Auto Stems for streaming

1. Stop playback and choose **Standard**. On the unit, go to **Profile → Library → Stems**. Set **Stems Processing** to **Auto**, **LAN Computer** or **Server**. Official and On Deck cannot enable Instant Stems.
2. In the Web Console, open **Deck → Stems**, pair a computer capable of real-time neural separation and keep it online. On the unit, turn on **Instant Stems** in the same Stems group.
3. **Auto Stems for streaming** is on by default but cannot enable Instant Stems for you. It pauses in Club, Minimal and Ultra performance modes.

- Only personal tracks already loaded on a deck and fully available as local files qualify. Examples include WebDAV, Subsonic, Plex, SMB, personal OneDrive / Google Drive and eligible OmniSource tracks. Subscription streams are excluded. If a transfer is in progress, wait for it to finish.
- The automatic request uses the existing file and live renderer. It does not start another download, edit the library, unmute vocals or trigger effects. Switching it off stops automatic requests without disabling manual separation. Vocal Radar can use the sections that Instant Stems has already analyzed.
