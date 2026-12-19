package analyzer

import "runtime"

type runtimeMemStats = runtime.MemStats

func readMem(ms *runtime.MemStats) { runtime.GC(); runtime.ReadMemStats(ms) }
