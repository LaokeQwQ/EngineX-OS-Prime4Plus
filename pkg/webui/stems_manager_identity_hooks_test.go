package webui

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Issue #12, the parts of the identity a plain folder in a test cannot vary on its own: the mount instance (a test hook names it)
// and the audio file's content with every other field the same (the stored fingerprint is changed instead). These tests use the
// server's own hooks, so they need the issue #12 server to build.

// The mount instance alone: the same folder, files, sizes and times, but the drive is now another mount. A list read before is
// stale, and a request made before is not handed out.
func TestStemsManagerAnotherMountInstanceIsRefused(t *testing.T) {
	g := newSMRig(t)
	mount := "mount-A"
	g.s.stemsMgr.mountStamp = func(string) string { return mount }
	tok := g.smRowToken(t, smUSBUUID, 2)
	if r := g.postPinned(t, "delete", 2); len(r.Queued) != 1 {
		t.Fatalf("queued %+v", r.Queued)
	}
	mount = "mount-B"
	g.smNothingHandedOut(t, "after the drive became another mount")
	if list := g.listPinned(t); len(list) != 1 || list[0].Reason != "changed" {
		t.Fatalf("list = %+v, want failed/changed", list)
	}
	if r := g.smPostRaw(t, "recalculate", smItem(smUSBUUID, 2, tok)); len(r.Queued) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "changed" {
		t.Fatalf("POST with the token of the old mount: queued %+v rejected %+v", r.Queued, r.Rejected)
	}
	// A drive whose mount cannot be named is never acted on.
	mount = ""
	for _, f := range g.files(t, "?drive=USB_DJ") {
		if f.Renderable || f.BlockedReason != "drive_unverified" {
			t.Fatalf("%s: renderable=%v reason=%q, want false/drive_unverified", f.Filename, f.Renderable, f.BlockedReason)
		}
	}
}

// The content alone: everything the token covers is the same, only the audio file's fingerprint differs from the one read when
// the request was made. The hand-off and the deck's verify both refuse it.
func TestStemsManagerTheAudioFingerprintIsComparedAtHandOffAndVerify(t *testing.T) {
	tamper := func(g *smRig) {
		g.s.stemsMgr.mu.Lock()
		pin := *g.s.stemsMgr.reqs[0].Pin
		pin.AudioFingerprint = "0000" + pin.AudioFingerprint[4:]
		g.s.stemsMgr.reqs[0].Pin = &pin
		g.s.stemsMgr.mu.Unlock()
	}
	g := newSMRig(t)
	if r := g.postPinned(t, "delete", 2); len(r.Queued) != 1 {
		t.Fatalf("queued %+v", r.Queued)
	}
	tamper(g)
	g.smNothingHandedOut(t, "another fingerprint")
	if list := g.listPinned(t); len(list) != 1 || list[0].Reason != "changed" {
		t.Fatalf("list = %+v, want failed/changed", list)
	}

	g = newSMRig(t)
	if r := g.postPinned(t, "recalculate", 2); len(r.Queued) != 1 {
		t.Fatalf("queued %+v", r.Queued)
	}
	req := g.nextPinned(t)
	if req == nil {
		t.Fatal("not handed out")
	}
	tamper(g)
	if code, ok, why := g.smVerify(t, req.ID); code != 200 || ok || why != "changed" {
		t.Fatalf("verify = %d ok=%v reason=%q, want not ok, changed", code, ok, why)
	}
}

// An audio file that cannot be read (the hook stands in for a permission or I/O error, which root does not get from chmod).
func TestStemsManagerUnreadableAudioIsRefusedForRootToo(t *testing.T) {
	deny := func(string) (*os.File, error) { return nil, os.ErrPermission }
	g := newSMRig(t)
	g.s.stemsMgr.openAudio = deny
	if r := g.postPinned(t, "recalculate", 2); len(r.Queued) != 0 || len(r.Rejected) != 1 || r.Rejected[0].Reason != "audio_unreadable" {
		t.Fatalf("queued %+v rejected %+v, want refused as audio_unreadable", r.Queued, r.Rejected)
	}
	g.smNothingHandedOut(t, "unreadable at the POST")

	g = newSMRig(t)
	if r := g.postPinned(t, "delete", 2); len(r.Queued) != 1 {
		t.Fatalf("queued %+v", r.Queued)
	}
	g.s.stemsMgr.openAudio = deny
	g.smNothingHandedOut(t, "unreadable at the hand-off")
	if list := g.listPinned(t); len(list) != 1 || list[0].Reason != "changed" {
		t.Fatalf("list = %+v, want failed/changed", list)
	}

	g = newSMRig(t)
	if r := g.postPinned(t, "recalculate", 2); len(r.Queued) != 1 {
		t.Fatalf("queued %+v", r.Queued)
	}
	req := g.nextPinned(t)
	g.s.stemsMgr.openAudio = func(string) (*os.File, error) { return nil, errors.New("I/O error") }
	if code, ok, why := g.smVerify(t, req.ID); code != 200 || ok || why != "changed" {
		t.Fatalf("verify = %d ok=%v reason=%q", code, ok, why)
	}
}

// The fingerprint reads the size and both ends of the file: another file of the same size and time differs in its first or last
// 64 KiB; a change in the middle of a file over 128 KiB is not seen (the token's time fields and the mount instance cover that).
func TestStemsAudioFingerprintReadsTheSizeAndBothEnds(t *testing.T) {
	g := newSMRig(t)
	dir := t.TempDir()
	at := time.Unix(1_700_000_000, 0)
	write := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, at, at)
		return p
	}
	big := bytes.Repeat([]byte("abcdefgh"), 64<<10) // 512 KiB
	fp := func(name string, b []byte) string { return g.s.stemsAudioFingerprint(write(name, b)) }
	base := fp("a", big)
	if base == "" || base != fp("same", big) {
		t.Fatalf("the same content gives %q and another value", base)
	}
	head, tail, mid := bytes.Clone(big), bytes.Clone(big), bytes.Clone(big)
	head[10] = 'X'
	tail[len(tail)-10] = 'X'
	mid[len(mid)/2] = 'X'
	if fp("head", head) == base || fp("tail", tail) == base {
		t.Fatal("a change in the first or last 64 KiB is not seen")
	}
	if fp("mid", mid) != base {
		t.Fatal("the fingerprint is meant to read only the ends of a large file")
	}
	if fp("short", big[:len(big)-1]) == base {
		t.Fatal("another size is not seen")
	}
	if s := fp("small", []byte("tiny")); s == "" || s == fp("small2", []byte("tinY")) {
		t.Fatal("a small file is read whole")
	}
	if g.s.stemsAudioFingerprint(filepath.Join(dir, "missing")) != "" || g.s.stemsAudioFingerprint(dir) != "" {
		t.Fatal("a missing file or a folder has no fingerprint")
	}
}
