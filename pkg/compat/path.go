// Package compat resolves exported paths and reads audio headers without changing audio.
package compat

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type dirEntry struct {
	name      string
	isSymlink bool
	isDir     bool
}

// Stop is where the lookup of a path that is not on the volume ended: Dir, as the volume
// spells it ("" is the root), has no entry for Name. File: Name is the path's last component.
type Stop struct {
	Dir, Name string
	File      bool
}

type Resolver struct {
	root     string
	mu       sync.Mutex
	dirs     map[string]map[string][]dirEntry
	resolved map[string]string
	missing  map[string]bool
	stops    map[string]Stop
}

func NewResolver(root string) (*Resolver, error) {
	r, e := filepath.Abs(root)
	if e != nil {
		return nil, e
	}
	r, e = filepath.EvalSymlinks(r)
	if e != nil {
		return nil, e
	}
	return &Resolver{
		root:     r,
		dirs:     map[string]map[string][]dirEntry{},
		resolved: map[string]string{},
		missing:  map[string]bool{},
		stops:    map[string]Stop{},
	}, nil
}

func canonical(s string) string { return norm.NFC.String(cases.Fold().String(norm.NFC.String(s))) }

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func hasWindowsDrivePrefix(s string) bool {
	return len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':' && (len(s) == 2 || s[2] == '/')
}

// CleanRelative accepts Pioneer volume-absolute paths, but rejects traversal.
func CleanRelative(s string) (string, error) {
	s = strings.ReplaceAll(s, "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("path contains NUL")
	}
	for _, c := range strings.Split(s, "/") {
		if c == ".." {
			return "", fmt.Errorf("path traversal: %q", s)
		}
	}
	s = strings.TrimLeft(s, "/")
	if hasWindowsDrivePrefix(s) {
		return "", fmt.Errorf("invalid volume path %q", s)
	}
	s = path.Clean(s)
	if s == "." || hasDriveLetter(s) {
		return "", fmt.Errorf("invalid volume path %q", s)
	}
	return s, nil
}

// hasDriveLetter reports a Windows drive prefix ("C:/Music", "c:Music"). A colon later in a
// name is an ordinary character: macOS shows a "/" in a title as ":" on disk, so an export
// made there holds "Music/Title:Part.mp3", and refusing it aborted the whole import (#417).
func hasDriveLetter(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0] | 0x20
	return c >= 'a' && c <= 'z'
}

// Resolve builds a per-directory case/NFC index lazily. It reads directory
// entries, never audio data or the whole USB directory tree, and refuses symlinks.
func (r *Resolver) Resolve(s string) (string, error) {
	return r.ResolveContext(context.Background(), s)
}

// ResolveContext checks cancellation between directory lookups. Individual
// filesystem calls cannot be interrupted, but a canceled import stops walking.
func (r *Resolver) ResolveContext(ctx context.Context, s string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	rel, e := CleanRelative(s)
	if e != nil {
		return "", e
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if cached, ok := r.resolved[rel]; ok {
		return cached, nil
	}
	if r.missing[rel] {
		return "", fmt.Errorf("resolve %q: %w", s, fs.ErrNotExist)
	}
	cur := ""
	components := strings.Split(rel, "/")
	for i, component := range components {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// Always consult directory entries: case/normalization-insensitive lookup
		// may succeed for a spelling that is not the name stored on the volume.
		idx, ok := r.dirs[cur]
		if !ok {
			entries, err := os.ReadDir(filepath.Join(r.root, cur))
			if err != nil {
				return "", err
			}
			idx = map[string][]dirEntry{}
			for _, ent := range entries {
				idx[canonical(ent.Name())] = append(idx[canonical(ent.Name())], dirEntry{
					name:      ent.Name(),
					isSymlink: ent.Type()&fs.ModeSymlink != 0,
					isDir:     ent.IsDir(),
				})
			}
			r.dirs[cur] = idx
		}
		matches := idx[canonical(component)]
		// macOS rekordbox writes the export as the hidden ".PIONEER", while
		// export.pdb keeps volume paths like "/PIONEER/USBANLZ/...".
		if len(matches) == 0 && cur == "" && canonical(component) == "pioneer" {
			matches = idx[".pioneer"]
		}
		// FAT32/Windows strips trailing spaces and periods from folder names (1.x H019).
		if len(matches) == 0 {
			if trimmed := strings.TrimRight(canonical(component), " ."); trimmed != "" {
				for k, names := range idx {
					if strings.TrimRight(k, " .") == trimmed {
						matches = append(matches, names...)
					}
				}
			}
		}
		for _, m := range matches {
			if m.name == component {
				matches = []dirEntry{m}
				break
			}
		}
		if len(matches) == 0 {
			r.missing[rel] = true
			r.stops[rel] = Stop{Dir: cur, Name: component, File: i == len(components)-1}
			return "", fmt.Errorf("resolve %q: %w", s, fs.ErrNotExist)
		}
		if len(matches) != 1 {
			return "", fmt.Errorf("ambiguous normalized path %q", s)
		}
		m := matches[0]
		cur = filepath.Join(cur, m.name)
		if m.isSymlink {
			return "", fmt.Errorf("symlink refused: %s", cur)
		}
	}
	out := filepath.ToSlash(cur)
	r.resolved[rel] = out
	return out, nil
}

// Stopped reports where the lookup of s ended, for a path Resolve did not find.
func (r *Resolver) Stopped(s string) (Stop, bool) {
	rel, e := CleanRelative(s)
	if e != nil {
		return Stop{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	stop, ok := r.stops[rel]
	return stop, ok
}

// Entries lists the names in dir, a directory Resolve has looked into (a Stop's Dir): its
// directories when dirs, else its other entries.
func (r *Resolver) Entries(dir string, dirs bool) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var names []string
	for _, entries := range r.dirs[dir] {
		for _, ent := range entries {
			if ent.isDir == dirs {
				names = append(names, ent.name)
			}
		}
	}
	return names
}

func (r *Resolver) FullPath(rel string) string { return filepath.Join(r.root, filepath.FromSlash(rel)) }

// SafeOutputDir creates a destination only after checking every ancestor. In
// particular an Engine Library symlink must never redirect writes into PIONEER.
func SafeOutputDir(root, rel string) (string, error) {
	r, e := NewResolver(root)
	if e != nil {
		return "", e
	}
	clean, e := CleanRelative(rel)
	if e != nil {
		return "", e
	}
	cur := r.root
	for _, part := range strings.Split(clean, "/") {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if err = os.Mkdir(cur, 0755); err != nil {
				return "", err
			}
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("unsafe output directory %s", cur)
		}
	}
	return cur, nil
}
