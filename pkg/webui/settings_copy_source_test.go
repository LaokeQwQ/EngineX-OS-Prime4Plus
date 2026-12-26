package webui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// asBoard makes this deck the given model for the rest of the test.
func asBoard(t *testing.T, code string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "compatible")
	if err := os.WriteFile(p, []byte("inmusic,"+code+"\x00rockchip,rk3288\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := deviceCompatiblePath
	deviceCompatiblePath = p
	t.Cleanup(func() { deviceCompatiblePath = old })
}

// What a model has no use for stays in its file and must not travel: an old upfader_echo=1 of a PRIME 4 G2 (its own Fader FX
// buttons) armed Fader Echo on a PRIME 4, and a setting the source never offers replaced the destination's own choice.
func TestSettingsCopyLeavesOutWhatTheSourceDoesNotUse(t *testing.T) {
	stored := uiSettings{UpfaderEcho: true, SdHighSpeed: true, StemsFX: true, JogNudgeCurve: "cdj", SrcMode: "cubic", BeatJumpPads: true}
	for _, c := range []struct {
		code      string
		sent, not []string
	}{
		{"jp24", []string{"beatJumpPads"}, []string{"upfaderEcho", "sdHighSpeed", "stemsFx", "jogNudgeCurve", "srcMode"}},
		{"rmz2", []string{"beatJumpPads"}, []string{"upfaderEcho", "sdHighSpeed"}},
		{"jc11", []string{"upfaderEcho", "sdHighSpeed", "stemsFx", "beatJumpPads"}, []string{"jogNudgeCurve", "srcMode"}},
		{"jp07", []string{"sdHighSpeed", "stemsFx", "jogNudgeCurve", "srcMode"}, []string{"upfaderEcho"}},
	} {
		t.Run(c.code, func(t *testing.T) {
			asBoard(t, c.code)
			got := copyUIForOthers(stored)
			for _, key := range c.sent {
				if _, ok := got[key]; !ok {
					t.Errorf("%s uses %s and does not send it", c.code, key)
				}
			}
			for _, key := range c.not {
				if v, ok := got[key]; ok {
					t.Errorf("%s has no use for %s and sends %s", c.code, key, v)
				}
			}
			// The deck's own undo keeps everything.
			if _, ok := copyUIExport(stored)["upfaderEcho"]; !ok {
				t.Error("the undo copy lost upfaderEcho")
			}
		})
	}
}

// The other direction: a PRIME 4's Fader Echo is not taken in by a model with its own Fader FX buttons, so it cannot
// travel back from there later. An older sender still sends it.
func TestSettingsCopyFaderEchoStaysOffFaderFXModels(t *testing.T) {
	payload := map[string]json.RawMessage{"upfaderEcho": json.RawMessage("true")}
	for _, board := range []string{"PRIME4G2", "SYSTEMONE"} {
		got, skipped, err := copyUIMerge(uiSettings{}, payload, board)
		if err != nil || got.UpfaderEcho {
			t.Errorf("%s took Fader Echo in: %v %v %v", board, got.UpfaderEcho, skipped, err)
		}
	}
	if got, _, err := copyUIMerge(uiSettings{}, payload, "PRIME4"); err != nil || !got.UpfaderEcho {
		t.Errorf("PRIME4 did not take Fader Echo: %v", err)
	}
}
