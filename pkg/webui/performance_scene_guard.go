package webui

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

var errPerformanceBusy = errors.New("performance scene requires confirmed idle")

// Scene files stay in the browser. Only a single, bounded settings patch
// reaches uiUpdate. Check the raw request before uiUpdate handles special
// settings such as restart or takes uiMu (failUI reads the current revision).
func (s *Server) guardPerformanceScene(w http.ResponseWriter, r *http.Request) bool {
	return s.guardPerformanceSceneForBoard(w, r, imagePrefix(deviceCompatible()))
}

func (s *Server) guardPerformanceSceneForBoard(w http.ResponseWriter, r *http.Request, board string) bool {
	if board != "PRIME4PLUS" {
		s.failUI(w, http.StatusForbidden, errors.New("performance scenes require PRIME 4+"))
		return false
	}
	if r.Method != http.MethodPost || r.URL.Path != "/api/ui" || r.ContentLength != 0 ||
		len(r.TransferEncoding) > 0 || len(r.URL.RawQuery) > 4096 || !validSceneQuery(r.URL.RawQuery) {
		s.failUI(w, http.StatusBadRequest, errors.New("invalid performance scene"))
		return false
	}
	// Remapping a held pad can lose its release. A lack of telemetry is not
	// silence: require a fresh idle report from QML or the DSP heartbeat.
	if s.anyDeckPlaying() {
		s.failUI(w, http.StatusConflict, errPerformanceBusy)
		return false
	}
	return true
}

func validSceneQuery(raw string) bool {
	q, err := url.ParseQuery(raw)
	if err != nil || len(q) < 2 || len(q["applyScene"]) != 1 || q.Get("applyScene") != "1" {
		return false
	}
	if q.Has("guideA") != q.Has("guideB") || (q.Has("guideA") && q.Get("guideA") == q.Get("guideB")) {
		return false
	}
	delete(q, "applyScene")
	for key, values := range q {
		if len(values) != 1 || !validSceneValue(key, values[0]) {
			return false
		}
	}
	return true
}

// Keep this list explicit even as the console grows new setting names.
// In particular, never accept transport, faders, services or a restart here.
func validSceneValue(key, v string) bool {
	switch key {
	case "customPadsSplit", "keyShiftPads", "keyPlayHold", "keyPlayVocal",
		"buildSpace", "wordDecay", "relayLatch", "dropGuide", "vocalRadar":
		return v == "0" || v == "1"
	case "padModeSlots":
		slots, ok := parsePadModeSlots(v)
		return ok && strings.Join(slots, ",") == v
	case "customPads":
		pads, ok := parseCustomPads(v)
		return ok && strings.Join(pads, ",") == v
	case "keyShiftCue":
		return len(v) == 1 && v[0] >= '0' && v[0] <= '8'
	case "keyPlayScale":
		return v == "chromatic" || v == "major" || v == "minor"
	case "keyPlayGlide":
		return v == "off" || v == "short" || v == "long"
	case "buildCurve":
		return v == "even" || v == "late" || v == "early"
	case "wordPitch":
		return slices.Contains([]string{"0", "12", "-12", "7", "-5"}, v)
	case "guideA", "guideB":
		return len(v) == 1 && v[0] >= '1' && v[0] <= '4'
	case "guideCueA", "guideCueB":
		return len(v) == 1 && v[0] >= '1' && v[0] <= '8'
	case "radarBars":
		return v == "8" || v == "16" || v == "32"
	}
	return false
}
