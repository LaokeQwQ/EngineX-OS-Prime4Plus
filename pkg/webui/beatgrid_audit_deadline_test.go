package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// auditBeatData is a beatData blob with a two-anchor default and adjusted grid at 44.1 kHz.
func auditBeatData(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, float64(44100))
	_ = binary.Write(&buf, binary.BigEndian, float64(44100*30))
	buf.WriteByte(1)
	for range 2 {
		_ = binary.Write(&buf, binary.BigEndian, uint64(2))
		for _, m := range []struct {
			pos  float64
			beat int64
		}{{0, 0}, {44100 * 30, 60}} {
			_ = binary.Write(&buf, binary.LittleEndian, m.pos)
			_ = binary.Write(&buf, binary.LittleEndian, m.beat)
			_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
			_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
		}
	}
	b, err := enginedb.QCompress(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// #7 P1: the BeatGrid audit must stop at its request deadline while the decoder helper is still
// making progress. The helper here writes a small PCM chunk every 50 ms, so every pipe read
// returns data before the decoder's 250 ms poll; only the request's context can stop it. Before
// the fix the audit gave the library a bare Tick function and one 64 KiB read ran for about
// 1.6 s past a short deadline.
func TestBeatgridAuditDeadlineWithProgressingHelper(t *testing.T) {
	_, root, db := testlibrary.Create(t)
	music := filepath.Join(root, "Music")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	song := filepath.Join(music, "song.m4a")
	if err := os.WriteFile(song, []byte("\x00\x00\x00\x18ftypM4A "), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,title,fileType,isAnalyzed,isAvailable) VALUES(1,'../Music/song.m4a','song.m4a','song','m4a',1,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO PerformanceData(trackId,beatData) VALUES(1,?) ON CONFLICT(trackId) DO UPDATE SET beatData=excluded.beatData`, auditBeatData(t)); err != nil {
		t.Fatal(err)
	}

	helperDir := t.TempDir()
	var hdr [32]byte
	copy(hdr[0:4], "EXAD")
	binary.LittleEndian.PutUint32(hdr[4:8], 44100)
	binary.LittleEndian.PutUint32(hdr[8:12], 2)
	binary.LittleEndian.PutUint32(hdr[12:16], 16)
	copy(hdr[16:32], "aac")
	hdrFile := filepath.Join(helperDir, "hdr.bin")
	chunkFile := filepath.Join(helperDir, "chunk.bin")
	started := filepath.Join(helperDir, "started")
	if err := os.WriteFile(hdrFile, hdr[:], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chunkFile, make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	// 2 KiB of silence every 50 ms for up to 4 s: slow, but always progressing.
	script := "#!/bin/sh\n: > '" + started + "'\ncat '" + hdrFile + "'\ni=0\nwhile [ $i -lt 80 ]; do cat '" + chunkFile + "'; /bin/sleep 0.05; i=$((i+1)); done\n"
	helper := filepath.Join(helperDir, "avdec")
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", helper)
	t.Setenv("BGX_AVDEC", "")

	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: filepath.Dir(root)}, nil)
	const deadline = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/v1/enginex/beatgrid/audit?drive="+filepath.Base(root)+"&track=1", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	start := time.Now()
	s.handleBeatgridAudit(w, req)
	d := time.Since(start)
	t.Logf("audit with a %v deadline: elapsed=%v status=%d body=%s", deadline, d, w.Code, strings.TrimSpace(w.Body.String()))
	if _, err := os.Stat(started); err != nil {
		t.Fatalf("the decoder helper never ran: %v", err)
	}
	if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), "deadline") {
		t.Fatalf("status %d, body %s: want a deadline error", w.Code, w.Body.String())
	}
	// Margin for the race detector: the helper alone would keep one read busy for ~1.6 s.
	if d > deadline+500*time.Millisecond {
		t.Fatalf("audit ran %v on a %v deadline", d, deadline)
	}
}
