# PRIME 4+ performance tools (5.4.0.6-r2)

[简体中文](./PRIME4PLUS-performance.zh-CN.md) · **English** · [PRIME 4+ release guide](./README.en.md)

> **Denon DJ PRIME 4+ (JC11S) only.** The on-deck Performance tools entry is new in r2. In r1 the entry was only in the Web Console. The 5.4.0.6 baseline already had Key Shift, Vocal Roll and Drum Roll. These instructions are not a hardware acceptance report.

## Set up directly on the PRIME 4+

Open Control Center and go to **Profile → Playback**. Tap **Open** beside **Performance tools** on the first row. Opening or collapsing the editor does not assign a pad, stop playback or apply a scene. The update keeps your layout.

![Expanded Performance tools in Playback, with all five sections](./docs/assets/screenshots/en/prime4plus-performance-tools.png)

*Playback in the ARM simulator. “Collapse” means the editor is open. Select a section on the second row. Swipe up in Pads to reach the action and assignment button.*

| Section | On the unit |
| --- | --- |
| **Pads** | Pick a physical mode button, side and pad. Assign AutoBuildUp, Last Word, Vocal Roll, Drum Roll, Stem Relay or a standard action. |
| **Key Play** | Set Key Shift, target Hot Cue, hold, chromatic/major/minor scale, glide and vocal-only pitch. |
| **Stem FX** | Enable Stems FX Pads. Adjust build curve, space, last-word pitch and decay. |
| **A / B** | Choose decks, relay latch, Double Drop target cues, Vocal Radar and look-ahead. Choosing the opposite deck swaps the pair. |
| **Memory** | Toggle Mix Memory, Gig Memory and Auto Stems for streams. Full history, recommendations, scenes and computer pairing remain in the Web Console. |

### Try a single pad

1. Stop all decks and release the pads. Note the old mode and pad assignments or save a personal scene in the Web Console first.
2. Open **Performance tools → Pads**. Check the **Physical mode button** (1–4 from left to right) and **Edit pad** (1–8). If no button is Custom, the editor starts at button 4 and pad 1 without saving anything.
3. Choose **Performance pads → AutoBuildUp → 8**. Check the old and new actions, then tap **Set Custom + assign**, or **Assign pad** if the button is already Custom. To activate an existing map without editing any pads, tap **Set Custom** beside the mode button instead. All Custom buttons use the same map. The two sides share it unless **Separate left and right pads** is enabled.
4. In **Stem FX**, turn on **Stems FX Pads**. Leave DSP Guards enabled. Play a track with prepared Stems and audible drums.
5. Return to the waveform. **With Shift released, tap the physical mode button you picked, then hold the assigned physical pad.** Release to return to the current position in the track. Custom tiles on the screen are indicators. Pads 5–8 in regular Stems mode still use Echo.

**Want to check without remapping?** Open **Key Play** and look for the scale and pitch glide controls. When Key Shift is enabled, press **Shift + HOT CUE** and use **PARAMETER** in Chromatic to reach 0…+8. Pads 1–8 shift +1…+8 semitones. The physical CUE button retains its transport action.

**Missing controls or no effect?**

- If the Web Console shows **v5.4.0.6 r1**, check **Settings → About / Update** for the r2 release from this fork. The base version alone does not identify the revision. No factory reset is needed.
- Check **Settings → Device → Performance Mode**. Ultra omits the full interface. Minimal hides deck hints. For Stem FX, return to **Standard** when stopped and follow any restart prompt. If Stems remains inactive after leaving Club, restart Engine after your set.
- Check that the chosen mode button is Custom, the pad has an assignment, and you selected the mode on the correct deck layer. Check Stems FX Pads, DSP Guards, and the state of the target stem. With Quantize on, the effect follows the beat grid.

## Web Console

Connect a phone or computer to the same network as the unit and open `http://<deck-ip>:8080`. These are **Web Console** paths. Instructions marked “on the unit” refer to the PRIME 4+ itself.

| To… | Open in the Web Console |
| --- | --- |
| Assign pads, set the build curve, pitch a vocal repeat or configure Key Play | **Deck → Jog wheels, tempo, pads** |
| Select two decks, set the relay mode and target cues, or enable logging | **Deck → Performance tools → Deck pair / Session history** |
| Find another track, check the vocal forecast or review a set | **Deck → Performance tools**, expand **Live tools & set history** and select a tab |
| Save, preview or apply a layout | **Deck → Performance tools → Performance scenes** |
| Set up a computer for live Stems and personal streams | **Deck → Stems** |

**Optional: apply a full layout.** Stop all decks and release the pads. Under **Performance scenes**, name and save your current settings so you can restore them. Choose **Festival → Preview changes → Apply scene** and confirm. This sets slot 4 to Custom with the same layout on both sides. It also sets Last Word to +7 semitones with Fade out enabled. The defaults below refer to initial settings before applying a scene. Prepare Stems as described below, select that mode on the unit and hold pad 1 for an eight-beat drum build. Release it to hear the live drums again. Applying a scene does not generate Stems.

## Prepare Custom pads from the Web Console

1. **On the unit**, enable Stems and **Profile → Playback → Stems FX Pads**. In the Web Console, leave DSP Guards (`dsp-guards`) on under **EngineX features → Audio and system**.
2. Under **Jog wheels, tempo, pads**, set a **Pad mode slot** (1–4) to **Custom**. Under **Pads in Custom**, tap a pad and choose its job and length or stem. Both sides share eight assignments unless you turn on **Left and right different**. Multiple Custom slots use the same layout.
3. **On the unit**, load a track with usable Stems and select the corresponding Custom mode. Start playback, unmute the part you want to process and press the pad without Shift. If a pad is dim, check the explanation in the Web Console. The extra settings for AutoBuildUp and Last Word appear after you assign those jobs. Length is per pad; the extra settings apply to all pads of that type.

Build and capture lengths are in **beats**, not bars. With **Quantize** on and a valid grid, the trigger follows **Cue/Loop Quantization**. A slightly late press can snap to the preceding grid line. With Quantize off, the trigger is immediate. Check the track BPM first. Avoid stacking effects on the same part: a new operation can replace the active effect, and a busy part can prevent a relay.

### AutoBuildUp

Hold the pad to tighten the drum roll through **1/2 → 1/4 → 1/8 → 1/16 → 1/32 beat**. The other parts keep playing. Choose **4, 8, 16 or 32 beats** for the build. Once it reaches 1/32, it stays there until you release the pad. Release at any point to rejoin the drums at the current playhead.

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

Under **Performance tools → Deck pair**, choose two different decks, A and B (D1–D4; default D1/D2). Stem Relay, Double Drop Guide and Vocal Radar share this pair. Start from either deck. “This deck” means the one whose pad you press.

| Assignment | While active |
| --- | --- |
| Vocal, Drums, Bass or Melody | Opens that part on the other deck and mutes it here. The part must be audible here to begin with. Other parts are unchanged. |
| Mashup | Keeps only this deck’s vocal and the other deck’s backing track. Both decks need all four parts. |

Play both internal decks in sync with usable Stems. Both channel faders and the crossfader must let the decks through. The tempos must be within **0.5 BPM** and the beat phases within **1/8 beat**. Avoid scratching or using another effect on a required part. With Quantize on, a relay can wait for the grid. Releasing a momentary pad before that point cancels the pending relay.

By default, hold to switch and release to restore. With **Stem Relay · Latch** on, tap once to start and tap the original pad again to finish. Only one relay can run at a time. Loading another track, stopping playback, losing sync or leaving Custom mode can end it. The relay only tries to restore parts it changed and still controls. It never moves the faders or syncs the decks for you.

## Key Play: play a scale in Key Shift

Under **Jog wheels, tempo, pads**, turn on **Shift + HOT CUE: Key Shift** to reveal Key Play. On the unit, press **Shift + HOT CUE** to toggle the mode. Use the physical or on-screen pads. Set **Key Shift Designated Hot Cue** to **Off (Key Only)** to avoid jumping. In whole-track mode, selecting a stored Cue 1–8 also triggers that Hot Cue on pad press.

| Setting | What it does |
| --- | --- |
| Hold | Off by default: a press sets a new key. When on, the newest held pad wins. Release it to return to the previous held note, then release all pads to restore the starting key. |
| Chromatic (default) | Use Parameter or the on-screen arrows for the four existing banks: −7…0, −3…+4, 0…+7 and 0…+8. In the last bank, pads 1–8 give +1…+8. |
| Major / Minor | Pads 1–8 give `0 2 4 5 7 9 11 12` or `0 2 3 5 7 8 10 12` semitones respectively. Chromatic bank changes are disabled in these fixed scales. |
| Glide | Off (default), Short or Long. Whole-track changes step through semitones. In vocal mode only the vocal glides. |
| Vocals only | Off by default. Keeps the backing track in key. Requires the Stems FX pad prerequisites, playback and an unmuted vocal. The designated Hot Cue is ignored until you switch back to whole-track mode. If the vocal is unavailable, it does not shift the whole track instead. |

**Example:** Choose Minor, Hold and Short glide. Disable the target Hot Cue. Hold pad 1, press pad 5 and release it to return to pad 1. To reset pitch without moving the playhead, use the on-screen reset. **Physical CUE still performs its normal transport action.**

## Two-deck guides: you make the launch

### Double Drop Guide

Turn on **Double Drop Guide** under **Performance tools** (off by default). Save a Hot Cue at the intended drop on each analyzed track. Set **A · Hot Cue** and **B · Hot Cue** separately (1–8; both default to 1). Play A and leave B paused at its intended start. The unit compares time to the two targets at the current tempos. It uses the local deck header’s Cue Countdown space; the regular countdown need not be enabled.

| Example on screen | Meaning |
| --- | --- |
| D2 in 4b / D2 NOW | Launch D2 in four beats, or now. |
| D2 late 2b | Launching from D2’s current position would be two beats late. Adjust the start point and check again. |
| D2 early / late / SYNC | When both decks play, B will reach its cue early, late or close to A’s cue. This does not engage SYNC. |

**Example:** At 120 BPM on both decks, A has 16 beats left before its drop and B has 8. Wait 8 beats to launch B. The guide does not detect drops, start playback, jump to a cue or change tempo.

### Vocal Radar

1. **Prepare analysis for both tracks.** Use this branch’s computer-side `tools/stems/drive_stems.py` to create EngineX Stems containing a vocal level every 125 ms. The tool may skip existing files. Audible Stems alone do not guarantee analysis. If a native Stems file takes priority, Radar will not borrow analysis from a different EngineX render. Instant Stems alone does not create this data.
2. Turn on **Vocal Radar** under **Performance tools** (off by default). Set **Look ahead · Bars** to 8, 16 (default) or 32. Each cell in the deck header represents four beats of A. Teal means prominent vocals on that deck; red means strong overlap. **Live tools & set history → Vocal Radar** shows a Web snapshot with A, B and Overlap rows. Temporarily change the pair or window there and press **Refresh** for a new snapshot. This does not change the saved deck pair.
3. **Example:** A is playing, B is paused and their tempos are within 0.5 BPM. If an overlap is predicted and a clearer window exists, **VOX +2 bars** suggests waiting two more bars to launch B. Radar tries delays of up to eight bars. No delay suggestion does not mean the vocals are clear.

**No header hint?** Check that both decks have valid timing and position data and at least one is playing. For Drop Guide, neither cue should be behind its playhead. Radar does not require Hot Cues. Return to a local deck view with enough header space. Close the browser or Control Center and exit loop, Slip, scratching or cue preview. Reduced visuals can hide the guides. Radar also needs unmuted vocals, matching analysis, tempos of 40–300 BPM and enough time left on both tracks for the whole forecast. Try eight bars near the end. Missing data is not silence.

## Session history: Mix Memory and Gig Memory

Both switches under **Performance tools → Session history** default to on and work independently. Only tracks audible on the main output count, not headphone cueing. Under **Live tools & set history**, choose the corresponding tab, press **Refresh** and expand a record. These are event summaries, not audio recordings or a way to replay commands.

| Tool | When a record qualifies | What you get |
| --- | --- | --- |
| Mix Memory | The outgoing track has played for 8 seconds before a different track enters. They overlap for at least 1 second. The incoming track must reach 8 continuous audible seconds and the outgoing track must stay out for at least one second. | Up to 128 transitions with start/end positions, duration, bars when available, BPM and key. Up to 24 observed changes per mix, including key, loops, Stems, Roll and FX. If recording on the unit, a recording position may appear. |
| Gig Memory | A track with a title plays through the main output for 8 continuous seconds. | Up to 256 plays. In the upper-right corner of library artwork: ● played, ■ another version, ○ recent artist. Matching uses title and artist; missing tags or inconsistent version names can cause misses. |

Mix capture is not limited to the selected A/B pair. Seeking, scratching, reloading or gaps in deck data can interrupt a transition. Old records roll off at the limits. While **Waiting to save…** appears, the write is still pending. Refresh and check **Kept across restarts / Not saved across restarts** for storage status. Delete a single record or clear each list independently. **New set permanently clears both histories.** It does not archive them first.

## Next Track

Open **Live tools & set history → Next Track**. Choose **Auto** for the reference deck (audible first, then playing, then loaded) or D1–D4. To override the reference, expand **Override BPM or key**, enter 30–300 BPM or a key such as `8A` or `Am`, and press **Find tracks**. Overrides affect suggestions only.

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

Scenes include mode slots, left/right pad assignments, Key Shift / Key Play, build, capture, relay latch, deck pair and the two visual guides. They do not include songs, actual Hot Cue positions, faders, transport, session logs or streaming Stems services. **The Club scene is not the Club performance mode.**

Stop every deck and release all pads. Select **Preview changes → Apply scene** and confirm the differences. If idle is not confirmed, wait a few seconds before retrying. Preview again if settings changed. To return to your original layout, apply the scene you saved earlier.

## Auto Stems for streaming

Open **Deck → Stems** and check the computer status. Pair a computer capable of real-time neural separation, keep it online and switch on **Real-time Stems (Instant)**. **Auto Stems for streaming** is on by default but cannot turn Instant Stems on for you. It pauses in Club, Minimal and Ultra performance modes.

- Only personal tracks already loaded on a deck and fully available as local files qualify. Examples include WebDAV, Subsonic, Plex, SMB, personal OneDrive / Google Drive and eligible OmniSource tracks. Subscription streams are excluded. If a transfer is in progress, wait for it to finish.
- The automatic request uses the existing file and live renderer. It does not start another download, edit the library, unmute vocals or trigger effects. Switching it off stops automatic requests without disabling manual separation. Vocal Radar still requires a Stems file with analysis.
