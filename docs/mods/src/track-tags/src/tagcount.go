package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"track-tags/web"
)

// 0.49.0: the Tags window in Engine's search shows how many songs are left with each tag. Counted the way Engine
// searches: every word has to be somewhere in the fields it looks in, part of a word counts too, capitals don't matter.
// The words come from m.db as it is on the stick, so a change that still waits isn't counted, as Engine doesn't find it.

type countAsk struct {
	Words  []string   `json:"words"`  // what is in the search field already: the ticked tags and typed words
	Fields []string   `json:"fields"` // the fields Engine looks in ("song", "artist", "comment" ...), and those of the tags
	All    bool       `json:"all"`    // Engine's Search All
	Tags   [][]string `json:"tags"`   // each tag's words
	List   string     `json:"list"`   // the playlist Engine searches in, "" for all songs
}

type countHits struct {
	Hits int   `json:"hits"` // songs with all of Words
	Tags []int `json:"tags"` // ... and each tag's words
}

// The text of one song in the fields that are on. "\n" between them: no search word has one.
func countText(t *idxTrack, on map[string]bool, all bool) string {
	var b strings.Builder
	add := func(field, s string) {
		if s != "" && (all || on[field]) {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	add("song", t.title)
	add("artist", t.artist)
	add("comment", t.comment)
	add("genre", t.genre)
	add("label", t.label)
	return strings.ToLower(b.String())
}

func hasWords(s string, ws []string) bool {
	for _, w := range ws {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

func lowerWords(ws []string) []string {
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// countLists: the songs of the drive's playlists with this name. Where a playlist has others in it, once without and once
// with their songs. The last answer is kept: it is good for as long as the drive's index is the same.
func countLists(lib *idxLibrary, dbPath, name string) []map[int64]bool {
	countListMu.Lock()
	defer countListMu.Unlock()
	if countListLib == lib && countListName == name {
		return countListIDs
	}
	countListLib, countListName, countListIDs = lib, name, nil
	db, err := openSQLiteRO(dbPath)
	if err != nil {
		return nil
	}
	defer db.Close()
	root, cols, err := db.table("Playlist")
	title, ok := cols["title"]
	parent, ok2 := cols["parentlistid"]
	if err != nil || !ok || !ok2 {
		return nil
	}
	kids := map[int64][]int64{}
	var ids []int64
	at := func(c []any, i int) int64 {
		if i < 0 || i >= len(c) {
			return 0
		}
		v, _ := c[i].(int64)
		return v
	}
	if db.scanTable(root, func(id int64, rec []byte) error {
		c, err := db.columns(rec)
		if err != nil || title >= len(c) {
			return nil
		}
		if t, _ := c[title].(string); strings.TrimSpace(t) == strings.TrimSpace(name) {
			ids = append(ids, id)
		}
		p := at(c, parent)
		kids[p] = append(kids[p], id)
		return nil
	}) != nil || len(ids) == 0 || len(ids) > 8 {
		return nil
	}
	// which answers a list's songs belong to
	in := map[int64][]int{}
	var out []map[int64]bool
	for _, id := range ids {
		in[id] = append(in[id], len(out))
		out = append(out, map[int64]bool{})
		if len(kids[id]) == 0 {
			continue
		}
		seen := map[int64]bool{}
		for todo := []int64{id}; len(todo) > 0; todo = todo[1:] {
			if k := todo[0]; !seen[k] {
				seen[k] = true
				in[k] = append(in[k], len(out))
				todo = append(todo, kids[k]...)
			}
		}
		out = append(out, map[int64]bool{})
	}
	root, cols, err = db.table("PlaylistEntity")
	list, ok := cols["listid"]
	track, ok2 := cols["trackid"]
	uuid, hasUUID := cols["databaseuuid"]
	if err != nil || !ok || !ok2 {
		return nil
	}
	// A playlist names a song by its number in this library, or by the library it came from and its number there.
	type song struct {
		lib string
		id  int64
	}
	from := map[song][]int{}
	if db.scanTable(root, func(_ int64, rec []byte) error {
		c, err := db.columns(rec)
		if err != nil {
			return nil
		}
		s := song{id: at(c, track)}
		if hasUUID && uuid >= 0 && uuid < len(c) {
			s.lib, _ = c[uuid].(string)
		}
		own := s.lib == "" || s.lib == lib.uuid
		for _, i := range in[at(c, list)] {
			if own {
				out[i][s.id] = true
			} else {
				from[s] = append(from[s], i)
			}
		}
		return nil
	}) != nil {
		return nil
	}
	if len(from) > 0 {
		for id, t := range lib.info {
			if t.origin == 0 {
				continue
			}
			for _, i := range from[song{lib.origins[t.origin], int64(t.originID)}] {
				out[i][id] = true
			}
		}
	}
	countListIDs = out
	return out
}

var (
	countListMu   sync.Mutex
	countListLib  *idxLibrary
	countListName string
	countListIDs  []map[int64]bool
)

// countIn counts the songs of info, only those in ids when it isn't nil.
func countIn(info map[int64]idxTrack, ids map[int64]bool, q *countAsk) countHits {
	on := map[string]bool{}
	for _, f := range q.Fields {
		on[f] = true
	}
	words, out := lowerWords(q.Words), countHits{Tags: make([]int, len(q.Tags))}
	tags := make([][]string, len(q.Tags))
	for i, t := range q.Tags {
		tags[i] = lowerWords(t)
	}
	for id, t := range info {
		if ids != nil && !ids[id] {
			continue
		}
		s := countText(&t, on, q.All)
		if !hasWords(s, words) {
			continue
		}
		out.Hits++
		for i := range tags {
			if hasWords(s, tags[i]) {
				out.Tags[i]++
			}
		}
	}
	return out
}

// countDrives: the drives with an Engine library.
func countDrives() []string {
	ds, _ := os.ReadDir(mediaRoot())
	var out []string
	for _, d := range ds {
		if _, err := os.Stat(idxDBPath(filepath.Join(mediaRoot(), d.Name()))); err == nil {
			out = append(out, d.Name())
		}
	}
	sort.Strings(out)
	return out
}

func countRoutes(mux *web.Mux, guard func(web.Handler) web.Handler) {
	mux.Handle("POST /deck/tagcount", guard(func(w *web.Writer, r *web.Request) {
		var q countAsk
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&q); err != nil || len(q.Tags) > 500 {
			reply(w, 400, map[string]string{"error": "expected JSON {words, fields, all, tags}"})
			return
		}
		by := map[string][]countHits{} // more than one: playlists with the same name, or with others in them
		for _, d := range countDrives() {
			var lib *idxLibrary
			dir := filepath.Join(mediaRoot(), d)
			// Only the library itself is taken under the lock: its songs don't change, a newer one is a new one.
			if idxWith(dir, false, func(l *idxLibrary) { lib = l }) != nil {
				continue
			}
			if q.List == "" {
				by[d] = []countHits{countIn(lib.info, nil, &q)}
				continue
			}
			for _, ids := range countLists(lib, idxDBPath(dir), q.List) {
				by[d] = append(by[d], countIn(lib.info, ids, &q))
			}
		}
		reply(w, 200, map[string]any{"drives": by})
	}))
}
