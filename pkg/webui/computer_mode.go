package webui

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// "Start in Computer Mode" (#571): the first start after power-on goes straight to Engine's own Computer Mode. The choice is one word in
// a file of its own beside ui/, read by engine-ui-guard (cm_start there) before anything of the DJ software starts. It is not a line of
// settings.conf: the starter takes "next" back by itself, and a stream-sync that writes the whole settings file at that moment would bring
// it back. A file of its own also never travels with a settings copy: another unit must not start as a controller because this one does.
const computerModeStartFile = "start-computer-mode"

// next: the next start only. always: every power-on (Exit still brings the DJ software). button: only when VIEW is pressed meanwhile.
var uiComputerModeStarts = []string{"off", "next", "always", "button"}

// computerModeBoard: the models whose Engine 5.4.0 says Config.device.hasComputerMode: all with a 32-bit system.
func computerModeBoard(board string) bool { return board != "" && !az04Boards[board] }

func (s *Server) computerModeStartPath() string {
	return filepath.Join(filepath.Dir(filepath.Clean(s.uiDir())), computerModeStartFile)
}

func (s *Server) computerModeStart() string {
	b, err := os.ReadFile(s.computerModeStartPath())
	if err != nil {
		return "off"
	}
	word, _, _ := strings.Cut(string(b), "\n")
	if word == "off" || !slices.Contains(uiComputerModeStarts, word) {
		return "off" // as the starter reads it
	}
	return word
}

func (s *Server) computerModeStartUpdate(w http.ResponseWriter, r *http.Request, mode string) {
	if !slices.Contains(uiComputerModeStarts, mode) {
		s.failUI(w, http.StatusBadRequest, errors.New("invalid setting"))
		return
	}
	if mode != "off" && !computerModeBoard(imagePrefix(deviceCompatible())) {
		s.failUI(w, http.StatusBadRequest, errors.New("this model has no Computer Mode"))
		return
	}
	path := s.computerModeStartPath()
	s.uiMu.Lock()
	endMut := s.beginUIMutation()
	changed := s.computerModeStart() != mode
	var err error
	if mode != "off" {
		err = writeBootAtomic(filepath.Dir(path), computerModeStartFile, []byte(mode+"\n"), true)
	} else if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err == nil {
		// A choice made now is meant: the note of a start that was cut short (the starter's) does not skip the next one.
		_ = os.Remove(filepath.Join(filepath.Dir(path), ".start-computer-mode-try"))
		if d, derr := os.Open(filepath.Dir(path)); derr == nil { // the unit is switched off a moment later
			_ = d.Sync()
			_ = d.Close()
		}
	}
	endMut(err == nil && changed)
	s.uiMu.Unlock()
	if err != nil {
		log.Printf("stream-sync: start in Computer Mode not saved: %v", err)
		s.failUI(w, http.StatusInternalServerError, errors.New("could not save the setting"))
		return
	}
	s.uiStatus(w, r)
}
