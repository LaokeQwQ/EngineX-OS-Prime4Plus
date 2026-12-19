package webui

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// What made a stem file is known from a render receipt, and stems-processor keeps only the newest 64 receipts. Without
// a receipt a file reads "made by the deck's own Engine", so the label of every Stems file older than the last 64 renders
// would silently turn into "Deck". This small file remembers what a file was labelled while its receipt still existed.
// It is trusted only while the file is the same one (same size, same modification time, within the FAT rounding).
const (
	stemSourceMemoryName       = "stems-source-memory.json"
	stemSourceMemoryVersion    = 1
	stemSourceMemoryMaxEntries = 20000
	stemSourceMemoryMaxBytes   = 4 << 20
	stemSourceMemoryMTimeSlack = 2 // seconds, like the scanner's own FAT tolerance
)

type stemSourceMemo struct {
	Engine string `json:"e"`
	Model  string `json:"m,omitempty"`
	Size   int64  `json:"s"`
	MTime  int64  `json:"t"`
}

type stemSourceMemory struct {
	Version int                                  `json:"v"`
	Libs    map[string]map[string]stemSourceMemo `json:"libs"` // lower-case library UUID -> stem file name -> what made it
}

func newStemSourceMemory() *stemSourceMemory {
	return &stemSourceMemory{Version: stemSourceMemoryVersion, Libs: map[string]map[string]stemSourceMemo{}}
}

// loadStemSourceMemory reads dir's memory file; a missing, oversized, corrupt or foreign-version file is an empty memory.
func loadStemSourceMemory(dir string) *stemSourceMemory {
	path := filepath.Join(dir, stemSourceMemoryName)
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() || fi.Size() > stemSourceMemoryMaxBytes {
		return newStemSourceMemory()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return newStemSourceMemory()
	}
	m := newStemSourceMemory()
	if json.Unmarshal(b, m) != nil || m.Version != stemSourceMemoryVersion || m.Libs == nil {
		return newStemSourceMemory()
	}
	return m
}

// save writes the memory atomically. A failure only means the labels are remembered less long.
func (m *stemSourceMemory) save(dir string) {
	if b, err := json.Marshal(m); err == nil {
		_ = writeAtomic(dir, stemSourceMemoryName, b)
	}
}

func (m *stemSourceMemory) entries() int {
	n := 0
	for _, lib := range m.Libs {
		n += len(lib)
	}
	return n
}

func isProvenStemMaker(engine string) bool {
	switch stems.NormalizeEngine(engine) {
	case stems.EngineHTDemucs, stems.EngineOfficial, stems.EngineHPSS:
		return true
	default:
		return false
	}
}

func sameMemoStamp(memo stemSourceMemo, f stems.StemFileInfo) bool {
	d := memo.MTime - f.MTimeUnix
	return memo.Size == f.SizeBytes && d >= -stemSourceMemoryMTimeSlack && d <= stemSourceMemoryMTimeSlack
}

// fill is the read-only half of reconcile: a file the scan takes for the deck's own Engine's (or could not label),
// or a Desktop-named file whose file stamp still matches a proven EngineX render, gets its remembered maker. Nothing is
// added or forgotten. It reports whether any file changed.
func (m *stemSourceMemory) fill(files []stems.StemFileInfo) bool {
	changed := false
	for i := range files {
		f := &files[i]
		uuid := strings.ToLower(strings.TrimSpace(f.LibraryUUID))
		if uuid == "" || f.BlockedReason != "" || f.Filename == "" {
			continue
		}
		if isProvenStemMaker(f.Engine) {
			continue
		}
		tag := stems.SourceTag(*f)
		memo, has := m.Libs[uuid][f.Filename]
		if !has || memo.Engine == "" || !sameMemoStamp(memo, *f) {
			continue
		}
		if tag == stems.EngineDesktop {
			if !isProvenStemMaker(memo.Engine) {
				continue
			}
		} else if tag != "" && tag != stems.EngineStock {
			continue
		}
		f.Engine, f.Model = memo.Engine, memo.Model
		changed = true
	}
	return changed
}

// reconcile folds a scan into the memory and fills in what the scan could not say:
//   - a file with a proven EngineX maker (a receipt matched it) is remembered;
//   - a file attributed only heuristically to the deck's own Engine ("stock") or Engine DJ Desktop ("desktop")
//     keeps its remembered proven EngineX maker while the file size and time match (after the receipt rolled over);
//     otherwise a "desktop" row is remembered as desktop so gone/replaced files are still tracked accurately;
//   - a remembered file that is now a different file (new size or time) is forgotten, the new file counts as unlabelled.
//
// complete says every library was read; only then are the files that are gone forgotten. It reports whether the memory changed.
func (m *stemSourceMemory) reconcile(files []stems.StemFileInfo, complete bool) bool {
	changed := false
	seen := map[string]map[string]bool{}
	for i := range files {
		f := &files[i]
		uuid := strings.ToLower(strings.TrimSpace(f.LibraryUUID))
		if uuid == "" || f.BlockedReason != "" || f.Filename == "" {
			continue
		}
		if seen[uuid] == nil {
			seen[uuid] = map[string]bool{}
		}
		seen[uuid][f.Filename] = true
		memo, has := m.Libs[uuid][f.Filename]
		tag := stems.SourceTag(*f)
		if isProvenStemMaker(f.Engine) {
			want := stemSourceMemo{Engine: stems.NormalizeEngine(f.Engine), Model: stems.SanitizeProvenanceTag(f.Model), Size: f.SizeBytes, MTime: f.MTimeUnix}
			if !has || memo != want {
				if m.Libs[uuid] == nil {
					m.Libs[uuid] = map[string]stemSourceMemo{}
				}
				m.Libs[uuid][f.Filename] = want
				changed = true
			}
			continue
		}
		if tag == stems.EngineDesktop {
			if has && isProvenStemMaker(memo.Engine) && sameMemoStamp(memo, *f) {
				f.Engine, f.Model = memo.Engine, memo.Model
				continue
			}
			want := stemSourceMemo{Engine: stems.EngineDesktop, Size: f.SizeBytes, MTime: f.MTimeUnix}
			if !has || memo != want {
				if m.Libs[uuid] == nil {
					m.Libs[uuid] = map[string]stemSourceMemo{}
				}
				m.Libs[uuid][f.Filename] = want
				changed = true
			}
			continue
		}
		if tag != "" && tag != stems.EngineStock {
			want := stemSourceMemo{Engine: stems.NormalizeEngine(f.Engine), Model: stems.SanitizeProvenanceTag(f.Model), Size: f.SizeBytes, MTime: f.MTimeUnix}
			if !has || memo != want {
				if m.Libs[uuid] == nil {
					m.Libs[uuid] = map[string]stemSourceMemo{}
				}
				m.Libs[uuid][f.Filename] = want
				changed = true
			}
			continue
		}
		if !has {
			continue
		}
		if sameMemoStamp(memo, *f) {
			f.Engine, f.Model = memo.Engine, memo.Model
			continue
		}
		delete(m.Libs[uuid], f.Filename)
		changed = true
	}
	if complete {
		for uuid, names := range seen {
			for name := range m.Libs[uuid] {
				if !names[name] {
					delete(m.Libs[uuid], name)
					changed = true
				}
			}
		}
	}
	for uuid, lib := range m.Libs {
		if len(lib) == 0 {
			delete(m.Libs, uuid)
			changed = true
		}
	}
	// Bound the file: sticks that are not in this scan go first.
	if m.entries() > stemSourceMemoryMaxEntries {
		for _, uuid := range slices.Sorted(maps.Keys(m.Libs)) {
			if m.entries() <= stemSourceMemoryMaxEntries {
				break
			}
			if seen[uuid] == nil {
				delete(m.Libs, uuid)
				changed = true
			}
		}
	}
	return changed
}
