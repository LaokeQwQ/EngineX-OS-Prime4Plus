package webui

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// Keeping a deck's track across its channel's LINE switch (PRIME 4 / PRIME 4+).
//
// Stock Engine unloads a deck the moment its channel's hardware source switch asks
// for LINE (/Engine/Mixer/Channel<N>/RequestLineIn = 1). The pack remembers the
// deck's TrackNetworkPath and position at the switch, and asks here which file on
// this unit that name is, once at the switch and once when the switch comes back.
// Engine's own load action takes a file:// URL only, not Engine's net:// name.
// The pack loads the file again only when both answers name the same file with the
// same size and time; a 404 (the file or its drive is gone) leaves the deck empty.
//
// Engine names a local track "net://<unit>/<volume>/<path>", where <volume> can be
// the drive's mount name or Engine's identifier of the volume. The volume's own
// directory is tried first, then the path below every drive and below /data: the
// answer must be one file, because a path found on two drives does not say which
// one the deck had.

// lineKeepFile returns the one regular audio file behind np on this unit, "" when
// there is none or more than one. Engine's inMusicTempFiles copies never count.
func lineKeepFile(np, dataRoot, mediaRoot string) string {
	rest, ok := strings.CutPrefix(np, "net://")
	if !ok || strings.ContainsRune(np, 0) {
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return ""
	}
	rel, ok := prolink.SafeRel(parts[2])
	if !ok || rel == "." || strings.Contains(parts[1], "..") || strings.ContainsAny(parts[1], `/\`) {
		return ""
	}
	temp := filepath.Join(dataRoot, "inMusicTempFiles") + string(filepath.Separator)
	usable := func(f string) bool { return !strings.HasPrefix(f, temp) && regularAudioFile(f) }
	if f := netPathFile(np, dataRoot, mediaRoot); f != "" && usable(f) {
		return f
	}
	var found []string
	add := func(f string) {
		if usable(f) {
			for _, g := range found {
				if sameFile(f, g) {
					return
				}
			}
			found = append(found, f)
		}
	}
	entries, _ := os.ReadDir(mediaRoot)
	for _, entry := range entries {
		if entry.IsDir() {
			add(filepath.Join(mediaRoot, entry.Name(), rel))
		}
	}
	add(filepath.Join(dataRoot, rel))
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

func sameFile(a, b string) bool {
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

type lineKeepAnswer struct {
	Path string `json:"path"`
	Key  string `json:"key"` // size and modification time: a different file under the same name is not the deck's track
}

// serveLineKeep answers GET /v1/enginex/line-keep?net=<TrackNetworkPath> on loopback.
func (s *Server) serveLineKeep(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isLoopbackRequest(r) {
		fail(w, http.StatusForbidden, errors.New("forbidden"))
		return
	}
	np := strings.TrimSpace(r.URL.Query().Get("net"))
	if !strings.HasPrefix(np, "net://") || len(np) > 4096 {
		fail(w, http.StatusUnprocessableEntity, errors.New("net must be a net:// track name"))
		return
	}
	dataRoot, mediaRoot := shadowDataRoot, s.mediaRoot()
	if s.shadow != nil {
		if s.shadow.dataRoot != "" {
			dataRoot = s.shadow.dataRoot
		}
		if s.cfg.MediaRoot == "" && s.shadow.mediaRoot != "" {
			mediaRoot = s.shadow.mediaRoot
		}
	}
	f := lineKeepFile(np, dataRoot, mediaRoot)
	if unesc, err := url.PathUnescape(np); f == "" && err == nil && unesc != np {
		f = lineKeepFile(unesc, dataRoot, mediaRoot) // Engine names some files URL-escaped
	}
	st, err := os.Stat(f)
	if f == "" || err != nil {
		fail(w, http.StatusNotFound, errors.New("track not found"))
		return
	}
	respond(w, lineKeepAnswer{Path: f, Key: fmt.Sprintf("%d-%d", st.Size(), st.ModTime().UnixNano())})
}
