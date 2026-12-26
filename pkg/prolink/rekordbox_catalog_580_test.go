package prolink

import (
	"context"
	"fmt"
	"net"
	"testing"
)

// #580: a computer's collection is read a chunk at a time for the search, put down when something else wants the
// session and taken up where it stopped, on a new session.
func TestRekordboxCatalogIsReadInPiecesAndResumed(t *testing.T) {
	const n = 150
	var plain, artists, albums []dbItem
	for i := 1; i <= n; i++ {
		id := uint32(i)
		plain = append(plain, dbItem{id: id, kind: 4, label: fmt.Sprintf("Title %d", i)})
		artists = append(artists, dbItem{id: id, kind: 0x0704, secondary: fmt.Sprintf("Artist %d", i)})
		albums = append(albums, dbItem{id: id, kind: 0x0204, secondary: fmt.Sprintf("Album %d", i)})
	}
	f := newFakeRekordbox(t, map[uint16][]dbItem{0x1004: plain})
	f.sorted = map[uint32][]dbItem{2: artists, 3: albums, 4: {{parent: 12800, id: 7, kind: 0x0d04, secondary: "128.0 bpm - Am"}},
		8: {{parent: 200, id: 7, kind: 0x0b04}}, 6: {{id: 7, kind: 0x0604, secondary: "House"}}, 0x0a: {{id: 7, kind: 0x0e04, secondary: "Label"}}}
	f.failed = map[uint32]bool{6: true} // a column the computer refuses is left out
	var c RekordboxCatalog
	chunks, sessions, errs := 0, 0, 0
	for !c.Done() && sessions < 40 {
		l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
		if err != nil {
			t.Fatal(err)
		}
		sessions++
		if err = l.ReadCatalog(&c, func() bool { chunks++; return chunks%2 == 0 }); err != nil { // wanted after every second chunk
			errs++
		}
		l.stop() // without the goodbye: the fake computer counts one
		l.c.Close()
		if c.Named() && len(c.Tracks) != n {
			t.Fatalf("%d rows", len(c.Tracks))
		}
	}
	if !c.Done() || sessions < 4 || errs != 1 {
		t.Fatalf("done %v after %d sessions, %d errors", c.Done(), sessions, errs)
	}
	if len(c.Tracks) != n {
		t.Fatalf("%d rows", len(c.Tracks))
	}
	for i, t2 := range c.Tracks {
		if want := fmt.Sprintf("Artist %d", i+1); t2.ID != uint32(i+1) || t2.Artist != want || t2.Album != fmt.Sprintf("Album %d", i+1) {
			t.Fatalf("row %d: %+v", i, t2)
		}
	}
	if seventh := c.Tracks[6]; seventh.BPM != 128 || seventh.Key != "Am" || seventh.DurationMS != 200000 || seventh.Label != "Label" || seventh.Genre != "" {
		t.Fatalf("the seventh: %+v", seventh)
	}
}
