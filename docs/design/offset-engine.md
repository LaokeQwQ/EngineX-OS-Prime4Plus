# Offset engine (`pkg/offsetengine`)

Cues, loops and beat grids are times. A time only means something together with the decoder that produced the audio
it refers to, because decoders do not all start a file at the same sample. This package converts positions between the
timelines of two decoders of the same file. It replaces per-encoder offset patches with a small model and the evidence
behind it.

## Model

For one file, the raw decode keeps every decoded frame and drops nothing. A decoder's timeline is that raw decode
minus a *trim*: the number of leading samples the decoder drops. The trim is always a sum of quantities the file
header states (atoms):

| Atom | Meaning |
|---|---|
| `F` | the leading Xing/Info/VBRI tag frame (1152 samples, 576 for MPEG-2/2.5) |
| `D` | the encoder delay of a `LAME…`/`Lavc…`/`Lavf…` extension |
| `P` | 529, the Layer III decoder delay that gapless decoders drop together with `D` |
| `SMPB`, `Elst` | an MP4's iTunSMPB priming, and its first non-empty edit (in samples) |

A position `t` in the source timeline is at `t − Δ` in the target timeline, with `Δ = trim(target) − trim(source)`.
This is the canonical-timeline idea: each decoder is described once, by its trims, so converting between any two
programs needs no pair-specific converter.

Which atoms a decoder drops depends on the header *class*: tag kind, extension family, CRC protection, and for MP4
which priming sources are present and in what box order (`Facts.Class`). A `Timeline` is an ordered list of
`Rule{Class, Trim, Status, Evidence}`:

- `Measured`: reproduced by running the decoder and aligning sample-exactly, against a reference or the real program.
- `Inferred`: consistent with indirect evidence (seek indexes, code reading, earlier reports) but not measured.
- `Open`: the evidence is missing or contradictory, so the class gives no Δ.

`Engine53` (the stock Engine 5.3/5.4 decoder, FFmpeg 4.4.3) is measured in every class. `Rekordbox7` has measured,
inferred and open classes. Kit K1 of the Audio Offset Benchmark is what turns rekordbox classes into measured ones.

## Decision and safety

`RekordboxToEngine(facts, legacy)` is what every conversion path calls: USB import, on-demand fill, Pro DJ Link, CDJ
shadow copy, and cue write-back (the inverse). It returns the engine's Δ only when:

1. both rules are measured, or
2. the legacy value cannot be produced by *any* source behaviour in the atom lattice once the target is measured
   (it is then wrong whatever the source does).

Otherwise it returns the legacy value. An open or merely inferred rule therefore never moves what a deck shows today.
The facts come from the header parse the caller already does (`compat.AudioInfo.Timeline`), so there is no extra I/O.
A hand-built `AudioInfo` carries no facts and keeps its legacy value.

## Changing a rule

1. Add the evidence. A benchmark case, or a kit-K1 measurement, that shows the decoder's trim for the class.
2. Edit the rule and its `Evidence` string. Raise `Timeline.Version`.
3. If any applied offset changes, `TestAppliedOffsetsArePinnedToRules` fails. In the same commit, raise `rbstate.Rules`
   and `SC_RBS_RULES` (`tools/ui-mod/rekordbox_stage.h`), rebuild the UI hook, and update the pin. Already-imported
   sticks are then converted again exactly once. Rows the DJ edited on the deck keep their positions (the bridge's
   written-digest rules). Positions are always recomputed from the source timeline, never from earlier Engine values,
   so offsets cannot accumulate.

## Evidence beyond headers (research, `offset-work` on the build hosts)

- **Seek index `PVBR`** (`ParsePVBR`, `TagFrameCounted`): rekordbox's own count of MP3 frames. It shows per file whether
  rekordbox counted the tag frame. It is not used for decisions until kit K1 confirms that counted means played.
- **Stored waveforms.** A rank-invariant match of rekordbox's PWV against a fresh decode recovers the source timeline to
  within about 0.2 ms on music. A library-level posterior over the atom lattice then identifies an unknown decoder's
  behaviour per class without training. Experiment E-R34-1: 1678/1680 correct with 4 real decoders, 0 wrong.
  A header-only learned predictor reaches 17.9 % on a decoder it has not seen. On-deck cost: about 2 s of idle CPU per
  sampled track (go-mp3, RK3288 estimate). Not enabled in production.

## Tools

- `cmd/offset-probe`: prints facts, class, legacy and engine decisions per file (CSV).
- `cmd/offset-k1`: dumps a rekordbox export's timeline evidence (grid, cues, PWV, PVBR) for kit K1.
- `tools/offsetbench/decodecost`: on-deck decode cost.
- `tools/offsetbench/engineseek`: seek-consistency probe against the stock libraries.
