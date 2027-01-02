package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func usePrimeGUI(t *testing.T, dir string) {
	t.Helper()
	oldTag, oldExe := primeInstallerTag, installerExecutable
	t.Cleanup(func() { primeInstallerTag, installerExecutable = oldTag, oldExe })
	primeInstallerTag = "v5.4.0.6-r4"
	installerExecutable = func() (string, error) { return filepath.Join(dir, "enginex-installer"), nil }
}

func TestGUIModelHintsAndSingleSnapshot(t *testing.T) {
	dir := t.TempDir()
	usePrimeGUI(t, dir)
	all := supportedModels()
	if len(all) != 16 {
		t.Fatalf("universal guide lost models: %+v", all)
	}
	hints := make(map[string]string)
	for _, m := range all {
		hints[m.Code] = m.Hint
	}
	if hints["jp24"] != "gen2_az" || hints["rmz2"] != "gen2_az" || hints["jc11s"] != "gen2_fastboot" {
		t.Fatalf("wrong preparation guides: %v", hints)
	}

	bus := &testUSB{info: usbInfo(0x15e4, 0xd007, "PRIME 4+", false)}
	o := &options{
		USB: bus, WorkDir: dir, Subnets: []string{},
		AirDAddr: "127.0.0.1:0", EAASAddr: "127.0.0.1:0", AirDWait: time.Millisecond,
	}
	got := detectSnapshot(t.Context(), o)
	if got.Version != guiVersion() || len(got.Models) != 1 || got.Models[0].Code != "jc11s" {
		t.Fatalf("edition mismatch: version=%s, models=%+v", got.Version, got.Models)
	}
	if bus.polls != 1 || bus.opens != 0 || len(got.USBDevices) != 1 || !strings.Contains(got.DiagnosticText, "15e4:d007") {
		t.Fatalf("diagnostics must reuse the scan without opening the deck: polls=%d opens=%d snapshot=%+v", bus.polls, bus.opens, got)
	}
	primeInstallerTag = ""
	if !slices.Equal(guiModels(), all) {
		t.Fatal("universal installer must keep all guides")
	}
}

func TestGUILANBoardFallback(t *testing.T) {
	for _, tc := range []struct {
		board, ui, wantModel string
		gen                  int
		conflict             bool
	}{
		{"", "jc11s", gen2Boards["jc11s"].Name, 2, false},
		{"jc11", "jc11s", gen1Boards["jc11"].Name, 1, true},
		{"jc11s", "jc11s", gen2Boards["jc11s"].Name, 2, false},
		{"", "unknown", "", 0, false},
	} {
		got := guiLANEntry(deck{Board: tc.board, UIBoard: tc.ui})
		if got.Board != tc.board || got.UIBoard != tc.ui || got.Model != tc.wantModel || got.Generation != tc.gen || got.Conflict != tc.conflict {
			t.Errorf("board %q, console %q: %+v", tc.board, tc.ui, got)
		}
	}
}

func TestGUILocalFilesPreferInstallerWithoutHidingSameName(t *testing.T) {
	exe, work := t.TempDir(), t.TempDir()
	usePrimeGUI(t, exe)
	const base = "PRIME4PLUS-5.4.0.6-EngineX-OS-Denon-PRIME-4-Plus-JC11S"
	const current = base + "-r04-Update.img"
	const prior = base + "-r03-Update.img"
	const bundle = "PRIME4PLUS-5.4.0.6" + bundleSuffix
	const other = "SC5000-5.4.0.6-EngineX-OS-JP07-Update.img"
	write := func(dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{prior, current, bundle, other, "SC5000-5.4.0.6" + bundleSuffix,
		"PRIME4PLUS-5.4.0-Update.img", "OTHER-5.4.0.6-EngineX-OS-JC11S-Update.img"} {
		write(exe, name, "fixture")
	}
	write(exe, base+"-r05-Update.img", "")
	if err := os.Mkdir(filepath.Join(exe, base+"-r06-Update.img"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(work, bundle, "older bundle")
	files := findLocalFiles(&options{WorkDir: work})
	want := []string{filepath.Join(exe, current), filepath.Join(exe, prior), filepath.Join(exe, bundle), filepath.Join(work, bundle)}
	if len(files) != len(want) {
		t.Fatalf("unexpected candidate list: %+v", files)
	}
	for i, path := range want {
		kind := "image"
		if filepath.Base(path) == bundle {
			kind = "bundle"
		}
		if f := files[i]; f.Path != path || f.Kind != kind || f.Model != gen2Boards["jc11s"].Name {
			t.Errorf("candidate %d = %+v, want %s %q", i, f, kind, path)
		}
	}

	t.Chdir(exe)
	if got := findLocalFiles(&options{WorkDir: "."}); !slices.Equal(got, files[:3]) {
		t.Fatalf("relative work directory duplicates: %+v", got)
	}
	primeInstallerTag = ""
	got := findLocalFiles(&options{WorkDir: exe})
	if len(got) != 4 || !slices.ContainsFunc(got, func(f guiLocalFile) bool { return f.Name == other && f.Kind == "image" }) {
		t.Fatalf("universal mode should accept the Gen-1 image, not a raw Gen-1 bundle: %+v", got)
	}
}
