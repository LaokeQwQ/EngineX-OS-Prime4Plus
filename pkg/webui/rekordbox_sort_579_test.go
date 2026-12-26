package webui

// #579: "changing the track order or sorting by BPM, Artist, Rating, Length, Title or Key refreshes the playlist without changing the displayed
// order". The lists of a player's stick and of rekordbox on a computer were answered before the sort menu's choice was looked at.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// sortRbxLink is a playlist of four tracks, one of them in it twice, and the collection.
type sortRbxLink struct {
	fakeRbxLink
	stars bool // the rows carry the ratings, as those of a player's stick do
}

func (l sortRbxLink) row(id uint32) prolink.RekordboxTrack {
	t := map[uint32]prolink.RekordboxTrack{
		1: {ID: 1, Title: "Charlie", Artist: "Zed", BPM: 130, Key: "C", DurationMS: 300000, Rating: 5},
		2: {ID: 2, Title: "Alpha", Artist: "Yan", BPM: 120, Key: "Abm", DurationMS: 200000, Rating: 1},
		3: {ID: 3, Title: "Bravo", Artist: "Xan", DurationMS: 100000, Rating: 3},
		4: {ID: 4, Title: "Delta", Artist: "Wen", BPM: 125, Key: "E", DurationMS: 250000, Rating: 4},
	}[id]
	if !l.stars {
		t.Rating = 0
	}
	return t
}

func (l sortRbxLink) Tracks() ([]prolink.RekordboxTrack, error) {
	return []prolink.RekordboxTrack{l.row(1), l.row(2), l.row(3), l.row(4)}, nil
}

func (l sortRbxLink) PlaylistTracks(uint32) ([]prolink.RekordboxTrack, error) {
	return []prolink.RekordboxTrack{l.row(1), l.row(2), l.row(3), l.row(4), l.row(2)}, nil
}

// ratedRbxLink is a computer: it says the ratings only when it is asked for them.
type ratedRbxLink struct {
	sortRbxLink
	asked *atomic.Int32
}

func (l ratedRbxLink) Ratings(playlist uint32, collection bool) (map[uint32]int, error) {
	l.asked.Add(1)
	if collection != (playlist == 0) {
		return nil, fmt.Errorf("asked for playlist %d, collection %v", playlist, collection)
	}
	return map[uint32]int{1: 5, 2: 1, 3: 3, 4: 4}, nil
}

func TestRekordboxListsFollowTheSortMenu_579(t *testing.T) {
	var asked atomic.Int32
	for name, link := range map[string]rbxLink{"a player's stick": sortRbxLink{stars: true}, "rekordbox on a computer": ratedRbxLink{asked: &asked}} {
		t.Run(name, func(t *testing.T) {
			e := newRbxEnv(t, nil)
			dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) { return link, nil }
			e.open(t, "▸ Sets")
			uuid := ""
			var lists tidalList
			tidalGet(t, e.base, "/v1/users/1/playlists", 200, &lists)
			for _, raw := range lists.Items {
				var p tidalPlaylist
				if err := json.Unmarshal(raw, &p); err != nil {
					t.Fatal(err)
				}
				if p.Title == "Warm up" {
					uuid = p.UUID
				}
			}
			if uuid == "" {
				t.Fatal("no playlist")
			}
			read := func(query string) []string {
				var rows tidalList
				tidalGet(t, e.base, "/v1/playlists/"+uuid+"/items"+query, 200, &rows)
				names, _ := titles(t, rows.Items)
				return names
			}
			own := []string{"Charlie", "Alpha", "Bravo", "Delta", "Alpha"}
			for _, c := range []struct {
				role, order string
				want        []string
			}{
				{"default", "asc", own},
				{"default", "desc", []string{"Alpha", "Delta", "Bravo", "Alpha", "Charlie"}}, // the track order turned round
				{"bpm", "asc", []string{"Alpha", "Alpha", "Delta", "Charlie", "Bravo"}},      // a track without a tempo is last either way
				{"bpm", "desc", []string{"Charlie", "Delta", "Alpha", "Alpha", "Bravo"}},
				{"key", "asc", []string{"Alpha", "Alpha", "Charlie", "Delta", "Bravo"}},
				{"key", "desc", []string{"Delta", "Charlie", "Alpha", "Alpha", "Bravo"}},
				{"song", "asc", []string{"Alpha", "Alpha", "Bravo", "Charlie", "Delta"}},
				{"song", "desc", []string{"Delta", "Charlie", "Bravo", "Alpha", "Alpha"}},
				{"artist", "asc", []string{"Delta", "Bravo", "Alpha", "Alpha", "Charlie"}},
				{"artist", "desc", []string{"Charlie", "Alpha", "Alpha", "Bravo", "Delta"}},
				{"length", "asc", []string{"Bravo", "Alpha", "Alpha", "Delta", "Charlie"}},
				{"length", "desc", []string{"Charlie", "Delta", "Alpha", "Alpha", "Bravo"}},
				{"rating", "asc", []string{"Alpha", "Alpha", "Bravo", "Delta", "Charlie"}},
				{"rating", "desc", []string{"Charlie", "Delta", "Bravo", "Alpha", "Alpha"}},
				{"default", "asc", own},
			} {
				sort438Choose(t, e.s, c.role, c.order)
				before := asked.Load()
				if got := read(engineListQuery); !slices.Equal(got, c.want) {
					t.Errorf("%s %s: %v, want %v", c.role, c.order, got, c.want)
				}
				if _, computer := link.(ratedRbxLink); computer && (asked.Load() != before) != (c.role == "rating") {
					t.Errorf("%s: the computer was asked for the ratings %d times", c.role, asked.Load()-before)
				}
				// Engine reads a long list in pages: together they are the same list.
				var paged []string
				for offset := 0; offset < len(own); offset += 2 {
					paged = append(paged, read(fmt.Sprintf("?countryCode=US&order=INDEX&orderDirection=ASC&limit=2&offset=%d", offset))...)
				}
				if !slices.Equal(paged, c.want) {
					t.Errorf("%s %s in pages: %v, want %v", c.role, c.order, paged, c.want)
				}
			}
		})
	}
}

// The whole collection is asked for as such.
func TestRekordboxCollectionSortsByRating_579(t *testing.T) {
	var asked atomic.Int32
	e := newRbxEnv(t, nil)
	dialRekordbox = func(context.Context, net.IP, byte) (rbxLink, error) { return ratedRbxLink{asked: &asked}, nil }
	sort438Choose(t, e.s, "rating", "desc")
	if _, names := e.trackIDs(t, "Tracks"); strings.Join(names, " ") != "Charlie Delta Bravo Alpha" || asked.Load() != 1 {
		t.Errorf("%v, asked %d times", names, asked.Load())
	}
}
