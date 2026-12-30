package webui

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReadTrackGainLibOpensDatabaseOnce(t *testing.T) {
	f := newTgFix(t, nil)
	t.Cleanup(f.s.Close)
	mdb := filepath.Join(f.vol, "Engine Library", "Database2", "m.db")
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	// Include close events so Linux cannot coalesce successive opens while we
	// wait for the synchronous read to finish before draining the queue.
	if _, err := unix.InotifyAddWatch(fd, mdb, unix.IN_OPEN|unix.IN_CLOSE); err != nil {
		t.Fatal(err)
	}
	lib, rows, err := readTrackGainLib(t.Context(), mdb)
	if err != nil || lib.uuid != tgLibUUID || lib.seq != 1000 || len(lib.ids) != 8 || len(rows) != 7 {
		t.Fatalf("read library: uuid=%q seq=%d ids=%d rows=%d err=%v", lib.uuid, lib.seq, len(lib.ids), len(rows), err)
	}
	var buf [4096]byte
	opens := 0
	for {
		n, err := unix.Read(fd, buf[:])
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) {
			break
		}
		if err != nil || n == 0 {
			t.Fatalf("read inotify: n=%d err=%v", n, err)
		}
		for at := 0; at < n; {
			if n-at < unix.SizeofInotifyEvent {
				t.Fatal("truncated inotify header")
			}
			mask := binary.NativeEndian.Uint32(buf[at+4:])
			at += unix.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(buf[at+12:]))
			if at > n || mask&unix.IN_Q_OVERFLOW != 0 {
				t.Fatal("incomplete inotify events")
			}
			if mask&unix.IN_OPEN != 0 {
				opens++
			}
		}
	}
	if opens != 1 {
		t.Fatalf("m.db opens=%d; want 1", opens)
	}
}
