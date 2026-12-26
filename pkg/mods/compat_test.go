package mods

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// This test only uses the pre-existing API; it also runs on the pinned base.
func TestContradictoryEngineBoundsDoNotInstall(t *testing.T) {
	m := NewManager("", filepath.Join(t.TempDir(), "ui"))
	data := testArchive(t, map[string]string{"mod.json": `{"id":"guard-fixture","script":"run.sh","minEngineVersion":"5.4.0","maxEngineVersion":"5.3.99"}`, "run.sh": "exit 0\n"}, "")
	if _, err := m.InstallArchive(bytes.NewReader(data)); err == nil {
		t.Fatal("published a mod declaring an empty Engine range")
	}
}

type compatibilityDeck struct {
	manager *Manager
	host    modHost
	actions []string
}

func testCompatibilityDeck(t *testing.T) *compatibilityDeck {
	t.Helper()
	d := &compatibilityDeck{manager: NewManager("", filepath.Join(t.TempDir(), "ui")), host: modHost{"5.3.0.5", "jc11"}}
	d.manager.host = func() modHost { return d.host }
	d.manager.runScript = func(mod Mod, action string) error { d.actions = append(d.actions, mod.ID+":"+action); return nil }
	return d
}

func compatArchive(t *testing.T, version, fields string) []byte {
	t.Helper()
	if fields != "" {
		fields = "," + fields
	}
	return testArchive(t, map[string]string{"mod.json": `{"id":"guard-fixture","version":"` + version + `","qmlFiles":{"a.qml":"Example.qml"},"script":"run.sh"` + fields + `}`, "run.sh": "exit 0\n", "a.qml": "Item {}\n"}, "")
}

func requireCompatibilityErr(t *testing.T, err error) *CompatibilityError {
	t.Helper()
	var e *CompatibilityError
	if !errors.As(err, &e) {
		t.Fatalf("expected typed compatibility error, got %v", err)
	}
	return e
}

func TestCompatUnrestrictedNeverReadsHost(t *testing.T) {
	d := testCompatibilityDeck(t)
	d.manager.host = func() modHost { t.Fatal("detected host for unrestricted mod"); return modHost{} }
	if _, err := d.manager.InstallArchive(bytes.NewReader(compatArchive(t, "1", ""))); err != nil {
		t.Fatal(err)
	}
	if err := d.manager.SetModEnabled("guard-fixture", true); err != nil {
		t.Fatal(err)
	}
	d.manager.StartEnabled()
	if len(d.actions) != 2 {
		t.Fatalf("actions %v", d.actions)
	}
}

func TestCompatAdmission(t *testing.T) {
	const bound = `"minEngineVersion":"5.3.0","maxEngineVersion":"5.3.0","supportedBoards":["JC11","jC11s"]`
	for _, tc := range []struct {
		v, b string
		want bool
	}{
		{"5.3.0", "jc11", true}, {"5.3.0.5", "jc11s", true}, {"5.4.0", "jc11", false}, {"5.3.0", "jp24", false},
		{"5.3.0", "jp21", false}, {"5.3.0", "", false}, {"unknown", "jc11", false},
	} {
		t.Run(tc.v+"_"+tc.b, func(t *testing.T) {
			d := testCompatibilityDeck(t)
			d.host = modHost{tc.v, tc.b}
			mod, err := d.manager.InstallArchive(bytes.NewReader(compatArchive(t, "1", bound)))
			if tc.want {
				if err != nil || !mod.Valid || mod.Enabled {
					t.Fatalf("mod=%+v err=%v", mod, err)
				}
				if err = d.manager.SetModEnabled(mod.ID, true); err != nil {
					t.Fatal(err)
				}
			} else {
				requireCompatibilityErr(t, err)
				if _, err = os.Stat(filepath.Join(filepath.Dir(d.manager.uiDir), "mods", "guard-fixture")); !os.IsNotExist(err) {
					t.Fatalf("rejected archive was published: %v", err)
				}
			}
		})
	}
}

func TestCompatNumericAndMalformed(t *testing.T) {
	v1, _, ok := parseVersion("5.3.0")
	if !ok {
		t.Fatal("parse")
	}
	for _, s := range []string{"5.3.0.5", "5.4.0", "5.4.0.1", "5.10.0"} {
		v2, _, ok := parseVersion(s)
		if !ok || slices.Compare(v1[:], v2[:]) >= 0 {
			t.Fatalf("ordering %v < %v", v1, v2)
		}
		v1 = v2
	}
	for _, fields := range []string{`"minEngineVersion":""`, `"maxEngineVersion":"5.3"`, `"minEngineVersion":"+5.3.0"`, `"minEngineVersion":"5.3.0-beta"`, `"minEngineVersion":"4294967296.0.0"`, `"maxEngineVersion":null`, `"minEngineVersion":2`, `"maxEngineVersion":"5..0"`, `"supportedBoards":[]`, `"supportedBoards":null`, `"supportedBoards":"jc11"`, `"supportedBoards":["prefix-jc11"]`, `"supportedBoards":["not-a-board"]`, `"supportedBoards":[""]`, `"minEngineVersion":"5.3.1","maxEngineVersion":"5.3.0"`} {
		t.Run(fields, func(t *testing.T) {
			d := testCompatibilityDeck(t)
			_, err := d.manager.InstallArchiveWithOptions(bytes.NewReader(compatArchive(t, "1", fields)), CompatibilityOptions{ForceCompatibility: true})
			if requireCompatibilityErr(t, err).canForce {
				t.Fatal("malformed bounds overridable")
			}
		})
	}
	d := testCompatibilityDeck(t)
	_, err := d.manager.InstallArchive(bytes.NewReader(compatArchive(t, "1", `"maxEngineVersion":"5.3.0.4"`)))
	requireCompatibilityErr(t, err)
}

func TestCompatForcedApprovalIsScoped(t *testing.T) {
	d := testCompatibilityDeck(t)
	m := d.manager
	opts := CompatibilityOptions{ForceCompatibility: true}
	data := compatArchive(t, "1", `"maxEngineVersion":"5.2.99"`)
	if _, err := m.InstallArchive(bytes.NewReader(data)); err == nil {
		t.Fatal("unforced install")
	}
	mod, err := m.InstallArchiveWithOptions(bytes.NewReader(data), opts)
	if err != nil || mod.Enabled {
		t.Fatalf("forced install: %+v %v", mod, err)
	}
	requireCompatibilityErr(t, m.SetModEnabled(mod.ID, true))
	if len(d.actions) != 0 {
		t.Fatal(d.actions)
	}
	if err = m.SetModEnabledWithOptions(mod.ID, true, opts); err != nil {
		t.Fatal(err)
	}
	m.StartEnabled()
	if !slices.Equal(d.actions, []string{"guard-fixture:start", "guard-fixture:start"}) {
		t.Fatal(d.actions)
	}
	d.host.board = "jp21"
	m.StartEnabled()
	if len(d.actions) != 2 || m.IsModEnabled(mod.ID) {
		t.Fatalf("override survived host change: %v", d.actions)
	}
	if path := filepath.Join(mod.Dir, "run.sh"); !fileExists(path) {
		t.Fatalf("mod content deleted: %s", path)
	}
	d.host.board = ""
	d.host.version = "unknown"
	requireCompatibilityErr(t, m.SetModEnabledWithOptions(mod.ID, true, opts))
}

func TestCompatUpgradeInvalidatesForcedContent(t *testing.T) {
	d := testCompatibilityDeck(t)
	m := d.manager
	opts := CompatibilityOptions{ForceCompatibility: true}
	const bounds = `"supportedBoards":["jp24"]`
	mod, err := m.InstallArchiveWithOptions(bytes.NewReader(compatArchive(t, "1", bounds)), opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetModEnabledWithOptions(mod.ID, true, opts); err != nil {
		t.Fatal(err)
	}
	updated, err := m.InstallArchiveWithOptions(bytes.NewReader(compatArchive(t, "2", bounds)), opts)
	if err != nil || updated.Enabled || !updated.Quarantined || m.IsModEnabled(mod.ID) {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	if !slices.Equal(d.actions, []string{"guard-fixture:start", "guard-fixture:stop"}) {
		t.Fatal(d.actions)
	}
}

func TestCompatBootReconcilesOnFirmwareChange(t *testing.T) {
	d := testCompatibilityDeck(t)
	m := d.manager
	mod, err := m.InstallArchive(bytes.NewReader(compatArchive(t, "1", `"maxEngineVersion":"5.3.99"`)))
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetModEnabled(mod.ID, true); err != nil {
		t.Fatal(err)
	}
	replay := filepath.Join(m.uiDir, "mods-overlay", "Example.qml")
	if !fileExists(replay) {
		t.Fatal("missing pre-upgrade replay fixture")
	}
	d.host.version = "5.4.0"
	requireCompatibilityErr(t, m.SetModEnabled(mod.ID, true))
	m.StartEnabled()
	if len(d.actions) != 1 || m.IsModEnabled(mod.ID) || fileExists(replay) {
		t.Fatalf("boot resumed incompatible mod: %v", d.actions)
	}
	if !fileExists(filepath.Join(mod.Dir, "a.qml")) {
		t.Fatal("removed installed user files")
	}
	list, err := m.Discover()
	if err != nil || len(list) != 1 || list[0].Valid || !list[0].Quarantined || !strings.Contains(list[0].Error, "5.4.0") {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if err = m.ResetQuarantine(); err != nil || len(d.actions) != 1 {
		t.Fatalf("reset restarted incompatible mod: %v %v", err, d.actions)
	}
	fresh := t.TempDir()
	if err = m.ApplyActiveOverlay(fresh); err != nil || fileExists(filepath.Join(fresh, "Example.qml")) {
		t.Fatalf("overlay enabled incompatibility: %v", err)
	}
}

func TestCompatELFAndDTIdentity(t *testing.T) {
	for id, version := range stockEngineBuilds {
		var note [36]byte
		binary.LittleEndian.PutUint32(note[0:], 4)
		binary.LittleEndian.PutUint32(note[4:], 20)
		binary.LittleEndian.PutUint32(note[8:], 3)
		copy(note[12:], "GNU\x00")
		raw, err := hex.DecodeString(id)
		if err != nil {
			t.Fatal(err)
		}
		copy(note[16:], raw)
		if got := stockNoteVersion(note[:], binary.LittleEndian); got != version {
			t.Fatalf("version %s = %s", id, got)
		}
		note[17] ^= 1
		if got := stockNoteVersion(note[:], binary.LittleEndian); got != "" {
			t.Fatal("unknown fingerprint accepted")
		}
		binary.LittleEndian.PutUint32(note[0:], 0x40000000)
		binary.LittleEndian.PutUint32(note[4:], 0x40000000)
		if got := stockNoteVersion(note[:], binary.LittleEndian); got != "" {
			t.Fatal("malformed note accepted")
		}
	}
	for dt, want := range map[string]string{"inmusic,JC11S\x00rockchip,foo\x00": "jc11s", "inmusic,rmz2": "rmz2", "inmusic,unknown": "", "vendor,jc11": "", "inmusic,foo-jc11": "", "inmusic,jc11\x00inmusic,jp21": ""} {
		if got := deckBoard([]byte(dt)); got != want {
			t.Fatalf("%q: got %q want %q", dt, got, want)
		}
	}
}

func TestCompatRejectedUpgradeKeepsInstalledVersion(t *testing.T) {
	d := testCompatibilityDeck(t)
	m := d.manager
	id := "guard-fixture"
	first := compatArchive(t, "1", "")
	mod, err := m.InstallArchive(bytes.NewReader(first))
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetModEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(mod.Dir, "mod.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.InstallArchive(bytes.NewReader(compatArchive(t, "2", `"minEngineVersion":"5.4.0"`)))
	requireCompatibilityErr(t, err)
	after, err := os.ReadFile(filepath.Join(mod.Dir, "mod.json"))
	if err != nil || !bytes.Equal(before, after) || !m.IsModEnabled(id) || len(d.actions) != 1 {
		t.Fatalf("existing install disturbed: %v actions=%v", err, d.actions)
	}
}

func TestCompatForceDoesNotOverrideSafetyChecks(t *testing.T) {
	d := testCompatibilityDeck(t)
	archive := testArchive(t, map[string]string{"mod.json": `{"id":"guard-fixture","script":"missing.sh","supportedBoards":["jp24"]}`}, "")
	_, err := d.manager.InstallArchiveWithOptions(bytes.NewReader(archive), CompatibilityOptions{ForceCompatibility: true})
	if err == nil {
		t.Fatal("force accepted invalid script")
	}
}

func TestStartEnabledReconcilesStaleAndClearedOverlays(t *testing.T) {
	// Case 1: orphan mods-overlay left while no enabled mod needs quarantine must be removed on boot.
	d1 := testCompatibilityDeck(t)
	m1 := d1.manager
	if _, err := m1.InstallArchive(bytes.NewReader(compatArchive(t, "1", ""))); err != nil {
		t.Fatal(err)
	}
	staleOverlay := filepath.Join(m1.uiDir, "mods-overlay", "Stale.qml")
	if err := os.MkdirAll(filepath.Dir(staleOverlay), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staleOverlay, []byte("Item {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m1.StartEnabled()
	if fileExists(staleOverlay) {
		t.Fatalf("StartEnabled left stale orphan overlay behind: %s", staleOverlay)
	}

	// Case 2: compatible enabled QML mod whose mods-overlay was cleared by a firmware upgrade
	// must have its overlay rebuilt during StartEnabled.
	d2 := testCompatibilityDeck(t)
	d2.host.version = "5.4.0"
	m2 := d2.manager
	mod, err := m2.InstallArchive(bytes.NewReader(compatArchive(t, "1", `"maxEngineVersion":"5.4.99"`)))
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.SetModEnabled(mod.ID, true); err != nil {
		t.Fatal(err)
	}
	overlayDir := filepath.Join(m2.uiDir, "mods-overlay")
	if err := os.RemoveAll(overlayDir); err != nil {
		t.Fatal(err)
	}
	m2.StartEnabled()
	rebuilt := filepath.Join(overlayDir, "Example.qml")
	if !fileExists(rebuilt) {
		t.Fatalf("StartEnabled failed to rebuild compatible mod overlay after upgrade cleanup: %s", rebuilt)
	}
}
