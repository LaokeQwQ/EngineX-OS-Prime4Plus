package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
	"github.com/Cd1s/EngineX-OS/pkg/bridge/bridgetest"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// What a Pro DJ Link peer gets for a track of a stick equals this deck's library row of it, so two
// decks sync the same beats: once rb-bridge's background import wrote the row (Rules 9 grid), the
// Link analysis is that row's; before the import both are the exact source grid (rekordbox_owner_grid.go).
// A computer's Link answers the grid over dbserver without PQT2 residuals, so its inputs equal the
// stick's only for grids without them; a dynamic PQT2 grid is followed on the player-medium path,
// where the peer reads the stick's own ANLZ files (TestPort2PlayerMediaFollowsTheOwnersImport).
func TestPort2RekordboxLinkAnalysisMatchesBridge(t *testing.T) {
	for _, format := range []string{"mp3", "mp3 info", "aac"} {
		t.Run(format, func(t *testing.T) { p2AssertLinkMatchesBridge(t, format) })
	}
}

// p2Stick is a rekordbox export on a stick: one track, its audio and its ANLZ files.
type p2Stick struct {
	root, rel string
	file      []byte
	dat, ext  []byte
}

func p2Write(t *testing.T, format string) p2Stick {
	t.Helper()
	root := t.TempDir()
	s := p2Stick{root: root, rel: testfixture.LargeTrackPath(1), dat: testfixture.DAT(), ext: testfixture.EXT()}
	if format == "aac" {
		s.rel, s.file = testfixture.AACExport(t, root), testfixture.AACWithPriming()
		return s
	}
	testfixture.LargeExport(t, root, 1)
	file := testfixture.MP3WithLAMETag()
	if format == "mp3 info" {
		copy(file[36:], "Info")
	}
	frames := 100
	if format == "mp3 dynamic" {
		frames = 1300 // about 34 s: room for the 64 beats of p2DynamicANLZ
		s.dat, s.ext = p2DynamicANLZ()
		base := "PIONEER/USBANLZ/P001/ANLZ0000"
		testfixture.Write(t, root, base+".DAT", s.dat)
		testfixture.Write(t, root, base+".EXT", s.ext)
	}
	file = append(file, bytes.Repeat(file[417:834], frames)...)
	binary.BigEndian.PutUint32(file[44:], uint32(frames+2))
	binary.BigEndian.PutUint32(file[48:], uint32(len(file)))
	testfixture.Write(t, root, s.rel, file)
	s.file = file
	return s
}

// p2DynamicANLZ is a dynamic grid as rekordbox exports it: 64 beats of a 120 -> 126 BPM ramp whose
// PQTZ milliseconds and PQT2 residuals carry up to 4.5 ms of lattice noise, flagged variable, so the
// import's Rules 9 fit really moves beats. The cue sections are the shared fixture's.
func p2DynamicANLZ() (dat, ext []byte) {
	const n = 64
	beats := make([]byte, 12+8*n)
	binary.BigEndian.PutUint32(beats[4:], 0x80000)
	binary.BigEndian.PutUint32(beats[8:], n)
	pqt2 := make([]byte, 44+2*n)
	binary.BigEndian.PutUint32(pqt2[4:], 0x02000002) // the variable-grid flag
	binary.BigEndian.PutUint32(pqt2[28:], n)
	at, seed := 100.0, uint32(12345)
	for i := 0; i < n; i++ {
		bpm := 120 + 6*float64(i)/(n-1)
		seed = seed*1103515245 + 12345
		x := at + float64(int(seed>>16)%10-5)*0.9 // -4.5 .. +3.6 ms, scattered
		ms := math.Floor(x)
		p := beats[12+8*i:]
		binary.BigEndian.PutUint16(p, uint16(i%4+1))
		binary.BigEndian.PutUint16(p[2:], uint16(math.Round(bpm*100)))
		binary.BigEndian.PutUint32(p[4:], uint32(ms))
		binary.BigEndian.PutUint16(pqt2[44+2*i:], uint16(min(math.Round((x-ms)*1000), 999)))
		at += 60000 / bpm
	}
	d, e := testfixture.DAT(), testfixture.EXT()
	cues := d[28+int(binary.BigEndian.Uint32(d[36:])):] // the sections after the fixture's PQTZ
	return testfixture.PMAI(testfixture.Section("PQTZ", 24, beats), cues), testfixture.PMAI(e[28:], testfixture.Section("PQT2", 56, pqt2))
}

// p2Row is this deck's library row of the track after the import: trackData, overviewWaveFormData,
// beatData, quickCues, loops, and its analysed flag.
func p2Row(t *testing.T, root string) ([][]byte, int) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library/Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want := make([][]byte, 5)
	var analysed int
	var locked sql.NullBool
	err = db.QueryRow(`SELECT p.trackData,p.overviewWaveFormData,p.beatData,p.quickCues,p.loops,t.isAnalyzed,t.isBeatGridLocked
		FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.pdbImportKey=1`).
		Scan(&want[0], &want[1], &want[2], &want[3], &want[4], &analysed, &locked)
	if err != nil || analysed != 1 || locked.Bool || len(want[2]) == 0 || len(want[3]) == 0 {
		t.Fatalf("bridge row: %v analysed=%d locked=%v", err, analysed, locked)
	}
	return want, analysed
}

// p2Direct is the bridge's own direct read of the row (OnDemandBuilder): the exact source grid the
// deck's hook fills a row with before the background import.
func p2Direct(t *testing.T, root string) rbstate.Perf {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(root, "Engine Library/Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	var enginePath string
	var key, length sql.NullInt64
	var bpm sql.NullFloat64
	err = db.QueryRow(`SELECT id,path,key,bpmAnalyzed,length FROM Track WHERE pdbImportKey=1`).Scan(&id, &enginePath, &key, &bpm, &length)
	_ = db.Close()
	if err != nil {
		t.Fatalf("bridge row facts: %v", err)
	}
	req := bridge.OnDemandRequest{Mount: root, EnginePath: enginePath, EngineID: id, EngineKey: -1, EngineBPM: bpm.Float64, EngineLen: int(length.Int64)}
	if key.Valid {
		req.EngineKey = int(key.Int64)
	}
	res, err := bridge.NewOnDemandBuilder().Build(context.Background(), req)
	if err != nil {
		t.Fatalf("bridge direct read: %v", err)
	}
	direct, err := rbstate.DecodePerf(res.RBXA1)
	if err != nil || len(direct.Beats) == 0 {
		t.Fatalf("bridge direct read: %v, %d beat bytes", err, len(direct.Beats))
	}
	return direct
}

// p2Link is this deck loading the stick's track from a rekordbox Link whose NFS export is that stick.
type p2Link struct {
	e   *rbxEnv
	id  int64
	one rekordbox.Track
}

func p2LinkUp(t *testing.T, s p2Stick) *p2Link {
	t.Helper()
	lib, err := rekordbox.ReadPDB(filepath.Join(s.root, "PIONEER/rekordbox/export.pdb"))
	if err != nil {
		t.Fatal(err)
	}
	a := &rekordbox.Analysis{}
	for _, raw := range [][]byte{s.dat, s.ext, testfixture.EX2()} {
		part, err := rekordbox.ParseAnalysis(raw)
		if err != nil {
			t.Fatal(err)
		}
		a.Merge(part)
	}
	var one rekordbox.Track
	for _, tr := range lib.Tracks {
		if tr.ID == 1 {
			one = tr
		}
	}
	paths := map[uint32]string{1: "/" + s.rel}
	e := newRbxEnv(t, paths)
	nfs := &prolink.NFSServer{Root: s.root}
	if err := nfs.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nfs.Close)
	oldExport, oldRecheck := rbxExport, rbxOwnerRecheck
	t.Cleanup(func() { rbxExport, rbxOwnerRecheck = oldExport, oldRecheck })
	rbxExport, rbxOwnerRecheck = "/C/", 0
	p2ForgetOwners()
	t.Cleanup(p2ForgetOwners)
	rbxNFS = func(ip net.IP) *prolink.NFSClient {
		return &prolink.NFSClient{IP: ip, Portmap: nfs.PortmapPort(), Timeout: time.Second}
	}
	prefix, audio, err := rbxNFS(net.IPv4(127, 0, 0, 1)).FetchPrefix(t.Context(), rbxExport, paths[1], 32<<10)
	if err != nil || audio.Size != uint32(len(s.file)) || !bytes.Equal(prefix, s.file[:32<<10]) {
		t.Fatalf("NFS prefix: %d of %d bytes: %v", len(prefix), len(s.file), err)
	}
	link := rb7Link{fakeRbxLink{paths}, one, a, map[string][]byte{"DAT": s.dat, "EXT": s.ext, "2EX": testfixture.EX2()}}
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) { return link, nil }
	old := rbxAnalysisDir
	rbxAnalysisDir = t.TempDir()
	t.Cleanup(func() { rbxAnalysisDir = old })
	t.Cleanup(rbxAnalysisJobs.Wait)
	ids, _ := e.trackIDs(t, "Tracks")
	return &p2Link{e: e, id: ids["First"], one: one}
}

func p2ForgetOwners() {
	rbxOwnerSnaps.Lock()
	clear(rbxOwnerSnaps.m)
	rbxOwnerSnaps.Unlock()
}

// bin is the analysis this deck's hook reads for the track.
func (l *p2Link) bin(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(rbxAnalysisPath(l.id))
	if err != nil {
		t.Fatalf("analysis not ready: %v", err)
	}
	if len(rbxBlobs(b)) != 5 {
		t.Fatalf("analysis blobs: %d", len(rbxBlobs(b)))
	}
	return b
}

// browse is the next browse of the list with the track on it (the prefetch's refresh of a ready row).
func (l *p2Link) browse(t *testing.T) {
	t.Helper()
	rbxSession.Lock()
	defer rbxSession.Unlock()
	if !l.e.s.tidal.rbxPrefetchOne(t.Context(), "127.0.0.1", l.id, 1) {
		t.Fatal("no prefetch session")
	}
}

func p2AssertLinkMatchesBridge(t *testing.T, format string) {
	t.Helper()
	s := p2Write(t, format)
	bridgetest.Import(t, s.root)
	want, analysed := p2Row(t, s.root)
	l := p2LinkUp(t, s)
	b := l.bin(t)
	if _, err := os.Stat(filepath.Join(rbxAnalysisDir, ".loading")); err != nil {
		t.Fatalf("analysis hook not enabled: %v", err)
	}
	if b[len(b)-1] != byte(analysed) {
		t.Errorf("Link analysed flag %d differs from bridge %d", b[len(b)-1], analysed)
	}
	got := rbxBlobs(b)
	for i, name := range []string{"trackData", "overviewWaveFormData", "beatData", "quickCues", "loops"} {
		if !bytes.Equal(got[i], want[i]) {
			t.Errorf("%s differs: got %d bytes, bridge %d", name, len(got[i]), len(want[i]))
		}
	}
	replay, err := os.ReadFile(rbxAnalysisPath(l.id) + ".perf")
	if err != nil {
		t.Fatal(err)
	}
	expectedReplay, err := perfFromBlobs(l.one.BPM, want[0], want[2], want[1])
	if err != nil || !bytes.Equal(replay, expectedReplay) {
		t.Fatalf("download replay differs: %v", err)
	}
}

// Before the stick's background import, the Link gives the exact grid the owner's direct read
// gives; at the next browse after the import it gives the row the import wrote.
func TestPort2LinkFollowsTheOwnersImport(t *testing.T) {
	for _, format := range []string{"mp3", "aac"} {
		t.Run(format, func(t *testing.T) {
			s := p2Write(t, format)
			ctx := context.Background()
			if _, err := bridge.ConvertAtMount(ctx, s.root, bridge.MountOptions{}); err != nil {
				t.Fatalf("mount window: %v", err)
			}
			snap, err := rbstate.Load(filepath.Join(s.root, "Engine Library/Database2"))
			if err != nil {
				t.Fatal(err)
			}
			if tr, ok := snap.TrackAt(s.rel); !ok || tr.Perf == rbstate.PerfApplied {
				t.Fatalf("before the background import the row must not hold its write: %v %+v", ok, tr)
			}
			direct := p2Direct(t, s.root)
			l := p2LinkUp(t, s)
			if got := rbxBlobs(l.bin(t)); !bytes.Equal(got[2], direct.Beats) {
				t.Fatalf("before the import: Link grid %d bytes, the owner's exact read %d", len(got[2]), len(direct.Beats))
			}

			if _, err := bridge.FillInBackground(ctx, s.root, bridge.FillOptions{}); err != nil {
				t.Fatalf("background job: %v", err)
			}
			if _, err := bridge.ConvertAtMount(ctx, s.root, bridge.MountOptions{Publish: true}); err != nil {
				t.Fatalf("publishing window: %v", err)
			}
			want, _ := p2Row(t, s.root)
			if bytes.Equal(want[2], direct.Beats) {
				t.Fatal("the import wrote the exact grid: Rules 9 did not convert this fixture")
			}
			l.browse(t)
			got := rbxBlobs(l.bin(t))
			if !bytes.Equal(got[2], want[2]) {
				t.Fatalf("after the import: Link grid %d bytes, the owner's row %d", len(got[2]), len(want[2]))
			}
			if !bytes.Equal(got[3], want[3]) || !bytes.Equal(got[4], want[4]) {
				t.Fatal("after the import the cues or loops left the owner's row")
			}
			if prev, err := os.ReadFile(rbxAnalysisPath(l.id) + ".previous"); err != nil || !bytes.Equal(rbxBlobs(prev)[2], direct.Beats) {
				t.Fatalf("the hook's predecessor is not the exact analysis: %v", err)
			}
		})
	}
}

// The stick's background import applies Rules 9: its row holds fewer anchors than the exact grid,
// over the same beats. The constant grid collapses within the PQTZ millisecond floor; the dynamic
// fixture's fit moves beats (more than 0.5 ms) but never past the fit's 30 ms cap.
func TestPort2BackgroundImportFitsTheGrid(t *testing.T) {
	for _, tc := range []struct {
		format       string
		minMS, maxMS float64
	}{{"mp3", 0, 0.6}, {"mp3 info", 0, 0.6}, {"aac", 0, 0.6}, {"mp3 dynamic", 0.5, 30}} {
		t.Run(tc.format, func(t *testing.T) {
			s := p2Write(t, tc.format)
			bridgetest.Import(t, s.root)
			want, _ := p2Row(t, s.root)
			sr, fitted := p2Markers(t, want[2])
			_, exact := p2Markers(t, p2Direct(t, s.root).Beats)
			if len(fitted) < 2 || len(exact) < 2 || len(fitted) >= len(exact) {
				t.Fatalf("background row has %d anchors, the exact grid %d: no Rules 9 fit", len(fitted), len(exact))
			}
			if fitted[0].beat != exact[0].beat || fitted[len(fitted)-1].beat != exact[len(exact)-1].beat {
				t.Fatalf("grids cover different beats: fitted %d..%d, exact %d..%d",
					fitted[0].beat, fitted[len(fitted)-1].beat, exact[0].beat, exact[len(exact)-1].beat)
			}
			worst := 0.0
			for _, m := range exact {
				worst = math.Max(worst, math.Abs(p2Position(fitted, m.beat)-m.position)*1000/sr)
			}
			t.Logf("%s: %d anchors fitted from %d exact, worst beat shift %.4f ms", tc.format, len(fitted), len(exact), worst)
			if worst < tc.minMS || worst > tc.maxMS {
				t.Fatalf("worst beat shift %.4f ms outside [%.1f, %.1f] ms", worst, tc.minMS, tc.maxMS)
			}
		})
	}
}

type p2Marker struct {
	position float64
	beat     int64
}

// p2Markers reads the default grid of an Engine beatData blob.
func p2Markers(t *testing.T, blob []byte) (float64, []p2Marker) {
	t.Helper()
	raw, err := enginedb.QUncompress(blob, 1<<20)
	if err != nil || len(raw) < 25 {
		t.Fatalf("beatData: %v, %d bytes", err, len(raw))
	}
	sr := math.Float64frombits(binary.BigEndian.Uint64(raw))
	n := int(binary.BigEndian.Uint64(raw[17:]))
	if sr <= 0 || n < 0 || len(raw) < 25+24*n {
		t.Fatalf("beatData header: rate %v, %d markers in %d bytes", sr, n, len(raw))
	}
	out := make([]p2Marker, n)
	for i := range out {
		o := 25 + 24*i
		out[i] = p2Marker{math.Float64frombits(binary.LittleEndian.Uint64(raw[o:])), int64(binary.LittleEndian.Uint64(raw[o+8:]))}
	}
	return sr, out
}

// p2Position interpolates a beat's sample position between the grid's anchors.
func p2Position(m []p2Marker, beat int64) float64 {
	for i := 0; i+1 < len(m); i++ {
		if beat <= m[i+1].beat {
			return m[i].position + float64(beat-m[i].beat)*(m[i+1].position-m[i].position)/float64(m[i+1].beat-m[i].beat)
		}
	}
	return math.NaN()
}

// An EngineX deck that owns a stick exports it on Pro DJ Link as a player's USB; a peer reads the
// stick's export and ANLZ files over its NFS (as a CDJ's). Before the owner's background import the
// peer's grid is the owner's exact direct read; at its next load after the import it is the row the
// import wrote (dynamic PQT2 grid: the fit moves beats), with the exact analysis kept as .previous.
func TestPort2PlayerMediaFollowsTheOwnersImport(t *testing.T) {
	s := p2Write(t, "mp3 dynamic")
	ctx := context.Background()
	if _, err := bridge.ConvertAtMount(ctx, s.root, bridge.MountOptions{}); err != nil {
		t.Fatalf("mount window: %v", err)
	}
	direct := p2Direct(t, s.root)

	e := newRbxEnv(t, nil)
	nfs := &prolink.NFSServer{Root: s.root}
	if err := nfs.Listen("127.63.0.8:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nfs.Close)
	oldNFS, oldRoom, oldDir, oldRecheck := rbxPlayerNFS, rbxRoom, rbxAnalysisDir, rbxOwnerRecheck
	t.Cleanup(func() { rbxPlayerNFS, rbxRoom, rbxAnalysisDir, rbxOwnerRecheck = oldNFS, oldRoom, oldDir, oldRecheck })
	rbxPlayerNFS = func(ip net.IP) *prolink.NFSClient {
		return &prolink.NFSClient{IP: ip, Portmap: nfs.PortmapPort(), Timeout: time.Second}
	}
	rbxRoom = func(*syscall.Statfs_t, int64) int64 { return 1 << 30 }
	rbxAnalysisDir, rbxOwnerRecheck = t.TempDir(), 0
	p2ForgetOwners()
	t.Cleanup(p2ForgetOwners)
	t.Cleanup(rbxAnalysisJobs.Wait)
	snap, _ := json.Marshal(prolink.Snapshot{Devices: []prolink.Device{{Name: "CDJ-3000", Number: 2, Address: "127.63.0.8", PacketType: 0x06, LastSeen: time.Now()}}})
	os.WriteFile(filepath.Join(e.s.cfg.StateDir, "prolink.json"), snap, 0o644)
	var ui struct{ RekordboxName string }
	for i := 0; i < 200 && ui.RekordboxName == ""; i++ {
		tidalGet(t, e.base, "/v1/enginex/ui", 200, &ui)
		time.Sleep(10 * time.Millisecond)
	}
	ids, names := e.trackIDs(t, "CDJ-3000 #2 USB / Tracks")
	if len(ids) != 1 {
		t.Fatalf("tracks: %v", names)
	}
	var id int64
	for _, v := range ids {
		id = v
	}
	load := func() []byte {
		t.Helper()
		tidalGet(t, e.base, "/v1/tracks/"+strconv.FormatInt(id, 10)+"/playbackinfopostpaywall", 200, nil)
		resp, err := http.Get(e.base + "/v1/stream/" + strconv.FormatInt(id, 10) + ".mp3")
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		var b []byte
		for i := 0; i < 300 && len(b) == 0; i++ {
			b, _ = os.ReadFile(rbxAnalysisPath(id))
			time.Sleep(10 * time.Millisecond)
		}
		if len(rbxBlobs(b)) != 5 {
			t.Fatalf("analysis blobs: %d", len(rbxBlobs(b)))
		}
		return b
	}
	if got := rbxBlobs(load()); !bytes.Equal(got[2], direct.Beats) {
		t.Fatalf("before the import: peer grid %d bytes, the owner's exact read %d", len(got[2]), len(direct.Beats))
	}

	if _, err := bridge.FillInBackground(ctx, s.root, bridge.FillOptions{}); err != nil {
		t.Fatalf("background job: %v", err)
	}
	if _, err := bridge.ConvertAtMount(ctx, s.root, bridge.MountOptions{Publish: true}); err != nil {
		t.Fatalf("publishing window: %v", err)
	}
	want, _ := p2Row(t, s.root)
	if bytes.Equal(want[2], direct.Beats) {
		t.Fatal("the import wrote the exact grid: Rules 9 did not convert this fixture")
	}
	got := rbxBlobs(load())
	for i := 0; i < 300 && !bytes.Equal(got[2], want[2]); i++ { // the load's job publishes the replaced analysis
		time.Sleep(10 * time.Millisecond)
		if b, err := os.ReadFile(rbxAnalysisPath(id)); err == nil && len(rbxBlobs(b)) == 5 {
			got = rbxBlobs(b)
		}
	}
	if !bytes.Equal(got[2], want[2]) {
		t.Fatalf("after the import: peer grid %d bytes, the owner's row %d", len(got[2]), len(want[2]))
	}
	if prev, err := os.ReadFile(rbxAnalysisPath(id) + ".previous"); err != nil || !bytes.Equal(rbxBlobs(prev)[2], direct.Beats) {
		t.Fatalf("the hook's predecessor is not the exact analysis: %v", err)
	}
}

// A browse refresh of a computer's ready row looks the computer's volume up for an rb-bridge snapshot
// only once the share-aware first analysis has found one there: a computer reached through a share
// (TestSMBRekordboxRangeAndSharedCache: "SMB should precede NFS") is never asked over NFS.
func TestRbxRefreshDoesNotLookAComputerUpOverNFSFirst(t *testing.T) {
	paths := map[uint32]string{1: "/Users/dj/Music/x.mp3"}
	e := newRbxEnv(t, paths)
	old := rbxAnalysisDir
	rbxAnalysisDir = t.TempDir()
	t.Cleanup(func() { rbxAnalysisDir = old })
	p2ForgetOwners()
	t.Cleanup(p2ForgetOwners)
	rbxNFS = func(net.IP) *prolink.NFSClient {
		t.Error("a browse refresh looked the computer's volume up over NFS")
		return &prolink.NFSClient{}
	}
	e.s.tidal.rbxRefresh(context.Background(), fakeRbxLink{paths}, "127.0.0.1", 7, 1, "", false)
}

// The first analysis of a computer's track does not ask the computer over NFS for an rb-bridge snapshot
// when this deck reaches the computer through an SMB mount (rbxFind tries SMB first): the SMB test's
// "SMB should precede NFS" (TestSMBRekordboxRangeAndSharedCache) failed in full pkg/webui runs.
func TestRbxOwnerLookupSkipsAComputerReachedOverSMB(t *testing.T) {
	e := newRbxEnv(t, map[uint32]string{1: "/Users/dj/Music/x.mp3"})
	m := RemoteMount{ID: "smb", Name: "Music", Protocol: "smb", Host: "127.0.0.1", Port: 445, RemotePath: "music",
		MountPoint: filepath.Join(e.s.mediaRoot(), "share"), Enabled: true}
	b, _ := json.Marshal([]RemoteMount{m})
	if err := os.WriteFile(e.s.mountsConfigPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	p2ForgetOwners()
	t.Cleanup(p2ForgetOwners)
	rbxNFS = func(net.IP) *prolink.NFSClient {
		t.Error("the owner lookup asked the computer over NFS before SMB")
		return &prolink.NFSClient{}
	}
	if e.s.tidal.rbxOwnerFitted(context.Background(), "127.0.0.1", "/Users/dj/Music/x.mp3") {
		t.Fatal("a computer reached over SMB has no owner's grid")
	}
}
