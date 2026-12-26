package webui

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

func setSearchFields580(row *prolink.RekordboxTrack, t testfixture.SortTrack) {
	row.Album, row.Genre, row.Label = t.Album, t.Genre, t.Label
}

func TestSearchFoldsCapitalsAndAccents_580(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Ça Plane Pour Moi", "ca plane pour moi"},
		{"Đường Về Nhà", "duong ve nha"},
		{"Ｆｕｌｌ　Ｗｉｄｔｈ", "full width"},
		{"Straße Øresund Łódź İstanbul", "strasse oresund lodz istanbul"},
		{"Don’t", "don't"},
		{"Ελληνικά", "ελληνικα"},
	} {
		if got := rbxFold(c.in); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	// Marks that make another letter stay: が is not か, й is not и.
	for _, pair := range [][2]string{{"が", "か"}, {"й", "и"}} {
		if rbxFold(pair[0]) == rbxFold(pair[1]) {
			t.Errorf("%q and %q fold alike", pair[0], pair[1])
		}
	}
}

// slowCatalogLink580 is a computer whose collection takes two seconds to read, a piece at a time.
type slowCatalogLink580 struct {
	fakeRbxLink
	pieces  *atomic.Int32
	putDown *atomic.Int32
}

func (l slowCatalogLink580) ReadCatalog(c *prolink.RekordboxCatalog, pause func() bool) error {
	for l.pieces.Load() < 400 {
		l.pieces.Add(1)
		time.Sleep(5 * time.Millisecond)
		if pause() {
			l.putDown.Add(1)
			return nil
		}
	}
	rows, err := l.Tracks()
	c.Complete(rows)
	return err
}

// A list, a load or an analysis does not wait for the collection to be read for the search: the read is put down, and
// taken up again afterwards.
func TestSearchReadOfAComputerStepsAsideForAList_580(t *testing.T) {
	var pieces, putDown atomic.Int32
	e := newRbxEnv(t, nil)
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) {
		return slowCatalogLink580{pieces: &pieces, putDown: &putDown}, nil
	}
	uuid := sortValueUUID(t, e.base, "Tracks") // opening the source starts the read
	for i := 0; i < 200 && pieces.Load() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	start := time.Now()
	sortValueList(t, e.base, uuid, "")
	if took := time.Since(start); took > time.Second || putDown.Load() == 0 || pieces.Load() >= 400 {
		t.Fatalf("the list took %s; the read was put down %d times after %d pieces", took, putDown.Load(), pieces.Load())
	}
	if got, _ := search580(t, e.base, "first", ""); got != "First" {
		t.Errorf("after it, the search: %q", got)
	}
}
