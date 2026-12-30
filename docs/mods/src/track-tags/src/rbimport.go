package main

// Tracks EngineX imported from rekordbox (0.22.0). EngineX copies a rekordbox stick's tracks into the stick's Engine
// library, and since 5.3.0.5 it writes comments changed there back into the rekordbox export when the stick is ejected.
// Rekordbox tracks are never changed from here, so those tracks are read-only whatever the
// rekordbox switch says. They still show the colours of their comments.
//
// EngineX lists what it imported in Engine Library/Database2/.rb-bridge-snapshot (pkg/rbstate/snapshot.go): a line
// "RBS2 {json}", a gob stream of records, and a last line "E <records> <crc32 of everything above it>". A track with
// Native set is Engine's own, which rekordbox playlists only point at: it stays editable, as does any track not listed.

import (
	"bufio"
	"bytes"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	rbSnapshotName = ".rb-bridge-snapshot"
	rbStateName    = ".rb-bridge-state.db" // what EngineX kept before 5.3.0.5; not read here
	rbSnapshotMax  = 256 << 20
)

var errImported = errors.New("this track came from rekordbox, so it's read-only. Change its comment in rekordbox and export the stick again")

// rbImport: what is known about the tracks EngineX imported on one drive.
type rbImport struct {
	uuid   string // the Engine library the list belongs to, and that library's counter when it was written
	commit int64
	size   int64
	mtime  time.Time
	unsure bool            // there was an import, but its list can't be read
	paths  map[string]bool // file on the drive (rbNormPath) -> imported (false: Engine's own track)
	ids    map[int64]bool  // Engine's track number -> the same
}

var (
	rbImportMu    sync.Mutex
	rbImportCache = map[string]*rbImport{}
)

// rbImportOf reads the drive's list of imported tracks (again only when the file changed); nil when EngineX imported
// nothing there.
func rbImportOf(driveDir string) *rbImport {
	dir := filepath.Join(driveDir, "Engine Library", "Database2")
	p := filepath.Join(dir, rbSnapshotName)
	rbImportMu.Lock()
	defer rbImportMu.Unlock()
	st, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		delete(rbImportCache, driveDir)
		if _, err := os.Stat(filepath.Join(dir, rbStateName)); err == nil {
			return &rbImport{unsure: true}
		}
		return nil
	}
	if err != nil {
		return &rbImport{unsure: true}
	}
	if im := rbImportCache[driveDir]; im != nil && im.size == st.Size() && im.mtime.Equal(st.ModTime()) {
		return im
	}
	im, err := rbReadSnapshot(p)
	if err != nil {
		im = &rbImport{unsure: true}
	}
	im.size, im.mtime = st.Size(), st.ModTime()
	rbImportCache[driveDir] = im
	return im
}

// has: the track came from rekordbox. rel is its file on the drive, id its number in the Engine library (0: unknown).
// When the list can't be read, every track in the rekordbox export counts, or without an export every track.
func (im *rbImport) has(driveDir, rel string, id int64) bool {
	if im == nil {
		return false
	}
	if im.unsure {
		return !rbHasExport(driveDir) || rbInExport(driveDir, rel)
	}
	if v, ok := im.paths[rbNormPath(rel)]; ok {
		return v
	}
	return id > 0 && im.ids[id]
}

// importedFile: whether the file k (a path under the media root) is a track that came from rekordbox.
func importedFile(k string) bool {
	rest, ok := strings.CutPrefix(k, mediaRoot()+"/")
	drive, rel, ok2 := strings.Cut(rest, "/")
	if !ok || !ok2 {
		return false
	}
	dir := path.Join(mediaRoot(), drive)
	im := rbImportOf(dir)
	if im == nil {
		return false
	}
	id, _, err := idIndexResolveRecent(dir, rel)
	if err != nil {
		id = 0
	}
	return im.has(dir, rel, id)
}

func rbReadSnapshot(p string) (im *rbImport, err error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	bad := func(why string) (*rbImport, error) { return nil, fmt.Errorf("%s: %s", p, why) }
	size := st.Size()
	if !st.Mode().IsRegular() || size > rbSnapshotMax || size < 16 {
		return bad("not a snapshot")
	}
	// The last line: its number of records and the sum of everything before it.
	tail := make([]byte, min(size, 64))
	if _, err := f.ReadAt(tail, size-int64(len(tail))); err != nil {
		return nil, err
	}
	if tail[len(tail)-1] != '\n' {
		return bad("cut off")
	}
	end := tail[bytes.LastIndexByte(tail[:len(tail)-1], '\n')+1:]
	fl := strings.Fields(string(end))
	if len(fl) != 3 || fl[0] != "E" {
		return bad("no end line")
	}
	records, err1 := strconv.Atoi(fl[1])
	sum, err2 := strconv.ParseUint(fl[2], 16, 32)
	if err1 != nil || err2 != nil {
		return bad("no end line")
	}
	body := size - int64(len(end))
	h := crc32.NewIEEE()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, body)); err != nil {
		return nil, err
	}
	if h.Sum32() != uint32(sum) {
		return bad("wrong checksum")
	}
	r := bufio.NewReaderSize(io.NewSectionReader(f, 0, body-1), 64<<10) // without the line break before "E"
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return nil, err
	}
	var hdr struct {
		Format int
		UUID   string
		Commit int64
	}
	js, ok := strings.CutPrefix(line, "RBS2 ")
	if !ok || json.Unmarshal([]byte(js), &hdr) != nil || hdr.Format != 2 {
		return bad("unknown format")
	}
	im = &rbImport{uuid: hdr.UUID, commit: hdr.Commit, paths: map[string]bool{}, ids: map[int64]bool{}}
	n := 0
	for dec := gob.NewDecoder(r); ; {
		var rec struct { // the fields needed here; gob skips the others
			Lists  []*struct{ Key string }
			Tracks []*struct {
				Key, Rel string
				EngineID int64
				Native   bool
			}
		}
		if err := dec.Decode(&rec); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		n += len(rec.Lists) + len(rec.Tracks)
		for _, t := range rec.Tracks {
			if t == nil {
				return bad("an empty track")
			}
			for _, p := range []string{t.Key, t.Rel} {
				if p = rbNormPath(p); p != "" {
					im.paths[p] = im.paths[p] || !t.Native
				}
			}
			if t.EngineID > 0 {
				im.ids[t.EngineID] = im.ids[t.EngineID] || !t.Native
			}
		}
	}
	if n != records {
		return bad("records are missing")
	}
	return im, nil
}
