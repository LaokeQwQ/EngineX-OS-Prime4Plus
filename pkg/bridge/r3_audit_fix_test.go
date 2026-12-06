package bridge

import (
	"context"
	"database/sql"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// Round 3 P0 #1 (Path A): when Engine only bumps Information.currentPlayedIndiciator (which it does
// on every mount) or updates PreparelistEntity/AlbumArt/Smartlist with zero Track/Playlist changes,
// carryOverChecked (pace == nil) must refresh h.Base = m.State so swapNext passes hold.Is(h.Base).
func TestR3_SwapNextPathAMountIndicatorAndNonTrackTables(t *testing.T) {
	cases := []struct {
		name  string
		write string
		check string
		want  string
	}{
		{
			name:  "information_played_indicator_bump",
			write: `UPDATE Information SET currentPlayedIndiciator=7777`,
			check: `SELECT currentPlayedIndiciator FROM Information`,
			want:  "7777",
		},
		{
			name:  "preparelist_only_change",
			write: `INSERT INTO PreparelistEntity(trackId,trackNumber) VALUES(1,1)`,
			check: `SELECT count(*) FROM PreparelistEntity WHERE trackId=1`,
			want:  "1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mount := nextStick(t, 12)
			makeNext(t, mount)
			engineWrites(t, mount, tc.write)

			res, out := hookWindowNow(t, mount)
			if !strings.Contains(out, "mount swap") || strings.Contains(out, "the job takes the changes first") {
				t.Fatalf("swapNext failed after zero-track/zero-list carry-over: res=%+v\n%s", res, out)
			}
			if !strings.Contains(out, "(0 rows the deck wrote") {
				t.Fatalf("expected zero-row carry-over log, got:\n%s", out)
			}
			if got := query(t, mount, tc.check); got[0][0] != tc.want {
				t.Fatalf("after swap %s = %v, want %s", tc.check, got, tc.want)
			}
			nextLeftovers(t, mount)
		})
	}
}

// Round 3 P0 #1 (Path B): when .rb-next.db was built from exports alone (no mirror gob, Base=="")
// and Engine later creates an empty skeleton m.db, carryOverChecked must refresh Base (in swap when
// pace != nil, or on h when pace == nil) so TakeDeckRowsChecked converges and swapNext publishes.
func TestR3_SwapNextPathBEmptySkeletonAfterExportOnlyBuild(t *testing.T) {
	makeExportOnlyNext := func(t *testing.T) string {
		t.Helper()
		base := t.TempDir()
		t.Setenv(rbstate.StageEnv, filepath.Join(base, "stage"))
		mount := filepath.Join(base, "stick")
		testfixture.LargeExport(t, mount, 8)
		r, err := newResolver(mount)
		if err != nil {
			t.Fatal(err)
		}
		v, err := readJobView(context.Background(), r, mount, rbstate.LayoutFolders, "")
		if err != nil {
			t.Fatal(err)
		}
		n := &nextBuild{ctx: context.Background(), mount: mount, dir: dbDir(mount), view: v.view}
		if err := n.build(false, true); err != nil {
			t.Fatal(err)
		}
		h, err := rbstate.ReadHeaderFile(filepath.Join(dbDir(mount), rbstate.SwapName))
		if err != nil {
			t.Fatal(err)
		}
		if h.Base != "" {
			t.Fatalf("expected export-only build Base==\"\", got %q", h.Base)
		}
		if _, err := os.Stat(filepath.Join(nextState(h.LibraryUUID), "mirror")); err == nil {
			t.Fatal("expected no mirror gob for export-only next build")
		}
		return mount
	}

	writeEmptySkeleton := func(t *testing.T, mount string) {
		t.Helper()
		if _, _, _, err := enginedb.BuildLibrary(context.Background(), dbDir(mount), "", nil, nil); err != nil {
			t.Fatalf("BuildLibrary empty skeleton: %v", err)
		}
	}

	t.Run("swapNext_replaces_empty_skeleton_directly", func(t *testing.T) {
		mount := makeExportOnlyNext(t)
		writeEmptySkeleton(t, mount)

		res, out := hookWindowNow(t, mount)
		if !strings.Contains(out, "mount swap") || strings.Contains(out, "the job takes the changes first") {
			t.Fatalf("swapNext rejected empty skeleton replacement: res=%+v\n%s", res, out)
		}
		if got := query(t, mount, `SELECT count(*) FROM Track`); got[0][0] != "8" {
			t.Fatalf("tracks after swap = %v, want 8", got)
		}
		nextLeftovers(t, mount)
	})

	t.Run("TakeDeckRowsChecked_updates_swap_base_then_tight_window_swaps", func(t *testing.T) {
		mount := makeExportOnlyNext(t)
		writeEmptySkeleton(t, mount)

		looked, err := TakeDeckRowsChecked(context.Background(), mount)
		if err != nil || !looked {
			t.Fatalf("TakeDeckRowsChecked 1st pass = (%v, %v), want (true, nil)", looked, err)
		}
		wantState := enginedb.LibraryState(filepath.Join(dbDir(mount), "m.db"))
		h, err := rbstate.ReadHeaderFile(filepath.Join(dbDir(mount), rbstate.SwapName))
		if err != nil {
			t.Fatal(err)
		}
		if h.Base != wantState {
			t.Fatalf("swap header Base=%q, want live empty skeleton state %q", h.Base, wantState)
		}
		// Second pass must see Base == live and return (false, nil) instead of looping.
		looked, err = TakeDeckRowsChecked(context.Background(), mount)
		if err != nil || looked {
			t.Fatalf("TakeDeckRowsChecked 2nd pass = (%v, %v), want (false, nil)", looked, err)
		}

		oldSpare := spare
		spare = hookWindow - 100*time.Millisecond
		defer func() { spare = oldSpare }()
		res, out := hookWindowNow(t, mount)
		if !strings.Contains(out, "mount swap") || strings.Contains(out, "the job takes the changes first") {
			t.Fatalf("tight window swap after TakeDeckRowsChecked failed: res=%+v\n%s", res, out)
		}
		if got := query(t, mount, `SELECT count(*) FROM Track`); got[0][0] != "8" {
			t.Fatalf("tracks after swap = %v, want 8", got)
		}
		nextLeftovers(t, mount)
	})

	t.Run("non_empty_live_library_still_refused_without_mirror", func(t *testing.T) {
		mount := makeExportOnlyNext(t)
		writeEmptySkeleton(t, mount)
		engineWrites(t, mount, `INSERT INTO Track(path,filename,title) VALUES('../Music/own.mp3','own.mp3','Deck Track')`)

		looked, err := TakeDeckRowsChecked(context.Background(), mount)
		if looked || err == nil {
			t.Fatalf("TakeDeckRowsChecked on non-empty live library without mirror = (%v, %v), want (false, error)", looked, err)
		}
		res, out := hookWindowNow(t, mount)
		if strings.Contains(out, "mount swap") {
			t.Fatalf("swapNext must not discard non-empty live m.db without mirror: res=%+v\n%s", res, out)
		}
		db, err := sql.Open("sqlite", "file:"+filepath.Join(dbDir(mount), "m.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var title string
		if err := db.QueryRow(`SELECT title FROM Track WHERE filename='own.mp3'`).Scan(&title); err != nil || title != "Deck Track" {
			t.Fatalf("Engine's own track was lost: title=%q err=%v", title, err)
		}
	})
}

// Round 3 P1 #2: Engine 5.3.0+/5.4.0 renames its main thread to EMain; both IsEngineCopying()
// and isEngineCopyingForArtwork() must detect it via cmdline (including qemu-* wrappers) and
// via the EMain comm fallback.
func TestR3_EngineProcDetectionEMainAndQemuWrapper(t *testing.T) {
	setupProc := func(t *testing.T, comm, cmdline, fdFlags string) (proc, copies string) {
		t.Helper()
		proc = t.TempDir()
		copies = filepath.Join(t.TempDir(), "inMusicTempFiles")
		if err := os.MkdirAll(copies, 0o755); err != nil {
			t.Fatal(err)
		}
		pidDir := filepath.Join(proc, "5400")
		for _, sub := range []string{"fd", "fdinfo"} {
			if err := os.MkdirAll(filepath.Join(pidDir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if comm != "" {
			if err := os.WriteFile(filepath.Join(pidDir, "comm"), []byte(comm), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if cmdline != "" {
			if err := os.WriteFile(filepath.Join(pidDir, "cmdline"), []byte(cmdline), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(filepath.Join(copies, "song.flac"), filepath.Join(pidDir, "fd", "9")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pidDir, "fdinfo", "9"), []byte("pos:\t0\nflags:\t"+fdFlags+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return proc, copies + "/"
	}

	cases := []struct {
		name    string
		comm    string
		cmdline string
		fdFlags string
		want    bool
	}{
		{
			name:    "engine54_emain_with_cmdline_write",
			comm:    "EMain\n",
			cmdline: "/usr/Engine/Engine\x00--deck\x00",
			fdFlags: "0100001",
			want:    true,
		},
		{
			name:    "engine54_emain_with_cmdline_readonly",
			comm:    "EMain\n",
			cmdline: "/usr/Engine/Engine\x00",
			fdFlags: "0100000",
			want:    false,
		},
		{
			name:    "engine54_emain_comm_fallback_only",
			comm:    "EMain\n",
			cmdline: "",
			fdFlags: "0100002",
			want:    true,
		},
		{
			name:    "qemu_wrapper_engine_write",
			comm:    "qemu-arm\n",
			cmdline: "/usr/bin/qemu-arm\x00-L\x00/rootfs\x00/usr/Engine/Engine\x00",
			fdFlags: "0100001",
			want:    true,
		},
		{
			name:    "unrelated_process_ignored",
			comm:    "otherproc\n",
			cmdline: "/usr/bin/otherproc\x00",
			fdFlags: "0100001",
			want:    false,
		},
	}

	oldProc, oldCopies := engineProcDir, engineCopiesDir
	oldArtProc, oldArtCopies := artworkProcDir, artworkCopiesDir
	t.Cleanup(func() {
		engineProcDir, engineCopiesDir = oldProc, oldCopies
		artworkProcDir, artworkCopiesDir = oldArtProc, oldArtCopies
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proc, copies := setupProc(t, tc.comm, tc.cmdline, tc.fdFlags)
			engineProcDir, engineCopiesDir = proc, copies
			artworkProcDir, artworkCopiesDir = proc, copies

			if got := IsEngineCopying(); got != tc.want {
				t.Fatalf("IsEngineCopying() = %v, want %v", got, tc.want)
			}
			if got := isEngineCopyingForArtwork(); got != tc.want {
				t.Fatalf("isEngineCopyingForArtwork() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Round 3 P2 #6: OnDemandBuilder.buildOnce must sanitize negative req.EngineLen (falling back to
// finite positive tr.Duration or 0) and negative/NaN/Inf req.EngineBPM (clamping to 0 so
// merged.Beats[0].BPM fallback runs).
func TestR3_OnDemandSanitizesNegativeLenAndInvalidBPM(t *testing.T) {
	ctx := context.Background()
	stick := t.TempDir()
	// Use .ogg so compat.AudioHeaderFile returns AudioInfo{} with Duration == 0, keeping rt.Duration
	// dependent on the req.EngineLen -> tr.Duration fallback path.
	audioRel := "Contents/cbr_track.ogg"
	testfixture.Write(t, stick, audioRel, []byte("OggS\x00\x02dummy-ogg-payload"))
	anlzRel := "PIONEER/USBANLZ/P001/00000001/ANLZ0000.DAT"
	// Build a 2-beat PQTZ where beat 0 has BPM=126.0 and beat 1 has BPM=0 (1000 ms later):
	// extending forward to 180s uses t.BPM (126.0 BPM via merged.Beats[0].BPM fallback) ONLY when
	// invalid req.EngineBPM was clamped to 0; otherwise it falls through to the 1000ms (60 BPM) gap.
	var pqtz [24 + 2*8]byte
	copy(pqtz[0:4], "PQTZ")
	binary.BigEndian.PutUint32(pqtz[4:8], 24)
	binary.BigEndian.PutUint32(pqtz[8:12], uint32(len(pqtz)))
	binary.BigEndian.PutUint32(pqtz[16:20], 0x80000)
	binary.BigEndian.PutUint32(pqtz[20:24], 2)
	binary.BigEndian.PutUint16(pqtz[24:26], 1)
	binary.BigEndian.PutUint16(pqtz[26:28], 12600)
	binary.BigEndian.PutUint32(pqtz[28:32], 100)
	binary.BigEndian.PutUint16(pqtz[32:34], 2)
	binary.BigEndian.PutUint16(pqtz[34:36], 0)
	binary.BigEndian.PutUint32(pqtz[36:40], 1100)
	dat := make([]byte, 28+len(pqtz))
	copy(dat[0:4], "PMAI")
	binary.BigEndian.PutUint32(dat[4:8], 28)
	binary.BigEndian.PutUint32(dat[8:12], uint32(len(dat)))
	copy(dat[28:], pqtz[:])
	testfixture.Write(t, stick, anlzRel, dat)
	testfixture.Write(t, stick, "PIONEER/USBANLZ/P001/00000001/ANLZ0000.2EX", testfixture.EX2())

	dbDirPath := filepath.Join(stick, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDirPath, 0o755); err != nil {
		t.Fatal(err)
	}
	snap := rbstate.New("uuid-sanitize-len-bpm")
	snap.Mode = rbstate.ModeOnDemand
	key := rbstate.FoldPath(audioRel)
	snap.Tracks[key] = &rbstate.Track{
		Key:          key,
		EngineID:     7,
		Rel:          audioRel,
		Row:          "row-7",
		AnalysisPath: "/" + anlzRel,
		Duration:     180.0,
		SampleRate:   44100,
	}
	if err := snap.SaveNext(dbDirPath); err != nil {
		t.Fatal(err)
	}
	if err := rbstate.Promote(dbDirPath); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		engineLen int
		engineBPM float64
	}{
		{"negative_len_and_negative_bpm", -1, -120.0},
		{"zero_len_and_nan_bpm", 0, math.NaN()},
		{"negative_len_and_pos_inf_bpm", -42, math.Inf(1)},
		{"negative_len_and_neg_inf_bpm", -1, math.Inf(-1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := NewOnDemandBuilder().Build(ctx, OnDemandRequest{
				Mount:      stick,
				UUID:       "uuid-sanitize-len-bpm",
				EnginePath: "../" + audioRel,
				EngineID:   7,
				EngineBPM:  tc.engineBPM,
				EngineLen:  tc.engineLen,
			})
			if err != nil {
				t.Fatalf("OnDemand Build(%s): %v", tc.name, err)
			}
			perf, err := rbstate.DecodePerf(res.RBXA1)
			if err != nil {
				t.Fatalf("DecodePerf: %v", err)
			}
			rawTD, err := enginedb.QUncompress(perf.TrackData, 4096)
			if err != nil {
				t.Fatalf("QUncompress TrackData: %v", err)
			}
			gotSamples := binary.BigEndian.Uint64(rawTD[8:16])
			wantSamples := uint64(44100 * 180)
			if gotSamples != wantSamples {
				t.Fatalf("TrackData sampleCount=%d, want %d (fallback to tr.Duration=180s)", gotSamples, wantSamples)
			}
			disp, err := enginedb.ParseDisplayPerformance(perf.TrackData, perf.Overview, perf.Beats, perf.QuickCues, perf.Loops)
			if err != nil {
				t.Fatalf("ParseDisplayPerformance: %v", err)
			}
			if len(disp.Beats) < 4 {
				t.Fatalf("expected extended beatgrid from merged.Beats[0].BPM fallback, got %d beats", len(disp.Beats))
			}
			// Extended beats after beat 1 must step at 126.0 BPM (not 60 BPM from the 1000ms gap).
			stepMS := disp.Beats[3].MS - disp.Beats[2].MS
			if stepMS <= 0 {
				t.Fatalf("invalid extended beat step %v ms", stepMS)
			}
			gotBPM := 60000.0 / stepMS
			if math.Abs(gotBPM-126.0) > 0.05 {
				t.Fatalf("extended beatgrid BPM=%.3f, want 126.000 (merged.Beats[0].BPM fallback)", gotBPM)
			}
		})
	}
}
