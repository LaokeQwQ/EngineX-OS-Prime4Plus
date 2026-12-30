package webui

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"
)

// Track Gain on Load: POST /v1/enginex/trackgain?deck=N&databaseUuid=U&trackId=T[&line=0|1][&clear=1]
//
// The UI pack calls it when a track has been loaded on deck N, when the channel's Line/Phono switch moves, and when
// a deck is emptied (clear=1). The answer to "how loud is this track" comes from, in order: the BS.1770 reading
// EngineX stored in the loudness sidecar (analyzer.LookupLoudness), an estimate from the track's
// overviewWaveFormData in Engine's m.db (opened read only; analyzer.OverviewTrackLUFS, no peak), or nothing (not
// analysed: gain 1.0). It is published in /run/enginex/track-gain for the Engine hook, which reads it on its
// settings poll thread and works out the gain itself: it knows the board (its peak ceiling) and the level of the
// setting (tools/ui-mod/trackgain.h, engine_ui_hook.c). Deck N is mixer channel N. This endpoint therefore does not
// depend on the setting and never computes a gain.
//
// A track the sidecar does not know (Engine analysed it, EngineX did not) gets the overview estimate at once, and a
// loudness-only measurement of its file is queued (track_gain_queue.go, tools/ui-mod: nothing is written to m.db). When it
// is done the feed is updated only if the track is still on that deck and the deck is stopped (the QML tick sends
// play=0|1|2 with the loads and every 2 s): a gain that jumps by 2 to 3 dB under a playing track is worse than the
// estimate's error, so a playing deck keeps its gain and the next load finds the reading in the sidecar.
//
// The feed is 4 records of 32 bytes (one per mixer channel 1-4), little-endian, guarded by a sequence that is odd
// while the record is written (as shadow-position): u32 seq, u32 flags (1 loudness known, 2 peak known, 4 channel
// on Line/Phono), u32 channel (1-4), u32 serial (counts the posts of this channel), f32 LUFS, f32 sample peak in
// dBFS, u64 posted_ns: CLOCK_MONOTONIC in nanoseconds when the record was posted. /run outlives Engine, so the hook
// applies a record only when posted_ns is not older than its own process: a record of an earlier session describes a
// track that is not on the deck now (a record with no time is never applied).
var trackGainFeedPath = "/run/enginex/track-gain"

// trackGainBoards: all 16 EngineX models have verified Track Gain on Load support matching tools/ui-mod/trackgain.h
// (TestTrackGainBoardsMatchTheHook keeps the tables identical):
//   - Gen-2 armhf mixers (5.4.0-sclive4 Engine): SCLIVE4, SCLIVE2, PRIME4PLUS, PRIMEGOPLUS, MIXSTREAMPROPLUS, MIXSTREAMPROGO
//   - Gen-1 armhf mixers (5.4.0 Engine): PRIME4, PRIME2, PRIMEGO, MIXSTREAMPRO
//   - Gen-2 AZ04 64-bit mixers (5.4.0-az04 Engine): PRIME4G2, SYSTEMONE
//   - Gen-1 standalone players (5.4.0 Engine, per-deck digital gain): SC5000, SC5000M, SC6000, SC6000M
var trackGainBoards = map[string]bool{
	"SCLIVE4": true, "SCLIVE2": true, "PRIME4PLUS": true, "PRIMEGOPLUS": true, "MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true,
}

const trackGainGen1Enabled = true

// trackGainBoardsGen1: PRIME 4 (JC11), PRIME 2 (JC16), PRIME GO (JP11), Mixstream Pro (NH08).
var trackGainBoardsGen1 = map[string]bool{"PRIME4": true, "PRIME2": true, "PRIMEGO": true, "MIXSTREAMPRO": true}

// trackGainBoardsAZ04: PRIME 4 G2 (JP24), SYSTEM ONE (RMZ2).
var trackGainBoardsAZ04 = map[string]bool{"PRIME4G2": true, "SYSTEMONE": true}

// trackGainBoardsPlayers: SC5000 (JP07), SC5000M (JP08), SC6000 (JP13), SC6000M (JP14).
var trackGainBoardsPlayers = map[string]bool{"SC5000": true, "SC5000M": true, "SC6000": true, "SC6000M": true}

// trackGainBoardOn says whether Track Gain on Load is enabled on a model (image prefix).
func trackGainBoardOn(board string) bool {
	return trackGainBoards[board] ||
		(trackGainGen1Enabled && trackGainBoardsGen1[board]) ||
		trackGainBoardsAZ04[board] ||
		trackGainBoardsPlayers[board]
}

// trackGainSupported says whether this deck's model has Track Gain on Load. Off a deck (tests, development) it does.
// A var so a test can pick the model without a device tree.
var trackGainSupported = func() bool { return deviceCapabilities(deviceCompatible()).TrackGain }

// trackGainRefuse answers 501 and returns true on an unrecognized model without verified Track Gain support.
func trackGainRefuse(w http.ResponseWriter) bool {
	if trackGainSupported() {
		return false
	}
	fail(w, http.StatusNotImplemented, errors.New("Track Gain on Load is not available on this model"))
	return true
}

// trackGainHookLive: the running Engine's hook patched Track Gain on Load in. It does not while the setting is Off as Engine
// starts (nothing is touched then), and the setting needs an Engine restart to take effect. No Engine with the hook running,
// or no hook state: true, a restart would change nothing.
func trackGainHookLive() bool {
	st := readHookRunState()
	return !st.ok || slices.Contains(st.live, "track-gain")
}

const trackGainRecordSize = 32

const (
	trackGainValid     = 1
	trackGainPeakKnown = 2
	trackGainLine      = 4
)

var trackGainState struct {
	sync.Mutex
	f      *os.File
	path   string
	seq    [4]uint32
	serial [4]uint32
	loud   [4]*analyzer.TrackLoudness // each deck's track as of its last load (what a Line switch back restores)
	key    [4]trackGainKey            // the library row of that track, when the load named one
	line   [4]bool                    // the channel's Line/Phono switch as last posted
	// The deck's play state as the QML tick last posted it (0 stopped, 1 playing or previewing, 2 loading), when it
	// posted it, and since when it has been 0 without a break. A state older than trackGainStateTTL is not known.
	play   [4]int
	playAt [4]time.Time
	stopAt [4]time.Time
	// For the badge (track_gain_status.go): what became of the loudness-only measurement of each deck's track, the
	// reading that arrived while the deck played (held: the estimate stays until the next load), and when the feed
	// record of the channel was last written (the hook has some 250 ms to publish what it applied from it).
	measure [4]trackGainMeasure
	held    [4]*analyzer.TrackLoudness
	feedAt  [4]time.Time
	loadAt  [4]time.Time // when the deck's track was loaded (the measurement's wait is counted from it)
	loads   [4]uint64    // counts the loads as they come in: one whose answer took longer than the next one's is over
}

// trackGainMeasure is the state of the measurement of the track on a deck.
type trackGainMeasure int

const (
	trackGainMeasureNone   trackGainMeasure = iota // nothing queued: a valid reading, or no local file to read
	trackGainMeasureQueued                         // waiting or running
	trackGainMeasureHeld                           // done, but the deck did not stand still: the next load uses it
	trackGainMeasureFailed                         // the file gave no reading
)

// Deck play states of the tick's play=N.
const (
	trackGainStopped = 0
	trackGainPlaying = 1 // PlayState, or a position that moves (CUE preview, scratch)
	trackGainLoading = 2
)

const (
	trackGainStateTTL = 5 * time.Second         // the tick repeats its state every 2 s
	trackGainSettle   = 1500 * time.Millisecond // stopped this long before a finished measurement may change the gain
)

var trackGainNow = time.Now

// trackGainMonoNS is CLOCK_MONOTONIC in nanoseconds, the clock the hook compares posted_ns with (it reads the same
// clock in Engine). 0 when the clock cannot be read: a record with no time is not applied, which is the safe side.
var trackGainMonoNS = func() uint64 {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil || ts.Sec < 0 {
		return 0
	}
	return uint64(ts.Sec)*1_000_000_000 + uint64(ts.Nsec)
}

// trackGainKey names a row of a library: Information.uuid and Track.id.
type trackGainKey struct {
	uuid string
	id   int64
}

// trackGainSetPlayLocked records a deck's play state. Caller holds the lock.
func trackGainSetPlayLocked(ch, play int) {
	st, now := &trackGainState, trackGainNow()
	if play == trackGainStopped && (st.play[ch] != trackGainStopped || st.stopAt[ch].IsZero() || now.Sub(st.playAt[ch]) > trackGainStateTTL) {
		st.stopAt[ch] = now
	} else if play != trackGainStopped {
		st.stopAt[ch] = time.Time{}
	}
	st.play[ch], st.playAt[ch] = play, now
}

// trackGainDeckState says what the tick last said of channel ch: its state and whether that is recent.
func trackGainDeckStateLocked(ch int) (play int, fresh bool) {
	st := &trackGainState
	if st.playAt[ch].IsZero() || trackGainNow().Sub(st.playAt[ch]) > trackGainStateTTL {
		return trackGainStopped, false
	}
	return st.play[ch], true
}

// trackGainSettledLocked is true when the deck is known to be stopped, and has been for trackGainSettle: the only
// moment a finished measurement may change its gain. A deck whose state is not known (an old UI pack, the tick not
// running) does not qualify.
func trackGainSettledLocked(ch int) bool {
	play, fresh := trackGainDeckStateLocked(ch)
	st := &trackGainState
	return fresh && play == trackGainStopped && !st.stopAt[ch].IsZero() && trackGainNow().Sub(st.stopAt[ch]) >= trackGainSettle
}

// trackGainFeedWriteLocked publishes one channel. Caller holds trackGainState's lock.
func trackGainFeedWriteLocked(ch int, loud *analyzer.TrackLoudness, line bool) error {
	st := &trackGainState
	if st.f == nil || st.path != trackGainFeedPath {
		if st.f != nil {
			st.f.Close()
			st.f = nil
		}
		if err := os.MkdirAll(filepath.Dir(trackGainFeedPath), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(trackGainFeedPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}
		if err := f.Truncate(trackGainRecordSize * 4); err != nil {
			f.Close()
			return err
		}
		st.f, st.path, st.seq, st.serial = f, trackGainFeedPath, [4]uint32{}, [4]uint32{}
	}
	var flags uint32
	var lufs, peak float32
	if loud != nil && !math.IsNaN(loud.LUFS) && !math.IsInf(loud.LUFS, 0) {
		flags, lufs = trackGainValid, float32(loud.LUFS)
		if loud.PeakKnown && !math.IsNaN(loud.PeakDB) && !math.IsInf(loud.PeakDB, 0) {
			flags, peak = flags|trackGainPeakKnown, float32(loud.PeakDB)
		}
	}
	if line {
		flags |= trackGainLine
	}
	off := int64(ch) * trackGainRecordSize
	seq := &st.seq[ch]
	st.serial[ch]++
	var b [trackGainRecordSize]byte
	*seq |= 1
	binary.LittleEndian.PutUint32(b[:4], *seq)
	if _, err := st.f.WriteAt(b[:4], off); err != nil {
		return err
	}
	binary.LittleEndian.PutUint32(b[4:], flags)
	binary.LittleEndian.PutUint32(b[8:], uint32(ch+1))
	binary.LittleEndian.PutUint32(b[12:], st.serial[ch])
	binary.LittleEndian.PutUint32(b[16:], math.Float32bits(lufs))
	binary.LittleEndian.PutUint32(b[20:], math.Float32bits(peak))
	binary.LittleEndian.PutUint64(b[24:], trackGainMonoNS())
	if _, err := st.f.WriteAt(b[4:], off+4); err != nil {
		return err
	}
	*seq++
	if *seq == 0 {
		*seq = 2
	}
	binary.LittleEndian.PutUint32(b[:4], *seq)
	_, err := st.f.WriteAt(b[:4], off)
	if err == nil {
		st.feedAt[ch] = trackGainNow()
	}
	return err
}

// trackGainLibraryFor opens, read only, the library whose Information.uuid is uuid among libs.
func trackGainLibraryFor(ctx context.Context, libs []string, uuid string) (*sql.DB, string) {
	for _, lib := range libs {
		if st, err := os.Stat(lib); err != nil || !st.Mode().IsRegular() {
			continue
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: lib}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(200)")
		if err != nil {
			continue
		}
		db.SetMaxOpenConns(1)
		var got string
		if db.QueryRowContext(ctx, "SELECT uuid FROM Information LIMIT 1").Scan(&got) == nil && got == uuid {
			return db, lib
		}
		db.Close()
	}
	return nil, ""
}

// trackGainFound is what the load of a track resolved to.
type trackGainFound struct {
	loud  *analyzer.TrackLoudness // sidecar reading, else the overview estimate, else nil
	key   trackGainKey            // the library row, when there is one
	file  string                  // the row's local file, when the loudness-only analysis may read it
	need  bool                    // loud is not a valid sidecar reading: measure file
	check bool                    // loud was found by the file alone (track_gain_refind.go): measure file all the same
	waits bool                    // a streamed track whose stream-overview pass will bring the reading (track_gain_stream.go)
}

// trackGainRowFile is the local file of a Track row of the library at lib (its m.db), or "" when the row has
// none, names a streaming track, or points outside the data and media roots.
func (s *Server) trackGainRowFile(ctx context.Context, db *sql.DB, lib string, id int64) string {
	var p string
	if db.QueryRowContext(ctx, "SELECT coalesce(path,'') FROM Track WHERE id=?", id).Scan(&p) != nil {
		return ""
	}
	return s.trackGainTrackFile(filepath.Dir(filepath.Dir(lib)), p)
}

// trackGainTrackFile resolves Track.path (relative to the library's "Engine Library" folder, or absolute) to an
// audio file inside the data or media roots, or "" for anything else. The row is untrusted input: "..", a symlink
// or a streaming name never leads outside the two roots.
func (s *Server) trackGainTrackFile(libDir, p string) string {
	if p == "" || strings.ContainsRune(p, 0) || strings.Contains(p, "://") {
		return ""
	}
	full := p
	if !filepath.IsAbs(p) {
		full = filepath.Join(libDir, p)
	}
	full = filepath.Clean(full)
	for _, root := range []string{s.shadow.dataRoot, s.shadow.mediaRoot} {
		if regularAudioFileWithinRoot(full, root) {
			return full
		}
	}
	return ""
}

// trackGainFATTime checks the filesystem of the audio itself, not the library or mount name. Tests can stand in for a FAT card.
var trackGainFATTime = func(file string) bool {
	var fs unix.Statfs_t
	if runtime.GOOS != "linux" || unix.Statfs(file, &fs) != nil {
		return false
	}
	return fs.Type == 0x4d44 || fs.Type == 0x2011bab0 // MSDOS_SUPER_MAGIC, EXFAT_SUPER_MAGIC
}

func trackGainValidFor(e analyzer.LoudnessEntry, fi os.FileInfo, file string) bool {
	return e.ValidFor(fi, false) || e.ValidFor(fi, true) && trackGainFATTime(file)
}

// trackGainReading says whether the sidecar holds a reading for the track that still stands for its file.
func trackGainReading(key trackGainKey, file string) (*analyzer.TrackLoudness, bool) {
	if e, ok := trackGainEntry(key, file); ok {
		return &e.TrackLoudness, true
	}
	return nil, false
}

func trackGainEntry(key trackGainKey, file string) (analyzer.LoudnessEntry, bool) {
	e, ok := analyzer.LookupLoudnessEntry(key.uuid, key.id)
	if ok && file != "" {
		if fi, err := os.Stat(file); err == nil && !trackGainValidFor(e, fi, file) {
			ok = false // the file is not the one that was measured
		}
	}
	return e, ok
}

// trackGainResolve finds what is known about a track's level: the sidecar first, then the overview of the row.
// need is set when a loudness-only measurement of the row's file is worth queuing.
func (s *Server) trackGainResolve(ctx context.Context, db *sql.DB, lib string, key trackGainKey, file string) trackGainFound {
	f := trackGainFound{key: key, file: file}
	if e, ok := trackGainEntry(key, file); ok {
		f.loud, f.check = &e.TrackLoudness, e.Guess && file != ""
		return f
	}
	// A streamed row whose audio stream-sync decoded for its overview gets that pass's loudness reading (the overview
	// may be scaled for drawing and is then no level to estimate from).
	if db != nil && s.streamOverviewLoudnessFor(ctx, db, lib, key, file) {
		if l, ok := trackGainReading(key, file); ok {
			f.loud = l
			return f
		}
	}
	if db != nil {
		f.loud = overviewLoudness(ctx, db, key.id)
	}
	f.need = file != ""
	return f
}

// trackGainByID resolves a load that names its database and track id.
func (s *Server) trackGainByID(ctx context.Context, uuid string, id int64) trackGainFound {
	key := trackGainKey{uuid, id}
	db, lib := trackGainLibraryFor(ctx, streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot), uuid)
	if db == nil {
		f := trackGainFound{key: key}
		f.loud, _ = trackGainReading(key, "")
		return f
	}
	defer db.Close()
	return s.trackGainResolve(ctx, db, lib, key, s.trackGainRowFile(ctx, db, lib, id))
}

// trackLoudnessFor finds what is known about a track's level: sidecar first, then the overview of the row.
func (s *Server) trackLoudnessFor(ctx context.Context, uuid string, trackID int64) *analyzer.TrackLoudness {
	return s.trackGainByID(ctx, uuid, trackID).loud
}

// overviewLoudness estimates a track's level from the overview of its PerformanceData row.
func overviewLoudness(ctx context.Context, db *sql.DB, trackID int64) *analyzer.TrackLoudness {
	var blob []byte
	if err := db.QueryRowContext(ctx, "SELECT substr(overviewWaveFormData,1,1048577) FROM PerformanceData WHERE trackId=?", trackID).Scan(&blob); err != nil || len(blob) < 4 {
		return nil
	}
	raw, err := enginedb.QUncompress(blob, 1<<20)
	if err != nil {
		return nil
	}
	bins, err := analyzer.ParseOverview(raw)
	if err != nil {
		return nil
	}
	lufs, ok := analyzer.OverviewTrackLUFS(bins) // the model plus its measured bias
	if !ok {
		return nil
	}
	return &analyzer.TrackLoudness{LUFS: lufs, Source: analyzer.LoudnessOverview}
}

const trackGainRawMax = 1024

// trackGainNameVariants lists the spellings of a name Engine reports (plain and URL-escaped, NFC and as given).
func trackGainNameVariants(raw string) []string {
	var out []string
	add := func(v string) {
		if v == "" || strings.ContainsRune(v, 0) {
			return
		}
		for _, w := range []string{v, norm.NFC.String(v)} {
			for _, have := range out {
				if have == w {
					w = ""
					break
				}
			}
			if w != "" {
				out = append(out, w)
			}
		}
	}
	raw = strings.TrimSpace(raw)
	add(raw)
	if un, err := url.PathUnescape(raw); err == nil && un != raw {
		add(un)
	}
	return out
}

func trackGainDotDot(p string) bool {
	for _, c := range strings.Split(filepath.ToSlash(p), "/") {
		if c == ".." {
			return true
		}
	}
	return false
}

// trackGainFiles finds the files on this deck that a deck's TrackNetworkPath or TrackUri can name. Several can come back
// (the same relative path on two volumes); the library row decides. Names with ".." are refused.
func (s *Server) trackGainFiles(names ...string) []string {
	dataRoot, mediaRoot := s.shadow.dataRoot, s.shadow.mediaRoot
	var out []string
	add := func(f string) {
		if f == "" || trackGainDotDot(f) {
			return
		}
		f = filepath.Clean(f)
		for _, have := range out {
			if have == f {
				return
			}
		}
		if regularAudioFile(f) {
			out = append(out, f)
		}
	}
	vols, _ := os.ReadDir(mediaRoot)
	for _, raw := range names {
		for _, v := range trackGainNameVariants(raw) {
			switch {
			case strings.HasPrefix(v, "net://"):
				rest := strings.TrimPrefix(v, "net://")
				if trackGainDotDot(rest) {
					continue
				}
				add(resolveNetPathFile(v, dataRoot, mediaRoot, false))
				// The part after the host may start with a volume name or not: try every tail on every volume.
				comps := strings.Split(rest, "/")
				for i := 1; i < len(comps); i++ {
					tail := strings.Join(comps[i:], "/")
					if tail == "" || strings.HasPrefix(tail, "/") {
						continue
					}
					for _, vol := range vols {
						if vol.IsDir() {
							add(filepath.Join(mediaRoot, vol.Name(), tail))
						}
					}
					add(filepath.Join(dataRoot, tail))
				}
			case strings.HasPrefix(v, "file://"):
				if u, err := url.Parse(v); err == nil {
					add(u.Path)
				}
			case strings.HasPrefix(v, "/"):
				add(v)
			}
		}
	}
	return out
}

func trackGainPathKey(p string) string { return norm.NFC.String(filepath.Clean(p)) }

// trackGainByPath finds the library row of a local file when the deck's TrackUri has no database and id. A library
// matches when a Track.path, resolved against its "Engine Library" folder, is the file. tid (Engine's TrackId, when it
// gave one) picks between rows and is noted when it differs; the path alone identifies a file.
func (s *Server) trackGainByPath(ctx context.Context, net, uri, tid string) (found trackGainFound, src string) {
	files := s.trackGainFiles(net, uri)
	if len(files) == 0 {
		return trackGainFound{}, "no file"
	}
	want := map[string]bool{}
	paths, base := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		want[trackGainPathKey(f)] = true
		for _, v := range []string{f, norm.NFC.String(f), norm.NFD.String(f)} {
			paths[v], base[filepath.Base(v)] = true, true
		}
	}
	var tidNum int64
	if m := strings.TrimLeft(tid, " "); m != "" {
		n := 0
		for n < len(m) && m[n] >= '0' && m[n] <= '9' {
			n++
		}
		tidNum, _ = strconv.ParseInt(m[:n], 10, 64)
	}
	for _, mdb := range streamedRowLibraries(s.shadow.dataRoot, s.shadow.mediaRoot) {
		if st, err := os.Stat(mdb); err != nil || !st.Mode().IsRegular() {
			continue
		}
		libDir := filepath.Dir(filepath.Dir(mdb)) // .../Engine Library
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: mdb}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(200)")
		if err != nil {
			continue
		}
		db.SetMaxOpenConns(1)
		var hits []int64
		hitFile := map[int64]string{}
		// Both columns have an index in Engine's libraries. A search inside the paths went through every path of a big library
		// at each load, and a reader keeps Engine's writes to that drive waiting.
		look := func(column, value string) {
			rows, err := db.QueryContext(ctx, "SELECT id, coalesce(path,'') FROM Track WHERE "+column+" = ? LIMIT 200", value)
			if err != nil {
				return
			}
			defer rows.Close()
			for rows.Next() {
				var id int64
				var p string
				if rows.Scan(&id, &p) != nil || p == "" || hitFile[id] != "" {
					continue
				}
				full := p
				if !filepath.IsAbs(p) {
					full = filepath.Join(libDir, p)
				}
				if want[trackGainPathKey(full)] {
					hits = append(hits, id)
					hitFile[id] = filepath.Clean(full)
				}
			}
		}
		for p := range paths {
			look("path", p)
			if rel, err := filepath.Rel(libDir, p); err == nil {
				look("path", filepath.ToSlash(rel))
			}
		}
		for b := range base {
			look("filename", b)
		}
		if len(hits) == 0 {
			db.Close()
			continue
		}
		id, note := hits[0], ""
		for _, f := range hits {
			if tidNum > 0 && f == tidNum {
				id = f
			}
		}
		if tidNum > 0 && id != tidNum {
			note = fmt.Sprintf(" (TrackId %d differs)", tidNum)
		}
		var uuid string
		if db.QueryRowContext(ctx, "SELECT uuid FROM Information LIMIT 1").Scan(&uuid) != nil || uuid == "" {
			db.Close()
			continue
		}
		// The file is the one the deck named, which this row lists; the roots check keeps a row from leading elsewhere.
		file := ""
		for _, root := range []string{s.shadow.dataRoot, s.shadow.mediaRoot} {
			if regularAudioFileWithinRoot(hitFile[id], root) {
				file = hitFile[id]
				break
			}
		}
		f := s.trackGainResolve(ctx, db, mdb, trackGainKey{uuid, id}, file)
		db.Close()
		return f, fmt.Sprintf("path %s/%d%s", uuid, id, note)
	}
	return trackGainFound{}, "no library row"
}

func trackGainTrunc(v string) string {
	if len(v) <= 200 {
		return v
	}
	v = v[:200]
	for !utf8.ValidString(v) && len(v) > 0 {
		v = v[:len(v)-1]
	}
	return v + "..."
}

type trackGainReply struct {
	Deck   int     `json:"deck"`
	Known  bool    `json:"known"` // the deck's track has a loudness in the feed
	Line   bool    `json:"line"`
	Source string  `json:"source,omitempty"`
	LUFS   float64 `json:"lufs,omitempty"`
	PeakDB float64 `json:"peakDb,omitempty"`
}

func (s *Server) trackGainPost(w http.ResponseWriter, r *http.Request) {
	if trackGainRefuse(w) {
		return
	}
	q := r.URL.Query()
	deck, err := strconv.Atoi(q.Get("deck"))
	if err != nil || deck < 1 || deck > 4 {
		fail(w, http.StatusBadRequest, errors.New("invalid deck"))
		return
	}
	if v := q.Get("line"); v != "" && v != "0" && v != "1" {
		fail(w, http.StatusBadRequest, errors.New("invalid line"))
		return
	}
	play := -1
	if q.Has("play") {
		if play, err = strconv.Atoi(q.Get("play")); err != nil || play < trackGainStopped || play > trackGainLoading {
			fail(w, http.StatusBadRequest, errors.New("invalid play"))
			return
		}
	}
	line := q.Get("line") == "1"
	ch := deck - 1
	st := &trackGainState

	// The tick's own repeat of a deck's play state: nothing else changed, so the feed is not written.
	if play >= 0 && !q.Has("line") && !q.Has("trackId") && !q.Has("net") && !q.Has("uri") && q.Get("clear") != "1" {
		st.Lock()
		again := st.play[ch] == trackGainLoading && play == trackGainStopped && st.held[ch] != nil
		trackGainSetPlayLocked(ch, play)
		if again {
			// The deck has loaded the track it held: its uri is the same, so the tick names no track. This is the next load that the
			// reading which came while the deck played was kept for.
			st.loud[ch], st.held[ch], st.measure[ch] = st.held[ch], nil, trackGainMeasureNone
			if err := trackGainFeedWriteLocked(ch, st.loud[ch], st.line[ch]); err != nil {
				log.Printf("track-gain: deck=%d feed: %v", deck, err)
			}
		}
		reply := trackGainReplyLocked(ch, deck)
		st.Unlock()
		respond(w, reply)
		return
	}

	var load uint64
	if q.Get("clear") == "1" || q.Has("trackId") || q.Has("net") || q.Has("uri") {
		st.Lock()
		st.loads[ch]++
		load = st.loads[ch]
		st.Unlock()
	}
	var found trackGainFound
	fresh := false
	src := ""
	if q.Get("clear") == "1" {
		src = "clear"
		fresh = true
	} else if q.Has("trackId") {
		id, err := strconv.ParseInt(q.Get("trackId"), 10, 64)
		uuid := q.Get("databaseUuid")
		if err != nil || id <= 0 || uuid == "" {
			fail(w, http.StatusBadRequest, errors.New("invalid track"))
			return
		}
		fresh = true
		src = fmt.Sprintf("uuid %s/%d", uuid, id)
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		found = s.trackGainByID(ctx, uuid, id)
		cancel()
	} else if q.Has("net") || q.Has("uri") {
		// A local file whose TrackUri has no database and id: Engine's TrackNetworkPath (or the URI) names the file.
		fresh = true
		if len(q.Get("net")) > trackGainRawMax || len(q.Get("uri")) > trackGainRawMax || len(q.Get("tid")) > 64 {
			fail(w, http.StatusBadRequest, errors.New("name too long"))
			return
		}
		if key, ok := streamedGainKey(q.Get("uri")); ok {
			found, src = s.trackGainByStream(key), fmt.Sprintf("stream %s/%d", key.uuid, key.id)
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			found, src = s.trackGainByPath(ctx, q.Get("net"), q.Get("uri"), q.Get("tid"))
			cancel()
		}
	}

	st.Lock()
	if fresh && st.loads[ch] != load { // the search took so long that the deck holds the next track by now
		reply := trackGainReplyLocked(ch, deck)
		st.Unlock()
		respond(w, reply)
		return
	}
	if play >= 0 {
		trackGainSetPlayLocked(ch, play)
	}
	if fresh {
		st.loud[ch], st.key[ch] = found.loud, found.key
		st.held[ch], st.measure[ch], st.loadAt[ch] = nil, trackGainMeasureNone, trackGainNow()
		if found.waits {
			// The pass may have ended since the look at its queue. It stores the reading before it tells the decks, so a
			// look now, with this deck's entry in place, misses nothing.
			if l, ok := trackGainReading(found.key, ""); ok {
				st.loud[ch], found.waits = l, false
			}
		}
		if found.need || found.waits {
			st.measure[ch] = trackGainMeasureQueued
		}
	}
	st.line[ch] = line
	cur := st.loud[ch]
	reply := trackGainReplyLocked(ch, deck)
	reply.Line = line
	if err := trackGainFeedWriteLocked(ch, cur, line); err != nil {
		st.Unlock()
		log.Printf("track-gain: deck=%d feed: %v", deck, err)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	st.Unlock()
	log.Printf("track-gain: deck=%d line=%v src=%q known=%v source=%s lufs=%.2f net=%q uri=%q tid=%q", deck, line, src, reply.Known, reply.Source, reply.LUFS,
		trackGainTrunc(q.Get("net")), trackGainTrunc(q.Get("uri")), trackGainTrunc(q.Get("tid")))
	// After the deck's state is recorded: a measurement that finishes at once finds the deck's track.
	if fresh && (found.need || found.check) {
		s.trackGainQueue().enqueue(&trackGainJob{key: found.key, file: found.file, check: found.check})
	}
	respond(w, reply)
}

// trackGainReplyLocked describes what the feed carries for channel ch. Caller holds the lock.
func trackGainReplyLocked(ch, deck int) trackGainReply {
	st := &trackGainState
	cur := st.loud[ch]
	reply := trackGainReply{Deck: deck, Known: cur != nil, Line: st.line[ch]}
	if cur != nil {
		reply.Source, reply.LUFS = cur.Source, math.Round(cur.LUFS*100)/100
		if cur.PeakKnown {
			reply.PeakDB = math.Round(cur.PeakDB*100) / 100
		}
	}
	return reply
}
