package webui

// Cache rekordbox's analysis while browsing a computer's track list.
// The native hook fills Engine's rows on its own connection as Engine reads them.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/internal/smbclient"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/offsetengine"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// Use a new cache directory so an upgrade does not reuse the old grids and cues.
var rbxAnalysisDir = "/run/enginex-rbx-analysis-v3"

var (
	rbxCacheMu              sync.Mutex
	rbxCacheSeq             uint64
	rbxCacheUsageDir        string
	rbxCacheUsageBytes      int64
	rbxCacheScannedAt       time.Time
	rbxMaintenanceQueued    bool  // protected by rbxCacheMu
	rbxCacheOrder                 = map[string]uint64{}
	rbxAnalysisCacheBudget  int64 = 32 << 20 // aggregate cap across /run/enginex-rbx-analysis-v3
	rbxAnalysisCacheMinFree int64 = 16 << 20 // free-space floor on /run tmpfs
	rbxAnalysisFreeBytes          = func(dir string) (int64, bool) {
		var st syscall.Statfs_t
		err := syscall.Statfs(dir, &st)
		if errors.Is(err, os.ErrNotExist) {
			err = syscall.Statfs(filepath.Dir(filepath.Clean(dir)), &st)
		}
		if err != nil {
			return 0, false
		}
		return int64(st.Bavail) * int64(st.Bsize), true
	}
)

type rbxInodeKey struct {
	dev uint64
	ino uint64
}

type rbxCacheGroup struct {
	key   string
	id    int64
	paths []string
	size  int64
	mtime time.Time
}

func rbxParseTrackFile(name string) (id int64, isPerf bool, ok bool) {
	for _, ext := range []string{".bin", ".bin.perf", ".bin.source", ".bin.previous", ".cover"} {
		if base, has := strings.CutSuffix(name, ext); has {
			parsed, err := strconv.ParseInt(base, 10, 64)
			if err != nil || parsed <= 0 {
				return 0, false, false
			}
			return parsed, ext == ".bin.perf", true
		}
	}
	return 0, false, false
}

func rbxIsReplayAlias(name string) bool {
	hexPart, ok := strings.CutSuffix(name, ".perf")
	if !ok || len(hexPart) != 40 {
		return false
	}
	for i := 0; i < len(hexPart); i++ {
		c := hexPart[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func rbxAnalysisIDFromPath(out string) int64 {
	if filepath.Clean(filepath.Dir(out)) != filepath.Clean(rbxAnalysisDir) {
		return 0
	}
	base, ok := strings.CutSuffix(filepath.Base(out), ".bin")
	if !ok {
		return 0
	}
	id, err := strconv.ParseInt(base, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func rbxNoteCacheTouchLocked(id int64) {
	if id <= 0 {
		return
	}
	rbxCacheSeq++
	rbxCacheOrder["id:"+strconv.FormatInt(id, 10)] = rbxCacheSeq
}

func rbxTouchAnalysis(id int64) {
	if id <= 0 {
		return
	}
	// The evictor sorts by file mtime first. Playback can update it without
	// waiting behind another track's cache scan or publication.
	now := time.Now()
	_ = os.Chtimes(rbxAnalysisPath(id), now, now)
}

var rbxScanCache = rbxScanCacheLocked

func rbxScanCacheLocked(dir string) ([]*rbxCacheGroup, int64, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	type replayEntry struct {
		name string
		full string
		info os.FileInfo
	}
	var groups []*rbxCacheGroup
	idGroups := map[int64]*rbxCacheGroup{}
	perfInodes := map[rbxInodeKey]int64{}
	var replayFiles []replayEntry
	var totalBytes int64

	groupForID := func(id int64) *rbxCacheGroup {
		if g := idGroups[id]; g != nil {
			return g
		}
		g := &rbxCacheGroup{key: "id:" + strconv.FormatInt(id, 10), id: id}
		idGroups[id] = g
		groups = append(groups, g)
		return g
	}
	addFile := func(g *rbxCacheGroup, full string, info os.FileInfo, countBytes bool) {
		g.paths = append(g.paths, full)
		if countBytes {
			g.size += info.Size()
			totalBytes += info.Size()
		}
		if info.ModTime().After(g.mtime) {
			g.mtime = info.ModTime()
		}
	}

	for _, e := range entries {
		name := e.Name()
		if name == "build" || name == "rowmap" || name == "rowmap.tmp" || name == ".loading" || name == "names" || strings.HasSuffix(name, ".tmp") {
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		full := filepath.Join(dir, name)
		if id, isPerf, ok := rbxParseTrackFile(name); ok {
			g := groupForID(id)
			addFile(g, full, info, true)
			if isPerf {
				if sys, ok := info.Sys().(*syscall.Stat_t); ok && sys != nil {
					perfInodes[rbxInodeKey{dev: uint64(sys.Dev), ino: uint64(sys.Ino)}] = id
				}
			}
		} else if rbxIsReplayAlias(name) {
			replayFiles = append(replayFiles, replayEntry{name: name, full: full, info: info})
		}
	}

	for _, rf := range replayFiles {
		if sys, ok := rf.info.Sys().(*syscall.Stat_t); ok && sys != nil {
			if id, matched := perfInodes[rbxInodeKey{dev: uint64(sys.Dev), ino: uint64(sys.Ino)}]; matched {
				addFile(idGroups[id], rf.full, rf.info, false)
				continue
			}
		}
		g := &rbxCacheGroup{
			key:   "replay:" + rf.name,
			paths: []string{rf.full},
			size:  rf.info.Size(),
			mtime: rf.info.ModTime(),
		}
		groups = append(groups, g)
		totalBytes += rf.info.Size()
	}

	namesDir := filepath.Join(dir, "names")
	sizeDirs, err := os.ReadDir(namesDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, err
	}
	for _, sd := range sizeDirs {
		if !sd.IsDir() {
			continue
		}
		sdPath := filepath.Join(namesDir, sd.Name())
		files, err := os.ReadDir(sdPath)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		if len(files) == 0 {
			_ = os.Remove(sdPath)
			continue
		}
		for _, f := range files {
			if !f.Type().IsRegular() || strings.HasSuffix(f.Name(), ".tmp") {
				continue
			}
			info, err := f.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, 0, err
			}
			if !info.Mode().IsRegular() {
				continue
			}
			full := filepath.Join(sdPath, f.Name())
			b, err := os.ReadFile(full)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, 0, err
			}
			if parsedID, perr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); perr == nil && parsedID > 0 {
				if g := idGroups[parsedID]; g != nil {
					addFile(g, full, info, true)
					continue
				}
			}
			g := &rbxCacheGroup{
				key:   "name:" + sd.Name() + "/" + f.Name(),
				paths: []string{full},
				size:  info.Size(),
				mtime: info.ModTime(),
			}
			groups = append(groups, g)
			totalBytes += info.Size()
		}
	}
	return groups, totalBytes, nil
}

func rbxEvictGroupLocked(g *rbxCacheGroup) bool {
	removed := true
	for _, p := range g.paths {
		if strings.HasSuffix(p, ".bin") {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				removed = false
			}
		}
	}
	for _, p := range g.paths {
		if !strings.HasSuffix(p, ".bin") {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				removed = false
			}
			if parent := filepath.Dir(p); filepath.Base(filepath.Dir(parent)) == "names" {
				_ = os.Remove(parent)
			}
		}
	}
	delete(rbxCacheOrder, g.key)
	return removed
}

// rbxLoadedProvider lists the gateway tracks loaded on a deck; the cache never evicts them
// (a playing track lost its grid and Performance data to browsing). Set by newTidalGateway;
// one gateway per process, so the last one set wins.
var rbxLoadedProvider atomic.Pointer[func() map[int64]bool]

func (g *tidalGateway) rbxLoadedIDs() map[int64]bool {
	loaded := make(map[int64]bool)
	if g == nil || g.s == nil || g.s.shadow == nil {
		return loaded
	}
	g.s.shadow.mu.Lock()
	defer g.s.shadow.mu.Unlock()
	for _, decks := range [][]deckState{g.s.shadow.own, g.s.shadow.clockDecks} {
		for _, d := range decks {
			if id, ok := gatewayTrackID(d.Net); ok {
				loaded[id] = true
			}
		}
	}
	return loaded
}

// Called under rbxCacheMu. Unknown free space never licenses a write or eviction.
func rbxCacheFree(need int64) (fits, known bool) {
	if rbxAnalysisCacheMinFree <= 0 || rbxAnalysisFreeBytes == nil {
		return true, true
	}
	free, ok := rbxAnalysisFreeBytes(rbxAnalysisDir)
	return ok && free >= rbxAnalysisCacheMinFree && need <= free-rbxAnalysisCacheMinFree, ok
}

// Replacements and failed writes are charged conservatively: the hook can keep
// a hard link to the previous .perf inode. Only a scan can safely refund it.
func rbxReserveAccountedLocked(need int64) bool {
	if need <= 0 || rbxCacheUsageDir != rbxAnalysisDir ||
		rbxAnalysisCacheBudget > 0 && need > rbxAnalysisCacheBudget-rbxCacheUsageBytes {
		return false
	}
	if fits, _ := rbxCacheFree(need); !fits {
		return false
	}
	rbxCacheUsageBytes += need
	return true
}

// A succession of cache-hit loads may never run another publisher. When an
// edit needs space, reconcile once off the request path so a later load can
// actually retry. No per-track queue, timer, or network session is retained.
// Caller holds rbxCacheMu. The worker does not consume the pending fingerprint.
func rbxQueueMaintenanceLocked(keepID, need int64) {
	if rbxMaintenanceQueued || (rbxAnalysisCacheBudget > 0 && need > rbxAnalysisCacheBudget) {
		return
	}
	rbxMaintenanceQueued = true
	dir := rbxAnalysisDir
	rbxAnalysisJobs.Add(1)
	go func() {
		defer rbxAnalysisJobs.Done()
		rbxCacheMu.Lock()
		defer rbxCacheMu.Unlock()
		rbxMaintenanceQueued = false
		if rbxAnalysisDir == dir && rbxTrimAnalysisCacheLocked(keepID, need) {
			rbxCacheUsageBytes -= need // this worker never publishes the bytes
		}
	}()
}

func rbxTrimAnalysisCacheLocked(keepID int64, needBytes int64) bool {
	budget := rbxAnalysisCacheBudget
	if needBytes < 0 || (budget > 0 && needBytes > budget) {
		return false
	}
	now := time.Now()
	const reconcileInterval = 30 * time.Second
	if now.Sub(rbxCacheScannedAt) < reconcileInterval && rbxReserveAccountedLocked(needBytes) {
		return true
	}
	groups, totalBytes, err := rbxScanCache(rbxAnalysisDir)
	if err != nil {
		rbxCacheUsageDir = ""
		return false
	}
	free, known := rbxCacheFree(needBytes)
	if !known {
		return false
	}
	fitsBudget := func() bool { return budget <= 0 || needBytes <= budget-totalBytes }
	rbxCacheUsageDir, rbxCacheScannedAt = rbxAnalysisDir, now
	defer func() { rbxCacheUsageBytes = totalBytes }()
	if free && fitsBudget() {
		totalBytes += needBytes
		return true
	}

	var loaded map[int64]bool
	if f := rbxLoadedProvider.Load(); f != nil {
		loaded = (*f)()
	}
	evictable := make([]*rbxCacheGroup, 0, len(groups))
	for _, g := range groups {
		if g.id > 0 {
			if g.id == keepID || loaded[g.id] {
				continue
			}
			if _, active := rbxAnalysing.Load(g.id); active {
				continue
			}
		}
		evictable = append(evictable, g)
	}
	slices.SortFunc(evictable, func(a, b *rbxCacheGroup) int {
		if !a.mtime.Equal(b.mtime) {
			if a.mtime.Before(b.mtime) {
				return -1
			}
			return 1
		}
		return cmp.Or(
			cmp.Compare(rbxCacheOrder[a.key], rbxCacheOrder[b.key]),
			cmp.Compare(a.id, b.id),
			strings.Compare(a.key, b.key),
		)
	})
	// Reclaim a small batch under sustained budget pressure to avoid a scan per insertion.
	var headroom int64
	if needBytes > 0 && !fitsBudget() && needBytes <= budget {
		headroom = min(budget/16, budget-needBytes)
	}
	for _, g := range evictable {
		if !known || (fitsBudget() && free && (headroom == 0 || needBytes <= budget-headroom-totalBytes)) {
			break
		}
		if rbxEvictGroupLocked(g) {
			totalBytes -= g.size
		}
		free, known = rbxCacheFree(needBytes)
	}
	if !known || !free || !fitsBudget() {
		return false
	}
	totalBytes += needBytes
	return true
}

// DropStaleRekordboxAnalysis empties the cache another build of stream-sync left: /run
// outlives a restart, a ready file is never encoded again, and so an update's encoder fix
// did not reach a track cached before it. build names this binary; the cache of an
// unknown build is not trusted. rowmap is the hook's own and stays.
func DropStaleRekordboxAnalysis(build string) {
	rbxCacheMu.Lock()
	defer rbxCacheMu.Unlock()
	stamp := filepath.Join(rbxAnalysisDir, "build")
	if old, err := os.ReadFile(stamp); err == nil && build != "" && string(old) == build {
		rbxTrimAnalysisCacheLocked(0, 0)
		return
	}
	entries, _ := os.ReadDir(rbxAnalysisDir)
	for _, e := range entries {
		if e.Name() != "rowmap" {
			os.RemoveAll(filepath.Join(rbxAnalysisDir, e.Name()))
		}
	}
	clear(rbxCacheOrder)
	rbxCacheUsageDir = ""
	rbxCacheScannedAt = time.Time{}
	if build != "" && os.MkdirAll(rbxAnalysisDir, 0o755) == nil {
		rbxWriteFileAtomic(stamp, []byte(build))
	}
}

// rbxAnalysing are the tracks whose analysis is being read; rbxAnalysisJobs waits for them.
var (
	rbxAnalysing    sync.Map
	rbxAnalysisJobs sync.WaitGroup
)

// rbxAnalysisMagic heads the file: then trackData, overviewWaveFormData, beatData,
// quickCues and loops, each a little-endian uint32 length and its bytes. The
// last byte is EncodePerformance's analysed flag, absent in older files.
const rbxAnalysisMagic = "RBXA1"

const rbxPrefetchBudget = 2 * time.Second

// The newest list replaces any pending work. A single worker can finish
// cancelling an old session before it starts the new list.
type rbxPrefetchQueue struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	pending func()
	running bool
}

func (q *rbxPrefetchQueue) begin() context.Context {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.cancel != nil {
		q.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel, q.pending = cancel, nil
	return ctx
}

func (q *rbxPrefetchQueue) enqueue(ctx context.Context, work func()) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	q.pending = work
	if q.running {
		return
	}
	q.running = true
	rbxAnalysisJobs.Add(1)
	go func() {
		defer rbxAnalysisJobs.Done()
		for {
			q.mu.Lock()
			work := q.pending
			q.pending = nil
			if work == nil {
				q.running = false
				q.mu.Unlock()
				return
			}
			q.mu.Unlock()
			work()
		}
	}()
}

// rbxMarkLoading opens the hook for a while: only a deck's request for a Pro DJ Link track
// does, so a drive's load stays as stock (the hook does not even read then).
func rbxMarkLoading() {
	mark := filepath.Join(rbxAnalysisDir, ".loading")
	if err := os.MkdirAll(rbxAnalysisDir, 0o755); err != nil {
		return
	}
	now := time.Now()
	if os.Chtimes(mark, now, now) != nil {
		_ = os.WriteFile(mark, nil, 0o644)
	}
}

// rbxWriteAnalysis writes track id's analysis (the gateway's id, the one in Engine's uri)
// for rekordbox track tid of the library ip (a computer, or a player's medium), whose audio is file.
// overNFS: the load reached the track over the source's NFS export (rbxPrepare decides it, so this
// job, which outlives the request, reads no share or mount state); only then is the volume asked for
// the owner's grid.
func (g *tidalGateway) rbxWriteAnalysis(id int64, ip string, tid uint32, rbPath, file string, overNFS bool) {
	defer rbxAnalysisJobs.Done()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// A cached analysis stays unless the owner's library row has changed kind since it was written
	// (rb-bridge's background import wrote the Rules 9 grid, or the row no longer holds it): this
	// load then gets the grid the owner's row holds now (rekordbox_owner_grid.go).
	ownerFitted := func() bool { return overNFS && rbxSnapshotFitted(rbxOwnerSnapshot(ctx, ip), ip, rbPath) }
	replace := false
	for {
		replace = false
		if rbxAnalysisReady(id) {
			stamp, _ := os.ReadFile(rbxAnalysisPath(id) + ".source")
			if _, cachedFitted := rbxReadSourceStamp(stamp); ownerFitted() == cachedFitted {
				return
			}
			replace = true
		}
		done, busy := rbxAnalysisClaim(id)
		if done != nil {
			defer done()
			break
		}
		if busy == nil || rbxRunning(file) != nil {
			return // no waiting while the copy is still arriving: the loads that share it answer at once
		}
		// Another job is reading this track: the load's answer waits for it, then looks again.
		select {
		case <-busy:
		case <-ctx.Done():
			return
		}
	}
	defer rbxClaim()()
	rbxSession.Lock()
	link, err := g.s.rbxDial(ctx, ip)
	if err != nil {
		rbxSession.Unlock()
		log.Printf("stream-sync: load track=%d provider=rekordbox step=analysis result=failed error=%v", id, err)
		return
	}
	t, a, source, cut := rbxReadAnalysis(link, tid, rbPath)
	link.Close()
	if cut { // a dropped request is not the track's answer: once more, on a new session
		if again, err := g.s.rbxDial(ctx, ip); err == nil {
			if t2, a2, source2, cut2 := rbxReadAnalysis(again, tid, rbPath); !cut2 {
				t, a, source = t2, a2, source2
			}
			again.Close()
		}
	}
	rbxSession.Unlock()
	rbxHeader(file, &t)
	_, slot := rbxMedia(ip)
	rbxStoreAnalysisAs(id, t, a, source, slot == 0, ownerFitted(), replace)
}

func rbxAnalysisPath(id int64) string {
	return filepath.Join(rbxAnalysisDir, strconv.FormatInt(id, 10)+".bin")
}

// rbxAnalysisClaim marks track id as being read, until done is called. While another job reads it,
// done is nil and busy closes when that job ends.
func rbxAnalysisClaim(id int64) (done func(), busy <-chan struct{}) {
	mine := make(chan struct{})
	if other, running := rbxAnalysing.LoadOrStore(id, mine); running {
		theirs, _ := other.(chan struct{})
		return nil, theirs
	}
	return func() {
		rbxAnalysing.Delete(id)
		close(mine)
	}, nil
}

func rbxAnalysisReady(id int64) bool {
	if id <= 0 {
		return false
	}
	_, err := os.Stat(rbxAnalysisPath(id))
	return err == nil
}

var rbxReplayIndexMu sync.Mutex

// The analyzer is a separate process. Publish the name and full audio size
// before streaming, even when the analysis job has not produced a .perf yet.
func rbxIndexReplay(id int64, rbPath, file string) {
	var size int64
	if copy := rbxRunning(file); copy != nil {
		size = copy.size
	} else if st, err := os.Stat(file); err == nil && st.Mode().IsRegular() {
		size = st.Size()
	}
	name := path.Base(rbxPath(rbPath))
	if size <= 0 || id <= 0 || name == "." || name == "/" {
		return
	}
	dir := filepath.Join(rbxAnalysisDir, "names", strconv.FormatInt(size, 10))
	key := filepath.Join(dir, name)
	rbxReplayIndexMu.Lock()
	defer rbxReplayIndexMu.Unlock()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	entry := strconv.FormatInt(id, 10) + "\n"
	if old, err := os.ReadFile(key); err == nil && string(old) != entry {
		entry = "0\n" // Two sources can have the same filename and size.
	}
	rbxWriteCache(key, []byte(entry))
}

// cut: a waveform request failed and none answered, so the missing waveform says nothing about the track.
func rbxReadAnalysis(link rbxLink, tid uint32, rbPath string) (rekordbox.Track, *rekordbox.Analysis, rbxFingerprint, bool) {
	var meta []prolink.RekordboxItem
	if m, ok := link.(interface {
		Metadata(uint32) ([]prolink.RekordboxItem, error)
	}); ok {
		meta, _ = m.Metadata(tid)
	}
	a, source, cut := rbxAnalysisWithSource(link, tid)
	return rbxTrackFacts(meta, tid, rbPath), a, source, cut
}

func rbxEncodeAnalysis(p enginedb.Performance) []byte {
	var b bytes.Buffer
	b.WriteString(rbxAnalysisMagic)
	for _, blob := range [][]byte{p.TrackData, p.Overview, p.Beats, p.QuickCues, p.Loops} {
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(blob)))
		b.Write(blob)
	}
	if p.Complete {
		b.WriteByte(1)
	} else {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func rbxWritePublishedLocked(out string, id int64, binBytes, perfBytes []byte) bool {
	if !rbxWritePerfAndBin(out, binBytes, perfBytes) {
		return false
	}
	if id > 0 {
		rbxNoteCacheTouchLocked(id)
	}
	return true
}

// fitted: the owner's library row of the track holds rb-bridge's Rules 9 grid (rbxOwnerFitted).
func rbxStoreAnalysis(id int64, t rekordbox.Track, a *rekordbox.Analysis, source rbxFingerprint, replay, fitted bool) {
	rbxStoreAnalysisAs(id, t, a, source, replay, fitted, false)
}

// rbxStoreAnalysisAs with replace publishes over a cached analysis of the other grid kind, keeping
// that one as .previous for the hook, as a refresh does.
func rbxStoreAnalysisAs(id int64, t rekordbox.Track, a *rekordbox.Analysis, source rbxFingerprint, replay, fitted, replace bool) {
	if id <= 0 || !replace && rbxAnalysisReady(id) || t.SampleRate <= 0 || t.SampleCount == 0 {
		return
	}
	if len(a.Beats) > 0 && a.Beats[0].BPM >= 499.5 {
		a.Beats = nil
	}
	if t.BPM == 0 && len(a.Beats) > 0 {
		t.BPM = a.Beats[0].BPM
	}
	// The grid the owner's row holds: exact until rb-bridge's background import wrote the Rules 9
	// grid there (rekordbox_owner_grid.go). This runs in the browse/load analysis job.
	p, err := rbxEncodeFor(fitted, t, a)
	if err != nil || len(p.Beats) == 0 {
		log.Printf("stream-sync: load track=%d provider=rekordbox step=analysis result=none error=%v", id, err)
		return
	}
	out := rbxAnalysisPath(id)
	binBytes := rbxEncodeAnalysis(p)
	var perfBytes []byte
	if replay && p.Complete {
		if perf, err := perfFromBlobs(t.BPM, p.TrackData, p.Beats, p.Overview); err == nil && validPerf(perf) {
			perfBytes = perf
		}
	}
	var sourceBytes []byte
	if source != (rbxFingerprint{}) || fitted || replace {
		sourceBytes = rbxSourceStamp(source, fitted) // a replaced entry's old stamp named the other kind
	}

	rbxCacheMu.Lock()
	var previous []byte
	if replace {
		previous, _ = os.ReadFile(out)
	}
	if !replace && rbxAnalysisReady(id) || !rbxTrimAnalysisCacheLocked(id, int64(len(binBytes)+len(perfBytes)+len(sourceBytes)+len(previous))) {
		rbxCacheMu.Unlock()
		return
	}
	if len(previous) > 0 && !rbxWriteFileAtomic(out+".previous", previous) {
		rbxCacheMu.Unlock()
		return
	}
	if os.MkdirAll(rbxAnalysisDir, 0o755) != nil || !rbxWritePublishedLocked(out, id, binBytes, perfBytes) {
		rbxCacheMu.Unlock()
		return
	}
	if len(sourceBytes) > 0 {
		_ = rbxWriteFileAtomic(out+".source", sourceBytes)
	}
	rbxNoteCacheTouchLocked(id)
	rbxCacheMu.Unlock()

	hot := 0
	for _, cue := range a.Cues {
		if cue.HotCue > 0 {
			hot++
		}
	}
	log.Printf("stream-sync: load track=%d provider=rekordbox step=analysis result=ready rate=%d grid=%d cues=%d hot=%d overview=%d", id, t.SampleRate, len(p.Beats), len(a.Cues), hot, len(p.Overview))
}

func rbxPublishAnalysis(out string, p enginedb.Performance, bpm float64, replay bool) bool {
	binBytes := rbxEncodeAnalysis(p)
	var perfBytes []byte
	if replay && p.Complete {
		if perf, err := perfFromBlobs(bpm, p.TrackData, p.Beats, p.Overview); err == nil && validPerf(perf) {
			perfBytes = perf
		}
	}
	id := rbxAnalysisIDFromPath(out)
	if id > 0 || filepath.Clean(filepath.Dir(out)) == filepath.Clean(rbxAnalysisDir) {
		rbxCacheMu.Lock()
		defer rbxCacheMu.Unlock()
		if !rbxTrimAnalysisCacheLocked(id, int64(len(binBytes)+len(perfBytes))) {
			return false
		}
		if os.MkdirAll(rbxAnalysisDir, 0o755) != nil {
			return false
		}
		if !rbxWritePublishedLocked(out, id, binBytes, perfBytes) {
			return false
		}
		return true
	}
	if os.MkdirAll(filepath.Dir(out), 0o755) != nil {
		return false
	}
	return rbxWritePerfAndBin(out, binBytes, perfBytes)
}

// rbxWritePerfAndBin publishes .bin only after its .perf landed: a .bin without the .perf
// Engine expects next to it is a half-published track. Engine can request OfflineAnalyzer
// even after reading PerformanceData.
func rbxWritePerfAndBin(out string, binBytes, perfBytes []byte) bool {
	if len(perfBytes) > 0 {
		if err := savePerf(out, perfBytes); err != nil {
			// savePerf removed its own temp file; nothing of this publication is on disk.
			log.Printf("stream-sync: rekordbox analysis %s not published: %v", filepath.Base(out), err)
			return false
		}
	}
	if !rbxWriteFileAtomic(out, binBytes) {
		if len(perfBytes) > 0 {
			os.Remove(out + ".perf") // the .perf of a .bin that never landed
		}
		return false
	}
	return true
}

func rbxWriteFileAtomic(out string, b []byte) bool {
	tmp := out + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil || os.Rename(tmp, out) != nil {
		os.Remove(tmp)
		return false
	}
	return true
}

func rbxWriteCache(out string, b []byte) bool {
	cleanDir := filepath.Clean(rbxAnalysisDir)
	cleanOut := filepath.Clean(out)
	rel, err := filepath.Rel(cleanDir, cleanOut)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return rbxWriteFileAtomic(out, b)
	}
	slashRel := filepath.ToSlash(rel)
	if slashRel == "build" || slashRel == "rowmap" || slashRel == ".loading" {
		return rbxWriteFileAtomic(out, b)
	}
	var id int64
	if parsed, _, ok := rbxParseTrackFile(filepath.Base(cleanOut)); ok {
		id = parsed
	} else if strings.HasPrefix(slashRel, "names/") {
		if parsed, perr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); perr == nil && parsed > 0 {
			id = parsed
		}
	}
	rbxCacheMu.Lock()
	defer rbxCacheMu.Unlock()
	if !rbxTrimAnalysisCacheLocked(id, int64(len(b))) {
		return false
	}
	if os.MkdirAll(filepath.Dir(cleanOut), 0o755) != nil {
		return false
	}
	if !rbxWriteFileAtomic(cleanOut, b) {
		return false
	}
	if id > 0 {
		rbxNoteCacheTouchLocked(id)
	}
	return true
}

func rbxCachedPerformance(b []byte) (p enginedb.Performance) {
	b, ok := bytes.CutPrefix(b, []byte(rbxAnalysisMagic))
	if !ok {
		return p
	}
	for _, blob := range []*[]byte{&p.TrackData, &p.Overview, &p.Beats, &p.QuickCues, &p.Loops} {
		if len(b) < 4 {
			return enginedb.Performance{}
		}
		n := binary.LittleEndian.Uint32(b)
		b = b[4:]
		if uint64(n) > uint64(len(b)) {
			return enginedb.Performance{}
		}
		*blob, b = b[:n], b[n:]
	}
	p.Complete = len(b) == 1 && b[0] == 1
	return p
}

// Refresh only the editable sections. The original audio header supplies the
// sample timeline again, so an AAC offset is never applied to an encoded grid.
func (g *tidalGateway) rbxRefresh(ctx context.Context, link rbxLink, ip string, id int64, tid uint32, rbPath string, manifest bool) {
	if ctx.Err() != nil {
		return
	}
	done, _ := rbxAnalysisClaim(id)
	if done == nil {
		return
	}
	defer done()
	out := rbxAnalysisPath(id)
	stamp, _ := os.ReadFile(out + ".source")
	previous, cachedFitted := rbxReadSourceStamp(stamp)
	a, next := rbxReadSourceEdits(link, tid, previous)
	gridChanged := !bytes.Equal(next[:sha256.Size], previous[:sha256.Size])
	cuesChanged := !bytes.Equal(next[sha256.Size:], previous[sha256.Size:])
	// The grid follows the owner's library row (rekordbox_owner_grid.go). A browse refresh switches
	// the cached grid when the owner's background import has written (or no longer holds) the
	// Rules 9 grid; the manifest refresh, which the deck waits on, keeps the cached kind.
	fitted := cachedFitted
	if !manifest && ctx.Err() == nil && rbxOwnerKnown(ip) {
		if rbPath == "" {
			rbPath, _ = link.Path(tid)
		}
		fitted = g.rbxOwnerFitted(ctx, ip, rbPath)
	}
	if fitted != cachedFitted {
		gridChanged = true
	}
	if ctx.Err() != nil || (!gridChanged && !cuesChanged) {
		return
	}
	if !gridChanged {
		a.Beats = nil
	}
	if !cuesChanged {
		a.Cues = nil
	}
	if rbPath == "" {
		var err error
		if rbPath, err = link.Path(tid); err != nil {
			return
		}
	}
	info, err := g.rbxRemoteHeader(ctx, ip, rbPath)
	if err != nil || ctx.Err() != nil || info.SampleRate <= 0 || info.Samples == 0 {
		return
	}
	var t rekordbox.Track
	rbxApplyHeader(&t, info)
	if fitted && gridChanged && !manifest {
		// The owner's row was fitted from the export's ANLZ grid with its PQT2 residuals, which the
		// dbserver grid lacks: take the grid from the same files.
		if full := rbxAnalysis(link, tid); full != nil && len(full.Beats) > 0 {
			a.Beats, a.BeatSubUS, a.PQT2Variable = full.Beats, full.BeatSubUS, full.PQT2Variable
		}
	}
	// The manifest refresh keeps the cached kind: it never starts a Rules 9 fit of a newly
	// imported track on a request the deck waits on.
	p, err := rbxEncodeFor(fitted, t, &a)
	if err != nil {
		return
	}
	b, _ := os.ReadFile(out)
	cached := rbxCachedPerformance(b)
	if len(cached.TrackData) == 0 || len(cached.Beats) == 0 || ctx.Err() != nil {
		return
	}
	changed := (gridChanged && !bytes.Equal(cached.Beats, p.Beats)) ||
		(cuesChanged && (!bytes.Equal(cached.QuickCues, p.QuickCues) || !bytes.Equal(cached.Loops, p.Loops)))
	// Do not turn a cached playback request into a maintenance operation. If
	// the publisher is busy or eviction is needed, keep the old fingerprint
	// and retry on a subsequent browse/load.
	if manifest {
		if !rbxCacheMu.TryLock() {
			return
		}
	} else {
		rbxCacheMu.Lock()
	}
	defer rbxCacheMu.Unlock()
	if ctx.Err() != nil {
		return
	}
	admit := func(need int64) bool {
		if manifest {
			if rbxReserveAccountedLocked(need) {
				return true
			}
			rbxQueueMaintenanceLocked(id, need)
			return false
		}
		return rbxTrimAnalysisCacheLocked(id, need)
	}
	if changed {
		if gridChanged {
			cached.Beats = p.Beats
		}
		if cuesChanged {
			cached.QuickCues, cached.Loops = p.QuickCues, p.Loops
		}
		var bpm float64
		if len(a.Beats) > 0 {
			bpm = a.Beats[0].BPM
		}
		binBytes := rbxEncodeAnalysis(cached)
		var perfBytes []byte
		if gridChanged && cached.Complete {
			if perf, err := perfFromBlobs(bpm, cached.TrackData, cached.Beats, cached.Overview); err == nil && validPerf(perf) {
				perfBytes = perf
			}
		}
		need := int64(len(b)) + int64(len(binBytes)) + int64(len(perfBytes)) + int64(len(next)) + 1
		if !admit(need) {
			return
		}
		// Keep the immediate predecessor for the hook's import comparison.
		if !rbxWriteFileAtomic(out+".previous", b) {
			return
		}
		if !rbxWritePublishedLocked(out, id, binBytes, perfBytes) {
			return
		}
		log.Printf("stream-sync: load track=%d provider=rekordbox step=analysis result=refreshed cues=%t grid=%t", id, cuesChanged, gridChanged)
	} else if !admit(int64(len(next)) + 1) {
		return
	}
	if rbxWriteFileAtomic(out+".source", rbxSourceStamp(next, fitted)) {
		rbxNoteCacheTouchLocked(id)
	}
}

// rbxPrefetch runs before publishing the page: Engine snapshots the analysed
// state while it ingests the list and may never read the row again at load.
// Bounded work on one dbserver session keeps slow or large libraries browseable.
func (g *tidalGateway) rbxPrefetch(ctx context.Context, ip string, targets []rbxPrefetchTarget) (ready bool) {
	if _, slot := rbxMedia(ip); slot != 0 || len(targets) == 0 {
		return false // keep the CDJ media load path as before
	}
	ctx, cancel := context.WithTimeout(ctx, rbxPrefetchBudget)
	defer cancel()
	var link rbxLink
	defer func() {
		if link != nil {
			link.Close()
			rbxSession.Unlock()
		}
	}()
	for i, target := range targets {
		if ctx.Err() != nil || i == 48 {
			break
		}
		if rbxAnalysisReady(target.id) {
			rbxTouchAnalysis(target.id)
			ready = true
			continue
		}
		if link == nil {
			if !rbxSession.TryLock() {
				break
			}
			var err error
			link, err = g.s.rbxDial(ctx, ip)
			if err != nil {
				rbxSession.Unlock()
				break
			}
			if _, ok := link.(interface {
				Analysis(uint32, string, string) ([]byte, error)
			}); !ok {
				break
			}
		}
		g.rbxPrefetchTrack(ctx, link, ip, target.id, target.tid)
		ready = rbxAnalysisReady(target.id) || ready
	}
	return ready
}

func (g *tidalGateway) rbxPrefetchTrack(ctx context.Context, link rbxLink, ip string, id int64, tid uint32) {
	rbPath, err := link.Path(tid)
	if err != nil {
		return
	}
	if _, ok := localCodecs[strings.ToLower(path.Ext(rbxPath(rbPath)))]; !ok {
		return
	}
	info, err := g.rbxRemoteHeader(ctx, ip, rbPath)
	if err != nil || info.SampleRate <= 0 || info.Samples == 0 {
		return
	}
	t, a, source, cut := rbxReadAnalysis(link, tid, rbPath)
	rbxApplyHeader(&t, info)
	// Engine fills a row once, from what is here when it reads it. A read that lost the waveform
	// is left out, so the load reads it again instead of filling the row without one (#434).
	if ctx.Err() == nil && !cut {
		if done, _ := rbxAnalysisClaim(id); done != nil {
			rbxStoreAnalysis(id, t, a, source, true, g.rbxOwnerFitted(ctx, ip, rbPath))
			done()
		}
	}
}

func (g *tidalGateway) rbxPrefetchContinue(ctx context.Context, ip string, targets []rbxPrefetchTarget, extra []prolink.RekordboxTrack) {
	var check, marked time.Time
	active := func() bool {
		if ctx.Err() != nil {
			return false
		}
		if time.Now().Before(check) {
			return true
		}
		check = time.Now().Add(500 * time.Millisecond)
		return g.s.rekordboxAvailable(ip)
	}
	step := func(id int64, tid uint32) bool {
		if !active() {
			return false
		}
		// Yield between tracks: foreground listing and loading share this player session.
		for !rbxSession.TryLock() {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(25 * time.Millisecond):
				if !active() {
					return false
				}
			}
		}
		ok := g.rbxPrefetchOne(ctx, ip, id, tid)
		rbxSession.Unlock()
		if !ok {
			return false
		}
		if ctx.Err() == nil && time.Since(marked) >= time.Minute && rbxAnalysisReady(id) {
			rbxMarkLoading()
			marked = time.Now()
		}
		return true
	}
	for _, target := range targets {
		if !step(target.id, target.tid) {
			return
		}
	}
	for _, row := range extra {
		if !active() {
			return
		}
		id := g.addTrack(rbxTrackRef(ip, 0, row))
		if id == 0 {
			continue
		}
		if !step(id, row.ID) {
			return
		}
	}
}

// The playback manifest is the load boundary. Refresh there once per request,
// without repeating dbserver reads for the audio's Range requests.
func (g *tidalGateway) rbxRefreshLoad(ctx context.Context, id int64) {
	ip, tid, ok := g.rekordboxLoaded("streaming://TIDAL/Track/" + strconv.FormatInt(id, 10))
	if _, slot := rbxMedia(ip); !ok || slot != 0 || !rbxAnalysisReady(id) {
		return
	}
	rbxTouchAnalysis(id)
	rbxMarkLoading()
	ctx, cancel := context.WithTimeout(ctx, rbxPrefetchBudget)
	defer cancel()
	if !rbxSession.TryLock() {
		return
	}
	defer rbxSession.Unlock()
	link, err := g.s.rbxDial(ctx, ip)
	if err == nil {
		defer link.Close()
		g.rbxRefresh(ctx, link, ip, id, tid, "", true)
	}
}

// rbxPrefetchOne owns one bounded session. The caller holds rbxSession.
func (g *tidalGateway) rbxPrefetchOne(ctx context.Context, ip string, id int64, tid uint32) bool {
	ctx, cancel := context.WithTimeout(ctx, rbxPrefetchBudget)
	defer cancel()
	link, err := g.s.rbxDial(ctx, ip)
	if err != nil {
		return false
	}
	defer link.Close()
	if _, ok := link.(interface {
		Analysis(uint32, string, string) ([]byte, error)
	}); !ok {
		return false
	}
	if rbxAnalysisReady(id) {
		g.rbxRefresh(ctx, link, ip, id, tid, "", false)
	} else {
		g.rbxPrefetchTrack(ctx, link, ip, id, tid)
	}
	return true
}

func (g *tidalGateway) rbxRemoteHeader(ctx context.Context, ip, rbPath string) (compat.AudioInfo, error) {
	p := rbxPath(rbPath)
	if file, _ := g.s.rbxShareFile(rbPath); file != "" {
		return compat.AudioHeader(file)
	}
	// Try the computer's Pro DJ Link export without starting a staged copy.
	c := rbxNFS(net.ParseIP(ip))
	nfsCtx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	for want := uint32(32 << 10); want <= 2<<20; want *= 4 {
		b, file, err := c.FetchPrefix(nfsCtx, rbxExport, p, want)
		if err != nil {
			break
		}
		info, err := rbxParsePrefix(p, b, int64(file.Size))
		// FLAC's STREAMINFO already gives both values even if the prefix
		// ends before a later metadata block after the cover art.
		if want < file.Size && info.Format == "flac" && info.SampleRate > 0 && info.Samples > 0 {
			return info, nil
		}
		if err == nil || want >= file.Size {
			return info, err
		}
	}
	remote := g.rbxFindSMB(ctx, rbPath)
	if remote == nil {
		return compat.AudioInfo{}, nil
	}
	smb, err := smbclient.Dial(ctx, remote.mount.smbURL(), remote.mount.Username, remote.mount.Password, nil)
	if err != nil {
		return compat.AudioInfo{}, err
	}
	defer smb.Close()
	f, err := smb.Share.Open(remote.path)
	if err != nil {
		return compat.AudioInfo{}, err
	}
	defer f.Close()
	var limit int64 = 32 << 10
	if compat.IsMP4AudioPath(p) {
		limit = 512 << 10
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return compat.AudioInfo{}, err
	}
	return rbxParsePrefix(p, b, remote.info.Size())
}

// rbxTrackFacts reads a track's metadata rows (kind 4 title, 7 artist, 2 album, 0xb
// length in seconds, 0xd tempo times 100, 0xf key).
func rbxTrackFacts(rows []prolink.RekordboxItem, id uint32, rbPath string) rekordbox.Track {
	t := rekordbox.Track{ID: id, Path: rbPath, Title: path.Base(rbxPath(rbPath))}
	for _, it := range rows {
		switch it.Kind & 0xff {
		case 4:
			t.Title = it.Label
		case 7:
			t.Artist = it.Label
		case 2:
			t.Album = it.Label
		case 0xb:
			t.Duration = float64(it.ID)
		case 0xd:
			t.BPM = float64(it.ID) / 100
		case 0xf:
			t.Key = it.Label
		}
	}
	return t
}

const rbxHeadBytes = 512 << 10

// rbxHeader takes the sample rate and length from the file's header: its first bytes
// (waited for while a copy runs), in a file of the real size so the header reads whole.
// Cover art before the audio (a FLAC PICTURE block, an MP3's ID3 tag) can be megabytes, so
// a header that does not read whole is read again from four times as many bytes.
func rbxHeader(file string, t *rekordbox.Track) {
	for want := int64(rbxHeadBytes); ; want *= 4 {
		info, size, err := rbxHead(file, want)
		if err == nil && info.SampleRate > 0 {
			rbxApplyHeader(t, info)
			return
		}
		if size <= 0 || want >= size {
			return
		}
	}
}

func rbxApplyHeader(t *rekordbox.Track, info compat.AudioInfo) {
	t.SampleRate, t.StartOffsetSamples = info.SampleRate, offsetengine.RekordboxOffset(info)
	if info.Duration > 0 {
		t.Duration = info.Duration
	}
	if info.Samples > 0 {
		t.SampleCount = info.Samples
	}
}

// rbxHead reads the header of file from its first want bytes.
func rbxHead(file string, want int64) (compat.AudioInfo, int64, error) {
	size := int64(0)
	src := file
	if cp := rbxRunning(file); cp != nil {
		size, src = cp.size, cp.tmp
		want = min(size, want)
		deadline := time.Now().Add(rbxProbeTime * 5)
		cp.mu.Lock()
		for cp.got < want && !cp.done && time.Now().Before(deadline) {
			cp.mu.Unlock()
			time.Sleep(50 * time.Millisecond)
			cp.mu.Lock()
		}
		cp.mu.Unlock()
	} else if st, err := os.Stat(file); err == nil {
		size = st.Size()
	}
	f, err := os.Open(src)
	if err != nil {
		if f, err = os.Open(file); err != nil {
			return compat.AudioInfo{}, size, err
		}
	}
	head := make([]byte, min(size, want))
	n, _ := f.ReadAt(head, 0)
	f.Close()
	info, err := rbxParsePrefix(file, head[:n], size)
	return info, size, err
}

func rbxParsePrefix(file string, head []byte, size int64) (compat.AudioInfo, error) {
	if compat.IsMP4AudioPath(file) {
		return compat.MP4AudioHeaderPrefix(bytes.NewReader(head), size)
	}
	tmp, err := os.CreateTemp("", "rbx-head-*"+filepath.Ext(file))
	if err != nil {
		return compat.AudioInfo{}, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(head)
	if err == nil {
		err = tmp.Truncate(size)
	}
	tmp.Close()
	if err != nil {
		return compat.AudioInfo{}, err
	}
	return compat.AudioHeader(tmp.Name())
}

// rbxAnalysis is the track's rekordbox analysis over dbserver. rekordbox 7 answers 0x2c04
// with the tag's sections, each behind its little-endian length (padded; the section's own
// length cuts it), read as one analysis file; it has no PQTZ there (status 50), so the grid
// comes from 0x2204 (live probe, rbx-probe mac-run-4). Where 0x2c04 has no waveform the
// scrolling waveform (0x2904) and the preview (0x2004) give one, and where 0x2b04 has no cue
// the plain cue list (0x2104) does (#434): a deck given grid and cues without an overview
// analyses the track itself, and the cues are the ones rekordbox did not hand over.
func rbxAnalysis(link rbxLink, id uint32) *rekordbox.Analysis {
	a, _, _ := rbxAnalysisWithSource(link, id)
	return a
}

func rbxAnalysisWithSource(link rbxLink, id uint32) (*rekordbox.Analysis, rbxFingerprint, bool) {
	if m, ok := link.(interface {
		AnalysisOf(uint32) *rekordbox.Analysis
	}); ok {
		return m.AnalysisOf(id), rbxFingerprint{}, false // a player's medium: its ANLZ files
	}
	a := &rekordbox.Analysis{}
	l, ok := link.(interface {
		Analysis(uint32, string, string) ([]byte, error)
	})
	if !ok {
		return a, rbxFingerprint{}, false
	}
	failed := false
	read := func(tag, file string) {
		b, err := l.Analysis(id, tag, file)
		if err != nil {
			failed = failed || tag[:2] == "PW"
			return
		}
		out := make([]byte, 28, 28+len(b))
		copy(out, "PMAI")
		binary.BigEndian.PutUint32(out[4:], 28)
		for len(b) >= 4+12 {
			n := uint64(binary.LittleEndian.Uint32(b))
			s := b[4:]
			if n > uint64(len(s)) {
				break
			}
			if own := uint64(binary.BigEndian.Uint32(s[8:])); own <= n {
				out = append(out, s[:own]...)
			}
			b = s[n:]
		}
		if len(out) == 28 {
			return
		}
		binary.BigEndian.PutUint32(out[8:], uint32(len(out)))
		if s, err := rekordbox.ParseAnalysis(out); err == nil {
			// A waveform of zeros is how rekordbox answers a track it has not analysed: kept, it
			// would end the questions and publish a flat overview as the complete one.
			s.Waveforms = slices.DeleteFunc(s.Waveforms, func(w rekordbox.Waveform) bool { return !rbxWaveHasData(w) })
			a.Merge(s)
		}
	}
	for _, tf := range [][2]string{{"PQTZ", "DAT"}, {"PCO2", "EXT"}, {"PCOB", "DAT"}} {
		read(tf[0], tf[1])
	}
	// Engine's overview takes the best waveform it is given, so the first tag that answers
	// is enough: each tag asked after it would only add a round trip to the load's wait.
	for _, tf := range rbxWaveTags {
		if read(tf[0], tf[1]); rbxHasWave(a) {
			break
		}
	}
	// A rekordbox that answers status 50 to every tag (reported for 7.3, #434) still has the
	// waveform for the requests a CDJ makes, and a deck given none analyses the track again.
	if !rbxHasWave(a) {
		w, ok, err := rbxFallbackWaveform(link, id)
		if ok {
			a.Waveforms = append(a.Waveforms, w)
		}
		failed = failed || err != nil
	}
	edits, source := rbxReadSourceEdits(link, id, rbxFingerprint{})
	if len(a.Beats) == 0 {
		a.Beats = edits.Beats
	}
	// rekordbox 7 sends its PCO2 sections empty: the cues come only as the cue list.
	if len(a.Cues) == 0 {
		a.Merge(&rekordbox.Analysis{Cues: edits.Cues})
	}
	return a, source, failed && !rbxHasWave(a)
}

type rbxFingerprint [2 * sha256.Size]byte

// Only successful, valid responses replace a field's previous fingerprint.
func rbxReadSourceEdits(link rbxLink, id uint32, source rbxFingerprint) (a rekordbox.Analysis, next rbxFingerprint) {
	next = source
	if l, ok := link.(interface{ BeatGrid(uint32) ([]byte, error) }); ok {
		if b, err := l.BeatGrid(id); err == nil && len(b) >= 36 && (len(b)-20)%16 == 0 {
			beats := rbxBeatGrid(b)
			if beats[0].BPM > 0 && beats[0].BPM < 499.5 {
				a.Beats = beats
				h := sha256.Sum256(b)
				copy(next[:sha256.Size], h[:])
			}
		}
	}
	if cues, hash, ok := rbxReadCues(link, id); ok {
		a.Cues = cues
		copy(next[sha256.Size:], hash[:])
	}
	return a, next
}

// rbxCueList reads 0x2b04's cues as the PCO2 entries of an export give them: per entry
// its little-endian size, the hot cue (0 a memory cue) at 4, 1 cue / 2 loop at 6, start
// and end in ms at 12 and 16, colour ID at 0x22, then the comment's size at 0x48 and its
// UTF-16LE text, the colour code and RGB after it (beat-link's CueList).
func rbxCueList(b []byte) []rekordbox.Cue {
	cues, _ := rbxParseCueList(b)
	return cues
}

func rbxParseCueList(b []byte) ([]rekordbox.Cue, bool) {
	var cues []rekordbox.Cue
	for len(b) >= 0x24 {
		n := int(binary.LittleEndian.Uint32(b))
		if n < 0x24 || n > len(b) {
			break
		}
		e := b[:n]
		b = b[n:]
		if e[6] == 0 && e[4] == 0 || e[4] > 8 { // an empty slot; Engine has hot cues A to H
			continue
		}
		c := rekordbox.Cue{HotCue: uint32(e[4]), Loop: e[6] == 2, TimeMS: binary.LittleEndian.Uint32(e[12:]), EndMS: binary.LittleEndian.Uint32(e[16:]), ColorID: e[0x22], Extended: true}
		if c.TimeMS == 0xffffffff || c.Loop && (c.EndMS == 0xffffffff || c.EndMS < c.TimeMS) {
			continue
		}
		if n > 0x49 {
			cs := int(binary.LittleEndian.Uint16(e[0x48:]))
			if cs >= 2 && 0x4a+cs <= n {
				u := make([]uint16, (cs-2)/2)
				for i := range u {
					u[i] = binary.LittleEndian.Uint16(e[0x4a+2*i:])
				}
				c.Name = string(utf16.Decode(u))
			}
			if q := 0x4e + cs; q+4 <= n {
				c.ColorCode = e[q]
				c.Color = [4]byte{255, e[q+1], e[q+2], e[q+3]}
			}
		}
		cues = append(cues, c)
	}
	// Zero padding after the last entry is fine; any other bytes left mean a cut or foreign list.
	return cues, rbxPadding(b)
}

// rbxBeatGrid reads 0x2204's grid: 20 bytes, then per beat 16 (little-endian beat in the
// bar, tempo times 100, time in ms).
func rbxBeatGrid(b []byte) []rekordbox.Beat {
	var beats []rekordbox.Beat
	for p := 20; p+16 <= len(b); p += 16 {
		beats = append(beats, rekordbox.Beat{Number: binary.LittleEndian.Uint16(b[p:]), BPM: float64(binary.LittleEndian.Uint16(b[p+2:])) / 100, TimeMS: binary.LittleEndian.Uint32(b[p+4:])})
	}
	return beats
}
