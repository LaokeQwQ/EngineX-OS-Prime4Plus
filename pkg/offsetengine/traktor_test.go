package offsetengine

import (
	"bytes"
	"testing"

	tf "github.com/Cd1s/EngineX-OS/internal/testfixture"
)

// #505: Traktor's MP3 positions reach Engine's timeline by the encoder delay plus 529 on a LAME
// file (Engine trims the Info frame, the delay and 529; Traktor the Info frame only), by nothing on a
// file without a tag frame, and not at all where Traktor's behaviour is unknown.
func TestTraktorToEngine(t *testing.T) {
	probe := func(b []byte) Facts {
		t.Helper()
		f, err := ProbeReader(bytes.NewReader(b), int64(len(b)), "x.mp3")
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	lame := probe(tf.MP3Stream44k(8, 576))
	if r := TraktorToEngine(lame); !r.OK || r.Delta != 576+529 || r.Status != Inferred || r.Class != "mp3:Info:LAME" {
		t.Fatalf("LAME Info: %+v", r)
	}
	other := probe(tf.MP3Stream44k(8, 1000))
	if r := TraktorToEngine(other); !r.OK || r.Delta != 1000+529 {
		t.Fatalf("delay 1000: %+v", r)
	}
	// Strip the Info tag: a plain CBR stream, which every decoder starts at its first frame.
	plain := tf.MP3Stream44k(8, 576)
	copy(plain[36:], make([]byte, 40))
	if r := TraktorToEngine(probe(plain)); !r.OK || r.Delta != 0 || r.Class != "mp3:none:none" {
		t.Fatalf("plain CBR: %+v", r)
	}
	if r := TraktorToEngine(Facts{Format: "flac", SampleRate: 44100}); r.OK {
		t.Fatalf("FLAC: %+v", r)
	}
	if r := TraktorToEngine(Facts{Format: "mp3", Tag: "", JunkTag: "Info", SampleRate: 44100, F: 1152}); r.OK {
		t.Fatalf("junk before the first frame must stay open: %+v", r)
	}
	// The Traktor timeline never changes what the rekordbox import applies.
	if d := RekordboxToEngine(lame, 0); d.Result.OK && d.Result.Delta != 1152+576+529 {
		t.Fatalf("rekordbox: %+v", d)
	}
}
