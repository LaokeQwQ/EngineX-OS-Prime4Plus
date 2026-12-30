package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A per-library index of the Engine Track table, so many exact lookups don't each scan the whole
// table. It is built read-only from m.db (+ m.db-wal) and rebuilt when either file changes.

// idxMaxLibraries caps how many drives' indexes are kept; the least recently used goes first.
const idxMaxLibraries = 4

// idxFileStamp identifies a version of a file: size and modification time, plus a few header bytes
// (the db's change counter, the WAL's salts) because a USB stick's FAT clock has 2 s granularity
// and a restarted WAL can be rewritten in place at the same size.
type idxFileStamp struct {
	exists bool
	size   int64
	mtime  time.Time
	head   [32]byte
}

// fileStamp: a file's size, modification time, inode and change time as one comparable string.
func fileStamp(st os.FileInfo) string {
	s := fmt.Sprintf("%d/%d", st.Size(), st.ModTime().UnixNano())
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		s += fmt.Sprintf("/%d/%d.%d", sys.Ino, sys.Ctim.Sec, sys.Ctim.Nsec)
	}
	return s
}

func idxStampOf(p string) (idxFileStamp, error) {
	st, err := os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return idxFileStamp{}, nil
	}
	if err != nil {
		return idxFileStamp{}, err
	}
	s := idxFileStamp{exists: true, size: st.Size(), mtime: st.ModTime()}
	if f, err := os.Open(p); err == nil {
		_, _ = io.ReadFull(f, s.head[:])
		f.Close()
	}
	return s, nil
}

type idxTrack struct {
	title, artist, relPath string
	genre, label, comment  string // as stored now (NULL reads as "")
	length                 int64  // seconds
	bpm                    float32
	key                    int8 // Engine's number of the key + 1 (0: none)
	// The library the song came from (a stick made with Engine DJ: the computer's) and its number there: playlists name
	// their songs that way. origin is a place in idxLibrary.origins.
	origin   uint8
	originID uint32
}

type idxLibrary struct {
	db, wal  idxFileStamp
	byPath   map[string][]int64 // lower-cased drive-root path -> ids
	byExact  map[string][]int64 // drive-root path, exact case -> ids
	info     map[int64]idxTrack
	uuid     string   // this library's own name
	origins  []string // the libraries its songs came from; the first is "", not known
	lastUsed uint64
	builtAt  time.Time
	titleN   map[string]int   // pairs.go: how many tracks have a title (as written in comments)
	found    map[string]int64 // pairs.go: tracks looked up by title, artist and length (0: not exactly one)
}

// idxRebuildEvery: display lookups start a background rebuild at most this often per drive. Engine
// writes m.db while it plays; without this, every change would mean another whole-table read from
// the stick during a set. Saves always use a current index.
var idxRebuildEvery = time.Minute

var (
	idxMu       sync.Mutex
	idxLibs     = map[string]*idxLibrary{}
	idxClock    uint64
	idxBuilds   int // number of index builds, for tests
	idxBuildsMu sync.Mutex
)

var idxNoPaths = errors.New("the Engine library has no track paths")

func idxDBPath(driveDir string) string {
	return filepath.Join(driveDir, "Engine Library", "Database2", "m.db")
}

// idxGet returns an index for the drive. With fresh, it is current: built now if missing or stale
// (saves use this: the library number and the stored genre/label must be today's). Without fresh,
// a stale index is returned as it is while a new one is built in the background, so the deck's
// polls never wait for a whole-table read from the stick (Engine writes m.db while it plays).
// Must be called with idxMu held.
func idxGet(driveDir string, fresh bool) (*idxLibrary, error) {
	dbPath := idxDBPath(driveDir)
	dbStamp, err := idxStampOf(dbPath)
	if err != nil {
		return nil, err
	}
	walStamp, err := idxStampOf(dbPath + "-wal")
	if err != nil {
		return nil, err
	}
	idxClock++
	if lib, ok := idxLibs[driveDir]; ok {
		if lib.db == dbStamp && lib.wal == walStamp {
			lib.lastUsed = idxClock
			return lib, nil
		}
		if !fresh && dbStamp.exists {
			lib.lastUsed = idxClock
			if !idxBuilding[driveDir] && time.Since(lib.builtAt) >= idxRebuildEvery {
				idxBuilding[driveDir] = true
				idxPending.Add(1)
				go idxRebuild(driveDir)
			}
			return lib, nil
		}
		delete(idxLibs, driveDir)
	}
	if !dbStamp.exists {
		return nil, errors.New("no Engine library on this drive")
	}
	lib, err := idxBuild(dbPath)
	if err != nil {
		return nil, err
	}
	// Stamps taken before the read: a change during the build makes the next lookup rebuild.
	lib.db, lib.wal, lib.lastUsed, lib.builtAt = dbStamp, walStamp, idxClock, time.Now()
	idxStore(driveDir, lib)
	return lib, nil
}

// idxStore keeps lib as the drive's index, dropping the least recently used beyond the cap.
// Must be called with idxMu held.
func idxStore(driveDir string, lib *idxLibrary) {
	delete(idxLibs, driveDir)
	for len(idxLibs) >= idxMaxLibraries {
		var oldKey string
		var oldUse uint64
		first := true
		for k, l := range idxLibs {
			if first || l.lastUsed < oldUse {
				oldKey, oldUse, first = k, l.lastUsed, false
			}
		}
		delete(idxLibs, oldKey)
	}
	idxLibs[driveDir] = lib
}

var (
	idxBuilding = map[string]bool{} // drives with a background rebuild running (under idxMu)
	idxPending  sync.WaitGroup      // background rebuilds, for tests
)

// idxRebuild builds a drive's index without holding idxMu, then keeps it unless the drive's index
// was dropped or already replaced by a build of the same or a newer library meanwhile.
func idxRebuild(driveDir string) {
	defer idxPending.Done()
	defer func() {
		idxMu.Lock()
		delete(idxBuilding, driveDir)
		idxMu.Unlock()
	}()
	dbPath := idxDBPath(driveDir)
	dbStamp, err1 := idxStampOf(dbPath)
	walStamp, err2 := idxStampOf(dbPath + "-wal")
	if err1 != nil || err2 != nil || !dbStamp.exists {
		return
	}
	lib, err := idxBuild(dbPath)
	if err != nil {
		return // the old index stays; a save (fresh) reports the error
	}
	idxMu.Lock()
	defer idxMu.Unlock()
	cur, ok := idxLibs[driveDir]
	if !ok || (cur.db == dbStamp && cur.wal == walStamp) {
		return
	}
	lib.db, lib.wal, lib.lastUsed, lib.builtAt = dbStamp, walStamp, cur.lastUsed, time.Now()
	idxStore(driveDir, lib)
}

// idxWait waits for the background rebuilds (tests).
func idxWait() { idxPending.Wait() }

func idxBuild(dbPath string) (lib *idxLibrary, err error) {
	idxBuildsMu.Lock()
	idxBuilds++
	idxBuildsMu.Unlock()
	defer func() { // a damaged library must not take the helper down
		if r := recover(); r != nil {
			lib, err = nil, fmt.Errorf("damaged library file: %v", r)
		}
	}()
	db, err := openSQLiteRO(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	root, cols, err := db.table("Track")
	if err != nil {
		return nil, err
	}
	pathCol, ok := cols["path"]
	if !ok || pathCol < 0 {
		return nil, idxNoPaths
	}
	idCol, hasID := cols["id"]
	titleCol, hasTitle := cols["title"]
	artistCol, hasArtist := cols["artist"]
	genreCol, hasGenre := cols["genre"]
	labelCol, hasLabel := cols["label"]
	commentCol, hasComment := cols["comment"]
	lengthCol, hasLength := cols["length"]
	bpmCol, hasBpm := cols["bpmanalyzed"]
	bpm2Col, hasBpm2 := cols["bpm"]
	keyCol, hasKey := cols["key"]
	originCol, hasOrigin := cols["origindatabaseuuid"]
	originIDCol, hasOriginID := cols["origintrackid"]
	num := func(c []any, i int, has bool) float64 {
		if !has || i < 0 || i >= len(c) {
			return 0
		}
		switch v := c[i].(type) {
		case int64:
			return float64(v)
		case float64:
			return v
		}
		return 0
	}
	lib = &idxLibrary{byPath: map[string][]int64{}, byExact: map[string][]int64{}, info: map[int64]idxTrack{}, origins: []string{""}}
	str := func(c []any, i int, has bool) string {
		if !has || i < 0 || i >= len(c) {
			return ""
		}
		s, _ := c[i].(string)
		return s
	}
	if r, ic, e := db.table("Information"); e == nil {
		u, has := ic["uuid"]
		_ = db.scanTable(r, func(_ int64, rec []byte) error {
			if c, e := db.columns(rec); e == nil && lib.uuid == "" {
				lib.uuid = str(c, u, has)
			}
			return nil
		})
	}
	origin := func(u string) uint8 {
		for i, o := range lib.origins {
			if o == u {
				return uint8(i)
			}
		}
		if len(lib.origins) > 255 {
			return 0
		}
		lib.origins = append(lib.origins, u)
		return uint8(len(lib.origins) - 1)
	}
	err = db.scanTable(root, func(rowid int64, rec []byte) error {
		c, err := db.columns(rec)
		if err != nil || pathCol >= len(c) {
			return nil
		}
		p, _ := c[pathCol].(string)
		if p == "" {
			return nil
		}
		id := rowid
		if hasID && idCol >= 0 && idCol < len(c) {
			if v, ok := c[idCol].(int64); ok {
				id = v
			}
		}
		rel, ok := libRel(p)
		if !ok {
			return nil // stored path points outside the drive: never a match
		}
		lib.byExact[rel] = append(lib.byExact[rel], id)
		k := strings.ToLower(rel)
		lib.byPath[k] = append(lib.byPath[k], id)
		length := int64(0)
		if hasLength && lengthCol >= 0 && lengthCol < len(c) {
			length, _ = c[lengthCol].(int64)
		}
		bpm := num(c, bpmCol, hasBpm)
		if bpm <= 0 {
			bpm = num(c, bpm2Col, hasBpm2)
		}
		key := int8(0)
		if hasKey && keyCol >= 0 && keyCol < len(c) {
			if v, ok := c[keyCol].(int64); ok && v >= 0 && v < 24 {
				key = int8(v) + 1
			}
		}
		from, fromID := uint8(0), num(c, originIDCol, hasOriginID)
		if fromID > 0 && fromID <= math.MaxUint32 {
			from = origin(str(c, originCol, hasOrigin))
		}
		lib.info[id] = idxTrack{origin: from, originID: uint32(fromID), length: length, bpm: float32(bpm), key: key, title: str(c, titleCol, hasTitle), artist: str(c, artistCol, hasArtist), relPath: rel,
			genre: str(c, genreCol, hasGenre), label: str(c, labelCol, hasLabel), comment: str(c, commentCol, hasComment)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lib, nil
}

// idIndexResolve finds the library number of the file at rel (a path from the root of the drive
// at driveDir) in that drive's own Engine library, with the track's stored values. The exact-case
// path wins; otherwise a single case-insensitive match (FAT and exFAT sticks ignore case).
// Anything else is an error.
func idIndexResolve(driveDir, rel string) (int64, idxTrack, error) {
	return idIndexResolveAt(driveDir, rel, true)
}

// idIndexResolveRecent is idIndexResolve from an index that may be a few seconds old (display only).
func idIndexResolveRecent(driveDir, rel string) (int64, idxTrack, error) {
	return idIndexResolveAt(driveDir, rel, false)
}

func idIndexResolveAt(driveDir, rel string, fresh bool) (int64, idxTrack, error) {
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, fresh)
	if err == idxNoPaths {
		return 0, idxTrack{}, err
	}
	if err != nil {
		return 0, idxTrack{}, fmt.Errorf("couldn't read the Engine library: %v", err)
	}
	found := lib.byExact[rel]
	if len(found) == 0 {
		found = lib.byPath[strings.ToLower(rel)]
	}
	switch len(found) {
	case 0:
		return 0, idxTrack{}, errors.New("this file isn't in the drive's Engine library (yet)")
	case 1:
		return found[0], lib.info[found[0]], nil
	}
	return 0, idxTrack{}, fmt.Errorf("the Engine library lists this file %d times, so it can't tell which entry to change", len(found))
}

// idIndexTrack returns the stored values of a library number.
func idIndexTrack(driveDir string, id int64) (idxTrack, bool) {
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, true)
	if err != nil {
		return idxTrack{}, false
	}
	t, ok := lib.info[id]
	return t, ok
}

// idIndexLookup returns the library number of the one track stored at exactly this file's path
// (same rules and errors as exactTrackID), using a per-library index built once and rebuilt only
// when m.db or m.db-wal changes size or modification time (or appears/disappears).
func idIndexLookup(file string) (driveDir string, id int64, err error) {
	driveDir, rel, err := libraryOf(file)
	if err != nil {
		return "", 0, err
	}
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, true)
	if err == idxNoPaths {
		return "", 0, err
	}
	if err != nil {
		return "", 0, fmt.Errorf("couldn't read the Engine library: %v", err)
	}
	found := lib.byPath[strings.ToLower(rel)]
	switch len(found) {
	case 0:
		return "", 0, errors.New("this file isn't in the drive's Engine library (yet)")
	case 1:
		return driveDir, found[0], nil
	}
	return "", 0, fmt.Errorf("the Engine library lists this file %d times, so it can't tell which entry to change", len(found))
}

// idIndexInfo returns title and artist (and the drive-root path) for a library number, from the same index.
func idIndexInfo(driveDir string, id int64) (title, artist, relPath string, ok bool) {
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, true)
	if err != nil {
		return "", "", "", false
	}
	t, ok := lib.info[id]
	return t.title, t.artist, t.relPath, ok
}

// idIndexInfoMany returns the stored values of several library numbers with one library check,
// from an index that may be a few seconds old (for showing the queue, never for saving).
func idIndexInfoMany(driveDir string, ids []int64) map[int64]idxTrack {
	out := map[int64]idxTrack{}
	if len(ids) == 0 {
		return out
	}
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, false)
	if err != nil {
		return out
	}
	for _, id := range ids {
		if t, ok := lib.info[id]; ok {
			out[id] = t
		}
	}
	return out
}

// idIndexEach calls fn for every track in the drive's library (a current index), in no set order.
// fn runs with idxMu held: it must not call other idIndex functions.
func idIndexEach(driveDir string, fn func(id int64, t idxTrack)) error {
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, true)
	if err != nil {
		return err
	}
	for id, t := range lib.info {
		fn(id, t)
	}
	return nil
}

// idxWith runs fn on the drive's index. fn runs with idxMu held: it must not call other idIndex functions.
func idxWith(driveDir string, fresh bool, fn func(*idxLibrary)) error {
	idxMu.Lock()
	defer idxMu.Unlock()
	lib, err := idxGet(driveDir, fresh)
	if err != nil {
		return fmt.Errorf("couldn't read the Engine library: %v", err)
	}
	fn(lib)
	return nil
}
