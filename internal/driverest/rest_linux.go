//go:build linux

// Package driverest takes the "in use" mark off a drive that is at rest.
//
// An exFAT drive says in its first sector whether somebody writes to it. The unit's kernel (6.18) sets that mark with the first
// write and takes it off at the unmount only; until 6.16 every sync did. So Windows offered to scan and fix a card that was pulled
// minutes after the last write, or that was in when the power went, every time (discussion 554).
//
// A volume that is reconfigured with nothing changed is written back and loses its mark (fs/exfat/super.c, exfat_reconfigure).
// That is asked for once nothing has been written for some seconds; the next write sets the mark again. A mark that was there
// at the mount stays: the kernel keeps it until a computer has checked the drive. FAT32 is left alone, it is marked for as long as
// it is mounted.
package driverest

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	every  = 5 * time.Second  // between two looks
	quiet  = 2                // looks without a write before the drive is at rest
	pause  = 15 * time.Second // between two times for one drive: a writer that comes every few seconds keeps its mark
	tries  = 3                // the mark is still there after that many: it came with the drive
	inUse  = 2                // VolumeDirty in the low byte of VolumeFlags
	flagAt = 106              // of the first sector
)

// volume is a mounted exFAT drive that may be written to.
type volume struct {
	id, device, target, source string // mount ID, "8:1", "/media/CARD", "/dev/sda1"
	options                    []string
}

// volumes reads the kernel's list of mounts: each drive once, also with a folder of it mounted a second time.
func volumes(mountinfo string) []volume {
	var out []volume
	seen := map[string]bool{}
	for line := range strings.SplitSeq(mountinfo, "\n") {
		mount, super, ok := strings.Cut(line, " - exfat ")
		m, s := strings.Fields(mount), strings.Fields(super)
		if !ok || len(m) < 6 || len(s) < 2 || seen[m[2]] {
			continue
		}
		options := strings.Split(s[1], ",")
		if options[0] != "rw" {
			continue
		}
		seen[m[2]] = true
		out = append(out, volume{id: m[0], device: m[2], target: unescape(m[4]), source: unescape(s[0]), options: options[1:]})
	}
	return out
}

// unescape gives a path of mountinfo its spaces, tabs, line ends and backslashes back.
func unescape(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// system is what the keeper asks the unit (tests put a drive of their own in its place).
type system struct {
	mounts func() ([]byte, error)
	writes func(volume) (uint64, error) // writes the device has done so far
	marked func(volume) (bool, error)
	rest   func(volume) error
	busy   func(volume) bool // the DJ ejects it
}

// drive is what is known of one insert of a drive.
type drive struct {
	name   string
	writes uint64
	still  int  // looks without a write
	clean  bool // seen without the mark, and nothing written since: setting it is a write
	failed int  // times in a row the mark was still there
	next   time.Time
}

type keeper struct {
	system
	drives map[string]*drive
}

func (k *keeper) look(now time.Time) {
	b, err := k.mounts()
	if err != nil {
		return
	}
	in := map[string]bool{}
	for _, v := range volumes(string(b)) {
		key := v.id + " " + v.device
		in[key] = true
		n, err := k.writes(v)
		if err != nil {
			continue
		}
		d := k.drives[key]
		if d == nil {
			k.drives[key] = &drive{name: filepath.Base(v.target), writes: n}
			continue
		}
		if d.writes != n {
			d.writes, d.still, d.clean = n, 0, false
			continue
		}
		if d.still++; d.still < quiet || d.clean || d.failed >= tries || now.Before(d.next) || k.busy(v) {
			continue
		}
		if on, err := k.marked(v); err != nil || !on {
			d.clean = err == nil
			continue
		}
		err = k.rest(v)
		d.next = now.Add(pause)
		if err != nil {
			d.failed++
			if d.failed == tries {
				log.Printf("drive %q keeps its in-use mark until it is ejected: %v", d.name, err)
			}
			continue
		}
		// The count first: a write after it is seen at the next look.
		if n, err = k.writes(v); err == nil {
			d.writes = n
		}
		if on, err := k.marked(v); err != nil || on {
			if d.failed++; d.failed == tries {
				log.Printf("drive %q was marked in use before it was put in: a computer has to check it once", d.name)
			}
			continue
		}
		d.clean, d.failed = true, 0
	}
	for key := range k.drives {
		if !in[key] {
			delete(k.drives, key)
		}
	}
}

// Watch looks after the drives until ctx ends. ejecting tells whether the drive mounted at a path is being ejected.
func Watch(ctx context.Context, ejecting func(target string) bool) {
	k := &keeper{drives: map[string]*drive{}, system: system{
		mounts: func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") },
		writes: writes, marked: marked, rest: rest,
		busy: func(v volume) bool { return ejecting(v.target) },
	}}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			k.look(now)
		}
	}
}

func writes(v volume) (uint64, error) {
	b, err := os.ReadFile("/sys/dev/block/" + v.device + "/stat")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) < 5 {
		return 0, errors.New("no write count")
	}
	return strconv.ParseUint(f[4], 10, 64)
}

// marked reads the mark where the kernel keeps it, in its cache of the drive.
func marked(v volume) (bool, error) {
	f, err := os.Open(v.source)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var b [1]byte
	if _, err := f.ReadAt(b[:], flagAt); err != nil {
		return false, err
	}
	return b[0]&inUse != 0, nil
}

// rest has the kernel take the volume's settings once more. Those of the mount itself (nosuid, noatime, sync) are not touched, the owner
// and the masks the kernel keeps by itself (exfat_init_fs_context), and the volume's others are named as they are: one left out would
// go back to the kernel's own choice.
func rest(v volume) error {
	fd, err := unix.Fspick(unix.AT_FDCWD, v.target, unix.FSPICK_CLOEXEC|unix.FSPICK_SYMLINK_NOFOLLOW|unix.FSPICK_NO_AUTOMOUNT)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	for _, o := range v.options {
		name, value, _ := strings.Cut(o, "=")
		switch name {
		case "iocharset", "errors", "allow_utime", "time_offset":
			err = unix.FsconfigSetString(fd, name, value)
		case "discard", "keep_last_dots", "sys_tz", "zero_size_dir":
			err = unix.FsconfigSetFlag(fd, name)
		}
		if err != nil {
			return err
		}
	}
	return unix.FsconfigReconfigure(fd)
}
