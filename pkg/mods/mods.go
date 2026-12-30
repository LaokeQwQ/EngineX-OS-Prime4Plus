// Package mods provides USB-drive plug-and-play mod loader functionality,
// including discovery, security validation, state management, QML overlay
// injection, and safe-mode quarantine isolation.
package mods

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/internal/qmlpage"
)

// Manifest defines the metadata and files of an external mod on a USB drive.
type Manifest struct {
	compatFields
	Category    string            `json:"category,omitempty"`
	Homepage    string            `json:"homepage,omitempty"`
	Official    bool              `json:"official,omitempty"`
	ID          string            `json:"id"`                 // only [a-zA-Z0-9._-]
	Name        string            `json:"name"`               // display name
	Version     string            `json:"version"`            // version string
	Author      string            `json:"author"`             // author
	Description string            `json:"description"`        // description
	QMLFiles    map[string]string `json:"qmlFiles,omitempty"` // mod relative path -> qrc target relative path
	Assets      map[string]string `json:"assets,omitempty"`   // mod relative path -> safe data target relative path
	Script      string            `json:"script,omitempty"`   // optional user script relative path
	Tiles       []TileEntry       `json:"controlCenterTiles,omitempty"`
	tilesErr    error             // why the entry cannot be read
	// HeadphoneSound: the Mod asks to play into the headphones (sound.go).
	HeadphoneSound bool  `json:"headphoneSound,omitempty"`
	soundErr       error // why the entry cannot be read
}

// Mod represents a discovered mod along with its runtime and validation status.
type Mod struct {
	compatErr   *CompatibilityError
	compatHost  string
	Category    string            `json:"category,omitempty"`
	Homepage    string            `json:"homepage,omitempty"`
	Official    bool              `json:"official,omitempty"`
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Author      string            `json:"author"`
	Description string            `json:"description"`
	Drive       string            `json:"drive"`
	Enabled     bool              `json:"enabled"`
	Valid       bool              `json:"valid"`
	Error       string            `json:"error"`
	QMLCount    int               `json:"qmlCount"`
	QMLFiles    map[string]string `json:"qmlFiles,omitempty"`
	Assets      map[string]string `json:"assets,omitempty"`
	Script      string            `json:"script,omitempty"`
	Tiles       []TileEntry       `json:"controlCenterTiles,omitempty"`
	Dir         string            `json:"-"`
	Quarantined bool              `json:"quarantined,omitempty"`
	// HiddenBy names the Mods whose files stand where some of this one's should be: Engine shows theirs.
	HiddenBy []string `json:"hiddenBy,omitempty"`
	// Carried: its screens are made of an older version and have the changes of this one (carry.go).
	Carried *Carried `json:"carried,omitempty"`
	// HeadphoneSound: it asks to play into the headphones; Sound is what the DJ has set, nil before the first time.
	HeadphoneSound bool      `json:"headphoneSound,omitempty"`
	Sound          *ModSound `json:"sound,omitempty"`
	// SoundWaits: it is allowed, and as many Mods as there is room for play already.
	SoundWaits bool `json:"soundWaits,omitempty"`
}

// ModState tracks whether an individual mod is enabled or quarantined.
type ModState struct {
	ForcedHost  string `json:"forcedCompatibilityHost,omitempty"`
	Enabled     bool   `json:"enabled"`
	Quarantined bool   `json:"quarantined"`
	// For a mod on a removable drive: the drive and the content it was enabled with. It stays
	// enabled only while both still match; anything else needs enabling again.
	Source string `json:"source,omitempty"`
	Digest string `json:"digest,omitempty"`
	// The headphones (sound.go). It stays when the Mod is switched off or updated, and goes with the Mod.
	Sound *ModSound `json:"sound,omitempty"`
}

// State persists the mod states to mods-state.json.
type State struct {
	SafeModeQuarantined bool                `json:"safeModeQuarantined,omitempty"`
	Mods                map[string]ModState `json:"mods"`
}

// OverlayManifest records the applied mods and files in mods-overlay.
type OverlayManifest struct {
	Generated string            `json:"generated"`
	Mods      []string          `json:"mods"`
	Files     []string          `json:"files"`
	Sources   map[string]string `json:"sources,omitempty"` // target file -> mod ID
	Tiles     []Tile            `json:"tiles,omitempty"`   // for the Control Center, in its order

	PackID  string               `json:"packId,omitempty"`  // the interface pack the pages were made for
	Made    map[string][2]string `json:"made,omitempty"`    // target file -> digest of what it was made of, digest of the file
	Carried map[string]*Carried  `json:"carried,omitempty"` // mod ID -> what became of its screens in this version
	Shared  []string             `json:"shared,omitempty"`  // screens with the changes of more than one Mod
}

// Manager coordinates discovery, validation, state, and overlay generation.
type Manager struct {
	host      func() modHost
	mediaRoot string
	uiDir     string
	soundDir  string // the pipes of the Mods that may play into the headphones
	mu        *sync.Mutex
	runScript func(Mod, string) error
	paused    func() bool // Mods are on hold (HoldWhile)
}

// HoldWhile: as long as paused says so no Mod starts, whatever asks for it: its switch, an update, or the end of a quarantine. It is kept as
// switched on, and StartEnabled starts it when the hold is over.
func (m *Manager) HoldWhile(paused func() bool) { m.paused = paused }

var managerMu sync.Mutex

func (m *Manager) lifecycle(mod Mod, action string) error {
	if action == "start" {
		if m.paused != nil && m.paused() {
			log.Printf("mods: %s: not started, Mods are on hold", mod.ID)
			return nil
		}
		m.soundBeforeStart(mod)
	}
	if mod.Script == "" {
		return nil
	}
	if m.runScript != nil {
		return m.runScript(mod, action)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// stream-sync runs SCHED_IDLE, nice 19, pinned to the background CPU, with the idle I/O class
	// and in enginex-background.slice; mod daemons must not inherit that (scope.go), nor its
	// environment with cloud credentials and Go limits (env.go).
	env := append(modScriptEnv(mod, action), m.soundEnv(mod)...)
	err := runModScript(ctx, mod, action, env, func(cmd *exec.Cmd) {
		// Own process group: a timeout kills the script's children too, not just sh.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = time.Second
	})
	if err != nil {
		return fmt.Errorf("mod %s %s: %w", mod.ID, action, err)
	}
	return nil
}

func logScopeFallback(id string, why []byte) {
	log.Printf("mods: %s: no scope of its own (%s); started from stream-sync's group", id, why)
}

// StartEnabled runs the "start" script of every enabled, valid, non-quarantined mod; used at boot
// because the enabled flag survives reboots but the daemons do not. Failures are logged only.
func (m *Manager) StartEnabled() {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.discoverLocked()
	if err != nil {
		log.Printf("mods: start enabled: %v", err)
		return
	}
	// The very first Engine process can precede this service. This is
	// service-side reconciliation, not a substitute for the early boot gate.
	state := m.loadStateLocked()
	dirty := false
	for _, mod := range list {
		ms := state.Mods[mod.ID]
		if ms.Enabled && !mod.Valid && mod.compatErr != nil && (mod.Drive == "internal" || approvedContent(ms, mod.Drive, mod.Dir)) {
			log.Printf("mods: boot: skipping %s: %v", mod.ID, mod.compatErr)
			ms.Enabled = false
			ms.Quarantined = true
			ms.ForcedHost = ""
			state.Mods[mod.ID] = ms
			dirty = true
		}
	}
	if dirty {
		if err := m.saveStateLocked(state); err != nil {
			log.Printf("mods: saving compatibility quarantine: %v", err)
		}
	}
	// Reconcile mods-overlay unconditionally: drops stale replay inputs from
	// removed/incompatible mods and rebuilds overlays for compatible enabled mods
	// after a firmware version upgrade cleared ui/mods-overlay. Keep activePackDir
	// empty so an old firmware pack's backup is never restored over a new pack.
	if err := m.applyActiveOverlayLocked(""); err != nil {
		log.Printf("mods: rebuilding compatible overlay: %v", err)
	}
	for _, mod := range list {
		if mod.Enabled && mod.Valid && !mod.Quarantined && mod.Script != "" {
			if err := m.lifecycle(mod, "start"); err != nil {
				log.Printf("mods: %v", err)
			}
		}
	}
}

// StopEnabled runs the "stop" script of every enabled, valid, non-quarantined mod
// without changing its enabled flag (used when Performance mode pauses third-party
// mods so returning to Standard resumes them cleanly).
func (m *Manager) StopEnabled() {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.discoverLocked()
	if err != nil {
		log.Printf("mods: stop enabled: %v", err)
		return
	}
	for _, mod := range list {
		if mod.Enabled && mod.Valid && !mod.Quarantined && mod.Script != "" {
			if err := m.lifecycle(mod, "stop"); err != nil {
				log.Printf("mods: %v", err)
			}
		}
	}
}

// A manifest is a small JSON file; discovery reads at most this much of one, and looks at no more
// than maxModCandidates directories per mods folder.
const (
	maxManifestBytes  = 64 << 10
	maxModCandidates  = 256
	errManifestTooBig = "manifest larger than 64 KiB"
)

// readManifestFile reads a manifest only if it is a regular file (not a link, device or pipe) of at
// most maxManifestBytes. O_NONBLOCK keeps the open itself from waiting on anything but a file.
func readManifestFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", filepath.Base(path))
	}
	if st.Size() > maxManifestBytes {
		return nil, errors.New(errManifestTooBig)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxManifestBytes+1))
	if err == nil && len(data) > maxManifestBytes {
		return nil, errors.New(errManifestTooBig)
	}
	return data, err
}

// maxModDigestBytes bounds the content hashed for a mod on a removable drive; a larger one is
// installed through the console instead.
const (
	maxModDigestBytes   = 256 << 20
	maxModDigestEntries = 4096 // includes the root and all non-regular entries
	maxModDigestDepth   = 32
	maxModDigestCache   = 256
)

var errModEntries = errors.New("mod directory entry limit exceeded")

// readBoundedEntries owns and closes the directory handle before recursion.
// Reading one sentinel detects overflow without allocating an entire directory.
// Failing closed avoids filesystem-order-dependent subsets when over budget.
func readBoundedEntries(f *os.File, limit int) ([]os.DirEntry, error) {
	defer f.Close()
	entries, err := f.ReadDir(limit + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(entries) > limit {
		return nil, errModEntries
	}
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

func boundedDir(path string, limit int) ([]os.DirEntry, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return readBoundedEntries(f, limit)
}

// modDigest hashes a mod folder's complete content: every path, its type and its bytes, links
// by their target, without following them. Even a rewrite with the same size, inode and
// restored mtime invalidates the Linux cache through ctime.
func modDigest(dir string) (string, error) {
	return modDigestBounded(dir, maxModDigestEntries, maxModDigestDepth)
}

func modDigestBounded(dir string, entryLimit, depthLimit int) (string, error) {
	type file struct {
		rel  string
		info fs.FileInfo
	}
	var files []file
	var total int64
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	remaining := entryLimit - 1 // the root
	var visit func(string, int) error
	visit = func(rel string, depth int) error {
		if depth > depthLimit {
			return errors.New("mod directory depth limit exceeded")
		}
		info, err := root.Lstat(rel)
		if err != nil {
			return err
		}
		files = append(files, file{rel, info})
		if info.Mode().IsRegular() {
			if info.Size() > maxModDigestBytes-total {
				return fmt.Errorf("content larger than %d MiB", maxModDigestBytes>>20)
			}
			total += info.Size()
		}
		if !info.IsDir() {
			return nil
		}
		f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		children, err := readBoundedEntries(f, remaining)
		if err != nil {
			return err
		}
		// Reserve all children before descending: siblings consume the same budget.
		remaining -= len(children)
		for _, e := range children {
			if err := visit(filepath.Join(rel, e.Name()), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(".", 0); err != nil {
		return "", err
	}
	sig := sha256.New()
	for _, f := range files {
		dev, ino, ctimSec, ctimNsec := statSignature(f.info)
		fmt.Fprintf(sig, "%q %v %d %d %d %d %d %d\n", f.rel, f.info.Mode(), f.info.Size(), f.info.ModTime().UnixNano(), dev, ino, ctimSec, ctimNsec)
	}
	key := hex.EncodeToString(sig.Sum(nil))
	digestCacheMu.Lock()
	if c, ok := digestCache[dir]; ok && c.sig == key {
		digestCacheMu.Unlock()
		return c.digest, nil
	}
	digestCacheMu.Unlock()
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%q %v\n", f.rel, f.info.Mode().Type())
		switch {
		case f.info.Mode().IsRegular():
			fh, err := root.OpenFile(f.rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
			if err != nil {
				return "", err
			}
			current, err := fh.Stat()
			if err != nil || !os.SameFile(f.info, current) || !current.Mode().IsRegular() || current.Size() != f.info.Size() {
				fh.Close()
				return "", errors.New("mod content changed while hashing")
			}
			n, err := io.Copy(h, io.LimitReader(fh, f.info.Size()+1))
			fh.Close()
			if err != nil {
				return "", err
			}
			if n != f.info.Size() {
				return "", errors.New("mod content changed while hashing")
			}
			fmt.Fprintf(h, "%d\n", n)
		case f.info.Mode()&fs.ModeSymlink != 0:
			target, err := root.Readlink(f.rel)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "%q\n", target)
		}
	}
	d := hex.EncodeToString(h.Sum(nil))
	digestCacheMu.Lock()
	if _, exists := digestCache[dir]; !exists && len(digestCache) >= maxModDigestCache {
		// Eviction only costs a rehash; it must never confer approval.
		for old := range digestCache {
			delete(digestCache, old)
			break
		}
	}
	digestCache[dir] = digestEntry{key, d}
	digestCacheMu.Unlock()
	return d, nil
}

type digestEntry struct{ sig, digest string }

var (
	digestCacheMu sync.Mutex
	digestCache   = map[string]digestEntry{}
)

// approvedContent: the removable mod in dir is the one enabled, from the same drive.
func approvedContent(ms ModState, drive, dir string) bool {
	if ms.Digest == "" || ms.Source != drive {
		return false
	}
	d, err := modDigest(dir)
	return err == nil && d == ms.Digest
}

// NewManager creates a mod manager operating on the given media and UI directories.
func NewManager(mediaRoot, uiDir string) *Manager {
	return &Manager{
		host:      detectModHost,
		mediaRoot: mediaRoot,
		uiDir:     uiDir,
		soundDir:  soundDirFor(uiDir),
		mu:        &managerMu,
	}
}

// Reading a Mod means reading every QML file it names, for every Mod on every drive, with the manager's lock held and before
// anybody switched one on. So its size is looked at first. The largest Mod in docs/mods/packages names 22 files, 0.7 MiB.
const (
	maxModFiles          = 512
	maxModQMLBytes       = 8 << 20
	maxModAssetBytes     = 16 << 20
	maxOverlayCopyBytes  = 512 << 10 // one QML source
	maxModAssetFileBytes = 4 << 20   // one keyboard asset
	// Of all Mods on one removable drive; each file also counts for modFileCost, because opening one takes time too.
	maxDriveModBytes = 32 << 20
	modFileCost      = 16 << 10
)

func (m *Manifest) fileCount() int { return len(m.QMLFiles) + len(m.Assets) }

// checkModSize refuses a Mod that names too much, by the sizes alone. A file that is named twice is read twice. What is wrong
// with a single file is left to the checks after it.
func checkModSize(modDir string, m *Manifest) error {
	if m.fileCount() > maxModFiles {
		return fmt.Errorf("names too many files: %d, at most %d", m.fileCount(), maxModFiles)
	}
	qml, assets := mappedBytes(modDir, m)
	if qml > maxModQMLBytes {
		return fmt.Errorf("QML files exceed %d MiB in all", maxModQMLBytes>>20)
	}
	if assets > maxModAssetBytes {
		return fmt.Errorf("assets exceed %d MiB in all", maxModAssetBytes>>20)
	}
	return nil
}

// byPage says which file of a Mod each place of the interface gets. A Mod may name two for one place (the packer only advises
// against it): the one whose name comes later is there.
func (m *Mod) byPage() map[string]string {
	of := map[string]string{}
	for _, files := range []map[string]string{m.QMLFiles, m.Assets} {
		for _, src := range slices.Sorted(maps.Keys(files)) {
			of[filepath.ToSlash(filepath.Clean(files[src]))] = src
		}
	}
	return of
}

func mappedBytes(modDir string, m *Manifest) (qml, assets int64) {
	sum := func(files map[string]string) (n int64) {
		for src := range files {
			if !isSafeRelPath(src) {
				continue
			}
			if st, err := os.Stat(filepath.Join(modDir, src)); err == nil && st.Mode().IsRegular() {
				n += st.Size()
			}
		}
		return n
	}
	return sum(m.QMLFiles), sum(m.Assets)
}

var idPattern = lazyre.New(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// ValidateMod performs strict security validation on the mod manifest and files.
func ValidateMod(modDir string, m *Manifest) error {
	if m == nil {
		return errors.New("nil manifest")
	}
	if !idPattern.MatchString(m.ID) {
		return fmt.Errorf("invalid mod ID %q: must match ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$", m.ID)
	}

	if err := m.compatFields.check(nil); err != nil {
		return err
	}
	evalModDir, err := filepath.EvalSymlinks(modDir)
	if err != nil {
		return fmt.Errorf("cannot resolve mod directory: %w", err)
	}

	if len(m.QMLFiles) == 0 && len(m.Assets) == 0 && m.Script == "" {
		return errors.New("mod must define at least one QML file or script")
	}

	if err := checkModSize(modDir, m); err != nil {
		return err
	}
	for src, dst := range m.QMLFiles {
		if err := validateQMLMapping(modDir, evalModDir, src, dst); err != nil {
			return err
		}
	}
	if err := validateTiles(modDir, m); err != nil {
		return err
	}
	if m.soundErr != nil {
		return m.soundErr
	}
	for src, dst := range m.Assets {
		if err := validateAssetMapping(modDir, evalModDir, src, dst); err != nil {
			return err
		}
	}

	if m.Script != "" {
		if err := validateScript(modDir, evalModDir, m.Script); err != nil {
			return err
		}
	}

	return nil
}

func validateAssetMapping(modDir, evalModDir, src, dst string) error {
	if !isSafeRelPath(src) || !isSafeRelPath(dst) {
		return fmt.Errorf("insecure asset mapping %q -> %q", src, dst)
	}
	if !strings.HasPrefix(filepath.ToSlash(dst), "keyboard_layouts/") {
		return fmt.Errorf("asset destination %q must be under keyboard_layouts", dst)
	}
	if strings.HasPrefix(filepath.Base(filepath.ToSlash(dst)), ".") {
		return fmt.Errorf("asset destination %q is hidden", dst)
	}
	if strings.HasPrefix(filepath.ToSlash(dst), "keyboard_layouts/en_US/") {
		return fmt.Errorf("keyboard Mods cannot replace the stock English layout")
	}
	fullSrc := filepath.Join(modDir, src)
	evalSrc, err := filepath.EvalSymlinks(fullSrc)
	if err != nil {
		return fmt.Errorf("asset source %q cannot be resolved: %w", src, err)
	}
	rel, err := filepath.Rel(evalModDir, evalSrc)
	if err != nil || strings.HasPrefix(rel, "..") || rel == ".." || filepath.IsAbs(rel) {
		return fmt.Errorf("asset source %q escapes mod directory via symlink", src)
	}
	st, err := os.Stat(evalSrc)
	if err != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("asset source %q is not a regular file", src)
	}
	if st.Size() == 0 || st.Size() > maxModAssetFileBytes {
		return fmt.Errorf("asset source %q has invalid size %d", src, st.Size())
	}
	return nil
}

func isSafeRelPath(p string) bool {
	if p == "" {
		return false
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return false
	}
	clean := filepath.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "..\\") {
		return false
	}
	slash := filepath.ToSlash(p)
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

func validateQMLMapping(modDir, evalModDir, src, dst string) error {
	if !isSafeRelPath(src) {
		return fmt.Errorf("insecure QML source path %q: must be a relative path without '..'", src)
	}
	if !isSafeRelPath(dst) {
		return fmt.Errorf("insecure QML destination path %q: must be a relative path without '..'", dst)
	}
	if !strings.HasSuffix(strings.ToLower(dst), ".qml") {
		return fmt.Errorf("QML destination path %q must end with .qml", dst)
	}

	fullSrc := filepath.Join(modDir, src)
	evalSrc, err := filepath.EvalSymlinks(fullSrc)
	if err != nil {
		return fmt.Errorf("QML source file %q cannot be resolved: %w", src, err)
	}

	rel, err := filepath.Rel(evalModDir, evalSrc)
	if err != nil || strings.HasPrefix(rel, "..") || rel == ".." || filepath.IsAbs(rel) {
		return fmt.Errorf("QML source file %q escapes mod directory via symlink", src)
	}

	st, err := os.Stat(evalSrc)
	if err != nil {
		return fmt.Errorf("cannot stat QML source file %q: %w", src, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("QML source file %q is not a regular file", src)
	}
	if st.Size() == 0 {
		return fmt.Errorf("QML source file %q is empty", src)
	}
	if st.Size() > maxOverlayCopyBytes {
		return fmt.Errorf("QML source file %q exceeds 512 KiB limit (%d bytes)", src, st.Size())
	}

	content, err := os.ReadFile(evalSrc)
	if err != nil {
		return fmt.Errorf("cannot read QML source file %q: %w", src, err)
	}
	if !utf8.Valid(content) {
		return fmt.Errorf("QML source file %q is not valid UTF-8", src)
	}
	if err := qmlpage.Balanced(string(content)); err != nil {
		return fmt.Errorf("QML source file %q has invalid syntax: %w", src, err)
	}

	return nil
}

func validateScript(modDir, evalModDir, script string) error {
	if !isSafeRelPath(script) {
		return fmt.Errorf("insecure script path %q: must be a relative path without '..'", script)
	}
	fullScript := filepath.Join(modDir, script)
	evalScript, err := filepath.EvalSymlinks(fullScript)
	if err == nil {
		rel, err := filepath.Rel(evalModDir, evalScript)
		if err != nil || strings.HasPrefix(rel, "..") || rel == ".." || filepath.IsAbs(rel) {
			return fmt.Errorf("script %q escapes mod directory via symlink", script)
		}
		st, err := os.Stat(evalScript)
		if err == nil && !st.Mode().IsRegular() {
			return fmt.Errorf("script %q is not a regular file", script)
		}
	} else {
		return fmt.Errorf("cannot resolve script %q: %w", script, err)
	}
	return nil
}

// Discover scans all drives under mediaRoot for valid and invalid mods.
func (m *Manager) Discover() ([]Mod, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	list, err := m.discoverLocked()
	have, _ := readOverlayManifest(filepath.Join(m.uiDir, "mods-overlay"))
	markHidden(list, have.Shared)
	for i := range list {
		if list[i].Enabled && slices.Contains(have.Mods, list[i].ID) {
			list[i].Carried = have.Carried[list[i].ID]
		}
	}
	return list, err
}

// markHidden tells each Mod that runs which others have put a file in the place of one of its own (the last by ID wins,
// applyActiveOverlayLocked). Without it the DJ switches a Mod on and never learns why there is nothing to see. A screen that has the
// changes of all of them hides none.
func markHidden(list []Mod, shared []string) {
	var on []int
	for i, mod := range list {
		if mod.Enabled && mod.Valid && !mod.Quarantined {
			on = append(on, i)
		}
	}
	slices.SortFunc(on, func(a, b int) int { return strings.Compare(list[a].ID, list[b].ID) })
	owner := map[string]int{}
	files := func(i int, each func(string)) {
		for _, of := range []map[string]string{list[i].QMLFiles, list[i].Assets} {
			for _, dst := range of {
				each(filepath.Clean(dst))
			}
		}
	}
	for _, i := range on {
		files(i, func(dst string) { owner[dst] = i })
	}
	for _, i := range on {
		files(i, func(dst string) {
			if by := owner[dst]; by != i && !slices.Contains(shared, dst) && !slices.Contains(list[i].HiddenBy, list[by].Name) {
				list[i].HiddenBy = append(list[i].HiddenBy, list[by].Name)
			}
		})
		slices.Sort(list[i].HiddenBy)
	}
}

func (m *Manager) discoverLocked() ([]Mod, error) {
	host := sync.OnceValue(m.host)
	state := m.loadStateLocked()
	quarantined := m.isSafeModeQuarantinedLocked(state)

	var result []Mod
	seenIDs := make(map[string]bool)

	var entries []os.DirEntry
	if m.mediaRoot != "" {
		var err error
		entries, err = boundedDir(m.mediaRoot, maxModCandidates)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}

	type source struct {
		drive string
		paths []string
	}
	sources := []source{{"internal", []string{filepath.Join(filepath.Dir(m.uiDir), "mods")}}}
	for _, driveEntry := range entries {
		driveName := driveEntry.Name()
		drivePath := filepath.Join(m.mediaRoot, driveName)
		fi, err := os.Stat(drivePath)
		if err != nil || !fi.IsDir() {
			continue
		}

		sources = append(sources, source{driveName, []string{
			filepath.Join(drivePath, "mods"),
			filepath.Join(drivePath, "EngineX", "mods"),
		}})
	}

	for _, source := range sources {
		left := int64(maxDriveModBytes)
		for _, candidate := range source.paths {
			if st, err := os.Lstat(candidate); err != nil || !st.IsDir() {
				continue // also a mods folder that is a link
			}
			modEntries, err := boundedDir(candidate, maxModCandidates)
			if source.drive == "internal" && errors.Is(err, errModEntries) {
				return nil, err
			}
			if err != nil {
				continue
			}
			for _, me := range modEntries {
				if source.drive == "internal" && strings.HasPrefix(me.Name(), ".install-") {
					continue
				}
				modDir := filepath.Join(candidate, me.Name())
				st, err := os.Lstat(modDir)
				if err != nil || !st.IsDir() {
					continue
				}

				data, err := readManifestFile(filepath.Join(modDir, "manifest.json"))
				if os.IsNotExist(err) {
					data, err = readManifestFile(filepath.Join(modDir, "mod.json"))
				}
				if err != nil {
					continue
				}

				var manifest Manifest
				if err := json.Unmarshal(data, &manifest); err != nil {
					mod := Mod{
						ID:    me.Name(),
						Name:  me.Name(),
						Drive: source.drive,
						Valid: false,
						Error: "invalid manifest.json: " + err.Error(),
						Dir:   modDir,
					}
					result = append(result, mod)
					continue
				}

				if seenIDs[manifest.ID] {
					continue
				}
				seenIDs[manifest.ID] = true

				if manifest.Name == "" {
					manifest.Name = manifest.ID
				}

				modState := state.Mods[manifest.ID]
				if modState.Enabled && source.drive != "internal" && !approvedContent(modState, source.drive, modDir) {
					modState.Enabled = false
				}
				mod := Mod{
					Category:    manifest.Category,
					Homepage:    manifest.Homepage,
					Official:    manifest.Official,
					ID:          manifest.ID,
					Name:        manifest.Name,
					Version:     manifest.Version,
					Author:      manifest.Author,
					Description: manifest.Description,
					Drive:       source.drive,
					Enabled:     modState.Enabled,
					Quarantined: quarantined || modState.Quarantined,
					QMLFiles:    manifest.QMLFiles,
					Assets:      manifest.Assets,
					Script:      manifest.Script,
					Tiles:       manifest.Tiles,
					Dir:         modDir,
					QMLCount:    len(manifest.QMLFiles),

					HeadphoneSound: manifest.HeadphoneSound,
					Sound:          modState.Sound,
				}

				valErr := error(nil)
				if source.drive != "internal" { // those were installed one by one
					valErr = chargeDrive(&left, modDir, len(data), &manifest)
				}
				if valErr == nil {
					valErr = ValidateMod(modDir, &manifest)
				}
				if valErr != nil {
					mod.Valid = false
					mod.Error = valErr.Error()
					if errors.As(valErr, &mod.compatErr) {
						mod.Enabled = false
					}
				} else {
					mod.Valid = true
					if problem := manifest.compatFields.check(host); problem != nil {
						mod.compatErr = problem
						mod.compatHost = host().identity()
						if !(modState.Enabled && problem.canForce && modState.ForcedHost == mod.compatHost && approvedContent(modState, source.drive, modDir)) {
							mod.Valid = false
							mod.Enabled = false
							mod.Error = problem.Error()
						}
					}
				}

				result = append(result, mod)
			}
		}
	}

	if result == nil {
		result = make([]Mod, 0)
	}
	m.markSoundWaits(result, state)
	return result, nil
}

// chargeDrive takes what reading this Mod costs from what is left for its drive, or says why it is not read. A Mod that is too
// large by itself costs nothing: ValidateMod refuses it by its sizes.
func chargeDrive(left *int64, modDir string, manifestBytes int, m *Manifest) error {
	if m.fileCount() > maxModFiles {
		return nil
	}
	cost := int64(manifestBytes) + int64(m.fileCount())*modFileCost
	if cost <= *left {
		if qml, _ := mappedBytes(modDir, m); qml <= maxModQMLBytes {
			cost += qml // assets are not read here
		}
	}
	if cost > *left {
		return fmt.Errorf("not read: the Mods on this drive exceed %d MiB in all", maxDriveModBytes>>20)
	}
	*left -= cost
	return nil
}

// InstallArchive validates and installs a gzip-compressed tar archive.
func (m *Manager) InstallArchive(r io.Reader) (*Mod, error) {
	return m.InstallArchiveWithOptions(r, CompatibilityOptions{})
}

func (m *Manager) InstallArchiveWithOptions(r io.Reader, opts CompatibilityOptions) (*Mod, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	const limit = 16 << 20
	compressed, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if len(compressed) > limit {
		return nil, errors.New("archive exceeds 16 MiB")
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	root := filepath.Join(filepath.Dir(m.uiDir), "mods")
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(root, ".install-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	unpacked := &io.LimitedReader{R: gz, N: (32 << 20) + 1}
	tr := tar.NewReader(unpacked)
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		// A PAX global header names metadata, not a path to extract. Its name
		// can be absolute; every actual entry still goes through isSafeRelPath.
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "." && h.Typeflag == tar.TypeDir {
			continue
		}
		if !isSafeRelPath(name) || strings.Contains(name, "\\") {
			return nil, fmt.Errorf("unsafe archive path %q", h.Name)
		}
		path := filepath.Join(stage, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0755); err != nil {
				return nil, err
			}
		case tar.TypeReg, tar.TypeRegA:
			if h.Size < 0 || h.Size > limit-total {
				return nil, errors.New("archive contents exceed 16 MiB")
			}
			total += h.Size
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				return nil, err
			}
			// Keep only the exec bits so a mod's own binaries can run; never setuid/setgid/sticky (#170).
			mode := 0644 | h.FileInfo().Mode().Perm()&0111
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return nil, err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return nil, copyErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
		default:
			return nil, fmt.Errorf("unsupported archive entry %q", h.Name)
		}
	}
	// Consume the gzip trailer to detect truncation and checksum errors.
	if _, err := io.Copy(io.Discard, unpacked); err != nil {
		return nil, err
	}
	if unpacked.N == 0 {
		return nil, errors.New("archive expands beyond limit")
	}
	var manifests []string
	for _, pattern := range []string{"manifest.json", "mod.json", "*/manifest.json", "*/mod.json"} {
		matches, err := filepath.Glob(filepath.Join(stage, pattern))
		if err != nil {
			return nil, err
		}
		manifests = append(manifests, matches...)
	}
	if len(manifests) != 1 {
		return nil, errors.New("archive must contain exactly one root or first-level manifest")
	}
	data, err := readManifestFile(manifests[0])
	if err != nil {
		return nil, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	dir := filepath.Dir(manifests[0])
	if err := ValidateMod(dir, &manifest); err != nil {
		return nil, err
	}
	if problem := manifest.compatFields.check(m.host); problem != nil && !(opts.ForceCompatibility && problem.canForce) {
		return nil, problem
	}
	if manifest.ID == "tailscale-remote" {
		return nil, errors.New("tailscale-remote is built in: install and enable it from Mods in the web console")
	}
	discovered, err := m.discoverLocked()
	if err != nil {
		return nil, err
	}
	dest := filepath.Join(root, manifest.ID)
	for _, mod := range discovered {
		if mod.ID != manifest.ID {
			continue
		}
		// A newer version of an internal mod replaces it in place, keeping its enabled
		// state and its state directory: official 1.0.0 helpers needed a Python the
		// decks never had (#208), and an upload of 1.1.0 must reach those decks.
		if mod.Drive != "internal" || mod.Dir != dest || !newerModVersion(manifest.Version, mod.Version) {
			return nil, errors.New("mod ID already installed")
		}
		return m.upgradeLocked(mod, dir, manifest.ID)
	}
	if _, err := os.Lstat(dest); err == nil {
		return nil, errors.New("mod directory already exists")
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.Rename(dir, dest); err != nil {
		return nil, err
	}
	// Installed mods stay disabled until the user enables them (registry promises explicit activation).
	state := m.loadStateLocked()
	delete(state.Mods, manifest.ID)
	if err := m.saveStateLocked(state); err != nil {
		_ = os.RemoveAll(dest)
		return nil, err
	}
	list, err := m.discoverLocked()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == manifest.ID {
			return &list[i], nil
		}
	}
	return nil, errors.New("installed mod could not be discovered")
}

// upgradeLocked swaps an installed internal mod for the staged newer version.
func (m *Manager) upgradeLocked(old Mod, staged, id string) (*Mod, error) {
	state := m.loadStateLocked()
	enabled := state.Mods[id].Enabled
	if enabled && old.Valid {
		if err := m.lifecycle(old, "stop"); err != nil {
			log.Printf("mods: upgrade %s: ignoring failed stop of the old version: %v", id, err) // a broken old script must not block its own fix
		}
	}
	// The previous version waits in a directory of its own (".install-" names are never
	// discovered as mods): a name derived from the mod ID could be another installed mod's.
	backupRoot, err := os.MkdirTemp(filepath.Dir(old.Dir), ".install-backup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(backupRoot)
	backup := filepath.Join(backupRoot, "previous")
	if err := os.Rename(old.Dir, backup); err != nil {
		return nil, err
	}
	if err := os.Rename(staged, old.Dir); err != nil {
		_ = os.Rename(backup, old.Dir)
		return nil, err
	}
	list, err := m.discoverLocked()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID != id {
			continue
		}
		// A forced archive install is not permission to start the new bytes.
		// In particular, a previous forced enable cannot be inherited by an upgrade.
		if enabled && !list[i].Valid && list[i].compatErr != nil {
			ms := state.Mods[id]
			ms.Enabled = false
			ms.Quarantined = true
			ms.ForcedHost = ""
			state.Mods[id] = ms
			if err := m.saveStateLocked(state); err != nil {
				return nil, err
			}
			list[i].Quarantined = true
			log.Printf("mods: upgrade %s left disabled: %v", id, list[i].compatErr)
		}
		// Discovery combines the global safe mode with the per-Mod quarantine.
		if enabled && list[i].Valid && !list[i].Quarantined && m.lifecycle(list[i], "start") != nil {
			log.Printf("mods: upgrade %s: the new version did not start; left disabled", id)
			ms := state.Mods[id]
			ms.Enabled = false
			state.Mods[id] = ms
			if err := m.saveStateLocked(state); err != nil {
				return nil, err
			}
			list[i].Enabled = false
		}
		if err := m.applyActiveOverlayLocked(""); err != nil {
			return nil, err
		}
		return &list[i], nil
	}
	return nil, errors.New("upgraded mod could not be discovered")
}

// newerModVersion compares dotted numeric versions (1.10.0 > 1.9.2); anything
// non-numeric is never newer.
func newerModVersion(candidate, installed string) bool {
	parse := func(v string) ([]int, bool) {
		var out []int
		for _, part := range strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".") {
			n, err := strconv.Atoi(part)
			if err != nil || n < 0 {
				return nil, false
			}
			out = append(out, n)
		}
		return out, len(out) > 0
	}
	c, ok1 := parse(candidate)
	i, ok2 := parse(installed)
	if !ok1 || !ok2 {
		return false
	}
	for k := 0; k < len(c) || k < len(i); k++ {
		var a, b int
		if k < len(c) {
			a = c[k]
		}
		if k < len(i) {
			b = i[k]
		}
		if a != b {
			return a > b
		}
	}
	return false
}

// UninstallMod removes an internal mod and its state.
func (m *Manager) UninstallMod(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !idPattern.MatchString(id) {
		return errors.New("invalid mod ID")
	}
	list, err := m.discoverLocked()
	if err != nil {
		return err
	}
	for _, mod := range list {
		if mod.ID != id {
			continue
		}
		if mod.Drive != "internal" || mod.Dir != filepath.Join(filepath.Dir(m.uiDir), "mods", id) {
			return errors.New("only internal mods can be uninstalled")
		}
		if mod.Enabled && mod.Valid {
			if err := m.lifecycle(mod, "stop"); err != nil {
				log.Printf("mods: uninstall %s: ignoring failed stop: %v", id, err) // a broken script must not make the mod permanent
			}
		}
		if err := os.RemoveAll(mod.Dir); err != nil {
			return err
		}
		digestCacheMu.Lock()
		delete(digestCache, mod.Dir)
		digestCacheMu.Unlock()
		state := m.loadStateLocked()
		delete(state.Mods, id)
		if err := m.saveStateLocked(state); err != nil {
			return err
		}
		return m.applyActiveOverlayLocked("")
	}
	return errors.New("mod not found")
}

// IsSafeModeQuarantined checks if external mods are quarantined.
func (m *Manager) IsSafeModeQuarantined() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.loadStateLocked()
	return m.isSafeModeQuarantinedLocked(state)
}

// AnyModEnabled reports whether the DJ has a mod switched on, also one that is not loaded now. Safe for
// concurrent reads from /v1/enginex/ui, as IsModEnabled is.
func (m *Manager) AnyModEnabled() bool {
	for _, ms := range m.loadStateFile().Mods {
		if ms.Enabled {
			return true
		}
	}
	return false
}

// EnabledIDs names the mods the DJ has switched on, in order; "(quarantined)" is behind one that a crash or safe mode has set
// aside. It looks at no drive and is safe for concurrent reads, as IsModEnabled is.
func (m *Manager) EnabledIDs() []string {
	state := m.loadStateFile()
	all := m.isSafeModeQuarantinedState(state)
	var ids []string
	for id, ms := range state.Mods {
		if !ms.Enabled || !idPattern.MatchString(id) {
			continue
		}
		if all || ms.Quarantined {
			id += "(quarantined)"
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// IsModEnabled reports whether id is enabled and not quarantined without taking
// managerMu or scanning media drives. Safe for concurrent reads from /v1/enginex/ui
// because saveStateLocked writes mods-state.json atomically via temp file + rename.
func (m *Manager) IsModEnabled(id string) bool {
	if m == nil || id == "" {
		return false
	}
	state := m.loadStateFile()
	if m.isSafeModeQuarantinedState(state) {
		return false
	}
	ms := state.Mods[id]
	return ms.Enabled && !ms.Quarantined
}

// AvailableKeyboardLayouts returns the stock English layout plus locales from
// enabled, validated Mods. It intentionally derives ids from manifest targets
// so adding a future keyboard Mod does not require another hard-coded list.
func (m *Manager) AvailableKeyboardLayouts() []string {
	if m == nil {
		return []string{"en_US"}
	}
	set := map[string]bool{"en_US": true}
	entries, _ := os.ReadDir(filepath.Join(m.uiDir, "mods-keyboard-overlay"))
	for _, entry := range entries {
		if entry.IsDir() && keyboardLocaleRE.MatchString(entry.Name()) && entry.Name() != "en_US" {
			set[entry.Name()] = true
		}
	}
	out := make([]string, 0, len(set))
	for locale := range set {
		out = append(out, locale)
	}
	slices.Sort(out)
	return out
}

var keyboardLocaleRE = lazyre.New(`^[A-Za-z]{2,3}_[A-Za-z]{2}$`)

func keyboardLocale(dst string) (string, bool) {
	parts := strings.Split(filepath.ToSlash(dst), "/")
	if len(parts) < 3 || parts[0] != "keyboard_layouts" || parts[1] == "" || parts[1] == "en_US" {
		return "", false
	}
	if !keyboardLocaleRE.MatchString(parts[1]) {
		return "", false
	}
	return parts[1], true
}

func (m *Manager) isSafeModeQuarantinedLocked(state State) bool {
	return m.isSafeModeQuarantinedState(state)
}

func (m *Manager) isSafeModeQuarantinedState(state State) bool {
	if state.SafeModeQuarantined {
		return true
	}
	if _, err := os.Stat(filepath.Join(m.uiDir, "mods-quarantined")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(m.uiDir, "safe-mode")); err == nil {
		return true
	}
	return false
}

func (m *Manager) stateFile() string {
	return filepath.Join(m.uiDir, "mods-state.json")
}

func (m *Manager) loadStateLocked() State {
	return m.loadStateFile()
}

func (m *Manager) loadStateFile() State {
	s := State{Mods: make(map[string]ModState)}
	b, err := os.ReadFile(m.stateFile())
	if err != nil {
		return s
	}
	_ = json.Unmarshal(b, &s)
	if s.Mods == nil {
		s.Mods = make(map[string]ModState)
	}
	return s
}

func (m *Manager) saveStateLocked(s State) error {
	if err := os.MkdirAll(m.uiDir, 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.uiDir, ".mods-state-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), m.stateFile())
}

// SetModEnabled toggles the enabled state of a mod and reapplies overlays.
func (m *Manager) SetModEnabled(id string, enabled bool) error {
	return m.SetModEnabledWithOptions(id, enabled, CompatibilityOptions{})
}

func (m *Manager) SetModEnabledWithOptions(id string, enabled bool, opts CompatibilityOptions) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var enabledFrom struct{ drive, digest, forcedHost string }
	state := m.loadStateLocked()
	{
		modsList, err := m.discoverLocked()
		if err != nil {
			return err
		}
		var found *Mod
		for i := range modsList {
			if modsList[i].ID == id {
				found = &modsList[i]
				break
			}
		}
		if found == nil {
			return fmt.Errorf("mod %q not found", id)
		}
		if enabled && found.compatErr != nil {
			if !(opts.ForceCompatibility && found.compatErr.canForce) {
				return found.compatErr
			}
			enabledFrom.forcedHost = found.compatHost
			found.Valid = true
		}
		if enabled && !found.Valid {
			return fmt.Errorf("cannot enable invalid mod %q: %s", id, found.Error)
		}
		enabledFrom.drive = found.Drive
		if enabled && (found.Drive != "internal" || enabledFrom.forcedHost != "") {
			// The content approved now, before any of its scripts runs.
			d, err := modDigest(found.Dir)
			if err != nil {
				return fmt.Errorf("cannot enable mod %q from %s: %w", id, found.Drive, err)
			}
			enabledFrom.digest = d
		}
		prev := state.Mods[id]
		// found.Enabled is what discovery accepted: a removable mod whose content changed since it
		// was enabled is off, and its scripts are not run to stop it either.
		if found.Valid && (found.Enabled != enabled || (enabled && prev.Quarantined)) {
			action := "stop"
			if enabled {
				action = "start"
			}
			// A safe-mode quarantine keeps daemons stopped until ResetQuarantine.
			if action == "stop" || !m.isSafeModeQuarantinedLocked(state) {
				if err := m.lifecycle(*found, action); err != nil {
					if action == "start" {
						_ = m.syncSoundLocked(modsList, state) // it stays off: no pipe for it
						return err
					}
					log.Printf("mods: disable %s: ignoring failed stop: %v", id, err) // a broken script must not keep the mod on
				}
			}
		}
	}

	modState := state.Mods[id]
	// The headphones were allowed for the content that was there: on a drive that is another Mod as soon as it was changed or switched off.
	if enabledFrom.drive != "internal" && (!enabled || modState.Source != enabledFrom.drive || modState.Digest != enabledFrom.digest) {
		modState.Sound = nil
	}
	modState.Enabled = enabled
	modState.Quarantined = false // an explicit user choice lifts a per-mod quarantine
	modState.Source, modState.Digest = "", ""
	modState.ForcedHost = enabledFrom.forcedHost
	if enabled && (enabledFrom.drive != "internal" || enabledFrom.forcedHost != "") {
		modState.Source, modState.Digest = enabledFrom.drive, enabledFrom.digest
	}
	state.Mods[id] = modState

	if err := m.saveStateLocked(state); err != nil {
		return err
	}

	return m.applyActiveOverlayLocked("")
}

// QuarantineAll isolates all mods and cleans up overlay files upon safe-mode crash protection.
func (m *Manager) QuarantineAll() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Quarantine means "off": stop the daemons of enabled mods too (best effort).
	if list, err := m.discoverLocked(); err == nil {
		for _, mod := range list {
			if mod.Enabled && mod.Valid && mod.Script != "" {
				_ = m.lifecycle(mod, "stop")
			}
		}
	}

	state := m.loadStateLocked()
	state.SafeModeQuarantined = true
	for id, ms := range state.Mods {
		ms.Quarantined = true
		state.Mods[id] = ms
	}
	if err := m.saveStateLocked(state); err != nil {
		return err
	}

	_ = os.MkdirAll(m.uiDir, 0755)
	_ = os.WriteFile(filepath.Join(m.uiDir, "mods-quarantined"), []byte("quarantined\n"), 0644)
	_ = os.RemoveAll(filepath.Join(m.uiDir, "mods-overlay"))
	_ = os.RemoveAll(filepath.Join(m.uiDir, "mods-keyboard-overlay"))
	m.cleanupActivePackDir(filepath.Join(m.uiDir, "active"), nil)
	defer m.lockOverlay()()
	if err := m.syncSoundLocked(nil, state); err != nil {
		log.Printf("mods: headphones: %v", err)
	}

	return nil
}

// ResetQuarantine clears the quarantined status of all mods and reapplies overlays.
func (m *Manager) ResetQuarantine() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	state := m.loadStateLocked()
	state.SafeModeQuarantined = false
	for id, ms := range state.Mods {
		ms.Quarantined = false
		state.Mods[id] = ms
	}
	if err := m.saveStateLocked(state); err != nil {
		return err
	}

	_ = os.Remove(filepath.Join(m.uiDir, "mods-quarantined"))

	if list, err := m.discoverLocked(); err == nil {
		for _, mod := range list {
			if mod.Enabled && mod.Valid && !mod.Quarantined && mod.Script != "" {
				if err := m.lifecycle(mod, "start"); err != nil {
					log.Printf("mods: %v", err)
				}
			}
		}
	}
	return m.applyActiveOverlayLocked("")
}

// ApplyActiveOverlay merges active, validated QML files into mods-overlay and optionally activePackDir.
func (m *Manager) ApplyActiveOverlay(activePackDir string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.applyActiveOverlayLocked(activePackDir)
}

func (m *Manager) applyActiveOverlayLocked(activePackDir string) (err error) {
	defer m.lockOverlay()()
	defer func() {
		if err == nil {
			m.markPack()
		}
	}()
	overlayDir := filepath.Join(m.uiDir, "mods-overlay")
	// A power cut while a theme was being copied leaves the unfinished copy behind; nothing else ever removed it (#499).
	if stale, err := filepath.Glob(filepath.Join(m.uiDir, overlayStagePrefix+"*")); err == nil {
		for _, dir := range stale {
			_ = os.RemoveAll(dir)
		}
	}
	if activePackDir != "" {
		if err := cleanStalePackBackupTemps(activePackDir, time.Now()); err != nil {
			log.Printf("mods: cleaning old backup staging files: %v", err)
		}
	}

	state := m.loadStateLocked()
	if m.isSafeModeQuarantinedLocked(state) {
		if err := m.syncSoundLocked(nil, state); err != nil {
			log.Printf("mods: headphones: %v", err)
		}
		_ = os.RemoveAll(overlayDir)
		_ = os.RemoveAll(filepath.Join(m.uiDir, "mods-keyboard-overlay"))
		if activePackDir != "" {
			m.cleanupActivePackDir(activePackDir, nil)
		}
		return nil
	}

	discovered, err := m.discoverLocked()
	if err != nil {
		return err
	}
	if err := m.syncSoundLocked(discovered, state); err != nil { // a Mod without its sound is still a Mod
		log.Printf("mods: headphones: %v", err)
	}

	var activeMods []Mod
	for _, mod := range discovered {
		if mod.Enabled && !mod.Quarantined && mod.Valid {
			activeMods = append(activeMods, mod)
		}
	}

	if len(activeMods) == 0 {
		_ = os.RemoveAll(overlayDir)
		_ = os.RemoveAll(filepath.Join(m.uiDir, "mods-keyboard-overlay"))
		if activePackDir != "" {
			m.cleanupActivePackDir(activePackDir, nil)
		}
		return nil
	}

	if err := os.MkdirAll(m.uiDir, 0755); err != nil {
		return err
	}
	slices.SortFunc(activeMods, func(a, b Mod) int {
		return strings.Compare(a.ID, b.ID)
	})
	// Engine reads the overlay once, while it starts, and on a deck this service starts at the same
	// moment (and pinned to the background CPU). An overlay that is already right stays untouched, so
	// Engine never meets it half removed and an ordinary boot writes nothing (#514).
	set := &pages{ui: m.uiDir}
	if activePackDir == "" && m.overlayCurrent(set, overlayDir, filepath.Join(m.uiDir, "mods-keyboard-overlay"), activeMods) {
		return nil
	}
	stagingDir, err := os.MkdirTemp(m.uiDir, overlayStagePrefix+"*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stagingDir)

	var appliedFiles []string
	var appliedMods []string
	var applied []Mod
	sources := make(map[string]string)
	carried := map[string]*Carried{}
	screens := map[string]string{}  // a screen as the Mods so far have made it
	madeOf := map[string][]string{} // the Mods' files in it
	shared := map[string]bool{}

	stateDirty := false
	for _, mod := range activeMods {
		// Stage every file of the mod under a temp name first: one unreadable file must
		// quarantine only this mod, never leave it half applied or abort the others.
		srcs := make([]string, 0, len(mod.QMLFiles))
		for src := range mod.QMLFiles {
			srcs = append(srcs, src)
		}
		sort.Strings(srcs)
		var staged []string // destination names
		var copyErr error
		became, mine := Carried{}, map[string]string{}
		together := map[string]bool{}
		for _, src := range srcs {
			dst := mod.QMLFiles[src]
			if ownPage(dst) {
				copyErr = copyFile(filepath.Join(mod.Dir, src), filepath.Join(stagingDir, dst+".modtmp"))
			} else {
				var data []byte
				if data, copyErr = os.ReadFile(filepath.Join(mod.Dir, src)); copyErr == nil {
					page := filepath.ToSlash(filepath.Clean(dst))
					mine[page], together[page] = set.carry(mod, page, string(data), screens[page], &became)
					copyErr = writeStaged(filepath.Join(stagingDir, dst+".modtmp"), mine[page])
				}
			}
			if copyErr != nil {
				copyErr = fmt.Errorf("failed to copy %s to overlay: %w", src, copyErr)
				break
			}
			staged = append(staged, dst)
		}
		assetSrcs := make([]string, 0, len(mod.Assets))
		for src := range mod.Assets {
			assetSrcs = append(assetSrcs, src)
		}
		sort.Strings(assetSrcs)
		for _, src := range assetSrcs {
			if copyErr != nil { // don't lose a failed QML copy when the next asset succeeds
				break
			}
			dst := mod.Assets[src]
			if copyErr = copyFileLimit(filepath.Join(mod.Dir, src), filepath.Join(stagingDir, dst+".modtmp"), maxModAssetFileBytes); copyErr != nil {
				copyErr = fmt.Errorf("failed to copy asset %s to overlay: %w", src, copyErr)
				break
			}
			staged = append(staged, dst)
		}
		if copyErr != nil {
			for _, dst := range staged {
				_ = os.Remove(filepath.Join(stagingDir, dst+".modtmp"))
			}
			log.Printf("mods: quarantining %s: %v", mod.ID, copyErr)
			ms := state.Mods[mod.ID]
			ms.Quarantined = true
			state.Mods[mod.ID] = ms
			stateDirty = true
			_ = m.lifecycle(mod, "stop")
			continue
		}
		moved := map[string]bool{}
		for _, dst := range staged {
			if page := filepath.Clean(dst); !moved[page] {
				moved[page] = true
				if err := os.Rename(filepath.Join(stagingDir, dst+".modtmp"), filepath.Join(stagingDir, dst)); err != nil {
					return err
				}
			}
			if _, exists := sources[dst]; !exists {
				appliedFiles = append(appliedFiles, dst)
			}
			sources[dst] = mod.ID
		}
		for page, text := range mine {
			if shared[page] = screens[page] != "" && together[page]; !shared[page] {
				madeOf[page] = nil
			}
			screens[page] = text
		}
		for page, src := range mod.byPage() {
			if mine[page] == "" {
				madeOf[page] = nil
			}
			madeOf[page] = append(madeOf[page], filepath.Join(mod.Dir, src))
		}
		if became.Pages > 0 || became.Left > 0 || len(became.AsIs) > 0 {
			carried[mod.ID] = &became
		}
		appliedMods = append(appliedMods, mod.ID)
		applied = append(applied, mod)
	}
	if stateDirty {
		if err := m.saveStateLocked(state); err != nil {
			log.Printf("mods: saving quarantine state: %v", err)
		}
	}
	if len(appliedMods) == 0 {
		_ = os.RemoveAll(overlayDir)
		_ = os.RemoveAll(filepath.Join(m.uiDir, "mods-keyboard-overlay"))
		if activePackDir != "" {
			m.cleanupActivePackDir(activePackDir, nil)
		}
		return nil
	}

	manifest := OverlayManifest{
		Generated: time.Now().UTC().Format(time.RFC3339Nano), // part of a tile's address: two overlays never have the same
		Mods:      appliedMods,
		Files:     appliedFiles,
		Sources:   sources,
		Tiles:     overlayTiles(applied, sources),
		PackID:    m.packID(),
		Made:      map[string][2]string{},
		Carried:   carried,
	}
	for page, files := range madeOf {
		in, err := set.input(page, files)
		if err != nil {
			return err
		}
		manifest.Made[page] = [2]string{in, sumOf(filepath.Join(stagingDir, filepath.FromSlash(page)))}
		if shared[page] {
			manifest.Shared = append(manifest.Shared, filepath.Clean(filepath.FromSlash(page)))
		}
	}
	slices.Sort(manifest.Shared)
	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stagingDir, "manifest.json"), manifestData, 0644); err != nil {
		return err
	}

	if err := swapOverlay(stagingDir, overlayDir); err != nil {
		return err
	}
	if err := m.syncKeyboardOverlay(overlayDir, appliedFiles); err != nil {
		return err
	}

	if activePackDir != "" {
		if err := m.syncToActivePackDir(activePackDir, overlayDir, appliedFiles, manifestData); err != nil {
			return err
		}
	}

	return nil
}

const overlayStagePrefix = ".mods-overlay-stage-"

// swapOverlay puts the staged overlay in place in one step: a reader finds the old set or the new
// one, never a missing or half-deleted directory. After an exchange the old set is under staged,
// which the caller removes. The fallback is for a file system without the exchange.
func swapOverlay(staged, live string) error {
	if exchangeDirs(staged, live) == nil {
		return nil
	}
	_ = os.RemoveAll(live)
	if err := os.Rename(staged, live); err != nil {
		return copyDir(staged, live)
	}
	return nil
}

func readOverlayManifest(overlayDir string) (have OverlayManifest, ok bool) {
	data, err := os.ReadFile(filepath.Join(overlayDir, "manifest.json"))
	return have, err == nil && json.Unmarshal(data, &have) == nil
}

// overlayCurrent reports whether the overlays on disk are what these mods (sorted by ID) give with this interface pack, byte for byte,
// and nothing else. Any doubt counts as no.
func (m *Manager) overlayCurrent(set *pages, overlayDir, keyboardDir string, active []Mod) bool {
	files := map[string][]string{} // overlay file -> the mods' files for it
	owner := map[string]string{}
	var ids, keyboard []string
	for _, mod := range active {
		ids = append(ids, mod.ID)
		for page, src := range mod.byPage() {
			files[page] = append(files[page], filepath.Join(mod.Dir, src))
		}
		for _, of := range []map[string]string{mod.QMLFiles, mod.Assets} {
			for _, dst := range of {
				owner[dst] = mod.ID
			}
		}
	}
	have, ok := readOverlayManifest(overlayDir)
	if !ok || !slices.Equal(have.Mods, ids) || !maps.Equal(have.Sources, owner) || have.PackID != m.packID() || len(have.Made) != len(files) ||
		!slices.Equal(have.Tiles, overlayTiles(active, owner)) {
		return false
	}
	for page, of := range files {
		if !slices.Contains(have.Shared, filepath.Clean(filepath.FromSlash(page))) {
			of = of[len(of)-1:] // the last one took the place of the others
		}
		if in, err := set.input(page, of); err != nil || in != have.Made[page][0] {
			return false
		}
		if strings.HasPrefix(page, "keyboard_layouts/") {
			keyboard = append(keyboard, page)
		}
	}
	slices.Sort(keyboard)
	list, err := os.ReadFile(filepath.Join(keyboardDir, "manifest"))
	if len(keyboard) == 0 {
		if fileExists(keyboardDir) {
			return false
		}
	} else if err != nil || string(list) != strings.Join(keyboard, "\n")+"\n" {
		return false
	}
	for _, f := range keyboard {
		if sumOf(filepath.Join(keyboardDir, strings.TrimPrefix(f, "keyboard_layouts/"))) != have.Made[f][1] {
			return false
		}
	}
	found := 0
	err = filepath.WalkDir(overlayDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(overlayDir, path)
		if err != nil {
			return err
		}
		if rel == "manifest.json" {
			return nil
		}
		made, ok := have.Made[filepath.ToSlash(rel)]
		if !ok || !entry.Type().IsRegular() || sumOf(path) != made[1] {
			return errOverlayStale
		}
		found++
		return nil
	})
	return err == nil && found == len(files)
}

var errOverlayStale = errors.New("overlay differs from the enabled mods")

func writeStaged(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		return err
	}
	return f.Sync()
}

// syncKeyboardOverlay keeps only validated Mod keyboard files in a small data
// overlay. The UI pack installer replaces keyboard_layouts wholesale; the
// engine-ui-guard reapplies this directory after each replacement.
func (m *Manager) syncKeyboardOverlay(overlayDir string, appliedFiles []string) error {
	root := filepath.Join(m.uiDir, "mods-keyboard-overlay")
	_ = os.RemoveAll(root)
	var files []string
	for _, f := range appliedFiles {
		if !strings.HasPrefix(filepath.ToSlash(f), "keyboard_layouts/") {
			continue
		}
		files = append(files, f)
		if err := copyOverlayFile(overlayDir, f, filepath.Join(root, strings.TrimPrefix(filepath.ToSlash(f), "keyboard_layouts/"))); err != nil {
			_ = os.RemoveAll(root)
			return err
		}
	}
	if len(files) == 0 {
		return nil
	}
	slices.Sort(files)
	return os.WriteFile(filepath.Join(root, "manifest"), []byte(strings.Join(files, "\n")+"\n"), 0644)
}

// Replicate a staged tree. Only keyboard_layouts can contain validated
// non-QML assets; original QML sources always use the smaller limit.
func copyOverlayFile(root, rel, dst string) error {
	limit := int64(maxOverlayCopyBytes)
	if strings.HasPrefix(filepath.ToSlash(rel), "keyboard_layouts/") {
		limit = maxModAssetFileBytes
	}
	return copyFileLimit(filepath.Join(root, rel), dst, limit)
}

func copyFile(src, dst string) error {
	return copyFileLimit(src, dst, maxOverlayCopyBytes)
}

// copyFileLimit puts the whole copy in place of dst, or leaves dst as it was: a full disk never leaves half a screen behind.
func copyFileLimit(src, dst string, limit int64) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s: not a regular file", filepath.Base(src))
	}
	if st.Size() < 0 || st.Size() > limit {
		return fmt.Errorf("%s: exceeds %d KiB limit", filepath.Base(src), limit>>10)
	}
	out, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".part-")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	if err = out.Chmod(0644); err == nil {
		var n int64
		n, err = io.Copy(out, io.LimitReader(in, limit+1))
		if err == nil && n > limit {
			err = fmt.Errorf("%s: exceeds %d KiB limit", filepath.Base(src), limit>>10)
		}
	}
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	return err
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		return copyOverlayFile(src, rel, target)
	})
}

// savePackBackup writes only to an unpublished temporary file until it is
// complete. Manager's lock excludes another overlay writer in this process.
func (m *Manager) savePackBackup(src, dst string) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(dir, packBackupTempPrefix+"*"+packBackupTempSuffix)
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	// Keep the advisory lease through the close and rename below. If a
	// filesystem does not implement flock, leave age-based cleanup disabled
	// there rather than deleting a file that another process may be using.
	lease, err := os.OpenFile(out.Name(), os.O_WRONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		out.Close()
		return err
	}
	defer lease.Close()
	if err = syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil &&
		!errors.Is(err, syscall.ENOSYS) && !errors.Is(err, syscall.EOPNOTSUPP) {
		out.Close()
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Chmod(0644)
	}
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), dst)
}

// Sync the backup's final entry and any freshly created directories up to the
// active pack before overwriting its original. Retry this even if the backup
// name exists: an earlier sync may have failed after the rename.
func syncPackBackupDirs(activePackDir, backup string) error {
	activePackDir = filepath.Clean(activePackDir)
	for dir := filepath.Dir(backup); ; dir = filepath.Dir(dir) {
		f, err := os.Open(dir)
		if err != nil {
			return err
		}
		err = f.Sync()
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil || dir == activePackDir {
			return err
		}
		if filepath.Dir(dir) == dir {
			return errors.New("mods: backup directory outside active pack")
		}
	}
}

// modsBackupDir keeps the base UI pack's own copy of any file a mod replaced in the active pack.
const modsBackupDir = ".mods-backup"

const (
	packBackupTempPrefix = ".mods-backup-"
	packBackupTempSuffix = ".part"
	packBackupTempAge    = 24 * time.Hour
)

// A hard interruption can leave a staging file with no manifest entry. Sweep
// only our old, regular temp names inside the backup tree under the manager
// lock, without following symlinks or interfering with recent work.
func cleanStalePackBackupTemps(activePackDir string, now time.Time) error {
	root := filepath.Join(activePackDir, modsBackupDir)
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		number, ok := strings.CutPrefix(entry.Name(), packBackupTempPrefix)
		if !ok || !entry.Type().IsRegular() {
			return nil
		}
		number, ok = strings.CutSuffix(number, packBackupTempSuffix)
		if !ok || number == "" || strings.Trim(number, "0123456789") != "" {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || now.Sub(info.ModTime()) < packBackupTempAge {
			return nil
		}
		lease, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
			return nil
		}
		if err != nil {
			return err
		}
		defer lease.Close()
		if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return nil // a writer may still own it, or the filesystem cannot establish that it does not
		}
		current, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		held, err := lease.Stat()
		if err != nil {
			return err
		}
		if !held.Mode().IsRegular() || !os.SameFile(current, held) || now.Sub(held.ModTime()) < packBackupTempAge {
			return nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

func readOldManifest(activePackDir string) (OverlayManifest, bool) {
	var old OverlayManifest
	data, err := os.ReadFile(filepath.Join(activePackDir, ".mods-manifest.json"))
	if err != nil || json.Unmarshal(data, &old) != nil {
		return old, false
	}
	return old, true
}

func (m *Manager) cleanupActivePackDir(activePackDir string, keepFiles []string) {
	manifestPath := filepath.Join(activePackDir, ".mods-manifest.json")
	oldManifest, ok := readOldManifest(activePackDir)
	if !ok {
		return
	}
	keepSet := make(map[string]bool)
	for _, f := range keepFiles {
		keepSet[f] = true
	}
	for _, oldFile := range oldManifest.Files {
		if keepSet[oldFile] {
			continue
		}
		dst := filepath.Join(activePackDir, oldFile)
		_ = os.Remove(dst)
		_ = os.Remove(filepath.Join(activePackDir, "mods-overlay", oldFile))
		// Put the base pack's original back instead of leaving a hole.
		if bak := filepath.Join(activePackDir, modsBackupDir, oldFile); fileExists(bak) {
			if err := os.Rename(bak, dst); err != nil {
				log.Printf("mods: restoring %s: %v", oldFile, err)
			}
		}
	}
	if len(keepFiles) == 0 {
		_ = os.Remove(manifestPath)
		_ = os.RemoveAll(filepath.Join(activePackDir, "mods-overlay"))
		_ = os.RemoveAll(filepath.Join(activePackDir, modsBackupDir))
	}
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func (m *Manager) syncToActivePackDir(activePackDir, overlayDir string, appliedFiles []string, manifestData []byte) error {
	ours := make(map[string]bool) // files a previous sync already wrote (their original is in the backup dir, if any)
	if old, ok := readOldManifest(activePackDir); ok {
		for _, f := range old.Files {
			ours[f] = true
		}
	}
	m.cleanupActivePackDir(activePackDir, appliedFiles)

	for _, f := range appliedFiles {
		dst := filepath.Join(activePackDir, f)
		if bak := filepath.Join(activePackDir, modsBackupDir, f); !ours[f] && fileExists(dst) {
			if !fileExists(bak) {
				if err := m.savePackBackup(dst, bak); err != nil {
					return err
				}
			}
			if err := syncPackBackupDirs(activePackDir, bak); err != nil {
				return err
			}
		}
		if err := copyOverlayFile(overlayDir, f, dst); err != nil {
			return err
		}
		overlayDst := filepath.Join(activePackDir, "mods-overlay", f)
		if err := copyOverlayFile(overlayDir, f, overlayDst); err != nil {
			return err
		}
	}

	manifestPath := filepath.Join(activePackDir, ".mods-manifest.json")
	return os.WriteFile(manifestPath, manifestData, 0644)
}
