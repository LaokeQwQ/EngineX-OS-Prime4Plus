package analyzer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// PlaylistTrack is one entry of an Engine playlist, as one-click playlist Analyze needs it.
type PlaylistTrack struct {
	ID         int64  // Local Track.id for resolved members; original ID for unresolved ones.
	EnginePath string // Track.path, relative to the Engine Library folder
	// File is the absolute audio file on this volume. Empty for rows the job cannot reach:
	// foreign or missing track rows and non-local paths (e.g. streaming).
	File string
	// Analyzed includes imported analyses and protected grids.
	Analyzed bool
}

// PlaylistTracks lists the tracks of the playlist titled title, in playlist order. The title is
// matched as a whole, ignoring letter case in every script (Unicode case folding), and is never read as a number: a playlist named "128"
// is found by "128" and by nothing else, whatever playlist ids exist. A title that no playlist or
// several playlists carry is an error rather than a guess; PlaylistTracksByID addresses one
// playlist exactly.
func (l *Library) PlaylistTracks(ctx context.Context, title string) ([]PlaylistTrack, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("library: closed")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errors.New("library: playlist is required")
	}
	// SQLite's NOCASE folds ASCII only, so the comparison is made here with Unicode case folding
	// ("Über" is found by "über"). A library has a few hundred playlists at most.
	rows, err := l.db.QueryContext(ctx, `SELECT id, title FROM Playlist`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		var stored sql.NullString
		if err := rows.Scan(&id, &stored); err != nil {
			rows.Close()
			return nil, err
		}
		if stored.Valid && strings.EqualFold(stored.String, title) {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	switch len(ids) {
	case 0:
		return nil, fmt.Errorf("library: no playlist named %q (to pick a playlist by its id, send playlist_id)", title)
	case 1:
		return l.playlistTracks(ctx, ids[0])
	}
	return nil, fmt.Errorf("library: %d playlists are named %q; send playlist_id to pick one", len(ids), title)
}

// PlaylistTracksByPath resolves Engine's selected breadcrumb, excluding the
// device root. Titles may contain slashes and may repeat in different folders.
// Read one hierarchy snapshot and never fall back to a same-named sibling.
func (l *Library) PlaylistTracksByPath(ctx context.Context, path []string) ([]PlaylistTrack, error) {
	if len(path) == 0 {
		return nil, errors.New("library: empty playlist path")
	}
	rows, err := l.db.QueryContext(ctx, "SELECT id, COALESCE(parentListId,0), title FROM Playlist WHERE title IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type child struct {
		parent int64
		name   string
	}
	ids := make(map[child]int64)
	for rows.Next() {
		var key child
		var id int64
		if err := rows.Scan(&id, &key.parent, &key.name); err != nil {
			return nil, err
		}
		if _, duplicate := ids[key]; duplicate {
			id = 0
		}
		ids[key] = id
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var id int64
	for _, name := range path {
		id = ids[child{id, name}]
		if id <= 0 {
			return nil, errors.New("library: playlist path missing or ambiguous")
		}
	}
	return l.playlistTracks(ctx, id)
}

// PlaylistTracksByID lists the tracks of the playlist with this id, in playlist order.
func (l *Library) PlaylistTracksByID(ctx context.Context, id int64) ([]PlaylistTrack, error) {
	if l == nil || l.db == nil {
		return nil, errors.New("library: closed")
	}
	var listID int64
	err := l.db.QueryRowContext(ctx, `SELECT id FROM Playlist WHERE id=?`, id).Scan(&listID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("library: no playlist with id %d", id)
	}
	if err != nil {
		return nil, err
	}
	return l.playlistTracks(ctx, listID)
}

func (l *Library) playlistTracks(ctx context.Context, listID int64) ([]PlaylistTrack, error) {
	// An Engine Desktop export can retain the source UUID and track number in
	// PlaylistEntity. Resolve that pair to the copy on this drive, never just
	// its numeric ID. Keep ambiguous or missing copies unresolved.
	rows, err := l.db.QueryContext(ctx, `SELECT e.id,COALESCE(e.nextEntityId,0),COALESCE(t.id,e.trackId,0),COALESCE(t.path,''),`+protectedTrackSQL+`
 FROM PlaylistEntity e
 LEFT JOIN (SELECT NULLIF(trim(uuid, ' ' || char(9,10,11,12,13)), '') AS uuid FROM Information LIMIT 1) lib ON 1
 LEFT JOIN Track t ON e.trackId>0 AND lib.uuid IS NOT NULL AND t.id=CASE
    WHEN e.databaseUuid=lib.uuid OR trim(COALESCE(e.databaseUuid,''), ' ' || char(9,10,11,12,13))='' THEN e.trackId
    ELSE (SELECT min(src.id) FROM Track src
          WHERE src.originDatabaseUuid=e.databaseUuid AND src.originTrackId=e.trackId AND src.id>0
          HAVING count(*)=1)
 END
 WHERE e.listId=? ORDER BY e.id`, listID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Read all entities before walking links. A missing/foreign entity can still
	// be the only link between two playable tracks.
	type member struct {
		id, next          int64
		track             PlaylistTrack
		incoming, visited bool
	}
	var members []member
	index := make(map[int64]int)
	for rows.Next() {
		var e member
		t := &e.track
		if err := rows.Scan(&e.id, &e.next, &t.ID, &t.EnginePath, &t.Analyzed); err != nil {
			return nil, err
		}
		t.File = playlistFile(l.root, t.EnginePath)
		index[e.id] = len(members)
		members = append(members, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range members {
		if n, ok := index[members[i].next]; ok && members[i].next != 0 {
			members[n].incoming = true
		}
	}
	var out []PlaylistTrack
	seenTracks := make(map[int64]bool)
	walk := func(i int) {
		for !members[i].visited {
			e := &members[i]
			e.visited = true
			// Dedupe playable rows at their first position in chain order. A
			// foreign member with the same number is a separate, unreachable row.
			if e.track.File == "" || !seenTracks[e.track.ID] {
				out = append(out, e.track)
				if e.track.File != "" {
					seenTracks[e.track.ID] = true
				}
			}
			next, ok := index[e.next]
			if e.next == 0 || !ok {
				return
			}
			i = next
		}
	}
	// SQL orders by entity id for deterministic recovery of multiple heads or
	// cycles (like prolink's enginePlaylistOrder), not as the playback order.
	for i := range members {
		if !members[i].incoming {
			walk(i)
		}
	}
	for i := range members {
		walk(i)
	}
	return out, nil
}

// Only local audio outside Engine Library is eligible. Keep the stored spelling
// for the row check; never redirect an escaped path to another volume.
func playlistFile(root, stored string) string {
	p := strings.ReplaceAll(stored, "\\", "/")
	if strings.Contains(p, "://") || !IsAudioExt(p) {
		return ""
	}
	switch {
	case filepath.IsAbs(p):
		p = filepath.Clean(p)
	case strings.HasPrefix(p, "../"):
		p = filepath.Join(root, "Engine Library", p)
	default:
		p = filepath.Join(root, p)
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) || strings.EqualFold(strings.SplitN(rel, "/", 2)[0], "Engine Library") {
		return ""
	}
	return p
}

// TrackAnalysisState reports whether the library holds an analysis of the track, and the track's length
// in seconds (0 when unknown). Engine stores an analysis over its own connection; every call reads anew.
func (l *Library) TrackAnalysisState(ctx context.Context, id int64) (analyzed bool, seconds int, err error) {
	if l == nil || l.db == nil {
		return false, 0, errors.New("library: closed")
	}
	err = l.db.QueryRowContext(ctx, `SELECT COALESCE(isAnalyzed,0),COALESCE(length,0) FROM Track WHERE id=?`, id).Scan(&analyzed, &seconds)
	return analyzed, seconds, err
}
