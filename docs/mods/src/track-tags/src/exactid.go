package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// libraryOf finds the drive that holds a file and its Engine library: the nearest folder above
// the file with "Engine Library/Database2/m.db".
func libraryOf(file string) (driveDir, rel string, err error) {
	for d := path.Dir(file); d != "/" && d != "." && d != ""; d = path.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "Engine Library", "Database2", "m.db")); err == nil {
			return d, strings.TrimPrefix(file, d+"/"), nil
		}
	}
	return "", "", errors.New("no Engine library found on the drive of " + path.Base(file))
}

// normLibPath turns a Track.path as Engine stores it (relative to the "Engine Library" folder,
// e.g. "../Contents/Artist/Album/x.mp3") into a path from the drive's root ("Contents/...").
func normLibPath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = path.Clean("/Engine Library/" + p) // resolve "../" from the library folder
	return strings.TrimPrefix(p, "/")
}

// libRel turns a stored Track.path (relative to the "Engine Library" folder) into a path from the
// drive's root. ok is false for paths that are absolute or climb out of the drive.
func libRel(p string) (string, bool) {
	p = strings.ReplaceAll(p, "\\", "/")
	if p == "" || strings.HasPrefix(p, "/") {
		return "", false
	}
	j := path.Join("Engine Library", p)
	if j == ".." || strings.HasPrefix(j, "../") || j == "." {
		return "", false
	}
	return j, true
}

// exactTrackID reads the drive's Engine library (read-only) and returns the library number of
// the one track whose stored path is exactly this file. Anything but exactly one: an error.
func exactTrackID(file string) (driveDir string, id int64, err error) {
	driveDir, rel, err := libraryOf(file)
	if err != nil {
		return "", 0, err
	}
	db, err := openSQLiteRO(filepath.Join(driveDir, "Engine Library", "Database2", "m.db"))
	if err != nil {
		return "", 0, fmt.Errorf("couldn't read the Engine library: %v", err)
	}
	defer db.Close()
	root, cols, err := db.table("Track")
	if err != nil {
		return "", 0, fmt.Errorf("couldn't read the Engine library: %v", err)
	}
	pathCol, ok := cols["path"]
	if !ok || pathCol < 0 {
		return "", 0, errors.New("the Engine library has no track paths")
	}
	idCol, hasID := cols["id"]
	want := strings.ToLower(rel)
	var found []int64
	err = db.scanTable(root, func(rowid int64, rec []byte) error {
		c, err := db.columns(rec)
		if err != nil || pathCol >= len(c) {
			return nil
		}
		p, _ := c[pathCol].(string)
		r, ok := libRel(p)
		if !ok || strings.ToLower(r) != want {
			return nil
		}
		id := rowid
		if hasID && idCol >= 0 && idCol < len(c) {
			if v, ok := c[idCol].(int64); ok {
				id = v
			}
		}
		found = append(found, id)
		return nil
	})
	if err != nil {
		return "", 0, fmt.Errorf("couldn't read the Engine library: %v", err)
	}
	switch len(found) {
	case 0:
		return "", 0, errors.New("this file isn't in the drive's Engine library (yet)")
	case 1:
		return driveDir, found[0], nil
	}
	return "", 0, fmt.Errorf("the Engine library lists this file %d times, so it can't tell which entry to change", len(found))
}
