package prolink

import (
	"context"
	"net"
	"reflect"
	"testing"
)

// #579: genre, comment and the date added are the second text of a list in the sort orders 6, 7 and 17, the order's
// column in the high byte of the row's kind. One request per list, none per row.
func TestRekordboxColumnsAreAskedWithTheirSortOrders(t *testing.T) {
	f := newFakeRekordbox(t, map[uint16][]dbItem{0x1004: {{id: 1, kind: 4, label: "A"}}, 0x1105: {{id: 1, kind: 4, label: "A"}}})
	f.sorted = map[uint32][]dbItem{
		6:    {{id: 1, kind: 0x0604, secondary: "House"}, {id: 2, kind: 0x0604}, {id: 3, kind: 0x0704, secondary: "an artist"}},
		7:    {{id: 2, kind: 0x2304, secondary: "warm up"}},
		0x11: {{id: 3, kind: 0x01002e04, secondary: "2026-02-02"}, {id: 1, kind: 0x2e04, secondary: "2025-06-10"}},
	}
	l, err := dialRekordbox(context.Background(), net.IPv4(127, 0, 0, 1), f.port(), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	for _, c := range []struct {
		column     string
		list       uint32
		collection bool
		want       map[uint32]string
	}{
		{"genre", 9, false, map[uint32]string{1: "House"}},
		{"comment", 0, true, map[uint32]string{2: "warm up"}},
		{"dateImported", 9, false, map[uint32]string{1: "2025-06-10", 3: "2026-02-02"}},
	} {
		if got, err := l.Column(c.list, c.collection, c.column); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v %v, want %v", c.column, got, err, c.want)
		}
	}
	if _, err := l.Column(9, false, "year"); err == nil {
		t.Error("rekordbox has no sort order for the year")
	}
	var lists [][]uint32
	f.mu.Lock()
	for _, m := range f.seen {
		if m.kind == 0x1105 || m.kind == 0x1004 {
			var args []uint32
			for _, a := range m.args[1:] {
				args = append(args, a.n)
			}
			lists = append(lists, args)
		}
	}
	f.mu.Unlock()
	if !reflect.DeepEqual(lists, [][]uint32{{6, 9, 0}, {7}, {0x11, 9, 0}}) {
		t.Fatalf("asked as %v", lists)
	}
}
