package webui

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
)

// #507: the check behind Analyze Again and Delete Stems scanned every library of every drive for one tapped track
// (95 to 105 s with two large drives). It reads the Stems of the drive that holds the track, and no other drive's.
func TestStemsPlayerRequestLooksOnlyAtItsDrive_507(t *testing.T) {
	g := newSMRig(t)
	var looked []string
	stamp := g.s.stemsMgr.mountStamp
	g.s.stemsMgr.mountStamp = func(root string) string {
		looked = append(looked, filepath.Base(root))
		if stamp != nil {
			return stamp(root)
		}
		return "mount " + root
	}
	body, err := json.Marshal(map[string]any{"libraryUuid": smUSBUUID, "trackId": 2, "action": "recalculate",
		"root": filepath.Dir(g.usb), "file": filepath.Join(g.media, "USB_DJ", "Music", "Two.mp3")})
	if err != nil {
		t.Fatal(err)
	}
	w := g.do(smReq("POST", "/v1/enginex/stems/requests/player", string(body), ""))
	if w.Code != 200 {
		t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
	}
	if !slices.Contains(looked, "USB_DJ") || slices.Contains(looked, "SD_DJ") {
		t.Fatalf("drives whose Stems were checked: %v; want only USB_DJ", looked)
	}
}
