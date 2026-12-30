package webui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/lighting"
)

// Only the light tag and named lighting markers are shared with paired players.
var lightMarker = lazyre.New(`\[licht:([a-z0-9][a-z0-9_-]{0,31})\]`)
var lightingUSBSlot = lazyre.New(` \(USB [0-9]+\)$`)

func oneLightTag(comment string) string {
	var tag string
	for _, match := range lightMarker.FindAllStringSubmatch(comment, -1) {
		if tag != "" && tag != match[1] {
			return ""
		}
		tag = match[1]
	}
	return tag
}

// lightLease is how long one request for lighting data keeps the library lookups on. Only the
// Maestro Mod's helper asks (GET /v1/enginex/clock?lights=1, ten times a second) and, while it does,
// this player asks the players it is paired with (GET /peer/decks?light=1). Without the Mod nothing
// asks, and a deck post opens no database.
const lightLease = 10 * time.Second

// A monotonic start, so a clock set by NTP neither ends a lease nor stretches it.
var lightEpoch = time.Now()

// askLights renews the lease: own for this player's helper, else for a paired player's. They are kept
// apart because only our own helper makes us ask the others; two players answering each other's
// question with the same question would keep both asking after the Mod is off.
func (sh *shadowState) askLights(own bool) {
	until := int64(time.Since(lightEpoch) + lightLease)
	if own {
		sh.lightOwnUntil.Store(until)
	} else {
		sh.lightPeerUntil.Store(until)
	}
}

func (sh *shadowState) lightsAskedHere() bool {
	return int64(time.Since(lightEpoch)) < sh.lightOwnUntil.Load()
}

func (sh *shadowState) lightsWanted() bool {
	return sh.lightsAskedHere() || int64(time.Since(lightEpoch)) < sh.lightPeerUntil.Load()
}

type lightLookup struct {
	path, key, tag string
	cues           []lighting.Marker
	retry          time.Time // when a lookup that found no library row runs again
	done, busy     bool
}

// lightTag is the lighting identity of the track on one of this player's own decks: "" while nobody
// asks for it, and until the lookup that a new track starts has answered (the next deck post has it).
func (sh *shadowState) lightTag(deck int, path, key string) (string, []lighting.Marker) {
	if !sh.lightsWanted() {
		return "", nil
	}
	return sh.cachedLightTag(&sh.lightCache, deck, path, key)
}

// cachedLightTag never reads a file or waits: the deck post that carries the playhead must not stand
// behind a slow USB stick. At most one lookup per deck and cache runs at a time.
func (sh *shadowState) cachedLightTag(cache *[5]*lightLookup, deck int, path, key string) (string, []lighting.Marker) {
	if deck < 1 || deck > 4 {
		return "", nil
	}
	sh.lightMu.Lock()
	defer sh.lightMu.Unlock()
	e := cache[deck]
	if e == nil {
		e = &lightLookup{}
		cache[deck] = e
	}
	if e.path != path || e.key != key {
		e.path, e.key, e.tag, e.cues, e.done, e.retry = path, key, "", nil, false, time.Time{}
	}
	if path == "" || e.busy || e.done && (e.retry.IsZero() || time.Now().Before(e.retry)) {
		return e.tag, e.cues
	}
	e.busy = true
	sh.lightPending.Add(1)
	go func() {
		defer sh.lightPending.Done()
		tag, cues, settled := sh.readLightTag(path)
		sh.lightMu.Lock()
		defer sh.lightMu.Unlock()
		e.busy = false
		if e.path != path || e.key != key {
			return // another track was loaded meanwhile: its own lookup follows
		}
		e.tag, e.cues, e.done, e.retry = tag, cues, true, time.Time{}
		if !settled {
			e.retry = time.Now().Add(5 * time.Second)
		}
	}()
	return e.tag, e.cues
}

// readLightTag reads the tag and named markers of file's row in its Engine library (read-only).
// settled is false when the row was not found or its cues could not be read.
func (sh *shadowState) readLightTag(path string) (tag string, cues []lighting.Marker, settled bool) {
	file := sh.lightingFile(path)
	lib := engineLibrary(file, sh.dataRoot, sh.mediaRoot)
	rel, err := filepath.Rel(lib, file)
	if err != nil {
		return "", nil, true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	for _, name := range []string{"m.db", "stm.db"} {
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(lib, "Database2", name)}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(100)")
		if err != nil {
			continue
		}
		var comment string
		var id int64
		err = db.QueryRowContext(ctx, `SELECT id,coalesce(substr(comment,1,4096),'') FROM Track WHERE path=? ORDER BY id DESC LIMIT 1`, filepath.ToSlash(rel)).Scan(&id, &comment)
		if err != nil {
			db.Close()
			continue
		}
		if tag = oneLightTag(comment); tag != "" {
			cues, err = libraryLightCues(ctx, db, id)
		}
		db.Close()
		return tag, cues, err == nil || errors.Is(err, sql.ErrNoRows)
	}
	return "", nil, false
}

func libraryLightCues(ctx context.Context, db *sql.DB, trackID int64) ([]lighting.Marker, error) {
	var track, pads, saved []byte
	err := db.QueryRowContext(ctx, `SELECT substr(trackData,1,4097),substr(quickCues,1,65537),substr(loops,1,65537)
		FROM PerformanceData WHERE trackId=? LIMIT 1`, trackID).Scan(&track, &pads, &saved)
	if err != nil {
		return nil, err
	}
	deck, err := enginedb.ParseDeckCuesAndLoops(track, pads, saved, 0)
	if err != nil {
		return nil, err
	}
	var markers []lighting.Marker
	add := func(label string, samples float64) {
		if code := lighting.CodeFromLabel(label); code != "" {
			markers = append(markers, lighting.Marker{AtMS: int(math.Round(samples * 1000 / deck.SampleRate)), Code: code})
		}
	}
	for _, cue := range deck.HotCues {
		if cue != nil {
			add(cue.Name, cue.Samples)
		}
	}
	for _, loop := range deck.Loops {
		if loop != nil {
			add(loop.Name, loop.StartSamples)
		}
	}
	return markers, nil
}

func (sh *shadowState) lightingFile(path string) string {
	file := path
	if rel, err := filepath.Rel(sh.mediaRoot, file); err == nil && filepath.IsLocal(rel) {
		volume, audio, ok := strings.Cut(rel, string(filepath.Separator))
		label := lightingUSBSlot.ReplaceAllString(volume, "")
		// A USB label can itself end in a slot-like suffix. Never substitute
		// another drive when the originally named mount is present.
		if ok && label != "" && label != volume && filepath.IsLocal(label) {
			if _, err := os.Stat(filepath.Join(sh.mediaRoot, volume)); os.IsNotExist(err) {
				if candidate := filepath.Join(sh.mediaRoot, label, audio); regularAudioFile(candidate) {
					file = candidate
				}
			}
		}
	}
	return file
}

// A peer playing a network track can report only its net URL. When this
// player owns the source volume, recover the lighting identity for the Mod
// clock only. Shadow audio copies and /peer/decks keep their original keys.
func (sh *shadowState) peerClockLighting(c *clockDeck, netPath, owner string) {
	if c.TrackKey != "" && c.LightTag != "" && len(c.LightCues) > 0 || owner == "" {
		return
	}
	rest, ok := strings.CutPrefix(netPath, "net://")
	host, _, _ := strings.Cut(rest, "/")
	if !ok || !strings.EqualFold(strings.Trim(host, "{}"), strings.Trim(owner, "{}")) {
		return
	}
	raw := netPathFile(netPath, sh.dataRoot, sh.mediaRoot)
	if raw == "" || !slices.Contains(shadowAudioExt, strings.ToLower(filepath.Ext(raw))) {
		return
	}
	file := sh.lightingFile(raw)
	st, err := os.Stat(file)
	if err != nil || !st.Mode().IsRegular() {
		return
	}
	key := fmt.Sprintf("library:%x", fnvSum(fmt.Sprintf("%s %d %d", netPath, st.Size(), st.ModTime().UnixNano())))
	tag, cues := sh.cachedLightTag(&sh.peerLightCache, c.Deck, file, key)
	if tag == "" || c.LightTag != "" && c.LightTag != tag {
		return
	}
	c.LightTag = tag
	if len(c.LightCues) == 0 {
		c.LightCues = cues
	}
	if c.TrackKey == "" {
		c.TrackKey = key
	}
}
