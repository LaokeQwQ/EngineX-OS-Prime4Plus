// Command track-tags is the helper of the Track Tags mod for EngineX OS.
//
//   - 127.0.0.1, the first free one of `ports` (port.go; deck only): the API of the mod's QML (settings, saves, the Colours pop-up).
//     0.19.0: the phone/computer editor (port 8093) is gone: every setting is on the deck.
//
// Settings live in $ENGINEX_MOD_STATE/track-tags (default /data/enginex/mods-state).
//
//	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w" -o bin/track-tags-armv7 .
//	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/track-tags-arm64 .
package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"track-tags/web"
)

const modID = "track-tags"

// enginexURL is EngineX's own Track Info save path (a variable for tests only).
var enginexURL = "http://127.0.0.1:8080/v1/enginex/track-metadata"

type Rule struct {
	Words []string `json:"words"`
	Color string   `json:"color"`
	// Icon (0.21.0): in an icon group, the icon this rule shows on the row (an iconDefs id, n1..n5 or l:X).
	Icon string `json:"icon,omitempty"`
	// Tint (0.21.5): in an icon group, the row tint colour of this rule ("" = this rule doesn't tint),
	// separate from Color (the icon's and the line's colour). Colour groups tint with Color and ignore it.
	Tint string `json:"tint,omitempty"`
}

type Config struct {
	Rules      []Rule  `json:"rules"`
	WholeWords bool    `json:"wholeWords"`
	Tint       float64 `json:"tint"`
	Stripe     int     `json:"stripe"`
	Debug      bool    `json:"debug"`
	// RekordboxColours: up to 0.25 the switch "Show rekordbox track colours". Since 0.26.0 each stick has its own
	// choice (RBUse, RBBoth); always saved as on, so an older version shows what is chosen. Old settings with it off:
	// their sticks show the tags in comments (clean).
	RekordboxColours *bool    `json:"rekordboxColours,omitempty"`
	RBPalette        []string `json:"rbPalette,omitempty"` // colours for rekordbox's 8 track colours, pink..purple
	// Chips: colour chips in the deck's Track Info (a pointer: older settings read as "on").
	Chips   *bool  `json:"chips,omitempty"`
	ChipsAt string `json:"chipsAt,omitempty"` // "top" or "bottom" of Track Info (no longer used by the QML)
	// PendingMarks: a dot on rows whose edit waits in EngineX's queue, and "N waiting" by the clock.
	PendingMarks *bool `json:"pendingMarks,omitempty"`
	// DeckStripe: the loaded track's colour on each deck's header.
	DeckStripe *bool `json:"deckStripe,omitempty"`
	// RowTint / RowLine (0.23.1): the tint and the stripe in the track list, each on or off as a whole
	// (the deck's own switches, for every stick; the strength, width and shares stay as they are).
	RowTint *bool `json:"rowTint,omitempty"`
	RowLine *bool `json:"rowLine,omitempty"`
	// RecentIcons (0.21.0): the icons last picked on the deck, newest first (at most 8). Kept on the deck.
	RecentIcons []string `json:"recentIcons,omitempty"`
	// TintBehind (0.14.5, default on): the row tint sits behind the row's cover, waveform, stars, BPM …;
	// only the title and artist stay under it.
	TintBehind *bool `json:"tintBehind,omitempty"`
	// Tags (0.13.0): colour words count only as tags, "#green", so ordinary words in a comment
	// ("Purple Rain", "Simply Red") neither colour a track nor get removed by a colour tap.
	// Missing (settings from before 0.13.0) reads as off: plain words, as before, until switched on.
	Tags *bool `json:"tags,omitempty"`
	// RBUse (0.13.3): drives (folder names under /media) that show rekordbox colours, chosen on the deck. A
	// drive in neither list shows the tags in comments, export or not. Within a listed drive only the export's
	// tracks count (0.13.1).
	RBUse []string `json:"rbUse,omitempty"`
	// RBBoth (0.26.0): drives that show the tags in comments, and the rekordbox colour of tracks without one.
	RBBoth []string `json:"rbBoth,omitempty"`
	// RBBeta (0.26.0): the switch "rekordbox options"; off: every drive shows its tags, the choices are kept.
	// Missing: on when a drive was switched on before 0.26.0.
	RBBeta *bool `json:"rbBeta,omitempty"`

	// Colour sets (0.14.0): up to 3 groups of rules, each its own meaning (energy, genre, ...).
	// Sets[0] describes set 1 (name, look); set 1's rules stay in Rules, so older versions still read
	// them. Sets[1] and Sets[2] carry their own rules. No Sets (or one) is the single set of before.
	// With 2 or more sets a word counts only as a #tag or as a whole comma-separated item.
	Sets []ColourSet `json:"sets,omitempty"`
	// TintSet: the set whose colour tints the rows (0-based); -1 none. Two tints would mix.
	TintSet int `json:"tintSet"`
	// Split (0.14.1, 0.14.4: for the row tint): with 2+ sets, each set's share of a split row tint in percent, in set order
	// (say [25, 75]); missing or not one share per set = equal parts.
	Split []float64 `json:"split,omitempty"`
	// TintSplit (0.14.4): with 2+ sets each set tints its own part of the row, left to right, sized by
	// Split; off: TintSet tints the whole row.
	TintSplit bool `json:"tintSplit,omitempty"`
	// StripeSplit (0.19.1): with 2+ sets, each set's share of the row line (top to bottom) in percent,
	// preset values only; missing = equal parts. TintDiag: a split tint's parts meet on slanted edges.
	StripeSplit []float64 `json:"stripeSplit,omitempty"`
	// TintOrder / StripeOrder (0.19.8): the order of the parts (set numbers from 0), tint left to right,
	// line top to bottom; missing = set order. Shares (Split / StripeSplit) go by place in that order.
	TintOrder   []int `json:"tintOrder,omitempty"`
	StripeOrder []int `json:"stripeOrder,omitempty"`
	TintDiag    bool  `json:"tintDiag,omitempty"`
	// TintBack (0.19.3): the slants lean the other way (a backslash instead of "/").
	TintBack bool `json:"tintBack,omitempty"`
	// TintTop / LineTop (0.44.0): a song with several tags of one group shows only the highest one in the group's
	// list, in the row tint / in the row line and deck stripes; off (as it starts) all of them share the group's part.
	TintTop bool `json:"tintTop,omitempty"`
	LineTop bool `json:"lineTop,omitempty"`
	// BlankStart / BlankEnd (0.19.9): an uncoloured block at the left / right end of a split row tint,
	// in percent of the row width (0 = none); the sets share the rest by Split. BlankStartSlant / BlankEndSlant:
	// that block's edge with the first / last part is slanted (else straight).
	BlankStart      float64 `json:"blankStart,omitempty"`
	BlankEnd        float64 `json:"blankEnd,omitempty"`
	BlankStartSlant bool    `json:"blankStartSlant,omitempty"`
	BlankEndSlant   bool    `json:"blankEndSlant,omitempty"`
	// Hidden: sets not shown on the deck (0-based). Set only through /deck/view, never by a settings save.
	Hidden []int `json:"hidden,omitempty"`
	// HideTint / HideLine (0.20.0): groups left out of the row tint / the row line (and deck stripes)
	// only, 0-based; live taps like Hidden.
	HideTint []int `json:"hideTint,omitempty"`
	HideLine []int `json:"hideLine,omitempty"`
	// Bright (0.15.0): the deck's brightness for bright or dark rooms, multiplies the row tint; kept on
	// the deck, not on sticks. 0 (missing) is 1.
	Bright float64 `json:"bright,omitempty"`
	// Source (0.15.0): the stick whose colours file is shown ("" the deck's own settings). Answers only.
	Source string `json:"source,omitempty"`

	mytag bool // matching view of a set (setView): its words are rekordbox My Tags (0.22.0)
	genre bool // ... or genres (0.29.0)
}

// ColourSet is one set's name, look and (for sets 2 and 3) rules.
type ColourSet struct {
	Name string `json:"name"`
	// Kind (0.21.0): "icon": the group's rules show icons at the end of the title instead of
	// tinting the row (each rule keeps a colour, for the line); "" a colour group.
	Kind    string  `json:"kind,omitempty"`
	Opacity float64 `json:"opacity"`         // its part of the row line, 0.1 to 1
	Rules   []Rule  `json:"rules,omitempty"` // sets 2 and 3 only
	// Sys (0.22.0): the group's one tag system: "" symbols (#tag, @tag ...), "bracket", "mytag" (tagsys.go).
	// Sym: the symbol or bracket put on a word typed without one; "" is "#" / "[".
	Sys string `json:"sys,omitempty"`
	Sym string `json:"sym,omitempty"`
}

// maxSets: how many colour groups ("sets" in the code and files) a look can have (3 until 0.20.0).
const maxSets = 6

// setCount: how many colour sets there are (1 to maxSets).
func (c Config) setCount() int {
	if n := len(c.Sets); n > 1 {
		return min(n, maxSets)
	}
	return 1
}

func (c Config) multi() bool { return c.setCount() > 1 }

// setRules: the rules of set k (0-based).
func (c Config) setRules(k int) []Rule {
	if k <= 0 {
		return c.Rules
	}
	if k < c.setCount() {
		return c.Sets[k].Rules
	}
	return nil
}

// setView: the settings as one set's matching sees them: its rules, and with 2+ sets #tags only
// (0.14.2: plain words never count with sets, so a colour tap never removes a note).
// Set 1 of a single set is the settings as they are.
func (c Config) setView(k int) Config {
	v := c
	v.Rules = c.setRules(k)
	v.mytag, v.genre = c.sysOf(k) == sysMyTag, c.sysOf(k) == sysGenre
	if c.multi() {
		v.Tags = ptr(true)
	}
	return v
}

// setOfWord: the set and rule whose first word is word (case ignored), searching set k only when
// k >= 0; (-1, -1) when none.
func (c Config) setOfWord(word string, k int) (int, int) {
	for s := 0; s < c.setCount(); s++ {
		if k >= 0 && s != k {
			continue
		}
		v := c.setView(s)
		for i := range v.Rules {
			if strings.EqualFold(colourWordOf(v, i), word) {
				return s, i
			}
		}
	}
	return -1, -1
}

// What a drive's rekordbox tracks show (0.26.0): their tags, their rekordbox colours, or both (tags first).
const (
	rbTags    = "tags"
	rbColour  = "rb"
	rbTagsRB  = "both"
	rbMaxSave = 16 // drives remembered per list
)

func (c Config) rbBeta() bool {
	if c.RBBeta != nil {
		return *c.RBBeta
	}
	return len(c.RBUse) > 0
}

// rbMode: what is chosen for a drive (its folder name).
func (c Config) rbMode(drive string) string {
	switch {
	case !c.rbBeta():
		return rbTags
	case slices.Contains(c.RBUse, drive):
		return rbColour
	case slices.Contains(c.RBBoth, drive):
		return rbTagsRB
	}
	return rbTags
}

// rbUsed: the drive shows rekordbox colours only.
func (c Config) rbUsed(drive string) bool { return c.rbMode(drive) == rbColour }

// setRBMode: the newest choice goes last; the oldest go when there are too many (clean).
func (c *Config) setRBMode(drive, mode string) {
	is := func(d string) bool { return d == drive }
	c.RBUse, c.RBBoth = slices.DeleteFunc(slices.Clone(c.RBUse), is), slices.DeleteFunc(slices.Clone(c.RBBoth), is)
	switch mode {
	case rbColour:
		c.RBUse = append(c.RBUse, drive)
	case rbTagsRB:
		c.RBBoth = append(c.RBBoth, drive)
	}
}

// cleanDrives: real folder names, each once, none of not, the newest rbMaxSave.
func cleanDrives(l, not []string) (out []string) {
	for _, d := range l {
		if d == "" || len(d) > 128 || strings.ContainsAny(d, "/\\\x00") || d == "." || d == ".." || slices.Contains(out, d) || slices.Contains(not, d) {
			continue
		}
		out = append(out, d)
	}
	return out[max(0, len(out)-rbMaxSave):]
}

var rbDefaultPalette = []string{"#ff4fd8", "#ff3b30", "#ff9500", "#ffd60a", "#34c759", "#32d6e8", "#0a84ff", "#af52de"}

func (c Config) chipsOn() bool { return c.Chips == nil || *c.Chips }

func (c Config) tagsOn() bool { return c.Tags != nil && *c.Tags }

func onOr(b *bool) bool { return b == nil || *b }

func ptr(b bool) *bool { return &b }

// DeckRow is a track row on the deck's screen, as the mod's QML reports it while the editor is open.
type DeckRow struct {
	TrackID  int64  `json:"trackId"`
	Title    string `json:"title"`
	Artist   string `json:"artist"`
	Comment  string `json:"comment"`
	Genre    string `json:"genre"`
	Label    string `json:"label"`
	HasGenre bool   `json:"hasGenre"`
	HasLabel bool   `json:"hasLabel"`
	URI      string `json:"uri"`
	Path     string `json:"path"`
	Selected bool   `json:"selected"`
}

// deckFacts is what the deck has shown it reports. Engine leaves Genre and Label out of a
// row when the track has none; once the deck has reported a value for any track, a missing
// one means "none" rather than "unknown", and the edit can send it back empty.
type deckFacts struct {
	ReportsGenre bool `json:"reportsGenre"`
	ReportsLabel bool `json:"reportsLabel"`
}

// DeckTrack is the track loaded on a deck, from the deck's own state (/Engine/DeckN/Track/...).
// TrackID there is Engine's own library number: the one EngineX's Track Info sends.
type DeckTrack struct {
	Deck    int    `json:"deck"`
	TrackID int64  `json:"trackId"`
	URI     string `json:"uri"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
}

func defaults() Config {
	on := true
	c := Config{WholeWords: true, Tint: 0.16, Stripe: 6, Debug: false, RekordboxColours: &on, Chips: &on, ChipsAt: "bottom",
		PendingMarks: ptr(true), DeckStripe: ptr(true), RowTint: ptr(true), RowLine: ptr(true), Tags: ptr(true),
		RBPalette: append([]string(nil), rbDefaultPalette...)}
	for _, p := range [][2]string{{"pink", "#ff4fd8"}, {"red", "#ff3b30"}, {"orange", "#ff9500"}, {"yellow", "#ffd60a"},
		{"green", "#34c759"}, {"aqua", "#32d6e8"}, {"blue", "#0a84ff"}, {"purple", "#af52de"}} {
		c.Rules = append(c.Rules, Rule{Words: []string{p[0]}, Color: p[1]})
	}
	return c
}

var hexColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// clean keeps what the QML can use, within fixed limits.
func clean(c Config) (Config, error) {
	chips := c.chipsOn()
	out := Config{WholeWords: true, Rules: []Rule{}, RekordboxColours: ptr(true), RBPalette: append([]string(nil), rbDefaultPalette...),
		Chips: &chips, ChipsAt: "bottom",
		PendingMarks: ptr(onOr(c.PendingMarks)), DeckStripe: ptr(onOr(c.DeckStripe)), RowTint: ptr(onOr(c.RowTint)), RowLine: ptr(onOr(c.RowLine)), TintBehind: ptr(true), // 0.15.1: whole words and tint behind are always on
		Tags: ptr(true)} // 0.14.3: colour words are always #tags; plain words are notes
	if c.ChipsAt == "top" {
		out.ChipsAt = "top"
	}
	if onOr(c.RekordboxColours) { // off (before 0.26.0): those sticks showed their tags
		out.RBUse = cleanDrives(c.RBUse, nil)
	}
	out.RBBoth = cleanDrives(c.RBBoth, out.RBUse)
	if c.RBBeta != nil {
		out.RBBeta = ptr(*c.RBBeta)
	}
	for i, col := range c.RBPalette {
		col = strings.ToLower(strings.TrimSpace(col))
		if i < len(out.RBPalette) && hexColor.MatchString(col) {
			out.RBPalette[i] = col
		}
	}
	if c.Tint < 0 || c.Tint > 0.6 || c.Tint != c.Tint {
		return out, errors.New("tint must be 0 to 0.6")
	}
	if c.Stripe < 0 || c.Stripe > 24 {
		return out, errors.New("stripe must be 0 to 24")
	}
	out.Tint, out.Stripe = c.Tint, c.Stripe
	rs, err := cleanRules(c.Rules, plainSys(c.sysOf(0)))
	if err != nil {
		return out, err
	}
	out.Rules = rs
	if len(c.Sets) > maxSets {
		return out, fmt.Errorf("at most %d groups", maxSets)
	}
	for k, st := range c.Sets {
		name := strings.TrimSpace(st.Name)
		if r := []rune(name); len(r) > 16 {
			name = string(r[:16])
		}
		// 0.20.0: sets are called groups; a default name from before ("Set 2") becomes "Group 2".
		if name == "" || name == fmt.Sprintf("Set %d", k+1) {
			name = fmt.Sprintf("Group %d", k+1)
		}
		op := st.Opacity
		if op != op || op <= 0 || op > 1 {
			op = 1
		}
		op = max(op, 0.1)
		ns := ColourSet{Name: name, Opacity: op}
		if st.Kind == "icon" {
			ns.Kind = "icon"
		}
		ns.Sys = cleanSys(st.Sys)
		ns.Sym = cleanSym(ns.Sys, st.Sym)
		if k > 0 {
			if ns.Rules, err = cleanRules(st.Rules, plainSys(ns.Sys)); err != nil {
				return out, fmt.Errorf("%s: %v", name, err)
			}
		}
		out.Sets = append(out.Sets, ns)
	}
	// With 2+ sets a colour word belongs to one set only, so a tag says which set it's for.
	if out.multi() {
		seen := map[string]int{}
		for k := 0; k < out.setCount(); k++ {
			for _, r := range out.setRules(k) {
				for _, w := range r.Words {
					key := strings.Join(strings.FieldsFunc(strings.ToLower(w), jsSpace), " ")
					mt := out.sysOf(k) == sysMyTag
					if mt { // a My Tag "peak" isn't the tag #peak
						key = "/*" + key
					} else if out.sysOf(k) == sysGenre {
						mt, key = true, string(genreSep)+key
					}
					if o, ok := seen[key]; ok && o != k {
						return out, fmt.Errorf("%s is in both %s and %s: a tag can be in one group only", tagText(w, mt), out.Sets[o].Name, out.Sets[k].Name)
					}
					seen[key] = k
				}
			}
		}
	}
	out.TintSet = c.TintSet
	if out.TintSet < -1 || out.TintSet >= out.setCount() {
		out.TintSet = 0
	}
	out.TintSplit = out.multi() && c.TintSplit
	if out.multi() && len(c.Split) == out.setCount() {
		// 0.19.3: shares in half percent steps (37.5); anything finer is rounded to that.
		ok := true
		sp := make([]float64, len(c.Split))
		for i, v := range c.Split {
			sp[i] = math.Round(v*2) / 2
			ok = ok && sp[i] >= 5 && sp[i] <= 95
		}
		if ok {
			out.Split = sp
		}
	}
	out.TintDiag = out.multi() && c.TintDiag
	out.TintBack = out.TintDiag && c.TintBack
	out.TintTop, out.LineTop = c.TintTop, c.LineTop
	out.BlankStart, out.BlankEnd = cleanBlank(c.BlankStart), cleanBlank(c.BlankEnd)
	if !out.multi() || out.BlankStart+out.BlankEnd > maxBlanks {
		out.BlankStart, out.BlankEnd = 0, 0
	}
	out.BlankStartSlant = out.BlankStart > 0 && c.BlankStartSlant
	out.BlankEndSlant = out.BlankEnd > 0 && c.BlankEndSlant
	if out.multi() && len(c.StripeSplit) == out.setCount() {
		// 0.19.8: any shares like the tint's (half percent steps), set with the stripe bar
		ok := true
		sp := make([]float64, len(c.StripeSplit))
		for i, v := range c.StripeSplit {
			sp[i] = math.Round(v*2) / 2
			ok = ok && sp[i] >= 5 && sp[i] <= 95
		}
		if ok {
			out.StripeSplit = sp
		}
	}
	out.TintOrder = validOrder(c.TintOrder, out.setCount(), out.multi())
	out.StripeOrder = validOrder(c.StripeOrder, out.setCount(), out.multi())
	out.RecentIcons = cleanRecent(c.RecentIcons)
	out.setLive(c.live().trim(out.setCount()))
	if b := c.Bright; b == b && b >= 0.25 && b <= 2 && b != 1 {
		out.Bright = math.Round(b*100) / 100
	}
	return out, nil
}

// cleanRules checks and tidies one set's rules.
func cleanRules(in []Rule, mytag bool) ([]Rule, error) {
	out := []Rule{}
	if len(in) > 40 {
		return out, errors.New("at most 40 rules")
	}
	for _, r := range in {
		col := strings.ToLower(strings.TrimSpace(r.Color))
		if !strings.HasPrefix(col, "#") {
			col = "#" + col
		}
		if !hexColor.MatchString(col) {
			return out, fmt.Errorf("bad colour %q", r.Color)
		}
		if len(r.Words) > 20 {
			return out, errors.New("at most 20 words per rule")
		}
		words := []string{}
		for _, w := range r.Words {
			w = canonWord(w, mytag)
			if w == "" {
				continue
			}
			if len([]rune(w)) > 64 {
				return out, errors.New("a word or phrase is longer than 64 characters")
			}
			words = append(words, w)
		}
		tint := strings.ToLower(strings.TrimSpace(r.Tint))
		if tint != "" && !strings.HasPrefix(tint, "#") {
			tint = "#" + tint
		}
		if tint != "" && !hexColor.MatchString(tint) {
			return out, fmt.Errorf("bad tint colour %q", r.Tint)
		}
		out = append(out, Rule{Words: words, Color: col, Icon: cleanIcon(r.Icon), Tint: tint})
	}
	return out, nil
}

type state struct {
	mu sync.Mutex
	// drives the deck's list showed that were looked at already (0.19.3, GET /config drives=)
	drivesSeen map[string]bool
	dir        string
	cfg        Config
	rev        int64
	rows       []DeckRow
	overPath   map[string]string // comments saved here, by the file path the deck reports, shown until EngineX applies them
	overAt     map[string]time.Time
	overPend   map[string]string // ... and, while it waits in EngineX's queue, the file's own key (lower-case path under the media root); "" once written or once the queue file shows it
	qOver      map[string]string // from EngineX's queues on the drives: file path -> queued comment
	qOverAt    time.Time
	qWaitN     int    // tracks with an edit in EngineX's queues
	qStamp     string // the queue files as last read (queueStamp)
	qComplete  bool   // ... and every queued edit had a known path then
	qReadAt    time.Time
	overSig    string // the override set the QML last got; a change bumps rev
	overRev    int64  // 0.28.0: s.rev when that set last changed: the deck gets the set only when its copy is older
	overGen    int    // ... bumped when what it is made of changes; ovGen: the one ovByFile, ovWaiting and ovN were made from
	ovGen      int
	ovUntil    time.Time // ... and until when they hold (an edit saved here counts for two minutes)
	ovByFile   map[string]string
	ovWaiting  map[string]bool
	ovN        int
	facts      deckFacts
	rbStamp    string                // the sticks' rekordbox files as last seen (rbStampOf)
	colourMu   sync.Mutex            // one Track Info colour change at a time
	qMu        sync.Mutex            // one queue refresh at a time (taken before s.mu, never inside it)
	pairMu     sync.Mutex            // the pairs (pairs.go): taken before colourMu, idxMu and s.mu, never inside them
	pairSt     map[string]*pairStore // stick -> its pairs
	pairPlay   pairPlayed            // what was played (pairplay.go)
	pairPick   *pairRef              // song 1, picked in Track Info for a new pair (under s.mu)
	pairRev    int64                 // changes when the marks may change (under s.mu)
	conv       *convJob              // the last conversion to #tags (or its undo), see convert.go
	sys        *sysRun               // the last switch of a group's tags in the comments, see sysrun.go
	sysStale   bool                  // ... the deck was switched off during it: how far it got isn't known yet
	startBest  string                // the system most of them have ("sym", "bracket", "mytag")
	undoList   json.RawMessage       // the deck's Undo list (POST /deck/undo)
	openAt     time.Time             // the tile in the Control Center was tapped, no clock has opened the pop-up yet (POST /deck/open)
	tagFields  json.RawMessage       // the search fields the Tags button ticked (POST /deck/tagfields)
	startUse   map[string][]deckTag  // the tags in the comments, for the answer to "How do you tag your tracks?"
	bulkAt     time.Time             // when a run of many saves last made the deck fetch its settings

	// 0.15.0, colours on sticks (stick.go). s.cfg is what the deck shows; s.deck the deck's own settings.
	deck        Config
	sticks      map[string]*stickState
	sticksAt    time.Time
	stickWrites int                 // how often the helper itself changed a stick's colours file (lookForSticks)
	stMu        sync.Mutex          // one look for sticks at a time (taken before s.mu, never inside it)
	pick        string              // stick picked in the editor ("" the last plugged in)
	live        map[string]liveView // deck taps per stick
	active      string              // the stick shown ("" none)
	stickSig    string

	// 0.48.0, sticks in other decks (netstick.go)
	nets map[string]*netStick
	link linkDecks
}

func stateDir() string {
	root := os.Getenv("ENGINEX_MOD_STATE")
	if root == "" {
		root = "/data/enginex/mods-state"
	}
	return filepath.Join(root, modID)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(append(b, '\n')); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (s *state) load() {
	s.cfg = defaults()
	if b, err := os.ReadFile(filepath.Join(s.dir, "config.json")); err == nil {
		var c Config
		if json.Unmarshal(b, &c) == nil {
			if cc, err := clean(c); err == nil {
				s.cfg = cc
			}
		}
	}
	s.deck = s.cfg
	s.sticks, s.live = map[string]*stickState{}, map[string]liveView{}
	if b, err := os.ReadFile(filepath.Join(s.dir, "live.json")); err == nil {
		_ = json.Unmarshal(b, &s.live)
	}
	if b, err := os.ReadFile(filepath.Join(s.dir, "deck.json")); err == nil {
		_ = json.Unmarshal(b, &s.facts)
	}
	s.rev = time.Now().UnixMilli()
	s.sysLoad()
}

func reply(w *web.Writer, code int, v any) {
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(v)
	w.Send(code, "application/json", b.Bytes(), "Cache-Control: no-store")
}

// ---- deck-only API for the QML ----

func (s *state) localMux() web.Handler {
	ok := ownHosts()
	mux := web.NewMux()
	guard := func(h web.Handler) web.Handler {
		return func(w *web.Writer, r *web.Request) {
			if o := r.Header.Get("Origin"); !ok[r.Host] || (o != "" && o != "null") {
				reply(w, 403, map[string]string{"error": "deck only"})
				return
			}
			noteNetID(r.Header.Get("X-Track-Tags-Net"))
			h(w, r)
		}
	}
	mux.Handle("GET /config", guard(func(w *web.Writer, r *web.Request) {
		// Comments to show before Engine has them, by the file path the deck reports (never by track
		// number: every stick's library numbers its tracks from 1). The source of truth is EngineX's own
		// queue on each drive: an edit shows until EngineX writes it into the library, across restarts.
		// What was saved here in the last two minutes fills the gap until the queue shows it.
		//
		// 0.19.3 (no polling every few seconds, colours at once): drives=A,B names the drives whose
		// tracks the deck's list shows; one the helper hasn't seen yet is looked at now (its colours file
		// read, its library indexed in the background). wait=N (seconds, at most 25) holds the answer
		// until something changes or N seconds pass, so the deck keeps one quiet request open instead
		// of asking every 3 s.
		q := r.URL.Query()
		have, err := strconv.ParseInt(q.Get("rev"), 10, 64)
		hasRev := err == nil
		over, _ := strconv.ParseInt(q.Get("over"), 10, 64) // 0.28.0
		if ds := q.Get("drives"); ds != "" {
			s.noteDrives(strings.Split(ds, ","))
		}
		if ns := q.Get("nets"); ns != "" { // 0.48.0: sticks in other decks, one per line
			s.noteNets(strings.Split(ns, "\n"))
		}
		wait, _ := strconv.Atoi(q.Get("wait"))
		wait = max(0, min(25, wait))
		until := time.Now().Add(time.Duration(wait) * time.Second)
		for {
			ans, same := s.configAnswer(have, hasRev, over)
			if !same || !time.Now().Before(until) {
				reply(w, 200, ans)
				return
			}
			select {
			case <-r.Gone():
				return
			case <-time.After(time.Second):
			}
		}
	}))
	// The rekordbox colour of each row the deck shows, by its file path as the deck reports it.
	mux.Handle("POST /rbcolors", guard(func(w *web.Writer, r *web.Request) {
		var in struct {
			Paths []string `json:"paths"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&in); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON paths"})
			return
		}
		if len(in.Paths) > 200 {
			in.Paths = in.Paths[:200]
		}
		s.mu.Lock()
		pal := rbPal(s.cfg)
		s.mu.Unlock()
		// rb: path -> how the file is coloured, and whether it can be changed here:
		//   ""               by its tags
		//   "~"              by its tags, read-only (it came from rekordbox)
		//   "#rrggbb|name"   by its rekordbox colour (with the name rekordbox gives it), read-only
		//   "-"              the same, but it has no colour in rekordbox
		//   "+#rrggbb|name"  by its tags, without any by this rekordbox colour (0.26.0, "Both")
		//   "~#rrggbb|name"  the same, read-only
		out := map[string]string{}
		for _, p := range in.Paths {
			out[p] = ""
			k := fileKey(DeckRow{Path: p})
			if !strings.HasPrefix(k, mediaRoot()+"/") { // a deck's own path form (Track Info of a loaded track)
				if mk, err := mediaFile(DeckRow{Path: p}); err == nil {
					k = mk
				}
			}
			mode, hex, name := s.rbOf(k, pal)
			switch {
			case mode == rbColour && hex != "":
				out[p] = hex + "|" + name
			case mode == rbColour:
				out[p] = "-"
			default:
				if importedFile(k) { // EngineX imported it from rekordbox: read-only (0.22.0)
					out[p] = "~"
				}
				if hex != "" { // "Both"
					out[p] = cmp.Or(out[p], "+") + hex + "|" + name
				}
			}
		}
		reply(w, 200, map[string]any{"rb": out})
	}))
	// A colour chip tapped in the deck's Track Info (after its few seconds to undo). The QML names the
	// file it showed (a deck's loaded track, or the browser row whose values match Track Info's) and
	// the chip's word; the helper works out the new comment from the track's current one (the newest
	// queued by EngineX, else the library's) and saves it through EngineX like any editor save.
	// Refusals here answer 422, never 409: Qt's XMLHttpRequest reports a 409 (and 410) as status 0
	// with no text, so the deck would say "the helper didn't answer" instead of the reason.
	mux.Handle("POST /deck/colour", guard(func(w *web.Writer, r *web.Request) {
		type change struct {
			Word string `json:"word"` // a rule's first word, or "" for no colour
			Set  *int   `json:"set"`  // the colour set (0-based; 0.14.0); missing: the set holding word, else 0
			On   *bool  `json:"on"`   // 0.21.0, icon groups: switch word's icon on / off (others stay)
			rule int
			k    int
		}
		var req struct {
			Path    string   `json:"path"`
			URI     string   `json:"uri"`
			Deck    int      `json:"deck"`
			TrackID int64    `json:"trackId"`
			Changes []change `json:"changes"` // 0.30.0: all that was chosen in Track Info, saved as one edit
			change           // or just one
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON"})
			return
		}
		file := DeckRow{Path: req.Path, URI: req.URI}
		if fileKey(file) == "" {
			reply(w, 400, map[string]string{"error": "no file for this track"})
			return
		}
		s.refreshSticks(false)
		s.mu.Lock()
		cfg := s.cfgForPathLocked(req.Path) // 0.16.0: the colours of the stick the track is on
		s.mu.Unlock()
		if len(req.Changes) == 0 {
			req.Changes = []change{req.change}
		}
		for i := range req.Changes {
			ch := &req.Changes[i]
			ch.rule = -1
			want := -1
			if ch.Set != nil {
				ch.k, want = *ch.Set, *ch.Set
				if ch.k < 0 || ch.k >= cfg.setCount() {
					reply(w, 422, map[string]string{"error": "that group isn't in the settings any more"})
					return
				}
			}
			if word := strings.TrimSpace(ch.Word); word != "" {
				if ch.k, ch.rule = cfg.setOfWord(word, want); ch.rule < 0 {
					reply(w, 422, map[string]string{"error": "that tag isn't in the settings any more"})
					return
				}
			}
		}
		if why := s.rbLocked(file, cfg); why != "" {
			reply(w, 422, map[string]string{"error": why})
			return
		}
		deckID := int64(0)
		if req.Deck > 0 && req.TrackID > 0 {
			deckID = req.TrackID
		}
		s.colourMu.Lock()
		defer s.colourMu.Unlock()
		tg, err := resolveTarget(file, deckID)
		if err != nil {
			reply(w, 502, map[string]string{"error": err.Error()})
			return
		}
		next, changed := tg.Comment, false
		for _, ch := range req.Changes {
			var did bool
			if ch.On != nil && ch.rule >= 0 {
				next, did, err = toggleIconWord(cfg, ch.k, next, ch.rule, *ch.On)
			} else {
				next, did, err = setSetWord(cfg, ch.k, next, ch.rule)
			}
			if err != nil {
				reply(w, 422, map[string]string{"error": err.Error()})
				return
			}
			changed = changed || did
		}
		if !changed {
			reply(w, 200, map[string]any{"ok": true, "changed": false, "comment": tg.Comment})
			return
		}
		if len(next) > 4096 {
			reply(w, 422, map[string]string{"error": "the comment would be too long"})
			return
		}
		pending, err := saveToTarget(tg, file, next)
		if err != nil {
			reply(w, 502, map[string]string{"error": err.Error()})
			return
		}
		pk := pendingKey(file, pending)
		s.mu.Lock()
		s.noteSavedLocked(file, fileKey(file), next, pk)
		s.mu.Unlock()
		s.mu.Lock()
		s.howDone() // 0.46.0: they know now how a song gets a tag
		s.mu.Unlock()
		reply(w, 200, map[string]any{"ok": true, "changed": true, "pending": pending, "comment": next, "previous": tg.Comment})
	}))
	// Undo of a Track Info colour: puts the comment from before back, only if the track's comment is
	// still the one that colour saved. Saved through EngineX like any other edit.
	mux.Handle("POST /deck/restore", guard(func(w *web.Writer, r *web.Request) {
		var req struct {
			Path    string  `json:"path"`
			URI     string  `json:"uri"`
			Deck    int     `json:"deck"`
			TrackID int64   `json:"trackId"`
			Comment string  `json:"comment"` // the comment to put back
			Expect  *string `json:"expect"`  // the comment the colour saved
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil || req.Expect == nil {
			reply(w, 400, map[string]string{"error": "expected JSON with comment and expect"})
			return
		}
		file := DeckRow{Path: req.Path, URI: req.URI}
		if fileKey(file) == "" {
			reply(w, 400, map[string]string{"error": "no file for this track"})
			return
		}
		if len(req.Comment) > 4096 {
			reply(w, 400, map[string]string{"error": "the comment is too long"})
			return
		}
		s.mu.Lock()
		cfg := s.cfgForPathLocked(req.Path)
		s.mu.Unlock()
		if why := s.rbLocked(file, cfg); why != "" {
			reply(w, 422, map[string]string{"error": why})
			return
		}
		deckID := int64(0)
		if req.Deck > 0 && req.TrackID > 0 {
			deckID = req.TrackID
		}
		s.colourMu.Lock()
		defer s.colourMu.Unlock()
		tg, err := resolveTarget(file, deckID)
		if err != nil {
			reply(w, 502, map[string]string{"error": err.Error()})
			return
		}
		if strings.TrimSpace(tg.Comment) != strings.TrimSpace(*req.Expect) {
			reply(w, 422, map[string]string{"error": "the comment was changed again meanwhile, so it wasn't put back"})
			return
		}
		if tg.Comment == req.Comment {
			reply(w, 200, map[string]any{"ok": true, "changed": false, "comment": tg.Comment})
			return
		}
		pending, err := saveToTarget(tg, file, req.Comment)
		if err != nil {
			reply(w, 502, map[string]string{"error": err.Error()})
			return
		}
		pk := pendingKey(file, pending)
		s.mu.Lock()
		s.noteSavedLocked(file, fileKey(file), req.Comment, pk)
		s.mu.Unlock()
		reply(w, 200, map[string]any{"ok": true, "changed": true, "pending": pending, "comment": req.Comment})
	}))
	// The Colours pop-up's set switches: which colour sets the rows show (0.14.0).
	mux.Handle("POST /deck/view", guard(func(w *web.Writer, r *web.Request) {
		s.setView(w, r)
	}))
	// The Colours pop-up's brightness (0.15.0): kept on the deck, whatever stick is shown.
	mux.Handle("POST /deck/bright", guard(func(w *web.Writer, r *web.Request) {
		s.setBright(w, r)
	}))
	// 0.21.0: the icons for icon groups (drawn by the deck) and the icon last picked (the picker's Recent row).
	mux.Handle("GET /icons", guard(func(w *web.Writer, r *web.Request) {
		reply(w, 200, map[string]any{"cats": iconCats, "icons": iconsServed()})
	}))
	mux.Handle("POST /deck/recent", guard(func(w *web.Writer, r *web.Request) {
		s.setRecent(w, r)
	}))
	// The tracks loaded on the decks: each one's comment (the newest queued by EngineX or saved here,
	// else the library's) and rekordbox colour, so the deck headers can show its colour. Read only.
	mux.Handle("POST /deck/tracks", guard(func(w *web.Writer, r *web.Request) {
		var in struct {
			Decks []DeckTrack `json:"decks"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON decks"})
			return
		}
		if len(in.Decks) > 8 {
			in.Decks = in.Decks[:8]
		}
		s.mu.Lock()
		pal := rbPal(s.cfg)
		s.mu.Unlock()
		out := []map[string]any{}
		for _, d := range in.Decks {
			v := map[string]any{"deck": d.Deck, "path": d.Path, "uri": d.URI, "known": false, "comment": "", "genre": "", "rb": ""}
			file := DeckRow{Path: d.Path, URI: d.URI}
			k, err := mediaFile(file)
			if errors.Is(err, errNetUnknown) {
				// Shown, but without v["file"]: the deck's own name goes along with a save, which refuses it.
				if k, err = findMediaFile(file); err == nil && netVolumeIs(file, driveOfPath(k)) {
					v["unsure"] = true
				} else {
					err = errNetUnknown
				}
			}
			if err == nil {
				root := mediaRoot()
				drive, rel, _ := strings.Cut(strings.TrimPrefix(k, root+"/"), "/")
				driveDir := path.Join(root, drive)
				// 0.20.1 (the waveform stripe kept showing another look): the deck reports its track as a
				// network path / URI the QML can't place on a drive; send the file as the list's rows name it.
				if v["unsure"] == nil {
					v["file"] = k
				}
				if id, info, err := idIndexResolveRecent(driveDir, rel); err == nil { // display only: a few seconds old is fine
					v["known"], v["comment"], v["genre"] = true, info.comment, info.genre
					if q, _, err := pendingRead(filepath.Join(driveDir, "Engine Library", "Database2", pendingFileName)); err == nil {
						for _, e := range q.TrackMetadata { // the newest queued edit wins
							if e.TrackID == id {
								v["comment"], v["genre"] = e.Comment, e.Genre
							}
						}
					}
				}
				s.mu.Lock()
				for _, p := range []string{d.Path, k} {
					if c, ok := s.overPath[p]; ok && p != "" && time.Since(s.overAt[p]) < 2*time.Minute {
						v["known"], v["comment"] = true, c
						break
					}
				}
				s.mu.Unlock()
				if importedFile(k) {
					v["rbRO"] = true
				}
				switch mode, hex, name := s.rbOf(k, pal); mode {
				case rbColour: // its rekordbox colour only, read-only
					v["rbRO"], v["rbLib"], v["rb"], v["rbName"] = true, true, hex, name
				case rbTagsRB: // tags first
					v["rb"], v["rbName"] = hex, name
				}
			}
			out = append(out, v)
		}
		reply(w, 200, map[string]any{"decks": out})
	}))
	s.deckEditRoutes(mux, guard)
	s.deckConvertRoutes(mux, guard)
	s.sysRoutes(mux, guard)
	s.pairRoutes(mux, guard)
	countRoutes(mux, guard)
	mux.Handle("GET /status", guard(func(w *web.Writer, r *web.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		reply(w, 200, map[string]any{"ok": true, "app": appName, "pid": os.Getpid()})
	}))
	return mux.Serve
}

// setBright stores the deck's brightness, POST {bright: 0.25 to 2}.
func (s *state) setBright(w *web.Writer, r *web.Request) {
	var req struct {
		Bright *float64 `json:"bright"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || req.Bright == nil || !(*req.Bright >= 0.25 && *req.Bright <= 2) {
		reply(w, 400, map[string]string{"error": "expected JSON {bright: 0.25 to 2}"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dk := s.deck
	dk.Bright = *req.Bright
	dk, _ = clean(dk)
	if dk.Bright != s.deck.Bright {
		if err := writeJSON(filepath.Join(s.dir, "config.json"), dk); err != nil {
			reply(w, 500, map[string]string{"error": "could not save on the deck: " + err.Error()})
			return
		}
		s.deck = dk
		s.cfg.Bright = dk.Bright
		s.rev++
	}
	b := s.deck.Bright
	if b == 0 {
		b = 1
	}
	reply(w, 200, map[string]any{"ok": true, "bright": b, "rev": s.rev})
}

// setView stores which colour groups the deck shows (0.14.0): POST {hidden, hideTint, hideLine: [group
// indexes]} from the deck's Colours pop-up; a list left out stays as it is (0.20.0: hideTint / hideLine).
func (s *state) setView(w *web.Writer, r *web.Request) {
	var req struct {
		Hidden   *[]int `json:"hidden"`
		HideTint *[]int `json:"hideTint"`
		HideLine *[]int `json:"hideLine"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || (req.Hidden == nil && req.HideTint == nil && req.HideLine == nil) {
		reply(w, 400, map[string]string{"error": "expected JSON {hidden}"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lv := s.cfg.live()
	for _, p := range []struct {
		in  *[]int
		out *[]int
	}{{req.Hidden, &lv.Hidden}, {req.HideTint, &lv.HideTint}, {req.HideLine, &lv.HideLine}} {
		if p.in != nil {
			*p.out = *p.in
		}
	}
	lv = lv.trim(s.cfg.setCount())
	if !lv.equal(s.cfg.live()) {
		cc := s.cfg
		cc.setLive(lv)
		if err := s.setLiveLocked(cc); err != nil {
			reply(w, 500, map[string]string{"error": "could not save on the deck: " + err.Error()})
			return
		}
	}
	reply(w, 200, map[string]any{"ok": true, "hidden": orEmpty(lv.Hidden), "hideTint": orEmpty(lv.HideTint), "hideLine": orEmpty(lv.HideLine), "rev": s.rev})
}

func orEmpty(x []int) []int {
	if x == nil {
		return []int{}
	}
	return x
}

// mediaRoot is where the deck mounts its drives (EngineX's media root); overridable for tests.
func mediaRoot() string {
	if m := os.Getenv("TRACK_TAGS_MEDIA_ROOT"); m != "" {
		return path.Clean(m)
	}
	return "/media"
}

// rbDefaultNames: rekordbox's own names for its eight track colours, when the export lists none.
var rbDefaultNames = []string{"Pink", "Red", "Orange", "Yellow", "Green", "Aqua", "Blue", "Purple"}

// rbOf: what the file k (a path under the media root) shows of rekordbox: rbColour or rbTagsRB when that is chosen
// for its drive and it is a track in the drive's rekordbox export, with its colour there in the palette pal and that
// colour's name ("" when it has none); else rbTags. An export that can't be read colours nothing: the tags do
// (0.26.0). Don't call with s.mu held.
func (s *state) rbOf(k string, pal []string) (mode, hex, name string) {
	rest, _ := strings.CutPrefix(k, mediaRoot()+"/")
	d, rel, ok := strings.Cut(rest, "/")
	if !ok || !validDrive(d) {
		return rbTags, "", ""
	}
	s.mu.Lock()
	mode = s.cfg.rbMode(d)
	s.mu.Unlock()
	drive := path.Join(mediaRoot(), d)
	if mode == rbTags || !rbHasExport(drive) {
		return rbTags, "", ""
	}
	cols, err := rbColours(drive)
	if err != nil || !rbInExport(drive, rel) { // an Engine track beside a rekordbox export: not a rekordbox track (0.13.1)
		return rbTags, "", ""
	}
	id := cols[rbNormPath(rel)]
	if id < 1 || id > 8 || len(pal) != 8 {
		return mode, "", ""
	}
	name = rbColourNames(drive)[id]
	if name == "" {
		name = rbDefaultNames[id-1]
	}
	return mode, pal[id-1], name
}

// rbDrivesUnder: the drives under root with a rekordbox export.
func rbDrivesUnder(root string) []string {
	var out []string
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if d := filepath.Join(root, e.Name()); rbHasExport(d) {
			out = append(out, d)
		}
	}
	return out
}

// rbPal: the palette in use (the default one if the settings' isn't complete).
func rbPal(cfg Config) []string {
	if len(cfg.RBPalette) != 8 {
		return rbDefaultPalette
	}
	return cfg.RBPalette
}

// rbLocked: why a colour can't be set for this file from the deck or the editor ("" when it can).
// A track that shows its rekordbox colour only: that colour can't be written back from here (EngineX doesn't write
// rekordbox colours). Tracks EngineX imported from rekordbox are read-only whatever is chosen for the stick
// (rbimport.go): EngineX would write a changed comment into the export.
func (s *state) rbLocked(file DeckRow, cfg Config) string {
	k, err := mediaFile(file)
	if err != nil {
		k = fileKey(file)
	}
	if mode, _, _ := s.rbOf(k, rbPal(cfg)); mode == rbColour {
		return "this stick's colours come from rekordbox. Change the colour in rekordbox and export the stick again"
	}
	if importedFile(k) {
		return errImported.Error()
	}
	return ""
}

// fileKey is a track's file as one comparable path: the row's path, else its URI's path.
func fileKey(row DeckRow) string {
	for _, p := range []string{row.Path, row.URI} {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// A URI ("file:///media/...") is decoded; a plain path is taken as it is ("a%20b.mp3" is a name).
		if strings.Contains(p, "://") {
			if u, err := url.Parse(p); err == nil && u.Path != "" && u.Scheme != "" {
				p = u.Path
			}
		}
		return path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
	}
	return ""
}

// pendingKey is the file's own key for counting waiting edits: its lower-case path under the media
// root (the form EngineX's queue is matched by), so one track saved from different path forms counts once.
func pendingKey(file DeckRow, pending bool) string {
	if !pending {
		return ""
	}
	if k, err := mediaFile(file); err == nil {
		return strings.ToLower(k)
	}
	return strings.ToLower(fileKey(file))
}

// noteSavedLocked remembers a saved comment, shown at once by file path until EngineX's queue
// shows it (the browser's row number only for rows of this same file), and bumps rev. s.mu held.
// pendKey is pendingKey(file) when EngineX queued the edit, else "".
func (s *state) noteSavedLocked(file DeckRow, want, comment string, pendKey string) {
	pending := pendKey
	if s.overPath == nil || s.overPend == nil {
		s.overPath, s.overAt, s.overPend = map[string]string{}, map[string]time.Time{}, map[string]string{}
	}
	if len(s.overPath) < 2000 {
		if file.Path != "" {
			s.overPath[file.Path], s.overAt[file.Path], s.overPend[file.Path] = comment, time.Now(), pending
			s.overGen++
		}
		for i := range s.rows {
			if fileKey(s.rows[i]) == want {
				s.rows[i].Comment = comment
				if s.rows[i].Path != "" {
					s.overPath[s.rows[i].Path], s.overAt[s.rows[i].Path], s.overPend[s.rows[i].Path] = comment, time.Now(), pending
					s.overGen++
				}
			}
		}
	}
	s.rev++
}

func postEngineX(req map[string]any) (pending bool, err error) {
	body, _ := json.Marshal(req)
	code, status, ans, err := web.Do("POST", enginexURL, "application/json", body, 10*time.Second, 64<<10)
	if err != nil {
		return false, fmt.Errorf("EngineX didn't answer: %v", err)
	}
	var out struct {
		Pending bool   `json:"pending"`
		Error   string `json:"error"`
	}
	_ = json.NewDecoder(bytes.NewReader(ans)).Decode(&out)
	if code != 200 {
		if out.Error == "" {
			out.Error = status
		}
		if strings.Contains(strings.ToLower(out.Error), "busy") {
			return false, errors.New("the stick is busy with another edit right now. Nothing was saved: try again in a moment")
		}
		return false, fmt.Errorf("EngineX didn't save it: %s", out.Error)
	}
	return out.Pending, nil
}

func serve() error {
	// Keep the helper small on the deck: a soft memory ceiling (the GC works harder near it) and a
	// GC that runs a bit sooner than Go's default. Library indexes are the bulk of it.
	debug.SetMemoryLimit(48 << 20)
	debug.SetGCPercent(50)
	s := &state{dir: stateDir()}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	lock, err := lockState(s.dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	pid := os.Getpid()
	pidFile := filepath.Join(s.dir, "helper.pid")
	_ = os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644)
	defer func() {
		for _, f := range []string{pidFile, portFile()} {
			if b, err := os.ReadFile(f); err == nil && len(b) > 0 && strings.Fields(string(b) + " x")[0] == strconv.Itoa(pid) {
				os.Remove(f)
			}
		}
	}()
	local := &web.Server{Handler: s.localMux(), Mark: markHeader}
	quit := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	s.load()
	go func() {
		<-sig
		close(quit)
		s.pairFlushAll()
		local.Close()
	}()
	ln, _ := listen(quit, portRetry, tellPort)
	if ln == nil {
		return nil
	}
	return local.Serve(ln)
}

// stop signals the recorded PID, but only if that process is still this helper.
func stop() error {
	os.Remove(portFile())
	stopHelper(stateDir(), modID)
	return nil
}

// stopHelper ends the guard and the helper that wrote their process numbers in dir, if they still are id's.
func stopHelper(dir, id string) {
	stopGuard(dir, id)
	pidFile := filepath.Join(dir, "helper.pid")
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); runs(pid, id, "") {
		_ = syscall.Kill(pid, syscall.SIGTERM)
		gone := false
		for i := 0; i < 20; i++ {
			if syscall.Kill(pid, 0) != nil {
				gone = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !gone {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			time.Sleep(200 * time.Millisecond)
		}
	}
	os.Remove(pidFile)
}

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve()
	case "health":
		if err = health(); err == errWaiting || err == errSlow {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3) // it runs: start.sh leaves it running
		}
	case "stop":
		err = stop()
	default:
		fmt.Fprintln(os.Stderr, "usage: track-tags serve|health|stop")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// refreshQueued re-reads EngineX's queues (at most every 2 s), outside s.mu. One refresh at a time.
func (s *state) refreshQueued() {
	s.mu.Lock()
	stale := time.Since(s.qOverAt) > 2*time.Second
	s.mu.Unlock()
	if !stale {
		return
	}
	s.qMu.Lock()
	defer s.qMu.Unlock()
	s.mu.Lock()
	stale = time.Since(s.qOverAt) > 2*time.Second
	s.mu.Unlock()
	if !stale {
		return // another request just did it
	}
	// 0.19.18: the queue files are read again only when one changed (size / time, a drive came or went), or
	// when the last read left tracks without a known path (their library index may be ready now); and at least
	// every 30 s anyway (FAT sticks keep file times in 2 s steps, so a same-size rewrite could look unchanged).
	root := mediaRoot()
	stamp := queueStamp(root)
	s.mu.Lock()
	same := stamp == s.qStamp && s.qComplete && time.Since(s.qReadAt) < 30*time.Second
	s.mu.Unlock()
	if same {
		s.mu.Lock()
		s.qOverAt = time.Now()
		s.mu.Unlock()
		return
	}
	q, n, complete := queuedOverridesFull(root)
	s.mu.Lock()
	if n != s.qWaitN || !maps.Equal(q, s.qOver) {
		s.overGen++
	}
	s.qOver, s.qWaitN, s.qOverAt, s.qStamp, s.qComplete, s.qReadAt = q, n, time.Now(), stamp, complete, time.Now()
	s.mu.Unlock()
}

// queueStamp: every drive's EngineX queue file under root, by name, size and time ("" none).
func queueStamp(root string) string {
	ents, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var b strings.Builder
	for _, e := range ents {
		st, err := os.Lstat(filepath.Join(root, e.Name(), "Engine Library", "Database2", pendingFileName))
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "%s|%d|%d\n", e.Name(), st.Size(), st.ModTime().UnixNano())
	}
	return b.String()
}

// queuedOverridesFull: for every drive under root, the comment EngineX still has queued for each track
// (the last edit per track wins, as when EngineX applies them), keyed by the track's full file path
// in lower case (the deck looks paths up in lower case). n: the tracks with a queued edit, those without a known path
// included; complete: every queued edit got its path, and every queue could be read.
func queuedOverridesFull(root string) (out map[string]string, n int, complete bool) {
	out = map[string]string{}
	drives, err := pendingEdits(root)
	if err != nil {
		return out, 0, false
	}
	complete = true
	for _, d := range drives {
		if d.Error != "" {
			complete = false
		}
		ids := map[int64]bool{}
		for _, e := range d.Edits {
			ids[e.TrackID] = true
		}
		n += len(ids)
		for _, e := range d.Edits { // in queue order: later edits overwrite earlier ones
			if e.Path == "" {
				complete = false
				continue
			}
			full := root + "/" + d.Drive + "/" + strings.TrimPrefix(e.Path, "/")
			out[strings.ToLower(full)] = e.Comment
		}
	}
	return out, n, complete
}

func overrideSig(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(m[k]))
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// overridesLocked: every comment Engine doesn't have yet, by file, which of them wait for a replug, and how many tracks
// that is. 0.28.0: worked out again only when something it's made of changed (it was every second, for every waiting
// edit); a set that differs from the last one bumps rev. Under s.mu.
func (s *state) overridesLocked() (byFile map[string]string, waiting map[string]bool, n int) {
	now := time.Now()
	if s.ovByFile != nil && s.ovGen == s.overGen && now.Before(s.ovUntil) {
		return s.ovByFile, s.ovWaiting, s.ovN
	}
	// Which of them wait for a replug (a dot on their rows; "N waiting" by the clock): everything in
	// a queue, plus edits saved here that EngineX queued and its queue file doesn't show yet.
	waiting, n = map[string]bool{}, s.qWaitN
	counted := map[string]bool{}
	byFile = map[string]string{}
	until := now.Add(24 * time.Hour)
	for p, c := range s.overPath {
		end := s.overAt[p].Add(2 * time.Minute)
		if !now.Before(end) {
			delete(s.overPath, p)
			delete(s.overAt, p)
			delete(s.overPend, p)
			continue
		}
		if end.Before(until) {
			until = end
		}
		lp := strings.ToLower(p) // 0.19.18: paths go to the deck once, in lower case (was both forms)
		byFile[lp] = c
		if k := s.overPend[p]; k != "" {
			if _, queued := s.qOver[strings.ToLower(k)]; queued {
				s.overPend[p] = "" // the queue file shows it: from now on the queue alone counts
			} else {
				if !counted[k] {
					counted[k] = true
					n++
				}
				waiting[lp] = true
			}
		}
	}
	for p, c := range s.qOver {
		waiting[p] = true
		if _, fresh := byFile[p]; !fresh {
			byFile[p] = c
		}
	}
	s.ovByFile, s.ovWaiting, s.ovN, s.ovGen, s.ovUntil = byFile, waiting, n, s.overGen, until
	sigOf := map[string]string{}
	for p, c := range byFile {
		sigOf["c"+p] = c
	}
	for p := range waiting {
		sigOf["w"+p] = ""
	}
	if sig := overrideSig(sigOf); sig != s.overSig {
		s.overSig = sig
		s.rev++
		s.overRev = s.rev
	}
	return byFile, waiting, n
}

// configAnswer is GET /config's answer: {same: true} while the deck already has rev have. over: the overRev of the
// overrides the deck has (0.28.0); while that's still the current set they stay out of the answer.
// The queues and sticks are read without holding s.mu, so a slow stick can't hold up saves.
func (s *state) configAnswer(have int64, hasRev bool, over int64) (map[string]any, bool) {
	s.refreshQueued()
	s.refreshSticks(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	byFile, waiting, n := s.overridesLocked()
	// The deck names the rev it has: when nothing changed, a short answer (the QML parses every
	// answer on Engine's UI thread, and the full one holds every queued path).
	if hasRev && have == s.rev {
		return map[string]any{"rev": s.rev, "same": true, "waiting": n}, true
	}
	ans := map[string]any{"rev": s.rev, "config": s.cfg, "overRev": s.overRev, "waiting": n, "pairRev": s.pairRev}
	if over != s.overRev {
		ans["overrides"] = map[string]any{"byFile": byFile, "waiting": waiting}
	}
	if s.pairPick != nil {
		ans["pairPick"] = s.pairPick
	}
	if lk := s.deckLooksLocked(); lk != nil {
		ans["looks"] = lk // 0.16.0: each stick's tracks in that stick's colours ("" the deck's own)
		ans["looksRoot"] = strings.TrimSuffix(mediaRoot(), "/") + "/"
	}
	ans["mediaRoot"] = strings.TrimSuffix(mediaRoot(), "/") + "/"
	if why := s.netWhyLocked(); why != nil {
		ans["netWhy"] = why
	}
	ans["rbStamp"] = s.rbStamp // 0.26.0: another export or list of imported tracks: the deck asks for the rows again
	return ans, false
}

// noteDrives (0.19.3): the deck's list shows tracks on these drives. A drive not looked at yet gets its
// colours file read now (not at the next 2 s look) and its library index built in the background, so its
// colours and the deck stripes are there at once.
func (s *state) noteDrives(ds []string) {
	s.mu.Lock()
	if s.drivesSeen == nil {
		s.drivesSeen = map[string]bool{}
	}
	for d := range s.drivesSeen { // gone (ejected): looked at afresh when it comes back
		if s.sticks[d] == nil {
			delete(s.drivesSeen, d)
		}
	}
	var fresh []string
	unknown := false
	for _, d := range ds {
		d = strings.TrimSpace(d)
		if d == "" || !validDrive(d) || s.drivesSeen[d] {
			continue
		}
		fresh = append(fresh, d)
		if s.sticks[d] == nil {
			unknown = true
		}
	}
	s.mu.Unlock()
	if len(fresh) == 0 {
		return
	}
	if unknown {
		s.refreshSticks(true)
	}
	s.mu.Lock()
	for _, d := range fresh {
		if s.sticks[d] != nil {
			s.drivesSeen[d] = true
		}
	}
	s.mu.Unlock()
	for _, d := range fresh {
		dir := filepath.Join(mediaRoot(), d)
		go func() {
			idxMu.Lock()
			defer idxMu.Unlock()
			_, _ = idxGet(dir, false)
		}()
	}
}

// validOrder: o if it names every set 0..n-1 once (and there are 2+ sets), else nil (set order).
// cleanBlank: a blank block's share, half percent steps, 2-90 % (anything else: none).
// 0.21.5 (with one tinting group the blank blocks stopped near half the row): a blank block may take
// up to 90 % and both together 95 %, so one group can be as small as 5 % (the bar keeps every group >= 5 %).
const maxBlank, maxBlanks = 90.0, 95.0

func cleanBlank(v float64) float64 {
	v = math.Round(v*2) / 2
	if v < 2 || v > maxBlank {
		return 0
	}
	return v
}

func validOrder(o []int, n int, multi bool) []int {
	if !multi || len(o) != n {
		return nil
	}
	seen := make([]bool, n)
	for _, v := range o {
		if v < 0 || v >= n || seen[v] {
			return nil
		}
		seen[v] = true
	}
	return slices.Clone(o)
}
