package rekordbox

import (
	"bytes"
	"encoding/binary"
	"testing"
	"unicode/utf8"
)

func TestReadDeviceSQLStringLatin1Fallback(t *testing.T) {
	shortCases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"cafe", []byte{'C', 'a', 'f', 0xe9}, "Café"},
		{"uber", []byte{0xdc, 'b', 'e', 'r'}, "Über"},
		{"senor", []byte{'S', 'e', 0xf1, 'o', 'r'}, "Señor"},
		{"bjork", []byte{'B', 'j', 0xf6, 'r', 'k'}, "Björk"},
		{"valid_utf8_preserved", []byte("周杰伦 - Café"), "周杰伦 - Café"},
	}
	for _, tc := range shortCases {
		t.Run("short_"+tc.name, func(t *testing.T) {
			buf := append([]byte{byte((len(tc.raw)+1)<<1 | 1)}, tc.raw...)
			got, err := readDeviceSQLString(buf, 0)
			if err != nil {
				t.Fatalf("readDeviceSQLString: %v", err)
			}
			if !utf8.ValidString(got) || got != tc.want {
				t.Fatalf("got %q (valid=%v), want %q", got, utf8.ValidString(got), tc.want)
			}
		})
	}

	// Long ASCII (kind 0x40) with ISO-8859-1 high bytes beyond short-string length limit.
	longRaw := append(bytes.Repeat([]byte{'A'}, 140), []byte{' ', 'C', 'a', 'f', 0xe9, ' ', 0xdc, 'b', 'e', 'r', ' ', 'S', 'e', 0xf1, 'o', 'r', ' ', 'B', 'j', 0xf6, 'r', 'k'}...)
	longBuf := make([]byte, 4+len(longRaw))
	longBuf[0] = strKindLongASCII
	binary.LittleEndian.PutUint16(longBuf[1:], uint16(len(longBuf)))
	copy(longBuf[4:], longRaw)
	got, err := readDeviceSQLString(longBuf, 0)
	if err != nil {
		t.Fatalf("readDeviceSQLString(long latin1): %v", err)
	}
	want := string(bytes.Repeat([]byte{'A'}, 140)) + " Café Über Señor Björk"
	if !utf8.ValidString(got) || got != want {
		t.Fatalf("long latin1 got %q (valid=%v), want %q", got, utf8.ValidString(got), want)
	}
}

func TestParseSQLiteCueDjaySubMsDummyOutUsec(t *testing.T) {
	// Sub-millisecond dummy outUsec delta without loop metadata must remain a regular Hot Cue,
	// never a 1ms loop that hijacks Hot Cue triggering.
	for _, tc := range []struct {
		name     string
		rec      map[string]string
		wantLoop bool
		wantEnd  uint32
		wantAct  bool
	}{
		{
			name:     "djay_1us_dummy_hot_cue",
			rec:      map[string]string{"kind": "1", "inUsec": "1000000", "outUsec": "1000001"},
			wantLoop: false,
			wantEnd:  0,
		},
		{
			name:     "djay_499us_dummy_hot_cue",
			rec:      map[string]string{"kind": "2", "inUsec": "1000000", "outUsec": "1000499", "beatLoopNumerator": "0", "beatLoopDenominator": "0"},
			wantLoop: false,
			wantEnd:  0,
		},
		{
			name:     "explicit_beat_loop_sub_ms_kept",
			rec:      map[string]string{"kind": "3", "inUsec": "1000000", "outUsec": "1000001", "beatLoopNumerator": "4", "beatLoopDenominator": "1"},
			wantLoop: true,
			wantEnd:  1001,
		},
		{
			name:     "explicit_active_loop_sub_ms_kept",
			rec:      map[string]string{"kind": "4", "inUsec": "1000000", "outUsec": "1000001", "isActiveLoop": "1"},
			wantLoop: true,
			wantEnd:  1001,
			wantAct:  true,
		},
		{
			name:     "real_multi_ms_loop_preserved",
			rec:      map[string]string{"kind": "5", "inUsec": "1000000", "outUsec": "5000000"},
			wantLoop: true,
			wantEnd:  5000,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cue, ok := parseSQLiteCue(newTestRecord(tc.rec))
			if !ok {
				t.Fatalf("parseSQLiteCue rejected valid cue %+v", tc.rec)
			}
			if cue.Loop != tc.wantLoop || cue.EndMS != tc.wantEnd || cue.Active != tc.wantAct {
				t.Fatalf("got Loop=%v EndMS=%d Active=%v, want Loop=%v EndMS=%d Active=%v",
					cue.Loop, cue.EndMS, cue.Active, tc.wantLoop, tc.wantEnd, tc.wantAct)
			}
		})
	}
}
