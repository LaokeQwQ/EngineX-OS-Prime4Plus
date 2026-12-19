package prolink

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestDBServerCDJ3000BlobReplies(t *testing.T) {
	root := t.TempDir()
	testfixture.Export(t, root)
	pdb := filepath.Join(root, "PIONEER", "rekordbox", "export.pdb")
	f, err := os.Open(pdb)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := rekordbox.ParsePDB(f, 32768)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := &DBServer{Library: lib, Root: root, tracks: map[uint32]rekordbox.Track{lib.Tracks[0].ID: lib.Tracks[0]}}
	for _, tc := range []struct {
		kind uint16
		args []dbField
		want uint16
		min  int
	}{
		{0x2003, []dbField{dbNumber(0x01080301), dbNumber(0)}, 0x4002, 4},
		{0x2004, []dbField{dbNumber(0x01080301), dbNumber(4), dbNumber(1), dbNumber(0)}, 0x4402, 4},
		{0x2104, []dbField{dbNumber(0x01080301), dbNumber(1)}, 0x4702, 4},
		{0x2204, []dbField{dbNumber(0x01080301), dbNumber(1)}, 0x4602, 4},
		{0x2904, []dbField{dbNumber(0x01080301), dbNumber(1), dbNumber(0)}, 0x4a02, 4},
	} {
		m, ok := s.analysisReply(dbMessage{tx: 7, kind: tc.kind, args: tc.args})
		if !ok || m.kind != tc.want || len(m.args) < tc.min || m.args[3].tag != 0x14 {
			t.Fatalf("kind 0x%04x reply=%+v ok=%v", tc.kind, m, ok)
		}
		if tc.kind == 0x2204 && len(m.args[3].data) < 20 {
			t.Fatal("beat grid blob missing header")
		}
	}
}
