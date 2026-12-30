package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSQLiteROAgainstSQLite(t *testing.T) {
	b, err := os.ReadFile("/tmp/sqlt/truth.json")
	if err != nil {
		t.Skip("no test databases")
	}
	var truth struct {
		Answers map[string]map[string][]int64
		Counts  map[string][2]int64
	}
	if err := json.Unmarshal(b, &truth); err != nil {
		t.Fatal(err)
	}
	for name, probes := range truth.Answers {
		db, err := openSQLiteRO("/tmp/sqlt/" + name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		root, cols, err := db.table("Track")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		pc := cols["path"]
		got := map[string][]int64{}
		var n, max int64
		err = db.scanTable(root, func(rowid int64, rec []byte) error {
			c, err := db.columns(rec)
			if err != nil {
				return err
			}
			n++
			if rowid > max {
				max = rowid
			}
			if p, ok := c[pc].(string); ok {
				if _, want := probes[p]; want {
					got[p] = append(got[p], rowid)
				}
			}
			return nil
		})
		db.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c, ok := truth.Counts[name]; ok && (c[0] != n || c[1] != max) {
			t.Errorf("%s: rows %d max id %d, SQLite says %d / %d", name, n, max, c[0], c[1])
		}
		for p, want := range probes {
			if len(got[p]) != len(want) || (len(want) == 1 && got[p][0] != want[0]) {
				t.Errorf("%s: %q got %v want %v", name, p[len(p)-30:], got[p], want)
			}
		}
		t.Logf("%s: %d rows, probes match", name, n)
	}
}

func TestNormLibPath(t *testing.T) {
	for in, want := range map[string]string{
		"../Contents/A/b.mp3":    "Contents/A/b.mp3",
		"..\\Contents\\A\\b.mp3": "Contents/A/b.mp3",
		"Music/x.mp3":            "Engine Library/Music/x.mp3",
		"../../Contents/x.mp3":   "Contents/x.mp3",
	} {
		if got := normLibPath(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
