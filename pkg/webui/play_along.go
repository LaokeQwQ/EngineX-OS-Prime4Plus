package webui

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

// A song of the DJ's own server or account goes on a deck while it still comes in.
//
// Engine downloads a streamed song whole before it loads it: with 3 Mbit/s an MP3 of three minutes takes 20 s, a FLAC a minute. Here Engine's
// download ends early instead, and its file is another one by then: the song as a WAV of its whole length, which fills up while the line
// brings it. The hook lets a read of a part that is not here wait (tools/ui-mod/play_along.h). A WAV, because Engine reads an MP3 to its
// end before it has it on the deck and goes to the end of a FLAC at PLAY; of a WAV it reads what it plays. The samples are those Engine's own
// decoder gives of the finished file (analyzer.OpenComing), so beats and cues stay where they are. The file itself comes in as always and
// is kept as always; the next load of the song plays it.
//
// Whatever is not as expected (a song that does not say how long it is, a line faster than all this, no room, no hook): the deck gets the
// whole song as before, no later than before.
const (
	alongMost     = 3                // songs that come in this way at once: Engine's eight job threads read them too, and wait
	alongQuick    = time.Second      // a download that is over sooner than this is waited for
	alongTail     = time.Second / 2  // and so is what is done with a file after its last byte (cover, tags)
	alongSound    = 2.5              // seconds of sound that are there when the deck gets the song
	alongTempo    = 1.1              // it may play this much faster than it is
	alongBelieved = 0.8              // of the speed that was measured
	alongFinest   = 256 << 20        // an MP3 longer than this as floating point is laid down in 16 bits
	alongLongest  = 1200 << 20       // two hours in 16 bits
	alongMarkSize = 64 << 10         // the answer that Engine's download gets: more than Engine keeps back before it writes
	alongMarkSeen = 1 << 10          // so much of it in a file says that the file is Engine's download
	alongUnwanted = 20 * time.Second // nobody came for a song that is ready: another one was loaded
	alongNoDeck   = 5 * time.Second  // no deck has had the song for so long
	alongLast     = 2 * time.Second  // before Engine gets an error for an answer that takes too long
	alongStays    = time.Minute      // a song that is whole, or broke off, stands in the page for so long
)

// Variables so that tests can have other ones.
var (
	alongPagePath  = "/run/enginex/play-along"
	alongFind      = 3 * time.Second         // Engine writes the first bytes of a download at once
	alongTry       = 2 * time.Second         // between two downloads of a song that a deck has
	alongPatience  = providers.LineLongLimit // wait between attempts, shortened in tests
	alongHookState = readHookRunState
	alongDecode    = func(ctx context.Context, r io.Reader, started func(pid int)) (alongDecoder, error) {
		return analyzer.OpenComing(ctx, r, started)
	}
)

type alongDecoder interface {
	Meta() analyzer.StreamMeta
	ReadInterleaved(b []byte) (int, error)
	Close() error
}

// errAlongAsBefore: the whole song first, as before. The errors that wrap it say why, for the log; a song that is here at once needs no word.
var errAlongAsBefore = errors.New("whole song first")

func alongNot(why string) error { return fmt.Errorf("%w: %s", errAlongAsBefore, why) }

type alongSongs struct {
	s     *Server
	mu    sync.Mutex // before an alongSong's
	songs map[string]*alongSong
	page  *alongPage
	kept  bool // a goroutine keeps the page
	again int  // songs that were let go of and wanted again
	wg    sync.WaitGroup
}

type alongSong struct {
	a       *alongSongs
	ref     trackRef
	src     *alongSource
	ctx     context.Context // of all that is done for the song
	stop    context.CancelFunc
	endWait context.CancelFunc
	laying  context.Context // of the WAV alone
	noMore  context.CancelFunc
	ready   chan struct{} // closed when a deck can have it
	done    chan struct{} // closed when the download is over; path and err are set then
	laid    chan struct{} // closed when nothing is written to file any more
	path    string
	err     error
	head    analyzer.ComingHead // set before ready, like frame
	frame   int                 // bytes of one sample frame in file
	mu      sync.Mutex          // guards the rest
	file    *os.File
	hidden  string // the name under which the file waits for Engine's; "" when it is gone
	size    int64
	here    int64
	place   int // in the page; -1: none
	page    *alongPage
	names   []string // the files of Engine's that are this one
	ids     []int64  // the rows it was loaded from
	isReady bool
	refuse  bool // whole or not at all
	left    bool // nobody wanted it any more
	taken   int  // hand-overs that run
	whole   bool
	lost    bool // it broke off, and a deck has it
	asked   time.Time
	loaded  time.Time // when a deck had it last
	ended   time.Time
}

// dir is where Engine keeps its downloads.
func (a *alongSongs) dir() string { return filepath.Join(shadowDataRoot, "downloads", "TIDAL") }

// theirs says whether the plain file of this song is fetched from where the track is listed. The other services are copy protected, or play
// what another one has: their songs come whole, as before.
func (a *alongSongs) theirs(ref trackRef) bool {
	return a != nil && a.s != nil && a.s.jobs != nil && a.s.jobs.p.Deemix != nil && ref.file == "" && !ref.track.PreviewOnly && openSource(ref.track.Provider)
}

// livePage is the page of the Engine that runs; nil: it has none, and every song is fetched whole. Under a.mu.
func (a *alongSongs) livePage() *alongPage {
	st := alongHookState()
	on := st.ok && !slices.Contains(st.off, "play-along")
	if a.page != nil && on && a.page.still(alongPagePath) {
		return a.page
	}
	if a.page != nil { // that Engine is gone, and so is whoever read its songs
		for _, x := range a.songs {
			x.engineGone(a.page)
		}
		a.page = nil // not unmapped: a song may be writing to it at this moment, and an Engine does not start often
	}
	if on {
		if p := openAlongPage(alongPagePath, st.pid); p != nil {
			a.page = p
			a.inherit(p)
		}
	}
	return a.page
}

// inherit ends the songs that an earlier run of this service has left in the page: nobody brings the rest of them.
func (a *alongSongs) inherit(p *alongPage) {
	places, names := p.left()
	for _, name := range names {
		if !isHex40Lower(name) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(a.dir(), name+".*"))
		for _, f := range files {
			_ = os.Remove(f) // whoever loads the song again gets it anew
		}
	}
	if len(places) > 0 {
		time.AfterFunc(alongStays, func() {
			for _, i := range places {
				p.releaseBroken(i)
			}
		})
	}
}

// sweep takes away what an earlier run has left in Engine's folder.
func (a *alongSongs) sweep() {
	left, _ := filepath.Glob(filepath.Join(a.dir(), ".enginex-*.coming"))
	for _, f := range left {
		_ = os.Remove(f)
	}
}

// coming is the song of ref when it comes in at present and a deck can have it; else nil.
func (a *alongSongs) coming(ref trackRef) *alongSong {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	x := a.songs[a.key(ref)]
	a.mu.Unlock()
	if x == nil {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.isReady || x.refuse || x.lost || x.hidden == "" {
		return nil
	}
	return x
}

// playing is the song that Engine has under path while it is not whole; nil: path is another file, or whole.
func (a *alongSongs) playing(path string) *alongSong {
	if a == nil || path == "" {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var over, current *alongSong // prefer the newest live download when names overlap
	for _, x := range a.songs {
		x.mu.Lock()
		it, lost := !x.whole && slices.ContainsFunc(x.names, func(n string) bool { return filepath.Base(n) == filepath.Base(path) }), x.lost
		x.mu.Unlock()
		if it && !lost && (current == nil || x.asked.After(current.asked)) {
			current = x
		}
		if it && (over == nil || x.asked.After(over.asked)) {
			over = x
		}
	}
	if current != nil {
		return current
	}
	return over
}

// hold waits until the file that a deck plays is whole. Everybody of this service who opens such a file asks here first: the part of a
// song that has not come in reads as silence.
func (a *alongSongs) hold(ctx context.Context, path string) error {
	x := a.playing(path)
	if x == nil {
		return nil
	}
	select {
	case <-x.laid:
	case <-ctx.Done():
		return ctx.Err()
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.whole {
		return errAlongShort
	}
	return nil
}

// fetchFor is fetch for a request of this unit's own Engine: it writes what it gets to a file that can be found. Everybody else gets the whole
// song, and so does a request for a part of it.
func (g *tidalGateway) fetchFor(ctx context.Context, r *http.Request, ref trackRef) (string, *alongSong, error) {
	if a := g.s.along; a != nil && r.Method == http.MethodGet && r.Header.Get("Range") == "" && strings.HasPrefix(r.UserAgent(), "EngineOS/") && isLoopbackRequest(r) {
		return a.fetch(ctx, ref)
	}
	p, err := g.s.jobs.FetchAt(forDeck(ctx), ref.session, ref.track, ref.guest, ref.gen)
	return p, nil, err
}

// key is a song and the list of servers it was listed at: after a change the same number can be another song (#335).
func (*alongSongs) key(ref trackRef) string {
	return refKey(ref) + "\x00" + strconv.FormatUint(ref.gen, 10)
}

// fetch is Jobs.FetchAt for a deck. When the deck can have the song before it is whole, it gives the song back and no path. Just before ctx
// ends, which is an error on the deck's screen, it gives a song of which some sound is there, however slow the line is.
func (a *alongSongs) fetch(ctx context.Context, ref trackRef) (string, *alongSong, error) {
	whole := func() (string, *alongSong, error) {
		p, err := a.s.jobs.FetchAt(forDeck(ctx), ref.session, ref.track, ref.guest, ref.gen)
		return p, nil, err
	}
	if !a.theirs(ref) || a.s.jobs.FileAt(ref.track, ref.gen) != "" {
		return whole()
	}
	x := a.join(ref)
	if x == nil {
		return whole()
	}
	var last <-chan time.Time
	if end, ok := ctx.Deadline(); ok {
		t := time.NewTimer(time.Until(end) - alongLast)
		defer t.Stop()
		last = t.C
	}
	for {
		x.mu.Lock()
		x.asked = time.Now()
		no, yes := x.refuse || x.lost, x.isReady
		x.mu.Unlock()
		if no {
			return whole()
		}
		if yes {
			return "", x, nil
		}
		select {
		case <-x.done:
			return x.path, nil, x.err
		case <-x.ready:
		case <-x.laid: // refused, or ready
		case <-last:
			x.mu.Lock()
			if !x.isReady && !x.refuse && x.head.Rate > 0 && float64(x.here-alongWAVHead) >= alongSound*float64(x.head.Rate*x.frame) {
				x.isReady = true
				close(x.ready)
			}
			x.mu.Unlock()
		case <-ctx.Done():
			return "", nil, ctx.Err()
		}
	}
}

// join is the song of ref that comes in, begun now if need be; nil: it is fetched whole.
func (a *alongSongs) join(ref trackRef) *alongSong {
	key := a.key(ref)
	a.mu.Lock()
	defer a.mu.Unlock()
	if x := a.songs[key]; x != nil {
		x.mu.Lock()
		again := x.left || x.lost || closed(x.done)
		x.mu.Unlock()
		if !again {
			return x
		}
		// It was let go of and is wanted again while the line still brings it: once more from the start, of the same download. Or it
		// broke off, or its file is gone (fetch has looked), and the DJ tries again.
		a.again++
		a.songs[key+"\x00"+strconv.Itoa(a.again)] = x
		delete(a.songs, key)
	}
	busy := 0
	for _, x := range a.songs {
		if !closed(x.laid) {
			busy++
		}
	}
	if busy >= alongMost {
		return nil
	}
	if p := a.livePage(); p == nil || !p.known() {
		return nil
	}
	x := &alongSong{a: a, ref: ref, src: newAlongSource(), place: -1, asked: time.Now(), ready: make(chan struct{}), done: make(chan struct{}), laid: make(chan struct{})}
	x.ctx, x.stop = context.WithCancel(a.s.jobs.ctx)
	x.laying, x.noMore = context.WithCancel(x.ctx)
	if a.songs == nil {
		a.songs = map[string]*alongSong{}
	}
	a.songs[key] = x
	a.wg.Add(2)
	wait, cancel := context.WithCancel(x.ctx)
	x.endWait = cancel
	go x.bring(wait)
	go x.lay()
	if !a.kept {
		a.kept = true
		a.wg.Add(1)
		go a.keep()
	}
	return x
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// keep tells the hook that this service is there, and takes the songs away that are over.
func (a *alongSongs) keep() {
	defer a.wg.Done()
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for range t.C {
		loaded := a.onDecks() // it takes the decks' lock, which others hold while they ask for a song (playing)
		a.mu.Lock()
		if a.page != nil {
			a.page.beat()
		}
		for key, x := range a.songs {
			x.unload(loaded, time.Now())
			// The same high water mark covers every connection and download.
			if last := x.src.look(); !last.IsZero() && !closed(x.done) && x.hasDeck() && time.Since(last) >= providers.LineLongLimit {
				x.endWait()
			}
			if x.over(time.Now()) {
				delete(a.songs, key)
			}
		}
		if len(a.songs) == 0 {
			a.kept = false
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
	}
}

// onDecks is which rows the decks have; nil when that is not known: the unit's screen says it only while something asks for it.
func (a *alongSongs) onDecks() map[int64]bool {
	sh := a.s.shadow
	if sh == nil {
		return nil
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if time.Since(sh.ownAt) > 2*time.Second {
		return nil
	}
	loaded := map[int64]bool{}
	for _, d := range sh.own {
		id, ok := gatewayTrackID(d.streamURI)
		if !ok {
			id, ok = gatewayTrackID(d.Net)
		}
		if ok {
			loaded[id] = true
		} else if d.Path == "" || isEngineStreamDownload(d.Path, sh.dataRoot) {
			return nil // a streamed song that does not say which
		}
	}
	return loaded
}

// unload ends the WAV of a song that no deck has any more: another one was loaded. The song's own file is fetched to its end.
func (x *alongSong) unload(loaded map[int64]bool, now time.Time) {
	if closed(x.laid) {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.names) == 0 || x.taken > 0 || loaded == nil || slices.ContainsFunc(x.ids, func(id int64) bool { return loaded[id] }) {
		x.loaded = now
	} else if now.Sub(x.loaded) > alongNoDeck {
		x.left = true
		x.noMore()
	}
}

// troubles is what a deck's screen has to say of the songs that come in, by their rows: "waits", the deck is where the song is not here yet
// (it plays silence and goes on in time); "lost", the rest does not come. nil: no deck has a song that still comes in.
func (a *alongSongs) troubles() map[string]string {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var out map[string]string
	for _, x := range a.songs {
		x.mu.Lock()
		if out == nil && len(x.names) > 0 && !x.whole {
			out = map[string]string{}
		}
		word := ""
		if x.lost {
			word = "lost"
		} else if x.page != nil && x.place >= 0 && !x.whole && x.page.waits(x.place) {
			word = "waits"
		}
		for _, id := range x.ids {
			if word != "" {
				if out == nil {
					out = map[string]string{}
				}
				out[strconv.FormatInt(id, 10)] = word
			}
		}
		x.mu.Unlock()
	}
	return out
}

// close ends the songs that still come in; the hook says so to whoever reads them. After the jobs' end.
func (a *alongSongs) close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	for _, x := range a.songs {
		x.stop()
	}
	a.mu.Unlock()
	a.wg.Wait()
}

// bring has the song fetched as always. When a deck has it already and the line breaks, it is fetched again, until it is all here or no
// byte has come for alongPatience.
func (x *alongSong) bring(wait context.Context) {
	defer x.a.wg.Done()
	j, ref := x.a.s.jobs, x.ref
	ctx := withComing(forDeck(wait), x.src.comes, x.hasDeck)
	path, err := j.FetchAt(ctx, ref.session, ref.track, ref.guest, ref.gen)
	for err != nil && x.hasDeck() && wait.Err() == nil {
		// Since the last byte, and not since this error: the download itself has waited for the line already (providers.WithLinePatienceWhile).
		if time.Since(x.src.look()) > alongPatience || errors.Is(err, errServerGone) || errors.Is(err, errNASChanged) {
			break
		}
		if alongPause(wait, nil, alongTry) != nil || time.Since(x.src.look()) >= alongPatience {
			break
		}
		path, err = j.FetchAt(ctx, ref.session, ref.track, ref.guest, ref.gen)
	}
	x.path, x.err = path, err
	x.src.end(err)
	close(x.done)
	if err != nil {
		return
	}
	x.mu.Lock()
	ids := slices.Clone(x.ids)
	x.mu.Unlock()
	for _, id := range ids { // what is done with a finished file before Engine gets it: for the next load
		x.a.s.enqueueStreamOverviewStep(id, ref.track.Provider, path, fmt.Sprintf("streaming://TIDAL/Track/%d", id), "stream")
	}
}

// lasts is the song's length, and its file's.
func (x *alongSong) lasts() (ms, size int64) {
	_, _, size, _, _, _ = x.src.current()
	return x.head.Frames * 1000 / int64(x.head.Rate), size
}

// kind is that of the file that is kept, and what Engine is told: the WAV in its place is Engine's alone.
func (x *alongSong) kind() string {
	if x.ref.track.Provider == "soundcloud" && (x.head.Format == "wav" || x.head.Format == "aiff") {
		return "flac" // deemixclient.SaveSplit
	}
	return x.head.Format
}

func (x *alongSong) hasDeck() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.names) > 0 && !x.left && !x.lost
}

// lay writes the song down as sound while it comes in.
func (x *alongSong) lay() {
	defer x.a.wg.Done()
	err := x.write()
	x.noMore() // whoever still reads the download for a decoder that has ended
	x.src.close()
	x.mu.Lock()
	defer x.mu.Unlock()
	defer close(x.laid)
	x.whole, x.lost, x.ended = err == nil, err != nil && len(x.names) > 0, time.Now()
	x.refuse = x.refuse || err != nil
	if x.lost { // the deck plays what is here; whoever loads the song again gets it anew. The name goes first: the deck's DJ is quick
		for _, name := range x.names {
			_ = os.Remove(name)
		}
	}
	if x.page != nil && x.place >= 0 {
		x.page.end(x.place, x.whole)
	}
	if err != nil && err != errAlongAsBefore && !x.lost && !errors.Is(err, context.Canceled) {
		why := classifyLogError(err)
		if errors.Is(err, errAlongAsBefore) {
			why = strconv.Quote(err.Error())
		}
		log.Printf("stream-sync: play-along: provider=%s result=whole reason=%s", x.ref.track.Provider, why)
	}
	if x.lost {
		log.Printf("stream-sync: play-along: provider=%s result=broken-off here=%d of=%d error_type=%T", x.ref.track.Provider, x.here, x.size, err)
	}
}

func (x *alongSong) write() error {
	head, err := x.waitHead()
	if err != nil {
		return err
	}
	if err := x.waitSlow(); err != nil {
		return err
	}
	if err := x.open(head); err != nil {
		return err
	}
	// The unit can be busy with the analysis of a song; the sound of a deck goes before that.
	runtime.LockOSThread() // and never unlocked: the thread ends with this goroutine
	_ = resourceguard.Punctual()
	dec, err := alongDecode(x.laying, x.src.reader(x.laying), func(pid int) { _ = resourceguard.Ordinary(pid) })
	if err != nil {
		return cmp.Or(x.src.failed(), err)
	}
	defer dec.Close()
	if m := dec.Meta(); m.SampleRate != head.Rate || m.Channels != head.Channels {
		return alongNot("the decoder hears another format than the head says")
	}
	in, out := make([]byte, 4*head.Channels*4096), make([]byte, x.frame*4096)
	st, err := x.file.Stat()
	if err != nil {
		return err
	}
	born := st.ModTime()
	at, end := alongWAVHead, alongWAVHead+head.Frames*int64(x.frame)
	for {
		n, err := dec.ReadInterleaved(in)
		if n > 0 {
			b := x.samples(out, in[:n])
			b = b[:min(int64(len(b)), end-at)]
			if _, e := x.file.WriteAt(b, at); e != nil {
				return e
			}
			// Its time stays the same: by size and time a deck's waveform is known to be this file's (engineSong.same).
			keepFileTime(x.file, born)
			at += int64(len(b))
			if at < end {
				x.grown(at)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return cmp.Or(x.src.failed(), err)
		}
	}
	if err := x.src.failed(); err != nil {
		return err
	}
	if at != end { // it said another length than it has: silence to the end, as a player does that goes by the length
		log.Printf("stream-sync: play-along: provider=%s frames=%d said=%d", x.ref.track.Provider, (at-alongWAVHead)/int64(x.frame), head.Frames)
	}
	x.grown(x.size)
	return nil
}

// waitHead waits for the beginning of the file, until it says what the whole will be.
func (x *alongSong) waitHead() (analyzer.ComingHead, error) {
	for {
		f, here, size, _, moved, err := x.src.current()
		if err != nil {
			return analyzer.ComingHead{}, err
		}
		if f != nil && here > 0 {
			head, err := analyzer.ReadComingHead(f, here, size)
			if err == nil {
				return head, nil
			}
			_, after, _, _, _, _ := x.src.current()
			if after < here {
				continue // a retry truncated the part while its new head was not announced yet
			}
			if !errors.Is(err, analyzer.ErrComingMore) || here == size {
				return head, alongNot("this kind of file")
			}
		}
		if closed(x.done) {
			return analyzer.ComingHead{}, errAlongAsBefore
		}
		if err := alongPause(x.laying, moved, alongLook); err != nil {
			return analyzer.ComingHead{}, err
		}
	}
}

// waitSlow comes back when it takes so long until the whole song is here that this is worth it.
func (x *alongSong) waitSlow() error {
	var last time.Time // when the last byte came
	for {
		perSecond, missing := x.src.speed()
		switch {
		case missing > 0:
			last = time.Time{}
			if perSecond > 0 && float64(missing)/perSecond > alongQuick.Seconds() {
				return nil
			}
		case last.IsZero():
			last = time.Now()
		case time.Since(last) > alongTail:
			return nil
		}
		if err := alongPause(x.laying, x.done, alongLook); err != nil {
			return err
		}
		if closed(x.done) {
			return errAlongAsBefore
		}
	}
}

// alongWAVMark names the WAV as one of these: Engine's hook takes away what is left of them when Engine starts (pal_sweep; after a power cut
// it can be half a song).
const (
	alongWAVMark = "EngineX play-along song."
	alongTagRoom = 152 // see alongTags
	alongWAVHead = int64(12 + 8 + 16 + 8 + len(alongWAVMark) + alongTagRoom + 8)
	alongWAVEnd  = int64(4 << 10) // a chunk of zeros behind the sound, there from the start: Engine looks for tags in a file's last bytes
)

// open lays the file out: as long as the whole song, silent for now.
func (x *alongSong) open(head analyzer.ComingHead) error {
	bits, code := 32, uint16(3)
	switch {
	case head.Bits > 0 && head.Bits <= 16:
		bits, code = 16, 1
	case head.Bits > 0 && head.Bits <= 24 && !head.Float:
		bits, code = 24, 1
	case head.Frames*int64(head.Channels)*4 > alongFinest:
		bits, code = 16, 1
	}
	frame := head.Channels * bits / 8
	data := head.Frames * int64(frame)
	size := alongWAVHead + data + data&1 + alongWAVEnd
	dir := x.a.dir()
	if size > alongLongest || os.MkdirAll(dir, 0o755) != nil {
		return alongNot("too long")
	}
	if free, known := freeBytes(dir); !known || free-size < x.a.s.jobs.p.Deemix.MinFree {
		return alongNot("no room")
	}
	name, err := alongHidden(dir)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	le := binary.LittleEndian
	b := append(le.AppendUint32([]byte("RIFF"), uint32(size-8)), "WAVEfmt "...)
	b = le.AppendUint16(le.AppendUint16(le.AppendUint32(b, 16), code), uint16(head.Channels))
	b = le.AppendUint32(le.AppendUint32(b, uint32(head.Rate)), uint32(head.Rate*frame))
	b = le.AppendUint16(le.AppendUint16(b, uint16(frame)), uint16(bits))
	_, _, long, _, _, _ := x.src.current()
	tags := make([]byte, alongTagRoom)
	copy(tags, alongTags(head, max(long, 0)))
	b = append(le.AppendUint32(append(b, "enxs"...), uint32(len(alongWAVMark)+alongTagRoom)), alongWAVMark...)
	b = le.AppendUint32(append(append(b, tags...), "data"...), uint32(data))
	if err = reserveFile(f, size); err == nil {
		_, err = f.WriteAt(b, 0)
	}
	if err == nil {
		_, err = f.WriteAt(le.AppendUint32([]byte("enxs"), uint32(alongWAVEnd-8)), size-alongWAVEnd)
	}
	if err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return err
	}
	x.mu.Lock()
	x.head, x.frame, x.file, x.hidden, x.size, x.here = head, frame, f, name, size, alongWAVHead
	x.mu.Unlock()
	return nil
}

// alongTags is what Engine's reader of tags (TagLib) looks for in a file that is called .mp3 or .flac. It goes by the name, and without this it
// goes through the whole song in search of it: 168 MB in small reads for a song of a minute. For an MP3 that is a frame with the song's length
// and size (Xing) and the head of the next one, for a FLAC the first block. They say what the song's own file says.
func alongTags(head analyzer.ComingHead, size int64) []byte {
	be := binary.BigEndian
	switch head.Format {
	case "flac":
		b := append([]byte("fLaC\x80\x00\x00\x22"), 0x10, 0, 0x10, 0, 0, 0, 0, 0, 0, 0)
		b = be.AppendUint64(b, uint64(head.Rate)<<44|uint64(head.Channels-1)<<41|uint64(max(head.Bits, 1)-1)<<36|uint64(head.Frames)&(1<<36-1))
		return append(b, make([]byte, 16)...)
	case "mp3":
		for _, v := range []struct{ rate, second, third, bitrate, samples int }{
			{44100, 0xfb, 0x10, 32, 1152}, {48000, 0xfb, 0x14, 32, 1152}, {32000, 0xfb, 0x18, 32, 1152},
			{22050, 0xf3, 0x10, 8, 576}, {24000, 0xf3, 0x14, 8, 576}, {16000, 0xf3, 0x18, 8, 576},
			{11025, 0xe3, 0x10, 8, 576}, {12000, 0xe3, 0x14, 8, 576}, {8000, 0xe3, 0x18, 8, 576},
		} {
			if v.rate != head.Rate {
				continue
			}
			frame := []byte{0xff, byte(v.second), byte(v.third), 0}
			if head.Channels == 1 {
				frame[3] = 0xc0
			}
			b := append(slices.Clone(frame), "Xing\x00\x00\x00\x03"...)
			b = be.AppendUint32(b, uint32((head.Frames+int64(v.samples)/2)/int64(v.samples)))
			b = be.AppendUint32(b, uint32(min(size, math.MaxUint32)))
			b = append(b, make([]byte, v.samples*v.bitrate*125/v.rate-len(b))...)
			return append(b, frame...)
		}
	}
	return nil
}

func alongHidden(dir string) (string, error) {
	id := make([]byte, 8)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	return filepath.Join(dir, ".enginex-"+hex.EncodeToString(id)+".coming"), nil
}

// samples turns the decoder's floating point into what the file has.
func (x *alongSong) samples(out, in []byte) []byte {
	le := binary.LittleEndian
	bytes := x.frame / x.head.Channels
	if bytes == 4 {
		return in
	}
	full := float64(int(1) << (8*bytes - 1))
	n := len(in) / 4
	for i := range n {
		v := float64(math.Float32frombits(le.Uint32(in[4*i:])))
		if v != v {
			v = 0
		}
		s := int32(max(-full, min(full-1, math.RoundToEven(v*full))))
		out[bytes*i], out[bytes*i+1] = byte(s), byte(s>>8)
		if bytes == 3 {
			out[3*i+2] = byte(s >> 16)
		}
	}
	return out[:bytes*n]
}

// grown says that the file is there up to here. As soon as the song will stay ahead of a deck, whoever waits gets it.
func (x *alongSong) grown(here int64) {
	perSecond, missing := x.src.speed()
	x.mu.Lock()
	defer x.mu.Unlock()
	x.here = here
	if x.page != nil && x.place >= 0 {
		x.page.grown(x.place, here)
	}
	if x.isReady {
		if len(x.names) == 0 && x.taken == 0 && time.Since(x.asked) > alongUnwanted {
			x.left = true
			x.noMore() // the file itself is fetched all the same
		}
		return
	}
	total := float64(x.head.Frames) / float64(x.head.Rate)
	if here == x.size || alongAhead(total*float64(here-alongWAVHead)/float64(x.size-alongWAVEnd-alongWAVHead), total, perSecond, missing) {
		x.isReady = true
		close(x.ready)
	}
}

// alongAhead: a deck that begins now, with have of total seconds there, does not get to where the song still comes in. What is missing will
// be here before that, by the speed that was measured with a margin, and at a tempo above the song's own.
func alongAhead(have, total, perSecond float64, missing int64) bool {
	if have >= total {
		return true
	}
	if have < min(alongSound, total/2) {
		return false
	}
	return missing <= 0 || perSecond > 0 && float64(missing)/(perSecond*alongBelieved)*alongTempo <= total-1
}

// handOver answers Engine's download with bytes of chance, looks which file Engine writes them to, and puts the song in its place before
// the answer ends. false: it did not work, and the answer has to be broken off; Engine asks again at once and gets the whole song.
func (x *alongSong) handOver(w http.ResponseWriter, r *http.Request, id int64) bool {
	mark := make([]byte, alongMarkSize)
	if _, err := rand.Read(mark); err != nil {
		return false
	}
	x.mu.Lock()
	x.taken++
	x.asked = time.Now()
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		x.taken--
		x.mu.Unlock()
	}()
	w.Header().Set("Content-Type", streamAudioMIME("."+x.kind()))
	w.Header().Set("Content-Length", strconv.Itoa(len(mark)))
	first := mark[:len(mark)-1]
	_, err := w.Write(first)
	if err == nil {
		err = http.NewResponseController(w).Flush()
	}
	name := ""
	if err == nil {
		name = x.a.find(r.Context(), first)
	}
	if name == "" || !x.puts(name, id) {
		if r.Context().Err() == nil {
			log.Printf("stream-sync: play-along: track=%d provider=%s result=whole reason=hand-over found=%t", id, x.ref.track.Provider, name != "")
		}
		x.mu.Lock()
		x.refuse = x.refuse || r.Context().Err() == nil // Engine that went away says nothing about the song
		if x.refuse && len(x.names) == 0 {
			x.noMore()
		}
		x.mu.Unlock()
		return false
	}
	_, _ = w.Write(mark[len(first):])
	return true
}

// find is the file in Engine's folder that has the beginning of these bytes, and nothing else. Engine writes 16 KB at a time, and what is over
// only when the answer has ended.
func (a *alongSongs) find(ctx context.Context, mark []byte) string {
	b := make([]byte, len(mark)+1)
	for until := time.Now().Add(alongFind); time.Now().Before(until); {
		files, _ := os.ReadDir(a.dir())
		for _, e := range files {
			if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if st, err := e.Info(); err != nil || st.Size() < alongMarkSeen || st.Size() > int64(len(mark)) {
				continue
			}
			name := filepath.Join(a.dir(), e.Name())
			f, err := os.Open(name)
			if err != nil {
				continue
			}
			n, _ := io.ReadFull(f, b)
			_ = f.Close()
			if n >= alongMarkSeen && n <= len(mark) && bytes.Equal(b[:n], mark[:n]) {
				return name
			}
		}
		if alongPause(ctx, nil, 3*time.Millisecond) != nil {
			break
		}
	}
	return ""
}

// puts has Engine's name lead to the song.
func (x *alongSong) puts(name string, id int64) bool {
	letters := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	next, err := alongHidden(x.a.dir())
	if err != nil || !isHex40Lower(letters) {
		return false
	}
	x.a.mu.Lock()
	defer x.a.mu.Unlock()
	page := x.a.livePage()
	x.mu.Lock()
	defer x.mu.Unlock()
	if page == nil || x.refuse || x.lost || x.hidden == "" {
		return false
	}
	if !x.whole && x.place < 0 {
		st, err := x.file.Stat()
		if err != nil {
			return false
		}
		if x.place = page.take(st, letters, x.here, x.size-alongWAVEnd, int64(x.frame)); x.place < 0 {
			return false
		}
		x.page = page
	}
	if os.Link(x.hidden, next) != nil {
		return false
	}
	if os.Rename(next, name) != nil {
		_ = os.Remove(next)
		return false
	}
	if !slices.Contains(x.names, name) {
		x.names = append(x.names, name)
	}
	if !slices.Contains(x.ids, id) {
		x.ids = append(x.ids, id)
	}
	x.claim(name, id)
	log.Printf("stream-sync: play-along: track=%d provider=%s kind=%s here=%d of=%d", id, x.ref.track.Provider, x.head.Format, x.here, x.size)
	return true
}

// claim gives a file name and row to this song. The caller holds a.mu and x.mu.
func (x *alongSong) claim(name string, id int64) {
	for _, other := range x.a.songs {
		if other == x {
			continue
		}
		other.mu.Lock()
		other.names = slices.DeleteFunc(other.names, func(n string) bool { return filepath.Base(n) == filepath.Base(name) })
		other.ids = slices.DeleteFunc(other.ids, func(old int64) bool { return old == id })
		other.mu.Unlock()
	}
}

// engineGone: the Engine of page has ended. Under alongSongs.mu.
func (x *alongSong) engineGone(page *alongPage) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.page == page {
		x.page, x.place, x.names = nil, -1, nil
	}
	x.refuse = true
	x.noMore()
}

// over gives the song's file back when nobody needs this service for it any more. Under alongSongs.mu.
func (x *alongSong) over(now time.Time) bool {
	if !closed(x.done) || !closed(x.laid) {
		return false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.taken > 0 {
		return false
	}
	if x.hidden != "" { // the finished file is there: the next load gets that
		_ = os.Remove(x.hidden)
		x.hidden = ""
	}
	if x.place >= 0 && x.ctx.Err() == nil {
		if now.Sub(x.ended) < alongStays {
			return false
		}
		if !x.lost {
			x.page.free(x.place)
		}
	}
	if x.file != nil {
		_ = x.file.Close()
	}
	if x.place >= 0 && x.lost && x.ctx.Err() == nil {
		go x.page.releaseBroken(x.place)
	}
	x.stop()
	return true
}
