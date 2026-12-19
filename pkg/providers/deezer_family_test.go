package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDeezerIdentifyARLProfiles(t *testing.T) {
	const arl = "0123456789abcdef0123456789abcdef0123456789abcdef"

	t.Run("family master collects loggable deduplicated child accounts", func(t *testing.T) {
		var childHits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.Header.Get("Cookie"), "arl="+arl) {
				t.Errorf("missing arl cookie on %s", r.URL)
			}
			switch r.URL.Query().Get("method") {
			case "deezer.getUserData":
				http.SetCookie(w, &http.Cookie{Name: "sid", Value: "gw-session-1", Path: "/"})
				ioJSON(w, `{"results":{"checkForm":"tok-check-1","USER":{"USER_ID":"100","BLOG_NAME":"Family Admin","MULTI_ACCOUNT":{"ENABLED":true,"IS_SUB_ACCOUNT":false}}}}`)
			case "deezer.getChildAccounts":
				childHits.Add(1)
				if !strings.Contains(r.Header.Get("Cookie"), "sid=gw-session-1") {
					t.Errorf("getChildAccounts missing sid cookie from cookiejar: %q", r.Header.Get("Cookie"))
				}
				if got := r.URL.Query().Get("api_token"); got != "tok-check-1" {
					t.Errorf("getChildAccounts api_token=%q, want tok-check-1", got)
				}
				ioJSON(w, `{"results":[
					{"USER_ID":100,"BLOG_NAME":" Family Admin ","EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}},
					{"USER_ID":"200","BLOG_NAME":"Partner","EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}},
					{"USER_ID":"200","BLOG_NAME":"Duplicate","EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}},
					{"USER_ID":"300","BLOG_NAME":"Locked Kid","EXTRA_FAMILY":{"IS_LOGGABLE_AS":false}},
					{"USER_ID":"0","BLOG_NAME":"Invalid","EXTRA_FAMILY":{"IS_LOGGABLE_AS":true}}
				]}`)
			default:
				t.Fatalf("unexpected gateway method %s", r.URL.Query().Get("method"))
			}
		}))
		defer srv.Close()

		d := &Deezer{GatewayURL: srv.URL}
		adminID, profiles, err := d.IdentifyARLProfiles(context.Background(), arl)
		if err != nil {
			t.Fatalf("IdentifyARLProfiles: %v", err)
		}
		if adminID != "100" || childHits.Load() != 1 {
			t.Fatalf("adminID=%q childHits=%d", adminID, childHits.Load())
		}
		if len(profiles) != 2 || profiles[0] != (DeezerProfile{ID: "100", Name: "Family Admin"}) || profiles[1] != (DeezerProfile{ID: "200", Name: "Partner"}) {
			t.Fatalf("profiles=%+v", profiles)
		}
		id, err := d.IdentifyARL(context.Background(), arl)
		if err != nil || id != "100" {
			t.Fatalf("IdentifyARL=%q err=%v", id, err)
		}
	})

	t.Run("sub-account and non-family accounts skip getChildAccounts", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body string
			want DeezerProfile
		}{
			{
				name: "sub-account",
				body: `{"results":{"checkForm":"tok","USER":{"USER_ID":200,"BLOG_NAME":"Partner","MULTI_ACCOUNT":{"ENABLED":true,"IS_SUB_ACCOUNT":true}}}}`,
				want: DeezerProfile{ID: "200", Name: "Partner"},
			},
			{
				name: "solo account",
				body: `{"results":{"checkForm":"tok","USER":{"USER_ID":500,"BLOG_NAME":"Solo","MULTI_ACCOUNT":{"ENABLED":false,"IS_SUB_ACCOUNT":false}}}}`,
				want: DeezerProfile{ID: "500", Name: "Solo"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if m := r.URL.Query().Get("method"); m != "deezer.getUserData" {
						t.Fatalf("unexpected method %s", m)
					}
					ioJSON(w, tc.body)
				}))
				defer srv.Close()
				d := &Deezer{GatewayURL: srv.URL}
				id, profiles, err := d.IdentifyARLProfiles(context.Background(), arl)
				if err != nil || id != tc.want.ID || len(profiles) != 1 || profiles[0] != tc.want {
					t.Fatalf("id=%q profiles=%+v err=%v", id, profiles, err)
				}
			})
		}
	})

	t.Run("getChildAccounts failure or empty falls back to primary profile", func(t *testing.T) {
		for _, childReply := range []string{"HTTP_500", `{"results":[]}`} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("method") {
				case "deezer.getUserData":
					ioJSON(w, `{"results":{"checkForm":"tok","USER":{"USER_ID":"100","BLOG_NAME":"Admin","MULTI_ACCOUNT":{"ENABLED":true,"IS_SUB_ACCOUNT":false}}}}`)
				case "deezer.getChildAccounts":
					if childReply == "HTTP_500" {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					ioJSON(w, childReply)
				}
			}))
			d := &Deezer{GatewayURL: srv.URL}
			id, profiles, err := d.IdentifyARLProfiles(context.Background(), arl)
			srv.Close()
			if err != nil || id != "100" || len(profiles) != 1 || profiles[0] != (DeezerProfile{ID: "100", Name: "Admin"}) {
				t.Fatalf("reply=%s: id=%q profiles=%+v err=%v", childReply, id, profiles, err)
			}
		}
	})

	t.Run("rejects malformed or logged-out ARL without echoing secret", func(t *testing.T) {
		const malformed = "not-a-valid-arl secret-token!"
		d := &Deezer{}
		if _, _, err := d.IdentifyARLProfiles(context.Background(), malformed); err == nil || strings.Contains(err.Error(), malformed) {
			t.Fatalf("unexpected malformed ARL error: %v", err)
		}
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ioJSON(w, `{"results":{"checkForm":"tok","USER":{"USER_ID":"0"}}}`)
		}))
		defer gw.Close()
		d = &Deezer{GatewayURL: gw.URL}
		if _, _, err := d.IdentifyARLProfiles(context.Background(), arl); err == nil || strings.Contains(err.Error(), arl) {
			t.Fatalf("unexpected logged-out ARL error: %v", err)
		}
	})
}

func TestDeezerGatewayBlocksOffOriginRedirect(t *testing.T) {
	const arl = "0123456789abcdef0123456789abcdef0123456789abcdef"
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), arl) {
			leaked.Store(true)
		}
		ioJSON(w, `{"results":{"USER":{"USER_ID":"999"}}}`)
	}))
	defer other.Close()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/ajax/gw-light.php", http.StatusFound)
	}))
	defer gw.Close()

	d := &Deezer{GatewayURL: gw.URL}
	if _, _, err := d.IdentifyARLProfiles(context.Background(), arl); err == nil {
		t.Fatal("expected off-origin redirect to be rejected")
	}
	if leaked.Load() {
		t.Fatal("arl cookie leaked across origin redirect")
	}
}

func TestDeezerFamilyPrivatePlaylistsAndTracks(t *testing.T) {
	const arl = "0123456789abcdef0123456789abcdef0123456789abcdef"

	t.Run("merges private pageProfile playlists with public playlists and falls back on tracks", func(t *testing.T) {
		var gwTrackCalls atomic.Int32
		pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/user/200/playlists":
				ioJSON(w, `{"data":[{"id":9002,"title":"Public Mix","nb_tracks":1},{"id":9003,"title":"Followed Mix","nb_tracks":4}]}`)
			case "/playlist/9002/tracks":
				ioJSON(w, `{"data":[{"id":10,"title":"Public Song","duration":180,"artist":{"name":"Pub Artist"}}]}`)
			case "/playlist/9001/tracks":
				ioJSON(w, `{"error":{"type":"DataException","message":"private","code":800}}`)
			case "/playlist/9004/tracks":
				ioJSON(w, `{"data":[]}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer pub.Close()

		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.Header.Get("Cookie"), "arl="+arl) {
				t.Errorf("missing arl cookie on %s", r.URL)
			}
			body, _ := io.ReadAll(r.Body)
			switch r.URL.Query().Get("method") {
			case "deezer.getUserData":
				ioJSON(w, `{"results":{"checkForm":"gw-tok","USER":{"USER_ID":"100"}}}`)
			case "deezer.pageProfile":
				var req struct {
					UserID string `json:"USER_ID"`
					Tab    string `json:"tab"`
					Nb     int    `json:"nb"`
				}
				_ = json.Unmarshal(body, &req)
				if req.UserID != "200" || req.Tab != "playlists" || req.Nb != 200 {
					t.Errorf("unexpected pageProfile payload: %s", body)
				}
				ioJSON(w, `{"error":[],"results":{"TAB":{"playlists":{"data":[{"PLAYLIST_ID":"9001","TITLE":"Private Sub Mix","NB_SONG":"2"},{"PLAYLIST_ID":9002,"TITLE":"Public Mix","NB_SONG":1}]}}}}`)
			case "deezer.pagePlaylist":
				gwTrackCalls.Add(1)
				var req struct {
					PlaylistID string `json:"PLAYLIST_ID"`
					Lang       string `json:"lang"`
					Header     bool   `json:"header"`
					Tab        int    `json:"tab"`
					Nb         int    `json:"nb"`
					Start      int    `json:"start"`
				}
				_ = json.Unmarshal(body, &req)
				if req.Lang != "en" || !req.Header || req.Tab != 0 || req.Nb != 1000 || req.Start != 0 {
					t.Errorf("unexpected pagePlaylist payload: %s", body)
				}
				if req.PlaylistID == "9001" {
					ioJSON(w, `{"error":[],"results":{"SONGS":{"total":2,"data":[
						{"SNG_ID":"555","SNG_TITLE":"Private Track","VERSION":"(Extended)","ART_NAME":"Main DJ","ARTISTS":[{"ART_NAME":"Main DJ"},{"ART_NAME":"Guest"}],"ALB_TITLE":"Night LP","ALB_PICTURE":"abc12345hash","ISRC":"USXYZ1100001","DURATION":"215","BPM":"126.5","MEDIA":[{"TYPE":"preview","HREF":"https://cdnt-preview.dzcdn.net/p.mp3"}]},
						{"SNG_ID":"-42","SNG_TITLE":"Personal MP3"}
					]}}}`)
					return
				}
				if req.PlaylistID == "9004" {
					ioJSON(w, `{"error":[],"results":{"SONGS":{"total":1,"data":[{"SNG_ID":777,"SNG_TITLE":"Empty Public Fallback","ART_NAME":"Artist B","DURATION":190}]}}}`)
					return
				}
				t.Fatalf("unexpected pagePlaylist id %q", req.PlaylistID)
			default:
				t.Fatalf("unexpected method %s", r.URL.Query().Get("method"))
			}
		}))
		defer gw.Close()

		d := &Deezer{BaseURL: pub.URL, GatewayURL: gw.URL, UserID: "200", ARL: arl}
		lists, err := d.Playlists(context.Background())
		if err != nil {
			t.Fatalf("Playlists: %v", err)
		}
		if len(lists) != 3 || lists[0].ID != "9001" || lists[0].Count != 2 || lists[1].ID != "9002" || lists[2].ID != "9003" {
			t.Fatalf("lists=%+v", lists)
		}

		// Public playlist stays on public API and skips gateway.
		pubTracks, err := d.Tracks(context.Background(), "9002")
		if err != nil || len(pubTracks) != 1 || pubTracks[0].ID != "10" || gwTrackCalls.Load() != 0 {
			t.Fatalf("pubTracks=%+v err=%v gwTrackCalls=%d", pubTracks, err, gwTrackCalls.Load())
		}

		// Public rejection falls back to deezer.pagePlaylist.
		privTracks, err := d.Tracks(context.Background(), "9001")
		if err != nil || len(privTracks) != 1 {
			t.Fatalf("privTracks=%+v err=%v", privTracks, err)
		}
		tr := privTracks[0]
		if tr.ID != "555" || tr.Title != "Private Track (Extended)" || tr.Artist != "Main DJ, Guest" ||
			tr.Album != "Night LP" || tr.ISRC != "USXYZ1100001" || tr.DurationMS != 215000 || tr.BPM != 126.5 ||
			tr.Preview != "https://cdnt-preview.dzcdn.net/p.mp3" ||
			tr.CoverURL != "https://cdn-images.dzcdn.net/images/cover/abc12345hash/500x500-000000-80-0-0.jpg" {
			t.Fatalf("unexpected parsed track: %+v", tr)
		}

		// Public empty [] also falls back to deezer.pagePlaylist.
		emptyPubTracks, err := d.Tracks(context.Background(), "9004")
		if err != nil || len(emptyPubTracks) != 1 || emptyPubTracks[0].ID != "777" {
			t.Fatalf("emptyPubTracks=%+v err=%v", emptyPubTracks, err)
		}
	})

	t.Run("private-only profile ignores public error when pageProfile succeeds", func(t *testing.T) {
		pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ioJSON(w, `{"error":{"type":"DataException","code":800}}`)
		}))
		defer pub.Close()
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("method") {
			case "deezer.getUserData":
				ioJSON(w, `{"results":{"checkForm":"gw-tok","USER":{"USER_ID":"100"}}}`)
			case "deezer.pageProfile":
				ioJSON(w, `{"error":[],"results":{"TAB":{"playlists":{"data":[{"PLAYLIST_ID":"8801","TITLE":"Private Only","NB_SONG":3}]}}}}`)
			}
		}))
		defer gw.Close()

		d := &Deezer{BaseURL: pub.URL, GatewayURL: gw.URL, UserID: "200", ARL: arl}
		lists, err := d.Playlists(context.Background())
		if err != nil || len(lists) != 1 || lists[0].ID != "8801" {
			t.Fatalf("lists=%+v err=%v", lists, err)
		}
	})

	t.Run("paginates gatewayTracks past 1000 items", func(t *testing.T) {
		var starts []int
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Query().Get("method") {
			case "deezer.getUserData":
				ioJSON(w, `{"results":{"checkForm":"gw-tok","USER":{"USER_ID":"100"}}}`)
			case "deezer.pagePlaylist":
				var req struct {
					Start int `json:"start"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				starts = append(starts, req.Start)
				count := 1000
				if req.Start >= 1000 {
					count = 2
				}
				var items []string
				for i := 0; i < count; i++ {
					items = append(items, fmt.Sprintf(`{"SNG_ID":%d,"SNG_TITLE":"T","ART_NAME":"A","DURATION":10}`, req.Start+i+1))
				}
				ioJSON(w, fmt.Sprintf(`{"error":[],"results":{"SONGS":{"total":1002,"data":[%s]}}}`, strings.Join(items, ",")))
			}
		}))
		defer gw.Close()

		d := &Deezer{GatewayURL: gw.URL, UserID: "200", ARL: arl}
		tracks, err := d.Tracks(context.Background(), "999")
		if err != nil || len(tracks) != 1002 || len(starts) != 2 || starts[0] != 0 || starts[1] != 1000 {
			t.Fatalf("len=%d starts=%v err=%v", len(tracks), starts, err)
		}
	})

	t.Run("skips gateway when BaseURL is set without GatewayURL", func(t *testing.T) {
		pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/user/200/playlists":
				ioJSON(w, `{"data":[{"id":1,"title":"Mock","nb_tracks":1}]}`)
			case "/playlist/1/tracks":
				ioJSON(w, `{"error":{"code":800}}`)
			}
		}))
		defer pub.Close()

		d := &Deezer{BaseURL: pub.URL, UserID: "200", ARL: arl}
		if d.useGateway(arl) {
			t.Fatal("useGateway must stay false when BaseURL is set without GatewayURL")
		}
		if lists, err := d.Playlists(context.Background()); err != nil || len(lists) != 1 {
			t.Fatalf("lists=%+v err=%v", lists, err)
		}
		if _, err := d.Tracks(context.Background(), "1"); err == nil {
			t.Fatal("expected public error without gateway fallback")
		}
	})

	t.Run("falls back to public playlists when gateway fails", func(t *testing.T) {
		pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/user/200/playlists" {
				ioJSON(w, `{"data":[{"id":777,"title":"Public Fallback","nb_tracks":5}]}`)
				return
			}
			http.NotFound(w, r)
		}))
		defer pub.Close()
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer gw.Close()

		d := &Deezer{BaseURL: pub.URL, GatewayURL: gw.URL, UserID: "200", ARL: arl}
		lists, err := d.Playlists(context.Background())
		if err != nil || len(lists) != 1 || lists[0].ID != "777" || lists[0].Title != "Public Fallback" {
			t.Fatalf("lists=%+v err=%v", lists, err)
		}
	})
}

func TestDeezerOwnerMethodsAndCacheNamespace(t *testing.T) {
	const arlA = "aaaa0123456789abcdef0123456789abcdef"
	const arlB = "bbbb0123456789abcdef0123456789abcdef"

	var d Deezer
	if d.Ready() {
		t.Fatal("empty Deezer must not be Ready")
	}
	d.SetOwner("100", "")
	if !d.Ready() || d.CacheNamespace() != "100" {
		t.Fatalf("UserID-only Ready=%v ns=%q", d.Ready(), d.CacheNamespace())
	}
	d.SetOwner("", arlA)
	if !d.Ready() {
		t.Fatal("ARL-only Deezer must be Ready")
	}
	d.SetOwner("100", arlA)
	ns100A := d.CacheNamespace()
	if strings.Contains(ns100A, arlA) || !strings.HasPrefix(ns100A, "100:") {
		t.Fatalf("unexpected CacheNamespace %q", ns100A)
	}
	d.SetOwner("200", arlA)
	ns200A := d.CacheNamespace()
	d.SetOwner("200", arlB)
	ns200B := d.CacheNamespace()
	if ns100A == ns200A || ns200A == ns200B || strings.Contains(ns200B, arlB) {
		t.Fatalf("namespaces collided or leaked ARL: %q %q %q", ns100A, ns200A, ns200B)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if (i+j)%2 == 0 {
					d.SetOwner("100", arlA)
				} else {
					d.SetOwner("200", arlB)
				}
				_ = d.Ready()
				_ = d.CacheNamespace()
			}
		}(i)
	}
	wg.Wait()
}
