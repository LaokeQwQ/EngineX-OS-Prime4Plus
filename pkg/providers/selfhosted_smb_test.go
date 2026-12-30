package providers

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testsmb"
)

func TestSMBNASUsesTheHTTPDialPolicy(t *testing.T) {
	blocked := errors.New("NAS address policy rejected target")
	calls := 0
	httpClient := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 3*time.Second {
			t.Error("SMB connect has no bounded deadline")
		}
		return nil, blocked
	}}}
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: "smb://share.invalid/music"}, httpClient)
	if _, err := p.Playlists(context.Background()); !errors.Is(err, blocked) {
		t.Fatalf("browse ignored the NAS dial policy: %v", err)
	}
	if _, err := p.DownloadTrack(context.Background(), "a.mp3", t.TempDir()); !errors.Is(err, blocked) {
		t.Fatalf("download ignored the NAS dial policy: %v", err)
	}
	if calls != 2 {
		t.Fatalf("NAS dial policy called %d times", calls)
	}
}

func TestSMBNASBrowseSearchAndDownload(t *testing.T) {
	s := testsmb.Start(t)
	os.MkdirAll(filepath.Join(s.Root, "Sets"), 0700)
	os.WriteFile(filepath.Join(s.Root, "Björk.mp3"), []byte("ID3 fixture"), 0600)
	os.WriteFile(filepath.Join(s.Root, "Sets", "Été.flac"), []byte("fLaC fixture"), 0600)
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password, Enabled: true}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lists, err := p.Playlists(ctx)
	if err != nil || len(lists) != 2 || lists[0].Count != 1 || lists[1].Title != "Sets" {
		t.Fatalf("playlists: %+v %v", lists, err)
	}
	tracks, err := p.Tracks(ctx, "Sets")
	if err != nil || len(tracks) != 1 || tracks[0].Title != "Été" {
		t.Fatalf("tracks: %+v %v", tracks, err)
	}
	hits, err := p.Search(ctx, "bjÖrk")
	if err != nil || len(hits) != 1 {
		t.Fatalf("search: %+v %v", hits, err)
	}
	file, err := p.DownloadTrack(ctx, tracks[0].ID, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != "fLaC fixture" {
		t.Fatalf("download: %q %v", b, err)
	}
	if _, err := p.DownloadTrack(ctx, "../outside.mp3", t.TempDir()); err == nil {
		t.Fatal("accepted path outside configured folder")
	}
	bad := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: "wrong"}, nil)
	started := time.Now()
	if _, err := bad.Playlists(ctx); err == nil || time.Since(started) > 4*time.Second {
		t.Fatalf("wrong password: %v after %s", err, time.Since(started))
	}
}

func TestSMBNASCacheSeparatesBaseFolders(t *testing.T) {
	s := testsmb.Start(t)
	dest := t.TempDir()
	files := map[string]string{}
	for _, folder := range []string{"A", "B"} {
		os.MkdirAll(filepath.Join(s.Root, folder), 0700)
		os.WriteFile(filepath.Join(s.Root, folder, "track.mp3"), []byte(folder), 0600)
		p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL + "/" + folder, Username: s.User, Password: s.Password}, nil)
		file, err := p.DownloadTrack(context.Background(), "track.mp3", dest)
		if err != nil {
			t.Fatal(err)
		}
		files[folder] = file
	}
	if files["A"] == files["B"] {
		t.Fatal("different remote folders share a cache file")
	}
	for folder, file := range files {
		b, err := os.ReadFile(file)
		if err != nil || string(b) != folder {
			t.Fatalf("cache for %s: %q %v", folder, b, err)
		}
	}
}

func TestSMBNASFolderNamedRoot(t *testing.T) {
	s := testsmb.Start(t)
	os.MkdirAll(filepath.Join(s.Root, "root"), 0700)
	os.WriteFile(filepath.Join(s.Root, "root", "a.mp3"), []byte("ID3 fixture"), 0600)
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	lists, err := p.Playlists(context.Background())
	if err != nil || len(lists) != 2 {
		t.Fatalf("playlists: %+v %v", lists, err)
	}
	tracks, err := p.Tracks(context.Background(), lists[1].ID)
	if err != nil || len(tracks) != 1 || tracks[0].Title != "a" || tracks[0].ID != "root/a.mp3" || tracks[0].Album != "root" {
		t.Fatalf("folder named root is confused with the root playlist: %+v %v", tracks, err)
	}
}

func TestSMBNASListsNestedFoldersAndSkipsHousekeeping(t *testing.T) {
	s := testsmb.Start(t)
	write := func(rel string) {
		full := filepath.Join(s.Root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(full), 0700)
		os.WriteFile(full, []byte("ID3 fixture"), 0600)
	}
	write("House/Artist B/Album/b.mp3")
	write("House/Artist/Album/a.mp3")
	write("House/Artist/Album/._a.mp3")
	write("House/Artist/Album/@eaDir/a.mp3/SYNOAUDIO.jpg")
	write("House/Artist/Album/@eaDir/cover.mp3") // within the walk's depth: listed if @eaDir were walked
	write("House/Artist/notes.txt")
	write("#recycle/old.mp3")
	write("$Recycle.Bin/old-windows.mp3")
	write("@eaDir/x.mp3")
	write(".Trashes/y.mp3")
	write("Empty/readme.txt")
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lists, err := p.Playlists(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range lists {
		got = append(got, fmt.Sprintf("%s:%d", l.Title, l.Count))
	}
	// Top-level folders stay listed; deeper ones only when they hold audio.
	want := "Root:0 Empty:0 House:0 House/Artist/Album:1 House/Artist B/Album:1"
	if strings.Join(got, " ") != want {
		t.Fatalf("playlists = %q, want %q", strings.Join(got, " "), want)
	}
	tracks, err := p.Tracks(ctx, lists[3].ID)
	if err != nil || len(tracks) != 1 || tracks[0].ID != "House/Artist/Album/a.mp3" {
		t.Fatalf("nested folder tracks: %+v %v", tracks, err)
	}
	fresh := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	if hits, err := fresh.Search(ctx, "b.mp3"); err != nil || len(hits) != 1 || hits[0].ID != "House/Artist B/Album/b.mp3" {
		t.Fatalf("search below the root: %+v %v", hits, err)
	}
	// The deck asks for the list page by page: later pages reuse the walk instead of redoing it.
	s.Stop()
	if again, err := p.Playlists(ctx); err != nil || len(again) != len(lists) {
		t.Fatalf("second page walked the share again: %+v %v", again, err)
	}
}

// The store of single songs holds 5,000. One folder of that size pushed every other song out of it, and with it out of the search (#606): the walk keeps
// the songs it has passed by itself, and the store has only those of folders that were opened.
func TestSMBNASSearchKnowsMoreSongsThanTheStoreHolds(t *testing.T) {
	s := testsmb.Start(t)
	write := func(rel string) {
		full := filepath.Join(s.Root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("ID3 fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 6 {
		write(fmt.Sprintf("Big/File-%d.mp3", i))
	}
	write("House/Home Song.mp3")
	write("A/B/C/D/E/Too Deep.mp3") // below the walk: known once its folder is opened
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	p.maxCache = 3
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	found := func(query string, want ...string) {
		t.Helper()
		hits, err := p.Search(ctx, query)
		var got []string
		for _, h := range hits {
			got = append(got, h.ID)
			if h.Provider != "smb" || h.Album != filepath.ToSlash(filepath.Dir(h.ID)) {
				t.Errorf("%q: %+v", query, h)
			}
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q finds %q (%v), want %q", query, got, err, want)
		}
	}
	if _, err := p.Playlists(ctx); err != nil {
		t.Fatal(err)
	}
	found("home", "House/Home Song.mp3")
	if tracks, err := p.Tracks(ctx, "House"); err != nil || len(tracks) != 1 {
		t.Fatalf("House: %+v %v", tracks, err)
	}
	if tracks, err := p.Tracks(ctx, "Big"); err != nil || len(tracks) != 6 {
		t.Fatalf("Big: %+v %v", tracks, err)
	}
	found("home", "House/Home Song.mp3") // once, though it was passed and opened
	found("file-0", "Big/File-0.mp3")
	found("deep")
	if _, err := p.Tracks(ctx, "A/B/C/D/E"); err != nil {
		t.Fatal(err)
	}
	found("deep", "A/B/C/D/E/Too Deep.mp3")
	// Without a connection what is known is still found.
	s.Stop()
	found("home", "House/Home Song.mp3")
	fresh := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	if hits, err := fresh.Search(ctx, "home"); err == nil || len(hits) != 0 {
		t.Errorf("a server that never answered: %+v %v", hits, err)
	}
}

func TestSMBNASSearchAfterASlowWalk(t *testing.T) {
	s := testsmb.Start(t)
	dir := filepath.Join(s.Root, "Album")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Song.mp3"), []byte("ID3 fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	budget, reuse := smbWalkBudget, smbWalkReuse
	defer func() { smbWalkBudget, smbWalkReuse = budget, reuse }()
	smbWalkBudget, smbWalkReuse = 0, 0
	search := func(query string, want int) {
		t.Helper()
		if songs, err := p.smbSearch(t.Context(), query); err != nil || len(songs) != want {
			t.Errorf("%q gave %d, want %d: %v", query, len(songs), want, err)
		}
	}
	search("Album", 0)
	smbWalkBudget = budget
	search("Album", 1)
	if _, err := p.smbPlaylists(t.Context()); err != nil {
		t.Fatal(err)
	}
	smbWalkBudget = 0
	if _, err := p.smbPlaylists(t.Context()); err != nil {
		t.Fatal(err)
	}
	search("Album", 1)
}

func TestSMBNASSearchUsesLiteralFolderNames(t *testing.T) {
	s := testsmb.Start(t)
	for _, folder := range []string{"#1 Hits/Artist", "100%Beef"} {
		dir := filepath.Join(s.Root, folder)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Song.mp3"), []byte("ID3 fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	for _, query := range []string{"artist", "100%beef"} {
		if songs, err := p.smbSearch(t.Context(), query); err != nil || len(songs) != 1 {
			t.Errorf("%q gave %d, want 1: %v", query, len(songs), err)
		}
	}
}

func TestSMBNASWalkLimitKeepsTopLevelFolders(t *testing.T) {
	s := testsmb.Start(t)
	for _, d := range []string{"A", "B", "C"} {
		os.MkdirAll(filepath.Join(s.Root, d), 0700)
		os.WriteFile(filepath.Join(s.Root, d, "t.mp3"), []byte("ID3 fixture"), 0600)
	}
	old := smbWalkFolders
	smbWalkFolders = 2 // the root and A
	defer func() { smbWalkFolders = old }()
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	lists, err := p.Playlists(context.Background())
	var got []string
	for _, l := range lists {
		got = append(got, fmt.Sprintf("%s:%d", l.Title, l.Count))
	}
	if err != nil || strings.Join(got, " ") != "Root:0 A:1 B:0 C:0" {
		t.Fatalf("cut-short walk = %q %v, want B and C listed but not read", strings.Join(got, " "), err)
	}
}

func TestSMBNASWalkDepthBound(t *testing.T) {
	s := testsmb.Start(t)
	write := func(rel string) {
		full := filepath.Join(s.Root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("ID3 fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("A/B/C/D/in-bound.mp3")
	write("A/B/C/D/E/out-of-bound.mp3")
	p := NewSelfHostedProvider(NASConfig{Protocol: "smb", URL: s.URL, Username: s.User, Password: s.Password}, nil)
	lists, err := p.Playlists(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seenBound, seenTooDeep := false, false
	for _, list := range lists {
		switch list.ID {
		case "./A/B/C/D":
			seenBound = list.Count == 1
		case "./A/B/C/D/E":
			seenTooDeep = true
		}
	}
	if !seenBound || seenTooDeep {
		t.Fatalf("depth-bounded playlists: %+v", lists)
	}
}

func TestSMBFiltersHousekeepingAndSymlinkEntries(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "song.mp3")
	if err := os.WriteFile(target, []byte("ID3 fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked.mp3")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if smbAudio(info) {
		t.Fatal("symlink audio entry was accepted")
	}
	for _, name := range []string{"@eaDir", "#recycle", "#snapshot", "$Recycle.Bin", "System Volume Information", ".Trashes"} {
		if !smbSkipped(name, true) {
			t.Fatalf("housekeeping directory %q was not filtered", name)
		}
	}
}
