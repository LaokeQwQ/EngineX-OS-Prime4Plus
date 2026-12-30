package webui

// What another maker's player hears of this unit while its decks are not shown beside those of a second EngineX unit: a player in the
// Stock layout, and every all-in-one. Engine's screen posts a light deck clock (deckClockPost) while somebody wants it, and a CDJ on
// the link does (deckClockWanted). The unit is one player there: it speaks for the deck that leads, with its song, its place in it, its
// tempo and MASTER (prolink.SetUnit). Without this a CDJ saw an idle player with a stick, "as if it is not linked to any player" (#579).
//
// With the four-deck layout each deck is a player of its own, fed by decksPost.

import (
	"cmp"
	"context"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// linkUnit is under shadowState.mu.
type linkUnit struct {
	deck    int       // the deck the unit speaks for
	presses [5]int    // MASTER presses on each deck as far as they were heeded; -1: not known yet
	pressed int       // MASTER was pressed on this deck, and Engine makes it its master in a moment
	until   time.Time // and no longer than that
	files   [5]linkFile
	lines   [5]linkLine
}

// linkLine is where a playing deck really is. The screen reads Engine's position ten times a second, and what it reads is up to 7 ms
// old, now and then as old as the screen's last picture: 100 ms and more while it is busy, several times in a row after a hot cue. It
// is never ahead by more than a few ms. Taken as it comes it sent a CDJ the same beat twice and beats up to 120 ms late. So the last
// reports are carried on to now with the deck's speed and the second best counts: late ones do not, nor does a single one that is ahead.
//
// Until the first reports agree the place is not known, and a CDJ gets no beat: after PLAY, a load, a jump and when the first CDJ comes,
// for about half a second, on a busy unit a second. A beat that is missing moves no player, a wrong one does. Once it is known it stays so while the deck runs:
// a screen that stands still, a list that scrolls, reports that are older than the line change nothing.
type linkLine struct {
	song  string
	speed float64
	at    int64     // ms since 1970 of the last report
	raw   float64   // and what it said
	line  float64   // where the deck is at that time
	pos   []float64 // the last reports, each carried on to that time
	next  []float64 // reports from further ahead than the line, while they do not agree yet
	need  int       // reports before the place counts
	from  int64     // when it began anew
	known bool
}

const (
	linkReports = 6     // a deck that falls behind (a hand on the platter) is followed after that many
	linkMoved   = 30.0  // ms: a report that is this far ahead is not from the same run
	linkAgree   = 10.0  // ms: two fresh reports are never further apart
	linkOnBeat  = 12.0  // ms: a jump that is so near to a number of whole beats is one, as a loop that starts again: the beats go on
	linkSure    = 5     // reports before the place counts: up to four in a row can be from the last picture, all equally late
	linkWaited  = 400   // ms: or so long, when two agree. A busy unit tells us only three times a second, and no picture is that old
	linkOld     = 400.0 // ms: no picture is older. A report that is less than this ahead of the others shows that those were old
	// So long the deck is carried on without a report.
	linkSilent = 2 * time.Second
)

// linkSound is how much later than Engine draws it a place in the song is heard: what is played goes through the sound card's buffer. Measured with
// clicks at the output of the real Engine (link-beat-check.py): 12 ms on a player, 10 ms on a 32-bit all-in-one, 4 ms on the 64-bit models. A
// unit's own sound card can differ by a few ms.
var linkSound = map[bool]time.Duration{false: 11 * time.Millisecond, true: 4 * time.Millisecond}[runtime.GOARCH == "arm64"]

// put takes a report and returns how much later than it says the deck is, in ms of the song. beat is the length of one there, 0 when
// the tempo is not known.
func (l *linkLine) put(song string, playing bool, speed float64, at int64, ms, beat float64) float64 {
	since, raw := float64(at-l.at), l.raw
	l.raw = ms
	if !playing || song != l.song || since < 0 || since > float64(linkSilent.Milliseconds()) || speed <= 0 || len(l.pos) == 0 {
		*l = linkLine{song: song, speed: speed, at: at, raw: ms, line: ms, need: linkSure, from: at}
		if playing {
			l.pos = append(l.pos, ms)
		}
		return 0
	}
	run := since * (l.speed + speed) / 2
	carry := func(v []float64) {
		for i := range v {
			v[i] += run
		}
	}
	carry(l.pos)
	carry(l.next)
	l.line, l.speed, l.at = l.line+run, speed, at
	ahead := ms - l.line
	switch {
	case beat > 0 && math.Abs(ahead) > beat/2 && (ahead > 0 || ms < raw-1) && math.Abs(ahead-math.Round(ahead/beat)*beat) <= linkOnBeat:
		by := math.Round(ahead/beat) * beat
		for i := range l.pos {
			l.pos[i] += by
		}
		l.line, l.next = l.line+by, nil
	case ms < raw-1 || ahead > linkOld: // it jumped
		l.pos, l.next, l.need, l.known, l.from = nil, nil, linkSure, false, at
	case ahead > linkMoved && !l.known: // a fresh one after old ones: the next one that agrees settles it
		l.pos, l.need = nil, 2
	case ahead > linkMoved: // it jumped a little, or the line was wrong: it goes on until two say the same
		l.next = append(l.next, ms)
		if best, second := top(l.next); best-second > linkAgree {
			return l.line - ms
		}
		l.pos, l.next, l.line = l.next[:len(l.next)-1], nil, ms
	case ahead > -linkAgree:
		l.next = nil
	}
	if n := len(l.pos); n >= linkReports {
		l.pos = append(l.pos[:0], l.pos[n-linkReports+1:]...)
	}
	l.pos = append(l.pos, ms)
	best, second := top(l.pos)
	where := second
	if len(l.pos) < 3 || best-second > linkMoved { // no second one that is as fresh
		where = best
	}
	// Reports far behind a line that is known are old, unless there are no others any more and they agree: then the deck was held.
	if !l.known || where > l.line-linkMoved || len(l.pos) == linkReports && best-second <= linkAgree {
		l.line = where
	}
	need := max(2, l.need)
	if at-l.from >= linkWaited {
		need = 2
	}
	l.known = l.known || len(l.pos) >= need && best-second <= linkAgree || len(l.pos) == linkReports && best-second <= linkMoved
	return l.line - ms
}

// top are the two reports that put the deck furthest ahead.
func top(v []float64) (best, second float64) {
	best, second = math.Inf(-1), math.Inf(-1)
	for _, v := range v {
		if v > best {
			best, second = v, best
		} else if v > second {
			second = v
		}
	}
	return best, second
}

// placeKnownFrom is from when on the place of a deck in the four-deck layout counts for a CDJ. The first one after PLAY, a load or a jump is
// now and then the screen's last picture, and the next post puts it right. A loop goes back by whole beats, and the beats go on.
func placeKnownFrom(was, d deckState, now time.Time) time.Time {
	if was.Deck == d.Deck && was.Playing == d.Playing && was.rawNet == d.rawNet {
		if was.Jumps == d.Jumps {
			return was.knownFrom
		}
		if d.Playing && d.BPM > 0 {
			beats := (d.PositionMS - was.PositionMS - float64(d.At-was.At)*(1+was.Pitch/100)) * d.BPM / 60000
			if math.Abs(beats-math.Round(beats))*60000/d.BPM <= linkOnBeat {
				return was.knownFrom
			}
		}
	}
	return now.Add(linkSettled)
}

type linkFile struct {
	net, file string
	at        time.Time
	looking   bool
}

const (
	linkFileAgain  = 5 * time.Second        // a song whose file was not found is looked for again
	linkSettled    = 400 * time.Millisecond // so long after a jump or PLAY the four-deck layout's place counts (decksPost)
	linkPressedFor = time.Second
)

// linkRank is how much a deck is the one the unit speaks for: the master that plays, one that plays, a loaded master, a loaded one.
func linkRank(d deckState) int {
	master := d.Master != nil && *d.Master
	switch {
	case d.Playing && master:
		return 4
	case d.Playing:
		return 3
	case linkSong(d) != "" && master:
		return 2
	case linkSong(d) != "":
		return 1
	}
	return 0
}

// linkSong is what Engine calls the song on a deck: the address of a streamed one, else its path.
func linkSong(d deckState) string { return cmp.Or(d.StreamURI, d.Net) }

// feedLinkUnit tells the other players what this unit's decks do, and returns the deck it speaks for, where it really is.
func (s *Server) feedLinkUnit(decks []deckState) *deckState {
	if s.prolinkExport == nil || !s.prolinkShareOn.Load() {
		return nil
	}
	decks = slices.Clone(decks) // the clock that others read stays as it came
	now := time.Now()
	sh := s.shadow
	sh.mu.Lock()
	u := &sh.unit
	var lead *deckState
	for i := range decks {
		d := &decks[i]
		if d.Deck < 1 || d.Deck > 4 {
			continue
		}
		if was := u.presses[d.Deck]; was >= 0 && d.MasterPress > was {
			u.pressed, u.until = d.Deck, now.Add(linkPressedFor)
		}
		u.presses[d.Deck] = d.MasterPress
		speed := 1.0
		if d.BPM > 0 && d.CurrentBPM > 0 {
			speed = d.CurrentBPM / d.BPM
		}
		beat := 0.0
		if d.BPM > 0 {
			beat = 60000 / d.BPM
		}
		if late := u.lines[d.Deck].put(linkSong(*d), d.Playing && !d.Scratch && !d.Loading, speed, d.At, d.PositionMS, beat); late != 0 {
			d.PositionMS += late
			if beat > 0 {
				d.Beat += late / beat
			}
		}
		if lead == nil || linkRank(*d) > linkRank(*lead) || linkRank(*d) == linkRank(*lead) && d.Deck == u.deck {
			lead = d
		}
	}
	pressed := false
	if u.pressed != 0 {
		for i := range decks {
			if d := &decks[i]; d.Deck == u.pressed && d.Master != nil && *d.Master {
				lead, pressed = d, true
			}
		}
		if pressed || now.After(u.until) {
			u.pressed = 0
		}
	}
	ex := prolink.ExportDeck{At: now}
	if lead != nil && linkRank(*lead) > 0 {
		u.deck = lead.Deck
		ex = prolink.ExportDeck{Playing: lead.Playing, Master: lead.Master != nil && *lead.Master, BPM: lead.BPM, Pitch: lead.Pitch, Beat: lead.Beat,
			At: time.UnixMilli(lead.At).Add(linkSound), PositionMS: lead.PositionMS}
		if ex.KnownUntil = time.UnixMilli(lead.At).Add(linkSilent); !u.lines[lead.Deck].known {
			ex.KnownUntil = time.UnixMilli(1)
		}
		if lead.Pitch == 0 && lead.BPM > 0 && lead.CurrentBPM > 0 {
			ex.Pitch = (lead.CurrentBPM/lead.BPM - 1) * 100
		}
		if !lead.SongLoading && !lead.Loading {
			ex.File = s.linkFileLocked(lead.Deck, linkSong(*lead), now)
		}
	}
	sh.mu.Unlock()
	s.prolinkExport.SetUnit(ex, pressed)
	return lead
}

// linkFileLocked is the file behind what a deck has loaded, "" while it is not known. Looking for it can read a directory of a drive or
// Engine's library, so it is done beside, once for each song. Caller holds s.shadow.mu.
func (s *Server) linkFileLocked(deck int, net string, now time.Time) string {
	f := &s.shadow.unit.files[deck]
	if f.net == net && (f.file != "" || f.looking || now.Sub(f.at) < linkFileAgain) || net == "" {
		if f.net == net {
			return f.file
		}
		return ""
	}
	*f = linkFile{net: net, at: now, looking: true}
	go func() {
		file := s.linkFileOf(net)
		s.shadow.mu.Lock()
		defer s.shadow.mu.Unlock()
		if f := &s.shadow.unit.files[deck]; f.net == net {
			f.file, f.looking, f.at = file, false, time.Now()
		}
	}()
	return ""
}

// linkFileOf is the song's own file: the one on its drive also when Engine plays a copy of it, a download of ours for a streamed one.
func (s *Server) linkFileOf(net string) string {
	sh := s.shadow
	f := resolveNetPathFile(net, sh.dataRoot, sh.mediaRoot, true)
	if f == "" && s.tidal != nil {
		f = s.tidal.streamedFile(net)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if f == "" && strings.HasPrefix(net, "streaming://") {
		f = sh.streamingDownload(ctx, net).path
	}
	if orig, ok := inMusicTempOrig(f, sh.dataRoot); ok {
		if st, err := os.Stat(f); err == nil {
			if real := resolveInMusicTempPath(ctx, orig, st.Size(), sh.dataRoot); real != "" {
				return real
			}
		}
	}
	return f
}

// linkNames is what a CDJ shows for each model, 19 letters at most with "EngineX " in front.
var linkNames = map[string]string{"SC5000": "SC5000", "SC5000M": "SC5000M", "SC6000": "SC6000", "SC6000M": "SC6000M", "PRIMEGO": "PRIME GO", "PRIME4": "PRIME 4", "PRIME2": "PRIME 2",
	"MIXSTREAMPRO": "MIXSTREAM", "SCLIVE4": "SC LIVE 4", "SCLIVE2": "SC LIVE 2", "PRIME4PLUS": "PRIME 4+", "PRIMEGOPLUS": "PRIME GO+", "MIXSTREAMPROPLUS": "MIXSTREAM+",
	"MIXSTREAMPROGO": "MIXSTR. GO", "PRIME4G2": "PRIME 4 G2", "SYSTEMONE": "SYSTEM ONE"}

// linkName is this unit's name on the link, "" for the exporter's own where the board is not known.
func linkName(board string) string {
	if n := linkNames[board]; n != "" {
		return "EngineX " + n
	}
	return ""
}
