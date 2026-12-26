package webui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/stems"
	"github.com/Cd1s/EngineX-OS/pkg/bridge"
)

// Left-over Stems files (#538). A Stems file that no song of a library uses has no track, so Engine, which removes Stems by
// track, cannot remove it: the Console does, and only this one file. The song itself may be there: Engine gives a song that
// is added again a new number, and the file keeps the old one. It needs proof. The file must have the name
// Engine gives Stems; no database of any mounted library or of the deck may have a row that could mean it
// (stems.LibraryClaims); every one of them must be readable; no drive may still be in preparation; its own library must
// list songs; its drive must be writable and identified; and no program may have it open. Anything else keeps the file, and
// the row says why. The deck is not asked: for a file named by Engine DJ Desktop there is no track to ask about, and its
// "I do not know this track" is also its answer for a drive it has not shown yet.

// stemsName is the track a Stems file is named after.
func stemsName(file string) (stems.StemName, bool) {
	id, uuid, ok := stems.ParseStemFilename(file)
	return stems.StemName{ID: id, UUID: strings.ToLower(uuid)}, ok
}

// stampLeftoverRows looks at the rows without a song: a proven left-over is marked and given the token a delete must send
// back, any other gets the reason it is kept. Rows already blocked (read-only drive, linked database) keep their reason.
func (s *Server) stampLeftoverRows(ctx context.Context, files []stems.StemFileInfo, libs []stemsLibrary) {
	var rows []int
	var want []stems.StemName
	for i := range files {
		f := &files[i]
		if f.Resolved || f.TrackID > 0 || (f.BlockedReason != "" && f.BlockedReason != stems.BlockedTwinLibrary) {
			continue
		}
		n, ok := stemsName(f.Filename)
		if !ok {
			f.BlockedReason = stems.BlockedLeftoverName
			continue
		}
		rows, want = append(rows, i), append(want, n)
	}
	if len(rows) == 0 {
		return
	}
	preparingPath := s.cfg.USBPreparingPath
	if preparingPath == "" {
		preparingPath = bridge.ConversionStatusPath()
	}
	preparing := bridge.ConversionInProgress(preparingPath)
	claimed := map[stems.StemName]bool{}
	songs := map[string]bool{}
	unreadable := false
	for _, lib := range libs {
		c, has, err := stems.LibraryClaims(ctx, lib.LibRoot, want)
		if err != nil {
			unreadable = true
			continue
		}
		songs[filepath.Clean(lib.LibRoot)] = has
		for n, yes := range c {
			claimed[n] = claimed[n] || yes
		}
	}
	mounts := map[string]string{}
	for j, i := range rows {
		f := &files[i]
		lib, ok := stemsLibraryOf(libs, f.LibraryRoot)
		var why, token string
		switch {
		case !ok:
			why = stems.BlockedDriveUnverified
		case lib.ReadOnly:
			why = stems.BlockedReadOnly
		case claimed[want[j]]:
			why = stems.BlockedLeftoverClaimed
		case unreadable:
			why = stems.BlockedLeftoverUnreadable
		case preparing:
			why = stems.BlockedLeftoverPreparing
		case !songs[filepath.Clean(lib.LibRoot)]:
			why = stems.BlockedLeftoverEmpty
		default:
			if token = s.stemsLeftoverToken(lib, *f, mounts); token == "" {
				why = stems.BlockedDriveUnverified
			}
		}
		f.BlockedReason, f.Token, f.Leftover = why, token, why == ""
	}
}

// stemsLeftoverToken names one left-over file on one mount: its library folder, name, size and times. "" when the mount
// cannot be named or the file is not a regular file. mounts caches each drive's mount stamp.
func (s *Server) stemsLeftoverToken(lib stemsLibrary, f stems.StemFileInfo, mounts map[string]string) string {
	drive := filepath.Clean(lib.DriveRoot)
	stamp, ok := mounts[drive]
	if !ok {
		stamp = s.stemsMountStamp(drive)
		mounts[drive] = stamp
	}
	fi, err := os.Lstat(filepath.Join(stems.Dir(lib.LibRoot, f.Ours), f.Filename))
	if stamp == "" || err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	h := sha256.New()
	for _, v := range []string{"stems-leftover-v1", stamp, stems.Dir(filepath.Clean(lib.LibRoot), f.Ours), f.Filename, fmt.Sprint(fi.Size()),
		fmt.Sprint(fi.ModTime().UnixNano()), fmt.Sprint(stemsFileCTime(fi))} {
		fmt.Fprintf(h, "%d:%s\x00", len(v), v)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// stemsFileInUse reports whether a program has the file open or mapped: a deck that is just loading it (Engine 5.4.0 copies
// the Stems of a loaded song into /data/inMusicTempFiles and plays that copy). True as well when that cannot be told.
func stemsFileInUse(path string) bool {
	want, err := os.Stat(path)
	if err != nil {
		return true
	}
	if _, err := os.ReadDir("/proc/self/fd"); err != nil {
		return true
	}
	procs, err := os.ReadDir("/proc")
	if err != nil {
		return true
	}
	mapped := []byte("/" + filepath.Base(path) + "\n")
	for _, p := range procs {
		if p.Name()[0] < '0' || p.Name()[0] > '9' {
			continue
		}
		dir := filepath.Join("/proc", p.Name())
		// A process that has ended, or a kernel thread, has nothing to list.
		fds, _ := os.ReadDir(filepath.Join(dir, "fd"))
		for _, fd := range fds {
			if fi, err := os.Stat(filepath.Join(dir, "fd", fd.Name())); err == nil && os.SameFile(fi, want) {
				return true
			}
		}
		if maps, err := os.ReadFile(filepath.Join(dir, "maps")); err == nil && bytes.Contains(maps, mapped) {
			return true
		}
	}
	return false
}

// removeLeftover deletes the one file of a row stampLeftoverRows has just proven left over. "" when it is gone.
func (s *Server) removeLeftover(f stems.StemFileInfo, libs []stemsLibrary) string {
	lib, ok := stemsLibraryOf(libs, f.LibraryRoot)
	dir := stems.Dir(lib.LibRoot, f.Ours)
	if !ok || !stems.IsSafeStemFilename(f.Filename) || stems.VerifyStemsDir(lib.LibRoot, dir) != nil {
		return stemsWhyChanged
	}
	path := filepath.Join(dir, f.Filename)
	if stemsFileInUse(path) {
		return stems.BlockedLeftoverInUse
	}
	// Once more, right before: the same file on the same mount.
	if s.stemsLeftoverToken(lib, f, map[string]string{}) != f.Token {
		return stemsWhyChanged
	}
	if err := os.Remove(path); err != nil {
		log.Printf("stems manager: left-over %q not deleted: %v", path, err)
		return stems.BlockedLeftoverFailed
	}
	log.Printf("stems manager: deleted left-over %q (%d bytes), no song in a library uses it", path, f.SizeBytes)
	return ""
}

// stemsLeftoversPost deletes left-over Stems files the DJ chose in the list. An item names no path: its token must be the one
// a fresh look at the drives gives a proven left-over.
func (s *Server) stemsLeftoversPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []struct {
			LibraryUUID   string `json:"libraryUuid"`
			OriginTrackID int64  `json:"originTrackId"`
			Token         string `json:"token"`
		} `json:"items"`
	}
	if !inputBounded(w, r, &body, 64<<10) {
		return
	}
	if len(body.Items) == 0 || len(body.Items) > maxStemsPostItems {
		fail(w, http.StatusBadRequest, fmt.Errorf("send 1 to %d items", maxStemsPostItems))
		return
	}
	s.stemsMgr.leftoverMu.Lock()
	defer s.stemsMgr.leftoverMu.Unlock()
	want := stemsWanted{}
	for _, it := range body.Items {
		want.add(it.LibraryUUID, it.OriginTrackID)
	}
	all, libs, _ := s.scanStemFiles(r.Context(), want)
	blockReadOnlyStems(all, libs)
	s.stampLeftoverRows(r.Context(), all, libs)
	deleted := []string{}
	rejected := []map[string]string{}
	for _, it := range body.Items {
		why := stemsWhyChanged
		for i, f := range all {
			same := strings.EqualFold(f.LibraryUUID, it.LibraryUUID) && f.OriginTrackID == it.OriginTrackID && !f.Resolved
			if f.Leftover && it.Token != "" && f.Token == it.Token {
				if why = s.removeLeftover(f, libs); why == "" {
					all[i].Leftover, all[i].Token = false, ""
				}
				break
			}
			if same && !f.Leftover && f.BlockedReason != "" {
				why = f.BlockedReason
			}
		}
		if why == "" {
			deleted = append(deleted, it.Token)
			continue
		}
		rejected = append(rejected, map[string]string{"token": it.Token, "reason": why})
	}
	respond(w, map[string]any{"deleted": deleted, "rejected": rejected})
}
