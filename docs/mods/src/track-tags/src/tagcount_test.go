package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestTagCount(t *testing.T) {
	info := map[int64]idxTrack{
		1: {title: "One", artist: "Vocal Joe", comment: "#peak #vocal"},
		2: {title: "Two", comment: "#PEAKTIME", genre: "Tech House"},
		3: {title: "House of Three", comment: "#warmup #vocal"},
		4: {title: "Four"},
	}
	tags := [][]string{{"#peak"}, {"#vocal"}, {"Tech", "House"}, {"#none"}}
	for _, c := range []struct {
		q    countAsk
		want string
	}{
		{countAsk{Fields: []string{"song", "comment", "genre"}, Tags: tags}, "{4 [2 2 1 0]}"},
		{countAsk{Words: []string{"#peak"}, Fields: []string{"comment"}, Tags: tags}, "{2 [2 1 0 0]}"},
		{countAsk{Words: []string{"house"}, Fields: []string{"song", "comment"}, Tags: tags}, "{1 [0 1 0 0]}"},
		{countAsk{Words: []string{"vocal"}, All: true, Tags: tags}, "{2 [1 2 0 0]}"},
		{countAsk{Words: []string{"vocal"}, Fields: []string{"artist"}}, "{1 []}"},
	} {
		if got := fmt.Sprint(countIn(info, nil, &c.q)); got != c.want {
			t.Errorf("%+v: %s, want %s", c.q, got, c.want)
		}
	}
}

func TestTagCountRoute(t *testing.T) {
	_, h, _ := deckColourSetup(t, "")
	code, o := localDo(t, h, "POST", "/deck/tagcount", `{"words":[],"fields":["comment"],"tags":[["#red"],["#blue"]]}`)
	if got := fmt.Sprint(o); code != 200 || got != "map[drives:map[USB:[map[hits:2 tags:[1 0]]]]]" {
		t.Fatalf("%d %s", code, got)
	}
	if code, _ := localDo(t, h, "POST", "/deck/tagcount", "x"); code != 400 {
		t.Error(code)
	}
}

func TestTagCountPlaylist(t *testing.T) {
	_, h, _ := deckColourSetup(t, "")
	db := idxDBPath(filepath.Join(os.Getenv("TRACK_TAGS_MEDIA_ROOT"), "USB"))
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
c.execute("CREATE TABLE Playlist (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT, parentListId INTEGER)")
c.execute("CREATE TABLE PlaylistEntity (id INTEGER PRIMARY KEY AUTOINCREMENT, listId INTEGER, trackId INTEGER, databaseUuid TEXT)")
c.executemany("INSERT INTO Playlist VALUES (?,?,?)",[(1,"Set",0),(2,"[1.0] \u25ae EDGE",1),(3,"Empty",0)])
c.executemany("INSERT INTO PlaylistEntity(listId,trackId) VALUES (?,?)",[(1,2),(2,1)])
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", py, db).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for list, want := range map[string]string{
		"[1.0] \u25ae EDGE": "map[USB:[map[hits:1 tags:[1]]]]",
		"Set":               "map[USB:[map[hits:1 tags:[0]] map[hits:2 tags:[1]]]]", // without and with the one in it
		"Empty":             "map[USB:[map[hits:0 tags:[0]]]]",
		"Gone":              "map[]",
	} {
		b, _ := json.Marshal(map[string]any{"list": list, "fields": []string{"comment"}, "tags": [][]string{{"#red"}}})
		if _, o := localDo(t, h, "POST", "/deck/tagcount", string(b)); fmt.Sprint(o["drives"]) != want {
			t.Errorf("%s: %v, want %s", list, o["drives"], want)
		}
	}
}

// 0.49.1: on a stick made with Engine DJ, a playlist names its songs by the computer's library and their numbers there.
func TestTagCountPlaylistFromComputer(t *testing.T) {
	_, h, _ := deckColourSetup(t, "")
	db := idxDBPath(filepath.Join(os.Getenv("TRACK_TAGS_MEDIA_ROOT"), "USB"))
	py := `import sqlite3,sys
c=sqlite3.connect(sys.argv[1])
have=[r[1] for r in c.execute("pragma table_info(Track)")]
for n,t in (("originDatabaseUuid","TEXT"),("originTrackId","INTEGER")):
    if n not in have: c.execute("ALTER TABLE Track ADD COLUMN %s %s" % (n,t))
c.execute("CREATE TABLE IF NOT EXISTS Information (id INTEGER PRIMARY KEY, uuid TEXT)")
if not c.execute("SELECT 1 FROM Information").fetchone(): c.execute("INSERT INTO Information(id,uuid) VALUES (1,'x')")
c.execute("UPDATE Information SET uuid='stick'")
c.execute("UPDATE Track SET originDatabaseUuid='computer', originTrackId=3-id")
c.execute("CREATE TABLE Playlist (id INTEGER PRIMARY KEY AUTOINCREMENT, title TEXT, parentListId INTEGER)")
c.execute("CREATE TABLE PlaylistEntity (id INTEGER PRIMARY KEY AUTOINCREMENT, listId INTEGER, trackId INTEGER, databaseUuid TEXT)")
c.executemany("INSERT INTO Playlist VALUES (?,?,?)",[(1,"Computer",0),(2,"Stick",0),(3,"Other",0)])
c.executemany("INSERT INTO PlaylistEntity(listId,trackId,databaseUuid) VALUES (?,?,?)",[(1,2,"computer"),(2,1,"stick"),(3,1,"other")])
c.commit()`
	if out, err := exec.Command("python3", "-I", "-c", py, db).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for list, want := range map[string]string{ // song 1 has #red; the computer's number for it is 2
		"Computer": "map[USB:[map[hits:1 tags:[1]]]]",
		"Stick":    "map[USB:[map[hits:1 tags:[1]]]]",
		"Other":    "map[USB:[map[hits:0 tags:[0]]]]",
	} {
		b, _ := json.Marshal(map[string]any{"list": list, "fields": []string{"comment"}, "tags": [][]string{{"#red"}}})
		if _, o := localDo(t, h, "POST", "/deck/tagcount", string(b)); fmt.Sprint(o["drives"]) != want {
			t.Errorf("%s: %v, want %s", list, o["drives"], want)
		}
	}
}

func TestTagCountSpeed(t *testing.T) {
	info, q := map[int64]idxTrack{}, countAsk{Fields: []string{"song", "artist", "comment"}}
	for i := int64(0); i < 20000; i++ {
		info[i] = idxTrack{title: fmt.Sprintf("Some Song Title %d (Extended Mix)", i), artist: "An Artist & Another", comment: fmt.Sprintf("#tag%d #tag%d, great intro", i%40, i%37)}
	}
	for i := 0; i < 40; i++ {
		q.Tags = append(q.Tags, []string{fmt.Sprintf("#tag%d", i)})
	}
	at := time.Now()
	countIn(info, nil, &q)
	open := time.Since(at)
	q.Words, at = []string{"#tag3"}, time.Now()
	countIn(info, nil, &q)
	t.Logf("20,000 songs, 40 tags: open %v, after a tag %v", open, time.Since(at))
}
