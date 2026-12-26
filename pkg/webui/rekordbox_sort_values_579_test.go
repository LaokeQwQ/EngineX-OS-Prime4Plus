package webui

// #579 (follow-up): "Date Added is particularly important to me". A linked player's lists sorted by Date Added, Genre,
// Comment and Year as a stick in the unit is, with that value for the column beside the title.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// sortValueTracks give another order by every value: one and the same date twice, a genre in two cases, a comment of
// spaces alone, and tracks without one.
var sortValueTracks = []testfixture.SortTrack{
	{Title: "One", Added: "2025-06-10", Genre: "house", Comment: "b-side", Year: 2001},
	{Title: "Two", Added: "2026-02-02", Genre: "Ambient", Comment: "Zulu", Year: 1999},
	{Title: "Three", Added: "2024-01-05", Genre: "Techno", Comment: "alpha", Year: 2020},
	{Title: "Four", Added: "2024-03-01", Genre: "Disco", Comment: "Mellow", Year: 1987},
	{Title: "Five", Added: "2024-03-01", Comment: "  "},
	{Title: "Six", Genre: "House"},
}

var sortValueOrders = []struct {
	role, order, want string
}{
	{"default", "asc", "One Two Three Four Five Six"},
	{"dateImported", "asc", "Three Four Five One Two Six"}, // oldest first; the same day keeps the playlist's order
	{"dateImported", "desc", "Two One Four Five Three Six"},
	{"genre", "asc", "Two Four One Six Three Five"}, // without regard to case
	{"genre", "desc", "Three One Six Four Two Five"},
	{"comment", "asc", "Three One Four Two Five Six"}, // none, or spaces alone, last
	{"comment", "desc", "Two Four One Three Five Six"},
	{"year", "asc", "Four Two One Three Five Six"},
	{"year", "desc", "Three One Two Four Five Six"},
	{"default", "desc", "Six Five Four Three Two One"},
}

type rbxShownReply struct {
	PlayOrder, Year bool
	Values          map[string]string
}

// sortValueList reads a list and returns its titles and the gateway's ids of its rows by title.
func sortValueList(t *testing.T, base, uuid, query string) (string, map[string]string) {
	t.Helper()
	var list tidalList
	tidalGet(t, base, "/v1/playlists/"+uuid+"/items"+query, 200, &list)
	var names []string
	ids := map[string]string{}
	for _, raw := range list.Items {
		var row struct {
			Item struct {
				ID    int64
				Title string
			}
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(row.Item.Title, "This computer") { // the computer of this test shares nothing
			continue
		}
		names = append(names, row.Item.Title)
		ids[row.Item.Title] = strconv.FormatInt(row.Item.ID, 10)
	}
	return strings.Join(names, " "), ids
}

func sortValueUUID(t *testing.T, base, suffix string) string {
	t.Helper()
	var lists tidalList
	tidalGet(t, base, "/v1/users/1/playlists", 200, &lists)
	for _, raw := range lists.Items {
		var p tidalPlaylist
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(p.Title, suffix) {
			return p.UUID
		}
	}
	t.Fatalf("no list %q", suffix)
	return ""
}

// The deck's screen saves a choice of the menu as it does here.
func sortValueChoose(t *testing.T, base, role, order string) {
	t.Helper()
	resp, err := http.Post(base+"/v1/enginex/ui", "application/json", strings.NewReader(`{"streamSortRole":"`+role+`","streamSortOrder":"`+order+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("the choice %s %s was refused: %d", role, order, resp.StatusCode)
	}
}

// A CDJ-3000's USB on the link: its export has all four values.
func TestRekordboxMediumListsSortByDateGenreCommentYear_579(t *testing.T) {
	e := newRbxEnv(t, nil)
	usb := t.TempDir()
	testfixture.Write(t, usb, "PIONEER/rekordbox/export.pdb", testfixture.SortPDB(sortValueTracks))
	for _, track := range sortValueTracks { // a list whose first file is not there gets a notice row
		testfixture.Write(t, usb, "Contents/"+track.Title+".wav", []byte("RIFF"))
	}
	nfs := &prolink.NFSServer{Root: usb}
	if err := nfs.Listen("127.63.0.8:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nfs.Close)
	oldNFS, oldRoom, oldDir := rbxPlayerNFS, rbxRoom, rbxAnalysisDir
	t.Cleanup(func() { rbxPlayerNFS, rbxRoom, rbxAnalysisDir = oldNFS, oldRoom, oldDir })
	rbxPlayerNFS = func(ip net.IP) *prolink.NFSClient {
		return &prolink.NFSClient{IP: ip, Portmap: nfs.PortmapPort(), Timeout: time.Second}
	}
	rbxRoom = func(*syscall.Statfs_t, int64) int64 { return 1 << 30 }
	rbxAnalysisDir = t.TempDir()
	t.Cleanup(rbxAnalysisJobs.Wait)
	snap, _ := json.Marshal(prolink.Snapshot{Devices: []prolink.Device{{Name: "CDJ-3000", Number: 2, Address: "127.63.0.8", PacketType: 0x06, LastSeen: time.Now().Add(time.Hour)}}})
	os.WriteFile(filepath.Join(e.s.cfg.StateDir, "prolink.json"), snap, 0o644)
	var ui struct{ RekordboxName string }
	for i := 0; i < 200 && ui.RekordboxName == ""; i++ { // the player's media are checked in the background
		tidalGet(t, e.base, "/v1/enginex/ui", 200, &ui)
		time.Sleep(10 * time.Millisecond)
	}
	uuid := sortValueUUID(t, e.base, "USB / Matrix")
	for _, c := range sortValueOrders {
		sortValueChoose(t, e.base, c.role, c.order)
		got, ids := sortValueList(t, e.base, uuid, engineListQuery)
		if got != c.want {
			t.Errorf("%s %s: %s, want %s", c.role, c.order, got, c.want)
			continue
		}
		// In pages, as Engine reads a long list, it is the same list.
		var paged []string
		for offset := 0; offset < len(sortValueTracks); offset += 4 {
			page, _ := sortValueList(t, e.base, uuid, "?limit=4&offset="+strconv.Itoa(offset))
			paged = append(paged, page)
		}
		if strings.Join(paged, " ") != c.want {
			t.Errorf("%s %s in pages: %v, want %s", c.role, c.order, paged, c.want)
		}
		if c.role == "default" {
			continue
		}
		// The column beside the title: the value of each row, as Engine writes it for a stick in the unit.
		var shown rbxShownReply
		var list []string
		for _, id := range ids {
			list = append(list, id)
		}
		tidalGet(t, e.base, "/v1/enginex/rekordbox/list?column="+c.role+"&ids="+strings.Join(list, ","), 200, &shown)
		want := map[string]map[string]string{
			"dateImported": {"One": "10/06/2025", "Six": ""},
			"genre":        {"One": "house", "Five": ""},
			"comment":      {"Two": "Zulu", "Six": ""},
			"year":         {"Three": "2020", "Five": ""},
		}[c.role]
		for title, value := range want {
			if shown.Values[ids[title]] != value {
				t.Errorf("%s column of %s: %q, want %q", c.role, title, shown.Values[ids[title]], value)
			}
		}
		if !shown.PlayOrder || !shown.Year {
			t.Errorf("a player's playlist has a play order and years: %+v", shown)
		}
	}
	// The whole collection has no play order of its own.
	sortValueList(t, e.base, sortValueUUID(t, e.base, "USB / Tracks"), "")
	var shown rbxShownReply
	tidalGet(t, e.base, "/v1/enginex/rekordbox/list", 200, &shown)
	if shown.PlayOrder || !shown.Year {
		t.Errorf("the collection: %+v", shown)
	}
}

// columnRbxLink is a computer: its rows carry none of the values, and it names genre, comment and date in a sort order.
type columnRbxLink struct {
	fakeRbxLink
	noDates *atomic.Bool // set while the analysis of a list that was just answered may still be read
	mu      *sync.Mutex
	asked   *[]string
}

func (l columnRbxLink) Tracks() ([]prolink.RekordboxTrack, error) { return l.PlaylistTracks(0) }

func (l columnRbxLink) PlaylistTracks(uint32) ([]prolink.RekordboxTrack, error) {
	var rows []prolink.RekordboxTrack
	for i, t := range sortValueTracks {
		rows = append(rows, prolink.RekordboxTrack{ID: uint32(i + 1), Title: t.Title, DurationMS: 120000})
	}
	return rows, nil
}

func (l columnRbxLink) Column(playlist uint32, collection bool, column string) (map[uint32]string, error) {
	l.mu.Lock()
	*l.asked = append(*l.asked, column)
	l.mu.Unlock()
	values := map[uint32]string{}
	for i, t := range sortValueTracks {
		v := map[string]string{"genre": t.Genre, "comment": t.Comment}[column]
		if column == "dateImported" && !l.noDates.Load() {
			v = t.Added
		}
		if v != "" {
			values[uint32(i+1)] = v
		}
	}
	return values, nil
}

// rekordbox on a computer: three of the values are asked for, only when a list is sorted by one, and it has no year.
func TestRekordboxComputerListsAskForTheColumnTheySortBy_579(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	var noDates atomic.Bool
	link := columnRbxLink{noDates: &noDates, mu: &mu, asked: &asked}
	e := newRbxEnv(t, nil)
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) { return link, nil }
	uuid := sortValueUUID(t, e.base, "Tracks")
	for _, c := range sortValueOrders {
		if c.role == "year" {
			continue
		}
		mu.Lock()
		asked = nil
		mu.Unlock()
		sortValueChoose(t, e.base, c.role, c.order)
		if got, _ := sortValueList(t, e.base, uuid, engineListQuery); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.role, c.order, got, c.want)
		}
		mu.Lock()
		want := []string{c.role}
		if c.role == "default" {
			want = nil
		}
		if !slices.Equal(asked, want) {
			t.Errorf("%s: the computer was asked for %v", c.role, asked)
		}
		mu.Unlock()
	}
	var shown rbxShownReply
	tidalGet(t, e.base, "/v1/enginex/rekordbox/list", 200, &shown)
	if shown.Year {
		t.Error("a computer's list offers no year")
	}
	// A value the computer does not give leaves the list as it is, in both directions.
	noDates.Store(true)
	for _, order := range []string{"asc", "desc"} {
		sortValueChoose(t, e.base, "dateImported", order)
		if got, _ := sortValueList(t, e.base, uuid, ""); got != "One Two Three Four Five Six" {
			t.Errorf("no dates, %s: %s", order, got)
		}
	}
}
