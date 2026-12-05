package dbhealer

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const overviewSampleCap = 16

var overviewMigrateBatch func()

type overviewTrackInfo struct {
	hasBlob   bool
	spbLoaded bool
	hasSPB    bool
	spb       float64
}

type overviewFileEntry struct {
	id   int64
	name string
}

type overviewCandidate struct {
	name       string
	dir        string
	files      []overviewFileEntry
	clean      bool
	matchCount int
}

func validOverviewDirName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`) && !strings.HasPrefix(name, ".")
}

func validOverviewHeaderSPB(raw []byte) (float64, bool) {
	if len(raw) < 27 {
		return 0, false
	}
	bins := binary.BigEndian.Uint64(raw[0:8])
	if bins == 0 || bins > 1<<16 || binary.BigEndian.Uint64(raw[8:16]) != bins || uint64(len(raw)) != 24+3*bins+3 {
		return 0, false
	}
	spb := beFloat(raw[16:24])
	if !finite(spb) || spb <= 0 {
		return 0, false
	}
	return spb, true
}

func blobSamplesPerBin(blob []byte) (float64, bool) {
	if len(blob) <= 8 {
		return 0, false
	}
	raw, err := DecodeQCompress(blob)
	if err != nil {
		return 0, false
	}
	return validOverviewHeaderSPB(raw)
}

func readRGBSamplesPerBin(path string) (float64, bool) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() || st.Size() <= 8 || st.Size() > maxBlobSize {
		return 0, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	return blobSamplesPerBin(b)
}

func parseRGBFileID(name string) (int64, bool) {
	if !strings.HasSuffix(name, ".rgb") {
		return 0, false
	}
	stem := strings.TrimSuffix(name, ".rgb")
	id, err := strconv.ParseInt(stem, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != stem {
		return 0, false
	}
	return id, true
}

func siblingDBUUIDs(ctx context.Context, db2Dir string) map[string]bool {
	uuids := map[string]bool{}
	entries, err := os.ReadDir(db2Dir)
	if err != nil {
		return uuids
	}
	for _, ent := range entries {
		name := ent.Name()
		if ent.Type()&os.ModeSymlink != 0 || !ent.Type().IsRegular() || strings.HasPrefix(name, ".") {
			continue
		}
		if strings.EqualFold(name, "m.db") || !strings.HasSuffix(strings.ToLower(name), ".db") {
			continue
		}
		sdb, err := sql.Open("sqlite", fileURI(filepath.Join(db2Dir, name))+"?mode=ro&immutable=1&_pragma=query_only(1)")
		if err != nil {
			continue
		}
		sdb.SetMaxOpenConns(1)
		rows, qerr := sdb.QueryContext(ctx, `SELECT COALESCE(uuid,'') FROM Information`)
		if qerr == nil {
			for rows.Next() {
				var u string
				if rows.Scan(&u) == nil && validOverviewDirName(u) {
					uuids[u] = true
				}
			}
			_ = rows.Close()
		}
		_ = sdb.Close()
	}
	return uuids
}

func loadOverviewTrackState(ctx context.Context, db *sql.DB, curUUID string) (map[int64]overviewTrackInfo, map[string]bool, error) {
	tracks := map[int64]overviewTrackInfo{}
	provenance := map[string]bool{}

	rows, err := db.QueryContext(ctx, `SELECT t.id, CASE WHEN p.overviewWaveFormData IS NOT NULL AND length(p.overviewWaveFormData) > 8 THEN 1 ELSE 0 END, COALESCE(t.originDatabaseUuid,'')
		FROM Track t
		LEFT JOIN PerformanceData p ON p.trackId = t.id
		WHERE t.isAnalyzed = 1 OR (p.overviewWaveFormData IS NOT NULL AND length(p.overviewWaveFormData) > 0)`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id int64
		var hasBlob int
		var origin string
		if err := rows.Scan(&id, &hasBlob, &origin); err != nil {
			_ = rows.Close()
			return nil, nil, err
		}
		if validOverviewDirName(origin) && origin != curUUID {
			provenance[origin] = true
		}
		tracks[id] = overviewTrackInfo{hasBlob: hasBlob != 0}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, err
	}
	_ = rows.Close()

	if orows, oerr := db.QueryContext(ctx, `SELECT DISTINCT COALESCE(originDatabaseUuid,'') FROM Track WHERE originDatabaseUuid IS NOT NULL AND originDatabaseUuid <> ''`); oerr == nil {
		for orows.Next() {
			var u string
			if orows.Scan(&u) == nil && validOverviewDirName(u) && u != curUUID {
				provenance[u] = true
			}
		}
		_ = orows.Close()
	}
	if prows, perr := db.QueryContext(ctx, `SELECT DISTINCT COALESCE(databaseUuid,'') FROM PlaylistEntity WHERE databaseUuid IS NOT NULL AND databaseUuid <> ''`); perr == nil {
		for prows.Next() {
			var u string
			if prows.Scan(&u) == nil && validOverviewDirName(u) && u != curUUID {
				provenance[u] = true
			}
		}
		_ = prows.Close()
	}
	return tracks, provenance, nil
}

func existingCurRGB(curDir string) (present map[int64]bool, exists, empty, ok bool) {
	st, err := os.Lstat(curDir)
	if errors.Is(err, os.ErrNotExist) {
		return map[int64]bool{}, false, true, true
	}
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil, false, false, false
	}
	entries, err := os.ReadDir(curDir)
	if err != nil {
		return nil, true, false, false
	}
	if len(entries) == 0 {
		return map[int64]bool{}, true, true, true
	}
	present = make(map[int64]bool, len(entries))
	for _, ent := range entries {
		if ent.Type()&os.ModeSymlink != 0 || !ent.Type().IsRegular() {
			continue
		}
		id, valid := parseRGBFileID(ent.Name())
		if !valid {
			continue
		}
		if info, ierr := ent.Info(); ierr == nil && info.Mode().IsRegular() && info.Size() > 8 {
			present[id] = true
		}
	}
	return present, true, false, true
}

func validateCandidateDir(ctx context.Context, db *sql.DB, candName, candDir string, tracks map[int64]overviewTrackInfo, existingCur map[int64]bool) (overviewCandidate, bool) {
	st, err := os.Lstat(candDir)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return overviewCandidate{}, false
	}
	entries, err := os.ReadDir(candDir)
	if err != nil || len(entries) == 0 {
		return overviewCandidate{}, false
	}

	candClean := true
	var files []overviewFileEntry
	var withBlob []overviewFileEntry
	suppliesMissing := 0

	for _, ent := range entries {
		if ent.Type()&os.ModeSymlink != 0 || !ent.Type().IsRegular() {
			candClean = false
			continue
		}
		id, validID := parseRGBFileID(ent.Name())
		if !validID {
			candClean = false
			continue
		}
		info, ierr := ent.Info()
		if ierr != nil || !info.Mode().IsRegular() || info.Size() <= 8 {
			candClean = false
			continue
		}
		meta, known := tracks[id]
		if !known {
			candClean = false
			continue
		}
		fe := overviewFileEntry{id: id, name: ent.Name()}
		files = append(files, fe)
		if !existingCur[id] {
			suppliesMissing++
		}
		if meta.hasBlob {
			withBlob = append(withBlob, fe)
		}
	}
	if suppliesMissing == 0 || len(withBlob) == 0 {
		return overviewCandidate{}, false
	}

	sort.Slice(files, func(i, j int) bool { return files[i].id < files[j].id })
	sort.Slice(withBlob, func(i, j int) bool { return withBlob[i].id < withBlob[j].id })

	stmt, err := db.PrepareContext(ctx, `SELECT overviewWaveFormData FROM PerformanceData WHERE trackId=?`)
	if err != nil {
		return overviewCandidate{}, false
	}
	defer stmt.Close()

	loadSPB := func(id int64) (float64, bool) {
		meta := tracks[id]
		if meta.spbLoaded {
			return meta.spb, meta.hasSPB
		}
		var blob []byte
		if qerr := stmt.QueryRowContext(ctx, id).Scan(&blob); qerr == nil {
			meta.spb, meta.hasSPB = blobSamplesPerBin(blob)
		}
		meta.spbLoaded = true
		tracks[id] = meta
		return meta.spb, meta.hasSPB
	}

	sampleCount := len(withBlob)
	if sampleCount > overviewSampleCap {
		sampleCount = overviewSampleCap
	}
	checked := make(map[int]bool, sampleCount)
	verified := 0
	checkEntry := func(idx int) (matched, failed bool) {
		if checked[idx] {
			return false, false
		}
		checked[idx] = true
		f := withBlob[idx]
		ownSPB, hasSPB := loadSPB(f.id)
		if !hasSPB {
			return false, false
		}
		gotSPB, ok := readRGBSamplesPerBin(filepath.Join(candDir, f.name))
		if !ok {
			return false, true
		}
		tol := math.Max(16, ownSPB*0.002)
		if math.Abs(gotSPB-ownSPB) > tol {
			return false, true
		}
		return true, false
	}
	for i := 0; i < sampleCount; i++ {
		if ctx.Err() != nil {
			return overviewCandidate{}, false
		}
		idx := i
		if len(withBlob) > sampleCount {
			idx = i * (len(withBlob) - 1) / (sampleCount - 1)
		}
		matched, failed := checkEntry(idx)
		if failed {
			return overviewCandidate{}, false
		}
		if matched {
			verified++
		}
	}
	// If any sampled track had a corrupt/non-SPB DB blob, scan remaining entries until
	// we have verified up to overviewSampleCap valid SPB pairs (or exhausted withBlob).
	for idx := 0; verified < sampleCount && idx < len(withBlob); idx++ {
		if ctx.Err() != nil {
			return overviewCandidate{}, false
		}
		matched, failed := checkEntry(idx)
		if failed {
			return overviewCandidate{}, false
		}
		if matched {
			verified++
		}
	}
	if verified == 0 {
		return overviewCandidate{}, false
	}

	return overviewCandidate{
		name:       candName,
		dir:        candDir,
		files:      files,
		clean:      candClean,
		matchCount: len(files),
	}, true
}

func selectOverviewWinner(valid []overviewCandidate, provenance map[string]bool, r *Report) (overviewCandidate, bool) {
	if len(valid) == 0 {
		return overviewCandidate{}, false
	}
	best := 0
	for _, c := range valid {
		if c.matchCount > best {
			best = c.matchCount
		}
	}
	var leaders []overviewCandidate
	for _, c := range valid {
		if c.matchCount == best {
			leaders = append(leaders, c)
		}
	}
	if len(leaders) > 1 {
		var prov []overviewCandidate
		for _, c := range leaders {
			if provenance[c.name] {
				prov = append(prov, c)
			}
		}
		if len(prov) > 0 {
			leaders = prov
		}
	}
	if len(leaders) != 1 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("OverviewData: %d candidate directories tie at %d matching tracks; skipped migration", len(leaders), best))
		return overviewCandidate{}, false
	}
	return leaders[0], true
}

// reconcileOverviewDataDir recovers orphaned OverviewData/<oldUuid>/*.rgb
// sidecars created when Engine's Database::resetUuid changed Information.uuid
// without renaming OverviewData/<oldUuid> -> OverviewData/<curUuid>.
func reconcileOverviewDataDir(ctx context.Context, db *sql.DB, db2Dir string, r *Report) {
	if ctx.Err() != nil {
		return
	}
	var curUUID string
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(uuid,'') FROM Information ORDER BY id LIMIT 1`).Scan(&curUUID); err != nil || !validOverviewDirName(curUUID) {
		return
	}

	overviewRoot := filepath.Join(db2Dir, "OverviewData")
	rootSt, err := os.Lstat(overviewRoot)
	if err != nil || rootSt.Mode()&os.ModeSymlink != 0 || !rootSt.IsDir() {
		return
	}
	entries, err := os.ReadDir(overviewRoot)
	if err != nil {
		return
	}
	var candidates []string
	for _, ent := range entries {
		name := ent.Name()
		if ent.Type()&os.ModeSymlink != 0 || !ent.IsDir() || !validOverviewDirName(name) || name == curUUID {
			continue
		}
		candidates = append(candidates, name)
	}
	// Fast O(1) path: no non-current UUID subdirs exist.
	if len(candidates) == 0 {
		return
	}

	siblings := siblingDBUUIDs(ctx, db2Dir)
	filtered := candidates[:0]
	for _, name := range candidates {
		if !siblings[name] {
			filtered = append(filtered, name)
		}
	}
	candidates = filtered
	if len(candidates) == 0 {
		return
	}

	curDir := filepath.Join(overviewRoot, curUUID)
	existingCur, curExists, curEmpty, curOK := existingCurRGB(curDir)
	if !curOK {
		return
	}

	tracks, provenance, err := loadOverviewTrackState(ctx, db, curUUID)
	if err != nil || len(tracks) == 0 {
		return
	}

	missing := 0
	for id := range tracks {
		if !existingCur[id] {
			missing++
		}
	}
	if missing == 0 {
		return
	}

	var valid []overviewCandidate
	for _, candName := range candidates {
		if ctx.Err() != nil {
			return
		}
		if c, ok := validateCandidateDir(ctx, db, candName, filepath.Join(overviewRoot, candName), tracks, existingCur); ok {
			valid = append(valid, c)
		}
	}

	winner, ok := selectOverviewWinner(valid, provenance, r)
	if !ok || ctx.Err() != nil {
		return
	}

	if curEmpty && winner.clean {
		removedEmpty := !curExists
		if curExists {
			if err := os.Remove(curDir); err == nil {
				removedEmpty = true
			}
		}
		if removedEmpty {
			if err := os.Rename(winner.dir, curDir); err == nil {
				r.RGBOverviewsMigrated += len(winner.files)
				log.Printf("dbhealer: migrated OverviewData/%s -> OverviewData/%s (%d files)", winner.name, curUUID, len(winner.files))
				return
			}
		}
	}

	if err := os.MkdirAll(curDir, 0o755); err != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("OverviewData: mkdir %s: %v", curUUID, err))
		return
	}
	migrated := 0
	for i, f := range winner.files {
		if i%64 == 0 && ctx.Err() != nil {
			break
		}
		dst := filepath.Join(curDir, f.name)
		if dstSt, err := os.Lstat(dst); err == nil {
			if dstSt.Mode()&os.ModeSymlink != 0 || !dstSt.Mode().IsRegular() || dstSt.Size() > 8 {
				continue
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			continue
		}
		src := filepath.Join(winner.dir, f.name)
		st, err := os.Lstat(src)
		if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("OverviewData: rename %s: %v", f.name, err))
			continue
		}
		migrated++
		if i%64 == 63 && overviewMigrateBatch != nil {
			overviewMigrateBatch()
		}
	}
	r.RGBOverviewsMigrated += migrated
	if rem, err := os.ReadDir(winner.dir); err == nil && len(rem) == 0 {
		_ = os.Remove(winner.dir)
	}
	if migrated > 0 {
		log.Printf("dbhealer: merged %d OverviewData files from %s into %s", migrated, winner.name, curUUID)
	}
}
