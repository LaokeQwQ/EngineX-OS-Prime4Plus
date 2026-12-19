package stems

import "testing"

func TestParseStemFilenameCanonicalIDsOnly(t *testing.T) {
	const u = "aaaaaaaa-1111-2222-3333-444444444444"
	for _, c := range []struct {
		name string
		id   int64
		ok   bool
	}{
		{"10 " + u + ".stems", 10, true},
		{"1 " + u + ".stems", 1, true},
		{"010 " + u + ".stems", 0, false},
		{"+10 " + u + ".stems", 0, false},
		{" 10 " + u + ".stems", 0, false},
		{"0 " + u + ".stems", 0, false},
		{"-5 " + u + ".stems", 0, false},
		{"10" + u + ".stems", 0, false},
		{"10 " + u + ".stems_temp", 0, false},
	} {
		id, got, ok := ParseStemFilename(c.name)
		if ok != c.ok || id != c.id || (ok && got != u) {
			t.Errorf("ParseStemFilename(%q) = %d %q %v, want %d %v", c.name, id, got, ok, c.id, c.ok)
		}
	}
}
