package webui

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Delete Stems for streamed songs (#545, discussion 554). A streamed song's Stems belong to the copy of the song that Engine imported
// (stemsImportFile), a file with a library row of its own. So the deck asks here which row that is, lets Engine remove its Stems as it
// does for every song, and stream-sync then forgets the copy as the song's. The copy itself stays: Engine removes a library row only from
// a list on the screen, and what the DJ set on that row (cues, loops) stays with it for the next time Stems are made.

// streamedCopy is the file of the copy that holds the Stems of the song a streamed row stands for, "" when there is none. deck: the uri
// is what a deck holds, for which a list opened after the load changes nothing.
func (g *tidalGateway) streamedCopy(uri string, deck bool) string {
	if plain, err := url.PathUnescape(uri); err == nil {
		uri = plain
	}
	if id, ok := gatewayTrackID(uri); ok {
		var ref trackRef
		var own bool
		if deck {
			_, ref, own = g.loadedRow(uri)
		} else {
			ref, own = g.ownRow(id)
		}
		if own {
			if id < idFirst && g.hasRealAuth() {
				rows := g.libraryRows(context.Background(), id)
				if slices.ContainsFunc(rows, func(row providers.Track) bool {
					return !alike(ref.track, row) || !sameLength(ref.track, row)
				}) {
					return ""
				}
			}
			return g.s.stemmedPathAt(ref.track, ref.gen)
		}
	}
	// No row of the gateway's: a track of Engine's own services (#513).
	if id, ok := officialTrackID(uri); ok {
		return g.s.stemmedPath(providers.Track{Provider: officialProvider, ID: id})
	}
	return ""
}

// stemsStreamed serves GET /v1/enginex/stems/streamed?uri=<row>&deck=<uri>...: the library row of the copy with the Stems of the
// streamed row's song, and whether one of the decks holds that song. 404: this song has no Stems on this unit.
func (g *tidalGateway) stemsStreamed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := g.streamedCopy(q.Get("uri"), false)
	if p == "" {
		http.NotFound(w, r)
		return
	}
	lib := engineLibrary(p, shadowDataRoot, g.s.mediaRoot())
	row, err := libraryRow(r.Context(), lib, p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fail(w, http.StatusServiceUnavailable, err) // Engine holds its library: not "no Stems"
		return
	}
	if row.TrackID == 0 || !row.Stems {
		http.NotFound(w, r)
		return
	}
	onDeck := slices.ContainsFunc(q["deck"], func(d string) bool { return d != "" && g.streamedCopy(d, true) == p })
	// The file is for a library above Engine's 32nd, which the deck cannot ask for by the song's number alone.
	respond(w, map[string]any{"trackId": row.TrackID, "uuid": row.UUID, "onDeck": onDeck, "file": p})
}

// sameCopy tells whether two names are one file: the library and the Stems lists can spell it differently.
func sameCopy(a, b string) bool {
	if norm.NFC.String(filepath.Clean(a)) == norm.NFC.String(filepath.Clean(b)) {
		return true
	}
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// forgetStemmed takes the copy p out of every service's Stems list once its Stems are deleted: the list would show the song as "Stems not
// ready" for good. A copy that still has Stems, and one whose library cannot be read just now, stays. Making Stems of the song again adds
// it back and finds the same copy.
func (s *Server) forgetStemmed(ctx context.Context, p string) {
	lib := engineLibrary(p, shadowDataRoot, s.mediaRoot())
	row, err := libraryRow(ctx, lib, p)
	// Engine has just removed the Stems and may still hold its library; nobody asks a second time.
	for try := 1; err != nil && !errors.Is(err, os.ErrNotExist) && try < 5; try++ {
		time.Sleep(200 * time.Millisecond)
		row, err = libraryRow(ctx, lib, p)
	}
	if err != nil {
		log.Printf("webui: deleted Stems stay in their Stems list, the library cannot be read (%T)", err)
		return
	}
	if row.TrackID == 0 || row.Stems {
		return
	}
	s.stemsMu.Lock()
	defer s.stemsMu.Unlock()
	all, err := s.readStemmed() // never rewrite the file from a partial read
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("webui: deleted Stems stay in their Stems list, the lists cannot be read (%T)", err)
		}
		return
	}
	canonical := func(path string) string { return norm.NFC.String(filepath.Clean(path)) }
	exact := canonical(p)
	hasExact := false
	for _, list := range all {
		for _, e := range list {
			if canonical(e.Path) == exact {
				hasExact = true
				break
			}
		}
		if hasExact {
			break
		}
	}
	gone := []string{}
	for scope, list := range all {
		kept := slices.DeleteFunc(slices.Clone(list), func(e stemmedTrack) bool {
			if hasExact {
				return canonical(e.Path) == exact
			}
			return sameCopy(e.Path, p)
		})
		if len(kept) != len(list) {
			all[scope] = kept
			gone = append(gone, scope+":"+strconv.Itoa(len(list)-len(kept)))
		}
	}
	if len(gone) == 0 {
		return
	}
	if err := saveState(s.stemsFile(), stripStemsAuth(all)); err != nil {
		log.Printf("webui: deleted Stems stay in their Stems list, not saved (%T)", err)
		return
	}
	slices.Sort(gone)
	log.Printf("webui: Stems deleted, taken off the Stems lists %s", strings.Join(gone, " "))
}
