package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// #505 round 2: the Traktor import of a NAS track queues the write of Engine's streamed row
// (stm.db); the deck applies it with engine-guardian --heal-mount on the internal library before
// Engine starts (engine-ui-guard pre runs it whenever enginex-pending.json exists).
func TestGuardianAppliesAQueuedTraktorImportToTheStreamingDatabase(t *testing.T) {
	mount := mountFixture(t)
	db2 := filepath.Join(mount, "Engine Library", "Database2")
	mdb, err := os.ReadFile(filepath.Join(db2, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	stmPath := filepath.Join(db2, enginedb.STMFile)
	if err := os.WriteFile(stmPath, mdb, 0o644); err != nil {
		t.Fatal(err)
	}
	stm, err := sql.Open("sqlite", stmPath)
	if err != nil {
		t.Fatal(err)
	}
	defer stm.Close()
	uri := enginedb.StreamingURIPrefix + "42"
	if _, err := stm.Exec(`INSERT INTO Track(id,path,filename,uri,isAnalyzed) VALUES(50,'../../../data/downloads/TIDAL/x.mp3','x.mp3',?,0)`, uri); err != nil {
		t.Fatal(err)
	}
	p, err := enginedb.EncodePerformance(rekordbox.Track{SampleRate: 44100, Duration: 300}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stm.Exec(`INSERT OR REPLACE INTO PerformanceData(trackId,trackData,quickCues,loops) VALUES(50,?,?,?)`, p.TrackData, p.QuickCues, p.Loops); err != nil {
		t.Fatal(err)
	}
	tree := tf.TraktorSample()
	mp3 := tf.TraktorMP3(&tree, 40, 576)
	remote := enginedb.TraktorRemote{URI: uri, Name: "Sets/a.mp3", Open: func(context.Context) (io.ReaderAt, int64, func(), error) {
		return bytes.NewReader(mp3), int64(len(mp3)), func() {}, nil
	}}
	rep, err := enginedb.ImportTraktorStreamed(context.Background(), []enginedb.TraktorStreamLib{{Root: mount, DB: enginedb.STMFile}}, []enginedb.TraktorRemote{remote}, enginedb.TraktorStreamOptions{})
	if err != nil || rep.Queued != 1 {
		t.Fatalf("queue: %+v %v", rep, err)
	}
	var out, errOut bytes.Buffer
	if code := Guardian([]string{"--heal-mount", mount, "--data-only"}, &out, &errOut); code != 0 {
		t.Fatalf("guardian code=%d out=%s err=%s", code, &out, &errOut)
	}
	var blob []byte
	if err := stm.QueryRow(`SELECT quickCues FROM PerformanceData WHERE trackId=50`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	raw, err := enginedb.QUncompress(blob, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	pos := math.Float64frombits(binary.BigEndian.Uint64(raw[8+1 : 8+9])) // pad A, empty label
	if want := 30756.881*44.1 - 1105; math.Abs(pos-want) > 1e-6 {
		t.Fatalf("pad A in stm.db after the guardian: %v, want %v (out=%s err=%s)", pos, want, &out, &errOut)
	}
	if _, err := os.Stat(filepath.Join(db2, enginedb.PendingFile)); !os.IsNotExist(err) {
		t.Fatalf("queue left after the guardian: %v", err)
	}
}
