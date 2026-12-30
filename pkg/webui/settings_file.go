package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	settingsFileKind  = "settings"
	settingsFileUndo  = "before-load.json"
	settingsFileLimit = 1 << 20
)

// settingsFile is what "Save my settings" puts on the DJ's phone (discussion 554): the unit's own settings file, the views and the MIDI
// presets. Sign-ins, passwords, servers and the PIN are in other files and stay on the unit; the official software's profile is on
// the DJ's drive. On another model only what may be copied between models is taken from it.
type settingsFile struct {
	EngineX  string    `json:"enginex"` // settingsFileKind
	Version  int       `json:"version"`
	Saved    string    `json:"saved"`
	Release  string    `json:"release"`
	Model    string    `json:"model"`
	Settings string    `json:"settings"` // settings.conf
	Views    copyViews `json:"views,omitempty"`
	Midi     *copyMidi `json:"midi,omitempty"`
}

// settingsFileStays are the lines a unit keeps: where its updates come from, what a helper asked it to log, and an SD card speed that one
// unit bears and the next does not.
var settingsFileStays = []string{"github_repo", "verbose_log", "debug_telemetry", "sd_high_speed", "scope"}

func settingsFileLines(b []byte) string {
	var out []string
	for line := range strings.SplitSeq(string(b), "\n") {
		key, _, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && !slices.Contains(settingsFileStays, key) {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return strings.Join(out, "\n") + "\n"
}

// settingsFileNow is the unit as it is. uiMu is not held.
func (s *Server) settingsFileNow() settingsFile {
	f, _ := s.settingsFileNowResult()
	return f
}

func (s *Server) settingsFileNowResult() (settingsFile, error) {
	s.uiMu.Lock()
	b, _, err := readSettingsSource(s.uiDir())
	s.uiMu.Unlock()
	if err != nil {
		return settingsFile{}, err
	}
	return settingsFile{EngineX: settingsFileKind, Version: 1, Saved: time.Now().UTC().Format(time.RFC3339), Release: s.installedRelease(),
		Model: s.modelPrefix(), Settings: settingsFileLines(b), Views: s.exportCopyViews(), Midi: s.exportCopyMidi()}, nil
}

// settingsFromLines reads the lines as the unit reads its own settings file at every start: what it does not know, or a value that is
// none, is left out.
func settingsFromLines(lines string) (uiSettings, error) {
	dir, err := os.MkdirTemp("", "settings-file-*")
	if err != nil {
		return uiSettings{}, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte(lines), 0o600); err != nil {
		return uiSettings{}, err
	}
	return (&Server{cfg: Config{UIDir: dir}}).loadUI(), nil
}

// settingsPlan is what loading a file would do.
type settingsPlan struct {
	next    uiSettings
	changed []string
	skipped []string
	extras  copyExtras
	ui      map[string]json.RawMessage // what the views have to follow
}

// planSettingsFile checks a file against this unit. uiMu held.
func (s *Server) planSettingsFileLocked(f settingsFile) (settingsPlan, error) {
	var p settingsPlan
	if f.EngineX != settingsFileKind || f.Version != 1 {
		return p, errors.New("this is not a file with EngineX settings")
	}
	now := s.loadUI()
	theirs, err := settingsFromLines(settingsFileLines([]byte(f.Settings)))
	if err != nil {
		return p, err
	}
	board := s.modelPrefix()
	if board != "" && f.Model == board {
		p.next = theirs
		// What does not come from a settings file: what the unit is and has at this moment, and the lines it keeps.
		p.next.GitHubRepo, p.next.VerboseLog, p.next.DebugTelemetry, p.next.SdHighSpeed, p.next.Scope = now.GitHubRepo, now.VerboseLog, now.DebugTelemetry, now.SdHighSpeed, now.Scope
		p.next.CloudAvailable, p.next.SettingsUnsaved = now.CloudAvailable, now.SettingsUnsaved
		p.next.PairedView = false
		p.ui = copyUIExport(p.next)
	} else {
		p.ui = copyUIForBoard(theirs, f.Model)
		delete(p.ui, "sdHighSpeed")
		if p.next, p.skipped, err = copyUIMerge(now, p.ui, board); err != nil {
			return p, err
		}
	}
	p.changed = changedSettings(now, p.next)
	p.extras = s.copyExtrasFor(copyBundle{Views: f.Views, Midi: f.Midi})
	return p, nil
}

// changedSettings names the settings two states differ in.
func changedSettings(a, b uiSettings) []string {
	read := func(v uiSettings) map[string]any {
		var out map[string]any
		raw, _ := json.Marshal(v)
		_ = json.Unmarshal(raw, &out)
		return out
	}
	x, y := read(a), read(b)
	var out []string
	for key := range y {
		if !reflect.DeepEqual(x[key], y[key]) {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

// loadSettingsFile puts a file to work, and keeps the state before it for "Undo".
func (s *Server) loadSettingsFile(f settingsFile, undo bool) (settingsPlan, error) {
	before, beforeErr := s.settingsFileNowResult()
	if beforeErr != nil {
		return settingsPlan{}, beforeErr
	}
	s.uiMu.Lock()
	p, err := s.planSettingsFileLocked(f)
	if err == nil {
		err = os.MkdirAll(s.copyDir(), 0o700)
	}
	if err == nil && !undo {
		err = s.writeCopyJSON(settingsFileUndo, before)
	}
	if err == nil {
		err = s.saveUI(p.next)
	}
	if err == nil && len(p.extras.views) > 0 {
		var views []byte
		if views, err = s.planCopyViewsLocked(p.next, p.ui, p.extras.views); err == nil && views != nil {
			err = writeAtomic(s.uiDir(), viewsFile, views)
		}
	}
	s.uiMu.Unlock()
	if err == nil {
		err = s.applyCopyMidi(p.extras.midi)
	}
	if err == nil && undo {
		err = os.Remove(filepath.Join(s.copyDir(), settingsFileUndo))
	}
	return p, err
}

// settingsFileGet downloads the file.
func (s *Server) settingsFileGet(w http.ResponseWriter, r *http.Request) {
	f, err := s.settingsFileNowResult()
	if err != nil {
		fail(w, http.StatusServiceUnavailable, err)
		return
	}
	name := "enginex-settings"
	if f.Model != "" {
		name += "-" + strings.ToLower(f.Model)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name+"-"+time.Now().Format("2006-01-02")+".json"))
	b, _ := json.MarshalIndent(f, "", "  ")
	w.Write(append(b, '\n'))
}

// settingsFilePost: ?look=1 says what a file would change, ?undo=1 takes the last one back, without either the file is loaded.
func (s *Server) settingsFilePost(w http.ResponseWriter, r *http.Request) {
	var f settingsFile
	look, undo := r.URL.Query().Get("look") == "1", r.URL.Query().Get("undo") == "1"
	if undo {
		if err := s.readCopyJSON(settingsFileUndo, &f); err != nil {
			fail(w, http.StatusConflict, errors.New("there is nothing to undo"))
			return
		}
	} else if !inputBounded(w, r, &f, settingsFileLimit) {
		return
	}
	var p settingsPlan
	var err error
	if look {
		s.uiMu.Lock()
		p, err = s.planSettingsFileLocked(f)
		s.uiMu.Unlock()
	} else {
		s.copyMu.Lock()
		p, err = s.loadSettingsFile(f, undo)
		s.copyMu.Unlock()
	}
	if err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	presets := 0
	if p.extras.midi != nil {
		presets = len(p.extras.midi.Presets)
	}
	_, statErr := os.Stat(filepath.Join(s.copyDir(), settingsFileUndo))
	respond(w, map[string]any{"saved": f.Saved, "model": f.Model, "sameModel": f.Model != "" && f.Model == s.modelPrefix(), "changed": p.changed, "skipped": append([]string{}, p.skipped...),
		"views": len(p.extras.views), "midi": presets, "noMidiMapper": p.extras.noMapper, "undo": statErr == nil})
}
