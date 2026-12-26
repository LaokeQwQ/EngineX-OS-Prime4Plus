package bridge

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// A stick with contents that are odd but legal goes through inserts, loads and the DJ's edits. What the DJ did not touch stays
// as it is, byte for byte.

// anlzEntries is every cue entry of an analysis file by list and pad (hot cues) or time, and every other section.
func anlzEntries(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	be, out, sections := binary.BigEndian, map[string]string{}, map[string]int{}
	n := int(be.Uint32(raw[8:]))
	out["behind the end"] = string(raw[n:])
	for off := int(be.Uint32(raw[4:])); off < n; {
		sec := raw[off : off+int(be.Uint32(raw[off+8:]))]
		off += len(sec)
		tag := string(sec[:4])
		if tag != "PCOB" && tag != "PCO2" {
			sections[tag]++
			out[fmt.Sprint(tag, sections[tag])] = string(sec)
			continue
		}
		at, count := 24, int(be.Uint16(sec[18:]))
		if tag == "PCO2" {
			at, count = 20, int(be.Uint16(sec[16:]))
		}
		kind := be.Uint32(sec[12:])
		for range count {
			e := bytes.Clone(sec[at : at+int(be.Uint32(sec[at+8:]))])
			at += len(e)
			key := fmt.Sprintf("%s %d pad %d type %x", tag, kind, be.Uint32(e[12:]), e[16])
			if kind == 0 {
				when := be.Uint32(e[20:])
				if tag == "PCOB" {
					when = be.Uint32(e[32:])
					copy(e[24:28], "\x00\x00\x00\x00") // the links to its neighbours
				}
				key = fmt.Sprintf("%s memory at %d", tag, when)
			}
			if _, twice := out[key]; twice {
				t.Errorf("%s is there twice", key)
			}
			out[key] = string(e)
		}
		out[fmt.Sprintf("%s %d tail", tag, kind)] = string(sec[at:])
	}
	return out
}

func cueRows(t *testing.T, onePath string) map[string]string {
	t.Helper()
	db, err := sql.Open("sqlite", onePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT * FROM cue ORDER BY cue_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	out := map[string]string{}
	for rows.Next() {
		v, p := make([]any, len(cols)), make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		out[fmt.Sprintf("row %v kind %v", v[0], v[2])] = fmt.Sprintf("%v", v)
	}
	return out
}

func TestWhatTheDJDidNotTouchStaysByteForByte(t *testing.T) {
	be := binary.BigEndian
	blue, green := [4]byte{255, 0x30, 0x5a, 0xff}, [4]byte{255, 0x1a, 0xff, 0x00}
	cues := []rekordbox.Cue{
		{HotCue: 1, TimeMS: 500, Name: "Ünïcødé 夜", Color: blue, ColorCode: 1},
		{HotCue: 2, TimeMS: 700},              // plain, no colour
		{HotCue: 3, TimeMS: 800, Color: blue}, // compact with a colour
		{HotCue: 5, TimeMS: 1100, EndMS: 1350, Loop: true, Name: "Roll", Color: green, ColorCode: 0x16, LoopNumerator: 1, LoopDenominator: 2},
		{TimeMS: 30, Name: "Intro", ColorID: 3},
		{TimeMS: 1200, Name: "Vocal"},
		{TimeMS: 1500, EndMS: 2500, Loop: true, Name: "Break", ColorID: 6, LoopNumerator: 2, LoopDenominator: 1},
	}
	mount, onePath, note := owedOneStick(t, "lame", cues)
	file := func(ext string) string { return filepath.Join(mount, filepath.FromSlash(issue381ANLZRel(1, ext))) }
	// Longer entries than ours, pads above H, an entry of another type, bytes behind the last entry and behind the file's end.
	for _, ext := range []string{"DAT", "EXT"} {
		raw := mustReadFile(t, file(ext))
		out := bytes.Clone(raw[:be.Uint32(raw[4:])])
		for off := len(out); off < len(raw); {
			sec := bytes.Clone(raw[off : off+int(be.Uint32(raw[off+8:]))])
			off += len(sec)
			tag := string(sec[:4])
			if head := map[string]int{"PCOB": 24, "PCO2": 20}[tag]; head > 0 {
				countAt, typeAt := map[string]int{"PCOB": 18, "PCO2": 16}[tag], map[string]int{"PCOB": 28, "PCO2": 16}[tag]
				body, count := []byte{}, int(be.Uint16(sec[countAt:]))
				var first []byte
				for at := head; at < len(sec); {
					e := bytes.Clone(sec[at : at+int(be.Uint32(sec[at+8:]))])
					at += len(e)
					if len(e) > 48 { // a later rekordbox's own field; the short form has its colour there
						e = append(e, 0x11, 0x22, 0x33, 0x44)
						be.PutUint32(e[8:], uint32(len(e)))
					}
					if first == nil {
						first = e
					}
					body = append(body, e...)
				}
				if be.Uint32(sec[12:]) == 1 && first != nil {
					for pad, typ := range map[uint32]byte{9: 1, 16: 1, 7: 9} {
						e := bytes.Clone(first)
						be.PutUint32(e[12:], pad)
						e[typeAt] = typ
						body, count = append(body, e...), count+1
					}
				}
				sec = append(append(sec[:head], body...), "tail"...)
				be.PutUint16(sec[countAt:], uint16(count))
				be.PutUint32(sec[8:], uint32(len(sec)))
			}
			out = append(out, sec...)
		}
		be.PutUint32(out[8:], uint32(len(out)))
		if err := os.WriteFile(file(ext), append(out, make([]byte, 37)...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", onePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"ALTER TABLE cue ADD COLUMN inMpegFrameNumber integer", "ALTER TABLE cue ADD COLUMN inFileOffsetInBlock integer", "ALTER TABLE cue ADD COLUMN laterField varchar",
		"UPDATE cue SET inMpegFrameNumber=cue_id*7, inFileOffsetInBlock=cue_id*11, laterField='x'||cue_id",
		"UPDATE cue SET inUsec=inUsec+400 WHERE kind IN (1,2)", "UPDATE cue SET inUsec=inUsec-400 WHERE kind=3", // finer than the .EXT's milliseconds
		"UPDATE cue SET colorTableIndex=6, beatLoopNumerator=2, beatLoopDenominator=1 WHERE kind=0 AND cueComment='Break'",
		"UPDATE cue SET colorTableIndex=1 WHERE kind=3", "UPDATE cue SET colorTableIndex=3 WHERE cueComment='Intro'", "UPDATE cue SET beatLoopNumerator=1, beatLoopDenominator=2 WHERE kind=5",
		"INSERT INTO cue(content_id,kind,cueComment,inUsec,outUsec,laterField) VALUES (1,9,'I',1000000,-1,'nine'),(1,16,'P',1100000,-1,'sixteen')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	db.Close()

	state := func() map[string]map[string]string {
		return map[string]map[string]string{"DAT": anlzEntries(t, mustReadFile(t, file("DAT"))), "EXT": anlzEntries(t, mustReadFile(t, file("EXT"))), "OneLibrary": cueRows(t, onePath)}
	}
	stamp := int64(1700001000)
	load := func() {
		mountNow(t, mount, MountOptions{OnDemand: true})
		s := snapshot(t, mount)
		tr := trackOf(t, s, note.Rel)
		if readPerfRow(t, mount, tr.EngineID).untouched() && !hookFill(t, mount, s.LibraryUUID, tr, onDemandPerf(t, mount, s.LibraryUUID, tr), 9) {
			t.Fatal("the load does not fill the row")
		}
	}
	id := func() int64 { return trackOf(t, snapshot(t, mount), note.Rel).EngineID }
	before := state()
	check := func(when string, touched ...string) {
		t.Helper()
		after := state()
		for f, had := range before {
			for key, raw := range had {
				if slices.ContainsFunc(touched, func(s string) bool { return strings.Contains(key, s) }) {
					continue
				}
				if got, ok := after[f][key]; !ok {
					t.Errorf("%s: %s: %s is gone: %.200q", when, f, key, raw)
				} else if got != raw {
					t.Errorf("%s: %s: %s changed\n had %q\n has %q", when, f, key, raw, got)
				}
			}
			for key := range after[f] {
				if _, ok := had[key]; !ok && !slices.ContainsFunc(touched, func(s string) bool { return strings.Contains(key, s) }) {
					t.Errorf("%s: %s: %s is new: %.200q", when, f, key, after[f][key])
				}
			}
		}
		before = after
	}
	// The stick is new to the deck: the insert reads it as it is now.
	if err := os.RemoveAll(filepath.Join(mount, "Engine Library")); err != nil {
		t.Fatal(err)
	}
	t.Setenv(rbstate.StageEnv, t.TempDir())
	before = state()
	load()
	passNow(t, mount)
	check("a load without an edit")
	for round := range 3 {
		stamp += 10
		ms := 1000 + 40*float64(round)
		rules8Edit(t, mount, id(), 3, ms, stamp) // pad D: set, then moved
		if wb := passNow(t, mount); wb.FilesUpdated == 0 {
			t.Fatal("the edit was not written")
		}
		check(fmt.Sprintf("round %d, pad D set", round), "pad 4 ", "kind 4")
		if wb := passNow(t, mount); wb.FilesUpdated != 0 {
			t.Errorf("round %d: written again without an edit: %v", round, wb.Changes)
		}
		load()
		passNow(t, mount)
		check(fmt.Sprintf("round %d, put in again", round))
	}
	deletePad(t, mount, id(), 1)
	passNow(t, mount)
	check("pad B deleted", "pad 2 ", "kind 2")
	if extHasPad(t, mount, 1, 2) {
		t.Error("the deleted pad B is still in rekordbox's file")
	}
	load()
	passNow(t, mount)
	check("put in again after the deletion")
}
