package driverest

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A PRIME 4+ with its own memory shown in /media, an SSD, a card with a space in its name, a stick whose Music folder is mounted a second time,
// a drive in a view of the mount hook and one behind a program (HFS+).
const turnedOff = `22 1 179:2 / / ro,relatime shared:1 - ext4 /dev/root ro
23 22 179:8 / /data rw,noatime shared:2 - ext4 /dev/mmcblk0p8 rw
24 22 0:30 / /media rw shared:3 - tmpfs tmpfs rw
25 24 179:8 /media /media/az01-internal rw,noatime shared:2 - ext4 /dev/mmcblk0p8 rw
26 24 179:8 / /media/own rw,noatime shared:2 - ext4 /dev/mmcblk0p8 rw
31 24 8:1 / /media/SSD rw,nosuid,nodev,noatime shared:9 - exfat /dev/sda1 rw
32 24 179:97 / /media/MY\040CARD rw,nosuid,nodev,noatime shared:10 - exfat /dev/mmcblk1p1 rw
33 24 8:17 / /media/STICK rw shared:11 - vfat /dev/sdb1 rw
34 33 8:17 /Music /media/STICK/Music rw shared:11 - vfat /dev/sdb1 rw
35 24 0:44 / /media/VIEW rw shared:12 - tmpfs enginex-view rw
36 24 0:45 / /media/MAC rw shared:13 - fuse.lklfuse /dev/sdc1 rw
37 22 8:33 / /run/enginex/view/1 ro shared:14 - vfat /dev/sdc1 ro
`

func TestTheDrivesInMedia(t *testing.T) {
	if got := onDrives(turnedOff, "/media/"); !slices.Equal(got, []string{"/media/SSD", "/media/MY CARD"}) { // the stick's Music folder has to go first
		t.Fatalf("%q", got)
	}
}

func TestNothingIsLetGoWhenOnlyTheServiceStops(t *testing.T) {
	release(context.Background(), "/", func(context.Context) bool { return false }, func() bool { return false }, func(target string) error {
		t.Fatalf("%s was unmounted", target)
		return nil
	})
}

// A restart from the Web Console stops Engine and this service at the same time.
func TestTheDrivesStayWhileEngineRuns(t *testing.T) {
	defer func(p string) { mounts = p }(mounts)
	mounts = filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(mounts, []byte(turnedOff), 0o600); err != nil {
		t.Fatal(err)
	}
	looks, let := 0, make(chan string, 9)
	release(context.Background(), "/media", func(context.Context) bool { return true }, func() bool { looks++; return looks < 4 }, func(target string) error {
		if looks < 4 {
			t.Errorf("%s was let go of while Engine ran", target)
		}
		let <- target
		return nil
	})
	close(let)
	if got := slices.Sorted(func(yield func(string) bool) {
		for target := range let {
			if !yield(target) {
				return
			}
		}
	}); !slices.Equal(got, []string{"/media/MY CARD", "/media/SSD"}) {
		t.Fatalf("let go of: %q", got)
	}
	// An Engine that does not end: the time is up, and the drives are systemd's, as before.
	short, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	release(short, "/media", func(context.Context) bool { return true }, func() bool { return true }, func(target string) error {
		t.Errorf("%s was let go of while Engine ran", target)
		return nil
	})
}

// A stick that takes its time to write its last bytes, or never comes back: the other drives go at once, and the unit does not wait for ever.
func TestASlowDriveKeepsNoOther(t *testing.T) {
	defer func(p string) { mounts = p }(mounts)
	mounts = filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(mounts, []byte(turnedOff), 0o600); err != nil {
		t.Fatal(err)
	}
	stuck, went := make(chan struct{}), make(chan struct{})
	defer close(stuck)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	begun := time.Now()
	release(ctx, "/media", func(context.Context) bool { return true }, func() bool { return false }, func(target string) error {
		if target == "/media/SSD" {
			<-stuck
			return nil
		}
		if time.Since(begun) > time.Second {
			t.Errorf("%s waited %v for the other drive", target, time.Since(begun))
		}
		close(went)
		return nil
	})
	select {
	case <-went:
	default:
		t.Fatal("the second drive was not let go of")
	}
	if took := time.Since(begun); took > 4*time.Second {
		t.Fatalf("waited %v for a drive that does not answer", took)
	}
}

// systemctl's answers, from the unit's own program; anything but "stopping" leaves the drives alone.
func TestWhetherTheUnitTurnsOff(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for answer, want := range map[string]bool{"stopping": true, "running": false, "degraded": false, "starting": false, "": false} {
		if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\n[ \"$1\" = is-system-running ] || exit 9\necho "+answer+"\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := turningOff(context.Background()); got != want {
			t.Errorf("%q: %v", answer, got)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if turningOff(context.Background()) {
		t.Error("without systemctl")
	}
}

// The kernel itself: root, in a mount namespace of its own (unshare -m --propagation private), ENGINEX_EXFAT=1. A drive with a file open is let go
// as soon as the file is closed, clean, and nothing is forced.
func TestTheKernelLetsTheDrivesGo(t *testing.T) {
	if os.Getenv("ENGINEX_EXFAT") != "1" {
		t.Skip("set ENGINEX_EXFAT=1, as root and in a mount namespace of its own")
	}
	root := filepath.Join(t.TempDir(), "media")
	put := func(name string) (loop, target string) {
		t.Helper()
		image := filepath.Join(filepath.Dir(root), name+".img")
		target = filepath.Join(root, name)
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, c := range [][]string{{"truncate", "-s", "64M", image}, {"mkfs.exfat", "-L", "CARD", image}} {
			if out, err := exec.Command(c[0], c[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v %s", c, err, out)
			}
		}
		out, err := exec.Command("losetup", "-f", "--show", image).Output()
		if err != nil {
			t.Fatal(err)
		}
		loop = strings.TrimSpace(string(out))
		t.Cleanup(func() { exec.Command("umount", target).Run(); exec.Command("losetup", "-d", loop).Run() })
		if out, err := exec.Command("mount", "-t", "exfat", loop, target).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		return loop, target
	}
	mounted := func(target string) bool {
		b, _ := os.ReadFile("/proc/self/mountinfo")
		return slices.Contains(onDrives(string(b), root), target)
	}
	quiet, quietAt := put("QUIET")
	busy, busyAt := put("BUSY")
	for _, at := range []string{quietAt, busyAt} {
		if err := os.WriteFile(filepath.Join(at, "m.db"), []byte("the evening"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	song, err := os.Open(filepath.Join(busyAt, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	yes, no := func(context.Context) bool { return true }, func() bool { return false }
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { release(ctx, root, yes, no, unmount); close(done) }()
	for i := 0; mounted(quietAt); i++ {
		if i == 100 {
			t.Fatal("the drive nobody uses is still there after 5 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	select {
	case <-done:
		t.Fatal("gave up while a song was read")
	case <-time.After(300 * time.Millisecond):
	}
	if !mounted(busyAt) {
		t.Fatal("a drive was taken away under a file that is being read")
	}
	song.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("not let go after the file was closed")
	}
	for _, loop := range []string{quiet, busy} {
		if on, err := marked(volume{source: loop}); err != nil || on {
			t.Fatalf("%s: in use %v, %v", loop, on, err)
		}
	}
	// With somebody on it for good, it ends in time and leaves the rest to systemd.
	_, stays := put("STAYS")
	f, err := os.Open(stays)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	short, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	begun := time.Now()
	release(short, root, yes, no, unmount)
	if took := time.Since(begun); took > 3*time.Second || !mounted(stays) {
		t.Fatalf("%v, mounted %v", took, mounted(stays))
	}
	if err := unmount(stays); !errors.Is(err, unix.EBUSY) {
		t.Fatalf("a busy drive: %v", err)
	}
}
