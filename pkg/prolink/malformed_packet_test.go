package prolink

import (
	"bytes"
	"errors"
	"io"
	"math"
	"testing"
	"testing/iotest"
)

// No network sockets: a complete fixture is the positive control for each
// port. Missing headers and frames delivered to a different port are dropped.
func TestPlayerPacketPortIsolation(t *testing.T) {
	r := exportRun{player: 4}
	deck := ExportDeck{BPM: 120}
	for _, tc := range []struct {
		name string
		wire []byte
		port int
	}{
		{"announce", r.announcement(), 50000}, {"beat", r.beatPacket(deck, 0, 0), 50001}, {"status", r.statusFor(r.player, deck, false), 50002},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if d, err := ParsePacket(tc.wire, tc.port, nil); err != nil || d.Number != 4 {
				t.Fatalf("control: player=%d err=%v", d.Number, err)
			}
			for _, port := range []int{50000, 50001, 50002} {
				if port != tc.port {
					if _, err := ParsePacket(tc.wire, port, nil); err == nil {
						t.Errorf("accepted on port %d", port)
					}
				}
			}
			if _, err := ParsePacket(tc.wire[:10], tc.port, nil); err == nil {
				t.Error("accepted incomplete header")
			}
			other := bytes.Clone(tc.wire)
			clear(other[:10])
			if _, err := ParsePacket(other, tc.port, nil); err == nil {
				t.Error("accepted non-Pro-Link header")
			}
		})
	}
}

func TestDBServerIncompleteFinalArgument(t *testing.T) {
	m := dbMessage{tx: 42, kind: 0x4001, args: []dbField{dbNumber(1), dbString("Playlist 音")}}
	raw := m.bytes()
	_, err := readDBMessage(iotest.OneByteReader(bytes.NewReader(raw[:len(raw)-1])))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("incomplete string: got %v, want io.ErrUnexpectedEOF", err)
	}
}

func FuzzProLinkBeatRoundTrip(f *testing.F) {
	f.Add(uint16(12000), int8(0), uint8(0), uint8(1))
	f.Add(uint16(5800), int8(-16), uint8(3), uint8(2))
	f.Fuzz(func(t *testing.T, tempo uint16, pitch int8, phase, player uint8) {
		r := exportRun{player: 1 + player%4}
		d := ExportDeck{BPM: float64(6000+tempo%12001) / 100, Pitch: float64(pitch%33) / 2}
		i := int(phase % 4)
		b := r.beatPacket(d, i, 0)
		got, err := ParsePacket(b, 50001, nil)
		if err != nil {
			t.Fatal(err)
		}
		const pitchLSB = 100.0 / 0x100000
		if got.Number != r.player || got.BeatInBar != byte(i+1) || !got.Playing || math.Abs(got.BPM-d.BPM) > 1e-9 || math.Abs(got.Pitch-d.Pitch) > pitchLSB/2+1e-9 || math.Abs(got.EffectiveBPM-d.BPM*(1+d.Pitch/100)) > d.BPM*pitchLSB/200+1e-9 {
			t.Fatalf("beat round trip: player %d beat %d BPM %v pitch %v effective BPM %v", got.Number, got.BeatInBar, got.BPM, got.Pitch, got.EffectiveBPM)
		}
	})
}

// A complete, short UTF-16 field may arrive one byte at a time. It must
// consume one frame, not the next transaction on the same reader.
func FuzzDBServerFrameRoundTrip(f *testing.F) {
	f.Add(uint32(15), uint8(0), uint16(7))
	f.Add(uint32(47), uint8(2), uint16(21))
	f.Fuzz(func(t *testing.T, tx uint32, pick uint8, track uint16) {
		names := [...]string{"", "Menú", "曲名", "🎧", "Piste 02"}
		label := names[int(pick)%len(names)]
		m := dbMessage{tx: tx, kind: 0x4101, args: []dbField{dbString(label), dbNumber(uint32(track))}}
		next := dbMessage{tx: tx + 1, kind: 0x4201}
		r := iotest.OneByteReader(bytes.NewReader(append(m.bytes(), next.bytes()...)))
		a, err := readDBMessage(r)
		if err != nil {
			t.Fatal(err)
		}
		if a.tx != tx || a.kind != m.kind || len(a.args) != 2 || a.args[0].tag != 0x26 || a.args[0].text() != label || a.args[1].tag != 0x11 || a.args[1].n != uint32(track) {
			t.Fatalf("first frame mismatch: %+v", a)
		}
		b, err := readDBMessage(r)
		if err != nil || b.tx != next.tx || b.kind != next.kind || len(b.args) != 0 {
			t.Fatalf("next frame: %+v, %v", b, err)
		}
		if _, err := readDBMessage(r); !errors.Is(err, io.EOF) {
			t.Fatalf("trailing data: %v", err)
		}
	})
}
