package main

// Colour settings on each USB stick (0.15.0).
//
//   - A stick (any drive folder under /media) can carry its own colours in
//     "<stick>/Track Tags/colours.json": the rules, colour sets and their look. The deck uses them
//     while that stick is plugged in; a stick without the file leaves the deck's own settings in use.
//   - One look is shown at a time: the stick picked in the editor, else the stick with a file that was
//     plugged in last. Tracks of other drives are coloured with that look too.
//   - The file is written only from the editor (never by a deck tap), safely: the old file is copied to
//     colours.bak.json first, the new one goes to a temporary file that is then renamed over it. The
//     editor's "Undo last stick save" swaps the two back.
//   - What the deck taps during a gig (sets hidden) is kept on the deck, per stick (live.json in
//     the mod's state folder), never written to the stick. The editor's "Save as this stick's default"
//     copies it into the file. A file changed elsewhere (another deck, a computer) drops the deck's
//     taps for that stick, so the file's own defaults show.
//   - The deck keeps its buttons on/off (chips, deck stripes, waiting marks), rekordbox
//     settings and a brightness for bright or dark rooms (Config.Bright).
//   - Never written: a stick mounted read-only (the message says to fix the stick; nothing is kept to
//     save later) and a stick whose rekordbox switch is on.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	stickDir      = "Track Tags"
	stickName     = "colours.json"
	stickBakName  = "colours.bak.json"
	stickFormat   = 1
	stickMaxBytes = 256 << 10
)

// stickLook is what a stick's colours.json holds. Pointers: a field left out of a hand-made file keeps
// the deck's value.
type stickLook struct {
	TrackTags       int         `json:"trackTags"` // file format; also marks the file as ours
	Saved           string      `json:"saved,omitempty"`
	Rules           []Rule      `json:"rules"`
	WholeWords      *bool       `json:"wholeWords,omitempty"`
	Tint            *float64    `json:"tint,omitempty"`
	Stripe          *int        `json:"stripe,omitempty"`
	TintBehind      *bool       `json:"tintBehind,omitempty"`
	Sets            []ColourSet `json:"sets,omitempty"`
	TintSet         int         `json:"tintSet"`
	Split           []float64   `json:"split,omitempty"`
	TintSplit       bool        `json:"tintSplit,omitempty"`
	StripeSplit     []float64   `json:"stripeSplit,omitempty"`
	TintOrder       []int       `json:"tintOrder,omitempty"`
	StripeOrder     []int       `json:"stripeOrder,omitempty"`
	TintDiag        bool        `json:"tintDiag,omitempty"`
	TintBack        bool        `json:"tintBack,omitempty"`
	TintTop         bool        `json:"tintTop,omitempty"`
	LineTop         bool        `json:"lineTop,omitempty"`
	BlankStart      float64     `json:"blankStart,omitempty"`
	BlankEnd        float64     `json:"blankEnd,omitempty"`
	BlankStartSlant bool        `json:"blankStartSlant,omitempty"`
	BlankEndSlant   bool        `json:"blankEndSlant,omitempty"`
	// The stick's defaults for what the deck can change live (the editor's "Save as this stick's default").
	Hidden   []int `json:"hidden,omitempty"`
	HideTint []int `json:"hideTint,omitempty"`
	HideLine []int `json:"hideLine,omitempty"`
}

// liveView: the deck's live taps for one stick (groups shown, groups left out of the tint / line).
type liveView struct {
	Hidden   []int `json:"hidden,omitempty"`
	HideTint []int `json:"hideTint,omitempty"`
	HideLine []int `json:"hideLine,omitempty"`
}

func (c Config) live() liveView {
	return liveView{Hidden: c.Hidden, HideTint: c.HideTint, HideLine: c.HideLine}
}

func (c *Config) setLive(l liveView) {
	c.Hidden, c.HideTint, c.HideLine = l.Hidden, l.HideTint, l.HideLine
}

func (l stickLook) live() liveView {
	return liveView{Hidden: l.Hidden, HideTint: l.HideTint, HideLine: l.HideLine}
}

func (l *stickLook) setLive(v liveView) {
	l.Hidden, l.HideTint, l.HideLine = v.Hidden, v.HideTint, v.HideLine
}

// trim keeps the live taps that still fit a look with n groups (lists sorted, nil when empty).
func (l liveView) trim(n int) liveView {
	keep := func(in []int) []int {
		var out []int
		for _, x := range in {
			if x >= 0 && x < n && !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
		slices.Sort(out)
		return out
	}
	o := liveView{Hidden: keep(l.Hidden), HideTint: keep(l.HideTint), HideLine: keep(l.HideLine)}
	return o
}

// remap moves the live taps to new group numbers (f: old -> new, -1 gone); trim tidies them afterwards.
func (l liveView) remap(f func(int) int) liveView {
	m := func(in []int) []int {
		var out []int
		for _, x := range in {
			if y := f(x); y >= 0 {
				out = append(out, y)
			}
		}
		slices.Sort(out)
		return out
	}
	o := liveView{Hidden: m(l.Hidden), HideTint: m(l.HideTint), HideLine: m(l.HideLine)}
	return o
}

func (l liveView) equal(o liveView) bool {
	return slices.Equal(l.Hidden, o.Hidden) && slices.Equal(l.HideTint, o.HideTint) && slices.Equal(l.HideLine, o.HideLine)
}

type stickState struct {
	Drive     string
	Has       bool   // a usable colours.json
	Err       string // a colours.json that can't be used, and why
	HasBak    bool
	FromBak   bool // 1.0.1: colours.json is damaged, look is the backup's (Err says why)
	look      stickLook
	mod       time.Time
	size      int64
	firstSeen time.Time // plug-in order
	ownMod    time.Time // the file's time after this helper last wrote it
}

func lookOf(c Config) stickLook {
	ww, tint, stripe := c.WholeWords, c.Tint, c.Stripe
	return stickLook{TrackTags: stickFormat, Rules: slices.Clone(c.Rules), WholeWords: &ww, Tint: &tint, Stripe: &stripe,
		TintBehind: ptr(onOr(c.TintBehind)), Sets: slices.Clone(c.Sets), TintSet: c.TintSet, Split: slices.Clone(c.Split),
		TintSplit: c.TintSplit, StripeSplit: slices.Clone(c.StripeSplit), TintDiag: c.TintDiag, TintBack: c.TintBack, TintTop: c.TintTop, LineTop: c.LineTop, TintOrder: slices.Clone(c.TintOrder), StripeOrder: slices.Clone(c.StripeOrder), BlankStart: c.BlankStart, BlankEnd: c.BlankEnd, BlankStartSlant: c.BlankStartSlant, BlankEndSlant: c.BlankEndSlant, Hidden: slices.Clone(c.Hidden), HideTint: slices.Clone(c.HideTint), HideLine: slices.Clone(c.HideLine)}
}

// withLook: base's deck settings with a stick's look, checked like any settings save.
func withLook(base Config, l stickLook) (Config, error) {
	c := base
	c.Rules = l.Rules
	if c.Rules == nil {
		c.Rules = []Rule{}
	}
	if l.WholeWords != nil {
		c.WholeWords = *l.WholeWords
	}
	if l.Tint != nil {
		c.Tint = *l.Tint
	}
	if l.Stripe != nil {
		c.Stripe = *l.Stripe
	}
	if l.TintBehind != nil {
		c.TintBehind = ptr(*l.TintBehind)
	}
	c.Sets, c.TintSet, c.Split, c.TintSplit = l.Sets, l.TintSet, l.Split, l.TintSplit
	c.StripeSplit, c.TintDiag, c.TintBack = l.StripeSplit, l.TintDiag, l.TintBack
	c.TintTop, c.LineTop = l.TintTop, l.LineTop
	c.TintOrder, c.StripeOrder = l.TintOrder, l.StripeOrder
	c.BlankStart, c.BlankEnd, c.BlankStartSlant, c.BlankEndSlant = l.BlankStart, l.BlankEnd, l.BlankStartSlant, l.BlankEndSlant
	c.setLive(l.live())
	return clean(c)
}

// deckPart: c's deck settings (buttons, rekordbox, brightness) with base's look.
func deckPart(c, base Config) (Config, error) { return withLook(c, lookOf(base)) }

func validDrive(d string) bool {
	return d != "" && len(d) <= 128 && !strings.ContainsAny(d, "/\\\x00") && d != "." && d != ".." && !strings.HasPrefix(d, ".")
}

func stickPath(drive, name string) string { return filepath.Join(mediaRoot(), drive, stickDir, name) }

// readStick reads and checks one stick's file.
func readStick(drive string) (stickLook, error) {
	var l stickLook
	f, err := os.Open(stickPath(drive, stickName))
	if err != nil {
		return l, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, stickMaxBytes+1))
	if err != nil {
		return l, err
	}
	return parseStick(b)
}

// parseStick checks what a stick's file holds.
func parseStick(b []byte) (stickLook, error) {
	var l stickLook
	if len(b) > stickMaxBytes {
		return l, errors.New("the file is too big")
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("it isn't valid JSON (%v)", err)
	}
	if l.TrackTags < 1 {
		return l, errors.New(`it has no "trackTags" mark`)
	}
	if _, err := withLook(defaults(), l); err != nil {
		return l, err
	}
	return l, nil
}

// refreshSticks looks for sticks and their colours files (at most every 1 s unless forced; 0.19.4, was 2 s). Files are
// read without holding s.mu. Changes to the shown look bump rev, so the deck picks them up.
func (s *state) refreshSticks(force bool) {
	s.mu.Lock()
	stale := force || time.Since(s.sticksAt) > time.Second
	s.mu.Unlock()
	if !stale {
		return
	}
	s.stMu.Lock()
	defer s.stMu.Unlock()
	s.mu.Lock()
	if !force && time.Since(s.sticksAt) <= time.Second {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	for !s.lookForSticks() {
	}
}

// lookForSticks is one look; false when the helper saved, swapped or removed a stick's file while it was going on. What
// it read may then be from before that, and would make the deck forget the save until the next look (0.26.1).
func (s *state) lookForSticks() bool {
	s.mu.Lock()
	wrote := s.stickWrites
	old := map[string]stickState{}
	for k, v := range s.sticks {
		old[k] = *v
	}
	s.mu.Unlock()

	now := time.Now()
	found := map[string]*stickState{}
	stamp := ""
	ents, _ := os.ReadDir(mediaRoot())
	for _, e := range ents {
		d := e.Name()
		if !validDrive(d) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(mediaRoot(), d)); err != nil || !fi.IsDir() {
			continue
		}
		ns := &stickState{Drive: d, firstSeen: now}
		o, had := old[d]
		if had {
			ns.firstSeen, ns.ownMod = o.firstSeen, o.ownMod
		}
		_, err := os.Stat(stickPath(d, stickBakName))
		ns.HasBak = err == nil
		fi, err := os.Stat(stickPath(d, stickName))
		if err == nil && fi.Mode().IsRegular() {
			ns.mod, ns.size = fi.ModTime(), fi.Size()
			if had && (o.Has || o.Err != "") && o.mod.Equal(ns.mod) && o.size == ns.size {
				ns.Has, ns.Err, ns.FromBak, ns.look = o.Has, o.Err, o.FromBak, o.look
			} else if l, err := readStick(d); err != nil {
				ns.Err = "The settings on " + d + " can't be used: " + err.Error()
				// A stick pulled at the wrong moment: the save before it is still there (1.0.1).
				if b, berr := readStickFile(stickPath(d, stickBakName)); berr == nil {
					ns.Has, ns.FromBak, ns.look = true, true, b
				}
			} else {
				ns.Has, ns.look = true, l
			}
		}
		found[d] = ns
		stamp += rbStampOf(d)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stickWrites != wrote {
		return false
	}
	liveChanged := false
	for d, ns := range found {
		o, had := old[d]
		// Changed elsewhere (not by this helper's last write): the file's own defaults show.
		if ns.Has && (!had || !o.mod.Equal(ns.mod) || o.size != ns.size) && !ns.mod.Equal(ns.ownMod) && had {
			if _, ok := s.live[d]; ok {
				delete(s.live, d)
				liveChanged = true
			}
		}
	}
	s.sticks, s.sticksAt = found, now
	if s.rbStamp != stamp {
		s.rbStamp = stamp
		s.rev++
	}
	if s.pick != "" && (found[s.pick] == nil || !found[s.pick].Has) {
		s.pick = ""
	}
	if liveChanged {
		s.saveLiveLocked()
	}
	if s.stickSigLocked() != s.stickSig {
		s.recomputeLocked()
	}
	return true
}

// activeLocked: the stick whose look the deck shows, or "" for the deck's own settings.
func (s *state) activeLocked() string {
	if st := s.sticks[s.pick]; s.pick != "" && st != nil && st.Has {
		return s.pick
	}
	best := ""
	for d, st := range s.sticks {
		if !st.Has {
			continue
		}
		if b := s.sticks[best]; best == "" || st.firstSeen.After(b.firstSeen) || (st.firstSeen.Equal(b.firstSeen) && d < best) {
			best = d
		}
	}
	return best
}

// recomputeLocked works out the settings the deck shows (s.cfg) from the deck's own (s.deck), the
// shown stick's look and the deck's live taps for it. Only a real change replaces s.cfg and bumps rev.
func (s *state) recomputeLocked() {
	act := s.activeLocked()
	eff := s.deck
	eff.Source = ""
	if act != "" {
		l := s.sticks[act].look
		if lv, ok := s.live[act]; ok {
			l.setLive(lv)
		}
		if c, err := withLook(s.deck, l); err == nil {
			eff, eff.Source = c, act
		} else {
			act = ""
		}
	}
	oldSig := s.stickSig
	s.active, s.stickSig = act, s.stickSigLocked()
	if !reflect.DeepEqual(eff, s.cfg) {
		s.cfg = eff
		s.rev++
	} else if s.stickSig != oldSig {
		s.rev++ // another stick's look (or the deck's own, behind a shown stick) changed: the deck's rows follow
	}
}

// stickSigLocked: what the shown settings depend on besides the deck's own settings: the shown stick,
// its live taps, and (0.16.0) every stick's look plus the deck's own look, since each stick's tracks
// show that stick's colours at the same time.
func (s *state) stickSigLocked() string {
	act := s.activeLocked()
	all := map[string]stickLook{}
	for d, st := range s.sticks {
		if st.Has {
			all[d] = st.look
		}
	}
	if act == "" && len(all) == 0 {
		return ""
	}
	b, _ := json.Marshal([]any{act, all, s.live[act], deckLookOf(s.deck)})
	return string(b)
}

// ---- 0.16.0: each stick colours its own tracks at the same time ----
//
// A track's colours come from the look of the drive it lives on: a stick with a colours file uses that
// file's look, any other drive (a stick without a file, the SD card) the deck's own look. What the deck
// taps live (sets shown) stays one choice for the whole deck, per slot (set 1, 2, 3): the shown
// stick's (activeLocked), as in 0.15.0, so the Colours pop-up works as before.

// driveOfPath: the drive folder under /media a file path is on, or "".
func driveOfPath(p string) string {
	root := strings.TrimSuffix(mediaRoot(), "/") + "/"
	if !strings.HasPrefix(p, root) {
		return ""
	}
	d, _, _ := strings.Cut(p[len(root):], "/")
	if !validDrive(d) {
		return ""
	}
	return d
}

// lookKeyLocked: whose look colours a drive's tracks: the drive itself when it has a usable colours
// file, else "" (the deck's own).
func (s *state) lookKeyLocked(drive string) string {
	if st := s.sticks[drive]; drive != "" && st != nil && st.Has {
		return drive
	}
	return ""
}

// cfgForDriveLocked: the settings that colour a drive's tracks (and that a colour tap on one of them
// uses). The shown stick's (or, with none shown, the deck's) are s.cfg as before.
func (s *state) cfgForDriveLocked(drive string) Config {
	k := s.lookKeyLocked(drive)
	if k == s.active {
		return s.cfg
	}
	if k == "" {
		c := s.deck
		c.Source = ""
		return c
	}
	l := s.sticks[k].look
	l.setLive(liveView{})
	c, err := withLook(s.deck, l)
	if err != nil {
		return s.deck
	}
	c.Source = k
	return c
}

func (s *state) cfgForPathLocked(p string) Config { return s.cfgForDriveLocked(driveOfPath(p)) }

// deckLook is what the deck's rows need of a look (sent per drive in /config).
type deckLook struct {
	Rules           []Rule      `json:"rules"`
	Sets            []ColourSet `json:"sets,omitempty"`
	Tint            float64     `json:"tint"`
	Stripe          int         `json:"stripe"`
	TintSet         int         `json:"tintSet"`
	Split           []float64   `json:"split,omitempty"`
	TintSplit       bool        `json:"tintSplit,omitempty"`
	StripeSplit     []float64   `json:"stripeSplit,omitempty"`
	TintOrder       []int       `json:"tintOrder,omitempty"`
	StripeOrder     []int       `json:"stripeOrder,omitempty"`
	TintDiag        bool        `json:"tintDiag,omitempty"`
	TintBack        bool        `json:"tintBack,omitempty"`
	TintTop         bool        `json:"tintTop,omitempty"`
	LineTop         bool        `json:"lineTop,omitempty"`
	BlankStart      float64     `json:"blankStart,omitempty"`
	BlankEnd        float64     `json:"blankEnd,omitempty"`
	BlankStartSlant bool        `json:"blankStartSlant,omitempty"`
	BlankEndSlant   bool        `json:"blankEndSlant,omitempty"`
}

func deckLookOf(c Config) deckLook {
	return deckLook{Rules: c.Rules, Sets: c.Sets, Tint: c.Tint, Stripe: c.Stripe, TintSet: c.TintSet, Split: c.Split, TintSplit: c.TintSplit,
		StripeSplit: c.StripeSplit, TintDiag: c.TintDiag, TintBack: c.TintBack, TintTop: c.TintTop, LineTop: c.LineTop, TintOrder: c.TintOrder, StripeOrder: c.StripeOrder, BlankStart: c.BlankStart, BlankEnd: c.BlankEnd, BlankStartSlant: c.BlankStartSlant, BlankEndSlant: c.BlankEndSlant}
}

// looksLocked: each look in use, by key ("" the deck's own, else a stick with a colours file); nil when
// no stick has a file (everything uses the settings, as before 0.15.0).
func (s *state) looksLocked() map[string]Config {
	var out map[string]Config
	for d, st := range s.sticks {
		if st.Has {
			if out == nil {
				out = map[string]Config{"": s.cfgForDriveLocked("")}
			}
			out[d] = s.cfgForDriveLocked(d)
		}
	}
	return out
}

func (s *state) deckLooksLocked() map[string]deckLook {
	var out map[string]deckLook
	for k, c := range s.looksLocked() {
		if out == nil {
			out = map[string]deckLook{}
		}
		out[k] = deckLookOf(c)
	}
	return s.netLooksLocked(out) // 0.48.0: and of the sticks in other decks
}

func (s *state) saveLiveLocked() {
	if s.live == nil {
		s.live = map[string]liveView{}
	}
	_ = writeJSON(filepath.Join(s.dir, "live.json"), s.live)
}

// setLiveLocked stores a deck tap (sets shown) for the settings the deck shows now: on the
// deck's own settings (as before 0.15.0), or kept on the deck for the shown stick.
func (s *state) setLiveLocked(cc Config) error {
	if s.active == "" {
		dk := s.deck
		dk.setLive(cc.live())
		if err := writeJSON(filepath.Join(s.dir, "config.json"), dk); err != nil {
			return err
		}
		s.deck = dk
	} else {
		if s.live == nil {
			s.live = map[string]liveView{}
		}
		s.live[s.active] = cc.live()
		s.saveLiveLocked()
	}
	s.cfg = cc
	s.stickSig = s.stickSigLocked()
	s.rev++
	return nil
}

// targetCfgLocked: the settings the editor shows for a target ("" the deck's own, else a stick): the
// deck's settings with the stick's look (a stick without a file starts from the deck's look), and
// the live taps the deck has for it.
func (s *state) targetCfgLocked(target string) (Config, error) {
	if target == s.active {
		return s.cfg, nil
	}
	if target == "" {
		return s.deck, nil
	}
	st := s.sticks[target]
	if st == nil {
		return Config{}, fmt.Errorf("the stick %s isn't plugged in", target)
	}
	if !st.Has {
		c := s.deck
		c.setLive(liveView{})
		return c, nil
	}
	l := st.look
	if lv, ok := s.live[target]; ok {
		l.setLive(lv)
	}
	c, err := withLook(s.deck, l)
	c.Source = target
	return c, err
}

// stickList for the editor.
func (s *state) stickListLocked() []map[string]any {
	names := make([]string, 0, len(s.sticks))
	for d := range s.sticks {
		names = append(names, d)
	}
	sort.Strings(names)
	out := []map[string]any{}
	for _, d := range names {
		st := s.sticks[d]
		m := map[string]any{"drive": d, "has": st.Has, "bak": st.HasBak, "active": d == s.active,
			"picked": d == s.pick, "rekordbox": s.deck.rbUsed(d)}
		if st.Err != "" {
			m["error"], m["fromBak"] = st.Err, st.FromBak
		}
		if st.Has && st.look.Saved != "" {
			m["saved"] = st.look.Saved
		}
		out = append(out, m)
	}
	return out
}

// rbOnlyLocked: the stick shows its rekordbox colours, so the mod writes nothing to it (colours, pairs).
func (s *state) rbOnlyLocked(drive string) bool {
	dir := filepath.Join(mediaRoot(), drive)
	return s.deck.rbUsed(drive) && rbHasExport(dir) && !rbBroken(dir)
}

// stickWritable says why a stick's colours file can't be written, or nil.
func (s *state) stickWritableLocked(drive string) error {
	if !validDrive(drive) || s.sticks[drive] == nil {
		return fmt.Errorf("the stick %s isn't plugged in", drive)
	}
	if s.rbOnlyLocked(drive) {
		return fmt.Errorf("%s shows rekordbox colours, so nothing is written to it. Choose something else for it (Track Tags in the Control Center, More, rekordbox options) to keep settings on this stick", drive)
	}
	if driveReadOnly(filepath.Join(mediaRoot(), drive)) {
		return stickROErr(drive)
	}
	return nil
}

func stickROErr(drive string) error {
	return fmt.Errorf("the stick %s is read-only right now, so its settings weren't saved, and nothing is kept to save later. Eject it, check it on a computer (Windows: Properties → Tools → Check), plug it back in and save again", drive)
}

func roWrap(drive string, err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "read-only file system") {
		return stickROErr(drive)
	}
	return err
}

// writeFileSafe writes b to path through a temporary file in the same folder and a rename, so a pulled
// stick leaves the old file or the new one, never half of one.
func writeFileSafe(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cc-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	syncDir(filepath.Dir(path))
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// writeStickLocked saves a look as the stick's colours file, keeping the old file as the backup.
// Called with s.mu held (the file is small; a stuck stick is rare and the write is bounded by the OS).
func (s *state) writeStickLocked(drive string, l stickLook) error {
	if err := s.stickWritableLocked(drive); err != nil {
		return err
	}
	l.TrackTags = stickFormat
	l.Saved = time.Now().UTC().Format(time.RFC3339)
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(mediaRoot(), drive, stickDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return roWrap(drive, err)
	}
	cur := filepath.Join(dir, stickName)
	// A damaged file never replaces the backup, which may be the only good one (1.0.1).
	if old, err := os.ReadFile(cur); err == nil && stickFileOK(old) {
		if err := writeFileSafe(filepath.Join(dir, stickBakName), old); err != nil {
			return roWrap(drive, err)
		}
	}
	if err := writeFileSafe(cur, append(b, '\n')); err != nil {
		return roWrap(drive, err)
	}
	s.noteStickLocked(drive, l)
	return nil
}

// noteStickLocked records a file this helper just wrote (or swapped in), so the next look for sticks
// doesn't take it for a change made elsewhere.
func (s *state) noteStickLocked(drive string, l stickLook) {
	s.stickWrites++
	st := s.sticks[drive]
	if st == nil {
		st = &stickState{Drive: drive, firstSeen: time.Now()}
		s.sticks[drive] = st
	}
	st.Has, st.Err, st.FromBak, st.look = true, "", false, l
	if fi, err := os.Stat(stickPath(drive, stickName)); err == nil {
		st.mod, st.size, st.ownMod = fi.ModTime(), fi.Size(), fi.ModTime()
	}
	_, err := os.Stat(stickPath(drive, stickBakName))
	st.HasBak = err == nil
	s.recomputeLocked()
}

// undoStickLocked swaps colours.json and colours.bak.json (undo; again: redo).
func (s *state) undoStickLocked(drive string) error {
	if err := s.stickWritableLocked(drive); err != nil {
		return err
	}
	bak := stickPath(drive, stickBakName)
	cur := stickPath(drive, stickName)
	if _, err := os.Stat(bak); err != nil {
		return fmt.Errorf("there is no earlier save on %s to go back to", drive)
	}
	l, err := readStickFile(bak)
	if err != nil {
		return fmt.Errorf("the backup on %s can't be used: %v", drive, err)
	}
	if !stickUsable(cur) { // damaged: the backup goes over it and stays the backup
		b, err := os.ReadFile(bak)
		if err == nil {
			err = writeFileSafe(cur, b)
		}
		if err != nil {
			return roWrap(drive, err)
		}
		delete(s.live, drive)
		s.saveLiveLocked()
		s.noteStickLocked(drive, l)
		return nil
	}
	swap := stickPath(drive, ".colours.swap.json")
	if err := os.Rename(bak, swap); err != nil {
		return roWrap(drive, err)
	}
	if _, err := os.Stat(cur); err == nil {
		if err := os.Rename(cur, bak); err != nil {
			_ = os.Rename(swap, bak)
			return roWrap(drive, err)
		}
	}
	if err := os.Rename(swap, cur); err != nil {
		return roWrap(drive, err)
	}
	syncDir(filepath.Dir(cur))
	delete(s.live, drive) // the restored file's own defaults show
	s.saveLiveLocked()
	s.noteStickLocked(drive, l)
	return nil
}

// removeStickLocked (0.16.0): the stick's colours.json becomes colours.bak.json, so the stick shows
// the deck's own colours; "Undo the last save" puts it back.
func (s *state) removeStickLocked(drive string) error {
	if err := s.stickWritableLocked(drive); err != nil {
		return err
	}
	st := s.sticks[drive]
	if !st.Has && st.Err == "" {
		return fmt.Errorf("%s has no settings of its own", drive)
	}
	cur, bak := stickPath(drive, stickName), stickPath(drive, stickBakName)
	var err error
	if !stickUsable(cur) && stickUsable(bak) {
		err = os.Remove(cur) // damaged: the good backup stays
	} else {
		err = os.Rename(cur, bak)
	}
	if err != nil {
		return roWrap(drive, err)
	}
	syncDir(filepath.Join(mediaRoot(), drive, stickDir))
	s.stickWrites++
	st.Has, st.Err, st.FromBak, st.look, st.HasBak = false, "", false, stickLook{}, true
	st.mod, st.size = time.Time{}, 0
	delete(s.live, drive)
	s.saveLiveLocked()
	if s.pick == drive {
		s.pick = ""
	}
	s.recomputeLocked()
	return nil
}

func stickFileOK(b []byte) bool {
	_, err := parseStick(b)
	return err == nil
}

func stickUsable(p string) bool {
	_, err := readStickFile(p)
	return err == nil
}

func readStickFile(p string) (stickLook, error) {
	var l stickLook
	b, err := os.ReadFile(p)
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return l, err
	}
	if l.TrackTags < 1 {
		return l, errors.New(`no "trackTags" mark`)
	}
	_, err = withLook(defaults(), l)
	return l, err
}

// saveConfigLocked is the editor's settings save for a target: the deck's buttons, rekordbox and
// brightness always go to the deck; the look goes to the deck ("") or the stick's file.
func (s *state) saveConfigLocked(target string, cc Config) error {
	if target == "" {
		cur := s.deck
		cc.setLive(cur.live().trim(cc.setCount()))
		if err := writeJSON(filepath.Join(s.dir, "config.json"), cc); err != nil {
			return fmt.Errorf("could not save on the deck: %v", err)
		}
		s.deck = cc
		s.recomputeLocked()
		return nil
	}
	if err := s.stickWritableLocked(target); err != nil {
		return err
	}
	st := s.sticks[target]
	l := lookOf(cc)
	// The file's own defaults change only through "Save as this stick's default".
	if st.Has {
		l.setLive(st.look.live().trim(cc.setCount()))
	} else {
		l.setLive(liveView{})
	}
	if lv, ok := s.live[target]; ok {
		s.live[target] = lv.trim(cc.setCount())
	}
	dk, err := deckPart(cc, s.deck)
	if err != nil {
		return err
	}
	if err := s.writeStickLocked(target, l); err != nil {
		return err
	}
	s.saveLiveLocked()
	if !reflect.DeepEqual(dk, s.deck) {
		if err := writeJSON(filepath.Join(s.dir, "config.json"), dk); err != nil {
			return fmt.Errorf("saved on %s, but the deck's own settings could not be saved: %v", target, err)
		}
		s.deck = dk
	}
	s.recomputeLocked()
	return nil
}

func capFirst(m string) string {
	if m == "" {
		return m
	}
	return strings.ToUpper(m[:1]) + m[1:]
}
