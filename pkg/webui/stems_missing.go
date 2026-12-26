package webui

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// Songs without Stems (#549). The Stems Manager lists Stems files, so a song that has none could not be found there. This list is
// asked for only when the DJ chooses it: the songs of every library, with the identity token a request must send back, and the same
// reasons for a row that is not actionable. The requests for them (stemsActionRender) go the way of a Recalculate without its removal.

const (
	// maxStemsMissing is how many songs one answer carries; it says how many there are. More rows than that are no use on a page, and
	// each row's audio file is looked at on the drive; Engine needs a night for that many.
	maxStemsMissing = 500
	// stemsFirstsAtOnce is how many of the waiting songs are checked for one that is handed over.
	stemsFirstsAtOnce = 100
)

// scanMissingStems lists the songs without Stems: all that match, at most limit of them, or, when want is not nil, only the wanted
// ones (one that has Stems by now is among them, as has_stems). unread are the libraries that could not be read.
func (s *Server) scanMissingStems(ctx context.Context, want stemsWanted, drive string, match func(stems.TrackMeta) bool, limit int) (all []stems.StemFileInfo, libs []stemsLibrary, total int, unread []stemsLibrary) {
	libs = s.stemsLibraries()
	libUUIDs := map[string][]int{}
	for li, lib := range libs {
		u := stems.ReadLibraryUUID(ctx, lib.LibRoot)
		if u != "" {
			libUUIDs[u] = append(libUUIDs[u], li)
		} else if want != nil && !stems.LibraryDatabaseLinked(lib.LibRoot) {
			if _, err := os.Lstat(filepath.Join(lib.LibRoot, "Database2", "m.db")); err == nil {
				unread = append(unread, lib) // whose songs these are cannot be told now
			}
		}
		if drive != "" && lib.DriveName != drive || want != nil && len(want[u]) == 0 {
			continue
		}
		rows, n, err := stems.TracksWithoutStems(ctx, stems.ScanOptions{LibraryRoot: lib.LibRoot, DriveName: lib.DriveName, DriveKind: lib.DriveKind, DriveRoot: lib.DriveRoot,
			Progress: s.stemsMgr.look.part(lib.DriveName, stemsLookListed*float64(li)/float64(len(libs)), stemsLookListed*float64(li+1)/float64(len(libs)))},
			stems.MissingQuery{Only: want[u], Match: match, Limit: limit})
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("stems manager: songs without Stems of %s: %v", lib.DriveName, err)
			}
			unread = append(unread, lib)
			continue
		}
		all, total = append(all, rows...), total+n
	}
	blockTwinLibraries(all, libUUIDs)
	sortStemRows(all)
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, libs, total, unread
}

// stemsMissingGet answers GET /api/stems/missing?drive=&q=: {files, total, limit, drives, unread}.
func (s *Server) stemsMissingGet(w http.ResponseWriter, r *http.Request) {
	defer s.stemsMgr.look.begin()()
	search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	var match func(stems.TrackMeta) bool
	if search != "" {
		match = func(t stems.TrackMeta) bool {
			return strings.Contains(strings.ToLower(t.Title+" "+t.Artist+" "+t.Album+" "+t.TrackPath), search)
		}
	}
	files, libs, total, unread := s.scanMissingStems(r.Context(), nil, strings.TrimSpace(r.URL.Query().Get("drive")), match, maxStemsMissing)
	blockReadOnlyStems(files, libs)
	s.stampStemRows(files, libs)
	names := func(libs []stemsLibrary) []string {
		out := []string{}
		for _, lib := range libs {
			if !slices.Contains(out, lib.DriveName) {
				out = append(out, lib.DriveName)
			}
		}
		return out
	}
	if files == nil {
		files = []stems.StemFileInfo{}
	}
	respond(w, map[string]any{"files": files, "total": total, "limit": maxStemsMissing, "drives": names(libs), "unread": names(unread)})
}

// stemsActionableFor is stemsActionable for the tracks of a request with this action: those with Stems, or the ones without. Two songs
// of one origin share their Stems; that keeps a Recalculate away from both, but their first Stems take nothing from either.
func (s *Server) stemsActionableFor(ctx context.Context, action string, want stemsWanted) stemsScan {
	if action != stemsActionRender {
		return s.stemsActionable(ctx, want)
	}
	all, libs, _, unread := s.scanMissingStems(ctx, want, "", nil, 0)
	blockReadOnlyStems(all, libs)
	pins := s.stampStemRows(all, libs)
	sc := stemsScan{known: map[string]stems.StemFileInfo{}, pins: map[string]stemsPin{}, all: all, libs: libs, unread: unread}
	for _, f := range all {
		if p, ok := pins[stemsRowKey(f)]; ok && f.Renderable && f.Token != "" {
			key := stemsKey(f.LibraryUUID, f.TrackID)
			sc.known[key], sc.pins[key] = f, p
		}
	}
	return sc
}

// hasStems reports whether the track was looked up as one without Stems and has them.
func (sc stemsScan) hasStems(uuid string, id int64) bool {
	return slices.ContainsFunc(sc.all, func(f stems.StemFileInfo) bool {
		return f.BlockedReason == stems.BlockedHasStems && f.TrackID == id && strings.EqualFold(f.LibraryUUID, strings.TrimSpace(uuid))
	})
}

// making reports whether the deck has the very Stems file of this request in Engine's queue already, for another song of the same
// origin or from the request before. The caller holds st.mu.
func (st *stemsManagerState) making(q stemsRequest) bool {
	return q.Pin != nil && slices.ContainsFunc(st.waiting, func(w stemsWaiting) bool {
		return w.until.IsZero() && filepath.Clean(w.lib) == q.Pin.LibraryRoot && w.name == q.outputName
	})
}

// unreadFor reports whether the library of the request could not be read.
func (sc stemsScan) unreadFor(q stemsRequest) bool {
	return q.Pin != nil && slices.ContainsFunc(sc.unread, func(lib stemsLibrary) bool { return filepath.Clean(lib.LibRoot) == q.Pin.LibraryRoot })
}
