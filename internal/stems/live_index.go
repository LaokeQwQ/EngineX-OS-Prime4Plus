//go:build unix

package stems

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// DefaultLiveDeckIndexPath is the seqlock-protected 4-deck index shared
	// with libengine-ui-hook.so on the player.
	DefaultLiveDeckIndexPath = "/dev/shm/enginex-live-stems-index"

	liveDeckIndexMagic   = 0x534c5845 // "EXLS"
	liveDeckIndexVersion = 1
	liveDeckIndexSize    = 320
	liveDeckIndexPathMax = 256

	liveDeckIndexOffSeq         = 0
	liveDeckIndexOffActive      = 4
	liveDeckIndexOffGeneration  = 8
	liveDeckIndexOffTotalFrames = 16
	liveDeckIndexOffSampleRate  = 24
	liveDeckIndexOffChannels    = 28
	liveDeckIndexOffTrackHash   = 32
	liveDeckIndexOffMagic       = 48
	liveDeckIndexOffVersion     = 52
	liveDeckIndexOffUpdatedNS   = 56
	liveDeckIndexOffSHMPath     = 64
)

type liveIndexEntry struct {
	Active      bool
	Generation  uint64
	TotalFrames uint64
	SampleRate  uint32
	Channels    uint32
	TrackHash   [16]byte
	UpdatedNS   uint64
	SHMPath     string
}

type liveIndexWriter struct {
	mu     sync.Mutex
	path   string
	f      *os.File
	seq    [liveDeckCount]uint32
	closed bool
}

func resolveLiveIndexPath(indexPath, shmDir string) string {
	if indexPath == "-" {
		return ""
	}
	if indexPath != "" {
		return indexPath
	}
	// Tests that override SHMDir expect only per-deck .shm rings in that dir
	// unless IndexPath is also supplied explicitly.
	if shmDir != "" {
		return ""
	}
	if st, err := os.Stat("/dev/shm"); err == nil && st.IsDir() {
		return DefaultLiveDeckIndexPath
	}
	return ""
}

func newLiveIndexWriter(indexPath, shmDir string) *liveIndexWriter {
	p := resolveLiveIndexPath(indexPath, shmDir)
	if p == "" {
		return nil
	}
	return &liveIndexWriter{path: p}
}

func (w *liveIndexWriter) openLocked() error {
	if w.closed {
		return os.ErrClosed
	}
	if w.f != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(w.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	totalSize := int64(liveDeckCount * liveDeckIndexSize)
	if info, err := f.Stat(); err == nil && info.Size() >= totalSize {
		var hdr [4]byte
		for i := range w.seq {
			if n, err := f.ReadAt(hdr[:], int64(i*liveDeckIndexSize)); err == nil && n == len(hdr) {
				cur := binary.LittleEndian.Uint32(hdr[:])
				if cur&1 != 0 {
					cur++
				}
				w.seq[i] = cur
			}
		}
	}
	if err := f.Truncate(totalSize); err != nil {
		_ = f.Close()
		return err
	}
	w.f = f
	// Clear any leftover slots from an earlier process before advertising new state.
	for i := 1; i <= liveDeckCount; i++ {
		if err := w.writeLocked(i, liveIndexEntry{}); err != nil {
			_ = f.Close()
			w.f = nil
			return err
		}
	}
	return nil
}

func (w *liveIndexWriter) writeDeck(deck int, entry liveIndexEntry) error {
	if w == nil || deck < 1 || deck > liveDeckCount {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.openLocked(); err != nil {
		return err
	}
	return w.writeLocked(deck, entry)
}

func (w *liveIndexWriter) writeLocked(deck int, entry liveIndexEntry) error {
	var pathErr error
	if len(entry.SHMPath) >= liveDeckIndexPathMax {
		entry.Active = false
		entry.SHMPath = ""
		pathErr = errors.New("live index path exceeds 255 bytes")
	}

	idx := deck - 1
	base := w.seq[idx]
	if base&1 != 0 {
		base++
	}
	odd := base + 1
	even := base + 2
	if even == 0 {
		even = 2
	}
	w.seq[idx] = even

	var buf [liveDeckIndexSize]byte
	le := binary.LittleEndian
	le.PutUint32(buf[liveDeckIndexOffSeq:], odd)
	if entry.Active {
		le.PutUint32(buf[liveDeckIndexOffActive:], 1)
	}
	le.PutUint64(buf[liveDeckIndexOffGeneration:], entry.Generation)
	le.PutUint64(buf[liveDeckIndexOffTotalFrames:], entry.TotalFrames)
	le.PutUint32(buf[liveDeckIndexOffSampleRate:], entry.SampleRate)
	le.PutUint32(buf[liveDeckIndexOffChannels:], entry.Channels)
	copy(buf[liveDeckIndexOffTrackHash:liveDeckIndexOffMagic], entry.TrackHash[:])
	le.PutUint32(buf[liveDeckIndexOffMagic:], liveDeckIndexMagic)
	le.PutUint32(buf[liveDeckIndexOffVersion:], liveDeckIndexVersion)
	updated := entry.UpdatedNS
	if updated == 0 {
		if now := time.Now().UnixNano(); now > 0 {
			updated = uint64(now)
		}
	}
	le.PutUint64(buf[liveDeckIndexOffUpdatedNS:], updated)
	if entry.SHMPath != "" {
		copy(buf[liveDeckIndexOffSHMPath:liveDeckIndexSize-1], entry.SHMPath)
	}

	off := int64(idx) * liveDeckIndexSize
	// Seqlock write protocol: publish odd seq, write payload, then commit even seq.
	if _, err := w.f.WriteAt(buf[:4], off); err != nil {
		return err
	}
	if _, err := w.f.WriteAt(buf[4:], off+4); err != nil {
		return err
	}
	le.PutUint32(buf[liveDeckIndexOffSeq:], even)
	if _, err := w.f.WriteAt(buf[:4], off); err != nil {
		return err
	}
	return pathErr
}

func (w *liveIndexWriter) close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	var err error
	if w.f != nil {
		for i := 1; i <= liveDeckCount; i++ {
			err = errors.Join(err, w.writeLocked(i, liveIndexEntry{}))
		}
		err = errors.Join(err, w.f.Close())
		w.f = nil
		if rmErr := os.Remove(w.path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			err = errors.Join(err, rmErr)
		}
	}
	return err
}
