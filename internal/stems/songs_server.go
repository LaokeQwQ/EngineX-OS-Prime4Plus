package stems

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"
)

var (
	songUploadIdle = 3 * time.Minute // a unit whose decks play reads its drive slowly, but it reads
	songUploadMost = 2 * time.Hour
	songModelIdle  = 5 * time.Minute  // so long the model stays loaded without a song
	songSilence    = 3 * time.Minute  // so long nothing may come of a window, times the model's pace
	songStopWait   = 20 * time.Second // so long a program that was told to stop may go on with its window, times the pace
	songYield      = 25 * time.Second // so long a session of a unit waits for a song to make room
	songQuiet      = 2 * time.Second  // so long after the last such session a song goes on
)

// maxSongsHeld is what the songs that wait here may take of the memory, but for one that is alone.
const maxSongsHeld = 600 << 20

// songWork has whole songs made (SongPath). They are what a computer does when nothing else is asked of it: a session of Engine, or a pad on a deck
// that plays, gets the model at the next window of a song (step, giveWay).
type songWork struct {
	cmd      []string // drive_stems.py --songs
	id       string
	admitted chan struct{}

	mu     sync.Mutex
	held   int64 // bytes of songs in memory
	idle   []*songProgram
	all    map[*songProgram]bool
	closed bool
	number int64
	line   []*int    // songs that wait for one of Backend.Slot, the next one first
	making int       // songs that have one
	wanted int       // sessions that wait for one
	other  time.Time // when such a session last had one
}

// OfferSongs has the backend make whole songs with this command (python ... drive_stems.py --songs). Call it before serving.
func (b *Backend) OfferSongs(cmd []string) {
	n := max(1, cap(b.Slot))
	b.songs = &songWork{cmd: cmd, id: newSongID(), admitted: make(chan struct{}, 2*n), all: map[*songProgram]bool{}}
}

// SongAbility is nil when this computer does not make whole songs.
func (b *Backend) SongAbility() *SongAbility {
	if b.songs == nil {
		return nil
	}
	n := max(1, cap(b.Slot))
	return &SongAbility{Protocol: SongProtocol, ID: b.songs.id, AtOnce: n, Ahead: cap(b.songs.admitted) - n, Qualities: b.qualities()}
}

// takeSlot gets a session of a unit one of the places. One that a song has is free at the end of the song's window; all others are not waited for.
func (b *Backend) takeSlot(ctx context.Context) (release func(), ok bool) {
	s := b.songs
	release = func() {
		// Publish the quiet period before a queued song can take the slot.
		if s != nil {
			s.mu.Lock()
			s.other = time.Now()
			s.mu.Unlock()
		}
		<-b.Slot
	}
	select {
	case b.Slot <- struct{}{}:
		return release, true
	default:
	}
	if s == nil {
		return nil, false
	}
	s.mu.Lock()
	// A slot may have opened while taking the lock. Never queue more
	// live sessions than there are songs that can yield to them.
	select {
	case b.Slot <- struct{}{}:
		s.mu.Unlock()
		return release, true
	default:
	}
	if s.making <= s.wanted {
		s.mu.Unlock()
		return nil, false
	}
	s.wanted++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.wanted--
		s.other = time.Now()
		s.mu.Unlock()
	}()
	t := time.NewTimer(songYield)
	defer t.Stop()
	select {
	case b.Slot <- struct{}{}:
		return release, true
	case <-t.C:
	case <-ctx.Done():
	}
	return nil, false
}

// slotsBusy: no session would get a place now. Those that songs have count as free.
func (b *Backend) slotsBusy() bool {
	n := len(b.Slot)
	if s := b.songs; s != nil {
		s.mu.Lock()
		n -= s.making
		s.mu.Unlock()
	}
	return n >= cap(b.Slot)
}

func (s *songWork) someoneWaits() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wanted > 0
}

// turn waits until a song may have one of the places: its turn has come, and nobody else wants one or has had one just now. A song that gave way is first.
func (s *songWork) turn(ctx context.Context, b *Backend, first bool) error {
	me := new(int)
	s.mu.Lock()
	if first {
		s.line = slices.Insert(s.line, 0, me)
	} else {
		s.line = append(s.line, me)
	}
	s.mu.Unlock()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		s.mu.Lock()
		got := false
		if s.line[0] == me && s.wanted == 0 && time.Since(s.other) >= songQuiet {
			select {
			case b.Slot <- struct{}{}:
				got = true
				s.making++
			default:
			}
		}
		if got || ctx.Err() != nil {
			s.line = slices.DeleteFunc(s.line, func(q *int) bool { return q == me })
			s.mu.Unlock()
			if got {
				return nil
			}
			return ctx.Err()
		}
		s.mu.Unlock()
		select {
		case <-t.C:
		case <-ctx.Done():
		}
	}
}

func (s *songWork) leave(b *Backend) {
	s.mu.Lock()
	s.making--
	<-b.Slot
	s.mu.Unlock()
}

// take reserves memory for a song, or for what was made of one; false: too much waits here already.
func (s *songWork) take(n int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.held > 0 && s.held+n > maxSongsHeld {
		return false
	}
	s.held += n
	return true
}

func (s *songWork) give(n int64) {
	s.mu.Lock()
	s.held -= n
	s.mu.Unlock()
}

// ready reports whether a program runs already: it has its memory.
func (s *songWork) ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.all) > 0
}

func (b *Backend) serveSong(w http.ResponseWriter, r *http.Request) {
	s := b.songs
	if s == nil {
		http.Error(w, "whole songs are not made here", http.StatusNotImplemented)
		return
	}
	if r.Header.Get(SongHeader) != "1" {
		http.Error(w, "protocol required", http.StatusBadRequest)
		return
	}
	kind := r.Header.Get(SongKindHeader)
	if !songKinds[kind] {
		http.Error(w, "unknown kind of song", http.StatusUnsupportedMediaType)
		return
	}
	size := r.ContentLength
	if size <= 0 || size > MaxSongFile {
		http.Error(w, "song too large or of unknown size", http.StatusRequestEntityTooLarge)
		return
	}
	// Refused before the song is sent: the unit waits for "100 Continue".
	select {
	case s.admitted <- struct{}{}:
		defer func() { <-s.admitted }()
	default:
		http.Error(w, "renderer busy", http.StatusServiceUnavailable)
		return
	}
	model := sessionModel(r.Header.Get(QualityHeader), b.qualities())
	if !s.take(size) {
		http.Error(w, "renderer busy: low memory", http.StatusServiceUnavailable)
		return
	}
	free := sync.OnceFunc(func() { s.give(size) })
	defer free()
	if !s.ready() && !b.memoryOK(model) {
		http.Error(w, "renderer busy: low memory", http.StatusServiceUnavailable)
		return
	}
	defer b.working()()
	ctrl := http.NewResponseController(w)
	song, err := readSong(r.Body, ctrl, size)
	if err != nil {
		http.Error(w, "the song did not come whole", http.StatusBadRequest)
		return
	}
	_ = ctrl.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set(SongHeader, "1")
	w.Header().Set(ModelHeader, model)
	w.WriteHeader(http.StatusOK)
	out := &songAnswer{w: w, c: ctrl}
	ctx := r.Context()
	out.say(nil)
	stopBeat := out.beat()
	defer stopBeat()
	file, end := s.make(ctx, b, song, size, kind, model, out)
	free() // the song itself is not needed any more; what was made of it waits here for the unit
	if n := int64(len(file)); n > 0 {
		if s.take(n) {
			defer s.give(n)
		} else {
			file, end = nil, songEnd{No: SongNoRoom, Why: "low memory"}
		}
	}
	stopBeat()
	if ctx.Err() != nil {
		return
	}
	for len(file) > 0 {
		n := min(len(file), 64<<10)
		if out.frame('D', file[:n], songUploadMost) != nil { // a unit whose decks play takes its time, one that is gone ends the connection
			return
		}
		file = file[n:]
	}
	last, _ := json.Marshal(end)
	_ = out.frame('E', last, responseWriteIdle)
}

// readSong takes the song in pieces, so that no more memory is used than what has really come.
func readSong(body io.Reader, ctrl *http.ResponseController, size int64) ([][]byte, error) {
	var song [][]byte
	most := time.Now().Add(songUploadMost)
	for size > 0 {
		b := make([]byte, min(size, 1<<20))
		for at := 0; at < len(b); {
			end := time.Now().Add(songUploadIdle)
			if end.After(most) {
				end = most
			}
			if err := ctrl.SetReadDeadline(end); err != nil {
				return nil, err
			}
			n, err := body.Read(b[at:])
			if at += n; err != nil && at < len(b) {
				return nil, err
			}
		}
		song, size = append(song, b), size-int64(len(b))
	}
	if n, err := io.Copy(io.Discard, body); err != nil || n > 0 {
		return nil, errors.New("more than the song")
	}
	return song, nil
}

// songAnswer writes the frames of one answer: the beat and the song's work come from two goroutines.
type songAnswer struct {
	mu   sync.Mutex
	w    http.ResponseWriter
	c    *http.ResponseController
	last time.Time
	at   []byte // the last word about how far it is; nil: it waits
	err  error
}

func (a *songAnswer) frame(kind byte, p []byte, most time.Duration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.frameLocked(kind, p, most)
}

func (a *songAnswer) frameLocked(kind byte, p []byte, most time.Duration) error {
	if a.err != nil {
		return a.err
	}
	_ = a.c.SetWriteDeadline(time.Now().Add(most))
	if a.err = (frameWriter{a.w}).frame(kind, p); a.err == nil {
		a.err = a.c.Flush()
	}
	a.last = time.Now()
	return a.err
}

// say tells the unit how far the song is; nil: it waits.
func (a *songAnswer) say(at []byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.at = at
	a.sayLocked()
}

func (a *songAnswer) sayLocked() error {
	if a.at == nil {
		return a.frameLocked('W', nil, responseWriteIdle)
	}
	return a.frameLocked('P', a.at, responseWriteIdle)
}

// beat repeats the last word while nothing new is said, so that the unit can tell a computer at work from one that is gone. The other way round: when
// the unit is gone, a word cannot be written any more, and net/http ends the request's context then.
func (a *songAnswer) beat() (stop func()) {
	done, over := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(over)
		t := time.NewTicker(songBeat / 5)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				a.mu.Lock()
				if time.Since(a.last) >= songBeat {
					_ = a.sayLocked()
				}
				a.mu.Unlock()
			}
		}
	}()
	return sync.OnceFunc(func() { close(done); <-over })
}

// make waits for the song's turn and has it made. It returns the finished file, or why there is none.
func (s *songWork) make(ctx context.Context, b *Backend, song [][]byte, size int64, kind, model string, out *songAnswer) ([]byte, songEnd) {
	failed := func(err error) ([]byte, songEnd) { return nil, songEnd{No: SongFailed, Why: cleanWhy(err.Error())} }
	if err := s.turn(ctx, b, false); err != nil {
		return failed(err)
	}
	slot := true
	defer func() {
		if slot {
			s.leave(b)
		}
	}()
	p, err := s.program(b, model)
	if err != nil {
		return failed(err)
	}
	good := false
	defer func() { s.putBack(p, good) }()
	s.mu.Lock()
	s.number++
	n := s.number
	s.mu.Unlock()
	if err := p.upload(ctx, paced(songSilence, model), songLine{Song: n, Size: size, Kind: kind, High: model == ModelHigh, Limit: MaxSongStems}, song); err != nil {
		return failed(fmt.Errorf("the program ended: %w", err))
	}
	silence := time.NewTimer(paced(songSilence, model))
	defer silence.Stop()
	held, asked := false, false
	for {
		select {
		case <-ctx.Done():
			good = p.stop(n, paced(songStopWait, model))
			return failed(ctx.Err())
		case <-silence.C:
			return failed(errors.New("nothing came for too long"))
		case v, ok := <-p.said:
			if !ok {
				return failed(errors.New("the program ended"))
			}
			silence.Reset(paced(songSilence, model))
			switch {
			case v.Held != nil:
				held = *v.Held
				if !held {
					continue
				}
				// Somebody else gets the place, and the song goes on afterwards. A held program says nothing, for as long as that takes.
				silence.Stop()
				// The worker has acknowledged the hold. A slow connection
				// to the list's deck must not stall a live session's handoff.
				s.leave(b)
				slot = false
				out.say(nil)
				if err := s.turn(ctx, b, true); err != nil {
					good = p.stop(n, paced(songStopWait, model))
					return failed(err)
				}
				slot, asked = true, false
				silence.Reset(paced(songSilence, model))
				if err := p.word(songLine{Hold: new(bool)}); err != nil {
					return failed(err)
				}
			case v.Song != n:
				return failed(errors.New("the program answered for another song"))
			case v.At != nil:
				at, _ := json.Marshal(map[string]float64{"at": *v.At})
				out.say(at)
				if !asked && !held && s.someoneWaits() {
					asked = true
					yes := true
					if err := p.word(songLine{Hold: &yes}); err != nil {
						return failed(err)
					}
				}
			case v.No != "":
				good = true
				if v.No != SongLeftOut {
					v.No = SongFailed
				}
				return nil, songEnd{No: v.No, Why: cleanWhy(v.Why)}
			default:
				good = true
				if asked { // it finished before it heard the word
					if err := p.word(songLine{Hold: new(bool)}); err != nil {
						good = false
					}
				}
				return v.file, songEnd{Size: v.Size, Frames: v.Frames, Rate: v.Rate, Model: v.Model, SHA256: v.SHA256}
			}
		}
	}
}

func cleanWhy(s string) string {
	r := []rune(s)
	for i, c := range r {
		if c < 0x20 || c == 0x7f {
			r[i] = ' '
		}
	}
	return string(r[:min(len(r), 200)])
}

// songLine is a line of drive_stems.py --songs, either way.
type songLine struct {
	Song   int64    `json:"song,omitempty"`
	Size   int64    `json:"size,omitempty"`
	Kind   string   `json:"kind,omitempty"`
	High   bool     `json:"high,omitempty"`
	Limit  int64    `json:"limit,omitempty"`
	Hold   *bool    `json:"hold,omitempty"`
	Stop   int64    `json:"stop,omitempty"`
	At     *float64 `json:"at,omitempty"`
	Held   *bool    `json:"held,omitempty"`
	Frames int64    `json:"frames,omitempty"`
	Rate   int      `json:"rate,omitempty"`
	Model  string   `json:"model,omitempty"`
	SHA256 string   `json:"sha256,omitempty"`
	No     string   `json:"no,omitempty"`
	Why    string   `json:"why,omitempty"`
	file   []byte
}

// songProgram is one running drive_stems.py --songs: it makes one song at a time and keeps its model loaded.
type songProgram struct {
	cmd  *exec.Cmd
	in   io.WriteCloser
	said chan songLine // closed when the program has ended or says something wrong
	quit chan struct{}
	over sync.Once
	done chan struct{}
	idle *time.Timer
}

// program gets a program that waits, or starts one.
func (s *songWork) program(b *Backend, model string) (*songProgram, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("the service ends")
	}
	for len(s.idle) > 0 {
		p := s.idle[len(s.idle)-1]
		s.idle = s.idle[:len(s.idle)-1]
		p.idle.Stop()
		select {
		case <-p.done:
			delete(s.all, p)
			continue
		default:
			return p, nil
		}
	}
	if !b.memoryOK(model) {
		return nil, errors.New("not enough free memory")
	}
	p, err := startSongProgram(s.cmd, b.Log)
	if err != nil {
		return nil, err
	}
	s.all[p] = true
	return p, nil
}

// putBack keeps a program for the next song when all is well with it.
func (s *songWork) putBack(p *songProgram, good bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !good || s.closed {
		delete(s.all, p)
		p.end()
		return
	}
	s.idle = append(s.idle, p)
	p.idle = time.AfterFunc(songModelIdle, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, q := range s.idle {
			if q == p {
				s.idle = append(s.idle[:i], s.idle[i+1:]...)
				delete(s.all, p)
				p.end()
				return
			}
		}
	})
}

func (s *songWork) close() {
	s.mu.Lock()
	s.closed = true
	all := s.all
	s.all, s.idle = map[*songProgram]bool{}, nil
	s.mu.Unlock()
	for p := range all {
		p.end()
	}
}

func startSongProgram(args []string, log io.Writer) (*songProgram, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stderr = log
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, writer, err := os.Pipe() // not StdoutPipe: Wait would close it under the last answer
	if err != nil {
		in.Close()
		return nil, err
	}
	cmd.Stdout = writer
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		writer.Close()
		return nil, err
	}
	writer.Close()
	p := &songProgram{cmd: cmd, in: in, said: make(chan songLine), quit: make(chan struct{}), done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(p.done) }()
	go p.listen(out)
	return p, nil
}

// listen reads what the program says until it ends.
func (p *songProgram) listen(out io.ReadCloser) {
	defer out.Close()
	defer close(p.said)
	r := bufio.NewReaderSize(out, 64<<10)
	for {
		line, err := r.ReadSlice('\n')
		var v songLine
		if err != nil || json.Unmarshal(line, &v) != nil {
			return
		}
		if v.Song > 0 && v.At == nil && v.No == "" {
			if v.Size <= 0 || v.Size > MaxSongStems+(16<<20) { // the sizes of the packets stand behind them
				return
			}
			v.file = make([]byte, v.Size)
			if _, err := io.ReadFull(r, v.file); err != nil {
				return
			}
		}
		select {
		case p.said <- v:
		case <-p.quit:
			return
		}
	}
}

func (p *songProgram) word(v songLine) error {
	b, err := json.Marshal(v)
	if err == nil {
		_, err = p.in.Write(append(b, '\n'))
	}
	return err
}

// upload sends the song. When nobody waits for it any more, or the program takes nothing for too long, the program is ended, for it may hang in the
// middle of the song. That can come in the moment in which the last byte has gone through: it is over all the same. Taken for sound, it went to the
// next unit's song, and was ended under it.
func (p *songProgram) upload(ctx context.Context, most time.Duration, v songLine, song [][]byte) error {
	stop, silence := context.AfterFunc(ctx, p.end), time.AfterFunc(most, p.end)
	err := p.send(v, song)
	inTime, wanted := silence.Stop(), stop()
	switch {
	case err != nil || inTime && wanted:
		return err
	case !wanted:
		return ctx.Err()
	}
	return errors.New("it took nothing for too long")
}

func (p *songProgram) send(v songLine, song [][]byte) error {
	if err := p.word(v); err != nil {
		return err
	}
	for i, b := range song {
		if _, err := p.in.Write(b); err != nil {
			return err
		}
		song[i] = nil
	}
	return nil
}

// stop tells the program that nobody waits for this song any more, and reports whether it can go on with others.
func (p *songProgram) stop(n int64, most time.Duration) bool {
	if p.word(songLine{Stop: n}) != nil || p.word(songLine{Hold: new(bool)}) != nil {
		return false
	}
	t := time.NewTimer(most)
	defer t.Stop()
	for {
		select {
		case v, ok := <-p.said:
			if !ok {
				return false
			}
			if v.Song == n && v.At == nil {
				return true
			}
		case <-t.C:
			return false
		}
	}
}

// end stops the program for good. It ends by itself when its input does, but maybe not in the middle of a window.
func (p *songProgram) end() {
	p.over.Do(func() {
		close(p.quit)
		p.in.Close()
		go func() {
			select {
			case <-p.done:
			case <-time.After(2 * time.Second):
				p.cmd.Process.Kill()
				<-p.done
			}
		}()
	})
}
