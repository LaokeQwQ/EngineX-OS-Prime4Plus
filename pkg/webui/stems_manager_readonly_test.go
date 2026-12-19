package webui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
)

// Issue #2 review: rows of a library on a read-only drive are listed but not actionable, and a POST for one of them is
// refused, so the deck is never asked to delete or write Stems it cannot touch.
func TestStemsManagerReadOnlyDriveIsNotActionable(t *testing.T) {
	g := newSMRig(t)
	usbRoot := filepath.Join(g.media, "USB_DJ")
	g.s.stemsMgr.readOnly = func(root string) bool { return filepath.Clean(root) == usbRoot }

	all := g.files(t, "")
	if len(all) != 4 {
		t.Fatalf("got %d files, want 4 (read-only rows stay listed): %+v", len(all), all)
	}
	for name, f := range all {
		onUSB := f.Drive == "USB_DJ"
		if onUSB && (f.Renderable || f.BlockedReason != "read_only") {
			t.Fatalf("%s on the read-only drive: renderable=%v reason=%q, want false/read_only", name, f.Renderable, f.BlockedReason)
		}
		if !onUSB && (!f.Renderable || f.BlockedReason != "") {
			t.Fatalf("%s on a writable drive: renderable=%v reason=%q", name, f.Renderable, f.BlockedReason)
		}
	}

	w := g.do(smReq("POST", "/api/stems/requests", g.smWithTokens(t, fmt.Sprintf(`{"action":"delete","items":[{"libraryUuid":%q,"trackId":1},{"libraryUuid":%q,"trackId":1}]}`, smUSBUUID, smSDUUID)), ""))
	if w.Code != http.StatusOK {
		t.Fatalf("POST = %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Queued   []smQueued       `json:"queued"`
		Rejected []map[string]any `json:"rejected"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Queued) != 1 || resp.Queued[0].LibraryUUID != smSDUUID {
		t.Fatalf("queued %+v, want only the SD track", resp.Queued)
	}
	if len(resp.Rejected) != 1 || resp.Rejected[0]["libraryUuid"] != smUSBUUID {
		t.Fatalf("rejected %+v, want the read-only USB track", resp.Rejected)
	}

	// The deck's source labels still read the read-only library.
	files, _, _ := g.s.scanAllStemFilesStatus(t.Context())
	if got := stemsSourcesFromFiles(files)[smUSBUUID]["1"]; got != "htdemucs" {
		t.Fatalf("label of the read-only library = %q, want htdemucs", got)
	}
}
