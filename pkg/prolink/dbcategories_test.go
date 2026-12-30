package prolink

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// words are the texts of a list's rows, a heading of the player's own without its marks.
func words(rows []dbMessage) string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.Trim(r.args[3].text(), "\ufffa\ufffb"))
	}
	return strings.Join(out, " ")
}

// cdjAsker asks a library as a CDJ-3000 does and reads the rows of its lists.
type cdjAsker struct {
	t  *testing.T
	c  net.Conn
	tx uint32
}

func (a *cdjAsker) say(kind uint16, args ...dbField) dbMessage {
	a.t.Helper()
	a.tx++
	if _, err := a.c.Write(dbMessage{a.tx, kind, args}.wire(true)); err != nil {
		a.t.Fatal(err)
	}
	m, _ := cdjHears(a.t, a.c)
	if m.tx != a.tx {
		a.t.Fatalf("answer to %d, asked %d", m.tx, a.tx)
	}
	return m
}

func (a *cdjAsker) list(kind uint16, args ...dbField) []dbMessage {
	a.t.Helper()
	const place = 0x01010301
	m := a.say(kind, append([]dbField{dbNumber(place)}, args...)...)
	if m.kind != 0x4000 || len(m.args) != 2 || m.args[0].n != uint32(kind) {
		a.t.Fatalf("%04x: no list: %+v", kind, m)
	}
	n := m.args[1].n
	if n == 0 {
		return nil
	}
	if m := a.say(0x3000, dbNumber(place), dbNumber(0), dbNumber(n), dbNumber(0), dbNumber(n), dbNumber(0xc), dbNumber(1), dbNumber(0)); m.kind != 0x4001 {
		a.t.Fatalf("%04x: no rows: %+v", kind, m)
	}
	var rows []dbMessage
	for {
		r, _ := cdjHears(a.t, a.c)
		if r.kind == 0x4201 {
			if uint32(len(rows)) != n {
				a.t.Fatalf("%04x: %d rows, %d promised", kind, len(rows), n)
			}
			return rows
		}
		rows = append(rows, r)
	}
}

func askLibrary(t *testing.T, lib *rekordbox.Library) *cdjAsker {
	t.Helper()
	s := &DBServer{Library: lib, Root: t.TempDir(), Number: func() byte { return 2 }}
	if err := s.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	a := &cdjAsker{t: t, c: cdj3000Dial(t, s.Addr().String())}
	if m := a.say(0, dbNumber(1), dbNumber(0x14)); m.kind != 0 {
		t.Fatalf("who we are: %+v", m)
	}
	return a
}

// The software of a CDJ-3000 (3.22) was asked about a stick in its own port. Our unit says the same about the same songs: every category, what is below it,
// every order, every search, row by row.
func TestOurListsAreThoseOfARealCDJ3000(t *testing.T) {
	raw, err := os.ReadFile("testdata/cdj3000-answers.json")
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Label, Key                                   string
		Kind, ID, Parent, Flags, Place, Wheel, Tempo uint32
	}
	var file struct {
		Lists, Histories []rekordbox.Playlist
		Sticks           []struct {
			Unplayed bool
			Songs    []rekordbox.Track
			Answers  []struct {
				Name, Kind string
				Args       []any
				Rows       []row
			}
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil || len(file.Sticks) != 3 {
		t.Fatal(len(file.Sticks), err)
	}
	asked := 0
	for n, stick := range file.Sticks {
		lib := &rekordbox.Library{Tracks: stick.Songs, Playlists: file.Lists, Histories: file.Histories, Keys: map[uint32]string{},
			Colors: map[uint32]string{1: "Pink", 2: "Red", 3: "Orange", 4: "Yellow", 5: "Green", 6: "Aqua", 7: "Blue", 8: "Purple"},
			// The stick's own table, everything switched on; 26, 17, 27, 9, 11 and 23 are categories that EngineX does not have.
			Categories: []uint16{catArtist, catAlbum, catTrack, catKey, catPlaylist, catHistory, catSearch, 26, 17, 27, catGenre, catBPM, catRating, catYear, 9, catLabel, 11, catColor, catTime, catBitrate, catFileName, 23}}
		if stick.Unplayed {
			lib.Histories = nil
		}
		for _, s := range lib.Tracks {
			if s.Key != "" {
				lib.Keys[uint32(len(lib.Keys)+1)] = s.Key
			}
		}
		if err := lib.Validate(); err != nil {
			t.Fatal(err)
		}
		a := askLibrary(t, lib)
		for _, q := range stick.Answers {
			asked++
			var kind uint16
			if _, err := fmt.Sscanf(q.Kind, "%x", &kind); err != nil {
				t.Fatal(err)
			}
			search := kind == 0x1300
			var args []dbField
			for _, v := range q.Args {
				switch v := v.(type) {
				case float64:
					args = append(args, dbNumber(uint32(v)))
				case string:
					if search {
						args = append(args, dbString(v))
					} else {
						args = append(args, dbNumber(nameID(v)))
					}
				}
			}
			rows := a.list(kind, args...)
			labels := func() (ours, theirs []string) {
				for _, r := range rows {
					ours = append(ours, r.args[3].text())
				}
				for _, r := range q.Rows {
					theirs = append(theirs, r.Label)
				}
				return ours, theirs
			}
			if ours, theirs := labels(); !slices.Equal(ours, theirs) {
				t.Errorf("stick %d, %s:\n ours %q\n real %q", n, q.Name, ours, theirs)
				continue
			}
			for i, want := range q.Rows {
				g := rows[i].args
				song := want.Kind&0xffff == 4
				got := row{Label: want.Label, Kind: g[6].n, ID: g[1].n, Parent: g[0].n, Flags: g[7].n, Place: g[9].n, Wheel: g[11].n, Key: g[14].text(), Tempo: g[15].n}
				if song { // beside the title our rows have the artist or what the list is sorted by; the stick's own table had nothing there
					got.Kind, got.Parent = got.Kind&0xffff00ff, 0
				}
				if search { // the real one leaves the key and the tempo away
					got.Key, got.Tempo = want.Key, want.Tempo
				}
				if want.ID == 0 { // a name's number is its own, or there is none
					got.ID = 0
				}
				if got != want {
					t.Errorf("stick %d, %s, row %d:\n ours %+v\n real %+v", n, q.Name, i, got, want)
					break
				}
			}
		}
	}
	if asked != 107 {
		t.Fatalf("%d questions", asked)
	}
}

// The order and the choice of the main list: the stick's own as it is, else ours, without what is empty.
func TestTheMainListHasWhatThereIs(t *testing.T) {
	const can = 0x05cfffff // what a CDJ-3000 can open
	song := rekordbox.Track{ID: 1, Title: "One", Path: "/Contents/one.mp3"}
	full := rekordbox.Track{ID: 2, Title: "Two", Path: "/Contents/two.mp3", Genre: "House", Key: "8A", BPM: 128, Label: "L", Artist: "A", Album: "B", Rating: 3}
	played := []rekordbox.Playlist{{ID: 1, Name: "HISTORY 001", Tracks: []uint32{1}}}
	for name, c := range map[string]struct {
		lib  *rekordbox.Library
		want string
	}{
		"an Engine drive":     {&rekordbox.Library{Tracks: []rekordbox.Track{song, full}}, "PLAYLIST TRACK ARTIST ALBUM GENRE KEY BPM RATING SEARCH"},
		"songs without facts": {&rekordbox.Library{Tracks: []rekordbox.Track{song}}, "PLAYLIST TRACK SEARCH"},
		"a rekordbox stick":   {&rekordbox.Library{Tracks: []rekordbox.Track{song, full}, Histories: played, Categories: []uint16{12, 2, 26, 22, 18}}, "KEY ARTIST HISTORY SEARCH"},
		"never played from":   {&rekordbox.Library{Tracks: []rekordbox.Track{song, full}, Categories: []uint16{12, 2, 26, 22, 18}}, "KEY ARTIST HISTORY SEARCH"},
	} {
		if got := words(askLibrary(t, c.lib).list(0x1000, dbNumber(0), dbNumber(can))); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// What an export.pdb says about the medium itself: the DJ's choice of categories, what was played, the day.
func TestExportSaysWhatAPlayerShows(t *testing.T) {
	raw := testfixture.PDBOfAPlayer(testfixture.PlayerTables{
		Categories: [][4]uint16{{1, 1, 0x163, 0}, {2, 2, 2, 2}, {0xb, 0xc, 0x63, 1}, {0x13, 0x16, 0x63, 3}},
		Histories:  []testfixture.History{{ID: 2, Name: "HISTORY 002", Tracks: []uint32{2, 1}}, {ID: 1, Name: "HISTORY 001", Tracks: []uint32{1, 99}}},
		Day:        "2026-12-26",
	})
	lib, err := rekordbox.ParsePDB(strings.NewReader(string(raw)), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lib.Categories, []uint16{catKey, catArtist, catHistory}) || lib.Exported != "2026-12-26" {
		t.Fatalf("categories %v, day %q", lib.Categories, lib.Exported)
	}
	if len(lib.Histories) != 2 || lib.Histories[0].Name != "HISTORY 001" || !slices.Equal(lib.Histories[0].Tracks, []uint32{1}) || !slices.Equal(lib.Histories[1].Tracks, []uint32{2, 1}) {
		t.Fatalf("%+v", lib.Histories)
	}
}
