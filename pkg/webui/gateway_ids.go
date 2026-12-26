package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/rand/v2"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// Gateway track IDs never name two recordings (#335 rounds 9-13).
//
// Engine keeps a gateway row's numeric ID in its library (streaming://TIDAL/Track/<id>)
// and in the lists it shows, and asks for it again later, also after stream-sync
// restarted. One rule covers every ID, with no state of our own files trusted over what
// is still in use:
//
//   - nextID is the only place that hands out an ID. It hands one out only below a
//     ceiling saved first in two independently readable files, gateway-ids.json and
//     gateway-ids-2.json; a reservation counts only when both are written.
//   - loadCeiling is the only place that sets the counter. At every start it is the
//     greatest of: every valid copy of the ceiling ({"ceiling": N} and nothing else,
//     0 < N <= maxTrackID) and the gateway file's counter and IDs. The IDs still
//     referenced (Engine's library rows and our own files named by an ID, the analysis
//     and cover cache) check it: one just above it means that our files are behind, and
//     the counter jumps past every one of them. The copies are rewritten when they do
//     not both hold it. So a gateway file or copies that are missing, emptied, older than
//     the library or wrong in any other way can only waste IDs, never repeat one.
//   - A value above maxTrackID is never handed out, so it bounds nothing and is ignored.
//   - While the IDs in use cannot be read no new ID is handed out; they are read again
//     until they can be (retryBound).
//
// New IDs come from idFirst up, where TIDAL has no tracks, and every player starts at a place of its own there (#513): a drive carries rows
// from one player to the next, and the ID on them must not be another song's here. The start is drawn once, at random, and lives on as
// the ceiling. It is not made from the player's serial number: after a Factory Reset the counter would begin there again, while a drive
// still holds rows under those IDs. Two players that hand out n IDs each meet with a chance of about n in 100 million. An ID further up is
// another player's and moves nothing. The IDs of earlier versions, below idFirst, keep their tracks.
//
// All of this is start-up work (one read of the uri column of each library database):
// browsing and playing hand out IDs below the ceiling and write both copies once per
// idBlock IDs.

const (
	// idBlock is how many track IDs one reservation covers.
	idBlock = 1024
	// maxTrackID: Engine's TIDAL IDs stay below 2^31, like the gateway's album IDs.
	maxTrackID = 1<<31 - 1
	// idFirst is where new IDs begin. TIDAL's own are in the hundreds of millions.
	idFirst = 1_900_000_000
	// idRoom is what a start leaves above itself: more than ten years of an ID for 5,000 new tracks a day and two starts.
	idRoom = 1 << 25
	// idNear is how far above our own files an ID in use still says that they are behind.
	idNear = 1 << 20
	// idJump is how far past the IDs in use a new start goes at most.
	idJump = 1 << 24
)

// idRandom draws a number in 0..n-1. A test sets it.
var idRandom = rand.Int64N

// idsPaths are the two copies of the ceiling; none without a state dir.
func (g *tidalGateway) idsPaths() []string {
	if g.s == nil || g.s.cfg.StateDir == "" {
		return nil
	}
	return []string{filepath.Join(g.s.cfg.StateDir, "gateway-ids.json"), filepath.Join(g.s.cfg.StateDir, "gateway-ids-2.json")}
}

type savedCeiling struct {
	Ceiling int64 `json:"ceiling"`
}

// readCeiling is one copy's ceiling. It is an error when the copy is missing
// (fs.ErrNotExist), cannot be read, or is not valid: anything but one object
// {"ceiling": N}, or N outside 1..maxTrackID.
func readCeiling(file string) (int64, error) {
	b, err := readState(file)
	if err != nil {
		return 0, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var v struct {
		Ceiling *int64 `json:"ceiling"`
	}
	if err := dec.Decode(&v); err != nil {
		return 0, fmt.Errorf("not a ceiling (%T)", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return 0, errors.New("not a ceiling (more after it)")
	}
	if v.Ceiling == nil {
		return 0, errors.New("no ceiling in it")
	}
	if n := *v.Ceiling; n > 0 && n <= maxTrackID {
		return n, nil
	}
	return 0, fmt.Errorf("ceiling %d out of range", *v.Ceiling)
}

// saveCeilingCopy writes one copy atomically. Anything but a regular file at its path
// (a bad copy) is removed first, so a copy can always be repaired.
func saveCeilingCopy(file string, n int64) error {
	if st, err := os.Lstat(file); err == nil && !st.Mode().IsRegular() {
		if err := os.RemoveAll(file); err != nil {
			return err
		}
	}
	return saveState(file, savedCeiling{n})
}

// reserve saves n in both copies. It succeeds only when both are written.
func (g *tidalGateway) reserve(n int64) error {
	for _, file := range g.idsPaths() {
		if err := saveCeilingCopy(file, n); err != nil {
			return err
		}
	}
	return nil
}

// idRetry is how long retryBound waits before it reads the IDs in use again (doubling,
// up to a minute).
const idRetry = 5 * time.Second

// loadCeiling sets the counter at start-up (see the top of this file). tableMax is the
// highest in-range ID or counter the gateway file holds (0 when none or unreadable).
func (g *tidalGateway) loadCeiling(tableMax int64) {
	paths := g.idsPaths()
	if paths == nil {
		return
	}
	copies := make([]int64, len(paths))
	for i, file := range paths {
		n, err := readCeiling(file)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("stream-sync: gateway ID ceiling copy %d not used: %v", i+1, err)
		}
		copies[i] = n
	}
	g.next = max(g.next, tableMax, slices.Max(copies))
	in := idsInUse{library: engineLibraryDir(), cache: rbxAnalysisDir}
	bound, err := in.bound(g.next)
	if err != nil {
		g.idsUnknown = true
		log.Printf("stream-sync: the gateway IDs in use cannot be read (%v): no new track IDs until they can", err)
		go g.retryBound(in, copies, idRetry)
		return
	}
	g.setBound(bound, copies)
}

// setBound starts the counter at bound, the greatest ID that can be in use, and rewrites
// the copies of the ceiling (as read: copies) unless both hold it. Caller holds g.mu,
// except at start-up.
func (g *tidalGateway) setBound(bound int64, copies []int64) {
	g.next, g.ceiling, g.idsUnknown = bound, bound, false // the first new ID reserves above it first
	if bound == 0 || !slices.ContainsFunc(copies, func(n int64) bool { return n != bound }) {
		return
	}
	if err := g.reserve(bound); err != nil {
		log.Printf("stream-sync: gateway ID ceiling copies not rewritten (%T); the next reservation writes them", err)
	}
	log.Printf("stream-sync: gateway ID ceiling set: new track IDs start above %d", bound)
}

// retireWebDAVLocked removes all WebDAV rows (when only == nil) or only the IDs in
// only from g.tracks, g.ids, and g.trackSeen. Caller holds g.mu.
func (g *tidalGateway) retireWebDAVLocked(only map[int64]bool) bool {
	retired := false
	for id, ref := range g.tracks {
		if ref.track.Provider != webdavScope {
			continue
		}
		if only != nil && !only[id] {
			continue
		}
		delete(g.ids, refKey(ref))
		delete(g.tracks, id)
		delete(g.trackSeen, id)
		retired = true
	}
	return retired
}

// retryBound reads the IDs in use again, after wait and then at growing intervals, until
// they can be read or the server closes: only then are new IDs handed out (#335 round
// 13: every start needs them, so a library that is busy for a moment must not cost the
// run its new rows).
func (g *tidalGateway) retryBound(in idsInUse, copies []int64, wait time.Duration) {
	for ; ; wait = min(2*wait, time.Minute) {
		select {
		case <-g.s.closed:
			return
		case <-time.After(wait):
		}
		g.mu.Lock()
		next := g.next
		g.mu.Unlock()
		if bound, err := in.bound(next); err == nil {
			g.mu.Lock()
			g.setBound(max(bound, g.next), copies)
			needRetireAll := g.webdavGridFix < 1
			var candidates map[int64]int64
			retired := false
			if needRetireAll {
				g.webdavGridFix = 1
				retired = g.retireWebDAVLocked(nil)
			} else {
				candidates = make(map[int64]int64)
				for id, ref := range g.tracks {
					if ref.track.Provider == webdavScope {
						candidates[id] = ref.track.DurationMS
					}
				}
			}
			g.mu.Unlock()
			if !needRetireAll && len(candidates) > 0 {
				if short := libraryShortAnalyzedWebDAV(in.library, candidates); len(short) > 0 {
					g.mu.Lock()
					retired = g.retireWebDAVLocked(short)
					g.mu.Unlock()
				}
			}
			if retired {
				g.saveTracks()
			}
			return
		}
	}
}

// countID is top raised to n when n can be a track ID (1..maxTrackID); a larger value
// can never collide with a new ID and is ignored.
func countID(top, n int64) int64 {
	if n > 0 && n <= maxTrackID {
		return max(top, n)
	}
	return top
}

// nextID hands out a new track ID, with g.mu held, or 0 when none may be handed out
// now. Before the counter passes the ceiling, a new one is saved in both copies;
// while that fails no ID is handed out, and the next ID tries again (storage may have
// recovered). So no run hands out an ID a later run can hand out again (#335).
func (g *tidalGateway) nextID() int64 {
	if g.idsPaths() == nil { // no state at all: IDs last as long as the process
		g.next++
		return g.next
	}
	if g.idsUnknown || g.next >= maxTrackID {
		return 0
	}
	for g.tracks[g.next+1].track.ID != "" { // another player's row that plays here (adoptRow)
		g.next++
	}
	if g.next >= g.ceiling {
		// What a run reserves and does not use is lost, so it starts small.
		g.idReserve = min(max(2*g.idReserve, idBlock/8), idBlock)
		ceiling := min(g.next+g.idReserve, maxTrackID)
		if err := g.reserve(ceiling); err != nil {
			if !g.ceilingFailing {
				log.Printf("stream-sync: gateway ID ceiling not saved (%T): no new track IDs until it is", err)
			}
			g.ceilingFailing = true
			return 0
		}
		g.ceiling, g.ceilingFailing = ceiling, false
	}
	g.next++
	return g.next
}

// idsInUse are the places outside our own ID files that still name gateway track IDs:
// Engine's library directory (Database2) and the analysis and cover cache.
type idsInUse struct{ library, cache string }

// numbers are the IDs from idFirst up that can still be referenced: Engine's library (a
// row whose uri is streaming://TIDAL/Track/<id>, in any of its databases) and the
// analysis and cover cache, whose files are named by an ID. TIDAL's own tracks and the
// IDs of earlier versions lie below. A library database or cache that exists but cannot
// be read is an error.
func (in idsInUse) numbers() ([]int64, error) {
	var ids []int64
	use := func(n int64) {
		if n >= idFirst && n <= maxTrackID {
			ids = append(ids, n)
		}
	}
	for _, name := range []string{"stm.db", "m.db", "hm.db", "sm.db"} {
		if err := libraryStreamingIDs(filepath.Join(in.library, name), use); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	if err := cachedIDs(in.cache, use); err != nil {
		return nil, fmt.Errorf("analysis cache: %w", err)
	}
	return ids, nil
}

// bound is where the counter starts: ours, what our own files say, unless they say
// nothing about the range from idFirst up or an ID in use sits just above it. Then our
// files are new or behind, and the counter starts at a new place past every ID in use.
func (in idsInUse) bound(ours int64) (int64, error) {
	ids, err := in.numbers()
	if err != nil {
		return 0, err
	}
	behind := func(from int64) bool {
		return slices.ContainsFunc(ids, func(n int64) bool { return n > from && n-from <= idNear })
	}
	if ours >= idFirst && !behind(ours) {
		return ours, nil
	}
	const last = maxTrackID - idRoom
	top := ours
	for _, n := range ids {
		top = max(top, n)
	}
	switch {
	case top < idFirst: // the first start with this range
		return idFirst + idRandom(last-idFirst), nil
	case top < last:
		return top + 1 + idRandom(min(idJump, last-top)), nil
	}
	start := int64(last) // no room above an ID of another player: anywhere with none ahead
	for range 100 {
		if start = idFirst + idRandom(last-idFirst); start > ours && !behind(start) {
			break
		}
	}
	return max(start, ours), nil
}

// idFloorLibrary is Engine's library directory (Database2) the floor reads; "" is the
// deck's own, under shadowDataRoot. Only tests set it. It is read at start-up only
// (loadCeiling), never by background work.
var idFloorLibrary string

func engineLibraryDir() string {
	if idFloorLibrary != "" {
		return idFloorLibrary
	}
	return filepath.Join(shadowDataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2")
}

// libraryShortAnalyzedWebDAV scans Engine's stm.db read-only and returns candidate
// WebDAV gateway IDs whose existing analysed row shows duration or PerformanceData
// shorter than 50% of the candidate track's expected duration. When Track.length is
// missing (NULL or <= 0), only rows with PerformanceData < 50% are retired.
// stm.db is never written; callers retire matching gateway IDs so the next load gets a
// fresh ID and a fresh OfflineAnalyzer run.
func libraryShortAnalyzedWebDAV(libDir string, candidates map[int64]int64) map[int64]bool {
	if len(candidates) == 0 || libDir == "" {
		return nil
	}
	file := filepath.Join(libDir, "stm.db")
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: file}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil
	}
	defer db.Close()

	var cols int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('Track') WHERE name IN ('uri','length','isAnalyzed')`).Scan(&cols); err != nil || cols < 3 {
		return nil
	}
	var perfCols int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('PerformanceData') WHERE name IN ('trackId','trackData','beatData')`).Scan(&perfCols); err != nil || perfCols < 3 {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT t.uri, t.length, p.trackData, p.beatData FROM Track t LEFT JOIN PerformanceData p ON p.trackId = t.id WHERE t.uri LIKE 'streaming://TIDAL/Track/%' AND IFNULL(t.isAnalyzed, 0) = 1`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	stale := map[int64]bool{}
	for rows.Next() {
		var uri string
		var length sql.NullInt64
		var trackBlob, beatBlob []byte
		if err := rows.Scan(&uri, &length, &trackBlob, &beatBlob); err != nil {
			continue
		}
		if len(uri) <= len(streamingTrackURI) || !strings.EqualFold(uri[:len(streamingTrackURI)], streamingTrackURI) {
			continue
		}
		id, err := strconv.ParseInt(path.Base(uri[len(streamingTrackURI):]), 10, 64)
		if err != nil {
			continue
		}
		expectedMS, ok := candidates[id]
		if !ok || expectedMS < 10000 {
			continue
		}
		expectedSec := float64(expectedMS) / 1000.0
		trackSec, beatSec := enginedb.AnalyzedDurationSeconds(trackBlob, beatBlob)
		analyzedSec := trackSec
		if analyzedSec == 0 {
			analyzedSec = beatSec
		}
		if length.Valid && length.Int64 > 0 {
			if float64(length.Int64) < expectedSec*0.50 || (analyzedSec > 0 && analyzedSec < expectedSec*0.50) {
				stale[id] = true
			}
			continue
		}
		if analyzedSec > 0 && analyzedSec < expectedSec*0.50 {
			stale[id] = true
		}
	}
	return stale
}

const streamingTrackURI = "streaming://TIDAL/Track/"

// libraryStreamingIDs gives use every ID of the TIDAL slot one of Engine's library
// databases names (read-only; Engine stays the only writer). A missing database, or one
// without a Track uri column, names none.
func libraryStreamingIDs(file string, use func(int64)) error {
	st, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("not a database file")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: file}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close()
	var cols int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('Track') WHERE name = 'uri'`).Scan(&cols); err != nil {
		return err
	}
	if cols == 0 {
		return nil
	}
	rows, err := db.QueryContext(ctx, `SELECT uri FROM Track WHERE uri LIKE 'streaming://TIDAL/Track/%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var uri string
		if err := rows.Scan(&uri); err != nil {
			return err
		}
		if len(uri) <= len(streamingTrackURI) || !strings.EqualFold(uri[:len(streamingTrackURI)], streamingTrackURI) {
			continue
		}
		if id, err := strconv.ParseInt(path.Base(uri[len(streamingTrackURI):]), 10, 64); err == nil {
			use(id)
		}
	}
	return rows.Err()
}

// cachedIDs gives use every ID in the analysis and cover cache: its files named
// <id>.bin and <id>.cover, and the ID each file of its names index holds. A names entry
// that cannot be read is removed (a cache that cannot be checked is cleared); a cache
// directory that cannot be listed is an error.
func cachedIDs(dir string, use func(int64)) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		for _, ext := range []string{".bin", ".cover"} {
			if base, ok := strings.CutSuffix(e.Name(), ext); ok {
				if id, err := strconv.ParseInt(base, 10, 64); err == nil {
					use(id)
				}
			}
		}
	}
	names := filepath.Join(dir, "names")
	clear := func(p string, cause error) error {
		if err := os.RemoveAll(p); err != nil {
			return cause
		}
		return nil
	}
	sizes, err := os.ReadDir(names)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return clear(names, err)
	}
	for _, sz := range sizes {
		group := filepath.Join(names, sz.Name())
		files, err := os.ReadDir(group)
		if err != nil {
			if cerr := clear(group, err); cerr != nil {
				return cerr
			}
			continue
		}
		for _, f := range files {
			p := filepath.Join(group, f.Name())
			b, err := os.ReadFile(p)
			if err != nil {
				if cerr := clear(p, err); cerr != nil {
					return cerr
				}
				continue
			}
			if id, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil {
				use(id)
			}
		}
	}
	return nil
}

// blankSecrets overwrites the credentials of the gateway file as read (raw) in place:
// in each credentialed cover URL (urls, as the file holds them) every credential value
// becomes as many 'x'. The file keeps its size, rows and IDs, and needs no new space
// (the atomic rewrite has just failed, a full disk). It is an error when a URL cannot
// be found in the file or the result would not read back as the same rows.
func blankSecrets(file string, raw []byte, urls []string) error {
	out := bytes.Clone(raw)
	slices.Sort(urls)
	for _, u := range slices.Compact(urls) {
		values := credentialValues(u)
		// Longest first: a short value inside a longer one must not leave the rest of it.
		slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
		found := false
		for _, enc := range jsonForms(u) {
			for at := 0; ; {
				i := bytes.Index(out[at:], enc)
				if i < 0 {
					break
				}
				region := out[at+i : at+i+len(enc)]
				for _, v := range values {
					for j := 0; ; {
						k := bytes.Index(region[j:], []byte(v))
						if k < 0 {
							break
						}
						copy(region[j+k:], bytes.Repeat([]byte("x"), len(v)))
						j += k + len(v)
					}
				}
				found, at = true, at+i+len(enc)
			}
		}
		if !found {
			return errors.New("a credentialed cover URL is not in the file as written")
		}
	}
	var before, after savedTracks
	if json.Unmarshal(raw, &before) != nil || json.Unmarshal(out, &after) != nil || len(before.Tracks) != len(after.Tracks) || before.Next != after.Next {
		return errors.New("the blanked file does not read back")
	}
	for i := range before.Tracks {
		if before.Tracks[i].ID != after.Tracks[i].ID {
			return errors.New("the blanked file does not read back")
		}
	}
	f, err := os.OpenFile(file, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err = f.WriteAt(out, 0); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// credentialValues are the credential parts of a cover URL as they appear in it: the
// values StripURLAuth removes (Subsonic u, t, s, p, apiKey; the Plex token) and the
// userinfo.
func credentialValues(raw string) []string {
	u, err := url.Parse(raw)
	if err != nil {
		return nil
	}
	var out []string
	for _, kv := range strings.Split(u.RawQuery, "&") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		switch {
		case k == "u", k == "t", k == "s", k == "p", k == "apiKey", strings.EqualFold(k, "X-Plex-Token"):
			out = append(out, v)
		}
	}
	if u.User != nil {
		out = append(out, u.User.Username())
		if p, ok := u.User.Password(); ok && p != "" {
			out = append(out, p)
		}
	}
	return slices.DeleteFunc(out, func(v string) bool { return v == "" })
}

// jsonForms are the ways a JSON writer can have put s in the file, without the quotes:
// Go's default (HTML characters escaped) and plain.
func jsonForms(s string) [][]byte {
	var forms [][]byte
	if b, err := json.Marshal(s); err == nil {
		forms = append(forms, b[1:len(b)-1])
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(s) == nil {
		b := bytes.TrimSpace(buf.Bytes())
		if plain := b[1 : len(b)-1]; len(forms) == 0 || !bytes.Equal(plain, forms[0]) {
			forms = append(forms, plain)
		}
	}
	return forms
}
