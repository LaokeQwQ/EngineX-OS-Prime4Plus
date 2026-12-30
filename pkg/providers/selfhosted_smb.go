package providers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/smbclient"
)

func (p *SelfHostedProvider) smbConnect(ctx context.Context) (*smbclient.Client, error) {
	// NAS uses the same resolver/address policy as HTTP; configured filesystem
	// shares also work on direct-cable link-local networks.
	if transport, ok := p.httpClient().Transport.(*http.Transport); ok {
		return smbclient.Dial(ctx, p.cfg.URL, p.cfg.Username, p.cfg.Password, transport.DialContext)
	}
	return smbclient.Dial(ctx, p.cfg.URL, p.cfg.Username, p.cfg.Password, nil)
}

func (p *SelfHostedProvider) smbReadDir(ctx context.Context, dir string) ([]os.FileInfo, error) {
	rel, err := smbclient.Relative(dir)
	if err != nil {
		return nil, err
	}
	c, err := p.smbConnect(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return smbListing(func() ([]os.FileInfo, error) { return c.Share.ReadDir(path.Join(c.Root, rel)) })
}

// go-smb2 v1.1.0 reads past the end of a malformed directory listing and panics (GO-2026-5051, no fixed
// release): a faulty NAS must give an error for that folder, not stop the program. The connection is per call.
func smbListing(read func() ([]os.FileInfo, error)) (entries []os.FileInfo, err error) {
	defer func() {
		if r := recover(); r != nil {
			entries, err = nil, fmt.Errorf("smb: malformed directory listing: %v", r)
		}
	}()
	return read()
}

func (p *SelfHostedProvider) smbTrack(dir string, info os.FileInfo) Track {
	return Track{ID: path.Join(dir, info.Name()), Title: strings.TrimSuffix(info.Name(), path.Ext(info.Name())), Album: path.Clean(dir), Provider: "smb"}
}

// The NAS list also offers deeper folders that hold audio (Genre/Artist/Album), walked over one
// connection. A large share must not stall the browse page, so the walk stops at these bounds.
var (
	smbWalkDepth   = 4
	smbWalkFolders = 500
	smbWalkBudget  = 4 * time.Second
	smbWalkReuse   = 30 * time.Second // the deck pages through the list: one walk serves every page
)

type smbWalkCache struct {
	mu    sync.Mutex // one walk at a time; callers that waited reuse its result
	lists []Playlist
	at    time.Time
	// The songs that the last walk has passed, davWalkSongs at most: what a search knows of folders nobody has opened. Not in the store of single songs
	// (webdavCache): that holds 5,000, and one large folder pushed the songs of all others out of it.
	songs atomic.Pointer[[]davFile]
	cut   atomic.Bool // search retries an incomplete walk after the usual reuse interval
}

// smbSkipped hides, over SMB and WebDAV, NAS housekeeping: Synology's @eaDir thumbnails and #recycle, Windows' recycle
// bin, and the ._ AppleDouble files macOS leaves next to every song it copies to a share.
func smbSkipped(name string, dir bool) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	if !dir {
		return false
	}
	switch strings.ToLower(name) {
	case "@eadir", "#recycle", "#snapshot", "$recycle.bin", "system volume information":
		return true
	}
	return false
}

func smbAudio(e os.FileInfo) bool {
	return e != nil && e.Mode()&os.ModeSymlink == 0 && !e.IsDir() && !smbSkipped(e.Name(), false) && webdavAudioExts[strings.ToLower(path.Ext(e.Name()))]
}

func (p *SelfHostedProvider) smbPlaylists(ctx context.Context) ([]Playlist, error) {
	w := &p.smbWalk
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.lists != nil && time.Since(w.at) < smbWalkReuse {
		return slices.Clone(w.lists), nil
	}
	lists, err := p.smbWalkShare(ctx)
	if err != nil {
		return nil, err
	}
	w.lists, w.at = lists, time.Now()
	return slices.Clone(lists), nil
}

func (p *SelfHostedProvider) smbWalkShare(ctx context.Context) ([]Playlist, error) {
	c, err := p.smbConnect(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	// The budget cancels a read that is still waiting on the NAS, not just the next one.
	walkCtx, cancel := context.WithTimeout(ctx, smbWalkBudget)
	defer cancel()
	sub := c.Share.WithContext(walkCtx)
	type folder struct {
		rel   string
		depth int
	}
	lists := []Playlist{{ID: "root", Title: "Root"}}
	var songs []davFile
	at := map[string]int{} // top-level folders are listed even when the walk never reaches them
	queue := []folder{{".", 0}}
	for read := 0; len(queue) > 0 && read < smbWalkFolders; read++ {
		f := queue[0]
		queue = queue[1:]
		share := c.Share // the root read has the caller's deadline; everything below shares the budget
		if f.rel != "." {
			if walkCtx.Err() != nil {
				break
			}
			share = sub
		}
		entries, err := smbListing(func() ([]os.FileInfo, error) { return share.ReadDir(path.Join(c.Root, f.rel)) })
		if err != nil {
			if f.rel == "." {
				return nil, err
			}
			continue // one unreadable folder keeps the rest browsable
		}
		entries = slices.DeleteFunc(entries, func(e os.FileInfo) bool { return e == nil })
		sort.Slice(entries, func(i, j int) bool { return smbOrder(entries[i].Name()) < smbOrder(entries[j].Name()) })
		count := 0
		for _, e := range entries {
			switch {
			case e.Mode()&os.ModeSymlink == 0 && e.IsDir() && !smbSkipped(e.Name(), true):
				rel := path.Join(f.rel, e.Name())
				if _, err := smbclient.Relative(rel); err != nil {
					continue // a name the playlist could not be opened by
				}
				if f.depth == 0 {
					at[rel] = len(lists)
					lists = append(lists, Playlist{ID: "./" + rel, Title: rel})
				}
				if f.depth < smbWalkDepth {
					queue = append(queue, folder{rel, f.depth + 1})
				}
			case smbAudio(e):
				count++
				if len(songs) < davWalkSongs {
					t := p.smbTrack(f.rel, e)
					songs = append(songs, davFile{t.ID, t.Title})
				}
			}
		}
		if f.rel == "." {
			lists[0].Count = count
		} else if i, ok := at[f.rel]; ok {
			lists[i].Count = count
		} else if count > 0 {
			lists = append(lists, Playlist{ID: "./" + f.rel, Title: f.rel, Count: count})
		}
	}
	// A slow refresh must not replace a full index with just the first folders.
	cut := walkCtx.Err() != nil
	if !cut || p.smbWalk.songs.Load() == nil {
		p.smbWalk.songs.Store(&songs)
	}
	p.smbWalk.cut.Store(cut)
	// Each folder right below its parent: Artist, Artist/Album, Next Artist.
	sort.SliceStable(lists[1:], func(i, j int) bool { return smbOrder(lists[1+i].Title) < smbOrder(lists[1+j].Title) })
	return lists, nil
}

// smbOrder sorts case-insensitively, with Artist/Album right after Artist and before Artist B.
func smbOrder(rel string) string {
	return strings.ReplaceAll(strings.ToLower(rel), "/", "\x00")
}

func (p *SelfHostedProvider) smbPlaylistTracks(ctx context.Context, dir string) ([]Track, error) {
	if dir == "root" || dir == "" {
		dir = "."
	}
	entries, err := p.smbReadDir(ctx, dir)
	if err != nil {
		return nil, err
	}
	var tracks []Track
	for _, e := range entries {
		if smbAudio(e) {
			t := p.smbTrack(dir, e)
			p.cacheWebDAVTrack(t)
			tracks = append(tracks, t)
		}
	}
	return tracks, nil
}

func (p *SelfHostedProvider) smbSearch(ctx context.Context, query string) ([]Track, error) {
	var err error
	if p.smbWalk.songs.Load() == nil || p.smbWalk.cut.Load() {
		// The folder walk keeps the songs it passes, so search reaches subfolders too.
		_, err = p.smbPlaylists(ctx)
	}
	found := p.filenameSearch(query)
	if len(found) > 0 {
		return found, nil // also without a walk: songs of the folders that were opened
	}
	return nil, err
}

func (p *SelfHostedProvider) smbDownloadTrack(ctx context.Context, id, destDir string, maxBytes int64) (string, error) {
	rel, err := smbclient.Relative(id)
	if err != nil {
		return "", err
	}
	c, err := p.smbConnect(ctx)
	if err != nil {
		return "", err
	}
	defer c.Close()
	f, err := c.Share.Open(path.Join(c.Root, rel))
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return "", ErrDownloadTooLarge
	}
	u, _ := smbclient.Parse(p.cfg.URL)
	// A truncated remote file must not be published as a complete download.
	return saveStreamComing(ctx, info.Size(), destDir, nasCacheFilename(u, u.Path+"\x00"+rel, path.Ext(rel)), &smbDownload{f, info.Size()}, maxBytes)
}

type smbDownload struct {
	io.Reader
	remaining int64
}

func (r *smbDownload) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n, err := r.Reader.Read(p[:min(int64(len(p)), r.remaining)])
	r.remaining -= int64(n)
	if err == io.EOF && r.remaining > 0 {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}
