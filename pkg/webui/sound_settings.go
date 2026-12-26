package webui

import (
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// EngineX's own Output EQ (#511) and Mic FX (#493). Both run in engine_ui_hook.c (output_eq.h, mic_fx.h) from settings.conf; neither
// uses Engine's own licensed features of the same names.

const (
	outputEQMaxDB      = 12 // SC_OEQ_MAX_DB
	headphoneGainMaxDB = 10 // SC_HP_MAX_DB, as the official setting
)

// headphoneGainBoards are the models whose headphones Engine mixes itself (headphone_pair_of in engine_ui_hook.c has the same list, with the output
// pair). PRIME 4 and PRIME 4+ have the official Headphone Gain for their mixer chip; players have no headphone socket.
var headphoneGainBoards = map[string]bool{
	"PRIMEGO": true, "PRIMEGOPLUS": true, "PRIME2": true, "MIXSTREAMPRO": true, "MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true,
	"SCLIVE2": true, "SCLIVE4": true, "PRIME4G2": true, "SYSTEMONE": true,
}

var (
	uiMicFXTypes = []string{"off", "reverb", "echo"}
	// Mic 2 plays what Mic 1 plays unless it has a setting of its own.
	uiMicFX2Types = []string{"same", "off", "reverb", "echo"}
	uiMicFXBeats  = []string{"0.25", "0.5", "0.75", "1"}
	// The official microphone echo of the 64-bit models (#547, mic_echo_beat.h): "off" is its own Slow, Med or Fast.
	uiMicEchoBeats = []string{"off", "0.25", "0.5", "0.75", "1"}
)

func validOutputEQ(n int) bool { return n >= -outputEQMaxDB && n <= outputEQMaxDB }

func validHeadphoneGain(n int) bool { return n >= -headphoneGainMaxDB && n <= headphoneGainMaxDB }

func (v *uiSettings) outputEQBand(key string) *int {
	switch key {
	case "output_eq_low", "outputEqLow":
		return &v.OutputEQLow
	case "output_eq_mid", "outputEqMid":
		return &v.OutputEQMid
	}
	return &v.OutputEQHigh
}

// soundText is their part of settings.conf: only what differs from the defaults. The values of a switched-off EQ are kept.
func (v uiSettings) soundText() string {
	text := ""
	if v.OutputEQ {
		text += "output_eq=1\n"
	}
	if v.OutputEQBooth {
		text += "output_eq_booth=1\n"
	}
	for _, key := range []string{"output_eq_low", "output_eq_mid", "output_eq_high"} {
		if n := *v.outputEQBand(key); n != 0 && validOutputEQ(n) {
			text += key + "=" + strconv.Itoa(n) + "\n"
		}
	}
	if v.HeadphoneGain != 0 && validHeadphoneGain(v.HeadphoneGain) {
		text += "headphone_gain=" + strconv.Itoa(v.HeadphoneGain) + "\n"
	}
	if v.MicFX != "off" && slices.Contains(uiMicFXTypes, v.MicFX) {
		text += "mic_fx=" + v.MicFX + "\n"
	}
	if v.MicFXAmount != 50 && v.MicFXAmount >= 0 && v.MicFXAmount <= 100 {
		text += "mic_fx_amount=" + strconv.Itoa(v.MicFXAmount) + "\n"
	}
	if v.MicFXBeats != "0.5" && slices.Contains(uiMicFXBeats, v.MicFXBeats) {
		text += "mic_fx_beats=" + v.MicFXBeats + "\n"
	}
	if v.MicFX2 != "same" && slices.Contains(uiMicFX2Types, v.MicFX2) {
		text += "mic_fx_2=" + v.MicFX2 + "\n"
	}
	if v.MicFX2Amount != 50 && v.MicFX2Amount >= 0 && v.MicFX2Amount <= 100 {
		text += "mic_fx_2_amount=" + strconv.Itoa(v.MicFX2Amount) + "\n"
	}
	if v.MicEchoBeats != "off" && slices.Contains(uiMicEchoBeats, v.MicEchoBeats) {
		text += "mic_echo_beats=" + v.MicEchoBeats + "\n"
	}
	return text
}

// updateSound takes their keys of a settings request; nothing is changed when one of them is not valid.
func (v *uiSettings) updateSound(q url.Values) error {
	bad := errors.New("invalid setting")
	next := *v
	for key, on := range map[string]*bool{"outputEq": &next.OutputEQ, "outputEqBooth": &next.OutputEQBooth} {
		if q.Has(key) {
			if val := q.Get(key); val != "0" && val != "1" {
				return bad
			}
			*on = q.Get(key) == "1"
		}
	}
	for _, key := range []string{"outputEqLow", "outputEqMid", "outputEqHigh"} {
		if q.Has(key) {
			n, err := strconv.Atoi(q.Get(key))
			if err != nil || !validOutputEQ(n) {
				return bad
			}
			*next.outputEQBand(key) = n
		}
	}
	if q.Has("headphoneGain") {
		n, err := strconv.Atoi(q.Get("headphoneGain"))
		if err != nil || !validHeadphoneGain(n) {
			return bad
		}
		next.HeadphoneGain = n
	}
	if q.Has("micFx") {
		if next.MicFX = q.Get("micFx"); !slices.Contains(uiMicFXTypes, next.MicFX) {
			return bad
		}
	}
	if q.Has("micFx2") {
		if next.MicFX2 = q.Get("micFx2"); !slices.Contains(uiMicFX2Types, next.MicFX2) {
			return bad
		}
	}
	for key, amount := range map[string]*int{"micFxAmount": &next.MicFXAmount, "micFx2Amount": &next.MicFX2Amount} {
		if q.Has(key) {
			n, err := strconv.Atoi(q.Get(key))
			if err != nil || n < 0 || n > 100 {
				return bad
			}
			*amount = n
		}
	}
	if q.Has("micFxBeats") {
		if next.MicFXBeats = q.Get("micFxBeats"); !slices.Contains(uiMicFXBeats, next.MicFXBeats) {
			return bad
		}
	}
	if q.Has("micEchoBeats") {
		if next.MicEchoBeats = q.Get("micEchoBeats"); !slices.Contains(uiMicEchoBeats, next.MicEchoBeats) {
			return bad
		}
	}
	*v = next
	return nil
}

// micFXAuxPath is there while SC LIVE 4's second input is AUX (engine_ui_hook.c, mic_fx_aux_publish).
var micFXAuxPath = "/run/enginex/mic2-aux"

// mic2Aux says that Mic 2 is no microphone just now, so the Web Console hides its rows.
func mic2Aux(c uiCapabilities) bool {
	if !c.MicFX2 {
		return false
	}
	_, err := os.Stat(micFXAuxPath)
	return err == nil
}

// micFXTempoPath is in RAM: the tempo changes with every mix and must not wear the deck's storage.
var micFXTempoPath = "/run/enginex/mic-fx-bpm"

// micFXTempo keeps the lead deck's tempo where the hook reads it for the Mic FX Echo and for the official one on the beat (POST /v1/enginex/mic-fx/tempo?bpm=).
func (s *Server) micFXTempo(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, 1024))
	bpm, err := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("bpm")), 64)
	if err != nil || math.IsNaN(bpm) || bpm < 30 || bpm > 300 {
		fail(w, http.StatusBadRequest, errors.New("bpm must be 30 to 300"))
		return
	}
	text := []byte(strconv.FormatFloat(bpm, 'f', 2, 64) + "\n")
	tmp := micFXTempoPath + ".new"
	if err = os.MkdirAll(filepath.Dir(micFXTempoPath), 0o755); err == nil {
		if err = os.WriteFile(tmp, text, 0o644); err == nil {
			err = os.Rename(tmp, micFXTempoPath)
		}
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	respond(w, map[string]any{"bpm": bpm})
}
