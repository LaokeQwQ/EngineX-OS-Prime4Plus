package rekordbox

import (
	"database/sql/driver"
	"math"
	"strings"
	"testing"
)

type fakeSQLRecord map[string]any

func (f fakeSQLRecord) raw(names ...string) driver.Value {
	for _, n := range names {
		if v, ok := f[n]; ok {
			return v
		}
	}
	return nil
}

func (f fakeSQLRecord) get(names ...string) string {
	return driverString(f.raw(names...))
}

func (f fakeSQLRecord) num(names ...string) uint32 {
	return driverNumAt([]driver.Value{f.raw(names...)}, 0)
}

func (f fakeSQLRecord) sint(names ...string) (int64, bool) {
	return driverInt(f.raw(names...))
}

func (f fakeSQLRecord) decimal(names ...string) float64 {
	return driverDecimal(f.raw(names...))
}

func TestR2_ParseSQLiteCueSubMsAcrossRoundingBoundary(t *testing.T) {
	// P0 #3: sub-millisecond dummy outUsec straddling a .500 ms rounding boundary
	// (e.g. 1000499 -> 1000500 us or 1000300 -> 1000600 us) with no loop metadata
	// must stay a regular cue (Loop=false, EndMS=0), never a 1 ms phantom loop.
	for _, tc := range []struct {
		name    string
		inUsec  int64
		outUsec int64
		wantMS  uint32
	}{
		{"1us_across_half_ms", 1000499, 1000500, 1000},
		{"300us_across_half_ms", 1000300, 1000600, 1000},
		{"999us_delta", 2000100, 2001099, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := fakeSQLRecord{
				"kind":    int64(1),
				"inUsec":  tc.inUsec,
				"outUsec": tc.outUsec,
			}
			cue, ok := parseSQLiteCue(rec)
			if !ok {
				t.Fatalf("parseSQLiteCue returned ok=false")
			}
			if cue.Loop || cue.EndMS != 0 {
				t.Fatalf("sub-ms dummy cue became phantom loop: %+v", cue)
			}
			if cue.TimeMS != tc.wantMS {
				t.Fatalf("TimeMS=%d, want %d", cue.TimeMS, tc.wantMS)
			}
		})
	}

	// Real loop (>= 1000 us) without extra loop metadata still parses as a loop.
	realLoop, ok := parseSQLiteCue(fakeSQLRecord{
		"kind":    int64(2),
		"inUsec":  int64(1000000),
		"outUsec": int64(2000000),
	})
	if !ok || !realLoop.Loop || realLoop.TimeMS != 1000 || realLoop.EndMS != 2000 {
		t.Fatalf("real loop lost: ok=%v cue=%+v", ok, realLoop)
	}

	// Explicit loop metadata with sub-ms delta still preserves loop flag.
	metaLoop, ok := parseSQLiteCue(fakeSQLRecord{
		"kind":                int64(3),
		"inUsec":              int64(1000499),
		"outUsec":             int64(1000500),
		"beatLoopNumerator":   int64(1),
		"beatLoopDenominator": int64(32),
	})
	if !ok || !metaLoop.Loop || metaLoop.EndMS <= metaLoop.TimeMS {
		t.Fatalf("explicit metadata loop lost: ok=%v cue=%+v", ok, metaLoop)
	}
}

func TestR2_OneLibraryRejectsNegativeNaNInfBPMAndDuration(t *testing.T) {
	p := contentProjection{
		id:      0,
		path:    1,
		bpmX100: 2,
		bpm:     3,
		length:  4,
	}
	badVals := []driver.Value{"NaN", "+Inf", "-Inf", "-128.5", math.NaN(), math.Inf(1), math.Inf(-1), -42.0}
	for _, v := range badVals {
		if got := driverDecimal(v); math.IsNaN(got) || math.IsInf(got, 0) {
			t.Fatalf("driverDecimal(%v) = %v, want finite", v, got)
		}
		vals := []driver.Value{int64(1), "/Music/a.mp3", nil, v, v}
		if got := parseContentBPM(vals, p); got != 0 {
			t.Fatalf("parseContentBPM(%v) = %v, want 0", v, got)
		}
		tr := buildOneLibraryTrack(vals, p, map[string]map[uint32]string{}, map[uint32]string{})
		if tr.BPM != 0 || tr.Duration != 0 {
			t.Fatalf("buildOneLibraryTrack(%v): BPM=%v Duration=%v, want 0/0", v, tr.BPM, tr.Duration)
		}
		// Also test bpmX100 path with bad string/float values.
		valsX100 := []driver.Value{int64(1), "/Music/a.mp3", v, nil, 180.0}
		if got := parseContentBPM(valsX100, p); got != 0 {
			t.Fatalf("parseContentBPM(bpmX100=%v) = %v, want 0", v, got)
		}
	}
}

func TestR2_DeviceSQLASCIITrimsNULDecodesCP1252AndGuardsEncodeLen(t *testing.T) {
	// 1. Trailing NUL padding trimmed in both short and long ASCII strings.
	shortBuf := []byte{byte((6+1)<<1 | 1), 'a', '.', 'm', 'p', '3', 0x00}
	got, err := readDeviceSQLString(shortBuf, 0)
	if err != nil || got != "a.mp3" {
		t.Fatalf("short ASCII with trailing NUL: got=(%q, %v), want (%q, nil)", got, err, "a.mp3")
	}
	longBody := []byte("track.mp3\x00\x00")
	longBuf := make([]byte, 4+len(longBody))
	longBuf[0] = strKindLongASCII
	longBuf[1] = byte(len(longBuf))
	longBuf[2] = byte(len(longBuf) >> 8)
	copy(longBuf[4:], longBody)
	got, err = readDeviceSQLString(longBuf, 0)
	if err != nil || got != "track.mp3" {
		t.Fatalf("long ASCII with trailing NUL: got=(%q, %v), want (%q, nil)", got, err, "track.mp3")
	}

	// 2. CP1252 0x80..0x9F printable runes decoded properly instead of C1 control codes.
	// 0x80=€, 0x91=‘, 0x92=’, 0x93=“, 0x94=”, 0x96=–, 0x97=—, 0x99=™
	cpBytes := []byte{0x80, ' ', 0x91, 'A', 0x92, ' ', 0x93, 'B', 0x94, ' ', 0x96, 0x97, 0x99, 0x00}
	wantCP := "€ ‘A’ “B” –—™"
	if dec := decodeDeviceSQLASCII(cpBytes); dec != wantCP {
		t.Fatalf("decodeDeviceSQLASCII(CP1252) = %q, want %q", dec, wantCP)
	}

	// 3. EncodeDeviceSQLString guards uint16 length overflow (> 65535 bytes) for ASCII and UTF-16LE.
	hugeASCII := strings.Repeat("A", 70000)
	encASCII := EncodeDeviceSQLString(hugeASCII)
	if len(encASCII) > 0xffff {
		t.Fatalf("encoded huge ASCII len=%d exceeds uint16 max 65535", len(encASCII))
	}
	decASCII, err := readDeviceSQLString(encASCII, 0)
	if err != nil || len(decASCII) != maxDeviceSQLLongASCIIBody {
		t.Fatalf("round-trip huge ASCII: len=%d err=%v, want len=%d", len(decASCII), err, maxDeviceSQLLongASCIIBody)
	}

	// Surrogate pair boundary check: repeat 4-byte emoji (2 UTF-16 code units each) past 32765 units.
	hugeUTF16 := strings.Repeat("🎵", 20000)
	encUTF16 := EncodeDeviceSQLString(hugeUTF16)
	if len(encUTF16) > 0xffff {
		t.Fatalf("encoded huge UTF-16 len=%d exceeds uint16 max 65535", len(encUTF16))
	}
	decUTF16, err := readDeviceSQLString(encUTF16, 0)
	if err != nil {
		t.Fatalf("round-trip huge UTF-16 failed: %v", err)
	}
	if strings.ContainsRune(decUTF16, '\uFFFD') {
		t.Fatalf("truncated UTF-16 split surrogate pair (contains U+FFFD)")
	}
}
