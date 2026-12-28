package bridge

import (
	"context"
	"database/sql"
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
			// A recent Track write deliberately forces another mirror read.
			// Age the fixture before taking the baseline, as in issue418RetryMirror.
			engineWrites(t, mount, "UPDATE Track SET lastEditTime=1700000000")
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

		// Keep the 100 ms budget independent of host speed under -race.
		inBubble(t, func(t *testing.T) {
			oldSpare := spare
			spare = hookWindow - 100*time.Millisecond
			defer func() { spare = oldSpare }()
			res, out := hookWindowNow(t, mount)
			if !strings.Contains(out, "mount swap") || strings.Contains(out, "the job takes the changes first") {
				t.Fatalf("tight window swap after TakeDeckRowsChecked failed: res=%+v\n%s", res, out)
			}
		})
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
