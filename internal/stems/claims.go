package stems

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The databases of a library that list songs: the library itself, and the streaming database beside it. History (hm.db) also
// names songs by their origin, but no Stems are played through it: a real 5.4.0 Engine that loads a History row whose song
// left m.db adds the song to m.db under a new number and does not open the old number's file.
var libraryTrackDBs = []string{"m.db", "stm.db"}

// StemName is the track a Stems file is named after: "<id> <uuid>.stems".
type StemName struct {
	ID   int64
	UUID string // lower-cased
}

// LibraryClaims says which of the wanted names a track of the library at libRoot may mean, and whether its m.db lists any
// song at all. It reads widely on purpose, because it answers for a deletion (#538): a row claims a name when its own
// number or its origin number is the name's, and the name's UUID is that of one of the library's databases or the row's
// origin. An error means the library cannot tell: a database that is there and cannot be read in full, is a link, or has a
// write not finished.
func LibraryClaims(ctx context.Context, libRoot string, want []StemName) (map[StemName]bool, bool, error) {
	if LibraryDatabaseLinked(libRoot) {
		return nil, false, errors.New("library database is a link")
	}
	claimed := map[StemName]bool{}
	songs := false
	var uuids []string
	type row struct {
		id, originID int64
		originUUID   string
	}
	var rows []row
	var ids []int64
	for _, n := range want {
		if !slices.Contains(ids, n.ID) {
			ids = append(ids, n.ID)
		}
	}
	for _, name := range libraryTrackDBs {
		p := filepath.Join(libRoot, "Database2", name)
		if fi, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, false, err
		} else if !fi.Mode().IsRegular() {
			return nil, false, fmt.Errorf("%s is not a file", name)
		}
		if fi, err := os.Lstat(p + "-journal"); err == nil && fi.Size() > 0 {
			return nil, false, fmt.Errorf("%s has a write not finished", name)
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, false, err
		}
		if !slices.Contains(sql.Drivers(), "sqlite") {
			return nil, false, errors.New("no sqlite driver")
		}
		err := func() error {
			db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)")
			if err != nil {
				return err
			}
			defer db.Close()
			columns := func(table string) (map[string]bool, error) {
				r, err := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
				if err != nil {
					return nil, err
				}
				defer r.Close()
				out := map[string]bool{}
				for r.Next() {
					var c string
					if err := r.Scan(&c); err != nil {
						return nil, err
					}
					out[strings.ToLower(c)] = true
				}
				return out, r.Err()
			}
			track, err := columns("Track")
			if err != nil {
				return err
			}
			info, err := columns("Information")
			if err != nil {
				return err
			}
			if name == "m.db" && (!track["id"] || !info["uuid"]) {
				return errors.New("m.db has no song list")
			}
			if info["uuid"] {
				var u sql.NullString
				// A streaming database may have no Information row yet; m.db without one is not a library that can tell.
				err := db.QueryRowContext(ctx, `SELECT uuid FROM Information LIMIT 1`).Scan(&u)
				if err != nil && (name == "m.db" || !errors.Is(err, sql.ErrNoRows)) {
					return err
				}
				id := strings.ToLower(strings.TrimSpace(u.String))
				if id == "" && name == "m.db" {
					return errors.New("m.db has no UUID") // no name can be told from its own
				}
				uuids = append(uuids, id)
			}
			if !track["id"] {
				return nil
			}
			if name == "m.db" {
				if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM Track)`).Scan(&songs); err != nil {
					return err
				}
			}
			originID, originUUID := "0", "''"
			if track["origintrackid"] {
				originID = "IFNULL(originTrackId, 0)"
			}
			if track["origindatabaseuuid"] {
				originUUID = "IFNULL(originDatabaseUuid, '')"
			}
			for chunk := range slices.Chunk(ids, dbQueryChunkSize) {
				ph := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
				where := "id IN (" + ph + ")"
				args := make([]any, 0, 2*len(chunk))
				for _, id := range chunk {
					args = append(args, id)
				}
				if track["origintrackid"] {
					where += " OR originTrackId IN (" + ph + ")"
					args = append(args, args...)
				}
				r, err := db.QueryContext(ctx, "SELECT id, "+originID+", "+originUUID+" FROM Track WHERE "+where, args...)
				if err != nil {
					return err
				}
				for r.Next() {
					var x row
					if err := r.Scan(&x.id, &x.originID, &x.originUUID); err != nil {
						r.Close()
						return err
					}
					x.originUUID = strings.ToLower(strings.TrimSpace(x.originUUID))
					rows = append(rows, x)
				}
				if err := errors.Join(r.Err(), r.Close()); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", name, err)
		}
	}
	for _, n := range want {
		ours := slices.Contains(uuids, n.UUID)
		claimed[n] = slices.ContainsFunc(rows, func(x row) bool {
			return (x.id == n.ID || x.originID == n.ID) && (ours || x.originUUID == n.UUID)
		})
	}
	return claimed, songs, nil
}
