# PX effects in the native FX selector

This branch enables PX only on JC11 PRIME 4, Engine 5.3.0 armhf, BuildID `be537e908121e76164ddbbf9730d472ba0b8f9d4`, whose rootfs reports `hasDJFx=true`. JP07 reports `hasDJFx=false` and `hasNHFx=false`; PX is not installed there. JP07 keeps the dfdef97 global Color FX Style menu, master DSP and settings. JP08, 5.0.4 and sclive4 also retain the original master DSP. Both architectures compile the frozen dfdef97 master source through `pioneer_master.h`; AZ04 keeps its existing behavior. Only the selector-capable scope bypasses master Color FX, hides its legacy menu and removes old `pioneer_fx=` lines.

Update (5.3.0.5): `settings.conf` no longer drives the master Color FX on any board. `pioneer_fx=` is now the style of each channel's `FILTER` knob on the armhf all-in-ones: the hook wraps `SweepFxControl::setValue` (a jump over its prologue for direct callers, plus its vtable slot 4, because the Value observer and `setType` call it through a devirtualized guard that skips a prologue-only hook) and `ChannelSweepFx::process` (5.3.0, JC11 / JC16 / JP11 / NH08: `0xd8ba3c`, `0xec127c`; 5.3.0-sclive4, JP21 / JP20 / JC11S / JP11S / NH08S / NH10: `0xd9619c`, `0xecdbd4`), keeps stock inside its centre band (0.495–0.505) and with the style `Off`, and writes `/run/enginex-colorfx.ready`, which the UI pack and `pkg/webui` check before showing `Color FX Style`. On PRIME 4 the stored style is kept next to PX; the PX migration only drops it on a PX board without that marker.

Cost of the Color FX channel knobs: the audio thread is untouched by the slot patch (`hook_cfx_process` is the same code), browsing and inserting a disk cost nothing, and the control thread pays one extra indirect call per knob or type event. No lighter way was available: Engine has no per-channel Color FX style, QML can only change what the screen shows, and reading the knob from the audio thread needs a link from the audio node to its control that has not been found in the binary.

The selector retains the 26 stock entries and appends Spiral (PX), Pitch Echo (PX), Slip Roll (PX), Dub Echo (PX), and Space (PX). Flanger is the carrier because its process entry is already guarded by an exact build/prefix match, it has native Parameter/Mix controls, and its instances belong to individual FX units. Choosing the original Flanger or another original entry clears the route before native selection.

## Controls and identity

One controller per unit lives in EmbeddedMain. Several rendered DJFx widgets can refer to the same unit; they share that controller. The physical encoder adapter consumes the original decoded JogOutput magnitude, forwards Scripted Plus/Minus/Accept actions, and falls back to the original target when no ready controller exists. These are nonpersistent Planck properties created with createProperty, so the bridge works across QML contexts without relying on a shared JavaScript singleton.

A POST to the existing UI API writes an atomic transient command with a 750 ms expiry. A separate FX mutex queues ordinary overlapping requests for up to 250 ms without blocking saved settings; cancelled/timed-out unread requests are removed. The versioned heartbeat lives in `/run/enginex-fx-selector.ready` (tmpfs) and identifies JC11. Installation requires a successful readiness write; otherwise the original master/menu remain active. Old or other-product markers cannot trigger setting migration. Migration writes mode 0644 and syncs before the atomic rename, matching the settings writer. The C polling worker publishes the route and a matching acknowledgement before QML writes the carrier Type. QML then sends two distinct float Mix challenges, separated by 40 ms, and restores the displayed Mix. Their unit bits are disjoint; both must reach the same native owner in the same command generation. Consumed challenges never reach stock DSP. A normal Mix event completes activation. Missing, reordered, interrupted or ambiguous bindings retain stock output.

The event handler owns a ChannelDJFx. While processing that live event, the hook validates its vtable and looks for the uniquely named Flanger in that owner's bounded EffectCollection. The process hook subsequently compares the actual effect instance pointer and one of the two owner-embedded processor buffer-array addresses; it does not scan the heap, infer ownership from call order, or dereference cached owners on other render threads. The ChannelDJFx destructor invalidates routes and deferred native-Mix restoration before freeing its handlers. Native Type change/switch events also invalidate the binding.

Selector delay banks use explicit DIRTY/PREPARING/READY/LIVE ownership. The ordinary polling worker clears and pre-faults only DIRTY banks; the audio callback atomically acquires a READY bank and releases the old bank after its 256-frame crossfade. It never clears a delay buffer. A rapid selection retains the current mode until a spare is ready (up to one 80 ms poll); without a prepared bank while native override is active, it leaves the input sample-exact dry and does not invoke the original Flanger. Off/on events invalidate the audio epoch so a resumed instance starts with fresh delay/roll state. ENABLE alone preserves the epoch, avoiding an extra software reset during channel reassignment; native assignment/tail behavior still needs hardware verification. Smoothers flush tiny recursive values and Wet=0 bypasses only after the smoothed Wet drops below 1e-6.

The custom DSP owns Wet/Dry. After recording the physical Mix value, its stock carrier processor receives unity Mix, avoiding a second wet/dry blend. Returning to stock restores the recorded Mix on the original DSP thread, including when selecting the already active stock Flanger produces no Type event. DSP state is fixed storage per unit/instance, with nonblocking atomic ownership, two banks and a 256-frame wet crossfade. Settled Wet=0 preserves every input sample bit. The audio path allocates nothing, locks nothing and calls no libm functions.

**Where the controls come from (#342).** Up to 5.3.0 Engine sent `ChannelDJFxEvents::RateChange` (an unsigned index 0–10) and `ParameterChange` to the unit's `ChannelDJFx`, and the hook listened to their dispatchers. Engine 5.4.0 and 5.4.0-sclive4 build neither event any more: both type infos are there, no vtable refers to them. An effect gets its `Effects::Parameters` when it is built and the controls write straight into the effect object, so on 5.4.0 only Wet/Dry (`MixChange`) reached PX and every PX effect ran at Rate 0.5 and Parameter 0 on every board. The Flanger's audio callback now reads the words of the Flanger it is called for (`px_stock_controls`):

| Offset in `Effects::Flanger` | Value | Written by (5.4.0 / 5.4.0-sclive4) |
| --- | --- | --- |
| `+0x1e4` | sample rate of the unit (44.1 kHz on a PRIME GO) | prepare, `0xfed264` / `0xfff198` |
| `+0x204`, `+0x208` | BPM of the channel, beats (1/16 … 32) | their setters, `0xfd4d74`, `0xfd4e7c` / `0xfe81d4`, `0xfe82dc` |
| `+0x21c` | Feedback 0 … 1 (target of the smoother at `+0x210`) | the smoother's setter, `0x17d5a9c` / `0x186043c` |
| `+0x70`, `+0x110`, `+0x11c`, `+0x13c` | FX Frequency: off, low-pass, 2v, 2(v − 0.5) | `djfx::DualFilter` at `+0x68`, `0x17d5b8c`, `0x17d5c24` / `0x1823a8c`, `0x1823b24` |

`px_layout_sites` compares the nine store instructions that name these offsets before PX is installed; one that differs leaves PX off. The two event hooks stay for a carrier without these words (the unit tests).

**The number under Beats is the time one hears.** `1/16, 1/8, 1/4, 1/2, 3/4, 1, 2, 4, 8, 16, 32` beats at the channel's BPM are the echo time of Spiral, Pitch Echo and Dub Echo (10 ms to 4 s), the piece Slip Roll records and repeats (up to 4 s) and one sweep of the Jet Flanger (`sc_pfx_instance.beat_ms`, `pioneer_ms.h`). Space has no time: Beats stays its tone, dark below 1 beat, bright above. A new echo time is a crossfade between two taps, a new Slip Roll length a 64-sample crossfade between two loops, a new sweep time changes the speed and not the position. The pitch shifters read half a window later than before, so the middle of an echo is on the beat. Stock gives an effect its own Beats when it is chosen; the Flanger's 16 would bring an echo in after eight seconds, so the controller sets the PX effect's own (Spiral 1, Pitch Echo 1, Slip Roll 1/4, Dub Echo 1/4, Space 1, Jet Flanger 4) and gives the stock Flanger 16 back.

**Where the panel has them.** One Time knob: turn for Beats, push for Feedback, push again for Frequency (PRIME GO, PRIME GO+, PRIME 2, SC LIVE 2, SC LIVE 4). PRIME 4 and PRIME 4+ have the BEAT −/+ buttons for Beats, the Time knob for Feedback and a Frequency knob. The bar on the screen shows all three and is not touchable on these decks. On SC LIVE 2 and SC LIVE 4 every channel and Main reach the same one effect: the knob moves it once, but the view's own `incValue`/`decValue` moves it once per channel, so the controller steps the starting beats through one channel's `IncrementBeats`/`DecrementBeats` there (`scFxOneUnit`).

**Feedback** is the number of repeats of Spiral, Pitch Echo and Dub Echo, the tail of Space and the resonance of the Jet Flanger. Slip Roll has no use for it. **Frequency** filters what the effect adds, with stock's 2-pole corners (below the middle "< f Hz", above "> f Hz", 60 Hz … 18.2 kHz); the dry part stays whole, as with the stock effects.

`tools/az01-packer/px-controls-sandbox.sh` moves the controls on a board's real Engine and measures the sound card output against the deck's BPM.

**Space on a Beat FX unit (#518).** The same Space DSP also serves the Color FX `FILTER` knob, where the knob's distance from its centre sets how much wash is added to a track that stays in place. A Beat FX unit has Wet/Dry for that and its Rate sits at the centre by default, so the selector sets `sc_pfx_instance.beat_fx` and gets the wash alone, with a make-up over the Rate travel. Rate still tilts the wash (warm below 1 beat, bright above it). The Color FX and master paths leave the flag at 0 and are bit-identical.

A timeout can still race a command already being processed: expiry and removal prevent unread stale requests, but do not prove cancellation after the worker has begun applying a reused route. A complete two-phase commit is deferred. The native destructor hook (Engine's main thread, at quit) waits for the selector gate (below) and drops the owner's routes, challenge words and recorded state under it before it returns, so no audio block, hook or later claim can still use that owner once it is freed (past 1 s it clears them without the gate and counts it); whether Engine ever destroys a ChannelDJFx while its own audio thread renders it is outside this hook.

## Route state machine (#502)

Several FX units can expose one native ChannelDJFx owner (the shared carrier on SC LIVE 4 JP21 and the other shared-single boards): one Flanger instance, one pair of processor buffers, one stock Mix. Whether that stock Mix holds unity is a fact about the owner, so it must move with the owner, not stay with the route that set it. Every route flag changes only in `tools/ui-mod/fx_selector.h`; `engine_ui_hook.c` supplies the native operations (`struct sc_pfx_native`: carrier lookup, active-effect check, the original Mix target, buffer addresses, Rate and FilterCutoff caches) and forwards what the header decides.

Route words: `route` (generation and mode, written by the polling worker), the challenge words, `owner` (the owner proven by the latest completed challenge of this selection), `bound`/`effect`/`input_a`/`input_b` (the binding the audio callback matches), `native_owner`/`mix_handler` (the owner and Mix handler this route last drove), `native_override` (this route has put unity into that owner's stock Mix and holds the user's Mix in `mix`) and `restore_mix` (ask the owner's audio callback to give the stock Mix back).

Rules, checked after every step by `test_route_state_matrix`:

- R1, one owner, one route: at most one route names an owner in `owner` or `native_owner`. The unit whose handshake completed last owns it.
- R2, the override is the truth: `native_override` is 1 exactly while the stock Mix of `native_owner` holds unity because of this route. Unity is never left without a route that will give it back.
- R3, restoration only when leaving PX: `restore_mix` is set only for a route that left PX (stock, re-armed, unbound) while holding the override, and never stays set on a route bound to its PX selection.
- R4, one audible route: the audio callback renders PX only through the single bound route of its effect and buffers, and only while that route holds the override. Otherwise the stock effect plays at the user's Mix.

| Event (thread) | Required result |
| --- | --- |
| PX on a unit already bound to its proven carrier (worker) | Mode changes in place; every other word unchanged; no stock gap |
| PX or stock on an unbound unit, or stock on any unit (worker) | New generation, challenge armed for PX, `owner` and `bound` cleared; `native_owner`/`effect`/`mix_handler` kept; with the override held, `restore_mix` is set |
| Handshake completes on owner O (event) | If the unit last drove another owner, that owner's stock Mix is restored now. Its own pending restoration is cancelled. Every other route naming O is retired: unbound, identities cleared, and an override it held moves to this route with the user's Mix (the carrier stays at unity, nothing restores stock Mix underneath). An alias's own open handshake stays open. Then the carrier is looked up: none means the moved unity is given back now and the unit stays stock; else the unit binds |
| Normal Mix event on O (event) | The live route on O (bound, carrier active) records the value, takes the override and stock receives unity. Otherwise stock receives the value and every route naming O records it and drops override and restoration |
| Audio callback of the carrier (audio) | Pending restorations for this effect are applied first (the stock Mix gets the recorded Mix once), then the single bound route renders PX if it holds the override, else stock renders |
| Type change or switch on O (event) | Every override on O is restored at the event, then routes owned by O are unbound |
| Owner destroyed (event) | All words naming it are cleared without calling it; an open handshake of a unit stays open for the next owner |
| Off/on (event) | Reset epoch only |

### Gate between the audio callback and the control hooks

The table above is per whole event, and every transition in it runs whole: one gate word (`sc_pfx_gate`: free, audio or control) serializes all selector state. There is no queue, and on the render threads nobody ever waits for the gate.

**Which threads (evidence on a real JP21 Engine in the sandbox, `evidence-r8`, `evidence-r9`).**
- The DSP events run on Engine's real-time render threads, all SCHED_RR 49, like `hook_flanger`:
  - the Flanger owner's Mix and FilterCutoff on AudioDuplex, the thread that renders that Flanger;
  - Type change, Enable and Turn on/off on AudioDuplex and AudioRenderer2-4, once per channel.
- The ChannelDJFx destructor runs on Engine's main thread (SCHED_OTHER), only at Engine's orderly quit. By then the render threads have stopped calling the Flanger and delivering its events (0.7 s before, no overlap).

Hence the project's audio rule (#237) holds for every hook: no allocation, lock, wait, spin-wait, sleep or I/O.

- **Try, never wait.** Every party tries the gate once (one CAS).
  - Whoever takes it first applies the desired state others left (`sc_pfx_drain`), then does its own work, and applies it again before letting go.
  - If more was left meanwhile, it re-takes the gate and applies that too, at most `SC_PFX_RELEASE_ROUNDS` (4) times (`sc_pfx_gate_release_drain`). The work per hold is bounded: at most 4 passes over 6 handshake stages and 16 desired-state slots.
  - The audio callback takes the gate for its whole Flanger block. If the gate is busy, or a destruction waits for it, the block is left dry, never stock at unity.
- **Desired state, coalesced.** A control hook that finds the gate busy records its operation and returns without forwarding:
  - **Mix:** per owner, the latest user Mix. Only the latest reaches stock or the route; the earlier ones are superseded.
  - **Intent:** per owner, the latest PX intent: a claim of unit u in route generation g, or "left PX" for a Type change. The later one wins: a claim then a Type change leaves PX, a Type change then a claim is PX.
  - **Handshake stage:** per unit, the stage reached: first challenge, completed, or cancelled by a normal Mix in between. A second challenge counts only after a first one of the same owner and generation, as under the gate.

  Whoever takes the gate next applies them in an order that reproduces every order they can have arrived in:
  1. the handshake stages;
  2. then each owner's intent (a claim keeps its generation check: a unit re-armed meanwhile waits for its new challenge);
  3. then its latest Mix.

  After recording, the hook tries the gate once more. Either it applies the state itself, or the holder looks at `sc_pfx_pending` after letting go (sequentially consistent), so state is left behind only after a holder used its 4 rounds. Even then the next holder applies it before it renders or acts, and the explorer saw it in none of its runs.
- **Type change with the gate busy.** The part that cannot wait runs at once, lock-free:
  - the owner's routes are unbound;
  - the stock Mix is given back exactly once, with the owner's latest Mix if one is still recorded. Whoever moves `native_override` from 1 to 2 applies it, and clears it only after the stock call (`SC_PFX_RESTORING`), so no newer Mix lands before the older value.
  - That give-back is the only stock call the busy Type change makes (`test_busy_type_one_stock_call`). A recorded Mix that no give-back carried stays recorded: stock is not at unity then, and the next holder makes its one call.

  The new stock effect renders on that thread right after the event, so it never renders at unity. A holder applying this owner's Mix meanwhile sees the routes unbound, or its post-check (`sc_pfx_unity_check`) gives the Mix back. Unbinding the aliases is recorded as the owner's intent.
- **Owners PX does not involve take no gate.** If no handshake is open, no route naming the owner is bound or holds or owes its stock Mix, and nothing is recorded or being applied for it (`sc_pfx_involved`, pointer compares only), its Mix forwards to stock unchanged.
  - The forward is announced in `sc_pfx_bypass`, and `sc_pfx_arm` (the poll worker) waits for those forwards after it opens a handshake, so none lands after a claim.
  - Stock-only use never meets the gate from the control side.
- **Owner destruction (non-real-time, may wait).** It raises `sc_pfx_destroying`, so no hook or block takes the gate meanwhile. It waits for the one holder in flight (at most one Flanger call), applies what was left, and forgets the owner's routes, challenge words, handshake stages and desired-state slot under the gate before it returns.
  - No holder can touch the owner after that: none holds the gate, none takes it before the destruction returns, and Engine frees the owner only afterwards.
  - There is no deadline. If a holder stalls inside its bounded section, the destruction waits until it has left, logging once per second (`sc_pfx_slow_destroys`).
  - There is no fault mode.
- **Desired-state slots.** There are `SC_PFX_WANTS` (16) slots, one per owner that ever needed one, freed at its destruction. An owner gets a slot only while a unit's route or handshake names it, so the owners holding slots are live ChannelDJFx objects a unit was mapped to. Engine creates one per FX mixer slot and keeps it for the whole process (JP21: 3, destroyed only at quit).
  - A static assertion keeps 16 at least one route owner plus one handshake owner per unit, plus headroom.
  - `test_want_slots_bound` checks that 2 x 6 distinct owners fit and that one past the table is counted (`sc_pfx_want_overflow`, logged by the poll worker); that owner's event then reaches stock unchanged.
- **Lock-free writers.** The poll worker (`sc_pfx_arm`) is the one writer outside the gate besides the Type change's lock-free part. It writes the selection words, clears `owner`/`bound` and sets the `restore_mix` mailbox; it never writes `native_override` or calls stock Mix. The parameter setters store one parameter word into routes already naming the owner.

`test_px_interleave` (in `test_pioneer_selector.c`) explores the protocol:
- **Threads:** an audio coroutine runs one or more `hook_flanger` blocks; one or two control coroutines run event programs. Every atomic operation is a scheduling point.
- **Model of Engine's ordering:** an event on an owner being destroyed is delivered to the new object afterwards, matching the destructor evidence.
- **Coverage:**
  - from the 8 matrix seeds, every schedule with at most one preemption for each of 22 control events and every ordered pair;
  - a release window with the gate, pending and destroying words as scheduling points and up to six preemptions;
  - a busy control thread;
  - events against an audio thread running four blocks, with up to three preemptions;
  - two control threads (claim, Mix, Type change and alias claim against a destroy, two Mix events on one owner and on two owners, the first selection against a stock-path Mix);
  - blocks stalled while 66 events, a claim, a destroy or two control threads act;
  - a holder (another owner's block) stalled past the old 1 s deadline while it applies an owner's recorded Mix, with that owner destroyed on another thread.
- **Checks:**
  - no wait on any render-thread hook (only destruction and the poll worker may wait), and a destruction is passed by at most one block;
  - PX only over the unity carrier, stock never at unity, no stock Mix change on a PX-involved carrier in flight;
  - no lookup in, call into or route naming a destroyed owner;
  - audio steps per block within a fixed bound;
  - nothing held, waiting or announced at the end;
  - then sequential callbacks plus R1–R4 and the stock-Mix model (every event applied, including the last Mix value; the user's Mix is recorded where the selector accepts it, `SC_PFX_TRACE_MIX`).
- **Result:**
  - against round 9 (`e525f297e`) the stalled-holder case fails: the stock call reaches the destroyed owner after the destruction escaped its deadline. `test_busy_type_one_stock_call` fails too: two stock calls;
  - against round 8 (`e22ef030f`) it fails: the gate wait runs on the Mix, challenge and Type change hooks;
  - against `e6ea0a58d`, `16179bc94` and `2cdeb4179` the earlier reviews' findings stand;
  - `test_route_handoff_stress` runs one audio and two control threads under TSan;
  - `test_rt_callback.c` runs the control hooks against a held gate on a SCHED_FIFO thread with the banned-call trap.

Same-unit PX -> stock Flanger -> PX with no block in between therefore keeps the unity carrier and renders the new mode at once (before, the callback restored the stock Mix under the bound route); when a block runs in between, it gives the Mix back first (the unit was stock for that block) and the claim runs when the block ends. PX on unit A -> PX on unit B of the same owner moves the duty (before, the old alias's override was dropped without restoring and stock Flanger played at full wet until B's activation Mix). PX -> stock still restores the user's Mix on the next callback.

## Independently checked armhf details

All addresses below are virtual offsets relative to the Engine PIE base.

| Item | Verified detail |
| --- | --- |
| MIX dispatcher / target | `0xe6a0e8` / `0xe9437c`; float at event `+0x0c` |
| Parameter dispatcher / target | `0xe6a140` / `0xe942c4`; float at `+0x20`, effect name at `+8` |
| Rate dispatcher / target | `0xe6a114` / `0xe94320`; unsigned index at `+0x24`, effect name at `+8`; native target writes parameter slot 3; hooked only for the verified JC11 scope |
| Change / Switch targets | `0xe8f36c` / `0xe8f1f4` |
| Handler ABI | bound object `+0x0c`, member function `+0x10`, adjustment `+0x14` |
| Owner | ChannelDJFx vptr `0x2b21eec`, EffectCollection pointer at `+0x28` |
| EffectCollection | Effect-pointer vector at `[collection+4, collection+8)` |
| Effect name | pointer at `effect+0x28`, length at `+0x2c`; confirmed by the native lookup/memcmp flow |
| Flanger process | `0xf1ab24`, vtable slot at `0x2b2182c` |
| Process ABI correction | `(self, float *const *buffers, int channels, uint32_t frames)`, in place; the third argument is **not an output pointer** |
| Active processor | owner `+0x290` selects embedded Blend `+0x30` or Space `+0x160`; it is not a Flanger pointer |
| Processor render | `0xe6ab9c` / `0xe6acc4` call `[processor+0x18]` with buffer array `processor+0xf8` and channel count 2 |
| Destructor | `0xe99000`; displaced PC-relative loads are relocated explicitly; deleting destructor `0xe99ba8` calls it |

The earlier RE report mixed file offsets and virtual addresses in some Flanger-vtable references; the RW LOAD segment has a 0x1000 VA/file-offset difference. JP07 and JC11 use the same verified binary. No AZ04 offsets were inferred from these values.

## Reproducible validation

All compilation, testing and sandbox work for this task runs on the build host through remote-build, under `/root/build/enginex-f4-20261109`. The shared `<firmware-lab>` remains read only. No deck connection is used.

- `bash tools/ui-mod/test_fx_selector.sh`: existing DSP regressions and the new control/mapping matrix, each plain, ASan/UBSan and TSan. The new suite covers all five modes, time/parameter/wet values, finite bounded output, literal wet bypass, mode crossfades, ownership contention, challenge ordering, unbind/destruction and concurrent control/render activity.
- `bash tools/az01-packer/test_fx_selector_sandbox.sh`: private JC11 PRIME4 5.3.0 image, unshare mount/network/PID namespaces, real rootfs and native armhf Engine; no qemu. The UI uses the production Go UI handlers, production hook and generated packs. A private import directory supplies the original assignment modules to the UI engine for the real knob-component probe.
- The sandbox C driver is explicitly **offline**: there is no ALSA device. It captures real native handlers/owners and distinct collections, replays event ABI fixtures, and feeds real Flanger instance pointers through the installed production process hook. It proves instance binding and finite/parameter-sensitive output, not real audio-device queue timing, physical routing or latency. It is built separately and is never part of the production overlay.
- `bash tools/ui-mod/validate_fx_selector.sh` runs the required whole-repository checks: gofmt, go vet, go test -race, az01-packer Python discovery, rootfs overlay test, both DSP sanitizer matrices, native armhf legacy Flanger scope tests, JP07/JP08/5.0.4/sclive4 and AZ04 master-output golden hashes under both FP contraction policies, and two identical hook builds. Final results and hashes are recorded in the task report/commit message.

## PRIME 4 tester steps

1. Install the PM's matching test image (suite, UI pack and hook from this branch) and reboot. Use a JC11 PRIME 4; AZ04 PRIME 4 G2 is outside this feature.
2. Rotate through the full original list and all five `(PX)` entries. Confirm the selected name persists on the main FX panel; test touch selection and fast physical rotation/presses.
3. Assign FX1 only to channel 1 and FX2 only to channel 2. Choose different PX effects simultaneously and confirm each affects only its assigned channel.
4. Sweep Wet/Dry from zero to full, including a sudden 0.8→0 jump. Verify a smooth fade to sample-exact dry sound at settled zero. The consumed binding handshake should not cause a brief volume duck. Echo modes use dry/wet interpolation: at full Wet, their initial delay interval contains little output until the first echo arrives. Hold Parameter fixed and step BEAT −/+ through the full range: PX timing must change independently on the selected FX unit. Then hold Rate fixed and change Parameter: only character/feedback should change. Repeat for all five PX effects on both units. The retained native beat labels are relative PX positions, not beat-synchronized durations.
5. Switch quickly among the five PX modes and listen for clicks, clipping or dropouts. Select every stock effect, including stock Flanger, and verify native sound and the previous Wet/Dry position return.
6. Reassign units/channels, toggle FX off/on, reopen views and reboot. Report incorrect labels, cross-unit changes, missing controls or audio glitches with the selected modes/knob positions.

Rollback for review is the source/artifacts at `dfdef97`; nothing has been deployed to hardware. The remote build and sandbox directories are disposable and removed after artifact/report retrieval.
