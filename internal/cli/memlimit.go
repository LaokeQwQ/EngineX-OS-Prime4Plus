package cli

import (
	"bufio"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

const (
	defaultMemLimitBytes  = 48 << 20   // 48 MiB on <=1 GiB RAM decks
	midMemLimitBytes      = 64 << 20   // 64 MiB on 1..1.5 GiB RAM decks
	highMemLimitBytes     = 96 << 20   // 96 MiB on >=1.5 GiB RAM decks (2 GiB PRIME 4+)
	memInfoThreshold1GiB  = 1024 << 20 // 1 GiB
	memInfoThreshold15GiB = 1536 << 20 // 1.5 GiB
)

var memInfoPath = "/proc/meminfo"

func readTotalRAMBytes(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[2] == "kB" {
			// Leave ten bits of headroom for conversion from KiB to bytes.
			if kb, err := strconv.ParseInt(fields[1], 10, 54); err == nil && kb > 0 {
				return kb << 10
			}
		}
	}
	return 0
}

// adaptiveMemLimitBytes scales stream-sync's soft memory ceiling with system RAM
// so 2 GiB 4-deck consoles (PRIME 4+) avoid unnecessary GC thrashing while <=1 GiB
// decks retain the 48 MiB floor.
func adaptiveMemLimitBytes() int64 {
	total := readTotalRAMBytes(memInfoPath)
	switch {
	case total >= memInfoThreshold15GiB:
		return highMemLimitBytes
	case total > memInfoThreshold1GiB:
		return midMemLimitBytes
	default:
		return defaultMemLimitBytes
	}
}

// applyDefaultMemLimit configures Go's soft memory limit unless GOMEMLIMIT is set externally,
// returning a restore callback for callers/tests that need isolation.
func applyDefaultMemLimit(limitBytes int64) func() {
	if limitBytes <= 0 || os.Getenv("GOMEMLIMIT") != "" {
		return func() {}
	}
	prev := debug.SetMemoryLimit(limitBytes)
	return func() { debug.SetMemoryLimit(prev) }
}
