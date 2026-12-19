package webui

import (
	"golang.org/x/sys/unix"
	"testing"
)

func TestCoverCPURestrictionAndPermissionFallback(t *testing.T) {
	const tid = 23
	for _, tc := range []struct {
		name              string
		cpus              []int
		nice              int
		denyGet           bool
		wantPin, wantNice bool
	}{
		{"four", []int{0, 1, 2, 3}, 0, false, true, true},
		{"already-niced", []int{0, 1, 2, 3}, 19, false, true, false},
		{"other-mask", []int{4, 5, 6, 7}, 0, false, false, true},
		{"fewer", []int{1, 2, 3}, 0, false, false, true},
		{"no-permission", nil, 0, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pin, nice bool
			tuneCoverThread(tid, func(id int, m *unix.CPUSet) error {
				if id != tid {
					t.Fatal("wrong tid")
				}
				if tc.denyGet {
					return unix.EPERM
				}
				for _, c := range tc.cpus {
					m.Set(c)
				}
				return nil
			}, func(id int, m *unix.CPUSet) error {
				if id != tid || m.Count() != 1 || !m.IsSet(3) {
					t.Fatalf("wrong affinity")
				}
				pin = true
				return unix.EPERM
			}, func(which, id int) (int, error) {
				if which != unix.PRIO_PROCESS || id != tid {
					t.Fatal("wrong priority target")
				}
				if tc.denyGet {
					return 0, unix.EPERM
				}
				return 20 - tc.nice, nil
			}, func(which, id, value int) error {
				if which != unix.PRIO_PROCESS || id != tid || value != 10 {
					t.Fatal("wrong nice")
				}
				nice = true
				return unix.EPERM
			})
			if pin != tc.wantPin || nice != tc.wantNice {
				t.Fatalf("pin=%t nice=%t", pin, nice)
			}
		})
	}
}
