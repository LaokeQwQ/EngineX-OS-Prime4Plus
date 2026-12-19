package bridge

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
)

// Give the real bridge a managed USB library, then a OneLibrary re-export
// large enough to exceed one mount's estimate. Charge a sparse firmware
// placeholder against a deterministic capacity rather than filling the host.
func issue418Volume(t *testing.T, image bool, capacityMiB int64, covers bool) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv(rbstate.StageEnv, filepath.Join(root, "stage"))
	mount := filepath.Join(root, "USB")
	export := filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db")
	write := func(n int) {
		r4BuildLargePlainOneLibrary(t, export, n)
		db, err := sql.Open("sqlite", export)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Exec(`
			CREATE TABLE playlist(playlist_id INTEGER PRIMARY KEY, name TEXT, attribute INTEGER);
			CREATE TABLE playlist_content(playlist_id INTEGER, content_id INTEGER, sequenceNo INTEGER);
			INSERT INTO playlist VALUES(1, 'OneLibrary Set', 0);
			INSERT INTO playlist_content SELECT 1, content_id, content_id FROM content;
			ALTER TABLE content ADD COLUMN image_path TEXT;
			UPDATE content SET image_path='/PIONEER/Artwork/00001/c1.jpg';`); err != nil {
			t.Fatal(err)
		}
	}
	const count = 240
	if covers {
		write(count)
		mountNow(t, mount, MountOptions{})
		engineWrites(t, mount, "UPDATE Track SET albumArtId=NULL")
	} else {
		write(1)
		mountNow(t, mount, MountOptions{OnDemand: true})
		write(count)
	}
	img := filepath.Join(mount, "PRIME4PLUS-5.4.0.3-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img")
	if image {
		if err := os.WriteFile(img, []byte("ENGINEX_DATA_BUNDLE_IMG_V1\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(img, 512<<20); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if st, err := os.Stat(img); err != nil || st.Size() != 512<<20 {
				t.Errorf("firmware image changed: %v, %v", st, err)
			}
		})
	}
	old := stickFree
	t.Cleanup(func() { stickFree = old })
	stickFree = func(dir string) (int64, bool) {
		free := capacityMiB << 20
		if st, err := os.Stat(img); err == nil {
			free -= st.Size()
		}
		return free, true
	}
	return mount
}

func issue418Insert(t *testing.T, mount string) (res MountResult) {
	t.Helper()
	inBubble(t, func(t *testing.T) {
		res = mountNow(t, mount, MountOptions{OnDemand: true, Deadline: time.Now().Add(spare + 3300*time.Millisecond), StartBackground: func() error { return nil }})
	})
	return res
}

func issue418Count(t *testing.T, mount string) int {
	t.Helper()
	rows := query(t, mount, `SELECT count(*) FROM Playlist p JOIN PlaylistEntity e ON p.id=e.listId JOIN Track t ON t.id=e.trackId WHERE p.title='OneLibrary Set'`)
	n, err := strconv.Atoi(rows[0][0])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestIssue418OneLibraryWithFirmwareImagePublishes(t *testing.T) {
	for _, tc := range []struct {
		image    bool
		capacity int64
		stale    bool
	}{{true, 768, false}, {true, 532, false}, {false, 20, false}, {true, 592, true}} {
		mount := issue418Volume(t, tc.image, tc.capacity, false)
		if tc.stale {
			// Full-mode performance left on the deck, never copied in direct mode.
			stage := filepath.Join(os.Getenv(rbstate.StageEnv), snapshot(t, mount).LibraryUUID)
			if err := os.MkdirAll(stage, 0700); err != nil {
				t.Fatal(err)
			}
			leftover := filepath.Join(stage, "old.perf")
			if err := os.WriteFile(leftover, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(leftover, 50<<20); err != nil {
				t.Fatal(err)
			}
		}
		if tc.stale {
			dir := dbDir(mount)
			// The full importer still needs this stage plus its original reserve.
			n := &nextBuild{ctx: context.Background(), mount: mount, dir: dir}
			if err := n.mirror(filepath.Join(dir, "m.db"), filepath.Join(dir, nextDB), snapshot(t, mount).LibraryUUID, "", 0); !errors.Is(err, errNoNext) {
				t.Fatalf("full-mode mirror must budget the stage: %v", err)
			}
		}
		free, _ := stickFree(dbDir(mount))
		res := issue418Insert(t, mount)
		if !res.Background || res.Added != 0 || issue418Count(t, mount) != 1 {
			t.Fatalf("expected worker handoff, got %+v", res)
		}
		fill, err := FillInBackground(context.Background(), mount, FillOptions{OnDemand: true})
		if err != nil {
			t.Fatal(err)
		}
		if issue418Count(t, mount) != 1 {
			t.Fatal("worker modified live playlist")
		}
		if fill.Publish {
			mountNow(t, mount, MountOptions{OnDemand: true, Publish: true})
		}
		got := issue418Count(t, mount)
		t.Logf("firmware=%t free=%d MiB stale stage=%t publish=%t playlist=%d/240", tc.image, free>>20, tc.stale, fill.Publish, got)
		if !fill.Publish || got != 240 || !rbstate.BrowseIndexMatches(dbDir(mount), snapshot(t, mount).Header) {
			t.Errorf("missing on-demand publication: %+v, %d/240 items", fill, got)
		}
		nextLeftovers(t, mount)
	}
}

func TestIssue418TightDriveUsesMountWindow(t *testing.T) {
	mount := issue418Volume(t, true, 520, false) // 8 MiB: workspace but no second m.db.
	dir := dbDir(mount)
	// Do not start a fallback on an exhausted stick or an opted-out drive.
	free := stickFree
	stickFree = func(string) (int64, bool) { return 0, true }
	if res := issue418Insert(t, mount); res.Added != 0 || issue418Count(t, mount) != 1 {
		t.Fatalf("no free workspace: %+v", res)
	}
	stickFree = free
	if err := os.Mkdir(filepath.Join(mount, bridgeOff), 0700); err != nil {
		t.Fatal(err)
	}
	if res := issue418Insert(t, mount); !res.Protected || issue418Count(t, mount) != 1 {
		t.Fatalf("bridge OFF not respected: %+v", res)
	}
	if err := os.Remove(filepath.Join(mount, bridgeOff)); err != nil {
		t.Fatal(err)
	}
	// Spend enough of the first window to stop after one chunk. Commit
	// only the rows already inserted and leave an honest partial playlist.
	inBubble(t, func(t *testing.T) {
		res := mountNow(t, mount, MountOptions{OnDemand: true, Deadline: time.Now().Add(spare + 3300*time.Millisecond),
			Progress: func(done, total int) {
				if done == 16 {
					time.Sleep(time.Second)
				}
			},
		})
		if got := issue418Count(t, mount); got != 17 || res.Pending.Rows != 223 || !res.Pending.Lists {
			t.Fatalf("first mount: playlist=%d/240, result=%+v", got, res)
		}
	})
	nextLeftovers(t, mount)
	res := issue418Insert(t, mount)
	if got := issue418Count(t, mount); got != 240 || !res.PlaylistsChanged || !rbstate.BrowseIndexMatches(dir, snapshot(t, mount).Header) {
		t.Fatalf("no room for next library: playlist=%d/240 after mount, result=%+v", got, res)
	}
	nextLeftovers(t, mount)
}

func TestIssue418TightDriveBackfillsCovers(t *testing.T) {
	mount := issue418Volume(t, true, 520, true)
	res := issue418Insert(t, mount)
	got := query(t, mount, `SELECT count(*) FROM Track WHERE albumArtId IS NOT NULL`)[0][0]
	if got != "240" || res.Pending.Rows != 0 {
		t.Fatalf("covers=%s/240 after mount, result=%+v", got, res)
	}
	nextLeftovers(t, mount)
}
