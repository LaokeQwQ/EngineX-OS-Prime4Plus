package webui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
	"golang.org/x/sys/unix"
)

// Track Gain readings on the library drive (#504).
//
// The deck's sidecar (/data/enginex/loudness/<uuid>.jsonl) stays the copy every load reads: a load never touches a
// drive for its loudness. A library on a USB drive or SD card also keeps its readings on that drive
// (analyzer.DriveLoudnessPath: Engine Library/.enginex/loudness/<uuid>.jsonl), so they travel with it to another deck,
// survive a reset or reflash of this one, and go along when the drive is cloned. The two copies are merged per track
// (analyzer.PreferLoudness): a reading that stands for the audio file as it is now (ValidFor: size and mtime) beats one
// that does not, then the newer reading wins.
//
//   - Import (drive to deck): readings the drive has and the deck lacks (or whose drive reading wins) are appended to
//     the deck's sidecar. It runs on the periodic pass (within 30 s of the drive being plugged in, unless a deck is
//     loading), before the backfill scans a library, and before a measurement of a track begins (the measurement is
//     skipped when the drive had the reading). It only reads the drive.
//   - Export (deck to drive): the drive file is rewritten whole when the deck has readings the drive lacks or beats,
//     through rbstate.ReplaceFile (temp file, fsync, rename: a pull at any moment leaves the old or the new file,
//     and a file whose clusters are not its own in the FAT is never replaced). Only while no deck plays, loads, is
//     previewed or browsed, the drive is not being ejected, rb-bridge does not hold the volume, the volume and its
//     Engine Library folder are mounted read-write (a read-only HFS+ stick shows a library folder of /data: never
//     written), and the drive has room. A drive that refuses is left alone (internal copy only), logged once.
//     Existing readings migrate the same way: the first export of a library copies what the deck already had.
//   - Each copy keeps the readings of tracks its library holds (or newer than its AUTOINCREMENT mark): a reading
//     of a track deleted from one copy is not handed to it again. The #504 prune (trackGainPruneVerified) drops a
//     deleted track's reading from both copies under the same rules (two complete reads, every copy mounted).
//   - Streamed rows' readings (stream overview) are Own: they stay on the deck.
//
// The setting "Loudness on the music drive" (loudness_on_drive, Web Console, on by default) turns all of it off: then
// the deck neither reads nor writes a drive copy.

var (
	loudnessDriveTick   = 30 * time.Second // the periodic pass
	loudnessDriveQuiet  = time.Minute      // the deck's sidecar unchanged this long before an export...
	loudnessDriveMaxAge = 10 * time.Minute // ...or this long since the last export while it keeps changing
	loudnessDriveRetry  = 30 * time.Minute // a drive that refused a write is left alone this long
)

// loudnessDriveSpare is the free space a drive keeps besides the new file.
const loudnessDriveSpare = 1 << 20

// loudnessDriveStatfs reads a mounted file system's flags and free space. A variable for tests (a read-only or full
// drive).
var loudnessDriveStatfs = unix.Statfs

type loudnessDriveMode int

const (
	loudnessDriveImport loudnessDriveMode = iota // read the drive only
	loudnessDriveFull                            // import, then export when due
)

// fileSig is what changes when a file is written or replaced.
type fileSig struct {
	dev, ino  uint64
	size      int64
	mtime     int64
	exists    bool
	mtimeNsec int64
}

func fileSigOf(path string) fileSig {
	var st unix.Stat_t
	if unix.Stat(path, &st) != nil {
		return fileSig{}
	}
	return fileSig{dev: uint64(st.Dev), ino: uint64(st.Ino), size: int64(st.Size), mtime: int64(st.Mtim.Sec), mtimeNsec: int64(st.Mtim.Nsec), exists: true}
}

// loudnessDriveLib is what the last passes saw of one drive library (by m.db path).
type loudnessDriveLib struct {
	mdb      fileSig // the m.db file as last checked
	uuid     string
	drive    fileSig // the drive copy as last read or written
	internal fileSig // the deck's sidecar as of the last export decision
	exported time.Time
}

type loudnessDriveState struct {
	mu     sync.Mutex
	on     bool    // the setting as last read...
	onSig  fileSig // ...from settings.conf in this version
	libs   map[string]*loudnessDriveLib
	uuids  map[string]loudnessDriveUUID // m.db path -> its library uuid, per m.db file
	refuse map[string]time.Time         // volume -> no write before
	logged map[string]bool              // volume + reason, logged once
	wg     sync.WaitGroup
}

type loudnessDriveUUID struct {
	mdb  fileSig
	uuid string
}

// loudnessDriveStats is what one pass over a drive library did.
type loudnessDriveStats struct {
	uuid     string
	state    analyzer.DriveState
	imported int
	exported int    // readings the drive file gained or had replaced
	wrote    bool   // the drive file was written
	skip     string // why an export was due and not done
}

// loudnessDriveOn says whether the setting lets the deck use drive copies. settings.conf is read again only when it
// changed (the periodic pass asks every 30 s).
func (s *Server) loudnessDriveOn() bool {
	if !trackGainSupported() {
		return false
	}
	sig := fileSigOf(filepath.Join(s.uiDir(), "settings.conf"))
	st := &s.loudDrive
	st.mu.Lock()
	if sig.exists && st.onSig == sig {
		on := st.on
		st.mu.Unlock()
		return on
	}
	st.mu.Unlock()
	s.uiMu.Lock()
	on := s.loadUI().LoudnessOnDrive
	s.uiMu.Unlock()
	st.mu.Lock()
	st.on, st.onSig = on, sig
	st.mu.Unlock()
	return on
}

// loudnessDriveLibraries lists the m.db of every library on a mounted drive (the internal libraries have no drive).
func (s *Server) loudnessDriveLibraries() []string {
	var out []string
	for _, mdb := range streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot) {
		if s.onMountedDrive(mdb) {
			out = append(out, mdb)
		}
	}
	return out
}

// onMountedDrive says whether mdb is the library of a drive under the media root (<media>/<volume>/Engine
// Library/Database2/m.db), not one of the deck's own.
func (s *Server) onMountedDrive(mdb string) bool {
	media := filepath.Clean(s.shadow.mediaRoot)
	rel, err := filepath.Rel(media, filepath.Clean(mdb))
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return false
	}
	parts := strings.Split(rel, string(filepath.Separator))
	return len(parts) == 4 && parts[1] == "Engine Library" && parts[2] == "Database2" && parts[3] == "m.db"
}

// loudnessDriveRoot is the drive root of a library's m.db (<root>/Engine Library/Database2/m.db).
func loudnessDriveRoot(mdb string) string { return filepath.Dir(filepath.Dir(filepath.Dir(mdb))) }

// loudnessDriveUUIDOf reads the library uuid of mdb ("" when it has none), and remembers it while the file is as it was: a
// card that comes back with a new library can have it at the same place under the same number (discussion 554).
func (s *Server) loudnessDriveUUIDOf(ctx context.Context, mdb string, sig fileSig) string {
	st := &s.loudDrive
	st.mu.Lock()
	if u, ok := st.uuids[mdb]; ok && u.mdb == sig {
		st.mu.Unlock()
		return u.uuid
	}
	st.mu.Unlock()
	uuid := trackGainLibraryUUID(ctx, mdb)
	if uuid == "" {
		return "" // not remembered: a library being made gets its uuid later
	}
	st.mu.Lock()
	if st.uuids == nil {
		st.uuids = map[string]loudnessDriveUUID{}
	}
	st.uuids[mdb] = loudnessDriveUUID{mdb: sig, uuid: uuid}
	st.mu.Unlock()
	return uuid
}

// trackGainLibraryUUID reads, read only, Information.uuid of the library at mdb ("" when there is none).
func trackGainLibraryUUID(ctx context.Context, mdb string) string {
	if st, err := os.Stat(mdb); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(200)")
	if err != nil {
		return ""
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var uuid sql.NullString
	if db.QueryRowContext(ctx, "SELECT uuid FROM Information LIMIT 1").Scan(&uuid) != nil || !uuid.Valid {
		return ""
	}
	return strings.TrimSpace(uuid.String)
}

// loudnessDriveImportUUID imports, from every mounted drive copy of library uuid, the readings the deck lacks. It
// returns the number imported. Read only on the drive; cheap when the drive copy did not change since it was read.
func (s *Server) loudnessDriveImportUUID(ctx context.Context, uuid string) int {
	if !s.loudnessDriveOn() {
		return 0
	}
	n := 0
	for _, mdb := range s.loudnessDriveLibraries() {
		if ctx.Err() != nil {
			break
		}
		sig := fileSigOf(mdb)
		if !sig.exists || s.loudnessDriveUUIDOf(ctx, mdb, sig) != uuid {
			continue
		}
		n += s.loudnessDriveSync(ctx, mdb, loudnessDriveImport).imported
	}
	return n
}

// loudnessDrivePass is the periodic pass: every drive library is synced while the decks leave the drives alone.
func (s *Server) loudnessDrivePass(ctx context.Context, t *resourceguard.Throttle) {
	s.loudnessDrivePassOver(ctx, t, s.loudnessDriveLibraries())
}

func (s *Server) loudnessDrivePassOver(ctx context.Context, t *resourceguard.Throttle, libs []string) {
	if !s.loudnessDriveOn() || PerfModeBlocksOptionalServices(s.PerformanceMode()) {
		return
	}
	for _, mdb := range libs {
		if ctx.Err() != nil {
			return
		}
		if t != nil && t.Tick() != nil {
			return
		}
		// Reading the copy waits only for a load (as a load's own measurement does); writing it waits for decks that
		// neither play, load, preview nor browse (loudnessDriveSync).
		if busy, _ := s.trackGainBusy(false); busy {
			return // the next pass carries on
		}
		s.loudnessDriveSync(ctx, mdb, loudnessDriveFull)
	}
}

// startLoudnessDrive runs the periodic pass until the server closes (on the deck only).
func (s *Server) startLoudnessDrive() {
	st := &s.loudDrive
	st.wg.Add(1)
	go func() {
		defer st.wg.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-s.closed:
				cancel()
			case <-ctx.Done():
			}
		}()
		tick := time.NewTicker(loudnessDriveTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			// Cheap checks first, on this goroutine: a drive library whose copy and whose deck sidecar did not change
			// costs a few stat calls, and the guarded thread is started only for work.
			var due []string
			for _, mdb := range s.loudnessDriveLibraries() {
				if s.loudnessDriveDue(mdb) {
					due = append(due, mdb)
				}
			}
			if len(due) == 0 || !s.loudnessDriveOn() {
				continue
			}
			if busy, _ := s.trackGainBusy(false); busy {
				continue // a deck is loading
			}
			run := func(t *resourceguard.Throttle) error {
				s.loudnessDrivePassOver(ctx, t, due)
				return nil
			}
			var g *resourceguard.Guard
			if s.jobs != nil && s.jobs.p.Guard != nil {
				g = s.jobs.p.Guard
			} else {
				g = resourceguard.New(resourceguard.DefaultConfig())
			}
			if err := g.Run(ctx, run); err != nil && ctx.Err() == nil {
				log.Printf("track-gain: drive copy pass: %v", err)
			}
		}
	}()
}

func (s *Server) stopLoudnessDrive() { s.loudDrive.wg.Wait() }

// loudnessDriveDue says whether a full pass over the library at mdb may have work: it is new, its drive copy or
// m.db file changed, or the deck's sidecar changed and an export may be due (loudnessDriveSync decides for good).
func (s *Server) loudnessDriveDue(mdb string) bool {
	mdbSig := fileSigOf(mdb)
	if !mdbSig.exists {
		return false
	}
	st := &s.loudDrive
	st.mu.Lock()
	current := st.libs[mdb]
	if current == nil || current.mdb != mdbSig {
		st.mu.Unlock()
		return true
	}
	l := *current
	st.mu.Unlock()
	path, internalPath := analyzer.DriveLoudnessPath(loudnessDriveRoot(mdb), l.uuid), analyzer.LoudnessFilePath(l.uuid)
	return path == "" || fileSigOf(path) != l.drive || fileSigOf(internalPath) != l.internal
}

// loudnessDriveSync merges the drive copy of the library at mdb with the deck's sidecar. In loudnessDriveImport mode
// it only reads the drive; in loudnessDriveFull mode it also writes the drive copy when the deck has readings for it
// and an export is due (the copy is missing or damaged, a drive reading lost, or the deck's sidecar changed and has
// been quiet for loudnessDriveQuiet or loudnessDriveMaxAge passed since the last export).
func (s *Server) loudnessDriveSync(ctx context.Context, mdb string, mode loudnessDriveMode) (res loudnessDriveStats) {
	if !s.onMountedDrive(mdb) || !s.loudnessDriveOn() {
		return res
	}
	mdbSig := fileSigOf(mdb)
	if !mdbSig.exists {
		return res
	}
	uuid := s.loudnessDriveUUIDOf(ctx, mdb, mdbSig)
	if uuid == "" {
		return res
	}
	res.uuid = uuid
	root := loudnessDriveRoot(mdb)
	path := analyzer.DriveLoudnessPath(root, uuid)
	internalPath := analyzer.LoudnessFilePath(uuid)
	if path == "" || internalPath == "" {
		return res
	}
	if !loudnessDriveDirSafe(root, filepath.Dir(path)) {
		return res // a link where the folder should be: neither read nor written
	}
	driveSig, internalSig := fileSigOf(path), fileSigOf(internalPath)
	now := trackGainNow()

	st := &s.loudDrive
	st.mu.Lock()
	if st.libs == nil {
		st.libs = map[string]*loudnessDriveLib{}
	}
	prev := st.libs[mdb]
	sameMDB := prev != nil && prev.uuid == uuid && prev.mdb.dev == mdbSig.dev && prev.mdb.ino == mdbSig.ino
	driveChanged := !sameMDB || prev.drive != driveSig
	exportDue := false
	if mode == loudnessDriveFull {
		switch {
		case !sameMDB || driveChanged:
			exportDue = true // first look at this copy, or another deck wrote it
		case prev.internal != internalSig:
			quiet := internalSig.exists && now.Sub(time.Unix(internalSig.mtime, internalSig.mtimeNsec)) >= loudnessDriveQuiet
			exportDue = quiet || now.Sub(prev.exported) >= loudnessDriveMaxAge
		}
	}
	if !driveChanged && !exportDue {
		prev.mdb = mdbSig // the UUID stayed the same; do not check this ordinary m.db write again
		st.mu.Unlock()
		return res
	}
	st.mu.Unlock()

	drive, dstate, err := analyzer.ReadDriveLoudness(path, uuid)
	res.state = dstate
	if err != nil {
		s.loudnessDriveNote(root, "read", err.Error())
	}
	internal, err := analyzer.LoadLoudnessIndex(uuid)
	if err != nil {
		log.Printf("track-gain: loudness sidecar %s: %v", uuid, err)
		return res
	}
	if dstate == analyzer.DriveNewer || dstate == analyzer.DriveTooBig || dstate == analyzer.DriveUnreadable {
		// Neither read nor written: the deck keeps its own copy. Seen, so the next pass does not read it again.
		s.loudnessDriveNote(root, "copy", dstate.String())
		s.loudnessDriveRemember(mdb, mdbSig, uuid, driveSig, internalSig, mode == loudnessDriveFull, false)
		return res
	}

	imports := map[int64]analyzer.LoudnessEntry{}
	exports := map[int64]analyzer.LoudnessEntry{}
	var conflicts []int64
	for id, d := range drive {
		if i, ok := internal[id]; !ok {
			imports[id] = d
		} else if !analyzer.SameLoudness(i, d) {
			conflicts = append(conflicts, id)
		}
	}
	for id, i := range internal {
		if _, ok := drive[id]; !ok && !i.Own && !i.Guess {
			exports[id] = i
		}
	}
	rewrite := mode == loudnessDriveFull && dstate == analyzer.DriveDamaged
	if len(imports)+len(conflicts)+len(exports) > 0 {
		lib, rows, e := readTrackGainLib(ctx, mdb)
		if e != nil || lib.uuid != uuid || lib.ids == nil {
			return res // the library could not be read whole: nothing moves this time
		}
		ids := make(map[int64]bool, len(lib.ids))
		mark := lib.seq
		for _, id := range lib.ids {
			ids[id] = true
			mark = max(mark, id)
		}
		// A copy keeps the readings of the tracks its library holds, and of tracks newer than its mark.
		held := func(id int64) bool { return ids[id] || id > mark }
		paths := map[int64]string{}
		if len(conflicts) > 0 {
			for _, r := range rows {
				paths[r.id] = r.path
			}
		}
		libDir := filepath.Dir(filepath.Dir(mdb))
		for _, id := range conflicts {
			var fi os.FileInfo
			var fatTime bool
			if f := s.trackGainTrackFile(libDir, paths[id]); f != "" {
				fi, _ = os.Stat(f)
				fatTime = fi != nil && trackGainFATTime(f)
			}
			if d, i := drive[id], internal[id]; analyzer.PreferLoudness(d, i, fi, fatTime) {
				imports[id] = d
			} else if !i.Own && !i.Guess {
				exports[id] = i
			}
		}
		for id := range imports {
			if !held(id) {
				delete(imports, id)
			}
		}
		for id := range exports {
			if !held(id) {
				delete(exports, id)
			}
		}
	}
	if len(imports) > 0 {
		n, err := analyzer.ImportLoudness(uuid, imports, func(id int64, cur analyzer.LoudnessEntry, has bool, _ analyzer.LoudnessEntry) bool {
			was, had := internal[id]
			// The decision stands only while the deck's line is the one it was made on (a reading measured since wins).
			return has == had && (!has || analyzer.SameLoudness(cur, was))
		})
		if err != nil {
			log.Printf("track-gain: loudness from the drive copy of %s: %v", uuid, err)
		} else if n > 0 {
			res.imported = n
			log.Printf("track-gain: %d loudness readings of library %s taken from the drive copy", n, uuid)
		}
		internalSig = fileSigOf(internalPath)
	}
	exportNow := exportDue && (len(exports) > 0 || rewrite)
	if !exportNow {
		s.loudnessDriveRemember(mdb, mdbSig, uuid, driveSig, internalSig, mode == loudnessDriveFull, false)
		return res
	}
	merged := make(map[int64]analyzer.LoudnessEntry, len(drive)+len(exports))
	for id, d := range drive {
		merged[id] = d
	}
	for id, e := range exports {
		merged[id] = e
	}
	if len(merged) == 0 {
		s.loudnessDriveRemember(mdb, mdbSig, uuid, driveSig, internalSig, true, false)
		return res
	}
	data, err := analyzer.EncodeDriveLoudness(uuid, merged)
	if err != nil {
		res.skip = err.Error()
		s.loudnessDriveNote(root, "write", res.skip)
		s.loudnessDriveRemember(mdb, mdbSig, uuid, driveSig, internalSig, true, false)
		return res
	}
	if busy, why := s.trackGainBusy(true); busy {
		res.skip = why // the next pass tries again: the export decision is not remembered
		s.loudnessDriveRemember(mdb, mdbSig, uuid, driveSig, internalSig, false, false)
		return res
	}
	if why := s.loudnessDriveWritable(root, len(data)); why != "" {
		res.skip = why
		s.loudnessDriveNote(root, "write", why)
		s.loudnessDriveRemember(mdb, mdbSig, uuid, driveSig, internalSig, true, false)
		return res
	}
	if err := loudnessDriveWrite(root, path, data); err != nil {
		res.skip = err.Error()
		locked := errors.Is(err, rbstate.ErrLocked) // rb-bridge holds the stick: the next pass tries again
		if !locked {
			s.loudnessDriveRefuse(root, err)
		}
		s.loudnessDriveRemember(mdb, mdbSig, uuid, fileSigOf(path), internalSig, !locked, false)
		return res
	}
	res.wrote, res.exported = true, len(exports)
	log.Printf("track-gain: drive copy of library %s written: %d readings (%d new or newer)", uuid, len(merged), len(exports))
	s.loudnessDriveRemember(mdb, mdbSig, uuid, fileSigOf(path), internalSig, true, true)
	return res
}

// loudnessDriveRemember records what a pass saw. decided: the export decision covered the deck's sidecar as it is
// now (internal is remembered); exported: the drive copy was just written.
func (s *Server) loudnessDriveRemember(mdb string, mdbSig fileSig, uuid string, drive, internal fileSig, decided, exported bool) {
	st := &s.loudDrive
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.libs == nil {
		st.libs = map[string]*loudnessDriveLib{}
	}
	l := st.libs[mdb]
	if l == nil || l.uuid != uuid || l.mdb.dev != mdbSig.dev || l.mdb.ino != mdbSig.ino {
		l = &loudnessDriveLib{}
		st.libs[mdb] = l
	}
	l.mdb, l.uuid, l.drive = mdbSig, uuid, drive
	if decided {
		l.internal = internal
	}
	if exported || (decided && l.exported.IsZero()) {
		l.exported = trackGainNow()
	}
}

// loudnessDriveDirSafe refuses a drive whose Engine Library, .enginex or loudness folder is a symbolic link (or not a
// folder): the copy would land elsewhere. Missing folders are fine (a write makes them).
func loudnessDriveDirSafe(root, dir string) bool {
	rel, err := filepath.Rel(root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return false
	}
	p := root
	for _, c := range strings.Split(rel, string(filepath.Separator)) {
		p = filepath.Join(p, c)
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return true
		}
		if err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// loudnessDriveWritable says why the drive copy cannot be written now ("" when it can).
func (s *Server) loudnessDriveWritable(root string, size int) string {
	if _, err := os.Lstat(prolink.EjectingMark(root)); err == nil {
		return "ejecting"
	}
	st := &s.loudDrive
	st.mu.Lock()
	until := st.refuse[loudnessDriveVolume(root)]
	st.mu.Unlock()
	if trackGainNow().Before(until) {
		return "refused a write before"
	}
	var fs unix.Statfs_t
	if loudnessDriveStatfs(root, &fs) != nil {
		return "unreadable"
	}
	if fs.Flags&unix.ST_RDONLY != 0 {
		return "read-only"
	}
	var rs, ls unix.Stat_t
	lib := filepath.Join(root, "Engine Library")
	if unix.Stat(root, &rs) != nil || unix.Lstat(lib, &ls) != nil || ls.Mode&unix.S_IFMT != unix.S_IFDIR {
		return "no Engine Library folder"
	}
	if ls.Dev != rs.Dev {
		return "read-only (library view)" // the read-only HFS+ view: its Engine Library is a folder of /data
	}
	if loudnessDriveStatfs(lib, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		return "read-only"
	}
	// The old file stays until the rename: the new one needs room of its own.
	if int64(fs.Bavail)*int64(fs.Bsize) < int64(size)+loudnessDriveSpare {
		return "full"
	}
	return ""
}

// loudnessDriveWrite replaces the drive copy: the folders are made if needed, a temp file a cut left is removed,
// and the file is replaced so that a pull leaves the old or the new one (rbstate.ReplaceFile). rb-bridge's volume lock
// is held (without waiting): a stick it converts or writes back is left for the next pass.
func loudnessDriveWrite(root, path string, data []byte) error {
	unlock, err := rbstate.LockVolume(root, 0)
	if err != nil {
		return err
	}
	defer unlock()
	dir := filepath.Dir(path)
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Mkdir(d, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if !loudnessDriveDirSafe(root, dir) {
		return errors.New("the readings folder is not a folder")
	}
	rbstate.CleanTemps(dir)
	return rbstate.ReplaceFile(path, data)
}

// loudnessDriveVolume names a mounted volume for the refusal and the once-only log lines: its root and device.
func loudnessDriveVolume(root string) string {
	var st unix.Stat_t
	if unix.Stat(root, &st) != nil {
		return root
	}
	return fmt.Sprintf("%s|%x", root, uint64(st.Dev))
}

// loudnessDriveRefuse leaves a volume that failed a write alone for loudnessDriveRetry.
func (s *Server) loudnessDriveRefuse(root string, err error) {
	st := &s.loudDrive
	st.mu.Lock()
	if st.refuse == nil {
		st.refuse = map[string]time.Time{}
	}
	st.refuse[loudnessDriveVolume(root)] = trackGainNow().Add(loudnessDriveRetry)
	st.mu.Unlock()
	s.loudnessDriveNote(root, "write", err.Error())
}

// loudnessDriveNote logs why a drive copy was not read or written, once per volume and reason.
func (s *Server) loudnessDriveNote(root, what, why string) {
	key := loudnessDriveVolume(root) + "|" + what + "|" + why
	st := &s.loudDrive
	st.mu.Lock()
	if st.logged == nil {
		st.logged = map[string]bool{}
	}
	seen := st.logged[key]
	st.logged[key] = true
	st.mu.Unlock()
	if !seen {
		log.Printf("track-gain: drive copy on %s not %s: %s; the deck keeps its own copy", root, map[string]string{"read": "read", "copy": "used", "write": "written"}[what], why)
	}
}

// loudnessDrivePrune drops, from the drive copies of library uuid on the drives of snap, the readings live refuses
// (the #504 prune, same rules: the caller made live from two complete reads of every mounted copy). A drive that cannot
// be written keeps them; the import never hands such a reading back (a copy keeps only the tracks it holds).
func (s *Server) loudnessDrivePrune(ctx context.Context, snap trackGainSnapshot, uuid string, live func(int64) bool) int {
	if !s.loudnessDriveOn() || live == nil {
		return 0
	}
	total := 0
	for mdb, lib := range snap {
		if ctx.Err() != nil {
			break
		}
		if lib.uuid != uuid || !s.onMountedDrive(mdb) {
			continue
		}
		root := loudnessDriveRoot(mdb)
		path := analyzer.DriveLoudnessPath(root, uuid)
		if path == "" || !loudnessDriveDirSafe(root, filepath.Dir(path)) {
			continue
		}
		drive, dstate, err := analyzer.ReadDriveLoudness(path, uuid)
		if err != nil || dstate != analyzer.DriveOK {
			continue
		}
		gone := map[int64]analyzer.LoudnessEntry{}
		for id, e := range drive {
			if !live(id) {
				delete(drive, id)
				gone[id] = e
			}
		}
		dropped := len(gone)
		if dropped == 0 {
			continue
		}
		if busy, _ := s.trackGainBusy(true); busy {
			continue
		}
		data, err := analyzer.EncodeDriveLoudness(uuid, drive)
		if err != nil {
			continue
		}
		if why := s.loudnessDriveWritable(root, len(data)); why != "" {
			continue
		}
		if err := analyzer.KeepGoneLoudness(gone); err != nil { // another deck's readings may stand nowhere else
			log.Printf("track-gain: loudness sidecar %s: %v", uuid, err)
			continue
		}
		if err := loudnessDriveWrite(root, path, data); err != nil {
			if !errors.Is(err, rbstate.ErrLocked) {
				s.loudnessDriveRefuse(root, err)
			}
			continue
		}
		total += dropped
		log.Printf("track-gain: dropped the readings of %d tracks no longer in library %s from its drive copy on %s", dropped, uuid, root)
		mdbSig := fileSigOf(mdb)
		s.loudnessDriveRemember(mdb, mdbSig, uuid, fileSigOf(path), fileSigOf(analyzer.LoudnessFilePath(uuid)), false, false)
	}
	return total
}
