//go:build !linux

package analyzer

type workerSchedKey struct{}

func currentWorkerSchedKey() workerSchedKey { return workerSchedKey{} }
