//go:build unix

package stems

import (
	"context"
	"encoding/binary"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLiveIndexWriterABISeqlockAndLifecycle(t *testing.T) {
	indexPath := filepath.Join(t.TempDir(), "enginex-live-stems-index")
	w := newLiveIndexWriter(indexPath, "")
	if w == nil {
		t.Fatal("expected non-nil liveIndexWriter")
	}

	hash := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	shmPath := "/dev/shm/enginex-live-stems-123-d2-abc.shm"
	if err := w.writeDeck(2, liveIndexEntry{
		Active:      true,
		Generation:  42,
		TotalFrames: 441000,
		SampleRate:  48000,
		Channels:    2,
		TrackHash:   hash,
		UpdatedNS:   987654321,
		SHMPath:     shmPath,
	}); err != nil {
		t.Fatalf("writeDeck(2): %v", err)
	}

	fi, err := os.Stat(indexPath)
	if err != nil {
		t.Fatalf("Stat(%s): %v", indexPath, err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("index mode = %#o, want 0600", perm)
	}

	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", indexPath, err)
	}
	if len(raw) != liveDeckCount*liveDeckIndexSize {
		t.Fatalf("index size = %d, want %d", len(raw), liveDeckCount*liveDeckIndexSize)
	}

	le := binary.LittleEndian
	// Non-target decks were initialized inactive with valid magic/version and even seq.
	for _, deck := range []int{1, 3, 4} {
		slot := raw[(deck-1)*liveDeckIndexSize : deck*liveDeckIndexSize]
		if seq := le.Uint32(slot[0:]); seq == 0 || seq&1 != 0 {
			t.Fatalf("deck %d seq = %d, want non-zero even", deck, seq)
		}
		if active := le.Uint32(slot[4:]); active != 0 {
			t.Fatalf("deck %d active = %d, want 0", deck, active)
		}
		if magic := le.Uint32(slot[48:]); magic != liveDeckIndexMagic {
			t.Fatalf("deck %d magic = %#x, want %#x", deck, magic, liveDeckIndexMagic)
		}
		if ver := le.Uint32(slot[52:]); ver != liveDeckIndexVersion {
			t.Fatalf("deck %d version = %d, want 1", deck, ver)
		}
	}

	slot2 := raw[liveDeckIndexSize : 2*liveDeckIndexSize]
	if seq := le.Uint32(slot2[0:]); seq != 4 {
		t.Fatalf("deck 2 seq = %d, want 4 (init write 2 + active write 4)", seq)
	}
	if active := le.Uint32(slot2[4:]); active != 1 {
		t.Fatalf("deck 2 active = %d, want 1", active)
	}
	if gen := le.Uint64(slot2[8:]); gen != 42 {
		t.Fatalf("deck 2 generation = %d, want 42", gen)
	}
	if total := le.Uint64(slot2[16:]); total != 441000 {
		t.Fatalf("deck 2 total_frames = %d, want 441000", total)
	}
	if rate := le.Uint32(slot2[24:]); rate != 48000 {
		t.Fatalf("deck 2 sample_rate = %d, want 48000", rate)
	}
	if ch := le.Uint32(slot2[28:]); ch != 2 {
		t.Fatalf("deck 2 channels = %d, want 2", ch)
	}
	if string(slot2[32:48]) != string(hash[:]) {
		t.Fatalf("deck 2 track_hash mismatch")
	}
	if magic := le.Uint32(slot2[48:]); magic != liveDeckIndexMagic {
		t.Fatalf("deck 2 magic = %#x", magic)
	}
	if ver := le.Uint32(slot2[52:]); ver != 1 {
		t.Fatalf("deck 2 version = %d", ver)
	}
	if updated := le.Uint64(slot2[56:]); updated != 987654321 {
		t.Fatalf("deck 2 updated_ns = %d", updated)
	}
	gotPath := string(slot2[64 : 64+len(shmPath)])
	if gotPath != shmPath || slot2[64+len(shmPath)] != 0 {
		t.Fatalf("deck 2 shm_path = %q (nul=%d)", gotPath, slot2[64+len(shmPath)])
	}

	// Overlong SHM path fails cleanly while marking slot inactive.
	tooLong := string(make([]byte, liveDeckIndexPathMax))
	if err := w.writeDeck(2, liveIndexEntry{Active: true, Generation: 43, SHMPath: tooLong}); err == nil {
		t.Fatal("expected error for overlong SHMPath")
	}
	raw, _ = os.ReadFile(indexPath)
	if active := le.Uint32(raw[liveDeckIndexSize+4:]); active != 0 {
		t.Fatalf("overlong path left active=%d, want 0", active)
	}

	// Seq wraparound past uint32 max stays non-zero even.
	w.mu.Lock()
	w.seq[0] = 0xfffffffe
	_ = w.writeLocked(1, liveIndexEntry{Active: true, Generation: 9, SHMPath: shmPath})
	gotSeq := w.seq[0]
	w.mu.Unlock()
	if gotSeq != 2 {
		t.Fatalf("wrapped seq = %d, want 2", gotSeq)
	}

	if err := w.close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(indexPath); !os.IsNotExist(err) {
		t.Fatalf("expected %s removed on close, got %v", indexPath, err)
	}
}

func TestLiveIndexWriterRecoversFromOddSeqOnReopen(t *testing.T) {
	indexPath := filepath.Join(t.TempDir(), "enginex-live-stems-index")
	stale := make([]byte, liveDeckCount*liveDeckIndexSize)
	binary.LittleEndian.PutUint32(stale[0:], 7) // simulate interrupted odd seqlock
	binary.LittleEndian.PutUint32(stale[4:], 1)
	if err := os.WriteFile(indexPath, stale, 0o644); err != nil {
		t.Fatal(err)
	}

	w := newLiveIndexWriter(indexPath, "")
	defer w.close()
	if err := w.writeDeck(3, liveIndexEntry{Active: true, Generation: 5, SHMPath: "/dev/shm/d3.shm"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(indexPath)
	if err != nil {
		t.Fatalf("Stat(%s): %v", indexPath, err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("reopened index mode = %#o, want 0600", perm)
	}
	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	// Deck 1 must be cleared to inactive and bumped past odd seq 7 -> init even seq 10.
	if seq := binary.LittleEndian.Uint32(raw[0:]); seq != 10 {
		t.Fatalf("deck 1 seq after odd reopen = %d, want 10", seq)
	}
	if active := binary.LittleEndian.Uint32(raw[4:]); active != 0 {
		t.Fatalf("deck 1 active after reopen = %d, want 0", active)
	}
}

func TestLiveSchedulerIndexAndActiveMaskLifecycle(t *testing.T) {
	indexPath := filepath.Join(t.TempDir(), "custom-live-index")
	// No piece comes in here: the jump below goes to a place that has none, which is what makes it a new generation.
	o := schedulerOpts(t, 40000, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	o.IndexPath = indexPath
	s := NewLiveScheduler(o)
	defer s.Close()

	if got := s.ActiveDeckMask(); got != 0 {
		t.Fatalf("initial ActiveDeckMask = %d, want 0", got)
	}
	if err := s.OnTrackLoadContext(context.Background(), 2, TrackLoadSpec{
		TrackPath:  "deck2.wav",
		StartFrame: 0,
	}); err != nil {
		t.Fatalf("OnTrackLoadContext(2): %v", err)
	}
	if got := s.ActiveDeckMask(); got != 1<<1 {
		t.Fatalf("ActiveDeckMask after deck 2 load = %#x, want %#x", got, 1<<1)
	}

	raw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", indexPath, err)
	}
	le := binary.LittleEndian
	slot2 := raw[liveDeckIndexSize : 2*liveDeckIndexSize]
	if active := le.Uint32(slot2[4:]); active != 1 {
		t.Fatalf("deck 2 index active = %d, want 1", active)
	}
	genLoad := le.Uint64(slot2[8:])
	if genLoad == 0 {
		t.Fatal("expected non-zero generation on load")
	}
	pathEnd := 64
	for pathEnd < len(slot2) && slot2[pathEnd] != 0 {
		pathEnd++
	}
	shmPath := string(slot2[64:pathEnd])
	if shmPath == "" || shmPath != s.Coverage(2).SHMPath {
		t.Fatalf("index shmPath = %q, Coverage.SHMPath = %q", shmPath, s.Coverage(2).SHMPath)
	}

	if err := s.OnSeekOrSlide(2, 16000); err != nil {
		t.Fatalf("OnSeekOrSlide(2): %v", err)
	}
	raw, _ = os.ReadFile(indexPath)
	slot2 = raw[liveDeckIndexSize : 2*liveDeckIndexSize]
	if genSeek := le.Uint64(slot2[8:]); genSeek <= genLoad {
		t.Fatalf("generation after seek = %d, want > %d", genSeek, genLoad)
	}

	s.OnTrackUnload(2)
	if got := s.ActiveDeckMask(); got != 0 {
		t.Fatalf("ActiveDeckMask after unload = %#x, want 0", got)
	}
	raw, _ = os.ReadFile(indexPath)
	slot2 = raw[liveDeckIndexSize : 2*liveDeckIndexSize]
	if active := le.Uint32(slot2[4:]); active != 0 {
		t.Fatalf("deck 2 active after unload = %d, want 0", active)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		break
	}
	if _, err := os.Stat(indexPath); !os.IsNotExist(err) {
		t.Fatalf("expected index removed after Close, got %v", err)
	}
}
