package mods

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/qmlpage"
)

// A Mod that changes a screen of Engine brings a whole copy of that screen's page, made of the page its author had. In the next
// version the page has moved on, and the copy takes back whatever was new in it, or no longer fits the pages around it: every such Mod
// had to be built anew for every version. So the copy is not used as it is. The interface pack knows its pages of all versions
// (packs/pages.json.gz, tools/ui-mod/page_history.py); the one the copy was made of says what the author has changed, and that goes
// onto the page of this version (internal/qmlpage). Two Mods that change the same page work together in the same way.

// carryRules goes up when the same Mod and the same pages may come out differently: the overlay of the version before is made anew.
const carryRules = "1"

// Carried says what became of a Mod's screens in this version.
type Carried struct {
	Pages int      `json:"pages"`          // screens that got the changes of this version
	Since string   `json:"since"`          // the oldest version one of them was made of
	Left  int      `json:"left,omitempty"` // changes of this version that are not in them: the Mod has changed the same thing
	AsIs  []string `json:"asIs,omitempty"` // screens that could not be read: they are used as the author wrote them
}

type pageVersion struct {
	V   string              `json:"v"`
	Sum uint32              `json:"sum"`
	E   [][]json.RawMessage `json:"e"`
}

type pageEntry struct {
	Old []pageVersion `json:"old"`
	Now string        `json:"now"`
}

// pages are the screens of this version and what is known of the older ones.
type pages struct {
	ui   string
	old  map[string]pageEntry
	read bool
}

const maxPageHistory = 32 << 20

func (p *pages) historyFile() string { return filepath.Join(p.ui, "packs", "pages.json.gz") }

func (p *pages) history(page string) pageEntry {
	if !p.read {
		p.read = true
		if err := p.load(); err != nil && !os.IsNotExist(err) {
			log.Printf("mods: the pages of older versions: %v", err)
		}
	}
	return p.old[page]
}

func (p *pages) load() error {
	f, err := os.Open(p.historyFile())
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(z, maxPageHistory+1))
	if err != nil {
		return err
	}
	if len(data) > maxPageHistory {
		return fmt.Errorf("larger than %d MiB", maxPageHistory>>20)
	}
	var h struct {
		V     int                  `json:"v"`
		Pages map[string]pageEntry `json:"pages"`
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return err
	}
	if h.V != 1 {
		return fmt.Errorf("version %d is not one this can read", h.V)
	}
	p.old = h.Pages
	return nil
}

// now is the page of this version, or "" for one that is Engine's own and that nobody told us about.
func (p *pages) now(page string) string {
	if !isSafeRelPath(page) {
		return ""
	}
	if data, err := os.ReadFile(filepath.Join(p.ui, "packs", "en", filepath.FromSlash(page))); err == nil {
		return string(data)
	}
	return p.history(page).Now
}

// versions are all texts the page has had, the oldest first and the one of today last, with their names.
func (p *pages) versions(page, now string) (texts, names []string) {
	lines := strings.SplitAfter(now, "\n")
	if n := len(lines); lines[n-1] == "" {
		lines = lines[:n-1]
	}
	for _, v := range p.history(page).Old {
		if text, ok := v.text(lines); ok {
			texts, names = append(texts, text), append(names, v.V)
		}
	}
	return append(texts, now), append(names, "")
}

func (v pageVersion) text(now []string) (string, bool) {
	var b strings.Builder
	at := 0
	for _, e := range v.E {
		var from, to int
		var text string
		if len(e) != 3 || json.Unmarshal(e[0], &from) != nil || json.Unmarshal(e[1], &to) != nil || json.Unmarshal(e[2], &text) != nil ||
			from < at || to < from || to > len(now) {
			return "", false
		}
		for _, l := range now[at:from] {
			b.WriteString(l)
		}
		b.WriteString(text)
		at = to
	}
	for _, l := range now[at:] {
		b.WriteString(l)
	}
	return b.String(), crc32.ChecksumIEEE([]byte(b.String())) == v.Sum
}

// ownPage: a page of the Mod itself (its panel, a tile, a keyboard), not one of Engine's.
func ownPage(dst string) bool {
	dst = filepath.ToSlash(dst)
	return strings.HasPrefix(dst, modFilesDir+"/") || strings.HasPrefix(dst, "keyboard_layouts/")
}

// carry gives a Mod's copy of a page with what is new in this version. top is the page it goes onto when it is not that of the pack:
// the one another Mod has already changed. shared says that the changes of both are in it.
func (p *pages) carry(mod Mod, dst string, theirs, top string, into *Carried) (text string, shared bool) {
	now := p.now(dst)
	if now == "" {
		return theirs, false
	}
	versions, names := p.versions(dst, now)
	i := qmlpage.Nearest(theirs, versions)
	if top == "" {
		if top = now; i == len(versions)-1 {
			return theirs, false // made for this very version
		}
	}
	out, report, err := qmlpage.Carry(versions[i], theirs, top, versions...)
	if err != nil {
		log.Printf("mods: %s: %s stays as its author wrote it: %v", mod.ID, dst, err)
		into.AsIs = append(into.AsIs, filepath.Base(dst))
		return theirs, false
	}
	if i < len(versions)-1 {
		into.Pages++
		if into.Since == "" || olderPage(names[i], into.Since) {
			into.Since = names[i]
		}
	}
	into.Left += len(report.Left)
	if report.Carried > 0 || len(report.Left) > 0 {
		log.Printf("mods: %s: %s was made of %s: %d changes since then are in it, %d are not%s", mod.ID, dst, cmpOr(names[i], "this version"), report.Carried, len(report.Left), listOf(report.Left))
	}
	return out, true
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func listOf(left []string) string {
	if len(left) == 0 {
		return ""
	}
	if len(left) > 8 {
		left = append(slices.Clone(left[:8]), "…")
	}
	return " (" + strings.Join(left, "; ") + ")"
}

// olderPage: "official" comes before every version of ours, "5.4.0.4 r2" before "5.4.0.5".
func olderPage(a, b string) bool {
	number := func(v string) (out [6]int) {
		v, again, _ := strings.Cut(v, " r")
		fmt.Sscanf(v, "%d.%d.%d.%d.%d", &out[0], &out[1], &out[2], &out[3], &out[4])
		fmt.Sscanf(again, "%d", &out[5])
		return out
	}
	x, y := number(a), number(b)
	return slices.Compare(x[:], y[:]) < 0
}

// input is what a page of the overlay is made of: the page of this version, the pages of the older ones, and each Mod's file for it in
// the order in which they go on. The same input is the same page.
func (p *pages) input(dst string, files []string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", carryRules)
	if !ownPage(dst) {
		if data, err := os.ReadFile(filepath.Join(p.ui, "packs", "en", filepath.FromSlash(dst))); err == nil {
			h.Write(data)
		}
		h.Write([]byte{0})
		if data, err := os.ReadFile(p.historyFile()); err == nil {
			h.Write(data)
		}
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "\x00%d\x00", len(data))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sumOf(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// packID names the installed interface pack.
func (m *Manager) packID() string {
	data, _ := os.ReadFile(filepath.Join(m.uiDir, ".pack-id"))
	return strings.TrimSpace(string(data))
}

// markPack notes for engine-ui-guard which interface pack the Mods' screens are made for. While the note names the installed one, the
// guard has nothing to do; an ordinary start writes nothing.
func (m *Manager) markPack() {
	file, id := filepath.Join(m.uiDir, ".mods-pack-id"), m.packID()
	if had, err := os.ReadFile(file); id == "" || err == nil && strings.TrimSpace(string(had)) == id {
		return
	}
	if err := os.WriteFile(file, []byte(id+"\n"), 0644); err != nil {
		log.Printf("mods: %v", err)
	}
}

// lockOverlay keeps two processes from building the overlay at the same time: engine-ui-guard builds it before Engine starts, and the
// console's service at about the same moment. It gives up waiting after a while; then the other one is hung, and its lock means nothing.
func (m *Manager) lockOverlay() func() {
	if os.MkdirAll(m.uiDir, 0755) != nil {
		return func() {}
	}
	f, err := os.OpenFile(filepath.Join(m.uiDir, ".mods.lock"), os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return func() {}
	}
	for end := time.Now().Add(20 * time.Second); syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	return func() { f.Close() }
}
