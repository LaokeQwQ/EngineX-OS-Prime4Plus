package webui

import (
	"os"
	"path/filepath"
	"testing"
)

// The same on the queue's path: a library that changes between the two reads stops the prune; a stable one is pruned.
func TestTrackGainPruneLibraryNeedsTwoMatchingReads(t *testing.T) {
	f := newTgFix(t, nil)
	tgReading(t, tgLibUUID, 99)
	orig := readTrackGainLibHook
	t.Cleanup(func() { readTrackGainLibHook = orig })
	reads := 0
	readTrackGainLibHook = func(mdb string) {
		if filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(mdb)))) == "ZCOPY" {
			reads++
			if reads == 1 { // after the first read of the copy, before the second
				os.RemoveAll(filepath.Join(f.media, "ZCOPY"))
			}
		}
	}
	tgCopy(t, f.media, "ZCOPY", tgLibUUID, 1)
	f.s.trackGainPruneLibrary(t.Context(), tgLibUUID)
	if !tgHas(tgLibUUID, 99) {
		t.Fatal("the queue's prune ran although a copy went between the two reads")
	}
	readTrackGainLibHook = orig
	f.s.trackGainPruneLibrary(t.Context(), tgLibUUID)
	if tgHas(tgLibUUID, 99) {
		t.Error("the queue's prune did not run with the libraries stable")
	}
}

// The keep rule: an id in either read, or above the highest id either read saw, stays; two reads of different copies
// give no rule at all.
func TestTrackGainKeepSets(t *testing.T) {
	dir := t.TempDir()
	stat := func(name string) os.FileInfo {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			if err := os.WriteFile(p, nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	a, b := stat("a.db"), stat("b.db")
	first := trackGainSnapshot{"/m/A": {uuid: "u", ids: []int64{1, 2, 5}, file: a}, "/m/B": {uuid: "u", ids: []int64{7}, file: b}}
	second := trackGainSnapshot{"/m/A": {uuid: "u", ids: []int64{1, 5, 6}, file: a}, "/m/B": {uuid: "u", ids: []int64{7}, file: b}}
	keep, ok := trackGainKeepSets(first, second, "")
	if !ok {
		t.Fatal("two matching reads gave no rule")
	}
	for id, want := range map[int64]bool{1: true, 2: true, 3: false, 4: false, 6: true, 7: true, 8: true, 100: true} {
		if got := keep["u"](id); got != want {
			t.Errorf("keep(%d) = %v, want %v", id, got, want)
		}
	}
	for name, s2 := range map[string]trackGainSnapshot{
		"a copy gone":      {"/m/A": second["/m/A"]},
		"a copy added":     {"/m/A": second["/m/A"], "/m/B": second["/m/B"], "/m/C": {uuid: "u", ids: []int64{1}, file: stat("c.db")}},
		"another uuid":     {"/m/A": second["/m/A"], "/m/B": {uuid: "v", ids: []int64{7}, file: b}},
		"another file":     {"/m/A": second["/m/A"], "/m/B": {uuid: "u", ids: []int64{7}, file: stat("d.db")}},
		"an incomplete id": {"/m/A": second["/m/A"], "/m/B": {uuid: "u", file: b}},
	} {
		if _, ok := trackGainKeepSets(first, s2, ""); ok {
			t.Errorf("%s: a rule was given", name)
		}
	}
	// With Track's AUTOINCREMENT mark: a missing id at or below it is a deleted track, above it a newer row.
	withSeq := trackGainSnapshot{"/m/A": {uuid: "u", ids: []int64{1, 2}, seq: 10, file: a}}
	withSeq2 := trackGainSnapshot{"/m/A": {uuid: "u", ids: []int64{1, 2, 11}, seq: 11, file: a}}
	keep, ok = trackGainKeepSets(withSeq, withSeq2, "")
	if !ok {
		t.Fatal("two matching reads with a mark gave no rule")
	}
	for id, want := range map[int64]bool{2: true, 3: false, 10: false, 11: true, 12: true} {
		if got := keep["u"](id); got != want {
			t.Errorf("with the mark: keep(%d) = %v, want %v", id, got, want)
		}
	}
	empty := trackGainSnapshot{"/m/A": {uuid: "u", ids: []int64{}, file: a}}
	if keep, ok := trackGainKeepSets(empty, empty, ""); !ok || keep["u"] != nil {
		t.Errorf("a library without tracks: ok=%v rule=%v, want ok and no rule", ok, keep["u"] != nil)
	}
	if keep, _ := trackGainKeepSets(first, second, "other"); len(keep) != 0 {
		t.Errorf("only another uuid: %d rules", len(keep))
	}
}
