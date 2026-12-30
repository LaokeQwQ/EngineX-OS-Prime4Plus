package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func pendingTestWrite(t *testing.T, drive, content string) string {
	t.Helper()
	dir := filepath.Join(drive, "Engine Library", "Database2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, pendingFileName)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func pendingTestListing(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			out[p] = fmt.Sprint(info.ModTime().UnixNano(), "/", info.Size())
		}
		return nil
	})
	return out
}

func TestPendingEdits(t *testing.T) {
	idxNeedPython(t)
	idxReset()
	media := t.TempDir()
	a := idxTestDrive(t, media, "A_USB", []idxTestRow{
		{"../Contents/One.mp3", "One", "Artist 1"},
		{"../Contents/Two.mp3", "Two", "Artist 2"},
	})
	pendingTestWrite(t, a, `{
  "relocate": [{"id": 1, "oldPath": "../x.mp3", "newPath": "../y.mp3", "tier": 1}, {"id": 2, "oldPath": "a", "newPath": "b", "tier": 2}],
  "hotCues": [{"trackId": 1, "index": 0, "label": "Drop", "color": "#FF0000", "positionMs": 1234.5}],
  "trackMetadata": [
    {"trackId": 2, "genre": "House", "comment": "red, peak", "label": "Lbl"},
    {"trackId": 77, "genre": "", "comment": "", "label": ""}
  ],
  "futureField": {"x": 1}
}`)
	pendingTestWrite(t, filepath.Join(media, "B_corrupt"), `{"trackMetadata": [{"trackId": 1,`)
	os.MkdirAll(filepath.Join(media, "C_noqueue", "Engine Library", "Database2"), 0o755)
	// Queue without a library: edits listed, no titles.
	pendingTestWrite(t, filepath.Join(media, "D_nolib"), `{"trackMetadata": [{"trackId": 5, "comment": "c"}]}`)
	// Too large.
	big := pendingTestWrite(t, filepath.Join(media, "E_big"), "")
	os.Truncate(big, pendingMaxBytes+1)
	// Only hot cues.
	pendingTestWrite(t, filepath.Join(media, "F_cues"), `{"hotCues": [{"trackId": 1}, {"trackId": 2}]}`)
	// The queue's name is a folder.
	os.MkdirAll(filepath.Join(media, "G_dir", "Engine Library", "Database2", pendingFileName), 0o755)
	os.WriteFile(filepath.Join(media, "stray-file"), []byte("x"), 0o644)

	before := pendingTestListing(t, media)
	drives, err := pendingEdits(media)
	if err != nil {
		t.Fatal(err)
	}
	if after := pendingTestListing(t, media); !reflect.DeepEqual(before, after) {
		t.Errorf("pendingEdits changed files:\nbefore %v\nafter  %v", before, after)
	}
	byName := map[string]pendingDrive{}
	var names []string
	for _, d := range drives {
		byName[d.Drive] = d
		names = append(names, d.Drive)
	}
	if want := []string{"A_USB", "B_corrupt", "D_nolib", "E_big", "F_cues", "G_dir"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("drives %v, want %v", names, want)
	}
	ad := byName["A_USB"]
	wantA := []pendingEdit{
		{TrackID: 2, Title: "Two", Artist: "Artist 2", Path: "Contents/Two.mp3", Genre: "House", Comment: "red, peak", Label: "Lbl"},
		{TrackID: 77},
	}
	if ad.Error != "" || ad.OtherItems != 3 || !reflect.DeepEqual(ad.Edits, wantA) {
		t.Errorf("A: %+v", ad)
	}
	if d := byName["B_corrupt"]; d.Error == "" || len(d.Edits) != 0 || d.Edits == nil {
		t.Errorf("B: %+v", d)
	}
	if d := byName["D_nolib"]; d.Error != "" || len(d.Edits) != 1 || d.Edits[0].Comment != "c" || d.Edits[0].Title != "" {
		t.Errorf("D: %+v", d)
	}
	if d := byName["E_big"]; !strings.Contains(d.Error, "too large") {
		t.Errorf("E: %+v", d)
	}
	if d := byName["F_cues"]; d.Error != "" || d.OtherItems != 2 || len(d.Edits) != 0 {
		t.Errorf("F: %+v", d)
	}
	if d := byName["G_dir"]; d.Error == "" {
		t.Errorf("G: %+v", d)
	}
	// JSON shape for the UI.
	b, _ := json.Marshal(byName["F_cues"])
	if string(b) != `{"drive":"F_cues","edits":[],"otherItems":2}` {
		t.Errorf("json: %s", b)
	}
	b, _ = json.Marshal(wantA[0])
	if string(b) != `{"trackId":2,"title":"Two","artist":"Artist 2","path":"Contents/Two.mp3","genre":"House","comment":"red, peak","label":"Lbl"}` {
		t.Errorf("json: %s", b)
	}
}

func TestPendingEditsEmptyAndMissing(t *testing.T) {
	drives, err := pendingEdits(t.TempDir())
	if err != nil || drives == nil || len(drives) != 0 {
		t.Errorf("empty media: %v %v", drives, err)
	}
	if _, err := pendingEdits(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing media root: no error")
	}
}
