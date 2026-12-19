# Color FX new-engine rollback

Switch **Profile → Playback → Color FX Engine** to **Classic**. The Web Console exposes the same switch as `colorFxEngine=classic`. Both paths write `color_fx_engine=classic` to `/data/enginex/ui/settings.conf`, and the hook applies it on its normal settings poll without a reflash or reboot.

If a new processor cannot be created or prepared, or the measured render rate is outside 22.05–96 kHz, that channel falls back automatically to its classic twin when one exists and to stock Color FX otherwise. A missing post-fader node also falls back to the main node or stock path.

The switch does not modify boot, recovery, kernel, firmware, library, or user media partitions. Stored new-only styles remain valid settings. Classic mode displays the classic list and plays a stored new-only style through stock behavior until the style is changed.

## What a DJ hears when a latency effect starts or stops

Pitch and Auto Tune report a latency of about 20 to 40 ms (885 to 1924 samples at 48 kHz); every other new processor reports none. Their dry path is the input delayed by that latency, so turning one on or handing the channel back to stock moves the audio in time by that amount.

- **Start:** the processor plays silently for its latency first (its delay line is empty and would otherwise fade in silence), then the 30 ms crossfade from the dry or stock signal begins. The first sound of the effect arrives about 20 to 70 ms after the knob leaves the centre band.
- **Stop:** when the knob is back in the centre band the processor keeps playing until its output has stayed within -90 dBFS of its own delayed input for 250 ms (a Reverb or Space tail is never cut), then a 30 ms crossfade returns the channel to stock and the processor stops running, so the CPU cost is back to zero. The crossfade carries the time shift: for 30 ms the delayed and the undelayed copy of the music are mixed (a short comb-filter colour, no click) and afterwards the audio is on time again.
- **Never slewed:** no step limiter touches the dry or stock signal during a handover; the crossfade is a plain sum-to-one mix.
- A post-fader style (Echo, Dub Echo, Reverb, Space) handed back to stock while the knob is still off centre eases stock's own pre-fader effect back in over the same 30 ms, so the processor's input does not jump.
