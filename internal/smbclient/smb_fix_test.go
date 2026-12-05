package smbclient

import "testing"

func TestParseAndSharePathValidation(t *testing.T) {
	for _, bad := range []string{
		"smb://nas.local/",
		"smb://nas.local/.",
		"smb://nas.local/./",
		"smb://nas.local/./.",
		"smb://nas.local//music",
		"smb://nas.local/music/../secret",
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) accepted invalid share path", bad)
		}
	}

	cases := []struct {
		raw       string
		wantShare string
		wantRoot  string
	}{
		{"smb://nas.local/music", "music", ""},
		{"smb://nas.local/music/", "music", ""},
		{"smb://nas.local/./music", "music", ""},
		{"smb://nas.local/./music/Sets/2026", "music", "Sets/2026"},
		{"smb://nas.local/music/./Sets", "music", "Sets"},
	}
	for _, tc := range cases {
		u, err := Parse(tc.raw)
		if err != nil {
			t.Fatalf("Parse(%q): %v", tc.raw, err)
		}
		share, root, err := parseSharePath(u.Path)
		if err != nil || share != tc.wantShare || root != tc.wantRoot {
			t.Fatalf("parseSharePath(%q) = (%q, %q, %v), want (%q, %q, nil)", u.Path, share, root, err, tc.wantShare, tc.wantRoot)
		}
	}
}
