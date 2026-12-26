//go:build !officialhelper

package dmxstudio

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods/src/modkit"
)

// MaestroID is the Maestro build's own Mod id, so it never shares a folder, port or
// update path with the official DMX Studio. LegacyID is the id it used before.
const (
	MaestroID = "maestro-dmx-studio"
	LegacyID  = "dmx-studio"
)

// settingsFiles mark a state directory that already holds this mod's settings. They are
// copied last, so an interrupted adoption leaves none of them and runs again next start.
// dimFile is kept only for legacy-state migration; it no longer drives Stage writes.
const dimFile = "maestro-dim.json"

var settingsFiles = []string{"maestro.json", "show.json", dimFile}

// adoptedMarker records where the settings came from.
const adoptedMarker = "adopted-from-dmx-studio"

// NewMaestro starts the Maestro build under its own id. On its first start it takes over
// the settings a deck saved under the shared dmx-studio id: Maestro address, tags, MIDI,
// lead time, brightness and Stage backups. A failed copy never stops the mod.
func NewMaestro(env modkit.Env) (modkit.Feature, error) {
	if err := adoptLegacyState(env.State); err != nil {
		fmt.Fprintf(os.Stderr, "%s: settings from %s not taken over: %v\n", MaestroID, LegacyID, err)
	}
	return New(env)
}

// adoptLegacyState copies <state>/../dmx-studio into state once, when state has no
// settings yet. The old directory stays as it was, so switching back keeps working.
func adoptLegacyState(state string) error {
	if filepath.Base(state) != MaestroID {
		return nil
	}
	for _, name := range settingsFiles {
		if _, err := os.Stat(filepath.Join(state, name)); err == nil {
			return nil
		}
	}
	legacy := filepath.Join(filepath.Dir(state), LegacyID)
	info, err := os.Stat(legacy)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	last := map[string]bool{}
	for _, name := range settingsFiles {
		last[name] = true
	}
	var later []string
	err = filepath.WalkDir(legacy, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(legacy, path)
		dest := filepath.Join(state, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(dest, 0o755)
		case !d.Type().IsRegular() || strings.HasSuffix(d.Name(), ".pid") || rel == adoptedMarker:
			return nil
		case last[rel]:
			later = append(later, rel)
			return nil
		}
		return copyFile(path, dest)
	})
	if err != nil {
		return err
	}
	if len(later) == 0 {
		return nil
	}
	for _, rel := range later {
		if err := copyFile(filepath.Join(legacy, rel), filepath.Join(state, rel)); err != nil {
			return err
		}
	}
	note := fmt.Sprintf("Settings copied from %s on %s.\n", legacy, time.Now().UTC().Format(time.RFC3339))
	return os.WriteFile(filepath.Join(state, adoptedMarker), []byte(note), 0o644)
}

// copyFile writes through a temporary file, so a reader never sees half a settings file.
func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".adopt-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), dest)
}
