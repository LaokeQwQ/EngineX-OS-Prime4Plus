# Maestro DMX Studio

A community lighting mod for EngineX OS. Run lighting from a standalone DJ player using shows stored on a MaestroDMX controller. One player sends OSC. Maestro reports its current show and cue over MCP.

## Check compatibility before installing

EngineX OS newer than 5.4.0.4 r3 has everything the Mod needs built in: the **MaestroDMX** tab in the Control Center appears while the Mod is on, and the players share each track's light tag and named markers with it. On older versions the Mod installs, but the tab is missing. The panel is in English. The author tested earlier versions on a Denon SC6000. Other models are not tested with a MaestroDMX yet.

Deck Follow uses the master/lead deck unless a MIDI fader mapping is configured. On two linked players, both need an EngineX OS version with this support for tags from the second player's own drive.

For firmware without the built-in tab, `tools/mods/build_maestro_mod.py` can still build a private package from that deck's own UI pack (`--sc6000-5401-packs`, `--sc6000-r2-packs`, `--prime4-r2-packs`). Those packages also add a lamp to the performance screen, and on the original PRIME 4 (JC11) **Decks → Internal mixer** shows the four channel faders. They contain Engine's files and must never be published.

## First show

1. Put the sending deck and MaestroDMX on the same wired network. Prepare at least one show on Maestro.
2. In the player's web console, open Mod Hub, download Maestro DMX Studio, upload it and enable it. For setups migrating from the older shared-ID build, follow the migration instructions in the guide below.
3. On the player, open **Control Center → MaestroDMX → Settings**. Check **Mod version** in the **Maestro** section at the top to verify the running lighting helper. **Unavailable** means the panel has no version from the helper yet. Enter the controller's IPv4 address. The default OSC port is 7672 and the MCP feedback port is 8888.
4. Choose a show on the Tags page and map it to an alias, for example `warmup`. Put `[licht:warmup]` in a track comment and sync the track through Engine DJ. Choose a timed fallback show if you want untagged tracks to start it.
5. Turn on **Send shows to Maestro**, play the tagged track and check the confirmed show on the Show page. On a fresh public install OSC starts disarmed. Applying settings from an earlier installation can restore the user's choices.

## Live controls on the sending player

Open **Control Center → MaestroDMX → Live**. A private build with the lamp in the performance screen’s status bar opens the same controls from there, and **Back to deck** closes them. Enable OSC on the single sending player. The panel sends lighting commands directly to Maestro over Ethernet. Optional Xone mixer MIDI still selects the audible deck.

**Live** opens **Shows**, which displays your favorites for the connected controller. On first use, tap **Edit favorites** to see all its shows. Tap a show to add or remove its star, then tap **Done**. In the favorites view, tap a show to start it. Maestro confirms the selected show before the helper starts its first cue. **Manual takeover** indicates confirmed playback. Track changes and markers leave the chosen show active until you tap **Resume Deck Follow**. This choice survives closing the panel and restarting the helper. The master brightness is displayed alongside the show; a show selection preserves the current level.

**Cues** fits every cue of the selected show on one screen, in show order. The grid highlights the active cue as soon as Maestro reports it. With OSC enabled, tap any cue to start it even while the deck is stopped. The panel displays a message if Maestro is late to confirm the change. **Motion**, **Wash** and **Environment** control zones 1, 2 and 4. A hand cue or zone edit suspends Deck Follow until the next lighting marker, a change of audible track or **Resume Deck Follow**. Shows with no markers can still advance according to their own cue durations. The Motion and Wash faders adjust their own zone. In Environment, **Master (all zones)** sets the brightness of the entire rig, including when a track is paused. The master value comes from Maestro when feedback is available.

Tap the **Smoke** button once to switch the fog trigger. A solid green **Smoke on** means on. Tap it to switch off. **Smoke off** means off. The button works while the DJ deck is stopped. **sent** means the helper sent the command and is waiting for Maestro to confirm the trigger state. If the state is unknown, the button reads **Turn smoke off**. Tap it to send an explicit off command, then tap again to turn fog on.

Hold **Hold strobe** or **Hold blackout** for a momentary effect. These controls use Maestro’s existing trigger assignments. A lost button release expires in the helper within about one second, provided the helper is running and Maestro can receive the release over the network. Maestro must be playing for its triggers to affect the lights.

## Cue timing

Append a code such as `[L:F02]` to a hot cue or saved loop name to select a matching holding cue in a shared show. For a dedicated show, install a plan for the recording on the sending player. With a compatible gateway, Deck Follow uses the playing position after hot-cue jumps, loops and pitch changes. Optional mixer MIDI can select the audible deck from its channel faders.

The supplied helpers target Linux armv7 and arm64. Development and live integration checks have focused on the Denon SC6000. For wiring, migration, track preparation and troubleshooting, see the [detailed guide](DMX-Studio-guide.md#maestrodmx-setup).
