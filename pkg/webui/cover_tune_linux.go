package webui

import "golang.org/x/sys/unix"

// CPU3 is a background core on the deck's known four-core policy. An
// unfamiliar or restricted mask is not permission to widen it. Linux nice
// values are per TID; a numerically higher nice must never be promoted.
func tuneCoverThread(tid int, get func(int, *unix.CPUSet) error, set func(int, *unix.CPUSet) error, getprio func(int, int) (int, error), setprio func(int, int, int) error) {
	var allowed unix.CPUSet
	if get(tid, &allowed) == nil && allowed.Count() >= 4 && allowed.IsSet(3) {
		var bg unix.CPUSet
		bg.Set(3)
		_ = set(tid, &bg)
	}
	if pr, err := getprio(unix.PRIO_PROCESS, tid); err == nil && 20-pr < 10 {
		_ = setprio(unix.PRIO_PROCESS, tid, 10)
	}
}
