package webui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/stems"
)

// All computers at once (#548). A list of the Stems Manager used to go through Engine alone: one song at a time, its sound decoded on the unit and sent
// over the network, one computer waiting most of the time. With stems_computers=all the service gives each song's file to a computer that makes the
// finished Stems file of it (internal/stems/songs.go), to all computers of the network at the same time: one song for each and one ahead. Engine does not
// know of it. The files are EngineX's own; the hook lets Engine play them (tools/ui-mod/stems_plain.h).
//
// A request keeps all its checks: it is looked at before a computer gets its song as before Engine gets one, and once more before the finished file gets
// its name. A song whose computer goes away, fails or takes far too long goes to another one. A song that nobody can make this way (a mono file, one on the
// unit itself, a very long one) goes to Engine as before, and so does the whole list when no such computer is there.

const (
	stemsComputersOne = "one"
	stemsComputersAll = "all"
	// stemsKeepFree of a drive is left for its library; drive_stems.py KEEP_FREE.
	stemsKeepFree = 256 << 20
	// stemsBytesPerSecond is what a second of music takes: 640 kbit/s, and our marks. drive_stems.py BYTES_PER_SECOND.
	stemsBytesPerSecond = 84000
	stemsUsualSong      = 240 // seconds, when a song's length is not known

	stemsWhyDriveFull   = "drive_full"   // there is no room for the song's Stems
	stemsWhyDriveFailed = "drive_failed" // they could not be written
)

var (
	stemsComputersTick  = time.Second
	stemsComputersLook  = 20 * time.Second // the network is asked again this often while there is something to do
	stemsComputersLooks = 1200 * time.Millisecond
	stemsComputersAway  = 12 * time.Hour // a list waits so long for a computer that was there (internal/stemsproc/away.go)
	stemsStuck          = 6 * time.Minute
	stemsBench          = 10 * time.Minute // a computer that fails again and again gets nothing for so long
	stemsBusyPause      = 10 * time.Second
	stemsCloseWait      = 5 * time.Second
	stemsHeld           = 3 * time.Minute         // what a song counts for more whose computer is needed by somebody else
	findSongComputers   = stems.FindSongComputers // tests stand their own in
)

const (
	stemsMissedMost = 3 // looks without an answer until a computer counts as gone; one that broke off a song at once
	stemsFailsMost  = 3 // failures in a row until a computer rests
	stemsTriesMost  = 2 // computers that could not make a song until Engine gets it
)

// stemsWhyError ends a request with this reason.
type stemsWhyError string

func (e stemsWhyError) Error() string { return "request ended: " + string(e) }

// stemsComputer is one computer as this run of the list knows it.
type stemsComputer struct {
	stems.SongComputer
	here   bool
	missed int
	jobs   []*stemsJob // in the order they were given
	made   int
	pace   float64 // seconds it needs for a second of music; 0: not known yet
	failed int
	later  time.Time // it had no place: it is asked again then
	rests  time.Time // it failed again and again: it gets nothing before
	why    string    // what went wrong the last time
}

func (c *stemsComputer) usable(now time.Time) bool { return c.here && !now.Before(c.rests) }

// stemsJob is a song that a computer has.
type stemsJob struct {
	id       string // of the request
	title    string
	file     string // library folder and name: two songs of one origin have one Stems file
	computer *stemsComputer
	seconds  float64
	stop     context.CancelFunc
	sent     chan struct{} // closed when the computer has the song, or never gets it
	after    chan struct{} // the song before it, which is sent first; nil: none
	at       float64       // seconds separated; stemsJobSends, stemsJobWaits
	held     bool          // begun, but somebody else needs the computer at once
	saves    bool          // it is made, and on its way to the drive
	began    time.Time
	last     time.Time // when the last part of it was separated
	moved    time.Time // when something last happened
}

const (
	stemsJobSends = -2
	stemsJobWaits = -1
)

type stemsComputers struct {
	runs   bool
	tells  atomic.Bool // a computer has a song: the unit's screen is to tell what the decks do (deckClockWanted)
	list   []*stemsComputer
	jobs   map[string]*stemsJob
	asked  bool // the network was asked in this run
	asking bool
	next   time.Time // the next look
	alone  time.Time // since when all computers are gone
	last   string    // the last one that was there
	parts  map[string]bool
	number int
	wake   chan struct{}
	ended  []time.Time // when the last songs were made, stemsPaceOf and one: how quickly the list really goes
	wg     sync.WaitGroup
	// swept are the libraries in which this run has looked for unfinished files.
	swept map[string]bool
}

// stemsComputersOn reports whether the DJ wants the computers of the network to share a list. "On Deck" says that the unit makes its Stems itself.
func (s *Server) stemsComputersOn() bool {
	s.uiMu.Lock()
	v := s.loadUI()
	s.uiMu.Unlock()
	return v.StemsComputers == stemsComputersAll && v.StemsTarget != "local"
}

// wakeStemsComputers starts the work when there is something to do, and has it look at once.
func (s *Server) wakeStemsComputers() {
	on := s.stemsComputersOn()
	st := &s.stemsMgr
	st.mu.Lock()
	defer st.mu.Unlock()
	c := &st.computers
	if c.runs {
		select {
		case c.wake <- struct{}{}:
		default:
		}
		return
	}
	select {
	case <-s.closed:
		return
	default:
	}
	if !on || !slices.ContainsFunc(st.reqs, stemsForComputers) {
		return
	}
	c.runs, c.asked, c.next, c.alone, c.last = true, false, time.Time{}, time.Time{}, ""
	c.list, c.jobs, c.parts, c.swept, c.wake = nil, map[string]*stemsJob{}, map[string]bool{}, map[string]bool{}, make(chan struct{}, 1)
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-s.closed:
				cancel()
			case <-ctx.Done():
			}
		}()
		s.runStemsComputers(ctx)
	}()
}

// closeStemsComputers waits for the end of the work; s.closed is closed before. A drive that does not answer any more is not waited for: nothing can call
// a read back that the kernel waits for, and what lies half written is swept away the next time.
func (s *Server) closeStemsComputers() {
	s.stemsMgr.mu.Lock() // whoever started the work before is through with that
	s.stemsMgr.mu.Unlock()
	over := make(chan struct{})
	go func() {
		s.stemsMgr.computers.wg.Wait()
		close(over)
	}()
	select {
	case <-over:
	case <-time.After(stemsCloseWait):
		log.Print("stems manager: a drive does not answer; its songs are left")
	}
}

// stemsForComputers: a request that a computer may get.
func stemsForComputers(q stemsRequest) bool {
	return q.Status == "pending" && !q.engine && q.Action != stemsActionDelete
}

// keeps reports whether a waiting request is the computers', so that Engine does not get it. The caller holds st.mu.
func (c *stemsComputers) keeps(q stemsRequest, now time.Time) bool {
	if !c.runs || !stemsForComputers(q) {
		return false
	}
	if !c.asked || slices.ContainsFunc(c.list, func(x *stemsComputer) bool { return x.usable(now) }) {
		return true
	}
	return !c.alone.IsZero() && now.Sub(c.alone) < stemsComputersAway
}

// runStemsComputers works the list off, until nothing is left of it that a computer could make.
func (s *Server) runStemsComputers(ctx context.Context) {
	st := &s.stemsMgr
	st.mu.Lock()
	wake := st.computers.wake
	st.mu.Unlock()
	diskCtx, stopDisk := context.WithCancel(context.Background())
	disk, diskOver := s.newStemsDisk(diskCtx)
	var jobs, looks sync.WaitGroup
	var kept []byte
	tick := time.NewTicker(stemsComputersTick)
	defer func() {
		tick.Stop()
		jobs.Wait()
		looks.Wait()
		s.keepStemsList(kept)
		stopDisk()
		<-diskOver
	}()
	for {
		on := ctx.Err() == nil && s.stemsComputersOn() && !PerfModeBlocksOptionalServices(s.PerformanceMode())
		now := time.Now()
		st.mu.Lock()
		c := &st.computers
		if !on { // the DJ chose another way, or the unit ends
			for _, j := range c.jobs {
				st.takeBack(j, now)
			}
		}
		if ctx.Err() != nil || !on && !s.stemsComputersPaused() || len(c.jobs) == 0 && !slices.ContainsFunc(st.reqs, stemsForComputers) {
			c.runs = false
			c.tells.Store(false)
			st.mu.Unlock()
			return
		}
		c.tells.Store(len(c.jobs) > 0) // not for the hours in which a list waits for its computer
		look := on && !c.asking && !now.Before(c.next)
		if look {
			c.asking = true
		}
		st.mu.Unlock()
		if look {
			looks.Add(1)
			go func() {
				defer looks.Done()
				s.lookForStemsComputers(ctx)
			}()
		}
		if on {
			s.giveStemsOut(ctx, disk, &jobs)
		}
		kept = s.keepStemsList(kept)
		select {
		case <-tick.C:
		case <-wake:
		case <-ctx.Done():
		}
	}
}

// stemsComputersPaused: the list is only held up (a performance mode), not given another way.
func (s *Server) stemsComputersPaused() bool { return s.stemsComputersOn() }

// lookForStemsComputers asks the network and brings the list of computers up to date.
func (s *Server) lookForStemsComputers(ctx context.Context) {
	st := &s.stemsMgr
	c := &st.computers
	st.mu.Lock()
	var known []string
	for _, x := range c.list {
		known = append(known, x.Endpoint)
	}
	st.mu.Unlock()
	if b, err := os.ReadFile(filepath.Join(s.stemsStateDir(), stems.LANStateName)); err == nil {
		var last stems.LANState
		if json.Unmarshal(b, &last) == nil && last.Endpoint != "" && !last.Relay {
			known = append(known, last.Endpoint)
		}
	}
	found := findSongComputers(ctx, known, stemsComputersLooks)
	now := time.Now()
	st.mu.Lock()
	c.asking = false
	if ctx.Err() == nil {
		c.asked, c.next = true, now.Add(stemsComputersLook)
		c.merge(found, now)
		for _, x := range c.list { // one of its songs broke off, and nobody answers there: the others would wait for a minute to find out
			for _, j := range slices.Clone(x.jobs) {
				if !x.here {
					st.takeBack(j, now)
				}
			}
		}
	}
	wake := c.wake
	st.mu.Unlock()
	select {
	case wake <- struct{}{}:
	default:
	}
}

// merge takes what a look found. The caller holds st.mu.
func (c *stemsComputers) merge(found []stems.SongComputer, now time.Time) {
	for _, x := range c.list {
		at := slices.IndexFunc(found, func(f stems.SongComputer) bool { return f.ID == x.ID })
		if at < 0 && len(x.jobs) == 0 { // its service was started again: the same computer, with another number
			at = slices.IndexFunc(found, func(f stems.SongComputer) bool {
				return f.Name != "" && f.Name == x.Name && !slices.ContainsFunc(c.list, func(y *stemsComputer) bool { return y.ID == f.ID })
			})
		}
		if at >= 0 {
			x.SongComputer, x.here, x.missed = found[at], true, 0
			found = slices.Delete(found, at, at+1)
			continue
		}
		if x.missed++; x.missed >= stemsMissedMost && len(x.jobs) == 0 {
			x.here = false
		}
	}
	for _, f := range found {
		c.list = append(c.list, &stemsComputer{SongComputer: f, here: true})
		log.Printf("stems manager: %s makes Stems of whole songs, %d at once, %s", f.Name, f.AtOnce, strings.Join(f.Qualities, " and "))
	}
	c.count(now)
}

// count notes since when no computer is there any more. The caller holds st.mu.
func (c *stemsComputers) count(now time.Time) {
	for _, x := range c.list {
		if x.here {
			c.alone, c.last = time.Time{}, x.Name
			return
		}
	}
	if c.alone.IsZero() && c.last != "" {
		c.alone = now
	}
}

// takeBack takes a song from its computer: it waits for another one. The caller holds st.mu.
func (st *stemsManagerState) takeBack(j *stemsJob, now time.Time) {
	if st.computers.jobs[j.id] != j {
		return
	}
	delete(st.computers.jobs, j.id)
	j.stop()
	for i := range st.reqs {
		if q := &st.reqs[i]; q.ID == j.id && q.with {
			q.Status, q.Reason, q.Computer, q.with, q.At = "pending", "", "", false, now.Unix()
		}
	}
}

// remaining is how long a computer will need until it has this song made. The caller holds st.mu.
func (c *stemsComputers) remaining(j *stemsJob, now time.Time) float64 {
	left, pace := 0.0, j.computer.pace
	for _, k := range j.computer.jobs {
		if c.jobs[k.id] != k {
			continue
		}
		p := cmp.Or(pace, c.usualPace())
		if k.at > 0 && !k.began.IsZero() { // what it does now says more than what it did before
			p = max(p, now.Sub(k.began).Seconds()/k.at)
		}
		left += (k.length() - max(k.at, 0)) * p
		if k.held {
			left += stemsHeld.Seconds() // nobody knows how long
		}
		if k == j {
			break
		}
	}
	return left
}

func (j *stemsJob) length() float64 {
	if j.seconds > 0 {
		return j.seconds
	}
	return stemsUsualSong
}

// usualPace is the mean of the computers whose pace is known. The caller holds st.mu.
func (c *stemsComputers) usualPace() float64 {
	sum, n := 0.0, 0
	for _, x := range c.list {
		if x.pace > 0 {
			sum, n = sum+x.pace, n+1
		}
	}
	if n == 0 {
		return 0
	}
	return sum / float64(n)
}

// giveStemsOut gives every computer that has a place its next song.
func (s *Server) giveStemsOut(ctx context.Context, disk *stemsDisk, jobs *sync.WaitGroup) {
	st := &s.stemsMgr
	s.uiMu.Lock()
	high := stems.NormalizeQuality(s.loadUI().StemsQuality) == stems.QualityHigh
	s.uiMu.Unlock()
	now := time.Now()
	st.mu.Lock()
	c := &st.computers
	for _, j := range c.jobs { // nothing has come of this one for far too long
		if now.Sub(j.moved) > stemsStuck*time.Duration(1+3*btoi(high)) {
			log.Printf("stems manager: %s takes too long for a song; another computer gets it", j.computer.Name)
			j.computer.fails("it took too long", now)
			st.countTry(j.id, j.computer.ID)
			st.takeBack(j, now)
		}
	}
	// With High chosen a computer that has it makes better Stems than one that has not: those work alone, as long as there are any.
	anyHigh := high && slices.ContainsFunc(c.list, func(x *stemsComputer) bool {
		return x.usable(now) && stems.OffersQuality(x.Qualities, stems.QualityHigh)
	})
	may := func(x *stemsComputer) bool {
		return x.usable(now) && (!anyHigh || stems.OffersQuality(x.Qualities, stems.QualityHigh))
	}
	var able []*stemsComputer
	for _, x := range c.list {
		if may(x) && !now.Before(x.later) {
			able = append(able, x)
		}
	}
	// The quickest first; one whose pace is not known yet before them all, so that it soon is.
	slices.SortStableFunc(able, func(a, b *stemsComputer) int { return cmp.Compare(a.pace, b.pace) })
	var places []*stemsComputer
	for ahead := range 2 {
		for _, x := range able {
			for n := len(x.jobs); n < x.AtOnce+ahead*min(x.Ahead, x.AtOnce); n++ {
				if ahead == 1 && n < x.AtOnce {
					continue // counted in the first round
				}
				places = append(places, x)
			}
		}
	}
	var next []stemsRequest
	files := map[string]bool{}
	for _, j := range c.jobs {
		files[j.file] = true
	}
	to := map[string]*stemsComputer{} // by request
	for _, x := range places {
		// The first song that this computer has not tried. One that it has tried waits for another computer, as long as there is one.
		at := slices.IndexFunc(st.reqs, func(q stemsRequest) bool {
			return stemsForComputers(q) && !now.Before(q.notBefore) && !st.making(q) && !files[q.stemsFile()] &&
				(!slices.Contains(q.tried, x.ID) || !slices.ContainsFunc(c.list, func(y *stemsComputer) bool { return may(y) && !slices.Contains(q.tried, y.ID) }))
		})
		if at >= 0 {
			q := st.reqs[at]
			next, to[q.ID], files[q.stemsFile()] = append(next, q), x, true
		}
	}
	if len(next) == 0 {
		st.stealStems(able, now)
	}
	st.mu.Unlock()
	if len(next) == 0 {
		return
	}
	good, ended := s.lookAtStemsRequests(ctx, next)
	now = time.Now()
	st.mu.Lock()
	defer st.mu.Unlock()
	for i := range st.reqs {
		q := &st.reqs[i]
		if !stemsForComputers(*q) {
			continue
		}
		if why, ok := ended[q.ID]; ok {
			st.endStems(q, why, now)
			continue
		}
		seconds, ok := good[q.ID]
		if !ok {
			continue
		}
		if seconds < 0 {
			q.engine = true // nobody can make it this way
			continue
		}
		x := to[q.ID]
		if x == nil || !x.usable(now) { // it went away meanwhile
			continue
		}
		jobCtx, stop := context.WithCancel(ctx)
		j := &stemsJob{id: q.ID, title: q.Title, file: q.stemsFile(), computer: x, seconds: seconds, stop: stop, at: stemsJobSends, moved: now, sent: make(chan struct{})}
		if n := len(x.jobs); n > 0 {
			j.after = x.jobs[n-1].sent
		}
		x.jobs = append(x.jobs, j)
		if len(c.jobs) == 0 { // the list begins, or goes on after a pause
			c.ended = nil
		}
		c.jobs[q.ID] = j
		c.tells.Store(true)
		q.Status, q.Reason, q.with, q.Computer, q.At, q.seconds = "running", "", true, x.Name, now.Unix(), seconds
		c.number++
		part := filepath.Join(stems.Dir(q.Pin.LibraryRoot, true), fmt.Sprintf("%s.%d%s", strings.TrimSuffix(q.outputName, filepath.Ext(q.outputName)), c.number, stemsPartSuffix))
		c.parts[part] = true
		if !c.swept[q.Pin.LibraryRoot] {
			c.swept[q.Pin.LibraryRoot] = true
			mine := func(p string) bool { return c.parts[p] }
			sweepStemsParts(q.Pin.LibraryRoot, mine)
		}
		song := *q
		computer := x.SongComputer
		jobs.Add(1)
		go func() {
			defer jobs.Done()
			defer stop()
			made, err := s.makeStemsOf(jobCtx, disk, j, song, computer, part, anyHigh)
			s.stemsJobEnded(ctx, j, made, err)
			st.mu.Lock()
			delete(c.parts, part)
			st.mu.Unlock()
		}()
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// stemsFile names the file that a request is about.
func (q *stemsRequest) stemsFile() string {
	if q.Pin == nil {
		return q.ID
	}
	return strings.ToLower(filepath.Join(q.Pin.LibraryRoot, q.outputName))
}

// stealStems gives a computer that has nothing left to do the song that another one would need much longer for: at the end of a list the quick ones would
// wait for the slowest. The caller holds st.mu; the song is given out at the next look.
func (st *stemsManagerState) stealStems(able []*stemsComputer, now time.Time) {
	c := &st.computers
	for _, x := range able {
		if len(x.jobs) > 0 {
			continue
		}
		var worst *stemsJob
		most := 0.0
		for _, j := range c.jobs {
			if j.computer == x || st.stolen(j.id) >= 2 {
				continue
			}
			left := c.remaining(j, now)
			if pace := cmp.Or(x.pace, c.usualPace()); pace > 0 && left > 1.5*(j.length()*pace+10) && left > most {
				worst, most = j, left
			}
		}
		if worst == nil {
			continue
		}
		log.Printf("stems manager: %s would need %.0f s more for a song; %s gets it", worst.computer.Name, most, x.Name)
		for i := range st.reqs {
			if st.reqs[i].ID == worst.id {
				st.reqs[i].stolen++
				st.reqs[i].tried = append(st.reqs[i].tried, worst.computer.ID) // not back to where it came from
			}
		}
		st.takeBack(worst, now)
		return
	}
}

func (st *stemsManagerState) stolen(id string) int {
	for _, q := range st.reqs {
		if q.ID == id {
			return q.stolen
		}
	}
	return 0
}

// countTry notes that a computer could not make this song. The caller holds st.mu.
func (st *stemsManagerState) countTry(id, computer string) {
	for i := range st.reqs {
		q := &st.reqs[i]
		if q.ID != id {
			continue
		}
		q.tries++
		if !slices.Contains(q.tried, computer) {
			q.tried = append(q.tried, computer)
		}
		if q.tries >= stemsTriesMost {
			q.engine = true
		}
	}
}

func (c *stemsComputer) fails(why string, now time.Time) {
	c.why = why
	if c.failed++; c.failed >= stemsFailsMost {
		c.failed, c.rests = 0, now.Add(stemsBench)
		log.Printf("stems manager: %s failed %d times in a row (%s): it gets no songs for %v", c.Name, stemsFailsMost, why, stemsBench)
	}
}

// endStems ends a request that waits. The caller holds st.mu.
func (st *stemsManagerState) endStems(q *stemsRequest, why string, now time.Time) {
	q.Status, q.Reason, q.with, q.Computer, q.At = "failed", why, false, "", now.Unix()
	if why == stemsWhyHasStems {
		q.Status = "done"
	}
}

// lookAtStemsRequests looks at the next songs as stemsDeckNext does before Engine gets one: ended are those that are over, with the reason; good those that
// may go, with their length (0: not known, below 0: only Engine can make it). One that is in neither is looked at again.
func (s *Server) lookAtStemsRequests(ctx context.Context, next []stemsRequest) (good map[string]float64, ended map[string]string) {
	good, ended = map[string]float64{}, map[string]string{}
	want := map[bool]stemsWanted{false: {}, true: {}}
	for _, q := range next {
		if q.Action == stemsActionRender {
			want[true].add(q.LibraryUUID, q.TrackID)
		} else {
			want[false].add(q.LibraryUUID, q.TrackID, q.OriginTrackID)
		}
	}
	scans := map[bool]stemsScan{}
	if len(want[false]) > 0 {
		scans[false] = s.stemsActionable(ctx, want[false])
	}
	if len(want[true]) > 0 {
		scans[true] = s.stemsActionableFor(ctx, stemsActionRender, want[true])
	}
	if ctx.Err() != nil {
		return good, ended
	}
	needed := map[string]int64{}
	s.stemsMgr.mu.Lock()
	for _, j := range s.stemsMgr.computers.jobs { // what the others still bring
		for _, q := range s.stemsMgr.reqs {
			if q.ID == j.id && q.Pin != nil {
				needed[q.Pin.Drive] += int64(j.length() * stemsBytesPerSecond)
			}
		}
	}
	s.stemsMgr.mu.Unlock()
	for _, q := range next {
		sc := scans[q.Action == stemsActionRender]
		if sc.unreadFor(q) {
			continue // Engine writes in its library just now
		}
		if why := s.stemsHandOffProblem(q, sc); why != "" {
			ended[q.ID] = why
			continue
		}
		f := sc.known[stemsKey(q.LibraryUUID, q.TrackID)]
		lib, _ := stemsLibraryOf(sc.libs, q.Pin.LibraryRoot)
		_, kind := stems.SongKind(q.Pin.TrackPath)
		size := cmp.Or(f.Seconds, stemsUsualSong) * stemsBytesPerSecond
		if !kind || lib.Internal || filepath.Join(lib.DriveRoot, "Engine Library") != filepath.Clean(lib.LibRoot) || q.Pin.AudioSize > stems.MaxSongFile || size > stems.MaxSongStems {
			good[q.ID] = -1 // the hook shows our folder only for the libraries of drives
			continue
		}
		if needed[q.Pin.Drive] += size; !s.roomForStems(q.Pin.Drive, needed[q.Pin.Drive]) {
			ended[q.ID] = stemsWhyDriveFull
			continue
		}
		good[q.ID] = float64(f.Seconds)
	}
	return good, ended
}

func (s *Server) roomForStems(drive string, size int64) bool {
	free, _, _, err := stemsFreeSpaceOf(drive)
	return err != nil || free >= size+stemsKeepFree
}

var stemsFreeSpaceOf = freeSpace

// makeStemsOf has a computer make one song and gives the finished file its name.
func (s *Server) makeStemsOf(ctx context.Context, disk *stemsDisk, j *stemsJob, q stemsRequest, computer stems.SongComputer, part string, high bool) (stems.SongMade, error) {
	st := &s.stemsMgr
	moves := func() {
		st.mu.Lock()
		j.moved = time.Now()
		st.mu.Unlock()
	}
	sent := sync.OnceFunc(func() { close(j.sent) })
	defer sent()
	for wait := j.after != nil; wait; moves() { // two at once would only be there later
		select {
		case <-j.after:
			wait = false
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return stems.SongMade{}, ctx.Err()
		}
	}
	source, err := disk.openStemsSource(ctx, q.Pin)
	if err != nil {
		return stems.SongMade{}, &stems.SongDriveError{Err: err}
	}
	defer source.close()
	source.moved = moves
	kind, _ := stems.SongKind(q.Pin.TrackPath)
	out := &stemsPart{d: disk, ctx: ctx, lib: q.Pin.LibraryRoot, mount: q.Pin.Drive, marked: source.marked, path: part, moved: moves}
	out.comes = func() {
		st.mu.Lock()
		j.saves, j.held, j.at, j.moved = true, false, max(j.at, j.length()), time.Now()
		st.mu.Unlock()
	}
	defer out.end()
	made, err := computer.Make(ctx, stems.Song{File: source, Size: source.size, Kind: kind, High: high, Seconds: j.seconds,
		Sent: func() { source.close(); sent() },
		At: func(at float64) {
			now := time.Now()
			st.mu.Lock()
			defer st.mu.Unlock()
			if at >= 0 && j.began.IsZero() {
				j.began = now
			}
			if j.held = at < 0 && j.at >= 0; j.held {
				j.moved = now
			}
			if at > j.at || at < 0 && j.at < 0 { // a word that says nothing new does not count
				j.at, j.last, j.moved = at, now, now
			}
		}}, out)
	if err != nil {
		return made, err
	}
	if err := out.finish(); err != nil {
		return made, &stems.SongDriveError{Err: err}
	}
	return made, s.placeStems(ctx, q, out, made)
}

// placeStems looks at the song once more, as it is now, and gives the finished file its name. (Another drive that comes into this one's place right after the
// look has no such unfinished file: there is nothing to rename then.)
func (s *Server) placeStems(ctx context.Context, q stemsRequest, out *stemsPart, made stems.SongMade) error {
	if why := s.stemsStillWanted(ctx, q); why != "" {
		return stemsWhyError(why)
	}
	dir := stems.Dir(q.Pin.LibraryRoot, true)
	own, ours := filepath.Join(stems.Dir(q.Pin.LibraryRoot, false), q.outputName), filepath.Join(dir, q.outputName)
	for began := time.Now(); q.Action == stemsActionRecalc && time.Since(began) < 30*time.Second && ctx.Err() == nil; {
		if _, err := os.Lstat(own); err != nil || !stemsFileInUse(own) {
			break
		}
		time.Sleep(stemsInUsePause) // a deck is loading the song with its old Stems
	}
	err := out.locked(0, func() error {
		if stems.VerifyStemsDir(q.Pin.LibraryRoot, dir) != nil {
			return stemsWhyError(stemsWhyChanged)
		}
		if fi, err := os.Lstat(own); err == nil && q.Action == stemsActionRender {
			if !emptyStems(fi) {
				return stemsWhyError(stemsWhyHasStems)
			}
			if err := os.Remove(own); err != nil {
				return err
			}
		}
		if err := os.Rename(out.path, ours); err != nil {
			return err
		}
		// The library's own file comes first (stems_home.h), so the old one goes, and only now: until here the song had its old Stems.
		if err := os.Remove(own); err != nil && !errors.Is(err, os.ErrNotExist) {
			os.Remove(ours)
			return err
		}
		os.Remove(filepath.Join(dir, "._"+q.outputName)) // macOS' second file of the one before
		line := fmt.Sprintf("%d\t%d\t%s\t%s\t%s\n", time.Now().Unix(), made.Size, stems.EngineHTDemucs, cmp.Or(made.Model, stems.ModelStandard), q.outputName)
		if err := stems.AppendComputerMade(dir, line); err != nil {
			log.Printf("stems manager: what made %q is not noted: %v", ours, err)
		}
		syncStemsFolder(dir)
		return nil
	})
	if err != nil {
		var why stemsWhyError
		if errors.As(err, &why) {
			return err
		}
		return &stems.SongDriveError{Err: err}
	}
	return nil
}

// stemsStillWanted is the last look at a request before its finished Stems get their name: the same drive, the same song in the library, the same file, and
// no other Stems meanwhile ("" then). It asks for the few names it needs; only what looks wrong that way is looked at in full.
func (s *Server) stemsStillWanted(ctx context.Context, q stemsRequest) string {
	quick := func() bool {
		libs := s.stemsLibraries()
		lib, ok := stemsLibraryOf(libs, q.Pin.LibraryRoot)
		if !ok || lib.ReadOnly || filepath.Clean(lib.DriveRoot) != q.Pin.Drive {
			return false
		}
		for _, other := range libs { // a second drive with the same library
			if other.LibRoot != lib.LibRoot && stems.ReadLibraryUUID(ctx, other.LibRoot) == q.LibraryUUID {
				return false
			}
		}
		if there := stemsThere(lib.LibRoot, q.outputName); there != (q.Action == stemsActionRecalc) {
			return false
		}
		f, ok := stems.ResolveRemovedStem(ctx, stemsScanOptions(lib, nil), q.outputName, q.TrackID)
		if !ok || f.SharedOrigin || f.TrackID != q.TrackID || f.LibraryUUID != q.LibraryUUID {
			return false
		}
		now, ok := s.stemsPinFor(f, libs, map[string]string{})
		return ok && now.MountStamp != "" && s.stemsPinProblem(q, now, stemsTokenOf(now, f)) == ""
	}
	if quick() {
		return ""
	}
	want := stemsWanted{}
	want.add(q.LibraryUUID, q.TrackID, q.OriginTrackID)
	for range 20 {
		sc := s.stemsActionableFor(ctx, q.Action, want)
		if !sc.unreadFor(q) {
			return s.stemsHandOffProblem(q, sc)
		}
		select { // Engine writes in its library just now
		case <-time.After(time.Second):
		case <-ctx.Done():
			return stemsWhyChanged
		}
	}
	return stemsWhyChanged
}

// stemsJobEnded notes how a song ended: made, over, or to be made by somebody else.
func (s *Server) stemsJobEnded(run context.Context, j *stemsJob, made stems.SongMade, err error) {
	st := &s.stemsMgr
	now := time.Now()
	st.mu.Lock()
	defer st.mu.Unlock()
	c := &st.computers
	j.computer.jobs = slices.DeleteFunc(j.computer.jobs, func(k *stemsJob) bool { return k == j })
	defer func() {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}()
	if c.jobs[j.id] != j { // it was taken away from this computer, and its request is somebody else's by now
		return
	}
	delete(c.jobs, j.id)
	at := slices.IndexFunc(st.reqs, func(q stemsRequest) bool { return q.ID == j.id && q.with })
	if at < 0 {
		return
	}
	q := &st.reqs[at]
	back := func(pause time.Duration) {
		q.Status, q.Reason, q.with, q.Computer, q.At = "pending", "", false, "", now.Unix()
		q.notBefore = now.Add(pause)
	}
	var why stemsWhyError
	var refused *stems.SongRefused
	var drive *stems.SongDriveError
	switch {
	case err == nil:
		x := j.computer
		q.Status, q.Reason, q.with, q.At = "done", stemsWhyMade, false, now.Unix()
		x.made, x.failed, x.why = x.made+1, 0, ""
		if took := j.last.Sub(j.began).Seconds(); !j.began.IsZero() && took > 0 && made.Seconds > 0 {
			pace := took / made.Seconds
			if x.pace > 0 {
				pace = (2*x.pace + pace) / 3
			}
			x.pace = max(pace, 1e-4)
		}
		st.run.done, st.run.ended = st.run.done+1, now
		c.ended = append(c.ended, now)
		c.ended = slices.Delete(c.ended, 0, max(0, len(c.ended)-stemsPaceOf-1))
	case run.Err() != nil:
		back(0)
	case errors.As(err, &why):
		st.endStems(q, string(why), now)
	case errors.As(err, &refused):
		log.Printf("stems manager: %v; Engine gets it", refused)
		back(0)
		q.engine = true
	case errors.As(err, &drive):
		if stemsMountedAt(q.Pin) != nil {
			st.endStems(q, stemsWhyDriveGone, now)
		} else if errors.Is(err, errStemsEject) {
			back(stemsBusyPause) // when the drive goes, the next look says so; it may stay
		} else if errors.Is(err, syscall.ENOSPC) {
			st.endStems(q, stemsWhyDriveFull, now)
		} else if errors.Is(err, os.ErrNotExist) || errors.Is(err, errSongRead) {
			st.endStems(q, stemsWhyAudioUnreadable, now)
		} else {
			log.Printf("stems manager: %s on %s: %v", q.Title, q.Pin.Drive, drive)
			st.endStems(q, stemsWhyDriveFailed, now)
		}
	case errors.Is(err, stems.ErrSongBusy):
		j.computer.later = now.Add(stemsBusyPause)
		back(0)
	case errors.Is(err, stems.ErrSongGone):
		log.Printf("stems manager: %s is gone in the middle of a song (%v); another computer gets it", j.computer.Name, err)
		j.computer.here, c.next = false, now
		c.count(now)
		back(0)
		if q.gone++; q.gone >= 3 { // it may be this song that takes the computers down
			q.engine = true
		}
	default:
		log.Printf("stems manager: %s: %v", j.computer.Name, err)
		j.computer.fails(err.Error(), now)
		back(0)
		st.countTry(q.ID, j.computer.ID)
	}
}

// stemsMountedAt says whether a pinned song's drive is still there.
func stemsMountedAt(p *stemsPin) error {
	_, err := os.Stat(filepath.Join(p.LibraryRoot, "Database2", "m.db"))
	return err
}

// stemsComputerRow is a computer as the Web Console shows it.
type stemsComputerRow struct {
	Name  string         `json:"name"`
	Made  int            `json:"made"`
	State string         `json:"state"` // works, free, rests, away, other (High is chosen, and it has only Standard)
	Why   string         `json:"why,omitempty"`
	Songs []stemsSongRow `json:"songs,omitempty"`
}

type stemsSongRow struct {
	Title   string `json:"title"`
	State   string `json:"state"` // sends, waits, made, saves
	Percent int    `json:"percent,omitempty"`
}

// rows are the computers, for the page. The caller holds st.mu.
func (c *stemsComputers) rows(now time.Time, high bool) []stemsComputerRow {
	if !c.runs {
		return nil
	}
	anyHigh := high && slices.ContainsFunc(c.list, func(x *stemsComputer) bool {
		return x.usable(now) && stems.OffersQuality(x.Qualities, stems.QualityHigh)
	})
	out := []stemsComputerRow{}
	for _, x := range c.list {
		r := stemsComputerRow{Name: x.Name, Made: x.made, State: "free"}
		for _, j := range x.jobs {
			if c.jobs[j.id] != j {
				continue
			}
			row := stemsSongRow{Title: j.title, State: "made"}
			switch {
			case j.at == stemsJobSends:
				row.State = "sends"
			case j.at < 0 || j.held:
				row.State = "waits"
			case j.saves || j.at >= j.length()-0.5 && j.seconds > 0:
				row.State, row.Percent = "saves", 100
			default:
				row.Percent = int(math.Min(99, 100*j.at/j.length()))
			}
			r.Songs = append(r.Songs, row)
		}
		switch {
		case !x.here:
			r.State = "away"
		case now.Before(x.rests):
			r.State, r.Why = "rests", x.why
		case len(r.Songs) > 0:
			r.State = "works"
		case anyHigh && !stems.OffersQuality(x.Qualities, stems.QualityHigh):
			r.State = "other"
		}
		out = append(out, r)
	}
	return out
}

// secondsLeft is about how long the rest of the list takes with the computers that are there; 0: nobody can tell yet. Computers can be quicker than the
// drive, that has to be shared with the decks: then the last songs say more than the computers' pace. The caller holds st.mu.
func (st *stemsManagerState) secondsLeft(now time.Time) int {
	c := &st.computers
	if !c.runs {
		return 0
	}
	speed := 0.0
	for _, x := range c.list {
		if x.usable(now) && x.pace > 0 {
			speed += float64(x.AtOnce) / x.pace
		} else if u := c.usualPace(); u > 0 && x.usable(now) && len(x.jobs) > 0 {
			speed += float64(x.AtOnce) / u
		}
	}
	if speed == 0 {
		return 0
	}
	music, last := 0.0, 0.0
	for _, q := range st.reqs {
		if stemsForComputers(q) {
			music += cmp.Or(q.seconds, stemsUsualSong)
		}
	}
	for _, j := range c.jobs {
		music += j.length() - max(j.at, 0)
		last = max(last, c.remaining(j, now))
	}
	left := max(music/speed, last)
	if n := len(c.ended); n > 4 { // fewer say little
		left = max(left, c.ended[n-1].Sub(c.ended[0]).Seconds()/float64(n-1)*float64(st.stillToMake())-now.Sub(c.ended[n-1]).Seconds())
	}
	return int(math.Ceil(left))
}
