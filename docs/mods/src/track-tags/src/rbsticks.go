package main

// The sticks with rekordbox on them, for the deck's More page (0.26.0): what each one shows on the deck, and
// what is chosen to colour its rekordbox tracks.
//
// Which library the deck shows is EngineX's doing (docs/REKORDBOX-MIXED-DRIVES.md there). A stick with only rekordbox:
// EngineX copies its tracks into the stick's Engine library when it is plugged in. A stick that already has an Engine
// library: since 5.4.0.3 that one stays as it is, unless the DJ asks for both. The list EngineX keeps of what it
// copied (rbimport.go) tells these apart; where that list is missing its library, or is from before 5.3.0.5, nothing
// is claimed.

import (
	"fmt"
	"os"
	"path/filepath"
)

const (
	showsRB     = "rb"     // tracks EngineX copied from rekordbox
	showsEngine = "engine" // the stick's own Engine library
	showsMerged = "merged" // both together
	showsUnsure = ""
)

// rekordbox's libraries on a stick: the older export.pdb holds the track colours; the newer ones are encrypted and
// aren't read here.
var rbLibraries = []string{"export.pdb", "exportLibrary.db", "exportOneLibrary.db"}

// rbOnStick: the drive has a rekordbox library of any kind.
func rbOnStick(driveDir string) bool {
	if rbHasExport(driveDir) {
		return true
	}
	for _, n := range rbLibraries[1:] {
		if st, err := os.Stat(filepath.Join(rbDir(driveDir), n)); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// rbStampOf: changes when a drive's rekordbox tracks may show something else: another export, or another list of what
// EngineX copied ("" for a drive without either).
func rbStampOf(drive string) string {
	dir, out := filepath.Join(mediaRoot(), drive), ""
	if _, st, err := rbExport(dir); err == nil {
		out = fmt.Sprintf("|0 %d %d", st.Size(), st.ModTime().UnixNano())
	}
	for i, p := range []string{rbSnapshotName, rbStateName} {
		if st, err := os.Stat(filepath.Join(dir, "Engine Library", "Database2", p)); err == nil {
			out += fmt.Sprintf("|%d %d %d", i+1, st.Size(), st.ModTime().UnixNano())
		}
	}
	if out == "" {
		return ""
	}
	return drive + out + "\n"
}

// rbShows: which library's tracks the deck shows from the drive.
func rbShows(driveDir string) string {
	all, imported := 0, 0
	im := rbImportOf(driveDir)
	if im != nil && im.unsure {
		return showsUnsure
	}
	if err := idIndexEach(driveDir, func(id int64, t idxTrack) {
		all++
		if im.has(driveDir, t.relPath, id) {
			imported++
		}
	}); err != nil || all == 0 {
		return showsUnsure
	}
	if im == nil {
		return showsEngine
	}
	if id, commit := libInfo(driveDir); id != im.uuid || commit != im.commit {
		return showsUnsure // the list isn't about this library as it is now
	}
	switch imported {
	case 0:
		return showsEngine
	case all:
		return showsRB
	}
	return showsMerged
}

// rbStickList: the plugged-in sticks with rekordbox. mode is what they are coloured by now: a choice whose
// rekordbox colours can't be read (colours false) falls back to the tags.
func rbStickList(deck Config) []map[string]any {
	out := []map[string]any{}
	entries, err := os.ReadDir(mediaRoot())
	if err != nil {
		return out
	}
	for _, e := range entries {
		dir := filepath.Join(mediaRoot(), e.Name())
		if !validDrive(e.Name()) || !rbOnStick(dir) {
			continue
		}
		mode, ok := deck.rbMode(e.Name()), rbReadable(dir)
		if !ok {
			mode = rbTags
		}
		out = append(out, map[string]any{"drive": e.Name(), "mode": mode, "colours": ok, "shows": rbShows(dir)})
	}
	return out
}
