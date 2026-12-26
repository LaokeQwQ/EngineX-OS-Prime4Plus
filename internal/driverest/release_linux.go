//go:build linux

package driverest

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Release lets go of the drives below root when the unit turns off.
//
// The screen is dark as soon as Engine has ended, but systemd unmounts the drives only after every service has stopped, and this one
// saves the log of the evening first. So whoever took the card out in the dark took it out of a unit that still had it open, and
// Windows offered to repair it (discussion 554). A drive somebody still works with is asked for again until ctx ends; what is left
// then is systemd's, as before. Nothing is forced, and nothing is asked for while Engine still runs, as it may when the unit is
// restarted from the Web Console: it could open a file of the drive once more, for the history of the set.
func Release(ctx context.Context, root string, engine func() bool) {
	release(ctx, root, turningOff, engine, unmount)
}

var mounts = "/proc/self/mountinfo"

func release(ctx context.Context, root string, off func(context.Context) bool, engine func() bool, unmount func(string) error) {
	if !off(ctx) {
		return // only this service was stopped, by an update for example
	}
	for {
		busy := engine()
		if !busy {
			b, err := os.ReadFile(mounts)
			if err != nil {
				return
			}
			// All at once: one that is slow to write its last bytes does not keep the others.
			targets := onDrives(string(b), root)
			said := make(chan error, len(targets))
			for _, target := range targets {
				go func() { said <- unmount(target) }()
			}
			for range targets {
				select {
				case err := <-said:
					busy = busy || err == unix.EBUSY
				case <-ctx.Done():
					return
				}
			}
		}
		if !busy {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func unmount(target string) error { return unix.Unmount(target, unix.UMOUNT_NOFOLLOW) }

// turningOff asks the unit's first process whether everything is being stopped.
func turningOff(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-system-running").Output() // not "running" is an error code, too
	return strings.TrimSpace(string(out)) == "stopping"
}

// onDrives lists the mounts root/<name> that are a real drive. Not the unit's own memory, which is shown there a second time, and not
// the views the mount hook puts over drives it may not write to: nothing is left to write on those. A drive with something mounted in
// one of its folders cannot go before that has gone: systemd knows the order.
func onDrives(mountinfo, root string) []string {
	type mount struct{ device, top, target string }
	var all []mount
	own := map[string]bool{}
	for line := range strings.SplitSeq(mountinfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		m := mount{f[2], f[3], unescape(f[4])}
		if m.target == "/data" || m.target == "/" {
			own[m.device] = true
		}
		all = append(all, m)
	}
	var out []string
	for _, m := range all {
		name, below := strings.CutPrefix(m.target, strings.TrimSuffix(root, "/")+"/")
		if below && name != "" && !strings.Contains(name, "/") && m.top == "/" && !own[m.device] && !strings.HasPrefix(m.device, "0:") &&
			!slices.ContainsFunc(all, func(o mount) bool { return strings.HasPrefix(o.target, m.target+"/") }) {
			out = append(out, m.target)
		}
	}
	return out
}
