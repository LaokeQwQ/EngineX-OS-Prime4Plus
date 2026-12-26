package webui

// Stopping Pro DJ Link clears only what belongs to before the stop request (#51, r2 RMZ2 gate).
// stream-sync's embedded manager stops its runner in the reconcile goroutine, after the share=0
// request has returned, and every later reconcile while Pro DJ Link stays off runs the same stop
// path. That stop cleared every posted device and the snapshot file, so a device posted through the
// loopback API after share=0 (the gate posts one 23 ms after the listener is closed) was wiped.
//
// Each stop request advances an epoch (share turned off, or the manager stopping a runner nobody
// asked to stop, or stream-sync's own stop). A device posted through the API carries the epoch
// current when it was posted, and so does the snapshot file it writes. A stop of epoch E clears the
// devices the embedded runner reported (they belong to the run being stopped), the devices posted
// before E, the snapshot file written before E (or by an earlier stream-sync), and the CDJ shadow
// state, then releases memory as before; a device posted at E or later stays, and the snapshot file
// then holds those devices.

import (
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// deletePostedLocked drops one device and its post stamp; prolinkMu held.
func deletePostedLocked(s *Server, key string) {
	delete(postedDevices[s], key)
	delete(postedAt[s], key)
}

// BeginProlinkStop marks a request to stop Pro DJ Link: what is posted from now on belongs to after
// it. It returns the request's epoch.
func (s *Server) BeginProlinkStop() uint64 {
	if s == nil {
		return 0
	}
	return s.prolinkEpoch.Add(1)
}

// ProlinkStopEpoch is the epoch of the latest stop request (0: none yet).
func (s *Server) ProlinkStopEpoch() uint64 {
	if s == nil {
		return 0
	}
	return s.prolinkEpoch.Load()
}

// ClearEmbeddedProlink releases Pro DJ Link device tables and CDJ shadow state on disable: it is
// itself a stop request and clears everything before it.
func (s *Server) ClearEmbeddedProlink() {
	s.ClearEmbeddedProlinkBefore(s.BeginProlinkStop())
}

// ClearEmbeddedProlinkBefore releases what belongs to before the stop request of the given epoch.
func (s *Server) ClearEmbeddedProlinkBefore(epoch uint64) {
	if s == nil {
		return
	}
	prolinkMu.Lock()
	var kept []prolink.Device
	stamps := postedAt[s]
	for key, d := range postedDevices[s] {
		if at, posted := stamps[key]; posted && at >= epoch {
			kept = append(kept, d)
			continue
		}
		deletePostedLocked(s, key)
	}
	if len(kept) == 0 {
		delete(postedDevices, s)
		delete(postedAt, s)
	}
	prolinkMu.Unlock()
	if s.cfg.StateDir != "" {
		s.prolinkFileMu.Lock()
		path := filepath.Join(s.cfg.StateDir, "prolink.json")
		if s.prolinkFileOurs && s.prolinkFileEpoch >= epoch && len(kept) > 0 {
			// Written after the request: it holds just the devices posted since.
			if s.writeProlinkFileLocked(prolink.BuildSnapshot(kept)) != nil {
				_ = os.Remove(path)
				s.prolinkFileOurs = false
			}
		} else {
			_ = os.Remove(path)
			s.prolinkFileOurs = false
		}
		s.prolinkFileMu.Unlock()
	}
	if s.shadow != nil {
		s.shadow.clearCDJ()
	}
	debug.FreeOSMemory()
}
