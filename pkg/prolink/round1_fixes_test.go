package prolink

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

func TestObserveHugeBeatDoesNotPanicAndPreservesFields(t *testing.T) {
	d := NewDiscovery()
	d.SetResolver(func(dev Device) (*rekordbox.Analysis, string, string) {
		return &rekordbox.Analysis{
			Beats: []rekordbox.Beat{
				{Number: 1, BPM: 120, TimeMS: 0},
				{Number: 2, BPM: 120, TimeMS: 500},
			},
		}, "Song", "Artist"
	})

	// High-bit Beat (>= 0x80000001) previously wrapped negative on 32-bit ARM and panicked.
	for _, beat := range []uint32{0x80000001, 0xfffffffe} {
		obs := d.Observe(Device{
			Address:       "192.168.1.50",
			Number:        1,
			PacketType:    0x0a,
			TrackID:       10,
			SourcePlayer:  1,
			SourceSlot:    3,
			BPM:           120,
			Beat:          beat,
			BPMSync:       true,
			MasterHandoff: 0x02,
			PlayState1:    3,
			Playing:       true,
			LastSeen:      time.Now(),
		})
		if obs.Title != "Song" || !obs.BPMSync || obs.MasterHandoff != 0x02 || obs.PlayState1 != 3 {
			t.Fatalf("beat %#x: unexpected obs %+v", beat, obs)
		}
	}

	// 0x0b, 0x28, and 0x06 must preserve BPMSync, MasterHandoff, and PlayState1.
	for _, pt := range []byte{0x0b, 0x28, 0x06} {
		dev := Device{
			Address:    "192.168.1.50",
			Number:     1,
			PacketType: pt,
			LastSeen:   time.Now(),
		}
		if pt == 0x0b {
			dev.PlayPositionMS = 4321
			dev.PrecisePosition = true
		}
		obs := d.Observe(dev)
		if !obs.BPMSync || obs.MasterHandoff != 0x02 || obs.PlayState1 != 3 {
			t.Fatalf("packet 0x%02x lost status fields: BPMSync=%v MasterHandoff=%#x PlayState1=%d",
				pt, obs.BPMSync, obs.MasterHandoff, obs.PlayState1)
		}
	}

	// 0x0a with TrackID == 0 (track unloaded) must NOT carry over old PrecisePosition.
	unloaded := d.Observe(Device{
		Address:    "192.168.1.50",
		Number:     1,
		PacketType: 0x0a,
		TrackID:    0,
		LastSeen:   time.Now(),
	})
	if unloaded.PrecisePosition || unloaded.PlayPositionMS != 0 {
		t.Fatalf("0x0a unload carried over precise position: precise=%v pos=%d", unloaded.PrecisePosition, unloaded.PlayPositionMS)
	}
}

func TestObserveDoesNotClobberNewerStateOrDeadlockOnPanic(t *testing.T) {
	d := NewDiscovery()
	started := make(chan struct{})
	release := make(chan struct{})
	d.SetResolver(func(dev Device) (*rekordbox.Analysis, string, string) {
		if dev.TrackID == 100 {
			close(started)
			<-release
			return &rekordbox.Analysis{
				Beats: []rekordbox.Beat{{Number: 1, BPM: 128, TimeMS: 0}},
			}, "Track 100", "DJ"
		}
		return nil, "Track 200", "DJ2"
	})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		d.Observe(Device{
			Address:      "192.168.1.60",
			Number:       1,
			PacketType:   0x0a,
			TrackID:      100,
			SourcePlayer: 1,
			SourceSlot:   3,
			Playing:      true,
			LastSeen:     time.Now(),
		})
	}()
	<-started

	// High-frequency 0x0b packet during inflight resolve must NOT block on <-wait.
	posDone := make(chan Device, 1)
	go func() {
		posDone <- d.Observe(Device{
			Address:         "192.168.1.60",
			Number:          1,
			PacketType:      0x0b,
			PlayPositionMS:  9876,
			PrecisePosition: true,
			LastSeen:        time.Now(),
		})
	}()
	select {
	case got := <-posDone:
		if got.PlayPositionMS != 9876 {
			t.Fatalf("0x0b position = %d, want 9876", got.PlayPositionMS)
		}
	case <-time.After(500 * time.Millisecond):
		close(release)
		t.Fatal("0x0b packet blocked waiting on inflight 0x0a resolve")
	}

	// Newer 0x0a loads Track 200 while Track 100 is still resolving.
	d.Observe(Device{
		Address:      "192.168.1.60",
		Number:       1,
		PacketType:   0x0a,
		TrackID:      200,
		SourcePlayer: 1,
		SourceSlot:   3,
		Playing:      false,
		LastSeen:     time.Now(),
	})

	close(release)
	wg.Wait()

	devs := d.Devices(time.Now())
	if len(devs) != 1 || devs[0].TrackID != 200 || devs[0].Playing {
		t.Fatalf("stale resolve clobbered newer device state: %+v", devs)
	}

	// Panic inside resolver must clean up d.resolving and wake waiters rather than deadlocking.
	d2 := NewDiscovery()
	pStarted := make(chan struct{})
	pRelease := make(chan struct{})
	d2.SetResolver(func(dev Device) (*rekordbox.Analysis, string, string) {
		close(pStarted)
		<-pRelease
		panic("boom")
	})
	dev := Device{Address: "192.168.1.61", Number: 2, PacketType: 0x0a, TrackID: 7, SourcePlayer: 2, SourceSlot: 3}
	var pwg sync.WaitGroup
	pwg.Add(1)
	go func() {
		defer pwg.Done()
		defer func() { _ = recover() }()
		d2.Observe(dev)
	}()
	<-pStarted
	waiterDone := make(chan struct{})
	go func() {
		defer close(waiterDone)
		d2.Observe(dev)
	}()
	time.Sleep(15 * time.Millisecond)
	close(pRelease)
	pwg.Wait()
	select {
	case <-waiterDone:
	case <-time.After(time.Second):
		t.Fatal("waiter deadlocked after resolver panicked")
	}
}

func TestComputeDeckSyncFallbackBPMAndDeterministicMaster(t *testing.T) {
	info := ComputeDeckSync(
		Device{Number: 1, BPM: 128.0},
		Device{Number: 2, BPM: 126.0, Master: true},
	)
	if info.BPMDelta != 2.0 {
		t.Fatalf("BPMDelta = %v, want 2.0", info.BPMDelta)
	}

	now := time.Now()
	s1 := BuildSnapshot([]Device{
		{Address: "10.0.0.4", Number: 4, Master: true, LastSeen: now},
		{Address: "10.0.0.2", Number: 2, Master: true, LastSeen: now},
	})
	s2 := BuildSnapshot([]Device{
		{Address: "10.0.0.2", Number: 2, Master: true, LastSeen: now},
		{Address: "10.0.0.4", Number: 4, Master: true, LastSeen: now},
	})
	if s1.MasterDevice == nil || s2.MasterDevice == nil || s1.MasterDevice.Number != 2 || s2.MasterDevice.Number != 2 {
		t.Fatalf("MasterDevice non-deterministic: s1=%+v s2=%+v", s1.MasterDevice, s2.MasterDevice)
	}
}

func TestBuildPDBRejectsOversizedRow(t *testing.T) {
	track := rekordbox.Track{
		ID:         1,
		Path:       "/Music/a.wav",
		Title:      "Huge",
		Comment:    strings.Repeat("x", 5000),
		BPM:        120,
		Duration:   180,
		SampleRate: 44100,
	}
	if _, err := BuildPDB([]rekordbox.Track{track}, nil); err == nil {
		t.Fatal("BuildPDB accepted a row exceeding 4096-byte page capacity")
	}
}

func TestDBServerFieldMaxBelow64KAndMessageTotalCap(t *testing.T) {
	// 1. maxBlob < 65536 must be enforced on 0x14 blobs (previously bypassed when f.n <= 65536).
	blob := (dbField{tag: 0x14, data: make([]byte, 200)}).appendTo(nil)
	if _, err := readDBFieldMax(bytes.NewReader(blob), 100); err == nil {
		t.Fatal("readDBFieldMax(100) accepted 200-byte blob")
	}

	// 2. Per-message total blob cap must reject multiple blobs summing past maxBlob before allocating.
	msg := compactWire(1, 0x4002,
		dbField{tag: 0x14, data: make([]byte, 600)},
		dbField{tag: 0x14, data: make([]byte, 600)},
	)
	if _, err := readDBMessageMax(bytes.NewReader(msg), 1000); err == nil {
		t.Fatal("readDBMessageMax(1000) accepted two 600-byte blobs (1200 total)")
	}
}

func TestExportReclaimsMasterAfterSilentPeerDisconnect(t *testing.T) {
	cdj := net.IPv4(127, 63, 0, 2)
	r := &exportRun{player: 3, deck: ExportDeck{Master: true, Playing: true, BPM: 128}}

	r.mu.Lock()
	r.handoff = 2
	r.heardLocked(cdj, peerStatus(2, "CDJ-3000", 0xbc, 1, 0xff, 8))
	if r.statusPacket()[0x89]&0x20 != 0 {
		r.mu.Unlock()
		t.Fatal("still master immediately after handoff")
	}
	// Simulate peer 2 disappearing silently for > 1s.
	r.masters[2] = time.Now().Add(-2 * time.Second)
	pkt := r.statusPacket()
	mastersLeft := len(r.masters)
	r.mu.Unlock()

	if mastersLeft != 0 {
		t.Fatalf("stale r.masters entry not pruned: %d remaining", mastersLeft)
	}
	if pkt[0x89]&0x20 == 0 {
		t.Fatal("export did not reclaim tempo master after silent peer master expired")
	}
}

func TestNFSServerFattrNoUint32BlockWrap(t *testing.T) {
	s := &NFSServer{}
	out := &xdr{}
	s.fattr(out, "big.wav", fakeFileInfo{size: (1 << 32) - 1})
	r := &reader{b: out.Bytes()}
	for i := 0; i < 8; i++ {
		_ = r.u32()
	}
	blocks := r.u32()
	if blocks != 8388608 {
		t.Fatalf("fattr blocks for 4GiB-1 file = %d, want 8388608", blocks)
	}
}

type fakeFileInfo struct{ size int64 }

func (f fakeFileInfo) Name() string       { return "big.wav" }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() fs.FileMode  { return 0o644 }
func (f fakeFileInfo) ModTime() time.Time { return time.Unix(1700000000, 0) }
func (f fakeFileInfo) IsDir() bool        { return false }
func (f fakeFileInfo) Sys() any           { return nil }

func TestNFSClientInvalidatesStalePortAfterRestart(t *testing.T) {
	root := t.TempDir()
	testfixture.Export(t, root)
	srv1 := &NFSServer{Root: root}
	if err := srv1.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	pmPort := srv1.PortmapPort()
	c := &NFSClient{IP: net.IPv4(127, 0, 0, 1), Portmap: pmPort, Timeout: 40 * time.Millisecond}
	if _, _, err := c.Lookup(context.Background(), "/C/", "/PIONEER/rekordbox/export.pdb"); err != nil {
		srv1.Close()
		t.Fatalf("initial Lookup: %v", err)
	}
	srv1.Close()

	// Restart NFS server on the same portmap port with a new ephemeral NFS/MOUNT port.
	srv2 := &NFSServer{Root: root}
	if err := srv2.Listen("127.0.0.1:" + itoa(pmPort)); err != nil {
		t.Skipf("could not rebind portmap port %d: %v", pmPort, err)
	}
	defer srv2.Close()

	// First call against stale cached port fails & invalidates cache; next call re-queries portmap and succeeds.
	_, _, _ = c.Lookup(context.Background(), "/C/", "/PIONEER/rekordbox/export.pdb")
	if _, _, err := c.Lookup(context.Background(), "/C/", "/PIONEER/rekordbox/export.pdb"); err != nil {
		t.Fatalf("Lookup after NFS server restart failed (stale port not invalidated): %v", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestRekordboxBlobValidatesReplyMetadata(t *testing.T) {
	cases := []struct {
		name  string
		reply func(m dbMessage) []byte
		want  []byte
		err   bool
	}{
		{
			name: "wrong_tx",
			reply: func(m dbMessage) []byte {
				return compactWire(m.tx+1, 0x4602, dbNumber(0x2204), dbNumber(0), dbNumber(3), dbField{tag: 0x14, data: []byte{1, 2, 3}})
			},
			err: true,
		},
		{
			name: "wrong_reply_kind",
			reply: func(m dbMessage) []byte {
				return compactWire(m.tx, 0x4002, dbNumber(0x2204), dbNumber(0), dbNumber(3), dbField{tag: 0x14, data: []byte{1, 2, 3}})
			},
			err: true,
		},
		{
			name: "wrong_req_kind",
			reply: func(m dbMessage) []byte {
				return compactWire(m.tx, 0x4602, dbNumber(0x2104), dbNumber(0), dbNumber(3), dbField{tag: 0x14, data: []byte{1, 2, 3}})
			},
			err: true,
		},
		{
			name: "length_mismatch",
			reply: func(m dbMessage) []byte {
				return compactWire(m.tx, 0x4602, dbNumber(0x2204), dbNumber(0), dbNumber(5), dbField{tag: 0x14, data: []byte{1, 2, 3}})
			},
			err: true,
		},
		{
			name: "nonzero_status_returns_nil",
			reply: func(m dbMessage) []byte {
				return compactWire(m.tx, 0x4602, dbNumber(0x2204), dbNumber(50), dbNumber(3), dbField{tag: 0x14, data: []byte{1, 2, 3}})
			},
			want: nil,
			err:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeRekordbox(t, nil)
			f.reply = tc.reply
			l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			got, err := l.BeatGrid(5)
			if (err != nil) != tc.err || !bytes.Equal(got, tc.want) {
				t.Fatalf("BeatGrid: got=%v err=%v, want=%v wantErr=%v", got, err, tc.want, tc.err)
			}
		})
	}
}

func TestMediaCacheCachedAnalysisNotBlockedBySlowNFSResolve(t *testing.T) {
	m, dev, host, _ := localMedia(t)
	// Point resolve at a silent UDP port so c.Lookup blocks waiting on timeout.
	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	m.Portmap = silent.LocalAddr().(*net.UDPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	m.Context = ctx

	otherDev := dev
	otherDev.SourcePlayer = 4
	otherDev.SourceSlot = 2
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.resolve(otherDev, net.IPv4(127, 0, 0, 1))
	}()
	time.Sleep(30 * time.Millisecond)

	start := time.Now()
	anlz, title, _ := m.CachedAnalysis(dev, host)
	elapsed := time.Since(start)
	if anlz == nil || title == "" {
		t.Fatalf("CachedAnalysis returned empty: anlz=%v title=%q", anlz, title)
	}
	if elapsed > 150*time.Millisecond {
		t.Fatalf("CachedAnalysis blocked %s behind unrelated slow NFS resolve", elapsed)
	}
	<-done
}

func TestEngineExportWorkerStopsOnEjectingMark(t *testing.T) {
	oldDir := EjectingDir
	EjectingDir = t.TempDir()
	t.Cleanup(func() { EjectingDir = oldDir })

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "PIONEER", "rekordbox"), 0755); err != nil {
		t.Fatal(err)
	}
	pdbPath := filepath.Join(root, "PIONEER", "rekordbox", "export.pdb")
	if err := os.WriteFile(pdbPath, []byte("stub"), 0644); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(pdbPath)
	if err := os.WriteFile(filepath.Join(root, generatedMarker), []byte(pdbStamp(st)), 0644); err != nil {
		t.Fatal(err)
	}
	// Mark root as ejecting before starting worker.
	if err := os.WriteFile(EjectingMark(root), nil, 0644); err != nil {
		t.Fatal(err)
	}
	startEngineExportWorker(root, filepath.Join(root, "Engine Library", "Database2", "m.db"), "s", "st", engineExportProgress{}, []engineExportJob{{exportID: 1, path: "/a.wav"}})
	stopEngineExportWorker(root)
	if _, err := os.Stat(filepath.Join(root, "PIONEER", "USBANLZ", "P001", "ANLZ0000.DAT")); !os.IsNotExist(err) {
		t.Fatalf("worker wrote ANLZ despite EjectingMark: %v", err)
	}
}
