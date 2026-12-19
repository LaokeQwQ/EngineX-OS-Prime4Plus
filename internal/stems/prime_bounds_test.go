package stems

import (
	"bytes"
	"testing"
)

func TestPrimeFrameLimits(t *testing.T) {
	var dst bytes.Buffer
	w := frameWriter{&dst}
	if err := w.frame('D', make([]byte, maxFrame+1)); err == nil || dst.Len() != 0 {
		t.Fatal("oversize payload reached writer")
	}
	if err := w.frame('D', make([]byte, maxFrame)); err != nil || dst.Len() != maxFrame+5 {
		t.Fatal("maximum valid frame rejected")
	}
	for _, bad := range []string{"-1", "1048577", "4294967297", "18446744073709551616"} {
		if _, err := count(map[string]string{"numSamples": bad}, "numSamples", maxFrame); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
