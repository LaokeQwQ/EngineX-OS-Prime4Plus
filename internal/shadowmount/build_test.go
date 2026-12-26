package shadowmount

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/apfsro"
	"github.com/Cd1s/EngineX-OS/internal/apfsro/apfstest"
)

func tool(t *testing.T, name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	for _, d := range []string{"/sbin", "/usr/sbin", "/opt/homebrew/opt/e2fsprogs/sbin", "/usr/local/opt/e2fsprogs/sbin"} {
		if _, err := os.Stat(filepath.Join(d, name)); err == nil {
			return filepath.Join(d, name)
		}
	}
	t.Skipf("%s is not installed", name)
	return ""
}

// A synthetic APFS container goes through the reader and the ext4 writer; e2fsprogs then checks the
// result and reads every file back from the device image [metadata][APFS container].
func TestSyntheticVolumeBecomesValidExt4(t *testing.T) {
	entries := []apfstest.Entry{
		{Path: "Music/track.wav", Size: 5*apfstest.BS - 100},
		{Path: "Music/fragmented.wav", Size: 40 * apfstest.BS, Frag: 9},
		{Path: "Music/sparse.bin", Size: 30 * apfstest.BS, Frag: 3, Hole: true},
		{Path: "Music/Sets/second-name.wav", LinkTo: "Music/track.wav"},
		{Path: "Музыка/трек №1.wav", Size: 4097},
		{Path: "Empty Dir", Dir: true},
		{Path: "Empty File.txt"},
		{Path: "Notes/compressed.txt", Size: 100, BSDFlags: 0x20},
	}
	for i := 0; i < 500; i++ {
		entries = append(entries, apfstest.Entry{Path: fmt.Sprintf("Many/file-%04d.txt", i), Size: int64(i%5) * 1000})
	}
	im := apfstest.New(entries)
	vol, err := apfsro.Open(im, im.Size(), apfsro.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	plan, err := Plan(vol, time.Unix(1_780_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	lay := plan.Layout()
	if lay.DataBlocks != im.Blocks {
		t.Fatalf("data region of %d blocks for a container of %d", lay.DataBlocks, im.Blocks)
	}
	path := filepath.Join(t.TempDir(), "dev.img")
	dev, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	if _, err := plan.WriteTo(dev); err != nil {
		t.Fatal(err)
	}
	container := make([]byte, im.Size())
	im.ReadAt(container, 0)
	if _, err := dev.WriteAt(container, lay.MetaBlocks*apfsro.BlockSize); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command(tool(t, "e2fsck"), "-fn", path).CombinedOutput()
	if s := string(out); !strings.Contains(s, "Pass 5") || strings.Contains(s, "Fix?") || strings.Contains(strings.ToLower(s), "error") {
		t.Errorf("e2fsck:\n%s", s)
	}
	debugfs := tool(t, "debugfs")
	for p := range im.Files {
		got, err := exec.Command(debugfs, "-R", "cat \"/"+p+"\"", path).Output()
		if strings.HasPrefix(p, "Notes/") {
			if len(got) != 0 {
				t.Errorf("%q is served", p)
			}
			continue
		}
		if err != nil || !bytes.Equal(got, im.Content(p)) {
			t.Errorf("%q: %d bytes read back, want %d", p, len(got), len(im.Content(p)))
		}
	}
}

// hostWait is how long this thread has been ready to run while other work held the CPUs (Linux's
// /proc/thread-self/schedstat; 0 where there is none, and the whole elapsed time counts).
func hostWait() time.Duration {
	b, _ := os.ReadFile("/proc/thread-self/schedstat")
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0
	}
	ns, _ := strconv.ParseInt(f[1], 10, 64)
	return time.Duration(ns)
}

// A library of 60 000 tracks in 600 folders: scan and build must stay far inside the 8 s budget of a
// mount and inside the memory the driver is allowed. The time counted is the scan's own: what it computes,
// reads, writes and sleeps, not the queue for a CPU that a test host shares and a mounting deck does not.
func TestScale(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	var entries []apfstest.Entry
	for i := 0; i < 60_000; i++ {
		entries = append(entries, apfstest.Entry{Path: fmt.Sprintf("Music/Artist %03d/Album %d/%05d - a track with a realistic name (Original Mix).flac", i%600, i%7, i),
			Size: 8 << 20, Frag: 1 + i%3})
	}
	im := apfstest.New(entries)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	runtime.LockOSThread() // hostWait is the thread's
	defer runtime.UnlockOSThread()
	queued := hostWait()
	t0 := time.Now()
	vol, err := apfsro.Open(im, im.Size(), apfsro.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	scan := time.Since(t0)
	t1 := time.Now()
	plan, err := Plan(vol, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "meta.img"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	written, err := plan.WriteTo(f)
	if err != nil {
		t.Fatal(err)
	}
	build := time.Since(t1)
	queued = hostWait() - queued
	took := scan + build - queued
	runtime.GC()
	runtime.ReadMemStats(&after)
	lay := plan.Layout()
	kept := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) >> 20
	t.Logf("%d files, %d dirs on a %d GiB container: scan %v, build %v, %v of it queued for a CPU, %d MiB metadata image (%d MiB written), %d MiB kept in memory, %d MiB allocated in total",
		vol.Files, vol.Dirs, im.Size()>>30, scan.Round(time.Millisecond), build.Round(time.Millisecond), queued.Round(time.Millisecond), lay.MetaBlocks*4096>>20, written>>20,
		kept, (after.TotalAlloc-before.TotalAlloc)>>20)
	if vol.Files != 60_000 || took > 6*time.Second || kept > 96 || written > 96<<20 {
		t.Errorf("outside the budget")
	}
	runtime.KeepAlive(vol)
	runtime.KeepAlive(plan)
}
