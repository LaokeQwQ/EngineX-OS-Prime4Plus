package qmlpage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// QMLPAGE_HUB=<versions>:<official pages>:<Mods>:<newest>[:<out>] shows what becomes of every page of every Mod in the newest version.
// With <out> Qt's own qmllint (Debian: qt6-declarative-dev-tools) reads each of them: Engine refuses a whole screen over one mistake.
func TestHubMods(t *testing.T) {
	arg := filepath.SplitList(os.Getenv("QMLPAGE_HUB"))
	if len(arg) < 4 {
		t.Skip("QMLPAGE_HUB is not set")
	}
	tags := []string{"v5.4.0.1", "v5.4.0.2", "v5.4.0.3", "v5.4.0.3-r3", "v5.4.0.3-r4", "v5.4.0.3-r5", "v5.4.0.4", "v5.4.0.4-r2", "v5.4.0.4-r3", "v5.4.0.4-r4", "v5.4.0.4-r5",
		"v5.4.0.5", "v5.4.0.5-r2", "v5.4.0.5-r3", "v5.4.0.5-r4", "v5.4.0.5-r5", "v5.4.0.5-r6", "v5.4.0.5-r7"}
	read := func(path ...string) string {
		data, _ := os.ReadFile(filepath.Join(path...))
		return string(data)
	}
	mods, _ := filepath.Glob(filepath.Join(arg[2], "*", "mod.json"))
	for _, path := range mods {
		var m struct {
			ID, Version string
			QMLFiles    map[string]string `json:"qmlFiles"`
		}
		if json.Unmarshal([]byte(read(path)), &m) != nil {
			continue
		}
		var sum strings.Builder
		for src, dst := range m.QMLFiles {
			ours := read(arg[0], arg[3], dst)
			if ours == "" {
				continue
			}
			theirs := read(filepath.Dir(path), src)
			versions, names := []string{}, []string{}
			add := func(name, text string) {
				if text != "" && (len(versions) == 0 || versions[len(versions)-1] != text) {
					versions, names = append(versions, text), append(names, name)
				}
			}
			add("official", read(arg[1], dst))
			for _, tag := range tags {
				add(tag, read(arg[0], tag, dst))
			}
			i := Nearest(theirs, versions)
			got, r, err := Carry(versions[i], theirs, ours, versions...)
			if err != nil {
				fmt.Fprintf(&sum, "    %-46s %-12s %v\n", filepath.Base(dst), names[i], err)
				continue
			}
			fmt.Fprintf(&sum, "    %-46s %-12s carried %3d  left %3d %.300s\n", filepath.Base(dst), names[i], r.Carried, len(r.Left), strings.Join(r.Left, "; "))
			if len(arg) > 4 {
				out := filepath.Join(arg[4], m.ID+"-"+m.Version, dst)
				os.MkdirAll(filepath.Dir(out), 0o755)
				os.WriteFile(out, []byte(got), 0o644)
				said, err := exec.Command("/usr/lib/qt6/bin/qmllint", "--bare", out).CombinedOutput()
				if errors.Is(err, os.ErrNotExist) {
					t.Fatal("qmllint is not installed: ", err)
				}
				for line := range strings.Lines(string(said)) {
					if strings.Contains(line, "Expected token") || strings.Contains(line, "Unexpected token") || strings.Contains(line, "Failed to parse") {
						t.Errorf("%s %s: %s", m.ID, m.Version, strings.TrimSpace(line))
					}
				}
			}
		}
		if sum.Len() > 0 {
			t.Logf("%s %s\n%s", m.ID, m.Version, sum.String())
		}
	}
}
