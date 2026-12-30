package webui

// A deck names a local track "net://<unit>/<volume>/<path>", sometimes with a TrackUri too, and
// numbers it with a TrackId that counts in one library only. An edit must reach the row that is
// that file: the same number, or the same file name elsewhere, is another song.

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// How well a deck's name fits a library row. The best fit must be the only one.
const (
	deckNoMatch  = iota
	deckByPath   // the volume's name is no mounted drive's: the path alone
	deckBySuffix // the drive's name with a " (n)" suffix
	deckExact    // the row's uri, or the drive's own name
)

type deckRow struct {
	id        int64
	path, uri string
}

// deckForms gives the deck's names as they came and URL-decoded. A name is tried as it came
// first: a file can have a "%41" of its own.
func deckForms(names ...string) (plain, decoded []string) {
	for _, raw := range names {
		raw = strings.TrimSpace(raw)
		if i := strings.Index(raw, "?databaseUuid="); i >= 0 {
			raw = raw[:i]
		}
		if raw == "" {
			continue
		}
		plain = append(plain, norm.NFC.String(raw))
		if d, err := url.PathUnescape(raw); err == nil && d != raw {
			decoded = append(decoded, norm.NFC.String(d))
		}
	}
	return plain, decoded
}

// volumePath splits a deck's name into the volume it states and the path below it.
func volumePath(name string) (volume, rel string, net, ok bool) {
	rest, net := strings.CutPrefix(name, "net://")
	if net {
		_, rest, ok = strings.Cut(rest, "/") // the unit's uuid
	} else {
		rest, ok = strings.CutPrefix(strings.TrimPrefix(name, "file://"), "/media/")
	}
	if ok {
		volume, rel, ok = strings.Cut(rest, "/")
	}
	return volume, rel, net, ok
}

// libraryRel is a Track.path as a path below its drive, "" when it leads outside.
func libraryRel(stored string) string {
	if stored == "" {
		return ""
	}
	rel := path.Join("Engine Library", filepath.ToSlash(stored))
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return norm.NFC.String(rel)
}

// namesDrive is how well the volume a deck states fits a mounted drive's name.
func namesDrive(volume, drive string) int {
	drive = norm.NFC.String(drive)
	switch i := strings.LastIndex(volume, " ("); {
	case volume == drive:
		return deckExact
	case i > 0 && strings.HasSuffix(volume, ")") && volume[:i] == drive:
		return deckBySuffix
	}
	return deckNoMatch
}

// deckFit is how well the deck's names fit the file rel of drive. Engine does not always name a
// volume by its mount's name: it can give an identifier, or "<product> (Internal)" for the
// deck's own library. Such a name fits by the path alone; the name of another mounted drive, or
// "(Unknown)" (/data), or a unit other than own (when known), fits nothing here.
func deckFit(drive, rel string, names, mounted []string, own string) int {
	best := deckNoMatch
	for _, name := range names {
		volume, p, net, ok := volumePath(name)
		if !ok || p != rel {
			continue
		}
		fit := namesDrive(volume, drive)
		if fit == deckNoMatch && net && volume != "(Unknown)" && (own == "" || netTrackHost(name) == own) &&
			!slices.ContainsFunc(mounted, func(other string) bool { return namesDrive(volume, other) != deckNoMatch }) {
			fit = deckByPath
		}
		best = max(best, fit)
	}
	return best
}

// readDeckRows reads the rows an edit could mean: row id when the deck gives one, else every row
// with a file name the deck's names end in.
func readDeckRows(ctx context.Context, driveDir string, id int64, names []string) ([]deckRow, error) {
	dbPath := filepath.Join(driveDir, "Engine Library", "Database2", "m.db")
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: dbPath}).String()+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var out []deckRow
	seen := map[int64]bool{}
	add := func(where string, arg any) error {
		rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(path,'') FROM Track WHERE `+where, arg)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r deckRow
			if err := rows.Scan(&r.id, &r.path); err != nil {
				return err
			}
			if !seen[r.id] {
				seen[r.id] = true
				out = append(out, r)
			}
		}
		return rows.Err()
	}
	if id > 0 {
		err = add(`id=?`, id)
	} else {
		for _, name := range names {
			base := name[strings.LastIndex(name, "/")+1:]
			if base == "" {
				continue
			}
			for _, spelled := range []string{base, norm.NFD.String(base)} {
				esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(spelled)
				if err = add(`'/'||path LIKE ? ESCAPE '\'`, "%/"+esc); err != nil {
					return nil, err
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	for i := range out {
		// A library without the column has no streamed rows.
		_ = db.QueryRowContext(ctx, `SELECT COALESCE(uri,'') FROM Track WHERE id=?`, out[i].id).Scan(&out[i].uri)
	}
	return out, nil
}

// statedDrive is the mounted drive a file path among the deck's names stands on.
func (s *Server) statedDrive(names ...string) string {
	plain, decoded := deckForms(names...)
	for _, name := range append(plain, decoded...) {
		volume, _, net, ok := volumePath(name)
		if !ok || net {
			continue
		}
		for _, entry := range s.mediaEntries() {
			if norm.NFC.String(entry) == volume {
				return entry
			}
		}
	}
	return ""
}

// alsoOnData reports another file of that path on /data, which has no mount under /media to
// compare with. The internal library's own mount of the same file is not another one.
func (s *Server) alsoOnData(drive, rel string) bool {
	root := shadowDataRoot
	if s.shadow != nil && s.shadow.dataRoot != "" {
		root = s.shadow.dataRoot
	}
	data, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || !data.Mode().IsRegular() {
		return false
	}
	here, err := os.Stat(filepath.Join(s.mediaRoot(), drive, filepath.FromSlash(rel)))
	return err != nil || !os.SameFile(data, here)
}

// deckSongFile is the file on this unit that a deck names, "" for a song of another unit's drive and for a name that fits two files.
func (s *Server) deckSongFile(net string) string {
	if own := s.ownLinkUUID(); own != "" && netTrackHost(net) != own {
		return ""
	}
	return lineKeepFile(net, shadowDataRoot, s.mediaRoot())
}

// driveOfDeckTrack finds the one drive and row that are the track a deck names.
func (s *Server) driveOfDeckTrack(ctx context.Context, trackID int64, trackURI, networkPath string) (string, string, int64, error) {
	plain, decoded := deckForms(networkPath, trackURI)
	type found struct {
		drive string
		row   deckRow
	}
	var rows []found
	mounted, own := s.mediaEntries(), s.ownLinkUUID()
	for _, entry := range mounted {
		dir, err := validateDrive(s.mediaRoot(), entry)
		if err != nil {
			continue
		}
		list, err := readDeckRows(ctx, dir, trackID, append(append([]string{}, plain...), decoded...))
		if err != nil {
			continue
		}
		for _, r := range list {
			rows = append(rows, found{entry, r})
		}
	}
	for _, names := range [][]string{plain, decoded} {
		best, hits := deckNoMatch, []found(nil)
		for _, f := range rows {
			fit := deckNoMatch
			if f.row.uri != "" && f.row.uri == trackURI {
				fit = deckExact
			} else if rel := libraryRel(f.row.path); rel != "" {
				fit = deckFit(f.drive, rel, names, mounted, own)
				if fit == deckByPath && s.alsoOnData(f.drive, rel) {
					fit = deckNoMatch
				}
			}
			if fit > best {
				best, hits = fit, nil
			}
			if fit == best && fit != deckNoMatch {
				hits = append(hits, f)
			}
		}
		if len(hits) == 1 {
			return filepath.Join(s.mediaRoot(), hits[0].drive), hits[0].drive, hits[0].row.id, nil
		}
		if len(hits) > 1 {
			return "", "", 0, errors.New("track identity matches multiple drives")
		}
	}
	return "", "", 0, errors.New("track drive not found")
}

// findTrackID finds the row of one drive's library that the deck's names mean: the file at the
// stated path, or, for a name that states none, the only file of that name.
func findTrackID(ctx context.Context, driveDir, trackURI, networkPath string) (int64, error) {
	plain, decoded := deckForms(trackURI, networkPath)
	rows, err := readDeckRows(ctx, driveDir, 0, append(append([]string{}, plain...), decoded...))
	if err != nil {
		return 0, err
	}
	only := func(match func(rel string) bool) (id int64, n int) {
		for _, r := range rows {
			if rel := libraryRel(r.path); rel != "" && match(rel) {
				id, n = r.id, n+1
			}
		}
		return id, n
	}
	stated := false
	for _, names := range [][]string{plain, decoded} {
		var rels []string
		for _, name := range names {
			if _, rel, _, ok := volumePath(name); ok {
				rels = append(rels, rel)
				stated = true
			}
		}
		// The path itself first, then a row that keeps it below another folder.
		for _, match := range []func(string, string) bool{
			func(row, named string) bool { return row == named },
			func(row, named string) bool { return strings.HasSuffix(row, "/"+named) },
		} {
			id, n := only(func(rel string) bool {
				for _, named := range rels {
					if match(rel, named) {
						return true
					}
				}
				return false
			})
			if n == 1 {
				return id, nil
			}
			if n > 1 {
				return 0, errors.New("track identity matches several rows")
			}
		}
	}
	if !stated {
		if id, n := only(func(string) bool { return true }); n == 1 {
			return id, nil
		}
	}
	return 0, errors.New("track identity not found in Engine library")
}
