package webui

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
)

const (
	nextPageRows  = 128
	nextPages     = 16
	nextTextBytes = 1 << 20
	nextIndexTTL  = 90 * time.Second
)

// At most 2,048 source rows and 1 MiB of text shared by all four decks.
// No cursor, SQLite handle, audio data, or provider credentials are retained.
type performanceNextIndex struct {
	mu                 sync.Mutex
	volumes            []performanceNextVolume
	rows               []performanceNextRow
	scores             []performanceNextChoice // pointer-free scratch, owned by mu
	todo               []performanceNextPage
	expires            time.Time
	scanned, textBytes int
	partial            bool
}

type performanceNextVolume struct {
	root, library, db, mount string
	sig                      shadowDBFileID
}

// Unlike interactive library browsing, an optional suggestion must not wait
// up to a second for a writer. Skip busy media and retry on a later poll.
func (v performanceNextVolume) open() (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: v.db}
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=busy_timeout(30)&_pragma=query_only(1)")
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

var performanceNextKeys = func() (keys [24]string) {
	for i := range keys {
		keys[i] = analyzer.KeyFromEngineID(i).Camelot
	}
	return keys
}()

type performanceNextPage struct {
	volume int
	lo, hi int64
	oldest bool
}

type performanceNextRow struct {
	volume                  int
	rel, title, artist, key string
	bpm                     float64
	track, family, by       string
}

func (s *Server) performanceNextPaused(ctx context.Context) bool {
	select {
	case <-s.closed:
		return true
	case <-ctx.Done():
		return true
	default:
	}
	return s.libraryAnalysis != nil && (s.uiBusy() || s.batchLoading())
}

// Only local Engine libraries. Neither an OmniSource web service nor a
// remote mount is an offline fallback. Limit discovery before opening any DB.
func (s *Server) nextVolumes(ctx context.Context) ([]performanceNextVolume, bool) {
	var volumes []performanceNextVolume
	partial := false
	add := func(root, library string) {
		path := filepath.Join(root, library, "Database2", "m.db")
		if ctx.Err() != nil || s.onEjectingDrive(path) {
			return
		}
		if st, err := os.Lstat(root); err != nil || !st.IsDir() || ctx.Err() != nil {
			return
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real != path || ctx.Err() != nil {
			return
		}
		sig := shadowDBIdentity(path)
		if !sig.ok || sig.db.size <= 0 || ctx.Err() != nil {
			return
		}
		for _, v := range volumes {
			if v.sig.db == sig.db {
				return
			}
		}
		volumes = append(volumes, performanceNextVolume{root, library, path, s.mountOf(root), sig})
	}
	if data := s.internalDataRoot(); data != "" {
		add(data, "Engine Library")
		add(data, "AppDataUser/AIR Music Technology/Engine/Engine Library")
		add(filepath.Join(data, dropDir), "Engine Library")
	}
	if ctx.Err() != nil {
		return nil, true
	}
	media := s.mediaRoot()
	dir, err := os.Open(media)
	if err == nil {
		if ctx.Err() != nil {
			dir.Close()
			return nil, true
		}
		entries, _ := dir.ReadDir(65)
		dir.Close()
		if ctx.Err() != nil {
			return nil, true
		}
		if len(entries) > 64 {
			entries = entries[:64]
			partial = true
		}
		devices := mountDevices()
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			root := filepath.Join(media, e.Name())
			if dev := devices[root]; dev != "" && !strings.HasPrefix(dev, "/dev/") {
				continue
			}
			// The three internal roots also count. Don't stat a ninth drive.
			if len(volumes) >= 8 || ctx.Err() != nil {
				partial = true
				break
			}
			add(root, "Engine Library")
		}
	}
	slices.SortFunc(volumes, func(a, b performanceNextVolume) int { return strings.Compare(a.db, b.db) })
	return volumes, partial
}

// Partition the primary-key range instead of scanning or sorting Track. A
// very large collection contributes samples from throughout its import
// history, including the oldest and newest tracks. There is no COUNT/OFFSET.
func (idx *performanceNextIndex) plan(ctx context.Context, s *Server) {
	// Interleave drives so the first poll doesn't only cover the first USB.
	var batches [nextPages][]performanceNextPage
	for i, v := range idx.volumes {
		if s.performanceNextPaused(ctx) || s.onEjectingDrive(v.db) {
			idx.partial = true
			idx.expires = time.Time{}
			return
		}
		db, err := v.open()
		if err != nil {
			idx.incomplete()
			continue
		}
		var lo, hi int64
		err = db.QueryRowContext(ctx, `SELECT COALESCE((SELECT min(id) FROM Track WHERE id>0),0), COALESCE((SELECT max(id) FROM Track),0)`).Scan(&lo, &hi)
		db.Close()
		if err != nil {
			idx.incomplete()
			continue
		}
		if lo <= 0 || hi < lo {
			continue
		}
		quota := nextPages / len(idx.volumes)
		span := hi - lo + 1
		pages := int(min((span-1)/nextPageRows+1, int64(quota)))
		if span > int64(pages*nextPageRows) {
			idx.partial = true
		}
		// Split with quotient and remainder: no multiplication or addition of
		// large IDs beyond the largest rowid, even on a 32-bit machine.
		for n := 0; n < pages; n++ {
			size := span / int64(pages)
			if int64(n) < span%int64(pages) {
				size++
			}
			end := lo + (size - 1)
			batches[n] = append(batches[n], performanceNextPage{i, lo, end, n == 0 && pages > 1})
			if end == hi {
				break
			}
			lo = end + 1
		}
	}
	for _, batch := range batches {
		idx.todo = append(idx.todo, batch...)
	}
}

func (idx *performanceNextIndex) refresh(ctx context.Context, s *Server) {
	vols, partial := s.nextVolumes(ctx)
	// A slow mount may have consumed the request budget. Never replace a
	// good index with a cancelled, incomplete discovery pass.
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	if !now.Before(idx.expires) || !slices.Equal(vols, idx.volumes) {
		idx.volumes = vols
		idx.rows = nil
		if len(vols) == 0 {
			idx.scores = nil
		}
		idx.todo = nil
		idx.scanned, idx.textBytes = 0, 0
		idx.partial = partial
		idx.expires = now.Add(nextIndexTTL)
		idx.plan(ctx, s)
	} else if partial {
		idx.partial = true
	}
	// Stay off the audio/transport paths, stop at a load or eject, and advance
	// by only a few small queries per poll. Never hold SQLite while yielding.
	until := time.Now().Add(180 * time.Millisecond)
	for n := 0; n < 4 && len(idx.todo) > 0; n++ {
		if s.performanceNextPaused(ctx) || time.Now().After(until) {
			break
		}
		page := idx.todo[0]
		v := idx.volumes[page.volume]
		if s.onEjectingDrive(v.db) {
			break
		}
		if !idx.readPage(ctx, page) {
			idx.incomplete()
		}
		idx.todo = idx.todo[1:]
		if len(idx.todo) > 0 && s.libraryAnalysis != nil {
			if active, _ := s.deckBusy(""); active || !s.decksKnown() {
				if waitLibraryAnalysis(ctx, 3*time.Millisecond) != nil {
					break
				}
			}
		}
	}
}

// Retry a temporarily busy library earlier than a healthy one.
func (idx *performanceNextIndex) incomplete() {
	idx.partial = true
	if retry := time.Now().Add(5 * time.Second); retry.Before(idx.expires) {
		idx.expires = retry
	}
}

// Keep filtering inside the SELECT list, not the WHERE. Even a library
// containing only streamed tracks must return after one bounded page.
const performanceNextSQL = `SELECT CASE WHEN isAnalyzed=1 AND COALESCE(isAvailable,1)=1
 AND COALESCE(streamingSource,'')='' AND (COALESCE(uri,'')='' OR uri LIKE 'file://%')
 AND length(cast(path as blob))<=768 THEN path ELSE '' END,
 COALESCE(substr(title,1,160),''), COALESCE(substr(artist,1,112),''),
 COALESCE(NULLIF(bpmAnalyzed,0),bpm,0), COALESCE(key,-1)
 FROM Track WHERE id BETWEEN ? AND ? ORDER BY id`

func (idx *performanceNextIndex) readPage(ctx context.Context, page performanceNextPage) bool {
	vol := idx.volumes[page.volume]
	db, err := vol.open()
	if err != nil {
		return false
	}
	defer db.Close()
	order := " DESC LIMIT ?"
	if page.oldest {
		order = " ASC LIMIT ?"
	}
	rows, err := db.QueryContext(ctx, performanceNextSQL+order, page.lo, page.hi, nextPageRows)
	if err != nil {
		return false
	}
	// Leave the read transaction before doing Unicode or version matching.
	batch := make([]performanceNextRow, 0, nextPageRows)
	for rows.Next() {
		idx.scanned++
		var row performanceNextRow
		var key int
		if rows.Scan(&row.rel, &row.title, &row.artist, &row.bpm, &key) != nil {
			idx.partial = true
			continue
		}
		row.bpm = performanceNextTempo(row.bpm)
		if row.bpm == 0 || row.rel == "" {
			continue
		}
		if key >= 0 && key < len(performanceNextKeys) {
			row.key = performanceNextKeys[key]
		}
		batch = append(batch, row)
	}
	if rows.Close() != nil || rows.Err() != nil {
		return false
	}
	for _, row := range batch {
		path, title, artist := row.rel, row.title, row.artist
		if filepath.IsAbs(path) || strings.Contains(path, "://") || hasControlRune(path) {
			continue
		}
		rel := filepath.Join(vol.library, filepath.FromSlash(path))
		if !filepath.IsLocal(rel) {
			continue
		}
		if _, ok := localCodecs[strings.ToLower(filepath.Ext(rel))]; !ok {
			continue
		}
		if strings.TrimSpace(title) == "" {
			title = strings.TrimSuffix(filepath.Base(rel), filepath.Ext(rel))
		}
		title, artist = mixLabel(title, 160), mixLabel(artist, 112)
		if title == "" {
			continue
		}
		row.volume, row.rel, row.title, row.artist = page.volume, rel, title, artist
		row.track = performanceMixTrack(title, artist)
		row.family = performanceMixFamily(title, artist)
		row.by = performanceMixArtist(artist)
		size := len(rel) + len(title) + len(artist) + len(row.key) + len(row.track) + len(row.family) + len(row.by)
		if size > nextTextBytes-idx.textBytes {
			idx.partial = true
			continue
		}
		idx.rows = append(idx.rows, row)
		idx.textBytes += size
	}
	return true
}
