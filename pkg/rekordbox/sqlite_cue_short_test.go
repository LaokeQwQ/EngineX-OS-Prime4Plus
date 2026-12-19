package rekordbox

import (
	"strconv"
	"testing"
)

func TestSQLiteCueRequiresEvidenceForSubMillisecondLoop(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		in, out, wantTime, wantEnd uint32
		active, fraction           string
	}{
		{"ordinary cue crosses rounding boundary", 7218499, 7218500, 7218, 0, "", ""},
		{"ordinary cue rounds both times down", 7218100, 7218200, 7218, 0, "", ""},
		{"explicit loop rounds both times down", 7218100, 7218200, 7218, 7219, "1", ""},
		{"beat loop crosses rounding boundary", 7218499, 7218500, 7218, 7219, "", "64"},
		{"one millisecond without metadata", 7218499, 7219499, 7218, 7219, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vals := map[string]string{
				"kind": "3", "inUsec": strconv.FormatUint(uint64(tc.in), 10),
				"outUsec": strconv.FormatUint(uint64(tc.out), 10),
			}
			if tc.active != "" {
				vals["isActiveLoop"] = tc.active
			}
			if tc.fraction != "" {
				vals["beatLoopNumerator"], vals["beatLoopDenominator"] = "1", tc.fraction
			}
			q, ok := parseSQLiteCue(newTestRecord(vals))
			if !ok || q.TimeMS != tc.wantTime || q.EndMS != tc.wantEnd ||
				q.Loop != (tc.wantEnd != 0) || q.Active != (tc.active == "1") {
				t.Fatalf("parsed %+v (ok=%t), want %d..%d ms, active=%v", q, ok, tc.wantTime, tc.wantEnd, tc.active == "1")
			}
		})
	}
}
