package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// editTarget is exactly what an edit will change: one track in one drive's Engine library.
type editTarget struct {
	Drive        string // folder under the media root: the drive EngineX is told to use
	Rel          string // the track's file on that drive
	ID           int64  // Engine's own library number
	Genre, Label string // the track's current values, sent back unchanged
	Comment      string // its current comment: the newest one queued by EngineX, else the library's
}

// resolveTarget works out which track an edit changes, without guessing:
//
//   - The drive is the one the file is on: the folder directly under the media root. Files
//     elsewhere are refused, and EngineX is never left to pick a drive itself.
//   - The library number is the one track stored at exactly this file's path in that drive's own
//     Engine library (exact case first, else a single case-insensitive match). If the deck reported
//     a number for its loaded track, the two must agree; if the library index can't find the file,
//     the deck's number is used only when that number exists in the same library.
//   - Genre and Label are the track's current values: those in the library, or, if EngineX already
//     has an edit for this track waiting in its queue, the newest queued ones. They are sent back
//     unchanged, because EngineX writes Genre, Comment and Label together.
func resolveTarget(file DeckRow, deckID int64) (editTarget, error) {
	k, err := mediaFile(file)
	if err != nil {
		return editTarget{}, err
	}
	root := mediaRoot()
	drive, rel, _ := strings.Cut(strings.TrimPrefix(k, root+"/"), "/")
	driveDir := path.Join(root, drive)

	id, info, err := idIndexResolve(driveDir, rel)
	switch {
	case deckID > 0 && err == nil && id != deckID:
		return editTarget{}, fmt.Errorf("the deck and the library disagree about this track (%d vs %d): not saved", deckID, id)
	case deckID > 0 && err != nil:
		t, ok := idIndexTrack(driveDir, deckID)
		if !ok {
			return editTarget{}, fmt.Errorf("not saved: %v", err)
		}
		id, info = deckID, t
	case err != nil:
		return editTarget{}, fmt.Errorf("not saved: %v", err)
	}

	tg := editTarget{Drive: drive, Rel: rel, ID: id, Genre: info.genre, Label: info.label, Comment: info.comment}
	q, _, err := pendingRead(filepath.Join(driveDir, "Engine Library", "Database2", pendingFileName))
	if err != nil {
		return editTarget{}, fmt.Errorf("couldn't read EngineX's queue on this drive, so the current Genre and Label aren't certain: not saved (%v)", err)
	}
	for _, e := range q.TrackMetadata {
		if e.TrackID == id {
			tg.Genre, tg.Label, tg.Comment = e.Genre, e.Label, e.Comment
		}
	}
	return tg, nil
}

// mediaFile is the track's file as a path under the media root. The deck may report its loaded
// track's file in another form than the browser does (a URI, another mount point, or a path without
// the media root), so each reported form is tried: first as it is, then by the drive folder named in
// it, then by its trailing folders (at least two). The file must exist, on exactly one drive.
//
// A song on a stick in another deck on the network is refused (netFile): the same song in the same folders on a
// stick in this deck is another copy, and a tag would land on that one (0.47.0).
func mediaFile(file DeckRow) (string, error) {
	for _, p := range []string{file.Path, file.URI} {
		if err := netFile(p); err != nil {
			return "", err
		}
	}
	return findMediaFile(file)
}

func findMediaFile(file DeckRow) (string, error) {
	root := mediaRoot()
	var forms []string
	for _, p := range []string{file.Path, file.URI} {
		if k := fileKey(DeckRow{Path: p}); k != "" && k != "/" {
			forms = append(forms, k)
		}
		// "file://MIX/Contents/x.mp3": the drive is the URI's host.
		if u, err := url.Parse(strings.TrimSpace(p)); err == nil && u.Scheme != "" && u.Host != "" {
			forms = append(forms, path.Clean("/"+u.Host+"/"+u.Path))
		}
	}
	if len(forms) == 0 {
		return "", errors.New("the deck doesn't report this track's file")
	}
	for _, k := range forms {
		if rest, ok := strings.CutPrefix(k, root+"/"); ok {
			if d, r, ok := strings.Cut(rest, "/"); ok && d != "" && r != "" {
				return k, nil
			}
		}
	}
	isFile := func(p string) bool { st, err := os.Stat(p); return err == nil && st.Mode().IsRegular() }
	entries, _ := os.ReadDir(root)
	var drives []string
	for _, e := range entries {
		if st, err := os.Stat(path.Join(root, e.Name())); err == nil && st.IsDir() {
			drives = append(drives, e.Name())
		}
	}
	pick := func(found map[string]bool) (string, bool) {
		if len(found) != 1 {
			return "", false
		}
		for f := range found {
			return f, true
		}
		return "", false
	}
	for _, k := range forms {
		parts := strings.Split(strings.TrimPrefix(k, "/"), "/")
		// A drive's folder name inside the path: ".../MIX/Contents/x.mp3".
		found := map[string]bool{}
		for i := 0; i < len(parts)-1; i++ {
			for _, d := range drives {
				if parts[i] == d {
					if f := path.Join(root, d, path.Join(parts[i+1:]...)); isFile(f) {
						found[f] = true
					}
				}
			}
		}
		if f, ok := pick(found); ok {
			return f, nil
		}
		// The path's trailing folders on one drive: "/somewhere/Contents/Artist/x.mp3".
		for n := len(parts) - 1; n >= 2; n-- {
			found := map[string]bool{}
			tail := path.Join(parts[len(parts)-n:]...)
			for _, d := range drives {
				if f := path.Join(root, d, tail); isFile(f) {
					found[f] = true
				}
			}
			if len(found) > 1 {
				break // on more than one drive: can't tell which
			}
			if f, ok := pick(found); ok {
				return f, nil
			}
		}
	}
	return "", fmt.Errorf("couldn't find this file on a drive in the deck (the deck reports %q)", short(forms[0]))
}

// imported: the track came from rekordbox (looked up by its number and by its file in the library).
func (tg editTarget) imported(driveDir string) bool {
	im := rbImportOf(driveDir)
	return im != nil && im.has(driveDir, tg.Rel, tg.ID)
}

// saveToTarget hands the edit to EngineX's own Track Info save (/v1/enginex/track-metadata), for a track resolved by
// resolveTarget. EngineX writes it under its library lock, or queues it while Engine has the library open.
// Tracks EngineX imported from rekordbox are refused: since 5.3.0.5 it writes their changed comments into
// the rekordbox export when the stick is ejected. The track is named by drive and library number; one attempt only.
func saveToTarget(tg editTarget, file DeckRow, comment string) (pending bool, err error) {
	if tg.Drive == "" || tg.ID <= 0 {
		return false, errors.New("no exact drive and library number: not saved")
	}
	if dir := path.Join(mediaRoot(), tg.Drive); tg.imported(dir) {
		return false, errImported
	}
	// A drive the deck has mounted read-only can't take EngineX's queue file: say why, plainly.
	if driveReadOnly(path.Join(mediaRoot(), tg.Drive)) {
		return false, readOnlyErr(tg.Drive)
	}
	pending, err = postEngineX(map[string]any{
		"drive": tg.Drive, "trackId": tg.ID, "trackUri": file.URI, "trackNetworkPath": file.Path,
		"genre": tg.Genre, "comment": comment, "label": tg.Label,
	})
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "read-only file system") {
		return false, readOnlyErr(tg.Drive)
	}
	return pending, err
}

func readOnlyErr(drive string) error {
	return fmt.Errorf("the stick %s is read-only right now, so nothing can be saved on it. Eject it, check it on a computer (Windows: Properties → Tools → Check), then plug it back in", drive)
}

// mountsFile is where the mount table is read (a var for tests).
var mountsFile = "/proc/mounts"

// driveReadOnly: the drive's folder is a mount point the kernel has mounted read-only. Linux does
// that to a FAT stick after a file-system error, often from being pulled out without ejecting.
func driveReadOnly(dir string) bool {
	b, err := os.ReadFile(mountsFile)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || unescapeMount(f[1]) != dir {
			continue
		}
		for _, o := range strings.Split(f[3], ",") {
			if o == "ro" {
				return true
			}
		}
		return false
	}
	return false
}

// unescapeMount undoes /proc/mounts' octal escapes ("SC\040LIVE\0404" is "SC LIVE 4").
func unescapeMount(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				out.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}
