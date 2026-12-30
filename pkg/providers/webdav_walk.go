package providers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
)

// A WebDAV server is walked below its first folders, as an SMB share is: a folder in a
// folder (Genre/Artist) is a playlist too, and a search knows the songs of folders nobody
// has opened yet. The server may be far away, so a list waits only a moment for the walk and
// shows what is known by then; the walk goes on by itself and the next look has the rest.
var (
	davWalkWait   = 1500 * time.Millisecond
	davWalkBudget = time.Minute
	davWalkReuse  = 5 * time.Minute
	davWalkRetry  = 30 * time.Second // after a walk that could not read every folder
	davWalkPages  = 5 * time.Second  // a list that is still growing stays as shown while the deck asks for its pages
)

const (
	davWalkDepth   = 4
	davWalkFolders = 500
	davWalkAtOnce  = 4
	davWalkSongs   = 20000
	davSearchMost  = defaultMaxCache // as many as before; every row is given an ID of its own that is kept
	davWalkFailed  = 20              // folders that gave no answer: the server is not well, the walk ends
)

type davFolder struct {
	Playlist        // Count is the number of songs in it
	path     string // decoded and clean: one folder has one, however its address is written
	top      string // the path of the first-level folder it is in
	depth    int
	songs    []davFile
}

// davStatusError is a server's refusal to list a folder. It is a StatusError too: a wrong
// password reads "log in again", not "failed to load".
type davStatusError int

func (e davStatusError) Error() string { return fmt.Sprintf("webdav: propfind HTTP %d", int(e)) }
func (e davStatusError) Unwrap() error { return StatusError(e) }

var errWebDAVReading = errors.New("webdav: the folders are still being read")

type davFile struct{ id, title string }

// davWalk is what is known of the server's folders. A round reads each of them once; a walk
// that ends early (a busy server, a minute gone, the login refused) leaves the rest in todo,
// and the next one goes on there instead of asking everything again.
type davWalk struct {
	mu      sync.Mutex
	running chan struct{} // closed when the walk ends; nil when none is running
	stop    context.CancelFunc
	next    time.Time // no new walk before
	cut     bool      // the last walk ended early
	whole   bool      // a round came to its end once
	began   time.Time // this round
	todo    []davFolder
	seen    map[string]bool // the paths met in this round
	found   map[string]davFolder
	shown   []Playlist
	shownAt time.Time

	loads int           // songs and folders the DJ is waiting for
	free  chan struct{} // closed when the last of them is here
	turn  context.Context
	yield context.CancelFunc // of turn
}

// StopWalk ends a walk of the server's folders: for a provider that only tried whether the
// server answers.
func (p *SelfHostedProvider) StopWalk() {
	p.davWalk.mu.Lock()
	defer p.davWalk.mu.Unlock()
	if p.davWalk.stop != nil {
		p.davWalk.stop()
	}
}

// webdavWalk completes the first-level folders in top: their number of songs, and after each
// the folders with songs below it.
func (p *SelfHostedProvider) webdavWalk(ctx context.Context, top []Playlist) []Playlist {
	w := &p.davWalk
	folders := make([]davFolder, 0, len(top))
	for _, f := range top {
		if u, err := resolveWebDAVURL(p.cfg.URL, f.ID); err == nil {
			at := webdavCleanRootPath(u)
			folders = append(folders, davFolder{Playlist: f, path: at, top: at})
		}
	}
	w.mu.Lock()
	if w.running != nil && time.Since(w.shownAt) < davWalkPages {
		defer w.mu.Unlock()
		return slices.Clone(w.shown)
	}
	if w.running == nil && time.Now().After(w.next) {
		w.running = make(chan struct{})
		// Not the caller's context: he turns a page, or gives up. The provider's client ends with its server.
		var walkCtx context.Context
		walkCtx, w.stop = context.WithTimeout(context.WithoutCancel(ctx), davWalkBudget)
		w.turn = nil
		if len(w.todo) == 0 || time.Since(w.began) >= davWalkReuse {
			w.began, w.seen = time.Now(), map[string]bool{}
			w.todo = w.unseen(folders)
		}
		level := w.todo
		w.todo = nil
		go p.webdavWalkFolders(walkCtx, level)
	}
	w.mu.Unlock()
	w.wait(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []Playlist
	below := map[string][]Playlist{}
	for _, d := range w.found {
		if d.depth > 0 && d.Count > 0 {
			below[d.top] = append(below[d.top], d.Playlist)
		}
	}
	for _, f := range folders {
		f.Count = w.found[f.path].Count
		out = append(out, f.Playlist)
		below := below[f.path]
		slices.SortFunc(below, func(a, b Playlist) int {
			return cmp.Or(cmp.Compare(smbOrder(a.Title), smbOrder(b.Title)), cmp.Compare(a.ID, b.ID))
		})
		out = append(out, below...)
	}
	w.shown, w.shownAt = slices.Clone(out), time.Now()
	return out
}

// wait gives the first walk a moment; a later one runs behind what the one before found.
func (w *davWalk) wait(ctx context.Context) {
	w.mu.Lock()
	running, whole := w.running, w.whole
	w.mu.Unlock()
	if running == nil || whole {
		return
	}
	t := time.NewTimer(davWalkWait)
	defer t.Stop()
	select {
	case <-running:
	case <-t.C:
	case <-ctx.Done():
	}
}

// reading reports whether folders are left that no walk has read yet: not finding a song
// says nothing yet.
func (w *davWalk) reading() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.whole && (w.running != nil || w.cut)
}

// known reports whether a search needs no new look at the server.
func (w *davWalk) known() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running != nil || time.Now().Before(w.next)
}

// unseen takes the folders this round has not met, as many as it may still read. Called
// with w.mu held.
func (w *davWalk) unseen(folders []davFolder) (out []davFolder) {
	for _, f := range folders {
		if len(w.seen) >= davWalkFolders {
			break
		}
		if !w.seen[f.path] {
			w.seen[f.path] = true
			out = append(out, f)
		}
	}
	return out
}

// keep notes what is in a folder, up to the songs that may be known in all. Called with w.mu held.
func (w *davWalk) keep(f davFolder, songs []davFile) {
	room := davWalkSongs
	for at, d := range w.found {
		if at != f.path {
			room -= len(d.songs)
		}
	}
	f.Count, f.songs = len(songs), slices.Clone(songs[:min(len(songs), room)])
	if w.found == nil {
		w.found = map[string]davFolder{}
	}
	w.found[f.path] = f
}

// load says that the DJ waits for a song or a folder of this server, until done is called.
// The walk lets go of the requests it has out and sends none meanwhile.
func (w *davWalk) load() (done func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.loads++; w.loads == 1 {
		w.free = make(chan struct{})
		if w.turn != nil {
			w.yield()
		}
	}
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.loads--; w.loads == 0 {
			w.turn = nil
			close(w.free)
		}
	}
}

// myTurn waits until the DJ waits for nothing. Its context ends when he does again.
func (w *davWalk) myTurn(ctx context.Context) (context.Context, error) {
	for ctx.Err() == nil {
		w.mu.Lock()
		if w.loads == 0 {
			if w.turn == nil {
				w.turn, w.yield = context.WithCancel(ctx)
			}
			turn := w.turn
			w.mu.Unlock()
			return turn, nil
		}
		free := w.free
		w.mu.Unlock()
		select {
		case <-free:
		case <-ctx.Done():
		}
	}
	return nil, ctx.Err()
}

func (p *SelfHostedProvider) webdavWalkFolders(ctx context.Context, level []davFolder) {
	w := &p.davWalk
	var left []davFolder // to be asked again
	for len(level) > 0 && ctx.Err() == nil {
		var next []davFolder
		slots := make(chan struct{}, davWalkAtOnce)
		var wg sync.WaitGroup
		for _, f := range level {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				below, songs, err := p.webdavFolderInTurn(ctx, f)
				closed := err != nil && p.webdavClosed(ctx, err)
				w.mu.Lock()
				defer w.mu.Unlock()
				switch {
				case err == nil:
					w.keep(f, songs)
					if f.depth+1 < davWalkDepth {
						next = append(next, below...)
					}
				case closed:
					delete(w.found, f.path)
				default: // one unreadable folder keeps the rest, and what was known of it
					left = append(left, f)
					if errors.Is(err, StatusError(http.StatusTooManyRequests)) || errors.Is(err, StatusError(http.StatusUnauthorized)) || len(left) >= davWalkFailed {
						w.stop()
					}
				}
			})
		}
		wg.Wait()
		slices.SortFunc(next, func(a, b davFolder) int { return cmp.Compare(a.path, b.path) }) // the same ones each time when there are too many
		w.mu.Lock()
		level = w.unseen(next)
		w.mu.Unlock()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cut = ctx.Err() != nil
	w.todo = append(left, level...)
	w.next = time.Now().Add(davWalkRetry)
	if len(w.todo) == 0 {
		w.next, w.whole, w.cut = time.Now().Add(davWalkReuse), true, false
		maps.DeleteFunc(w.found, func(at string, _ davFolder) bool { return !w.seen[at] }) // no longer on the server
	}
	w.stop()
	close(w.running)
	w.running = nil
}

// webdavFolderInTurn reads one folder while the DJ waits for nothing else of this server.
func (p *SelfHostedProvider) webdavFolderInTurn(ctx context.Context, f davFolder) ([]davFolder, []davFile, error) {
	for {
		turn, err := p.davWalk.myTurn(ctx)
		if err != nil {
			return nil, nil, err
		}
		below, songs, err := p.webdavFolder(turn, f)
		if err == nil || turn.Err() == nil {
			return below, songs, err
		}
	}
}

// webdavClosed reports whether a folder that was not read is one this login may not read, or
// that is not there: it is left alone. Some servers answer 401 for such a folder and some
// for a login that is no longer good, and a hotel's Wi-Fi answers with a page of its own for
// everything; the first folder, which could be read, tells them apart.
func (p *SelfHostedProvider) webdavClosed(ctx context.Context, err error) bool {
	var status davStatusError
	switch {
	case errors.Is(err, ErrNotWebDAV) || errors.Is(err, StatusError(http.StatusUnauthorized)):
		_, err = p.webdavPropfind(ctx, p.cfg.URL)
		return err == nil
	case errors.As(err, &status):
		return status < 500 && status != http.StatusTooManyRequests
	}
	return false
}

// webdavFolder reads one folder: the folders and the songs in it.
func (p *SelfHostedProvider) webdavFolder(ctx context.Context, f davFolder) (below []davFolder, songs []davFile, err error) {
	at, err := resolveWebDAVURL(p.cfg.URL, f.ID)
	if err != nil {
		return nil, nil, err
	}
	responses, err := p.webdavPropfind(ctx, at.String())
	if err != nil {
		return nil, nil, err
	}
	self := webdavCleanRootPath(at)
	for _, r := range responses {
		u, err := resolveWebDAVURL(p.cfg.URL, r.Href)
		if err != nil {
			continue
		}
		// Only what is in it: not itself, nor a folder above it that the server lists too.
		at := webdavCleanRootPath(u)
		if !strings.HasPrefix(at, strings.TrimSuffix(self, "/")+"/") || at == self || smbSkipped(path.Base(at), isDavCollection(r)) {
			continue
		}
		if isDavCollection(r) {
			below = append(below, davFolder{Playlist: Playlist{ID: r.Href, Title: f.Title + "/" + davFolderName(r, u)}, path: at, top: f.top, depth: f.depth + 1})
		} else if webdavAudioExts[strings.ToLower(filepath.Ext(u.Path))] {
			t := p.davResponseToTrack(r, f.ID)
			songs = append(songs, davFile{t.ID, t.Title})
		}
	}
	return below, songs, nil
}

func davFolderName(r davResponse, u *url.URL) string {
	if name := getDavProp(r).DisplayName; name != "" {
		return name
	}
	return path.Base(u.Path)
}

// filenameSearch finds the songs whose file name and folders have every word of query, those
// with all of them in the name first. It reads names as people do: "Mr. Fingers" is
// Mr.%20Fingers in a WebDAV address, and a Mac writes an accent as a letter of its own.
func (p *SelfHostedProvider) filenameSearch(query string) []Track {
	plain := func(s string) string { return norm.NFC.String(strings.ToLower(s)) }
	words := strings.Fields(plain(query))
	has := func(text string) bool {
		return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
	}
	root := "" // the server's own address is in every song's: "music" would find them all
	if u, err := url.Parse(p.cfg.URL); err == nil {
		root = strings.TrimSuffix(u.Path, "/")
	}
	type hit struct {
		Track
		name   string
		folder bool // found by its folders' names
	}
	var hits []hit
	look := func(t Track) {
		name, at := plain(t.Title), t.ID
		if t.Provider != "smb" { // SMB IDs are literal paths, including # and %.
			if u, err := url.Parse(at); err == nil {
				at = u.Path
			}
		}
		if has(name) {
			hits = append(hits, hit{t, name, false})
		} else if has(name + " " + plain(strings.TrimPrefix(at, root+"/"))) {
			hits = append(hits, hit{t, name, true})
		}
	}
	p.mu.RLock()
	seen := map[string]bool{}
	for id, t := range p.webdavCache {
		seen[id] = true
		look(t)
	}
	p.mu.RUnlock()
	p.davWalk.mu.Lock()
	for _, f := range p.davWalk.found {
		for _, song := range f.songs {
			if !seen[song.id] {
				look(Track{ID: song.id, Title: song.title, Album: f.ID, Provider: "webdav"})
			}
		}
	}
	p.davWalk.mu.Unlock()
	if songs := p.smbWalk.songs.Load(); songs != nil {
		for _, song := range *songs {
			if !seen[song.id] {
				look(Track{ID: song.id, Title: song.title, Album: path.Dir(song.id), Provider: "smb"})
			}
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.folder != b.folder {
			if a.folder {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.ID, b.ID))
	})
	var out []Track
	for _, h := range hits[:min(len(hits), davSearchMost)] {
		out = append(out, h.Track)
	}
	return out
}
