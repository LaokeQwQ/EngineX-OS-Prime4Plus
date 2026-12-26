package webui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// An open file keeps a drive from being unmounted. Engine tries for half a minute and then shows "Failed to eject" (discussion 554), so
// whatever reads the songs of a drive in the background lets go of the file as soon as the DJ ejects the drive.

// ejectPoll is how often a job that waits looks whether the Eject is through.
var ejectPoll = 250 * time.Millisecond

// driveOf is the folder the drive with this file is mounted at, "" for a file that is on none.
func (s *Server) driveOf(file string) string {
	rel, err := filepath.Rel(s.mediaRoot(), file)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return ""
	}
	name, _, _ := strings.Cut(rel, string(filepath.Separator))
	return filepath.Join(s.mediaRoot(), name)
}

// onEjectingDrive says whether the DJ ejects the drive of this file, in this moment.
func (s *Server) onEjectingDrive(file string) bool {
	drive := s.driveOf(file)
	return drive != "" && prolink.EjectingNow(drive)
}

// waitForEject waits while the DJ ejects the drive of this file. False: the drive has gone, or the service stops.
func (s *Server) waitForEject(ctx context.Context, file string) bool {
	waited := false
	for s.onEjectingDrive(file) {
		waited = true
		if waitLibraryAnalysis(ctx, ejectPoll) != nil {
			return false
		}
	}
	if !waited {
		return true
	}
	_, err := os.Stat(file)
	return err == nil
}
