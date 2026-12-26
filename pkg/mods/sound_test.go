package mods

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

type soundDeck struct {
	*testing.T
	m *Manager
	// what the Mod's script finds when it starts: "<word> <pipe or nothing>"
	starts []string
}

func newSoundDeck(t *testing.T, board string) *soundDeck {
	d := &soundDeck{T: t, m: NewManager("", filepath.Join(t.TempDir(), "ui"))}
	d.m.host = func() modHost { return modHost{version: "5.4.0", board: board} }
	d.m.runScript = func(mod Mod, action string) error {
		if action == "start" && mod.HeadphoneSound {
			d.starts = append(d.starts, d.word(mod.ID)+" "+d.pipe(mod.ID))
		}
		return nil
	}
	return d
}
func (d *soundDeck) install(id, version, fields string) {
	d.Helper()
	manifest := fmt.Sprintf(`{"id":%q,"version":%q,"script":"start.sh"%s}`, id, version, fields)
	if _, err := d.m.InstallArchive(bytes.NewReader(testArchive(d.T, map[string]string{"mod.json": manifest, "start.sh": "exit 0\n"}, ""))); err != nil {
		d.Fatal(err)
	}
}

const asksForSound = `,"headphoneSound":true`

func (d *soundDeck) enable(id string, on bool) {
	d.Helper()
	if err := d.m.SetModEnabled(id, on); err != nil {
		d.Fatal(err)
	}
}
func (d *soundDeck) allow(id string, on bool, level int) error {
	return d.m.SetModSound(id, &on, level)
}
func (d *soundDeck) pipe(id string) string {
	st, err := os.Lstat(d.m.SoundPipe(id))
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(filepath.Dir(d.m.SoundPipe(id))); err == nil {
			return "a folder without a pipe"
		}
		return "nothing"
	}
	if err != nil || st.Mode() != os.ModeNamedPipe|0o600 {
		return fmt.Sprint("not a pipe of our own: ", st, err)
	}
	return "pipe"
}
func (d *soundDeck) word(id string) string {
	b, _ := os.ReadFile(d.m.soundWord(id))
	return strings.TrimSuffix(string(b), "\n")
}
func (d *soundDeck) want(when, list string, mods ...string) {
	d.Helper()
	b, _ := os.ReadFile(filepath.Join(d.m.soundDir, ".list"))
	if string(b) != list {
		d.Errorf("%s: the hook is told %q, want %q", when, b, list)
	}
	for i := 0; i < len(mods); i += 2 {
		if got := d.word(mods[i]) + " " + d.pipe(mods[i]); got != mods[i+1] {
			d.Errorf("%s: %s finds %q, want %q", when, mods[i], got, mods[i+1])
		}
	}
	entries, _ := os.ReadDir(d.m.soundDir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".pipe-") || strings.HasSuffix(e.Name(), ".new") {
			d.Errorf("%s: %s is left over", when, e.Name())
		}
	}
}

// The life of a Mod that asks for the headphones: quiet until the DJ says so, and again once it is removed.
func TestModSoundIsOffUntilTheDJAllowsIt(t *testing.T) {
	d := newSoundDeck(t, "jc11")
	d.install("web-browser", "1.0.0", asksForSound)
	d.want("installed", "", "web-browser", " nothing")
	d.enable("web-browser", true)
	d.want("switched on", "", "web-browser", "off nothing")
	if err := d.allow("web-browser", true, 0); err != nil {
		t.Fatal(err)
	}
	d.want("allowed", "1 web-browser\n", "web-browser", "on pipe") // the first time at the lowest level
	if err := d.m.SetModSound("web-browser", nil, 7); err != nil {
		t.Fatal(err)
	}
	d.want("louder", "7 web-browser\n", "web-browser", "on pipe")
	if err := d.allow("web-browser", false, 0); err != nil {
		t.Fatal(err)
	}
	d.want("not allowed", "", "web-browser", "off nothing")
	if err := d.allow("web-browser", true, 0); err != nil {
		t.Fatal(err)
	}
	d.want("allowed again, at the level it had", "7 web-browser\n", "web-browser", "on pipe")
	d.enable("web-browser", false)
	d.want("the Mod is off", "", "web-browser", " nothing")
	d.enable("web-browser", true)
	d.want("and on", "7 web-browser\n", "web-browser", "on pipe")

	before, err := os.Lstat(d.m.SoundPipe("web-browser"))
	if err != nil {
		t.Fatal(err)
	}
	d.install("web-browser", "1.1.0", asksForSound)
	d.want("updated", "7 web-browser\n", "web-browser", "on pipe")
	if after, err := os.Lstat(d.m.SoundPipe("web-browser")); err != nil || !os.SameFile(before, after) {
		t.Errorf("the update made another pipe (%v): what plays would stop", err)
	}
	d.install("web-browser", "1.2.0", "")
	d.want("a version that does not ask any more", "", "web-browser", " nothing")
	d.install("web-browser", "1.3.0", asksForSound)
	d.want("and one that does", "7 web-browser\n", "web-browser", "on pipe")

	if err := d.m.UninstallMod("web-browser"); err != nil {
		t.Fatal(err)
	}
	d.want("removed", "", "web-browser", " nothing")
	d.install("web-browser", "1.0.0", asksForSound)
	d.enable("web-browser", true)
	d.want("installed anew: nobody has allowed it", "", "web-browser", "off nothing")
	if want := []string{"off nothing", "on pipe", "on pipe", "on pipe", "off nothing"}; !slices.Equal(d.starts, want) {
		t.Errorf("the Mod's script found %q when it started, want %q", d.starts, want)
	}
}

func TestModSoundAfterARestart(t *testing.T) {
	d := newSoundDeck(t, "jp21")
	d.install("player", "1.0.0", asksForSound)
	d.enable("player", true)
	if err := d.allow("player", true, 4); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(d.m.soundDir); err != nil { // /run is empty after a start
		t.Fatal(err)
	}
	d.starts = nil
	d.m.StartEnabled()
	d.want("started", "4 player\n", "player", "on pipe")
	if !slices.Equal(d.starts, []string{"on pipe"}) {
		t.Errorf("the script found %q", d.starts)
	}
	// something in the place of the pipe
	if err := os.Remove(d.m.SoundPipe("player")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.m.SoundPipe("player"), []byte("sound"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := d.m.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	d.want("an ordinary file in its place", "4 player\n", "player", "on pipe")
}

func TestModSoundWithoutHeadphones(t *testing.T) {
	for _, board := range []string{"jp07", "jp08", "jp13", "jp14", ""} {
		d := newSoundDeck(t, board)
		d.install("player", "1.0.0", asksForSound)
		d.enable("player", true)
		d.want(board, "", "player", "none nothing")
		if err := d.allow("player", true, 0); !errors.Is(err, ErrNoHeadphones) {
			t.Errorf("%s: %v", board, err)
		}
		// allowed on another unit, then the settings came here
		state := d.m.loadStateLocked()
		ms := state.Mods["player"]
		ms.Sound = &ModSound{On: true, Level: 9}
		state.Mods["player"] = ms
		if err := d.m.saveStateLocked(state); err != nil {
			t.Fatal(err)
		}
		if err := d.m.ApplyActiveOverlay(""); err != nil {
			t.Fatal(err)
		}
		d.enable("player", false)
		d.enable("player", true)
		d.want(board+", allowed elsewhere", "", "player", "none nothing")
	}
}

func TestModSoundOnlyForAModThatAsks(t *testing.T) {
	d := newSoundDeck(t, "jp11")
	d.install("tiles", "1.0.0", "")
	d.enable("tiles", true)
	if err := d.allow("tiles", true, 0); err == nil {
		t.Error("allowed for a Mod that does not ask")
	}
	if err := d.allow("nobody", true, 0); err == nil {
		t.Error("allowed for a Mod that is not there")
	}
	if _, err := os.Lstat(d.m.soundDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a unit where no Mod asks has a folder for it: %v", err)
	}
	d.install("player", "1.0.0", asksForSound)
	for _, level := range []int{-1, 11, 100} {
		if err := d.allow("player", true, level); err == nil {
			t.Errorf("level %d was taken", level)
		}
	}
	env := strings.Join(append(d.m.soundEnv(Mod{ID: "tiles"}), d.m.soundEnv(Mod{ID: "player", HeadphoneSound: true})...), " ")
	if want := "ENGINEX_MOD_SOUND=" + d.m.soundDir + "/player/pipe ENGINEX_MOD_SOUND_STATE=" + d.m.soundDir + "/.state/player ENGINEX_MOD_SOUND_RATE=48000"; env != want {
		t.Errorf("environment %q", env)
	}
}

func TestModSoundNotInSafeModeAndNotForAModSetAside(t *testing.T) {
	d := newSoundDeck(t, "jp24")
	d.install("player", "1.0.0", asksForSound)
	d.enable("player", true)
	if err := d.allow("player", true, 0); err != nil {
		t.Fatal(err)
	}
	safe := filepath.Join(d.m.uiDir, "safe-mode")
	if err := os.WriteFile(safe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := d.m.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	d.want("Safe Mode", "", "player", " nothing")
	if err := os.Remove(safe); err != nil {
		t.Fatal(err)
	}
	if err := d.m.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	d.want("over", "1 player\n", "player", "on pipe")
	if err := d.m.QuarantineAll(); err != nil {
		t.Fatal(err)
	}
	d.want("all Mods set aside", "", "player", " nothing")
	d.starts = nil
	if err := d.m.ResetQuarantine(); err != nil {
		t.Fatal(err)
	}
	d.want("taken back", "1 player\n", "player", "on pipe")
	if !slices.Equal(d.starts, []string{"on pipe"}) {
		t.Errorf("the script found %q", d.starts)
	}
}

func TestModSoundOfAScriptThatDoesNotStart(t *testing.T) {
	d := newSoundDeck(t, "jp24")
	d.install("player", "1.0.0", asksForSound)
	if err := d.allow("player", true, 0); err != nil {
		t.Fatal(err)
	}
	d.m.runScript = func(Mod, string) error { return errors.New("no") }
	if err := d.m.SetModEnabled("player", true); err == nil {
		t.Fatal("it started")
	}
	d.want("the script failed: the Mod is off", "", "player", " nothing")
}

func TestModSoundForSoManyMods(t *testing.T) {
	d := newSoundDeck(t, "jp24")
	for i := range maxSoundMods + 1 {
		id := "m" + strconv.Itoa(i)
		d.install(id, "1.0.0", asksForSound)
		d.enable(id, true)
		if err := d.allow(id, true, i+1); (err == nil) != (i < maxSoundMods) {
			t.Fatalf("Mod %d: %v", i+1, err)
		}
	}
	d.want("full", "1 m0\n2 m1\n3 m2\n4 m3\n", "m3", "on pipe", "m4", "off nothing")
	if err := d.allow("m1", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.allow("m4", true, 5); err != nil {
		t.Fatal(err)
	}
	d.want("one for another", "1 m0\n3 m2\n4 m3\n5 m4\n", "m1", "off nothing", "m4", "on pipe")
}

// fullDeck: five Mods that ask, m0 to m3 allowed and in use, m4 in use and not allowed.
func fullDeck(t *testing.T) *soundDeck {
	d := newSoundDeck(t, "jp24")
	for i := range maxSoundMods + 1 {
		id := "m" + strconv.Itoa(i)
		d.install(id, "1.0.0", asksForSound)
		d.enable(id, true)
		if i < maxSoundMods {
			if err := d.allow(id, true, i+1); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := d.allow("m4", true, 5); err == nil {
		t.Fatal("five Mods in use were allowed")
	}
	return d
}

func (d *soundDeck) waits() string {
	d.Helper()
	list, err := d.m.Discover()
	if err != nil {
		d.Fatal(err)
	}
	var ids []string
	for _, mod := range list {
		if mod.SoundWaits {
			ids = append(ids, mod.ID)
		}
	}
	return strings.Join(ids, " ")
}

// Only a Mod that is in use has one of the four places. What the DJ allowed once and does not use any more must not keep a Mod out that is in use.
func TestModSoundPlacesAreForModsInUse(t *testing.T) {
	for how, leaves := range map[string]func(d *soundDeck){
		"switched off": func(d *soundDeck) { d.enable("m1", false) },
		"set aside after a crash": func(d *soundDeck) {
			d.m.mu.Lock()
			defer d.m.mu.Unlock()
			state := d.m.loadStateLocked()
			ms := state.Mods["m1"]
			ms.Quarantined = true
			state.Mods["m1"] = ms
			if err := d.m.saveStateLocked(state); err != nil {
				d.Fatal(err)
			}
		},
		"no longer valid": func(d *soundDeck) {
			list, err := d.m.Discover()
			if err != nil {
				d.Fatal(err)
			}
			i := slices.IndexFunc(list, func(mod Mod) bool { return mod.ID == "m1" })
			if err := os.Remove(filepath.Join(list[i].Dir, "start.sh")); err != nil {
				d.Fatal(err)
			}
			if list, _ = d.m.Discover(); list[i].Valid {
				d.Fatal("m1 is still valid")
			}
		},
	} {
		t.Run(how, func(t *testing.T) {
			d := fullDeck(t)
			leaves(d)
			if err := d.allow("m4", true, 5); err != nil {
				t.Fatalf("a fifth Mod, with three of the four in use: %v", err)
			}
			d.want("m1 is not in use", "1 m0\n3 m2\n4 m3\n5 m4\n", "m1", map[bool]string{true: "off nothing", false: " nothing"}[how == "set aside after a crash"], "m4", "on pipe")
			if got := d.waits(); got != "" {
				t.Errorf("%s waits", got)
			}
		})
	}
	t.Run("a Mod that is off may be allowed", func(t *testing.T) { // it takes no place as long as it is off
		d := fullDeck(t)
		d.enable("m4", false)
		if err := d.allow("m4", true, 5); err != nil {
			t.Fatal(err)
		}
		d.want("four play", "1 m0\n2 m1\n3 m2\n4 m3\n", "m4", " nothing")
	})
}

// Five that are allowed and in use: one was off while another got its place, and comes back. The four that play go on, the late one waits, and says so.
func TestModSoundALateOneWaitsForAPlace(t *testing.T) {
	d := fullDeck(t)
	d.enable("m0", false)
	if err := d.allow("m4", true, 5); err != nil {
		t.Fatal(err)
	}
	pipes := map[string]os.FileInfo{}
	four := []string{"m1", "m2", "m3", "m4"}
	for _, id := range four {
		st, err := os.Lstat(d.m.SoundPipe(id))
		if err != nil {
			t.Fatal(err)
		}
		pipes[id] = st
	}
	untouched := func(when string) {
		t.Helper()
		for _, id := range four {
			if st, err := os.Lstat(d.m.SoundPipe(id)); err != nil || !os.SameFile(st, pipes[id]) {
				t.Errorf("%s: %s lost its pipe (%v)", when, id, err)
			}
		}
	}
	d.starts = nil
	d.enable("m0", true)
	d.want("m0 is back", "2 m1\n3 m2\n4 m3\n5 m4\n", "m0", "off nothing", "m4", "on pipe")
	untouched("m0 is back")
	if got := strings.Join(d.starts, ","); got != "off nothing" {
		t.Errorf("the script of m0 found %q", got)
	}
	if got := d.waits(); got != "m0" {
		t.Errorf("the card says that %q waits", got)
	}
	if err := d.allow("m0", true, 9); err != nil { // it is allowed: its level can be set, and it stays where it is
		t.Errorf("level of the one that waits: %v", err)
	}
	if err := d.m.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	d.want("still", "2 m1\n3 m2\n4 m3\n5 m4\n", "m0", "off nothing")
	untouched("still")

	d.enable("m2", false)
	d.want("a place is free", "9 m0\n2 m1\n4 m3\n5 m4\n", "m0", "on pipe", "m2", " nothing")
	if got := d.waits(); got != "" {
		t.Errorf("%s waits", got)
	}

	// a restart with five: four of them, and every script finds what is so afterwards
	d.enable("m2", true)
	if err := os.RemoveAll(d.m.soundDir); err != nil {
		t.Fatal(err)
	}
	d.starts = nil
	d.m.StartEnabled()
	d.want("after a restart", "9 m0\n2 m1\n3 m2\n4 m3\n", "m3", "on pipe", "m4", "off nothing")
	if got := strings.Join(d.starts, ","); got != "on pipe,on pipe,on pipe,on pipe,off nothing" {
		t.Errorf("after a restart the scripts found %q", got)
	}
	if got := d.waits(); got != "m4" {
		t.Errorf("after a restart %q waits", got)
	}
}

// On a drive a Mod is what is in its folder now: allowed for that, not for whatever comes next under its name.
func TestModSoundOfAModOnADrive(t *testing.T) {
	media := t.TempDir()
	d := newSoundDeck(t, "jp11")
	d.m.mediaRoot = media
	dir := filepath.Join(media, "STICK", "mods", "player")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("mod.json", `{"id":"player","version":"1.0.0","script":"start.sh"`+asksForSound+`}`)
	write("start.sh", "exit 0\n")
	d.enable("player", true)
	if err := d.allow("player", true, 0); err != nil {
		t.Fatal(err)
	}
	d.want("allowed", "1 player\n", "player", "on pipe")
	write("start.sh", "exit 0 # another\n")
	if err := d.m.ApplyActiveOverlay(""); err != nil {
		t.Fatal(err)
	}
	d.want("its content changed", "", "player", " nothing")
	d.enable("player", true)
	d.want("switched on again: the headphones are asked for anew", "", "player", "off nothing")
	if err := d.allow("player", true, 0); err != nil {
		t.Fatal(err)
	}
	d.enable("player", false)
	d.enable("player", true)
	d.want("off and on", "", "player", "off nothing")
}

func TestModSoundPipeIsMadeInOneStep(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "player")
	if err := makeSoundPipe(dir); err != nil {
		t.Fatal(err)
	}
	first, err := os.Lstat(filepath.Join(dir, "pipe"))
	if err != nil {
		t.Fatal(err)
	}
	if err := makeSoundPipe(dir); err != nil {
		t.Fatal(err)
	}
	if second, err := os.Lstat(filepath.Join(dir, "pipe")); err != nil || !os.SameFile(first, second) {
		t.Errorf("made again: %v", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "pipe"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestModSoundOldStateFilesAndCopies(t *testing.T) {
	var s State
	if err := json.Unmarshal([]byte(`{"mods":{"a":{"enabled":true},"b":{"enabled":true,"sound":{"on":true,"level":0}},"c":{"enabled":true,"sound":{"on":true,"level":99}}}}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.Mods["a"].Sound != nil || s.Mods["b"].Sound.level() != 1 || s.Mods["c"].Sound.level() != 10 {
		t.Errorf("%+v", s.Mods)
	}
	b, err := json.Marshal(ModState{Enabled: true})
	if err != nil || strings.Contains(string(b), "sound") {
		t.Errorf("a Mod without it says %s, %v", b, err)
	}
}

// The hook and the service have the same models, the same place and the same limits.
func TestModSoundAsTheHookHasIt(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "tools", "ui-mod", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	hook, header, reader := read("engine_ui_hook.c"), read("mod_sound.h"), read("mod_sound_reader.h")
	table := regexp.MustCompile(`(?s)mod_sound_boards\[\] = \{(.*?)\n\};`).FindStringSubmatch(hook)
	if table == nil {
		t.Fatal("no mod_sound_boards")
	}
	var boards []string
	for _, m := range regexp.MustCompile(`\{"([A-Z0-9]+)", `).FindAllStringSubmatch(table[1], -1) {
		boards = append(boards, strings.ToLower(m[1]))
	}
	ours := slices.Clone(headphoneBoards)
	slices.Sort(ours)
	slices.Sort(boards)
	if !slices.Equal(boards, ours) {
		t.Errorf("the hook has %v, the service %v", boards, ours)
	}
	for text, in := range map[string]string{
		fmt.Sprintf("MS_MODS = %d,", maxSoundMods):               header,
		fmt.Sprintf("MS_LEVELS = %d\n", soundLevels):             header,
		fmt.Sprintf("mod_sound_dir = %q;", soundDirOnUnit):       hook,
		`snprintf(path, sizeof path, "%s/%s/pipe", dir, m->id)`:  reader,
		`snprintf(path, sizeof path, "%s/.list", mod_sound_dir)`: hook,
	} {
		if !strings.Contains(in, text) {
			t.Errorf("the hook lacks %q", text)
		}
	}
}
