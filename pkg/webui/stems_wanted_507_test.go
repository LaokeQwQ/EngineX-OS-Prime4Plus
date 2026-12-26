package webui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The narrow check answers exactly what the full scan answers about the track: the same file, pin, identity token and
// reasons, for own-named files, Engine DJ Desktop exports, shared origins and copied sticks.
func TestStemsWantedMatchesTheFullScan_507(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *smRig)
	}{
		{"own and desktop files", func(*testing.T, *smRig) {}},
		{"shared origin", func(t *testing.T, g *smRig) {
			g.usbDB(t, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid)
				VALUES(4, '../Music/Four.wav', 'Four.wav', 'Twice', 'deadmau5', '', 88, '%s')`, smDesktop))
			smEnsureAudio(t, filepath.Dir(g.usb))
		}},
		{"another track carries this track's number as its origin", func(t *testing.T, g *smRig) {
			g.usbDB(t, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid)
				VALUES(5, '../Music/Five.wav', 'Five.wav', 'Five', 'A', '', 2, '%s')`, smUSBUUID))
			smEnsureAudio(t, filepath.Dir(g.usb))
		}},
		{"copied stick", func(t *testing.T, g *smRig) {
			dir := smDrive(t, g.media, "COPY", smUSBUUID, fmt.Sprintf(`INSERT INTO Track(id, path, filename, title, artist, album, originTrackId, originDatabaseUuid)
				VALUES(9, '../Music/Nine.flac', 'Nine.flac', 'Nine', 'A', '', 9, '%s')`, smUSBUUID))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newSMRig(t)
			tc.setup(t, g)
			ctx := context.Background()
			full := g.s.stemsActionable(ctx, nil)
			rows := func(sc stemsScan, uuid string, id int64) []string {
				var out []string
				for _, f := range sc.all {
					if f.LibraryUUID == uuid && f.TrackID == id {
						out = append(out, fmt.Sprint(f.LibraryRoot, "|", f.Filename, "|", f.BlockedReason, "|", f.Token))
					}
				}
				slices.Sort(out)
				return out
			}
			for _, k := range []struct {
				uuid string
				id   int64
			}{{smUSBUUID, 1}, {smUSBUUID, 2}, {smUSBUUID, 3}, {smUSBUUID, 4}, {smUSBUUID, 5}, {smSDUUID, 1}} {
				want := stemsWanted{}
				want.add(k.uuid, k.id)
				got := g.s.stemsActionable(ctx, want)
				key := stemsKey(k.uuid, k.id)
				if got.known[key].Token != full.known[key].Token || got.known[key].Filename != full.known[key].Filename {
					t.Errorf("track %d: known %+v; the full scan says %+v", k.id, got.known[key], full.known[key])
				}
				a, b := got.pins[key], full.pins[key]
				if a.TrackPath != b.TrackPath || a.LibraryRoot != b.LibraryRoot || a.MountStamp != b.MountStamp || a.AudioSize != b.AudioSize {
					t.Errorf("track %d: pin %+v; the full scan says %+v", k.id, a, b)
				}
				if !slices.Equal(rows(got, k.uuid, k.id), rows(full, k.uuid, k.id)) {
					t.Errorf("track %d: rows %q; the full scan says %q", k.id, rows(got, k.uuid, k.id), rows(full, k.uuid, k.id))
				}
				if len(got.libs) != len(full.libs) {
					t.Errorf("track %d: libraries %d, want %d", k.id, len(got.libs), len(full.libs))
				}
			}
		})
	}
}
