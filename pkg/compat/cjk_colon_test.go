package compat_test

import (
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"golang.org/x/text/unicode/norm"
)

func TestCleanRelativeAllowsColonsAndRejectsDriveLetters(t *testing.T) {
	allowed := []struct {
		in   string
		want string
	}{
		{"/Music/Re:Zero - 12:00.flac", "Music/Re:Zero - 12:00.flac"},
		{"Re:Zero - 12:00.flac", "Re:Zero - 12:00.flac"},
		{"/Music/A:B Mix.wav", "Music/A:B Mix.wav"},
		{"A:B Mix.wav", "A:B Mix.wav"},
		{"/中文歌单/周杰伦 - 晴天 #1? [Live] & 'Remix'.flac", "中文歌单/周杰伦 - 晴天 #1? [Live] & 'Remix'.flac"},
		{"/日本語/がく.wav", "日本語/がく.wav"},
		{"/한국어/한글.mp3", "한국어/한글.mp3"},
	}
	for _, tc := range allowed {
		got, err := compat.CleanRelative(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("CleanRelative(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	rejected := []string{
		"C:/Music/a.wav",
		`C:\Music\a.wav`,
		"/C:/Music/a.wav",
		"c:",
		"D:/",
		"../../etc/passwd",
		"Music/../outside",
		"/Music/\x00.wav",
		".",
		"",
		"/",
	}
	for _, in := range rejected {
		if got, err := compat.CleanRelative(in); err == nil {
			t.Errorf("CleanRelative(%q) = %q, want error", in, got)
		}
	}
}

func TestResolverCJKSpecialCharsAnd255ByteFilename(t *testing.T) {
	root := t.TempDir()
	// 83 CJK runes (249 bytes) + ".flac" (5 bytes) = 254 UTF-8 bytes (<= 255 byte limit).
	longCJK := strings.Repeat("音", 83) + ".flac"
	if len(longCJK) > 255 {
		t.Fatalf("fixture name too long: %d bytes", len(longCJK))
	}

	cases := []struct {
		name   string
		onDisk string
		query  string
	}{
		{"chinese_special", "中文歌单/周杰伦 - 晴天 #1? [Live] & 'Remix'.flac", "/中文歌单/周杰伦 - 晴天 #1? [Live] & 'Remix'.flac"},
		{"colon_filename", "Anime/Re:Zero - 12:00.flac", "/anime/re:zero - 12:00.flac"},
		{"colon_single_letter_prefix", "Sets/A:B Mix.wav", "/sets/a:b mix.wav"},
		{"japanese_nfd_disk_nfc_query", "日本語/" + norm.NFD.String("がく (ダクテン).wav"), "/日本語/がく (ダクテン).wav"},
		{"japanese_nfc_disk_nfd_query", "日本語/ばびぶべぼ.wav", "/日本語/" + norm.NFD.String("ばびぶべぼ.wav")},
		{"korean_jamo_nfd_disk", "한국어/" + norm.NFD.String("한글 노래.mp3"), "/한국어/한글 노래.mp3"},
		{"latin_diacritics_nfd_disk", "Latin/" + norm.NFD.String("Café Über Señor Björk.aiff"), "/latin/café über señor björk.aiff"},
		{"long_utf8_254_bytes", "Long/" + longCJK, "/long/" + longCJK},
	}

	for _, tc := range cases {
		testfixture.Write(t, root, tc.onDisk, []byte("audio"))
	}
	r, err := compat.NewResolver(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.Resolve(tc.query)
			if err != nil || got != tc.onDisk {
				t.Fatalf("Resolve(%q) = (%q, %v), want (%q, nil)", tc.query, got, err, tc.onDisk)
			}
		})
	}
}
