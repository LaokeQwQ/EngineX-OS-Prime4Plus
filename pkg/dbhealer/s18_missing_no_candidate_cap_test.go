package dbhealer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

// #336 S18 (S18-A): missing rows that have no matching candidate on disk (resolveRowCandidate
// returns ok == false) must still count toward the 500 ms cleanPathProbeCap idle probe cap.
// Excluding !ok lookups from cleanSweepElapsed turned bounded mount sweeps on libraries with
// missing files into uncapped full-library sweeps on the first insert and every steady-state
// re-insert afterward.

func seedMissingNoCandidateMount(t *testing.T, totalTracks, dirs int, isMissing func(id int) bool) (string, string) {
	t.Helper()
	_, root, db := testlibrary.Create(t)
	music := filepath.Join(root, "Music")
	for d := 0; d < dirs; d++ {
		if err := os.MkdirAll(filepath.Join(music, fmt.Sprintf("d%02d", d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	var libUUID string
	if err := db.QueryRow(`SELECT COALESCE(uuid,'') FROM Information LIMIT 1`).Scan(&libUUID); err != nil {
		t.Fatal(err)
	}

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed) VALUES(?,?,?,?,?)`)
	if err != nil {
		t.Fatal(err)
	}
	for id := 1; id <= totalTracks; id++ {
		d := (id - 1) % dirs
		base := fmt.Sprintf("track-%05d.mp3", id)
		if isMissing(id) {
			// File intentionally exists nowhere on disk (resolveRowCandidate returns ok=false).
			base = fmt.Sprintf("absent-%05d.mp3", id)
		} else {
			full := filepath.Join(music, fmt.Sprintf("d%02d", d), base)
			if werr := os.WriteFile(full, []byte("a"), 0o644); werr != nil {
				t.Fatal(werr)
			}
		}
		rel := fmt.Sprintf("../Music/d%02d/%s", d, base)
		// Mark one sentinel track analyzed with missing blobs so ReanalysisPending
		// signals when the base heal runs (unanalyzed rows with empty blobs are skipped).
		analyzed := 0
		if id == totalTracks {
			analyzed = 1
		}
		if _, eerr := stmt.Exec(id, rel, base, 1, analyzed); eerr != nil {
			t.Fatal(eerr)
		}
	}
	if err := stmt.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return root, libUUID
}

// On a slow stick the work before the first row can use up the whole cap. The first 64 rows are looked at all the same, so every
// insert gets further than the one before. The sweep used to stop at row 0 at every insert: no moved track was ever found again.
func TestIdleCapLeavesTheFirstRowsOfEveryInsert(t *testing.T) {
	cleanPathProbeCap = time.Nanosecond
	t.Cleanup(func() { cleanPathProbeCap = 500 * time.Millisecond })
	root, libUUID := seedMissingNoCandidateMount(t, 300, 3, func(int) bool { return false })
	last := int64(0)
	for insert := 1; insert <= 8; insert++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		r, err := HealMountDataOnlyContext(ctx, root, 0)
		cancel()
		if err != nil || !r.Healthy {
			t.Fatalf("insert %d: healthy=%v err=%v", insert, r.Healthy, err)
		}
		if _, err := os.Stat(cleanProbeCursorPath(root)); os.IsNotExist(err) && r.ReanalysisPending > 0 {
			return // through all rows, and the rest of the heal ran
		}
		row := readCleanProbeCursor(root, libUUID).lastID
		if row <= last {
			t.Fatalf("insert %d got no further than row %d", insert, last)
		}
		last = row
	}
	t.Fatal("300 rows took more than 8 inserts")
}

func TestS18MissingRowsWithoutCandidateHonorIdleProbeCap(t *testing.T) {
	t.Run("missing-prefix-caps-inside-prefix", func(t *testing.T) {
		total := 50000
		missingPrefix := 10000
		budget := 15 * time.Second
		maxLoop := 96
		if s18RaceDetector {
			// A smaller library under -race, and a cap smaller by as much: how far
			// SQLite gets in 500 ms there depends on whether it is instrumented too
			// (with the cap ignored, f87dc371 swept all 4,000 rows on mount 1).
			// Still a large library: only one of 4,096 rows or more puts the rest of the upkeep off (#505).
			cleanPathProbeCap = 50 * time.Millisecond
			t.Cleanup(func() { cleanPathProbeCap = 500 * time.Millisecond })
			total = 4200
			missingPrefix = 3000
			maxLoop = 960 // a tenth of the time each, so ten times as many
			budget = 60 * time.Second
		}
		root, libUUID := seedMissingNoCandidateMount(t, total, 50, func(id int) bool {
			return id <= missingPrefix
		})

		ctx1, cancel1 := context.WithTimeout(context.Background(), budget)
		t0 := time.Now()
		r1, err := HealMountDataOnlyContext(ctx1, root, 0)
		d1 := time.Since(t0)
		cancel1()
		if err != nil || !r1.Healthy {
			t.Fatalf("insert 1 failed: healthy=%v err=%v", r1.Healthy, err)
		}
		if r1.PathsNormalized != 0 {
			t.Fatalf("insert 1 unexpectedly rewrote %d rows without candidates", r1.PathsNormalized)
		}
		cur1 := readCleanProbeCursor(root, libUUID)
		t.Logf("insert 1: elapsed=%s last_id=%d reanalysis=%d", d1, cur1.lastID, r1.ReanalysisPending)
		if cur1.lastID <= 0 || cur1.lastID >= int64(missingPrefix) {
			t.Fatalf("insert 1 swept past/without cursor (last_id=%d, missingPrefix=%d, reanalysis=%d, elapsed=%s); missing rows without candidate bypassed 500 ms idle cap",
				cur1.lastID, missingPrefix, r1.ReanalysisPending, d1)
		}
		if r1.ReanalysisPending != 0 {
			t.Fatalf("insert 1 did not defer base heal while probe capped (reanalysis=%d)", r1.ReanalysisPending)
		}

		completed := false
		for inserts := 2; inserts <= maxLoop; inserts++ {
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			tN := time.Now()
			rN, err := HealMountDataOnlyContext(ctx, root, 0)
			dN := time.Since(tN)
			cancel()
			if err != nil || !rN.Healthy {
				t.Fatalf("insert %d failed: healthy=%v err=%v", inserts, rN.Healthy, err)
			}
			_, curErr := os.Stat(cleanProbeCursorPath(root))
			curN := readCleanProbeCursor(root, libUUID)
			t.Logf("insert %d: elapsed=%s cursor=%t last_id=%d reanalysis=%d",
				inserts, dN, curErr == nil, curN.lastID, rN.ReanalysisPending)
			if os.IsNotExist(curErr) && rN.ReanalysisPending > 0 {
				completed = true
				break
			}
		}
		if !completed {
			t.Fatalf("resumed sweep did not finish within %d inserts", maxLoop)
		}

		// Steady state: a subsequent insert re-starts at 0 and must also honor
		// the 500 ms idle cap instead of sweeping all missing rows every insert.
		ctxSteady, cancelSteady := context.WithTimeout(context.Background(), budget)
		tS := time.Now()
		rS, err := HealMountDataOnlyContext(ctxSteady, root, 0)
		dS := time.Since(tS)
		cancelSteady()
		if err != nil || !rS.Healthy {
			t.Fatalf("steady insert failed: healthy=%v err=%v", rS.Healthy, err)
		}
		curS := readCleanProbeCursor(root, libUUID)
		t.Logf("steady insert: elapsed=%s last_id=%d reanalysis=%d", dS, curS.lastID, rS.ReanalysisPending)
		if curS.lastID <= 0 || curS.lastID >= int64(missingPrefix) {
			t.Fatalf("steady insert bypassed 500 ms idle cap (last_id=%d, missingPrefix=%d, reanalysis=%d, elapsed=%s)",
				curS.lastID, missingPrefix, rS.ReanalysisPending, dS)
		}
		if rS.ReanalysisPending != 0 {
			t.Fatalf("steady insert ran uncapped base heal (reanalysis=%d)", rS.ReanalysisPending)
		}
	})

	t.Run("50000-track-10000-scattered-missing", func(t *testing.T) {
		if s18RaceDetector {
			t.Skip("50,000-track scattered-missing timing benchmark runs in non-race mode; missing-prefix-caps-inside-prefix covers -race")
		}
		const total = 50000
		const budget = 15 * time.Second
		root, libUUID := seedMissingNoCandidateMount(t, total, 50, func(id int) bool {
			return id%5 == 0 // 10,000 missing rows across all 50 directories
		})

		ctx1, cancel1 := context.WithTimeout(context.Background(), budget)
		t0 := time.Now()
		r1, err := HealMountDataOnlyContext(ctx1, root, 0)
		d1 := time.Since(t0)
		cancel1()
		if err != nil || !r1.Healthy {
			t.Fatalf("insert 1 failed: healthy=%v err=%v", r1.Healthy, err)
		}
		if r1.PathsNormalized != 0 {
			t.Fatalf("insert 1 unexpectedly rewrote %d rows", r1.PathsNormalized)
		}
		cur1 := readCleanProbeCursor(root, libUUID)
		t.Logf("insert 1: elapsed=%s last_id=%d reanalysis=%d", d1, cur1.lastID, r1.ReanalysisPending)
		if cur1.lastID <= 0 || cur1.lastID >= total/2 {
			t.Fatalf("insert 1 swept too far into 50,000-track library without stopping at 500 ms cap (last_id=%d, reanalysis=%d, elapsed=%s)",
				cur1.lastID, r1.ReanalysisPending, d1)
		}
		if r1.ReanalysisPending != 0 {
			t.Fatalf("insert 1 did not defer base heal (reanalysis=%d)", r1.ReanalysisPending)
		}

		completed := false
		for inserts := 2; inserts <= 96; inserts++ {
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			tN := time.Now()
			rN, err := HealMountDataOnlyContext(ctx, root, 0)
			dN := time.Since(tN)
			cancel()
			if err != nil || !rN.Healthy {
				t.Fatalf("insert %d failed: healthy=%v err=%v", inserts, rN.Healthy, err)
			}
			_, curErr := os.Stat(cleanProbeCursorPath(root))
			curN := readCleanProbeCursor(root, libUUID)
			t.Logf("insert %d: elapsed=%s cursor=%t last_id=%d reanalysis=%d",
				inserts, dN, curErr == nil, curN.lastID, rN.ReanalysisPending)
			if os.IsNotExist(curErr) && rN.ReanalysisPending > 0 {
				completed = true
				break
			}
		}
		if !completed {
			t.Fatalf("scattered missing sweep did not finish within 96 inserts")
		}

		// Steady-state next insert must also stop at the 500 ms probe cap.
		ctxSteady, cancelSteady := context.WithTimeout(context.Background(), budget)
		tS := time.Now()
		rS, err := HealMountDataOnlyContext(ctxSteady, root, 0)
		dS := time.Since(tS)
		cancelSteady()
		if err != nil || !rS.Healthy {
			t.Fatalf("steady insert failed: healthy=%v err=%v", rS.Healthy, err)
		}
		curS := readCleanProbeCursor(root, libUUID)
		t.Logf("steady insert: elapsed=%s last_id=%d reanalysis=%d", dS, curS.lastID, rS.ReanalysisPending)
		if curS.lastID <= 0 || curS.lastID >= total || rS.ReanalysisPending != 0 {
			t.Fatalf("steady insert bypassed 500 ms probe cap (last_id=%d, reanalysis=%d, elapsed=%s)",
				curS.lastID, rS.ReanalysisPending, dS)
		}
	})
}

func TestMissingPathProbeYieldsByWorkEvenOnFastStorage(t *testing.T) {
	// Remove wall-clock speed from the test. All rows are unresolved,
	// so the first pass must yield by the miss budget and the next resume.
	previous := cleanPathProbeCap
	cleanPathProbeCap = time.Hour
	t.Cleanup(func() { cleanPathProbeCap = previous })
	root, uuid := seedMissingNoCandidateMount(t, cleanPathMissBudget+512, 8, func(int) bool { return true })
	for pass := 1; pass <= 2; pass++ {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		r, err := HealMountDataOnlyContext(ctx, root, 0)
		cancel()
		if err != nil || !r.Healthy || r.PathsNormalized != 0 {
			t.Fatalf("pass %d: %+v %v", pass, r, err)
		}
		if pass == 1 {
			cur := readCleanProbeCursor(root, uuid)
			if cur.lastID < cleanPathMissBudget || cur.lastID >= cleanPathMissBudget+64 || r.ReanalysisPending != 0 {
				t.Fatalf("first pass did not yield: id=%d pending=%d", cur.lastID, r.ReanalysisPending)
			}
		} else if _, err := os.Stat(cleanProbeCursorPath(root)); !os.IsNotExist(err) {
			t.Fatalf("second pass did not finish remaining rows: %v", err)
		}
	}
}
