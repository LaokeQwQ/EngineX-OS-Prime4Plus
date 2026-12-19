//go:build unix

package stems

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func mmapReadOnly(t *testing.T, path string, size int) []byte {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	b, err := unix.Mmap(int(f.Fd()), 0, size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		t.Fatalf("mmap %s: %v", path, err)
	}
	t.Cleanup(func() { _ = unix.Munmap(b) })
	return b
}

type slotSnapshot struct {
	seq         uint64
	gen         uint64
	startFrame  int64
	frameCount  uint32
	packedStems uint32
	sampleRate  uint32
	chFlags     uint32
	pcm         []int16
}

// readSlotSnapshot mirrors ls_find / ls_stage in tools/ui-mod/live_stems.h using
// atomic loads matching Go's writer widths. Returns ok=false on zero/odd seq or
// if seq changed while reading.
func readSlotSnapshot(slotBytes []byte, pcmSamples int) (slotSnapshot, bool) {
	s := (*liveSlot)(unsafe.Pointer(&slotBytes[0]))
	s1 := atomic.LoadUint64(&s.Seq)
	if s1 == 0 || s1&1 != 0 {
		return slotSnapshot{}, false
	}
	out := slotSnapshot{
		seq:         s1,
		gen:         atomic.LoadUint64(&s.Generation),
		startFrame:  atomic.LoadInt64(&s.StartFrame),
		frameCount:  atomic.LoadUint32(&s.FrameCount),
		packedStems: atomic.LoadUint32(&s.PackedStems),
		sampleRate:  atomic.LoadUint32(&s.SampleRate),
		chFlags:     atomic.LoadUint32((*uint32)(unsafe.Pointer(&s.Channels))),
		pcm:         make([]int16, pcmSamples),
	}
	for j := 0; j < pcmSamples; j += 2 {
		word := atomic.LoadUint32((*uint32)(unsafe.Pointer(&slotBytes[liveSlotLen+2*j])))
		out.pcm[j] = int16(word)
		if j+1 < pcmSamples {
			out.pcm[j+1] = int16(word >> 16)
		}
	}
	if atomic.LoadUint64(&s.Seq) != s1 {
		return slotSnapshot{}, false
	}
	return out, true
}

func makeUniformPCM(n int, v int16) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func TestLiveSHMReaderAttachedAcrossWriterRestart(t *testing.T) {
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "enginex-live-stems-index")
	const (
		rate   = 8000
		ch     = 2
		frames = 8
		slots  = 2
	)
	stride := (liveSlotLen + frames*livePlanes*ch*2 + 7) &^ 7
	ringSize := liveHeaderLen + slots*stride
	indexSize := liveDeckCount * liveDeckIndexSize

	// Writer 1 publishes ring1 and deck 1 index entry.
	w1 := newLiveIndexWriter(indexPath, "")
	r1, err := newLiveRing(context.Background(), dir, 1, "track-a.wav", rate, ch, frames, slots, stride, 1000)
	if err != nil {
		t.Fatal(err)
	}
	r1.invalidate(10)
	pcm1 := makeUniformPCM(frames*ch*3, 1234)
	r1.publish(0, 0, LiveSegmentResponse{
		Generation: 10, StartFrame: 0, CoreFrames: frames, SampleRate: rate, Channels: ch, PackedStems: 3, PCM: pcm1,
	})
	hash1 := sha256.Sum256([]byte("track-a.wav"))
	var h1 [16]byte
	copy(h1[:], hash1[:])
	if err := w1.writeDeck(1, liveIndexEntry{
		Active: true, Generation: 10, TotalFrames: 1000, SampleRate: rate, Channels: ch, TrackHash: h1, SHMPath: r1.path,
	}); err != nil {
		t.Fatal(err)
	}

	// Reader attaches read-only mmaps to both the index and ring1.
	indexMap := mmapReadOnly(t, indexPath, indexSize)
	ring1Map := mmapReadOnly(t, r1.path, ringSize)
	h1Ptr := (*liveHeader)(unsafe.Pointer(&ring1Map[0]))
	if atomic.LoadUint32(&h1Ptr.Magic) != liveMagic || atomic.LoadUint32(&h1Ptr.Active) != 1 || atomic.LoadUint64(&h1Ptr.Generation) != 10 {
		t.Fatalf("reader saw bad initial ring1 header: magic=%#x active=%d gen=%d", h1Ptr.Magic, h1Ptr.Active, h1Ptr.Generation)
	}
	snap1, ok := readSlotSnapshot(ring1Map[liveHeaderLen:liveHeaderLen+stride], len(pcm1))
	if !ok || snap1.gen != 10 || snap1.pcm[0] != 1234 {
		t.Fatalf("reader initial snapshot mismatch: ok=%v gen=%d pcm0=%d", ok, snap1.gen, snap1.pcm[0])
	}

	// Simulate clean ring1 teardown (invalidated + unlinked while reader stays mapped).
	oldPath := r1.path
	r1.invalidate(11)
	if err := r1.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expected old ring %s unlinked, got %v", oldPath, err)
	}
	if atomic.LoadUint32(&h1Ptr.Magic) != liveMagic || atomic.LoadUint32(&h1Ptr.Active) != 0 || atomic.LoadUint64(&h1Ptr.Generation) != 11 {
		t.Fatalf("attached reader after close saw magic=%#x active=%d gen=%d", h1Ptr.Magic, h1Ptr.Active, h1Ptr.Generation)
	}

	// Simulate writer crash before close: close the old fd without removing indexPath,
	// leaving an odd seqlock sequence and stale active=1 on deck 1.
	w1.mu.Lock()
	_ = w1.f.Close()
	w1.f = nil
	w1.closed = true
	w1.mu.Unlock()
	rawIdx, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	le := binary.LittleEndian
	le.PutUint32(rawIdx[liveDeckIndexOffSeq:], 9)
	le.PutUint32(rawIdx[liveDeckIndexOffActive:], 1)
	if err := os.WriteFile(indexPath, rawIdx, 0o600); err != nil {
		t.Fatal(err)
	}

	// Writer 2 restarts on the same indexPath and publishes ring2 for a different track.
	w2 := newLiveIndexWriter(indexPath, "")
	defer w2.close()
	r2, err := newLiveRing(context.Background(), dir, 1, "track-b.wav", rate, ch, frames, slots, stride, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.close()
	if r2.path == oldPath {
		t.Fatalf("writer restart reused unlinked path %s", r2.path)
	}
	r2.invalidate(20)
	pcm2 := makeUniformPCM(frames*ch*3, -5678)
	r2.publish(0, 0, LiveSegmentResponse{
		Generation: 20, StartFrame: 8, CoreFrames: frames, SampleRate: rate, Channels: ch, PackedStems: 3, PCM: pcm2,
	})
	hash2 := sha256.Sum256([]byte("track-b.wav"))
	var h2 [16]byte
	copy(h2[:], hash2[:])
	if err := w2.writeDeck(1, liveIndexEntry{
		Active: true, Generation: 20, TotalFrames: 2000, SampleRate: rate, Channels: ch, TrackHash: h2, SHMPath: r2.path,
	}); err != nil {
		t.Fatal(err)
	}

	// Attached reader on the original index mapping observes even seq past odd 9 and ring2 metadata.
	seq := le.Uint32(indexMap[liveDeckIndexOffSeq:])
	if seq <= 9 || seq&1 != 0 {
		t.Fatalf("restarted index seq = %d, want even > 9", seq)
	}
	if active := le.Uint32(indexMap[liveDeckIndexOffActive:]); active != 1 {
		t.Fatalf("restarted index active = %d, want 1", active)
	}
	if gen := le.Uint64(indexMap[liveDeckIndexOffGeneration:]); gen != 20 {
		t.Fatalf("restarted index generation = %d, want 20", gen)
	}
	end := liveDeckIndexOffSHMPath
	for end < liveDeckIndexSize && indexMap[end] != 0 {
		end++
	}
	if got := string(indexMap[liveDeckIndexOffSHMPath:end]); got != r2.path {
		t.Fatalf("restarted index shm_path = %q, want %q", got, r2.path)
	}

	// Old ring1 mapping remains isolated and inactive; new ring2 mapping carries track-b PCM.
	if atomic.LoadUint32(&h1Ptr.Active) != 0 || atomic.LoadUint64(&h1Ptr.Generation) != 11 {
		t.Fatalf("old ring1 mutated across restart: active=%d gen=%d", h1Ptr.Active, h1Ptr.Generation)
	}
	if h1Ptr.TrackHash != h1 {
		t.Fatalf("old ring1 track hash mutated across restart")
	}
	ring2Map := mmapReadOnly(t, r2.path, ringSize)
	snap2, ok := readSlotSnapshot(ring2Map[liveHeaderLen:liveHeaderLen+stride], len(pcm2))
	if !ok || snap2.gen != 20 || snap2.startFrame != 8 || snap2.pcm[0] != -5678 {
		t.Fatalf("ring2 snapshot mismatch: ok=%v gen=%d start=%d pcm0=%d", ok, snap2.gen, snap2.startFrame, snap2.pcm[0])
	}
}

func TestLiveSHMStaleGenerationRejected(t *testing.T) {
	dir := t.TempDir()
	const (
		rate   = 8000
		ch     = 2
		frames = 8
		slots  = 2
	)
	stride := (liveSlotLen + frames*livePlanes*ch*2 + 7) &^ 7
	ringSize := liveHeaderLen + slots*stride

	r, err := newLiveRing(context.Background(), dir, 1, "stale.wav", rate, ch, frames, slots, stride, 2000)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	readerMap := mmapReadOnly(t, r.path, ringSize)
	hdr := (*liveHeader)(unsafe.Pointer(&readerMap[0]))

	r.invalidate(10)
	pcmOld := makeUniformPCM(frames*ch*3, 1111)
	r.publish(0, 0, LiveSegmentResponse{
		Generation: 10, StartFrame: 0, CoreFrames: frames, SampleRate: rate, Channels: ch, PackedStems: 3, PCM: pcmOld,
	})
	if !r.contains(0) || atomic.LoadUint32(&hdr.Active) != 1 || atomic.LoadUint64(&hdr.Generation) != 10 {
		t.Fatalf("gen 10 not active")
	}

	// Seeking/reloading bumps generation and deactivates the ring without zeroing slot 0.
	r.invalidate(11)
	if r.contains(0) {
		t.Fatalf("contains(0) true after invalidate")
	}
	if atomic.LoadUint32(&hdr.Active) != 0 || atomic.LoadUint64(&hdr.Generation) != 11 {
		t.Fatalf("header after invalidate: active=%d gen=%d, want 0, 11", hdr.Active, hdr.Generation)
	}
	staleSnap, ok := readSlotSnapshot(readerMap[liveHeaderLen:liveHeaderLen+stride], len(pcmOld))
	if !ok || staleSnap.gen == atomic.LoadUint64(&hdr.Generation) {
		t.Fatalf("expected slot 0 to carry stale gen != 11, ok=%v gen=%d", ok, staleSnap.gen)
	}

	// Publishing gen 11 to slot 1 re-activates the ring; slot 0 still carries stale gen 10
	// and must remain distinguishable from live gen 11 data.
	pcmNew := makeUniformPCM(frames*ch*3, 2222)
	r.publish(1, 1, LiveSegmentResponse{
		Generation: 11, StartFrame: frames, CoreFrames: frames, SampleRate: rate, Channels: ch, PackedStems: 3, PCM: pcmNew,
	})
	curGen := atomic.LoadUint64(&hdr.Generation)
	if atomic.LoadUint32(&hdr.Active) != 1 || curGen != 11 {
		t.Fatalf("header after gen 11 publish: active=%d gen=%d", hdr.Active, curGen)
	}
	if s0, ok := readSlotSnapshot(readerMap[liveHeaderLen:liveHeaderLen+stride], len(pcmOld)); !ok || s0.gen == curGen {
		t.Fatalf("stale slot 0 matched current gen %d (ok=%v gen=%d)", curGen, ok, s0.gen)
	}
	if s1, ok := readSlotSnapshot(readerMap[liveHeaderLen+stride:liveHeaderLen+2*stride], len(pcmNew)); !ok || s1.gen != curGen || s1.pcm[0] != 2222 {
		t.Fatalf("live slot 1 mismatch: ok=%v gen=%d pcm0=%d", ok, s1.gen, s1.pcm[0])
	}
}

func TestLiveSHMTornUpdateDetected(t *testing.T) {
	dir := t.TempDir()
	const (
		rate   = 8000
		ch     = 2
		frames = 32
		slots  = 1
	)
	stride := (liveSlotLen + frames*livePlanes*ch*2 + 7) &^ 7
	ringSize := liveHeaderLen + slots*stride
	pcmLen := frames * ch * 3

	r, err := newLiveRing(context.Background(), dir, 1, "torn.wav", rate, ch, frames, slots, stride, 4096)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	readerMap := mmapReadOnly(t, r.path, ringSize)
	slotRead := readerMap[liveHeaderLen : liveHeaderLen+stride]
	slotWrite := (*liveSlot)(unsafe.Pointer(&r.mem[liveHeaderLen]))

	// 1. Explicitly injected odd seq (writer killed mid-publish) must be rejected.
	r.invalidate(1)
	atomic.StoreUint64(&slotWrite.Seq, 3)
	if _, ok := readSlotSnapshot(slotRead, pcmLen); ok {
		t.Fatal("reader accepted slot with odd seqlock sequence")
	}
	atomic.StoreUint64(&slotWrite.Seq, 4)

	// 2. Concurrent writer updates alternating payloads; every committed even-seq snapshot
	// seen by the reader must match one complete publication with zero torn fields or PCM.
	a := LiveSegmentResponse{Generation: 100, StartFrame: 16, CoreFrames: frames, SampleRate: rate, Channels: ch, PackedStems: 3, PCM: makeUniformPCM(pcmLen, 0x1234)}
	b := LiveSegmentResponse{Generation: 200, StartFrame: 64, CoreFrames: frames, SampleRate: rate, Channels: ch, PackedStems: 3, PCM: makeUniformPCM(pcmLen, -0x2345)}
	r.publish(0, 0, a)

	stop := make(chan struct{})
	errCh := make(chan string, 1)
	var validReads atomic.Int64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			snap, ok := readSlotSnapshot(slotRead, pcmLen)
			if !ok {
				runtime.Gosched()
				continue
			}
			var wantStart int64
			var wantPCM int16
			switch snap.gen {
			case a.Generation:
				wantStart, wantPCM = a.StartFrame, 0x1234
			case b.Generation:
				wantStart, wantPCM = b.StartFrame, -0x2345
			default:
				select {
				case errCh <- "unexpected generation in committed snapshot":
				default:
				}
				return
			}
			if snap.startFrame != wantStart || snap.frameCount != frames || snap.packedStems != 3 ||
				snap.sampleRate != rate || snap.chFlags != uint32(ch)|1<<16 {
				select {
				case errCh <- "torn metadata in committed snapshot":
				default:
				}
				return
			}
			for _, v := range snap.pcm {
				if v != wantPCM {
					select {
					case errCh <- "torn PCM in committed snapshot":
					default:
					}
					return
				}
			}
			validReads.Add(1)
		}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for i := 0; i < 400 || (validReads.Load() < 10 && time.Now().Before(deadline)); i++ {
		if i&1 == 0 {
			r.publish(0, 0, b)
		} else {
			r.publish(0, 0, a)
		}
		// Give the reader a scheduling point between publishes (including under -race,
		// where the atomic PCM write loop dominates wall time).
		runtime.Gosched()
	}
	close(stop)
	wg.Wait()
	select {
	case msg := <-errCh:
		t.Fatal(msg)
	default:
	}
	if validReads.Load() == 0 {
		t.Fatal("expected at least one committed snapshot read during concurrent updates")
	}
	if endSeq := atomic.LoadUint64(&slotWrite.Seq); endSeq == 0 || endSeq&1 != 0 {
		t.Fatalf("final slot seq = %d, want non-zero even", endSeq)
	}
}
