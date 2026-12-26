package mods

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A Mod may add tiles of its own to the Control Center (#534). A tile is one of its qmlFiles, in the
// Mod's own folder of the overlay; the Control Center page draws the ones listed here after ours, each
// in a place of its own, so no Mod has to replace the page. An EngineX from before this ignores the entry.

// TileEntry is one "controlCenterTiles" entry of a manifest.
type TileEntry struct {
	File  string `json:"file"`            // a key of qmlFiles
	Order *int   `json:"order,omitempty"` // 0-99, small first; 50 without it
	Wide  bool   `json:"wide,omitempty"`  // two tiles wide, as stock's own wide ones
}

// Tile is a tile of the applied overlay, as the Control Center gets it.
type Tile struct {
	Mod  string `json:"mod"`
	File string `json:"file"` // name in EngineXMods/<mod>/
	// Sum makes the file's address in the running interface, which keeps what it has read, and also that an address could not be
	// read, until it restarts. In the overlay's manifest it is the digest of the content; ControlCenterTiles adds when the overlay
	// was made, so a tile that was asked for while its Mod was off is asked for anew once the Mod is on again.
	Sum  string `json:"sum"`
	Wide bool   `json:"wide,omitempty"`
}

const (
	maxModTiles      = 4 // of one Mod
	maxTiles         = 8 // on the page: every row more makes all tiles smaller
	maxTileBytes     = 64 << 10
	defaultTileOrder = 50
	modFilesDir      = "EngineXMods"
)

var (
	tileNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}\.qml$`)
	// For what blankQML returns: every white space there is a plain space.
	tileImportRE = regexp.MustCompile(`\bimport *["']`)
	tilePragmaRE = regexp.MustCompile(`\bpragma +Singleton\b`)
	tileWindowRE = regexp.MustCompile(`\b(?:Application)?Window *\{`)
	tileWordRE   = regexp.MustCompile(`(?:[\w$]|[^\x00-\x7f])+`)
	// The type a file beside the tile would be: Knob.qml and Knob.ui.qml are Knob.
	qmlFileRE  = regexp.MustCompile(`(?i)(?:\.ui)?\.qml$`)
	typeNameRE = regexp.MustCompile(`^(?:[A-Z]|[^\x00-\x7f])[^/]*$`)
)

// The rules for tiles, from the words of the entry to what is in the file, are written once more in docs/site/mods.js for the packer
// of the website. docs/mods/testdata/tile-parity.json holds the cases that both have to answer alike: a new rule gets one there.

// UnmarshalJSON reads mod.json. Go's decoder takes a key in any letters and no "order": 10.0; the browser does the opposite. So the
// tile entry is read here by its own rule. What is wrong with it is kept for ValidateMod, so the Mod stays in the list by its name.
func (m *Manifest) UnmarshalJSON(data []byte) error {
	type plain Manifest
	var keys map[string]json.RawMessage
	v := struct {
		*plain
		Tiles json.RawMessage `json:"controlCenterTiles"`
		Sound json.RawMessage `json:"headphoneSound"`
	}{plain: (*plain)(m)}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	m.Tiles, m.tilesErr = nil, exactKeys(keys, "controlCenterTiles")
	if m.tilesErr == nil {
		m.Tiles, m.tilesErr = parseTiles(keys["controlCenterTiles"])
	}
	m.HeadphoneSound, m.soundErr = false, exactKeysOf("headphoneSound", keys, "headphoneSound")
	if m.soundErr == nil {
		m.HeadphoneSound, m.soundErr = parseHeadphoneSound(keys["headphoneSound"])
	}
	return nil
}

// exactKeys refuses one of these keys written in other letters: one reader would see it, the other would not.
func exactKeys(keys map[string]json.RawMessage, names ...string) error {
	return exactKeysOf("controlCenterTiles", keys, names...)
}

func exactKeysOf(entry string, keys map[string]json.RawMessage, names ...string) error {
	for k := range keys {
		for _, name := range names {
			if k != name && strings.EqualFold(k, name) {
				return fmt.Errorf("%s: write %q, not %q", entry, name, k)
			}
		}
	}
	return nil
}

func parseTiles(raw json.RawMessage) ([]TileEntry, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	wrong := errors.New(`controlCenterTiles: expected a list of { "file": "Tile.qml" }`)
	var list []map[string]json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, wrong
	}
	var tiles []TileEntry
	for _, keys := range list {
		if keys == nil {
			return nil, wrong
		}
		if err := exactKeys(keys, "file", "order", "wide"); err != nil {
			return nil, err
		}
		var t TileEntry
		get := func(key string, v any) bool { return keys[key] == nil || json.Unmarshal(keys[key], v) == nil }
		if !get("file", &t.File) {
			return nil, wrong
		}
		var order *float64
		if !get("order", &order) || order != nil && (*order != math.Trunc(*order) || *order < 0 || *order > 99) {
			return nil, fmt.Errorf("controlCenterTiles: order of %q must be 0 to 99", t.File)
		}
		if order != nil {
			n := int(*order)
			t.Order = &n
		}
		if !get("wide", &t.Wide) {
			return nil, fmt.Errorf("controlCenterTiles: wide of %q must be true or false", t.File)
		}
		tiles = append(tiles, t)
	}
	return tiles, nil
}

// validateTiles checks the tile entries; validateQMLMapping has passed every file of m.QMLFiles before.
func validateTiles(modDir string, m *Manifest) error {
	if m.tilesErr != nil {
		return m.tilesErr
	}
	if len(m.Tiles) > maxModTiles {
		return fmt.Errorf("controlCenterTiles: at most %d tiles", maxModTiles)
	}
	seen := map[string]bool{}
	for _, t := range m.Tiles {
		dst, ok := m.QMLFiles[t.File]
		if !ok {
			return fmt.Errorf("controlCenterTiles: file %q is not in qmlFiles", t.File)
		}
		if seen[t.File] {
			return fmt.Errorf("controlCenterTiles: file %q is listed twice", t.File)
		}
		seen[t.File] = true
		own := modFilesDir + "/" + m.ID + "/"
		name, ok := strings.CutPrefix(dst, own)
		if !ok || !tileNameRE.MatchString(name) {
			return fmt.Errorf("controlCenterTiles: the target of %q must be %s<Name>.qml", t.File, own)
		}
		data, err := os.ReadFile(filepath.Join(modDir, t.File))
		if err != nil {
			return fmt.Errorf("controlCenterTiles: cannot read %q", t.File)
		}
		if err := checkTileQML(data); err != nil {
			return fmt.Errorf("controlCenterTiles: %q %w", t.File, err)
		}
		// The interface keeps every type it has read until it restarts: a second file could stay the old
		// one after an update while the tile is the new one.
		words := tileWords(blankQML(data))
		for src, other := range m.QMLFiles {
			if src == t.File {
				continue
			}
			other = filepath.ToSlash(filepath.Clean(other))
			if other == dst {
				return fmt.Errorf("controlCenterTiles: %q and %q have the same target", t.File, src)
			}
			base, ok := strings.CutPrefix(other, own)
			base = qmlFileRE.ReplaceAllString(base, "")
			if ok && typeNameRE.MatchString(base) && words[base] {
				return fmt.Errorf("controlCenterTiles: %q uses %s of the file %q: a tile is one file (use an inline component)", t.File, base, src)
			}
		}
	}
	return nil
}

// tileWords returns the names in blanked QML, without those after a dot: once per tile, whatever number of files the Mod has.
func tileWords(code []byte) map[string]bool {
	words := map[string]bool{}
	for _, at := range tileWordRE.FindAllIndex(code, -1) {
		if at[0] == 0 || code[at[0]-1] != '.' {
			words[string(code[at[0]:at[1]])] = true
		}
	}
	return words
}

func checkTileQML(data []byte) error {
	if len(data) > maxTileBytes {
		return fmt.Errorf("exceeds %d KiB limit", maxTileBytes>>10)
	}
	code := blankQML(data)
	for _, at := range tileImportRE.FindAllIndex(code, -1) {
		from := at[1]
		n := bytes.IndexByte(code[from:], code[from-1])
		if n < 0 || !bytes.HasPrefix(data[from:from+n], []byte("qrc:/")) {
			return errors.New("may import a path only from qrc:/")
		}
	}
	if bytes.Contains(code, []byte(`\u`)) {
		return errors.New(`may use \u only in a text`) // a name written so would pass the other checks
	}
	if tilePragmaRE.Match(code) {
		return errors.New("cannot be a singleton")
	}
	if tileWindowRE.Match(code) {
		return errors.New("cannot open a window: the screen has only one")
	}
	return nil
}

// blankQML returns QML of the same length with comments, what is in strings and every white space as spaces, so that a search finds
// code only. It splits the text as QML does: a // comment also ends at a carriage return and at U+2028 and U+2029.
func blankQML(data []byte) []byte {
	out := bytes.Clone(data)
	blank := func(from, to int) {
		for ; from < to && from < len(out); from++ {
			out[from] = ' '
		}
	}
	for i := 0; i < len(data); {
		rest := data[i:]
		end := len(data)
		switch b := data[i]; {
		case bytes.HasPrefix(rest, []byte("//")):
			if n := bytes.IndexAny(rest, "\n\r\u2028\u2029"); n >= 0 {
				end = i + n
			}
			blank(i, end)
		case bytes.HasPrefix(rest, []byte("/*")):
			if n := bytes.Index(rest[2:], []byte("*/")); n >= 0 {
				end = i + n + 4
			}
			blank(i, end)
		case b == '"' || b == '\'' || b == '`':
			j := i + 1
			for j < len(data) && data[j] != b {
				if data[j] == '\\' {
					j++
				}
				j++
			}
			blank(i+1, j)
			end = j + 1
		default:
			r, n := utf8.DecodeRune(rest)
			end = i + n
			if strings.ContainsRune(qmlSpaces, r) {
				blank(i, end)
			}
		}
		i = end
	}
	return out
}

// Everything QML or the browser takes for white space, by name: \s means one set in Go and another in JavaScript.
const qmlSpaces = "\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// overlayTiles lists the tiles of these Mods (sorted by ID) in the order the page shows them. owner is
// target file -> Mod ID after every Mod is staged: a tile whose file another Mod wrote over is left out. Two Mods can write one
// path in two spellings; the last by ID is the one whose file is there.
func overlayTiles(active []Mod, owner map[string]string) []Tile {
	type placed struct {
		Tile
		order int
	}
	var list []placed
	for _, mod := range active {
		for _, t := range mod.Tiles {
			dst := mod.QMLFiles[t.File]
			taken := mod.ID
			for f, id := range owner {
				if filepath.Clean(f) == filepath.Clean(dst) {
					taken = max(taken, id)
				}
			}
			if taken != mod.ID {
				log.Printf("mods: tile %s of %s left out: %s has a file in its place", t.File, mod.ID, taken)
				continue
			}
			data, err := os.ReadFile(filepath.Join(mod.Dir, t.File))
			if err != nil {
				continue
			}
			sum := sha256.Sum256(data)
			p := placed{Tile{Mod: mod.ID, File: filepath.Base(dst), Sum: hex.EncodeToString(sum[:6]), Wide: t.Wide}, defaultTileOrder}
			if t.Order != nil {
				p.order = *t.Order
			}
			list = append(list, p)
		}
	}
	slices.SortStableFunc(list, func(a, b placed) int { return a.order - b.order })
	var tiles []Tile
	for _, p := range list {
		tiles = append(tiles, p.Tile)
	}
	return tiles
}

// ControlCenterTiles returns the tiles the Control Center shows now: those of the applied overlay whose Mod
// is on and not quarantined. It looks at no drive and is safe for concurrent reads, as IsModEnabled is.
func (m *Manager) ControlCenterTiles() []Tile {
	data, err := os.ReadFile(filepath.Join(m.uiDir, "mods-overlay", "manifest.json"))
	var have OverlayManifest
	if err != nil || json.Unmarshal(data, &have) != nil || len(have.Tiles) == 0 {
		return nil
	}
	state := m.loadStateFile()
	if m.isSafeModeQuarantinedState(state) {
		return nil
	}
	var tiles []Tile
	for _, t := range have.Tiles {
		if ms := state.Mods[t.Mod]; ms.Enabled && !ms.Quarantined && len(tiles) < maxTiles {
			t.Sum += "-" + have.Generated
			tiles = append(tiles, t)
		}
	}
	return tiles
}
