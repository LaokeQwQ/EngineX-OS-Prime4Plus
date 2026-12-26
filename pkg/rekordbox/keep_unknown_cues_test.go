package rekordbox

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// Write-back changes only what the DJ changed. An entry nobody here understands stays in rekordbox's files byte for byte.

// strange puts entries into the cue list tag/kind of raw that the reader passes over: one before all others, the rest
// behind them, then bytes behind the last entry. It also sets the header's spare bytes. It returns what was put in.
func strange(t *testing.T, raw []byte, tag string, kind uint32) ([]byte, [][]byte) {
	t.Helper()
	h, secs, err := parseANLZSections(raw)
	if err != nil {
		t.Fatal(err)
	}
	size, pad, typ, countAt, head := 56, 12, 28, 18, 24
	if tag == "PCO2" {
		size, typ, countAt, head = 88, 16, 16, 20
	}
	entry := func(number uint32, cueType byte, mark byte) []byte {
		e := bytes.Repeat([]byte{mark}, size)
		copy(e, map[string]string{"PCOB": "PCPT", "PCO2": "PCP2"}[tag])
		be.PutUint32(e[4:], 28)
		be.PutUint32(e[8:], uint32(size))
		be.PutUint32(e[pad:], number)
		e[typ] = cueType
		if tag == "PCO2" && cueType <= 2 {
			be.PutUint32(e[40:], 0) // a cue on a pad above H: no name
		}
		return e
	}
	other := append([]byte("PXYZ\x00\x00\x00\x0c\x00\x00\x00\x15"), "nobody knows"[:9]...)
	first, rest := other, [][]byte{entry(0, 5, 0xa1), entry(0, 3, 0xa2)}
	if kind == 1 {
		rest = [][]byte{entry(9, 1, 0xa1), entry(16, 2, 0xa2), entry(3, 9, 0xa3)}
	}
	tail := []byte{0xde, 0xad, 0xbe}
	var all [][]byte
	for _, s := range secs {
		if s.tag == tag && s.kind == kind {
			body := append(append([]byte(nil), first...), s.raw[head:]...)
			body = append(append(body, bytes.Join(rest, nil)...), tail...)
			s.raw = append(append([]byte(nil), s.raw[:head]...), body...)
			be.PutUint32(s.raw[8:], uint32(len(s.raw)))
			be.PutUint16(s.raw[countAt:], be.Uint16(s.raw[countAt:])+uint16(1+len(rest)))
			be.PutUint16(s.raw[34-countAt:], 0x0102) // the header's spare half word
			if tag == "PCOB" && kind == 0 {
				// Each memory cue names its neighbours in the list.
				n, off := int(be.Uint16(s.raw[countAt:])), head
				be.PutUint32(s.raw[20:], uint32(n-1))
				for i := range n {
					if e := s.raw[off:]; string(e[:4]) == "PCPT" && e[typ] <= 2 {
						be.PutUint16(e[24:], uint16(i-1))
						be.PutUint16(e[26:], uint16(i+1))
					}
					off += int(be.Uint32(s.raw[off+8:]))
				}
			}
		}
		all = append(all, s.raw)
	}
	return rebuildANLZ(raw, h, all), append(append([][]byte{first}, rest...), tail)
}

func TestRewriteANLZCuesKeepsWhatItDoesNotUnderstand(t *testing.T) {
	before := []Cue{{HotCue: 1, TimeMS: 1000, Extended: true}, {HotCue: 4, TimeMS: 4000, Extended: true}, {TimeMS: 2000, Extended: true}, {TimeMS: 9000, Extended: true}}
	for _, tc := range []struct {
		name     string
		raw      []byte
		extended bool
		lists    []string
	}{{"DAT", testfixture.DAT(), false, []string{"PCOB"}}, {"EXT", testfixture.EXT(), true, []string{"PCOB", "PCO2"}}} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _, err := RewriteANLZCues(tc.raw, before, tc.extended, false)
			if err != nil {
				t.Fatal(err)
			}
			var kept [][]byte
			for _, tag := range tc.lists {
				for _, kind := range []uint32{1, 0} { // as they are in the file
					var put [][]byte
					raw, put = strange(t, raw, tag, kind)
					kept = append(kept, put...)
				}
			}
			// A cue list of a kind of its own, and bytes behind the file's end.
			odd := []byte("PCO2\x00\x00\x00\x14\x00\x00\x00\x16\x00\x00\x00\x07\x00\x01\x00\x00\x99\x98")
			h, secs, _ := parseANLZSections(raw)
			parts := make([][]byte, 0, len(secs)+1)
			for _, s := range secs {
				parts = append(parts, s.raw)
			}
			raw = append(rebuildANLZ(raw, h, append(parts, odd)), "end"...)
			kept = append(kept, odd)

			has, err := ParseAnalysis(raw)
			if err != nil {
				t.Fatal(err)
			}
			if same, changed, err := RewriteANLZCues(raw, has.Cues, tc.extended, false); err != nil || changed || !bytes.Equal(same, raw) {
				t.Fatalf("the same cues: changed %v, %v", changed, err)
			}
			for name, edit := range map[string][]Cue{
				"a hot cue added":  append(slices.Clone(has.Cues), Cue{HotCue: 2, TimeMS: 1500, Extended: true}),
				"a hot cue moved":  append([]Cue{{HotCue: 1, TimeMS: 1100, Extended: true}}, slices.DeleteFunc(slices.Clone(has.Cues), func(c Cue) bool { return c.HotCue == 1 })...),
				"every cue gone":   nil,
				"a memory cue set": append(slices.Clone(has.Cues), Cue{TimeMS: 3000, Extended: true}),
			} {
				out, changed, err := RewriteANLZCues(raw, edit, tc.extended, false)
				if err != nil || !changed {
					t.Fatalf("%s: changed %v, %v", name, changed, err)
				}
				at := 0
				for i, e := range kept {
					j := bytes.Index(out[at:], e)
					if j < 0 {
						t.Fatalf("%s: what was at place %d is gone, changed or elsewhere: % x", name, i, e[:min(len(e), 20)])
					}
					at += j + len(e)
				}
				if !bytes.HasSuffix(out, []byte("end")) {
					t.Fatalf("%s: the bytes behind the file's end are gone", name)
				}
				got, err := ParseAnalysis(out)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				want := 0
				for _, c := range edit {
					if tc.extended || c.HotCue <= 3 {
						want++
					}
				}
				if len(got.Cues) != want {
					t.Fatalf("%s: %d cues, want %d: %+v", name, len(got.Cues), want, got.Cues)
				}
				if len(edit) == 0 {
					continue // no cue is left to tell where the old ones were among the entries
				}
				// And back: the file is what it was.
				if back, _, err := RewriteANLZCues(out, has.Cues, tc.extended, false); err != nil || !bytes.Equal(back, raw) {
					t.Fatalf("%s, and undone: the file is not what it was (%v, %d bytes, was %d)", name, err, len(back), len(raw))
				}
			}
			// The DJ sets a cue on a pad that holds such an entry: the pad has one cue then, the DJ's.
			out, _, err := RewriteANLZCues(raw, append(slices.Clone(has.Cues), Cue{HotCue: 3, TimeMS: 700, Extended: true}), tc.extended, false)
			if err != nil {
				t.Fatal(err)
			}
			_, secs, _ = parseANLZSections(out)
			for _, s := range secs {
				if s.tag != tc.lists[len(tc.lists)-1] || s.kind != 1 {
					continue
				}
				list, ok := parseRawCueEntries(s)
				n := 0
				for _, e := range list.entries {
					if e.pad() == 3 {
						n++
					}
				}
				if !ok || n != 1 {
					t.Fatalf("%d entries for pad C, want the DJ's alone", n)
				}
			}
		})
	}
}

// A cue list that cannot be taken apart is not written over.
func TestRewriteANLZCuesLeavesADamagedList(t *testing.T) {
	raw, _, err := RewriteANLZCues(testfixture.DAT(), []Cue{{HotCue: 1, TimeMS: 1000}}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(raw, []byte("PCPT"))
	be.PutUint32(raw[at+8:], 5000)
	if out, changed, err := RewriteANLZCues(raw, []Cue{{HotCue: 2, TimeMS: 1000}}, false, false); err == nil || changed || out != nil {
		t.Fatalf("a damaged list was written over: changed %v, %v", changed, err)
	}
}

// The rows of cues the DJ did not touch keep every column, and rows the reader passes over stay.
func TestUpdateOneLibraryCuesTouchesOnlyChangedRows(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "exportLibrary.db"), filepath.Join(dir, "out.db")
	open := func(p string) *sql.DB {
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: p}).String())
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open(src)
	_, err := db.Exec(`PRAGMA journal_mode=DELETE;
		CREATE TABLE content(content_id integer primary key, title varchar, path varchar, hasModified integer, cueUpdateCount integer);
		CREATE TABLE cue(cue_id integer primary key, content_id integer, kind integer, colorTableIndex integer, cueComment varchar,
			isActiveLoop integer, beatLoopNumerator integer, beatLoopDenominator integer, inUsec integer, outUsec integer,
			in150FramePerSec integer, out150FramePerSec integer, inMpegFrameNumber integer, outMpegFrameNumber integer, somethingNew blob);
		INSERT INTO content VALUES (1, 'a', '/Contents/a.mp3', 0, NULL), (2, 'b', '/Contents/b.mp3', 0, NULL);
		INSERT INTO cue VALUES
			(11, 1, 1, 70, 'Drop', 0, 0, 0, 1000400, -1, 150, -1, 38, 7, x'01'),
			(12, 1, 2, 0, '', 0, 0, 0, 2000000, -1, 300, -1, 76, 7, x'02'),
			(13, 1, 0, 2, 'mem', 0, 0, 0, 3000000, -1, 450, -1, 114, 7, x'03'),
			(14, 1, 9, 1, 'pad I', 0, 0, 0, 4000000, -1, 600, -1, 152, 7, x'04'),
			(15, 1, 16, 1, 'pad P', 0, 0, 0, 5000000, -1, 750, -1, 191, 7, x'05'),
			(16, 1, 3, 1, 'no time', 0, 0, 0, -1, -1, -1, -1, 0, 0, x'06'),
			(17, 1, NULL, 1, 'no kind', 0, 0, 0, 6000000, -1, 900, -1, 1, 1, x'07'),
			(18, 1, 5, 1, 'ours, older', 0, 0, 0, 7000000, -1, 1050, -1, NULL, NULL, x'08'),
			(21, 2, 1, 1, 'other track', 0, 0, 0, 1000000, -1, 150, -1, 38, 7, x'09');`)
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}
	rows := func(p string) map[int]string {
		db := open(p)
		defer db.Close()
		rs, err := db.Query(`SELECT cue_id, content_id || '|' || COALESCE(kind,'-') || '|' || colorTableIndex || '|' || cueComment || '|' || inUsec || '|' || COALESCE(inMpegFrameNumber,'-') || '|' || COALESCE(outMpegFrameNumber,'-') || '|' || hex(somethingNew) FROM cue`)
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		out := map[int]string{}
		for rs.Next() {
			var id int
			var v string
			if err := rs.Scan(&id, &v); err != nil {
				t.Fatal(err)
			}
			out[id] = v
		}
		return out
	}
	lib, err := ReadSQLiteWhole(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(lib.Tracks, func(tr Track) bool { return tr.ID == 1 })
	cues := slices.Clone(lib.Tracks[i].Cues)
	for j := range cues {
		if cues[j].HotCue == 2 {
			cues[j].TimeMS = 2500 // the DJ moves B
		}
	}
	cues = append(cues, Cue{HotCue: 4, TimeMS: 8000, Extended: true}) // and sets D
	if err := UpdateOneLibraryCues(context.Background(), src, map[uint32][]Cue{1: cues}, dst); err != nil {
		t.Fatal(err)
	}
	was, now := rows(src), rows(dst)
	for _, id := range []int{11, 13, 14, 15, 16, 17, 21} {
		if now[id] != was[id] {
			t.Errorf("row %d: %q, was %q", id, now[id], was[id])
		}
		delete(now, id)
	}
	// B moved, D new, and the row an older build left without seek numbers is written again with them.
	got := make([]string, 0, 3)
	for _, v := range now {
		got = append(got, v)
	}
	slices.Sort(got)
	want := []string{"1|2|0||2500000|0|0|", "1|4|0||8000000|0|0|", "1|5|1|ours, older|7000000|0|0|"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("written rows %q, want %q", got, want)
	}
	// C is set on the deck: the row without a time makes way for it.
	if err := UpdateOneLibraryCues(context.Background(), src, map[uint32][]Cue{1: append(slices.Clone(lib.Tracks[i].Cues), Cue{HotCue: 3, TimeMS: 100, Extended: true})}, dst); err != nil {
		t.Fatal(err)
	}
	if _, there := rows(dst)[16]; there {
		t.Error("pad C has two rows")
	}
}
