package webui

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Issue #2 review: once the render receipt of a file has rolled over, the deck keeps its label from
// stems-source-memory.json. The Stems Manager reads the same memory, so both say the same maker.
func TestStemsManagerUsesTheLabelMemoryLikeTheDeck(t *testing.T) {
	g := newSMRig(t)
	fi, err := os.Stat(filepath.Join(g.usb, smOwnStem))
	if err != nil {
		t.Fatal(err)
	}
	mem := newStemSourceMemory()
	mem.Libs[smUSBUUID] = map[string]stemSourceMemo{
		smOwnStem: {Engine: "htdemucs", Model: "htdemucs_ft", Size: fi.Size(), MTime: fi.ModTime().Unix()},
	}
	// Another file once had this name: its size differs, so the memory does not apply to the file now on disk.
	mem.Libs[smSDUUID] = map[string]stemSourceMemo{"1 " + smSDUUID + ".stems": {Engine: "hpss", Size: 1, MTime: fi.ModTime().Unix()}}
	mem.save(g.state)
	memPath := filepath.Join(g.state, stemSourceMemoryName)
	before, err := os.ReadFile(memPath)
	if err != nil {
		t.Fatal(err)
	}

	all := g.files(t, "")
	own := all["USB_DJ/"+smOwnStem]
	if own.Engine != "htdemucs" || own.EngineLabel != "htdemucs / htdemucs_ft" {
		t.Fatalf("remembered file: engine=%q label=%q, want htdemucs / htdemucs_ft", own.Engine, own.EngineLabel)
	}
	other := all["SD_DJ/1 "+smSDUUID+".stems"]
	if other.Engine != "stock" {
		t.Fatalf("a different file under a remembered name: engine=%q, want stock", other.Engine)
	}
	if desk := all["USB_DJ/"+smDeskStem]; desk.Engine != "desktop" {
		t.Fatalf("Desktop export: engine=%q", desk.Engine)
	}
	// Reading the memory for the page never writes it.
	if after, err := os.ReadFile(memPath); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the page changed the memory file (err %v)", err)
	}
	// The engine filter offers the remembered maker.
	w := g.do(smReq("GET", "/api/stems/files?engine=htdemucs", "", ""))
	var resp struct {
		Files []smFile `json:"files"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range resp.Files {
		if f.Filename == smOwnStem {
			found = true
		}
	}
	if !found {
		t.Fatalf("engine=htdemucs filter misses the remembered file: %+v", resp.Files)
	}
}
