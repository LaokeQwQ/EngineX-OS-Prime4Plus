package webui

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// The first helper pass supplies 12 seconds of silence, so BeatGridX finds no
// grid. The fallback starts the available decoder again; this second start
// fails before its header and must be reported as a decoder failure rather than
// counted as a genuine beatless track.
func TestFolderAnalyzeReportsDecoderRestartFailure(t *testing.T) {
	h := newAnalyzerHarness(t)
	h.setAnalysisEngine("beatgridx")
	path := filepath.Join(h.root, "Crate", "restart.m4a")
	writeTestFile(t, path, ftypM4A)

	dir := t.TempDir()
	payload := filepath.Join(dir, "silence.bin")
	var b bytes.Buffer
	var hdr [32]byte
	copy(hdr[:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], 44100)
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "aac")
	b.Write(hdr[:])
	b.Write(make([]byte, 44100*12*4))
	if err := os.WriteFile(payload, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "first-pass")
	helper := filepath.Join(dir, "avdec")
	script := "#!/bin/sh\n" +
		"if [ ! -e '" + marker + "' ]; then : > '" + marker + "'; /bin/cat '" + payload + "'; exit 0; fi\n" +
		"echo 'restart failed before EXAD header' >&2\n" +
		"exit 42\n"
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", helper)
	t.Setenv("PATH", t.TempDir())

	st := h.run(map[string]any{"path": filepath.Join(h.root, "Crate")})
	raw := h.rawStatus(st.ID)
	if st.State != "done-with-errors" || st.Total != 1 || st.Analyzed != 0 || len(st.Errors) != 1 || leftForPlayer(raw) != 0 {
		t.Fatalf("job: %+v left_for_player=%v; want one decoder error and nothing left for the player", st, raw["left_for_player"])
	}
	if st.Errors[0] == "" {
		t.Fatal("decoder failure was reported without a reason")
	}
}
