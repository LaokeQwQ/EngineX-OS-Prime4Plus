package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file with cues that cannot be read is named: such a result has rekordbox's grid and waveforms, but not all cues.
func TestOnDemandNamesUnreadCues(t *testing.T) {
	for _, tc := range []struct {
		name, ext string
		damaged   bool
		want      error
	}{
		{"the .EXT does not answer", ".EXT", false, ErrOnDemandUnavailable},
		{"the .EXT is damaged", ".EXT", true, ErrOnDemandDegraded},
		{"the .2EX has no cues", ".2EX", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stick, tr, _ := piecesStick(t)
			file := filepath.Join(stick, "PIONEER/USBANLZ/P001/ANLZ0000"+tc.ext)
			if tc.damaged {
				shorten(t, file)
			} else if err := errors.Join(os.Remove(file), os.Symlink("/proc/self/mem", file)); err != nil {
				t.Fatal(err)
			}
			res, err := NewOnDemandBuilder().Build(t.Context(), OnDemandRequest{Mount: stick, EnginePath: "../" + tr.Rel, EngineID: tr.EngineID, EngineKey: -1})
			if err != nil {
				t.Fatal(err)
			}
			if !errors.Is(res.CuesUnread, tc.want) || (tc.want == nil) != (res.CuesUnread == nil) {
				t.Fatalf("cues unread: %v, want %v", res.CuesUnread, tc.want)
			}
			if tc.want != nil && (!res.CuesToOwe || !strings.Contains(res.CuesUnread.Error(), tc.ext)) {
				t.Fatalf("owed %v: %v", res.CuesToOwe, res.CuesUnread)
			}
		})
	}
}
