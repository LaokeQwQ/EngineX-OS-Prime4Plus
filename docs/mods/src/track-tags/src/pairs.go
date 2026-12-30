package main

// Song pairs (0.24.0): two songs that work well together, and how. A stick keeps its pairs in
// "Track Tags/pairs.json"; each song's comment also says them (pairtext.go), so they can be searched and read
// in other programs. The file is what counts here: marks in the track list and the Pairs pages come from it.
//
//   - Both songs are on the same stick. Tracks that came from rekordbox can't have pairs: their comments are read-only.
//   - "Save pair" writes the file at once. Later changes to a pair, and all comments, follow within pairWait, so a few
//     taps in a row are one save. A song whose comment still has to be written is marked in the file (Todo).
//   - A comment is only changed where its pair text stands. When that text was changed by hand, nothing is written
//     until the DJ says which to keep.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	pairName     = "pairs.json"
	pairBakName  = "pairs.bak.json"
	pairFormat   = 1
	pairMaxBytes = 16 << 20
	pairUndoMax  = 30
)

// pairWait: how long after the last tap the changes are written.
var pairWait = 1500 * time.Millisecond

// pairWay is a way to mix: one of the built-in ones (only On is kept) or one the DJ made (Own).
type pairWay struct {
	ID    string `json:"id"`
	On    bool   `json:"on"`
	Own   bool   `json:"own,omitempty"`
	Gone  bool   `json:"gone,omitempty"` // an own way that was removed: pairs that use it keep it
	Name  string `json:"name,omitempty"`
	Short string `json:"short,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
}

var pairWays = []pairWay{
	{ID: "blend", On: true, Name: "Blend", Short: "BL", Icon: "bridge", Color: "#0a84ff"},
	{ID: "bass", On: true, Name: "Bass swap", Short: "BS", Icon: "bass", Color: "#ff9500"},
	{ID: "cut", On: true, Name: "Cut", Short: "CUT", Icon: "cut", Color: "#ff3b30"},
	{ID: "fade", On: true, Name: "Fade out", Short: "FO", Icon: "fader", Color: "#32d6e8"},
	{ID: "echo", On: true, Name: "Echo out", Short: "EO", Icon: "hypnotic", Color: "#bf8cff"},
	{ID: "vocal", On: true, Name: "Vocal over beat", Short: "VOB", Icon: "vocal", Color: "#34c759"},
	{ID: "mashup", Name: "Mash-up", Short: "MU", Icon: "mash-up", Color: "#ff4fd8"},
	{ID: "doubledrop", Name: "Double drop", Short: "DD", Icon: "double-drop", Color: "#ff3b30"},
	{ID: "dropswap", Name: "Drop swap", Short: "DS", Icon: "sync", Color: "#ffd60a"},
	{ID: "loop", Name: "Loop", Short: "LP", Icon: "loop", Color: "#bf8cff"},
	{ID: "filter", Name: "Filter", Short: "FLT", Icon: "synth", Color: "#32d6e8"},
	{ID: "spinback", Name: "Spinback", Short: "SPIN", Icon: "vinyl", Color: "#e8edf3"},
	{ID: "endtoend", Name: "End to end", Short: "E2E", Icon: "next", Color: "#0a84ff"},
	{ID: "toneplay", Name: "Toneplay", Short: "TP", Icon: "keys", Color: "#e8edf3"},
}

// pairStyle: what a pair writes in comments, and in which words. Each pair keeps the style it was saved with.
type pairStyle struct {
	How    string            `json:"how"`    // off, short, full
	Len    string            `json:"len"`    // off, short, full
	Place  string            `json:"place"`  // leave at / start at: off, short, full
	Note   bool              `json:"note"`   //
	Artist string            `json:"artist"` // off, needed (another song has the same title), always
	Long   string            `json:"long"`   // long artist lines: full, first, change (first, with a button), choose
	Words  map[string]string `json:"words,omitempty"`
}

type pairOpts struct {
	Write string `json:"write"` // both, 1, 2
	pairStyle
	Mark bool       `json:"mark"`           // the white mark in the track list
	Mine *pairParts `json:"mine,omitempty"` // the DJ's own mix of what is written ("My own", next to Full and Short)
}

// pairParts: the part of a style that Full, Short and My own set.
type pairParts struct {
	How   string `json:"how"`
	Len   string `json:"len"`
	Place string `json:"place"`
	Note  bool   `json:"note"`
}

var pairPresets = map[string]pairParts{"full": {"full", "full", "full", true}, "short": {"short", "short", "short", true}}

func (o *pairStyle) parts() pairParts { return pairParts{o.How, o.Len, o.Place, o.Note} }

func (o *pairStyle) setParts(p pairParts) {
	o.How, o.Len, o.Place, o.Note = p.How, p.Len, p.Place, p.Note
}

// preset: which of the three the options are now.
func (o *pairOpts) preset() string {
	for id, p := range pairPresets {
		if o.parts() == p {
			return id
		}
	}
	return "own"
}

func pairOptsStd() pairOpts {
	return pairOpts{Write: "both", Mark: true, pairStyle: pairStyle{How: "full", Len: "full", Place: "full", Note: true, Artist: "needed", Long: "change"}}
}

func oneOf(v *string, std string, ok ...string) {
	if !slices.Contains(ok, *v) {
		*v = std
	}
}

func (o *pairOpts) tidy() {
	oneOf(&o.Write, "both", "both", "1", "2")
	o.pairStyle.tidy()
	if o.preset() == "own" {
		p := o.parts()
		o.Mine = &p
	}
}

func (o *pairStyle) tidy() {
	for _, p := range []*string{&o.How, &o.Len, &o.Place} {
		oneOf(p, "full", "off", "short", "full")
	}
	oneOf(&o.Artist, "needed", "off", "needed", "always")
	oneOf(&o.Long, "change", "full", "first", "change", "choose")
}

// pairSong is a song that is in a pair: how to find it again, and what was written in its comment.
type pairSong struct {
	ID     int64        `json:"id"`   // Engine's number on this stick
	Path   string       `json:"path"` // its file on the stick
	Title  string       `json:"title"`
	Artist string       `json:"artist"`
	Len    int64        `json:"len,omitempty"` // seconds
	Text   string       `json:"text,omitempty"`
	Gap    string       `json:"gap,omitempty"`  // what stood in the comment where Text is now
	In     []int        `json:"in,omitempty"`   // the pairs in Text
	To     string       `json:"to,omitempty"`   // the text being written, until it is known to be saved
	Todo   bool         `json:"todo,omitempty"` // the comment still has to follow the pairs
	Drop   []*songPair  `json:"drop,omitempty"` // removed pairs whose text in the comment was the DJ's: it goes with the next save
	force  bool         // rewrite pair text that was changed by hand
	over   map[int]bool // only the text of these pairs
}

type songPair struct {
	N     int     `json:"n"`
	A     int     `json:"a"`
	B     int     `json:"b"`
	Dir   int     `json:"dir"` // 1: a into b, 2: b into a, 0: both ways
	How   string  `json:"how,omitempty"`
	Len   string  `json:"len,omitempty"`
	WA    bool    `json:"wa"`             // write in a's comment
	WB    bool    `json:"wb"`             //
	ArtA  *string `json:"artA,omitempty"` // a's artist as chosen for b's comment ("": none); nil: the options decide
	ArtB  *string `json:"artB,omitempty"`
	LA    string  `json:"la,omitempty"` // the place in a (leave at, or start at when b goes into a)
	LB    string  `json:"lb,omitempty"`
	NA    string  `json:"na,omitempty"` // own note for a's comment
	NB    string  `json:"nb,omitempty"`
	TA    string  `json:"ta,omitempty"` // the DJ's own text in a's comment, instead of the usual one
	TB    string  `json:"tb,omitempty"`
	HA    bool    `json:"ha,omitempty"` // told in a's comment in the DJ's own words (Detect): left alone until the pair changes
	HB    bool    `json:"hb,omitempty"`
	Style int     `json:"style"`
	At    int64   `json:"at"` // when it was saved (unix)
}

type pairFile struct {
	TrackTags int               `json:"trackTags"`
	Saved     string            `json:"saved,omitempty"`
	Next      int               `json:"next"`
	NextSong  int               `json:"nextSong"`
	Opts      pairOpts          `json:"opts"`
	Ways      []pairWay         `json:"ways"`
	Styles    []pairStyle       `json:"styles"`
	Songs     map[int]*pairSong `json:"songs"`
	Pairs     []*songPair       `json:"pairs"`
}

// pairStep: how a pair was before the last change (nil: it didn't exist).
type pairStep struct {
	n      int
	before *songPair
	group  int // steps with the same number (not 0) are undone together
}

// pairStore is one stick's pairs in memory. All of it is used with state.pairMu held.
type pairStore struct {
	drive  string
	f      pairFile
	stamp  string // the file as last read or written ("" none)
	bak    bool   // the file as found was copied to the backup
	dirty  map[int]bool
	last   int // the pair changed last: the first to be left out when a comment is full
	group  int // pairStep.group used last
	det    *pairDetect
	failed map[int]bool // comments that couldn't be written in this round of pairFlushSome
	undo   []pairStep
	timer  *time.Timer
	err    string // what went wrong when writing in the background
}

func (st *pairStore) dir() string { return path.Join(mediaRoot(), st.drive) }

// ---- the file ----

func pairStampOf(drive string) string {
	fi, err := os.Stat(stickPath(drive, pairName))
	if err != nil {
		return ""
	}
	return fileStamp(fi)
}

func pairRead(p string) (f pairFile, err error) {
	h, err := os.Open(p)
	if err != nil {
		return f, err
	}
	defer h.Close()
	b, err := io.ReadAll(io.LimitReader(h, pairMaxBytes+1))
	if err != nil {
		return f, err
	}
	if len(b) > pairMaxBytes {
		return f, errors.New("the file is too big")
	}
	f.Opts = pairOptsStd()
	if err := json.Unmarshal(b, &f); err != nil {
		return f, fmt.Errorf("it isn't valid JSON (%v)", err)
	}
	if f.TrackTags < 1 {
		return f, errors.New(`it has no "trackTags" mark`)
	}
	if f.TrackTags > pairFormat {
		return f, errors.New("it was made by a newer version of Track Tags")
	}
	f.tidy()
	return f, nil
}

// tidy makes a file read from a stick safe to use: no pair without its two songs, no number twice.
func (f *pairFile) tidy() {
	f.Opts.tidy()
	if f.Songs == nil {
		f.Songs = map[int]*pairSong{}
	}
	for id, s := range f.Songs {
		if s == nil {
			delete(f.Songs, id)
			continue
		}
		f.NextSong = max(f.NextSong, id+1)
	}
	for i := range f.Styles {
		f.Styles[i].tidy()
	}
	seen := map[int]bool{}
	f.Pairs = slices.DeleteFunc(f.Pairs, func(p *songPair) bool {
		if p == nil || p.N < 1 || seen[p.N] || p.A == p.B || f.Songs[p.A] == nil || f.Songs[p.B] == nil {
			return true
		}
		seen[p.N] = true
		if p.Dir < 0 || p.Dir > 2 {
			p.Dir = 1
		}
		if p.Style < 0 || p.Style >= len(f.Styles) {
			p.Style = f.style()
		}
		f.Next = max(f.Next, p.N+1)
		return false
	})
	f.Next, f.NextSong = max(f.Next, 1), max(f.NextSong, 1)
	f.Ways = tidyWays(f.Ways)
}

// tidyWays: the built-in ways as this version has them, switched as in; then the DJ's own.
func tidyWays(in []pairWay) []pairWay {
	out := slices.Clone(pairWays)
	for i := range out {
		for _, w := range in {
			if w.ID == out[i].ID && !w.Own {
				out[i].On = w.On
			}
		}
	}
	for _, w := range in {
		if !w.Own || w.ID == "" || w.Name == "" || slices.ContainsFunc(out, func(o pairWay) bool { return o.ID == w.ID }) {
			continue
		}
		if w.Icon = cleanIcon(w.Icon); !hexColor.MatchString(w.Color) {
			w.Color = "#ffffff"
		}
		out = append(out, w)
	}
	return out
}

func (f *pairFile) way(id string) *pairWay {
	for i := range f.Ways {
		if f.Ways[i].ID == id {
			return &f.Ways[i]
		}
	}
	return nil
}

func (f *pairFile) pair(n int) *songPair {
	for _, p := range f.Pairs {
		if p.N == n {
			return p
		}
	}
	return nil
}

func (f *pairFile) between(a, b int) *songPair {
	for _, p := range f.Pairs {
		if (p.A == a && p.B == b) || (p.A == b && p.B == a) {
			return p
		}
	}
	return nil
}

// style is the number of the style the options say now.
func (f *pairFile) style() int { return f.styleOf(f.Opts.pairStyle) }

func (f *pairFile) styleOf(y pairStyle) int {
	for i, s := range f.Styles {
		if s.parts() == y.parts() && s.Artist == y.Artist && s.Long == y.Long && maps.Equal(s.Words, y.Words) {
			return i
		}
	}
	y.Words = maps.Clone(y.Words)
	f.Styles = append(f.Styles, y)
	return len(f.Styles) - 1
}

// pairDeckFile: the options and ways used last on this deck, for a stick without pairs.
func (s *state) pairDeckFile() (f pairFile) {
	f.Opts = pairOptsStd()
	if b, err := os.ReadFile(filepath.Join(s.dir, pairName)); err == nil {
		var d pairFile
		d.Opts = pairOptsStd()
		if json.Unmarshal(b, &d) == nil {
			f.Opts, f.Ways = d.Opts, d.Ways
		}
	}
	f.Ways = slices.DeleteFunc(f.Ways, func(w pairWay) bool { return w.Gone })
	f.tidy()
	return f
}

// pairStoreOf: a stick's pairs, read again when the file was changed elsewhere. Without a file: none yet.
func (s *state) pairStoreOf(drive string) (*pairStore, error) {
	if !validDrive(drive) {
		return nil, errors.New("no stick")
	}
	st := s.pairSt[drive]
	stamp := pairStampOf(drive)
	if st != nil && (len(st.dirty) > 0 || st.stamp == stamp) {
		return st, nil
	}
	n := &pairStore{drive: drive, stamp: stamp, dirty: map[int]bool{}}
	if stamp == "" {
		n.f = s.pairDeckFile()
	} else {
		f, err := pairRead(stickPath(drive, pairName))
		if err != nil {
			return nil, fmt.Errorf("the pairs file on %s can't be used: %v. The one before it is %s, in the same folder", drive, err, pairBakName)
		}
		n.f = f
	}
	if s.pairSt == nil {
		s.pairSt = map[string]*pairStore{}
	}
	s.pairSt[drive] = n
	for id, r := range n.f.Songs { // the deck was switched off before a comment was written
		if r.Todo {
			n.dirty[id] = true
		}
	}
	if len(n.dirty) > 0 {
		s.pairLater(n, pairWait)
	}
	return n, nil
}

func (s *state) pairWritable(drive string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.sticks[drive] == nil:
		return fmt.Errorf("the stick %s isn't plugged in", drive)
	case s.rbOnlyLocked(drive):
		return fmt.Errorf("%s shows rekordbox colours, so nothing is written to it. Choose something else for it (Track Tags in the Control Center, More, rekordbox options) to save pairs on this stick", drive)
	case driveReadOnly(filepath.Join(mediaRoot(), drive)):
		return readOnlyErr(drive)
	}
	return nil
}

func (s *state) pairWrite(st *pairStore) error {
	if err := s.pairWritable(st.drive); err != nil {
		return err
	}
	dir := filepath.Join(st.dir(), stickDir)
	wrap := func(err error) error {
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "read-only file system") {
			return readOnlyErr(st.drive)
		}
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return wrap(err)
	}
	cur := filepath.Join(dir, pairName)
	if !st.bak {
		if old, err := os.ReadFile(cur); err == nil {
			if err := writeFileSafe(filepath.Join(dir, pairBakName), old); err != nil {
				return wrap(err)
			}
		}
		st.bak = true
	}
	st.f.TrackTags, st.f.Saved = pairFormat, time.Now().UTC().Format(time.RFC3339)
	for id := range st.f.Songs {
		is := func(p *songPair) bool { return p.A == id || p.B == id }
		used := slices.ContainsFunc(st.f.Pairs, is)
		for _, o := range st.f.Songs {
			used = used || slices.ContainsFunc(o.Drop, is)
		}
		if r := st.f.Songs[id]; !used && !st.dirty[id] && r.Text == "" && !slices.ContainsFunc(st.undo, func(u pairStep) bool { return u.before != nil && (u.before.A == id || u.before.B == id) }) {
			delete(st.f.Songs, id)
		} else {
			r.Todo = st.dirty[id]
		}
	}
	b, err := json.MarshalIndent(st.f, "", " ")
	if err != nil {
		return err
	}
	if err := writeFileSafe(cur, append(b, '\n')); err != nil {
		return wrap(err)
	}
	st.stamp = pairStampOf(st.drive)
	return nil
}

// ---- finding songs ----

// pairFindSong: a saved song in the stick's library now: its number if the file or the names agree, else its file, else the
// one track with its artist, title and length.
func pairFindSong(lib *idxLibrary, r *pairSong) (int64, idxTrack, bool) {
	if t, ok := lib.info[r.ID]; ok && (strings.EqualFold(t.relPath, r.Path) || (r.Title != "" && t.title == r.Title && t.artist == r.Artist)) {
		return r.ID, t, true
	}
	ids := lib.byExact[r.Path]
	if len(ids) == 0 {
		ids = lib.byPath[strings.ToLower(r.Path)]
	}
	if len(ids) == 1 {
		return ids[0], lib.info[ids[0]], true
	}
	if r.Title == "" {
		return 0, idxTrack{}, false
	}
	key := r.Title + "\x00" + r.Artist + "\x00" + strconv.FormatInt(r.Len, 10)
	id, known := lib.found[key]
	if !known {
		n := 0
		for i, t := range lib.info {
			if t.length == r.Len && t.title == r.Title && t.artist == r.Artist {
				id = i
				n++
			}
		}
		if n != 1 {
			id = 0
		}
		if lib.found == nil {
			lib.found = map[string]int64{}
		}
		lib.found[key] = id
	}
	return id, lib.info[id], id != 0
}

// pairSameTitle: how many songs on the stick are called name (as written in comments).
func pairSameTitle(lib *idxLibrary, name string) int {
	name = strings.ToLower(name)
	if n, ok := lib.titleN[name]; ok {
		return n
	}
	long := "" // only titles that have the name's longest word are looked at closely
	for _, w := range strings.FieldsFunc(name, func(r rune) bool { return !isWordRune(r) }) {
		if len(w) > len(long) {
			long = w
		}
	}
	n := 0
	for _, t := range lib.info {
		from := t.title
		if strings.TrimSpace(from) == "" {
			from = t.relPath
		}
		if strings.Contains(strings.ToLower(from), long) && strings.ToLower(pairTitle(t.title, t.relPath)) == name {
			n++
		}
	}
	if lib.titleN == nil {
		lib.titleN = map[string]int{}
	}
	lib.titleN[name] = n
	return n
}

// ---- what a song's comment says ----

// pairRules: every group's tags, to find where a comment's tags end.
func (s *state) pairRules(drive string) []colourRule {
	s.mu.Lock()
	c := s.cfgForDriveLocked(drive)
	s.mu.Unlock()
	var out []colourRule
	for k := 0; k < c.setCount(); k++ {
		out = append(out, compileRules(c.setView(k))...)
	}
	return out
}

func (y pairStyle) word(key string, short bool) string {
	std := key
	if short {
		if w := y.Words["s:"+key]; w != "" {
			return w
		}
	}
	if w := y.Words[key]; w != "" {
		return w
	}
	return std
}

func (f *pairFile) wayWord(y pairStyle, id string, short bool) string {
	w := f.way(id)
	if w == nil {
		return pairPlain(id)
	}
	key, std := "way:"+id, w.Name
	if short {
		key, std = "s:"+key, w.Short
	}
	if t := y.Words[key]; t != "" {
		return t
	}
	return pairPlain(std)
}

// side is a pair seen from one of its songs.
type pairSide struct {
	other               int
	write, owr          bool    // written in this song's / the other's comment
	rel                 string  // into, from, with
	art                 *string // the other song's artist, as chosen for this comment
	place, place2, note string
	own                 string // the DJ's own text for this comment
	hand                bool   // the comment tells it in the DJ's words
}

func (p *songPair) side(id int) pairSide {
	d := pairSide{other: p.B, write: p.WA, owr: p.WB, art: p.ArtB, place: p.LA, place2: p.LB, note: p.NA, own: p.TA, hand: p.HA, rel: "into"}
	from := 2
	if id == p.B {
		d = pairSide{other: p.A, write: p.WB, owr: p.WA, art: p.ArtA, place: p.LB, place2: p.LA, note: p.NB, own: p.TB, hand: p.HB, rel: "into"}
		from = 1
	}
	if p.Dir == 0 {
		d.rel = "with"
	} else if p.Dir == from {
		d.rel = "from"
	}
	return d
}

// hand: whether the pair is told in song id's comment in the DJ's own words.
func (p *songPair) hand(id int) *bool {
	if id == p.B {
		return &p.HB
	}
	return &p.HA
}

// pairNames: how a comment names the other song, best form first.
func pairNames(lib *idxLibrary, t idxTrack, art *string, y pairStyle) []string {
	name := pairTitle(t.title, t.relPath)
	with := func(a string) string {
		if a == "" {
			return name
		}
		return name + " - " + a
	}
	full := artFull(t.artist)
	if art != nil {
		if a := artClean(*art); a != "" && a == full && artLong(t.artist) {
			return []string{with(a), with(artFirst(t.artist))}
		} else {
			return []string{with(a)}
		}
	}
	if y.Artist == "off" || full == "" || (y.Artist == "needed" && pairSameTitle(lib, name) < 2) {
		return []string{name}
	}
	if !artLong(t.artist) {
		return []string{with(full)}
	}
	switch y.Long {
	case "full":
		return []string{with(full), with(artFirst(t.artist))}
	case "choose":
		return []string{name}
	}
	return []string{with(artFirst(t.artist))}
}

func (f *pairFile) detail(p *songPair, d pairSide, y pairStyle) string {
	var out []string
	add := func(s string) {
		if s != "" {
			out = append(out, s)
		}
	}
	if p.How != "" && y.How != "off" {
		add(f.wayWord(y, p.How, y.How == "short"))
	}
	if y.Len != "off" {
		add(pairShorter(p.Len, y.Len == "short"))
	}
	if y.Place != "off" && d.rel != "with" {
		add(pairPlace(y, d.place, d.rel == "into"))
		if !d.owr { // the other comment stays as it is, so this one tells both places
			add(pairPlace(y, d.place2, d.rel != "into"))
		}
	}
	if y.Note {
		add(d.note)
	}
	return strings.Join(out, ", ")
}

func pairPlace(y pairStyle, at string, leave bool) string {
	if at == "" {
		return ""
	}
	short := y.Place == "short"
	switch {
	case leave && short:
		return "out " + pairShorter(at, true)
	case leave:
		return "leave at " + at
	case short:
		return "in " + pairShorter(at, true)
	}
	return "start at " + at
}

// pairShorter: "16 bars" is "16b" in short, "30 sec" "30s".
func pairShorter(s string, short bool) string {
	if n, unit, ok := strings.Cut(s, " "); short && ok {
		if _, err := strconv.Atoi(n); err == nil {
			switch unit {
			case "bar loop":
				return n + "b loop"
			case "bars", "bar":
				return n + "b"
			case "sec":
				return n + "s"
			}
		}
	}
	return s
}

// pairShown is what a song's comment becomes.
type pairShown struct {
	cur, out string
	text     string // the pair text in out
	gap      string
	in       []int
	at       map[int]pairSpan // where each pair stands in out
	full     map[int]bool     // pairs that don't fit
	less     map[int]bool     // pairs with the first artist only, because all of them don't fit
	changed  bool             // the pair text was changed by hand: nothing is written
	kept     map[int]bool     // pairs in the DJ's own words, that stay
}

func (st *pairStore) pairsOf(id int) []*songPair {
	var out []*songPair
	for _, p := range st.f.Pairs {
		if p.A == id || p.B == id {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b *songPair) int {
		rank := func(p *songPair) int { return slices.Index([]string{"into", "from", "with"}, p.side(id).rel) }
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return a.N - b.N
	})
	return out
}

// show works out what song id's comment (now cur) becomes. Pairs that are in it already come first when it gets full.
func (st *pairStore) show(lib *idxLibrary, id int, cur string, rules []colourRule) pairShown {
	r := st.f.Songs[id]
	v := pairShown{cur: cur, out: cur, at: map[int]pairSpan{}, full: map[int]bool{}, less: map[int]bool{}, gap: r.Gap}
	l := st.look(lib, id, cur)
	same := l.have && len(l.cut) == 0 // the text only changes where it stands
	put := func(text string) (string, string) {
		switch {
		case same && text != "":
			return cur[:l.old.s] + text + cur[l.old.e:], r.Gap
		case same:
			return l.base, ""
		}
		return pairInsert(l.base, text, rules)
	}
	build := func() (items []pairItem) {
		pairs := st.pairsOf(id)
		order := map[int]pairItem{}
		add := func(p *songPair) {
			d := p.side(id)
			o := st.f.Songs[d.other]
			_, t, ok := pairFindSong(lib, o)
			if !ok {
				t = idxTrack{title: o.Title, artist: o.Artist, relPath: o.Path}
			}
			y := st.f.Styles[p.Style]
			it := pairItem{n: p.N, word: y.word(d.rel, y.How == "short"), names: pairNames(lib, t, d.art, y), detail: st.f.detail(p, d, y)}
			if d.own != "" {
				it.own, it.names = d.own, []string{""}
			}
			for i := range it.names {
				try := it
				try.names = it.names[i:]
				order[p.N] = try
				var all []pairItem
				for _, q := range pairs {
					if x, ok := order[q.N]; ok {
						all = append(all, x)
					}
				}
				text, _ := pairBlock(all)
				if out, _ := put(text); utf8.RuneCountInString(out) <= pairMax {
					v.less[p.N] = i > 0
					return
				}
			}
			delete(order, p.N)
			v.full[p.N] = true
		}
		first := func(p *songPair) int {
			switch in := slices.Contains(r.In, p.N); {
			case in && p.N == st.last:
				return 1
			case in:
				return 0
			}
			return 2
		}
		byRank := slices.Clone(pairs)
		slices.SortStableFunc(byRank, func(a, b *songPair) int { return first(a) - first(b) })
		for _, p := range byRank {
			if p.side(id).write && !l.kept[p.N] {
				add(p)
			}
		}
		for _, p := range pairs {
			if x, ok := order[p.N]; ok {
				items = append(items, x)
			}
		}
		return items
	}
	if l.ask {
		if text, _ := pairBlock(build()); !l.have && text != "" { // perhaps what stands there is what would be written
			if sp, ok := pairFind(cur, text); ok {
				l.old, same, l.ask = sp, true, false
			}
		}
		if l.ask {
			v.changed = true
			return v
		}
		v.full, v.less = map[int]bool{}, map[int]bool{}
	}
	items := build()
	text, at := pairBlock(items)
	v.text = text
	v.out, v.gap = put(text)
	sp := pairSpan{}
	if text != "" {
		sp, _ = pairFind(v.out, text)
	}
	for _, it := range items {
		v.in = append(v.in, it.n)
		a := at[it.n]
		v.at[it.n] = pairSpan{sp.s + a.s, sp.s + a.e}
	}
	for _, h := range l.hits {
		if t := cur2(l.uncut, h.part); l.kept[h.n] && v.at[h.n] == (pairSpan{}) {
			if i := strings.Index(v.out, t); i >= 0 {
				v.at[h.n] = pairSpan{i, i + len(t)}
			}
		}
	}
	v.kept = l.kept
	return v
}

func cur2(c string, sp pairSpan) string { return c[sp.s:sp.e] }

// pairLooked is a comment taken apart: the text that was written here, and the pairs it tells besides that.
type pairLooked struct {
	old   pairSpan // the text written here last time
	have  bool
	uncut string       // the comment without it
	base  string       // ... and without what goes away or is written anew
	hits  []pairHit    // the pairs in uncut
	kept  map[int]bool // pairs told in the DJ's own words, that stay like that
	cut   []pairSpan   // the parts of uncut that go
	ask   bool         // a pair's text was changed by hand: the DJ has to say which to keep
}

func (st *pairStore) look(lib *idxLibrary, id int, cur string) pairLooked {
	r := st.f.Songs[id]
	l := pairLooked{uncut: cur, kept: map[int]bool{}}
	if l.old, l.have = pairFind(cur, r.Text); !l.have {
		l.old, l.have = pairFind(cur, r.To)
	}
	if l.have {
		l.uncut = pairCut(cur, l.old, r.Gap)
	}
	l.hits = st.mentions(lib, id, l.uncut)
	stays := func(h pairHit) bool { // left as it is, unless something else in the same part goes
		p := st.f.pair(h.n)
		return p != nil && !r.over[h.n] && (p.side(id).hand || !p.side(id).write)
	}
	for _, h := range l.hits {
		if stays(h) || slices.Contains(l.cut, h.part) {
			continue
		}
		l.cut = append(l.cut, h.part)
	}
	for _, h := range l.hits {
		if !slices.Contains(l.cut, h.part) {
			l.kept[h.n] = true
			continue
		}
		l.ask = l.ask || !r.force && !r.over[h.n] && !stays(h) && st.f.pair(h.n) != nil
	}
	l.base = l.uncut
	for i := len(l.cut) - 1; i >= 0; i-- {
		l.base = pairCut(l.base, l.cut[i], ", ")
	}
	return l
}

// ---- reading pairs back ----

// pairHit is a pair found in a comment: its direction, whose it is, and the part of the comment it stands in.
type pairHit struct {
	rel    string
	word   string // the word it was told with, lower case
	n      int
	detail string
	part   pairSpan
}

// pairAlso: other ways DJs write it.
var pairAlso = map[string]string{
	"mww": "with", "mixes well with": "with", "mixes with": "with", "mix with": "with", "goes well with": "with", "works with": "with", "works well with": "with",
	"mixes well into": "into", "mixes into": "into", "mix into": "into", "goes into": "into", "goes well into": "into",
	"mixes well from": "from", "comes from": "from", "mix from": "from",
}

// wordRels: every direction a word stands for (a DJ may use one word for more than one).
func (st *pairStore) wordRels(word string) (out []string) {
	for _, rel := range []string{"with", "into", "from"} {
		for _, y := range append(slices.Clone(st.f.Styles), st.f.Opts.pairStyle, pairStyle{}) {
			if strings.EqualFold(y.word(rel, false), word) || strings.EqualFold(y.word(rel, true), word) {
				out = append(out, rel)
				break
			}
		}
	}
	if a := pairAlso[word]; a != "" && !slices.Contains(out, a) {
		out = append(out, a)
	}
	return out
}

// words: the words for the directions that are looked for, lower case.
func (st *pairStore) words() map[string]string {
	m := map[string]string{}
	for w, rel := range pairAlso {
		m[w] = rel
	}
	for _, y := range append(slices.Clone(st.f.Styles), st.f.Opts.pairStyle, pairStyle{}) {
		for _, rel := range []string{"with", "from", "into"} {
			m[strings.ToLower(y.word(rel, false))] = rel
			m[strings.ToLower(y.word(rel, true))] = rel
		}
	}
	for w, rel := range maps.Clone(m) { // "MWW: Copper Sky"
		m[w+":"] = rel
	}
	return m
}

// mentions: song id's own pairs as cur tells them, also when their text was changed by hand.
func (st *pairStore) mentions(lib *idxLibrary, id int, cur string) []pairHit {
	names := map[string][]int{} // a name in a comment -> the pairs it can be
	name := func(p *songPair, title string, artists ...string) {
		if title = strings.ToLower(strings.TrimSpace(title)); title == "" {
			return
		}
		for _, a := range append(artists, "") {
			k := title
			if a = strings.ToLower(a); a != "" {
				k += " - " + a
			}
			if !slices.Contains(names[k], p.N) {
				names[k] = append(names[k], p.N)
			}
		}
	}
	pairs := append(st.pairsOf(id), st.f.Songs[id].Drop...)
	pairOf := func(n int) *songPair {
		return pairs[slices.IndexFunc(pairs, func(p *songPair) bool { return p.N == n })]
	}
	for _, p := range pairs {
		d := p.side(id)
		o := st.f.Songs[d.other]
		if o == nil {
			continue
		}
		own := ""
		if d.art != nil {
			own = *d.art
		}
		name(p, pairTitle(o.Title, o.Path), artFull(o.Artist), artFirst(o.Artist), own)
		name(p, o.Title) // written by hand with its brackets
		if _, t, ok := pairFindSong(lib, o); ok {
			name(p, pairTitle(t.title, t.relPath), artFull(t.artist), artFirst(t.artist), own)
			name(p, t.title)
		}
	}
	if len(names) == 0 {
		return nil
	}
	keys := []string{}
	for k := range names {
		keys = append(keys, k)
	}
	hits := pairParse(cur, st.words(), func(s string) (int, int, bool) {
		low := strings.ToLower(s)
		best, at := 0, 0
		for i, k := range keys {
			if len(k) > best && len(low) == len(s) && strings.HasPrefix(low, k) && pairNameEnd(s[len(k):]) {
				best, at = len(k), i
			}
		}
		if best > 0 && strings.HasPrefix(s[best:], " - ") { // an artist that was changed by hand
			end := len(s)
			for _, stop := range []string{": ", " / "} {
				if i := strings.Index(s[best:], stop); i >= 0 {
					end = min(end, best+i)
				}
			}
			best = end
		}
		return best, at, best > 0
	})
	// Songs with the same name: the pair with the same direction, else the first that isn't found yet.
	used := map[int]bool{}
	for i := range hits {
		can := names[keys[hits[i].n]]
		n := can[0]
		for _, want := range []bool{true, false} {
			if j := slices.IndexFunc(can, func(n int) bool {
				return !used[n] && (!want || slices.Contains(st.wordRels(hits[i].word), pairOf(n).side(id).rel))
			}); j >= 0 {
				n = can[j]
				break
			}
		}
		used[n], hits[i].n = true, n
		if rel := pairOf(n).side(id).rel; slices.Contains(st.wordRels(hits[i].word), rel) {
			hits[i].rel = rel // the same word for two directions: the saved one
		}
	}
	return hits
}

// pairNameEnd: whether a name can end here.
func pairNameEnd(rest string) bool {
	return strings.TrimSpace(rest) == "" || strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, " / ") || strings.HasPrefix(rest, ",") || strings.HasPrefix(rest, " - ") || strings.HasPrefix(rest, " /*")
}

// pairParse finds the pairs a comment tells: a word (into, ...) at the start of the comment or after a separator, right
// before the name of a song (hit: how long it is, and its number). After " / " comes another song with the same word.
func pairParse(cur string, words map[string]string, hit func(string) (int, int, bool)) []pairHit {
	mask := cur
	if b := tagBlocks([]rune(cur)); len(b) > 0 { // up to the My Tags
		mask = string([]rune(cur)[:b[0].s])
	}
	var out []pairHit
	for s := 0; s <= len(mask); {
		e := len(mask)
		if i := strings.IndexAny(mask[s:], ";|\n"); i >= 0 {
			e = s + i
		}
		for i := s; i < e; i++ { // ", #tag": the tag isn't part of the pair before it
			if mask[i] != ',' {
				continue
			}
			if t := strings.TrimLeft(mask[i+1:e], " "); t != "" && strings.ContainsAny(t[:1], tagSymbols+"[(") && tagLen([]rune(t)) > 0 {
				e = i
			}
		}
		seg := mask[s:e]
		for i := 0; i < len(seg); {
			for i < len(seg) && (seg[i] == ' ' || seg[i] == ',') {
				i++
			}
			rel, word, at := "", "", 0
			for w, r := range words {
				if len(seg)-i > len(w)+1 && strings.EqualFold(seg[i:i+len(w)], w) && seg[i+len(w)] == ' ' && len(w)+1 > at {
					rel, word, at = r, strings.TrimSuffix(w, ":"), len(w)+1
				}
			}
			if rel != "" {
				if n, k, ok := hit(seg[i+at:]); ok {
					part := pairSpan{s + i, s + len(strings.TrimRight(seg, " "))}
					rest := seg[i+at:]
					for ok {
						tail := rest[n:]
						next, nk, more := 0, 0, false
						end := len(tail)
						for q := 0; q < len(tail); q++ {
							if strings.HasPrefix(tail[q:], " / ") {
								if nn, kk, y := hit(tail[q+3:]); y {
									end, next, nk, more = q, nn, kk, true
									break
								}
							}
						}
						det := strings.TrimSpace(strings.TrimLeft(tail[:end], ":, "))
						out = append(out, pairHit{rel, word, k, det, part})
						if more {
							rest = tail[end+3:]
						}
						n, k, ok = next, nk, more
					}
					break
				}
			}
			j := strings.Index(seg[i:], ", ")
			if j < 0 {
				break
			}
			i += j + 2
		}
		s = e + 1
	}
	return out
}

// readDetail reads the details of a pair in a comment: way to mix, length, places, and what is left as a note.
func (f *pairFile) readDetail(det string) (how, length, leave, start, note string) {
	var rest []string
	for _, s := range strings.Split(det, ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		low := strings.ToLower(s)
		if how == "" {
			for _, w := range f.Ways {
				for _, y := range append(slices.Clone(f.Styles), f.Opts.pairStyle, pairStyle{}) {
					if low == strings.ToLower(f.wayWord(y, w.ID, false)) || low == strings.ToLower(f.wayWord(y, w.ID, true)) {
						how = w.ID
					}
				}
			}
			if how != "" {
				continue
			}
		}
		if l := pairReadLen(low); length == "" && l != "" {
			length = l
			continue
		}
		got := false
		for _, p := range []struct {
			pre string
			to  *string
		}{{"leave at ", &leave}, {"out ", &leave}, {"start at ", &start}, {"in ", &start}} {
			if strings.HasPrefix(low, p.pre) && *p.to == "" && !got {
				*p.to, got = strings.TrimSpace(s[len(p.pre):]), true
			}
		}
		if !got {
			rest = append(rest, s)
		}
	}
	return how, length, leave, start, strings.Join(rest, ", ")
}

func pairReadLen(low string) string {
	i := 0
	for i < len(low) && low[i] >= '0' && low[i] <= '9' {
		i++
	}
	if i == 0 {
		return ""
	}
	switch strings.TrimSpace(strings.TrimLeft(low[i:], " -")) {
	case "b loop", "bar loop":
		return low[:i] + " bar loop"
	}
	switch strings.TrimSpace(low[i:]) {
	case "b", "bar", "bars":
		return low[:i] + " bars"
	case "s", "sec", "secs", "seconds":
		return low[:i] + " sec"
	}
	return ""
}

// ---- writing the comments ----

// pairQueue: the comments that wait in EngineX's queue on a stick, by the track's number.
func pairQueue(drive string) map[int64]string {
	out := map[int64]string{}
	if q, _, err := pendingRead(filepath.Join(mediaRoot(), drive, "Engine Library", "Database2", pendingFileName)); err == nil {
		for _, e := range q.TrackMetadata {
			out[e.TrackID] = e.Comment
		}
	}
	return out
}

// pairComment: the comment a file has: the newest one queued by EngineX or saved here, else the library's.
func (s *state) pairComment(k string, id int64, t idxTrack) string {
	return s.pairCommentIn(pairQueue(driveOfPath(k)), k, id, t)
}

func (s *state) pairCommentIn(queue map[int64]string, k string, id int64, t idxTrack) string {
	c, queued := queue[id]
	if !queued {
		c = t.comment
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// What was saved here a moment ago is newer, until the queue has shown it: a queued comment that differs then was
	// changed after ours.
	if o, ok := s.overPath[k]; ok && time.Since(s.overAt[k]) < 2*time.Minute && (!queued || s.overPend[k] != "") {
		c = o
	}
	return c
}

func (s *state) pairLater(st *pairStore, d time.Duration) {
	if st.timer != nil {
		st.timer.Stop()
	}
	st.timer = time.AfterFunc(d, func() {
		s.pairMu.Lock()
		defer s.pairMu.Unlock()
		if s.pairSt[st.drive] == st {
			_ = s.pairFlushSome(st, pairBatch)
		}
	})
}

// pairBatch: how many comments are written in one go when many wait (all pairs with a word that changed, Detect), so the
// pages and the marks don't have to wait for all of them.
const pairBatch = 12

// pairFlush writes what changed: the file first (so no pair is lost when the stick is pulled), then the comments, then
// the file with what the comments say now. s.pairMu held.
func (s *state) pairFlush(st *pairStore) error { return s.pairFlushSome(st, 0) }

func (s *state) pairFlushSome(st *pairStore, most int) error {
	if st.timer != nil {
		st.timer.Stop()
		st.timer = nil
	}
	if len(st.dirty) == 0 {
		return nil
	}
	fail := func(err error) error {
		st.err = capFirst(err.Error())
		return err
	}
	rules := s.pairRules(st.drive)
	ids := []int{}
	if most == 0 {
		st.failed = nil
	}
	for id := range st.dirty {
		if !st.failed[id] {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	if p := st.f.pair(st.last); p != nil { // the pair on screen first
		slices.SortStableFunc(ids, func(a, b int) int { return b2i(b == p.A || b == p.B) - b2i(a == p.A || a == p.B) })
	}
	if most > 0 && len(ids) > most {
		ids = ids[:most]
	}
	for _, id := range ids { // what is about to be written, so it is known again after a power cut
		if r := st.f.Songs[id]; r != nil {
			if v, ok := s.pairShow(st, id, rules); ok && !v.changed {
				if r.To = v.text; r.Text == "" {
					r.Gap = v.gap
				}
			}
		}
	}
	if err := s.pairWrite(st); err != nil {
		return fail(err)
	}
	var errs []string
	for _, id := range ids {
		if err := s.pairFlushSong(st, id, rules); err != nil {
			errs = append(errs, err.Error())
			if st.failed == nil {
				st.failed = map[int]bool{}
			}
			st.failed[id] = true
		} else {
			delete(st.dirty, id)
		}
	}
	if len(st.failed) == 0 {
		st.err = ""
	}
	if err := s.pairWrite(st); err != nil {
		return fail(err)
	}
	if len(st.dirty) > len(st.failed) { // the rest, a moment later
		s.pairLater(st, 50*time.Millisecond)
	} else {
		st.failed = nil // tried again with the next change
	}
	if len(errs) > 0 {
		return fail(errors.New(errs[0]))
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// pairShow is what a song's comment becomes, for showing it (from an index that may be a moment old).
func (s *state) pairShow(st *pairStore, id int, rules []colourRule) (v pairShown, ok bool) {
	var t idxTrack
	var tid int64
	r := st.f.Songs[id]
	if r == nil || idxWith(st.dir(), false, func(lib *idxLibrary) { tid, t, ok = pairFindSong(lib, r) }) != nil || !ok {
		return v, false
	}
	cur := s.pairComment(path.Join(st.dir(), t.relPath), tid, t)
	ok = idxWith(st.dir(), false, func(lib *idxLibrary) { v = st.show(lib, id, cur, rules) }) == nil
	return v, ok
}

func (s *state) pairFlushSong(st *pairStore, id int, rules []colourRule) error {
	r := st.f.Songs[id]
	if r == nil {
		return nil
	}
	var file string
	if err := idxWith(st.dir(), true, func(lib *idxLibrary) {
		if tid, t, ok := pairFindSong(lib, r); ok {
			file = path.Join(st.dir(), t.relPath)
			r.ID, r.Path, r.Title, r.Artist, r.Len = tid, t.relPath, t.title, t.artist, t.length
		}
	}); err != nil {
		return err
	}
	if file == "" {
		return nil // not on this stick any more: nothing to write in
	}
	row := DeckRow{Path: file}
	s.colourMu.Lock()
	defer s.colourMu.Unlock()
	tg, err := resolveTarget(row, 0)
	if err != nil {
		return fmt.Errorf("the comment of %s wasn't changed: %v", r.Title, err)
	}
	// A comment saved here a moment ago that EngineX's queue file doesn't show yet is the newest one.
	cur := s.pairComment(file, tg.ID, idxTrack{comment: tg.Comment})
	var v pairShown
	if err := idxWith(st.dir(), false, func(lib *idxLibrary) { v = st.show(lib, id, cur, rules) }); err != nil {
		return err
	}
	if v.changed {
		return nil // asked on the pair's page
	}
	if v.out != cur {
		pending, err := saveToTarget(tg, row, v.out)
		if err != nil {
			return fmt.Errorf("the comment of %s wasn't changed: %v", r.Title, err)
		}
		pk := pendingKey(row, pending)
		s.mu.Lock()
		s.noteSavedLocked(row, fileKey(row), v.out, pk)
		s.mu.Unlock()
	}
	r.Text, r.Gap, r.In, r.To, r.force, r.over, r.Drop = v.text, v.gap, v.in, "", false, nil, nil
	for _, p := range st.pairsOf(id) {
		if p.side(id).hand && !v.kept[p.N] {
			*p.hand(id) = false
		}
	}
	return nil
}
