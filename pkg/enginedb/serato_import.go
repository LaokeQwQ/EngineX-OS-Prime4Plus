package enginedb

// Serato import (#591): the hot cues and saved loops Serato DJ wrote into an MP3's ID3 tag, read by
// pkg/serato, become a traktorJob. From there on the import is the one of traktor_import.go: the same
// rules about what may be replaced, the same report, the same queue while Engine has the library open.
//
// Engine's own Serato importer belongs to the computer program: it reads Serato's library folder and
// never runs on a unit (#591), so it cannot do this.
//
//   - Hot cues 1 to 8 are pads A to H with Serato's names and colours; a free number stays free.
//   - Saved loops are Engine's saved loops of the same number, never pads.
//   - A cue in the trimmed start of the file goes to the song's start; a loop there keeps its length.
//   - Serato stores no main cue, and its beat grid and key are not read.
//   - Positions are moved by pkg/offsetengine's Serato timeline; a kind of MP3 it has no rule for is
//     left out rather than placed by guess.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"github.com/Cd1s/EngineX-OS/pkg/serato"
	"github.com/Cd1s/EngineX-OS/pkg/traktor"
)

// parseSeratoJob is parseTraktorJob for the tags of Serato.
func parseSeratoJob(f io.ReaderAt, size int64, name string, c traktorCandidate, _ TraktorOptions) (*traktorJob, string) {
	if ext := strings.ToLower(filepath.Ext(name)); ext != ".mp3" {
		if serato.Carries(f, size, ext) {
			return &traktorJob{cand: c, source: SourceSerato, detail: strings.TrimPrefix(ext, ".")}, WhyNotMP3
		}
		return nil, WhyNoTraktorData
	}
	plan, sum, err := serato.Read(f, size)
	switch {
	case errors.Is(err, serato.ErrNoTag):
		return nil, WhyNoTraktorData
	case err != nil:
		return &traktorJob{cand: c, source: SourceSerato, detail: strings.TrimPrefix(err.Error(), "serato: ")}, WhyTagDamaged
	}
	hash := sha256.Sum256(sum)
	j := &traktorJob{cand: c, source: SourceSerato, tag: hex.EncodeToString(hash[:])}
	for _, s := range plan.Skipped {
		j.plan.Skipped = append(j.plan.Skipped, traktor.Skip{What: s.What, Why: s.Why})
	}
	// Serato writes its tag into every file it has looked at: one without a cue or loop has nothing
	// to place, whatever kind of MP3 it is.
	if plan.Empty() {
		return j, WhyNothingToImport
	}
	facts, err := offsetengine.ProbeReader(f, size, name)
	if err != nil {
		j.detail = err.Error()
		return j, WhyTimingUnknown
	}
	j.res = offsetengine.SeratoToEngine(facts)
	j.rate = facts.SampleRate
	if !j.res.OK || j.res.Delta < 0 || j.rate < 8000 || j.rate > 384000 {
		j.detail = j.res.Why
		return j, WhyTimingUnknown
	}
	j.delta = j.res.Delta
	// The rekordbox import's encoder takes pads and loops as rekordbox holds them. A hot loop of
	// number n goes into saved loop n, so the loops are encoded on their own and only their blob is
	// kept, and the pads never become loops.
	var pads, loops rekordbox.Analysis
	// lead is the first millisecond of Serato's that the song has in Engine.
	lead := uint32((uint64(j.delta)*1000 + uint64(j.rate) - 1) / uint64(j.rate))
	for i := range serato.Slots {
		if q := plan.Cues[i]; q != nil {
			pads.Cues = append(pads.Cues, rekordbox.Cue{HotCue: uint32(i + 1), TimeMS: q.StartMS, Name: q.Name, Color: seratoColor(q.Color)})
		}
		if l := plan.Loops[i]; l != nil {
			// A loop that begins in front of the song as Engine has it keeps its length: cut at the
			// start it would be shorter than its beats and drift with every turn.
			start, end := l.StartMS, l.EndMS
			if start < lead {
				start, end = lead, lead+(end-start)
			}
			loops.Cues = append(loops.Cues, rekordbox.Cue{HotCue: uint32(i + 1), TimeMS: start, EndMS: end, Loop: true, Name: l.Name, Color: seratoColor(l.Color)})
		}
	}
	// The sample count only bounds a loop end that falls inside the start that Engine trims.
	t := rekordbox.Track{ID: uint32(c.id), Path: c.path, SampleRate: j.rate, StartOffsetSamples: j.delta, SampleCount: uint64(j.rate) * 3600}
	if len(pads.Cues) > 0 {
		perf, err := EncodePerformanceOnDemand(t, &pads)
		if err != nil {
			j.detail = err.Error()
			return j, WhyTagDamaged
		}
		j.perf.QuickCues = perf.QuickCues
	}
	if len(loops.Cues) > 0 {
		perf, err := EncodePerformanceOnDemand(t, &loops)
		if err != nil {
			j.detail = err.Error()
			return j, WhyTagDamaged
		}
		j.perf.Loops = perf.Loops
	}
	return j, ""
}

// seratoColor is a pad colour as rekordbox.Cue holds it (A, R, G, B). Black stays black: the encoder
// takes an all-zero value for "none".
func seratoColor(rgb [3]byte) [4]byte { return [4]byte{255, rgb[0], rgb[1], rgb[2]} }
