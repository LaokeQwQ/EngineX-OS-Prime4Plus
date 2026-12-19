# BeatGridX analysis interface for the Engine hook

Status: phase-2 contract, 2026-12-10. The hook calls this interface only from the non-real-time `OfflineAnalyzer::process` interception. The audio callback never calls it.

## Transport

The service is the existing EngineX `stream-sync` process. It listens on a mode-0600 Unix HTTP socket at `/run/enginex/analyzer.sock`, following the existing `/run/enginex/rb-ondemand.sock` lifecycle. The endpoint is:

```text
POST /v1/enginex/analyzer/track
Content-Type: application/json
```

The hook connects with an AF_UNIX `SOCK_STREAM` client. It sets a 1-second connect/write budget. The service applies the background `resourceguard.DefaultConfig()` before decoding or analysing and must close the connection after one response and not keep request state between calls.

One time budget. The service owns it: with `timeout_ms=0` it derives its deadline from the track's length, `max(20 s, duration*0.10 + 20 s)` with no fixed ceiling (380 s for a one-hour track), and answers `408` (or, once a stream has started, ends the stream) when it is spent. The hook adds no ceiling of its own over a reply that streams. It sends `X-EngineX-Analyzer: 1.1` and holds a streaming reply to a stall watchdog (silence for 120 s ends the request, however long the stream has run), to the stop button (`stopBeatDetection` ends the request at once) and to a six-hour backstop. A reply that does not stream (a v1 service) cannot show progress, so it, and the wait for the reply's head, are held to 120 s from the start of the request. A stream the service ends early, or that stalls, is a fail-open fallback like any other failure.

## Request

The JSON object is bounded to 8 KiB and contains:

```json
{
  "library": "/media/UNTITLED/Engine Library",
  "track_id": 123,
  "path": "/media/UNTITLED/Music/song.flac",
  "sample_rate": 44100,
  "format": "flac",
  "source": "engine-load",
  "timeout_ms": 0
}
```

`library` is the owning Engine Library root when known. `track_id` is the Engine `Track.id` when known and is zero otherwise. `path` is the canonical regular audio file path. `sample_rate` is zero when unknown. `format` is lowercase and may be empty. `source` is `engine-load` for direct loads and `explicit-analyze` for a user-started job. The hook sends only `engine-load`. The service must reject paths outside approved media/data roots, symlinks that resolve outside them, missing files, and non-regular files.

## Success response

HTTP 200 returns `Content-Type: application/octet-stream` and one bounded binary body in the existing `EXPF` v1 format. All integer fields are little-endian:

```text
bytes 0..3    ASCII "EXPF"
bytes 4..7    uint32 version = 1
bytes 8..15   float64 BPM, finite and 0 < BPM < 1000
repeat 3 times:
  uint32 byte length
  that many raw bytes
```

The three parts are, in order, uncompressed Engine-native `trackData`, `beatData`, and `overviewWaveFormData`. The body must contain no trailing bytes and be at most 16 MiB. `trackData` is the 68-byte Engine format produced by `analyzer.PerformanceBlobs`: big-endian float64 sample rate, big-endian uint64 total samples, big-endian uint32 Engine key id, followed by three big-endian float64 band peaks and the validated Engine peak trailer. `beatData` is the native `>ddB` header followed by two identical grids of little-endian markers (`float64 sample position`, `int64 beat number`, `uint32 beats to next marker`, `uint32 reserved`) and the native trailer. `overviewWaveFormData` is the native 1024-entry RGB overview envelope with its three-byte band-maxima trailer. The service computes BPM and beatgrid with BeatGridX, and key, RGB/overview and band peaks through the existing single-pass analyzer. The hook emits these parts through the stock `OA_TRACK`, `OA_BEATS`, `OA_OVERVIEW` and `OA_OVERVIEW_RGB` signals, then emits `OA_DONE` with the returned BPM.

The hook holds a reply to these sizes and falls open to stock on any other: `trackData` exactly 68 bytes, `beatData` at least 25 bytes (the `>ddB` header and the first grid's count) whose sample rate is a positive number below 1,000,000, and an overview of exactly 1024 bins whose two bin counts agree with its length (24 + 3 x 1024 + 3 bytes). (The rekordbox and shadow `.perf` files the hook also replays have other producers and are not held to this.)

The hook requires HTTP 200 with a valid `Content-Length` (28 bytes to 16 MiB, stated once) and rejects any `Transfer-Encoding`: it reads exactly that many bytes and does not de-chunk. A reply that is chunked, short, long or without a length is a fail-open fallback to stock. The service therefore sets `Content-Length` explicitly.

After a 200 the hook does not finish the analysis before Engine's deck loader has: the loader resets an analysis that is still unfinished when it ends. The loader time is 1.5 s plus a 40th of the track length (at most 90 s), counted from the start of the request, so a fast service adds only the rest. Nothing tells the hook when the loader is really over, and a service that answers after that time may still have a slow loader beside it, so the hook keeps a margin after the reply as well: it finishes at `max(start + wait, reply + min(wait, 1.5 s))`. The hook does not sit idle meanwhile: from the moment the reply is in, it emits the grid and the overview the way stock does, in about 512 blocks of two bins (each block the grid, the overview and RGB overview chunk with the running band maxima as its trailer, then the progress), spread evenly over that whole time, so the overview strip grows on the deck like Engine's own instead of staying blank and appearing whole. `trackData`, `OA_DONE` and `OA_FINISHED` come after the last block, at the end of that time. `stopBeatDetection` ends the build or the wait at once: once the replay has started, the hook emits `OA_STOPPED` and `OA_FINISHED`; before that it falls back to stock. (The replay would send an overview that is not in the stored format whole, as one block, but a reply never has one: the parser has rejected it.) A trackData header whose length is infinite or beyond any file gives the 90 s cap; a sample rate that is zero, negative, NaN or infinite counts as no length, so the plain 1.5 s.

The response is therefore the same native payload that `pkg/analyzer.PerformanceBlobs` commits to `PerformanceData`. No SQL write is performed by the hook. Engine remains the owner of `m.db`, `stm.db`, `isAnalyzed`, and the normal load commit.

## Errors and fallback

The service uses these status codes and short JSON error bodies, each capped at 1 KiB:

- `404` missing track or library
- `409` already analyzed, locked or DJ-edited row
- `422` unsupported or unsafe path/format
- `408` analysis deadline exceeded
- `503` analyzer unavailable or resource guard refusal
- `500` internal failure or invalid native result

The hook treats connection errors, timeouts, every non-200 status, malformed `EXPF`, non-finite BPM, invalid native lengths, and failed signal emission as **fail-open**. It immediately calls the original stock `OfflineAnalyzer::process`, allowing Engine to finish the load normally. A `409` also falls through because the existing analysis must remain authoritative. The hook never waits without a deadline, never writes a database, and never suppresses stock analysis after a failed BeatGridX attempt. During a long successful takeover Engine remains in its ordinary loading/analyzing state until the native result arrives. A timeout or service failure returns control to stock Engine, so the DJ sees the normal Engine analysis path instead of an indefinitely stalled load.

## Setting

The shared setting key is `analysis_engine=beatgridx` or `analysis_engine=engine` in `/data/enginex/ui/settings.conf`. Missing or invalid values are treated as `engine`; the hook takes over only for the exact value `beatgridx`, while `engine` always calls stock unchanged. The hook reads the file only from the non-real-time analysis path and never opens or parses settings from an audio callback. The setting affects only future unanalysed requests. Existing Engine and rekordbox analysis is never re-analyzed.
