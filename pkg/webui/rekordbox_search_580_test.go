package webui

// #580: "The search finds nothing while a CDJ's or a rekordbox computer's library is open over Pro DJ Link."

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

var searchTracks580 = []testfixture.SortTrack{
	{Title: "Café del Mar", Artist: "Énergie 52", Album: "Ibiza Classics", Genre: "Trance", Label: "Superstition", Added: "2025-01-01"},
	{Title: "Strings of Life", Artist: "Derrick May", Album: "Innovator", Genre: "Détroit Techno", Added: "2025-03-01"},
	{Title: "La Mer", Artist: "Trénet", Album: "Chansons", Genre: "Chanson", Added: "2025-02-01"},
	{Title: "Marmion - Schöneberg", Artist: "Marmion", Album: "Berlin", Genre: "Trance", Added: "2024-01-01"},
	{Title: "Đường Về Nhà", Artist: "Đen Vâu", Album: "Show", Genre: "Rap", Added: "2026-01-01"},
}

// searchReply is what Engine reads of a search.
type searchReply580 struct {
	Tracks struct {
		TotalNumberOfItems int
		Items              []struct {
			ID    int64
			Title string
		}
	}
}

func search580(t *testing.T, base, query, page string) (string, searchReply580) {
	t.Helper()
	if page == "" {
		page = "limit=50&offset=0"
	}
	var reply searchReply580
	tidalGet(t, base, "/v1/search?query="+url.QueryEscape(query)+"&types=TRACKS&"+page, 200, &reply)
	var names []string
	for _, item := range reply.Tracks.Items {
		if !strings.HasPrefix(item.Title, "This computer") {
			names = append(names, item.Title)
		}
	}
	return strings.Join(names, "|"), reply
}

var searchCases580 = []struct{ query, want string }{
	{"cafe", "Café del Mar"},
	{"CAFÉ MAR", "Café del Mar"},
	{"mar cafe", "Café del Mar"},                    // any order
	{"energie ibiza", "Café del Mar"},               // artist and album, without accents
	{"superstition", "Café del Mar"},                // the label
	{"trance", "Café del Mar|Marmion - Schöneberg"}, // the genre; by title without a choice
	{"mar", "Café del Mar|Marmion - Schöneberg"},    // a part of a word, in the title or the artist
	{"schoneberg", "Marmion - Schöneberg"},          //
	{"duong ve", "Đường Về Nhà"},                    // letters that carry no mark to take off
	{"detroit may", "Strings of Life"},              // genre and artist together
	{"mer trenet", "La Mer"},                        //
	{"delm", ""},                                    // never across two fields: "del M" is two words
	{"Ibiza Innovator", ""},                         // every word, not any
}

func checkSearch580(t *testing.T, base string) {
	t.Helper()
	for _, c := range searchCases580 {
		if got, reply := search580(t, base, c.query, ""); got != c.want {
			t.Errorf("search %q: %q, want %q", c.query, got, c.want)
		} else if c.want == "" && (reply.Tracks.TotalNumberOfItems != 0 || len(reply.Tracks.Items) != 0) {
			t.Errorf("search %q found nothing and says %d", c.query, reply.Tracks.TotalNumberOfItems)
		}
	}
}

// A CDJ-3000's USB on the link: its export is searched, without a request to the player for each letter.
func TestSearchFindsALinkedPlayersStick_580(t *testing.T) {
	e := newRbxEnv(t, nil)
	usb := t.TempDir()
	testfixture.Write(t, usb, "PIONEER/rekordbox/export.pdb", testfixture.SortPDB(searchTracks580))
	for _, track := range searchTracks580 {
		testfixture.Write(t, usb, "Contents/"+track.Title+".wav", testfixture.WAV(false))
	}
	nfs := &prolink.NFSServer{Root: usb}
	if err := nfs.Listen("127.63.0.9:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nfs.Close)
	oldNFS, oldRoom, oldDir := rbxPlayerNFS, rbxRoom, rbxAnalysisDir
	t.Cleanup(func() { rbxPlayerNFS, rbxRoom, rbxAnalysisDir = oldNFS, oldRoom, oldDir })
	var asked atomic.Int32
	rbxPlayerNFS = func(ip net.IP) *prolink.NFSClient {
		asked.Add(1)
		return &prolink.NFSClient{IP: ip, Portmap: nfs.PortmapPort(), Timeout: time.Second}
	}
	rbxRoom = func(*syscall.Statfs_t, int64) int64 { return 1 << 30 }
	rbxAnalysisDir = t.TempDir()
	t.Cleanup(rbxAnalysisJobs.Wait)
	snap, _ := json.Marshal(prolink.Snapshot{Devices: []prolink.Device{{Name: "CDJ-3000", Number: 2, Address: "127.63.0.9", PacketType: 0x06, LastSeen: time.Now().Add(time.Hour)}}})
	os.WriteFile(filepath.Join(e.s.cfg.StateDir, "prolink.json"), snap, 0o644)
	var ui struct{ RekordboxName string }
	for i := 0; i < 200 && ui.RekordboxName == ""; i++ {
		tidalGet(t, e.base, "/v1/enginex/ui", 200, &ui)
		time.Sleep(10 * time.Millisecond)
	}
	e.playlistTitles(t) // the DJ opens the source: the export is read
	before := asked.Load()
	checkSearch580(t, e.base)
	for _, q := range []string{"s", "st", "str", "stri", "strin", "string"} { // typing
		search580(t, e.base, q, "")
	}
	// A unit that has not asked for the players' media in a while finds them at the first letter all the same.
	rbxMediaChecks.Lock()
	rbxMediaChecks.m["127.63.0.9"].seen = time.Now().Add(-time.Minute)
	rbxMediaChecks.Unlock()
	if got, _ := search580(t, e.base, "cafe mar", ""); got != "Café del Mar" {
		t.Errorf("after a pause: %q", got)
	}
	// Both slots, once each at most (the empty SD slot is remembered): no request per letter.
	if n := asked.Load() - before; n > 2 {
		t.Errorf("the player was asked %d times while typing", n)
	}
	// The sort menu orders what was found.
	sortValueChoose(t, e.base, "dateImported", "desc")
	if got, _ := search580(t, e.base, "a", ""); got != "Đường Về Nhà|Strings of Life|La Mer|Café del Mar|Marmion - Schöneberg" {
		t.Errorf("newest first: %s", got)
	}
	// Engine asks for six pages of every search, most of them past the end: the menu still hears that the list has years.
	for _, offset := range []string{"0", "100", "200", "300", "400", "500"} {
		search580(t, e.base, "mer trenet", "limit=100&offset="+offset)
	}
	var shown rbxShownReply
	tidalGet(t, e.base, "/v1/enginex/rekordbox/list", 200, &shown)
	if !shown.Year || shown.PlayOrder {
		t.Errorf("what a search found of a player's stick: %+v", shown)
	}
	// Further pages of the same search.
	if got, reply := search580(t, e.base, "a", "limit=2&offset=2"); got != "La Mer|Café del Mar" || reply.Tracks.TotalNumberOfItems != 5 {
		t.Errorf("page: %s of %d", got, reply.Tracks.TotalNumberOfItems)
	}
	// A result loads as a row of a list does: its file is found on the player and copied.
	_, reply := search580(t, e.base, "strings", "")
	if len(reply.Tracks.Items) != 1 {
		t.Fatalf("strings: %+v", reply.Tracks)
	}
	var info map[string]any
	tidalGet(t, e.base, "/v1/tracks/"+strconv.FormatInt(reply.Tracks.Items[0].ID, 10)+"/playbackinfopostpaywall", 200, &info)
}

// rekordbox on a computer: the collection is read once, not for every letter.
func TestSearchFindsAComputersCollection_580(t *testing.T) {
	var reads atomic.Int32
	e := newRbxEnv(t, nil)
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) { return searchRbxLink580{reads: &reads}, nil }
	checkSearch580(t, e.base)
	if n := reads.Load(); n != 1 {
		t.Errorf("the collection was read %d times", n)
	}
}

type searchRbxLink580 struct {
	fakeRbxLink
	reads *atomic.Int32
}

func (l searchRbxLink580) Tracks() ([]prolink.RekordboxTrack, error) {
	l.reads.Add(1)
	var rows []prolink.RekordboxTrack
	for i, t := range searchTracks580 {
		row := prolink.RekordboxTrack{ID: uint32(i + 1), Title: t.Title, Artist: t.Artist, DurationMS: 1000}
		setSearchFields580(&row, t)
		rows = append(rows, row)
	}
	return rows, nil
}
