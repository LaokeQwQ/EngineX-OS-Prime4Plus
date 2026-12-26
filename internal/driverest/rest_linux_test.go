package driverest

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const table = `22 1 179:2 / / ro,relatime shared:1 - ext4 /dev/root ro
31 22 8:1 / /media/MY\040CARD rw,nosuid,nodev,noatime shared:9 - exfat /dev/sda1 rw,fmask=0022,dmask=0022,iocharset=utf8,errors=remount-ro
32 22 8:1 /Music /run/enginex/music rw shared:10 - exfat /dev/sda1 rw,fmask=0022,dmask=0022,iocharset=utf8,errors=remount-ro
33 22 8:17 / /media/STICK rw shared:11 - vfat /dev/sdb1 rw,fmask=0022
34 22 8:33 / /media/LOCKED ro shared:12 - exfat /dev/sdc1 ro,fmask=0022,dmask=0022,iocharset=utf8,errors=remount-ro
`

func TestOnlyExFATDrivesThatMayBeWrittenTo(t *testing.T) {
	v := volumes(table)
	if len(v) != 1 || v[0].id != "31" || v[0].device != "8:1" || v[0].target != "/media/MY CARD" || v[0].source != "/dev/sda1" ||
		strings.Join(v[0].options, ",") != "fmask=0022,dmask=0022,iocharset=utf8,errors=remount-ro" {
		t.Fatalf("%+v", v)
	}
}

// card is a drive as the kernel of the units treats it: a write sets the mark, taking it off is a write too.
type card struct {
	n        uint64
	on, came bool
	rested   int
	ejecting bool
	fail     error
	during   func()
}

func (c *card) write() { c.n, c.on = c.n+1, true }

func (c *card) keeper() (*keeper, func()) {
	k := &keeper{drives: map[string]*drive{}, system: system{
		mounts: func() ([]byte, error) { return []byte(table), nil },
		writes: func(volume) (uint64, error) { return c.n, nil },
		marked: func(volume) (bool, error) { return c.on, nil },
		rest: func(volume) error {
			c.rested++
			if c.fail != nil {
				return c.fail
			}
			if !c.came && c.on {
				c.n, c.on = c.n+1, false
			}
			if c.during != nil {
				c.during()
			}
			return nil
		},
		busy: func(volume) bool { return c.ejecting },
	}}
	now := time.Unix(1000, 0)
	return k, func() { k.look(now); now = now.Add(every) }
}

func said(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	log.SetOutput(&b)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &b
}

func TestTheMarkGoesWhenTheDriveIsAtRest(t *testing.T) {
	c := &card{}
	_, look := c.keeper()
	look()
	c.write()
	look() // written since the last look
	look() // five seconds without a write
	if c.rested != 0 || !c.on {
		t.Fatalf("signed off %d times after five seconds only", c.rested)
	}
	look()
	if c.rested != 1 || c.on {
		t.Fatalf("ten seconds after the last write: signed off %d times, mark %v", c.rested, c.on)
	}
	for range 20 {
		look()
	}
	if c.rested != 1 {
		t.Fatalf("a drive at rest was signed off %d times", c.rested)
	}
	c.write()
	for range 3 {
		look()
	}
	if c.rested != 2 || c.on {
		t.Fatalf("after the next write: signed off %d times, mark %v", c.rested, c.on)
	}
}

func TestADriveThatIsWrittenToKeepsItsMark(t *testing.T) {
	c := &card{}
	_, look := c.keeper()
	for range 50 { // a recording
		c.write()
		look()
	}
	if c.rested != 0 {
		t.Fatalf("signed off %d times during a recording", c.rested)
	}
	c.ejecting = true
	for range 5 {
		look()
	}
	if c.rested != 0 {
		t.Fatal("signed off while it was being ejected")
	}
}

// Somebody who writes every quarter of a minute: at most one time in fifteen seconds, and never while he writes.
func TestAWriterThatComesAndGoes(t *testing.T) {
	c := &card{}
	_, look := c.keeper()
	for i := range 240 { // twenty minutes
		if i%3 == 0 {
			c.write()
		}
		look()
	}
	if c.rested > 80 {
		t.Fatalf("%d times in twenty minutes", c.rested)
	}
}

func TestAWriteInTheSameMomentIsSeen(t *testing.T) {
	c := &card{}
	c.during = func() { c.write(); c.during = nil }
	_, look := c.keeper()
	look()
	c.write()
	for range 12 {
		look()
	}
	if c.on {
		t.Fatal("the mark of a write that came while the drive was signed off stayed")
	}
}

func TestAMarkThatCameWithTheDriveIsLeftAlone(t *testing.T) {
	b := said(t)
	c := &card{on: true, came: true}
	_, look := c.keeper()
	for range 200 {
		look()
	}
	if c.rested != tries || strings.Count(b.String(), "a computer has to check it once") != 1 {
		t.Fatalf("tried %d times, said:\n%s", c.rested, b)
	}
}

func TestAKernelThatRefuses(t *testing.T) {
	b := said(t)
	c := &card{on: true, fail: errors.New("not permitted")}
	k, look := c.keeper()
	for range 200 {
		look()
	}
	if c.rested != tries || strings.Count(b.String(), "not permitted") != 1 {
		t.Fatalf("tried %d times, said:\n%s", c.rested, b)
	}
	k.mounts = func() ([]byte, error) { return nil, nil } // pulled, and put in again
	look()
	k.mounts = func() ([]byte, error) { return []byte(table), nil }
	c.fail = nil
	for range 4 {
		look()
	}
	if c.on {
		t.Fatal("the next insert did not start afresh")
	}
}

// The kernel itself: root, in a mount namespace of its own (unshare -m --propagation private), ENGINEX_EXFAT=1.
func TestTheKernelTakesTheMarkOff(t *testing.T) {
	if os.Getenv("ENGINEX_EXFAT") != "1" {
		t.Skip("set ENGINEX_EXFAT=1, as root and in a mount namespace of its own")
	}
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	dir := t.TempDir()
	image, target := filepath.Join(dir, "card.img"), filepath.Join(dir, "card")
	run("truncate", "-s", "256M", image)
	run("mkfs.exfat", "-L", "CARD", image)
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	loop := run("losetup", "-f", "--show", image)
	t.Cleanup(func() { exec.Command("umount", target).Run(); exec.Command("losetup", "-d", loop).Run() })
	put := func() { run("mount", "-t", "exfat", "-o", "nosuid,nodev,noatime,iocharset=utf8", loop, target) }
	put()
	mine := func() volume {
		b, _ := os.ReadFile("/proc/self/mountinfo")
		for _, v := range volumes(string(b)) {
			if v.target == target {
				return v
			}
		}
		t.Fatalf("the card is not in the list of mounts:\n%s", b)
		return volume{}
	}
	mark := func() bool {
		t.Helper()
		on, err := marked(mine())
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	// Every setting a volume can have stays as it is (the owner and the masks: the kernel keeps them, see rest).
	for _, options := range []string{"noatime,uid=1000,gid=1000,fmask=0113,dmask=0002,allow_utime=0020,iocharset=utf8,errors=continue,discard",
		"nosuid,nodev,noatime,sync,errors=remount-ro,time_offset=60,zero_size_dir", "relatime,keep_last_dots,sys_tz"} {
		run("umount", target)
		run("mount", "-t", "exfat", "-o", options, loop, target)
		before := run("findmnt", "-n", "-o", "OPTIONS", target)
		if err := os.WriteFile(filepath.Join(target, "x"), []byte(options), 0o644); err != nil || !mark() {
			t.Fatalf("%s: a write did not mark the card: %v", options, err)
		}
		if err := rest(mine()); err != nil || mark() {
			t.Fatalf("%s: %v, still marked %v", options, err, mark())
		}
		if after := run("findmnt", "-n", "-o", "OPTIONS", target); after != before {
			t.Fatalf("the settings changed:\n%s\n%s", before, after)
		}
	}
	run("umount", target)
	put()
	line := run("findmnt", "-n", "-o", "OPTIONS", target)
	if mark() {
		t.Fatal("a fresh card is marked")
	}
	f, err := os.Create(filepath.Join(target, "m.db")) // it stays open for writing, as Engine keeps its library
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("one"); err != nil || !mark() {
		t.Fatalf("a write did not mark the card: %v", err)
	}
	k := &keeper{drives: map[string]*drive{}, system: system{
		mounts: func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") },
		writes: writes, marked: marked, rest: rest, busy: func(volume) bool { return false },
	}}
	now := time.Now()
	look := func(n int) {
		for range n {
			k.look(now)
			now = now.Add(every)
		}
	}
	look(8)
	if mark() {
		t.Fatal("the card at rest is still marked")
	}
	if after := run("findmnt", "-n", "-o", "OPTIONS", target); after != line {
		t.Fatalf("the settings of the mount changed:\n%s\n%s", line, after)
	}
	// Pulled now: a computer finds nothing to repair, and what was written is there.
	pulled := filepath.Join(dir, "pulled.img")
	run("cp", "--sparse=always", image, pulled)
	if out := run("fsck.exfat", "-n", pulled); !strings.Contains(out, "clean") {
		t.Fatalf("fsck: %s", out)
	}
	if _, err := f.WriteString("two"); err != nil {
		t.Fatal(err)
	}
	if err := f.Sync(); err != nil || !mark() { // more of a file in the piece it has: the mark comes when it is written back
		t.Fatalf("the next write did not mark the card again: %v", err)
	}
	look(8)
	if b, err := os.ReadFile(filepath.Join(target, "m.db")); mark() || err != nil || string(b) != "onetwo" {
		t.Fatalf("mark %v, file %q %v", mark(), b, err)
	}
	// Pulled with the mark on it once: it stays until a computer has checked the card.
	f.Close()
	run("umount", target)
	raw, err := os.OpenFile(loop, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.WriteAt([]byte{inUse}, flagAt); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	b := said(t)
	put()
	look(40)
	if !mark() || strings.Count(b.String(), "a computer has to check it once") != 1 {
		t.Fatalf("mark %v, said:\n%s", mark(), b)
	}
}

func TestWatchEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { Watch(ctx, func(string) bool { return false }); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still watching")
	}
}
