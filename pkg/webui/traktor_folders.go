package webui

// The folder list behind the "Browse" button of the Traktor / Serato import (#505): the names of the
// folders of one folder, one level at a time, so that a DJ picks the folder to import instead of
// typing its path. Read only. Nothing outside the chosen drive is reachable (os.Root), no file is
// opened, and the answer is bounded in entries and time so that a huge folder or a slow stick does
// not hold up the page or the deck.

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	// errFolderGone and errDriveGone are told apart by the page (SRV_ERR).
	errFolderGone = errors.New("the folder is not there")
	errDriveGone  = errors.New("the drive is no longer there")

	folderListMax  = 1000            // folders in one answer
	folderScanMax  = 100000          // directory entries read for one answer
	folderScanTime = 4 * time.Second // and the time for it
)

// engineMusicFolder is where Engine DJ puts the music of a drive it syncs. The rest of
// "Engine Library" is the library itself and is not offered.
const engineMusicFolder = "Engine Library/Music"

type folderListResponse struct {
	Folder  string   `json:"folder"`
	Folders []string `json:"folders"`
	// More: there are folders that are not listed (too many, or too slow to read).
	More bool `json:"more,omitempty"`
}

// hiddenFolder reports the system folders of a drive: nothing of a DJ's music is filed there.
func hiddenFolder(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	// FAT and exFAT drop trailing dots and spaces: "PIONEER." is PIONEER there.
	switch strings.ToLower(strings.TrimRight(name, ". ")) {
	case "pioneer", "engine library", "system volume information", "$recycle.bin", "recycler", "recycled", "lost+found", "lost.dir", "found.000":
		return true
	}
	return false
}

// browsablePath accepts "" (the drive itself) and a clean relative path without "." or ".." whose
// folders may be listed.
func browsablePath(rel string) bool {
	if rel == "" {
		return true
	}
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsRune(rel, 0) {
		return false
	}
	if rest, ok := strings.CutPrefix(rel+"/", engineMusicFolder+"/"); ok {
		rel = strings.TrimSuffix(rest, "/")
		if rel == "" {
			return true
		}
	}
	for _, name := range strings.Split(rel, "/") {
		if hiddenFolder(name) {
			return false
		}
	}
	return true
}

// listFolders reads the folder names of rel on the drive at driveDir. A symbolic link is never
// listed, and one in rel cannot lead out of the drive (os.Root).
func listFolders(driveDir, rel string) (folderListResponse, error) {
	out := folderListResponse{Folder: rel, Folders: []string{}}
	root, err := os.OpenRoot(driveDir)
	if err != nil {
		return out, errDriveGone
	}
	defer root.Close()
	name := rel
	if name == "" {
		name = "."
	}
	// Stat first: opening a FIFO of that name would block.
	if st, err := root.Stat(name); err != nil || !st.IsDir() {
		return out, errFolderGone
	}
	dir, err := root.Open(name)
	if err != nil {
		return out, errFolderGone
	}
	defer dir.Close()
	start, scanned := time.Now(), 0
	for {
		entries, err := dir.ReadDir(256)
		for _, e := range entries {
			// A name that is not UTF-8 cannot travel to the page and back.
			if !e.IsDir() || hiddenFolder(e.Name()) || !utf8.ValidString(e.Name()) {
				continue
			}
			out.Folders = append(out.Folders, e.Name())
		}
		scanned += len(entries)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, errDriveGone // the drive was pulled, or cannot be read any more
		}
		if scanned >= folderScanMax || len(out.Folders) > folderListMax || time.Since(start) > folderScanTime {
			out.More = true
			break
		}
	}
	if rel == "" {
		if st, err := root.Stat(engineMusicFolder); err == nil && st.IsDir() {
			out.Folders = append(out.Folders, engineMusicFolder)
		}
	}
	sortFolders(&out)
	return out, nil
}

func sortFolders(out *folderListResponse) {
	slices.SortFunc(out.Folders, func(a, b string) int {
		if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	if len(out.Folders) > folderListMax {
		out.Folders, out.More = out.Folders[:folderListMax], true
	}
}

// handleTraktorFolders answers ?drive=<name>[&folder=<path on the drive>], or ?source=nas[&folder=]
// for the folders of the NAS tracks the import can read.
func (s *Server) handleTraktorFolders(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rel := q.Get("folder")
	if q.Get("source") == traktorNASSource {
		respond(w, s.nasFolders(rel))
		return
	}
	drive := q.Get("drive")
	driveDir, err := validateDrive(s.mediaRoot(), drive)
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	mount := queryMount(q)
	if _, err := s.guardMount(r.Context(), driveDir, mount); err != nil {
		refuseChangedDrive(w)
		return
	}
	if !browsablePath(rel) {
		fail(w, http.StatusBadRequest, errors.New("the folder is not on this drive"))
		return
	}
	// The list the page's drive menu comes from: an empty directory a pulled drive left behind is
	// not in it on a deck, and a link is never in it.
	here := func() bool {
		return slices.ContainsFunc(s.dropDrives(), func(d dropDrive) bool { return d.Name == drive })
	}
	if !here() {
		fail(w, http.StatusNotFound, errDriveGone)
		return
	}
	out, err := listFolders(driveDir, rel)
	if mount != nil && s.mountOf(driveDir) != *mount {
		refuseChangedDrive(w)
		return
	}
	if !here() {
		err = errDriveGone
	}
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	respond(w, out)
}

// nasFolders are the folders below rel on the NAS that hold, at any depth, an MP3 the deck has
// seen there: exactly what the import can read. Nothing is asked of the server.
func (s *Server) nasFolders(rel string) folderListResponse {
	rel = strings.Trim(rel, "/")
	out := folderListResponse{Folder: rel, Folders: []string{}}
	seen := map[string]bool{}
	for _, t := range s.traktorNASRemotes(rel) {
		rest := strings.TrimPrefix(t.Name, "/")
		if rel != "" {
			rest = strings.TrimPrefix(rest, rel+"/")
		}
		name, _, deeper := strings.Cut(rest, "/")
		if !deeper || name == "" || seen[name] || hiddenFolder(name) {
			continue
		}
		seen[name] = true
		out.Folders = append(out.Folders, name)
	}
	sortFolders(&out)
	return out
}
