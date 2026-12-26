# USB 4-Channel Mixer (DJM-450 Mode 102)

Official EngineX OS Mod for exporting dual-layer SC5000 audio (Layer A + Layer B) to a MixerX-450 (`Pioneer DJM-450`, USB `2b73:0013`) in USB 4-track mode (`102`) over a single rear USB-B 8-channel, 48 kHz, packed 24-bit (`S24_3LE`) PCM stream.

## Channel Group Order

| USB Slots | Stereo Pair | DJM-450 Mixer Strip | Verification Tone |
|---|---|---|---|
| Ch 1–2 | **Left A** | CH1 (Main Strip 1) | 440.00 Hz (A4) |
| Ch 3–4 | **Right A** | CH2 (Main Strip 2) | 554.37 Hz (C#5) |
| Ch 5–6 | **Left B** | CH3 (`AUX LEVEL`) | 659.25 Hz (E5) |
| Ch 7–8 | **Right B** | CH4 (`MIC LEVEL`) | 880.00 Hz (A5) |

## Architecture & Runtime

- **Static helper binary** (`bin/enginex-mod-helper-armv7` + `bin/enginex-mod-helper-arm64`, `CGO_ENABLED=0`), serving the Mod Hub UI (`EngineXMods/usb-4ch-mixer/Panel.qml`) on `127.0.0.1:17844`.
- **Direct Linux ALSA PCM ioctl engine**: streams 8-channel 48 kHz `S24_3LE` directly to `/dev/snd/pcmC<card>D0p` using the kernel's native `2b73:0013` implicit-feedback USB audio driver with no external binaries.
- **Real-time audio loops (`1.2.0`)**: the ALSA writer, the LAN receiver and sender and the USB capture reader each run on their own OS thread at `SCHED_FIFO` priority 10 (above all normal tasks, below Engine's audio threads at 45-49 and the kernel's IRQ threads at 50; reset-on-fork), with the helper's memory locked and the normal best-effort I/O class. A loop's per-period work allocates nothing and takes no lock: audio and status pass to and from the rest of the helper through atomics and lock-free single-producer, single-consumer rings, and a loop waits only in the kernel (ALSA poll and write, the socket's poll, recvfrom and sendto, the sender's pacing sleep). Everything else in the helper (Go runtime, garbage collector, HTTP) stays normal, so it never runs ahead of Engine's UI. Before `1.2.0` a busy deck (for example a USB stick mounting) starved the helper and the DJM-450 stream turned choppy: Mods were started in stream-sync's background cgroup, and even in a normal-weight group the helper's nice -15 does not count against Engine's service. `GET /status` shows the state under `realtime`; when the kernel refuses a real-time policy the loops stay at nice -15 and it says why there.
- **4-channel lock-free Engine SHM tap**: reads post-limiter, pre-PHONO 48 kHz float32 Layer A + Layer B audio from `/dev/shm/enginex-tap4.shm` (provided by `libengine-ui-hook.so`).
- **Auto dual-side detection (`role: "auto"`, default in `1.1.0`)**: plug DJM-450 rear USB-B into **either** the Left or Right SC5000 USB-A port; the plugged deck automatically reads its deck assignment (`13`/`left` vs `24`/`right`) and becomes the USB Host (`left-host` or `right-host`) while the peer becomes the LAN Sender (`right-sender` or `left-sender`), preserving exact `CH1 Left A / CH2 Right A / CH3 Left B / CH4 Right B` mapping. Explicit `left-host`, `right-host`, `left-sender`, and `right-sender` roles are also supported.
- **Peer Deck Input Modes**:
  - **LAN Peer (`lan-peer`)**: zero-extra-hardware mode; the peer SC5000 runs this same Mod and streams packed 24-bit 4ch 48 kHz UDP packets (~4.7 Mbps) to the USB Host over the existing Ethernet link while Pro DJ Link sync/control stays active.
  - **USB Capture (`usb-capture`)**: strict zero-LAN-PCM mode; captures the peer deck from an external USB-A audio capture card (4ch or 2ch) plugged into the Host SC5000.
  - **Off (`off`)**: single-deck mode (host's own Layer A/B only; peer channels silent).
- **4-Tone Mapping Verification**: built-in `-12 dBFS` phase-continuous sine generator supporting **All 4**, **Cycle 1→4**, and **Solo CH1 / CH2 / CH3 / CH4** (plus Right-deck 2-tone test). Works standalone even before Engine audio is playing.

## DJM-450 Beat FX Quantization Metadata Contract (`EXQM` v1)

Beat metadata is published on a dedicated low-rate control path completely separate from the 8-channel USB PCM stream, `/dev/shm/enginex-tap4.shm`, and the `EX4P` LAN audio UDP port (`17842`). Audio callbacks never block, allocate, or wait on metadata.

### Endpoints

| Path | Endpoint | Role |
|---|---|---|
| Helper control API | `http://127.0.0.1:17844/` | `GET /status` (`quantize` object) and `POST /action` (`set_quantize_enabled` with boolean `enabled`). Defaults to `enabled: false` after restart and is never persisted to `config.json`. |
| Local mixer firmware metadata sink | `udp://127.0.0.1:17846` (override via `ENGINEX_QUANTIZE_TARGET`, supporting `udp://host:port` or `unixgram:///path.sock`) | Left Host publishes `EXQM` packets at 25 Hz (40 ms, within 20–50 Hz) while a valid source exists, plus immediate updates on play, pause, seek, deck-layer change, beatgrid phase reset, and explicit arm/disarm transitions. |
| LAN Peer beat metadata | `udp://:17845` | Independent of `EX4P` audio (`:17842`) and discovery (`:17843`). Right Deck Sender streams its local EngineX beat metadata to Left Host; metadata loss never stalls or mutes PCM audio. |

### Fixed-Size `EXQM` v1 Packet Layout (36 Bytes, Network Byte Order / Big-Endian)

| Offset | Size | Field | Description |
|---|---|---|---|
| `0` | 4 | `magic` | ASCII `"EXQM"` |
| `4` | 2 | `version` | `uint16 = 1` |
| `6` | 2 | `flags` | Bitfield: bits `0..1` source (`0=none`, `1=enginex`, `2=lan-peer`, `3=invalid`), bit `2` `VALID`, bit `3` `PLAYING`, bit `4` `BEAT_INDEX_VALID`, bit `5` `USB_MODE`, bit `6` `ARMED` (explicit control-plane state only), bit `7` `PHASE_RESET`, bit `8` `MASTER`, bits `9..15` reserved (`0`). |
| `8` | 4 | `seq` | `uint32` monotonic sequence number (`0` invalid; duplicates and older packets ignored). |
| `12` | 8 | `timestampNs` | `uint64` monotonic sender timestamp in nanoseconds. |
| `20` | 4 | `bpmQ16_16` | `uint32` unsigned Q16.16 fixed-point BPM (~0.000015 BPM resolution, valid range `0..999.99`). |
| `24` | 4 | `phaseQ0_32` | `uint32` unsigned Q0.32 beat phase strictly in `[0, 1)`. |
| `28` | 8 | `beatIndex` | `uint64` monotonically increasing beat counter when available. |

### Monotonic Clock Epoch, Stale & Auto-Disarm Rules

- **Clock epoch**: On Linux (SC5000/EngineX), `timestampNs` and `lastUpdateNs` use `CLOCK_MONOTONIC` nanoseconds since kernel boot (unaffected by NTP wall-clock jumps). On non-Linux hosts, they use Go's process-monotonic clock nanoseconds since helper start.
- **EngineX beat source & provenance**: Derived from EngineX's loopback `/v1/enginex/clock` endpoint (fed by Engine's `/Engine/Deck<d>/BeatNumber`, `CurrentBPM`, `OriginalBPM`, `PlayState`, `DeckIsMaster`, `Track/TrackPosition`), with `/peer/decks` fallback. Beat phase is never estimated from PCM audio samples. When `/v1/enginex/clock` provides `observedAt` / `observedAgeMs`, repeated cached `GET` responses never extend observation freshness, and outgoing `EXQM` packets carry the original monotonic observation capture timestamp (LAN receivers also ignore replayed capture timestamps even with a higher `seq`).
- **Stale & auto-disarm**: Beat metadata transitions to `stale: true` after **250 ms** without a fresh coherent observation and immediately auto-disarms (`enabled: false`). After **500 ms** without valid metadata, `quantize.firmwareAutoDisarmed: true` is exposed to match the DJM-450 firmware auto-disarm contract.
- **USB mode gating**: Quantization can only be armed while DJM-450 USB 4-track mode is active (`usbMode: true`). Arm requests outside USB mode or while stale are rejected and forced `false`; arriving metadata never implicitly toggles the arm bit.

## MixerX-450 (`DJM-450` v1.08 R4) Quick Notes

- **Switch to USB 4-track mode (`102`)**: hold `BEAT > + TAP + SEND/RETURN ON/OFF` for 1.5 s (`100` Standard -> `101` Analog 4-track -> `102` USB 4-track); release at least one button before repeating.
- **Beat FX banks**: hold both `BEAT` arrows for 1 s (`200` native DJM-450 -> `201` Bank 1 with relocated DJM-750MK2 Ping Pong at detent 0 -> `202` reserved), then turn the Beat FX selector.
- **Quantization status**: core 8-channel USB audio, 4-tone mapping verification, Bank 1 Ping Pong, and panel gestures (`TAP + SEND/RETURN ON/OFF` -> `211`/`210`) work with MixerX-450 R4; firmware-side `EXQM` DSP metadata transport and beat-timed DSP commit remain WIP on the DJM-450 firmware side. Keep `AUX LEVEL` and `MIC LEVEL` centered when first testing CH3/CH4.
