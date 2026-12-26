package webui

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// failReplacementsPartWay makes every writeAtomic stop after half of the new file is on disk (ENOSPC).
func failReplacementsPartWay(t *testing.T) {
	t.Helper()
	prev := writeAtomicFailForTest
	writeAtomicFailForTest = func(tmp string) error {
		st, err := os.Stat(tmp)
		if err != nil || st.Size() == 0 {
			t.Errorf("the failure hit before anything was written: %v", err)
		} else {
			_ = os.Truncate(tmp, st.Size()/2)
		}
		return syscall.ENOSPC
	}
	t.Cleanup(func() { writeAtomicFailForTest = prev })
}

// Review of #494: when a drop-in cannot be replaced (no room, a crash part-way), the old complete one stays
// in force byte for byte, nothing half-written is left beside it, the console answers 500, keeps the old
// settings and does not restart sshd. An /etc drop-in that cannot be replaced is never "replaced" by a copy
// in /run either: /etc outranks /run, so that copy would never apply.
func TestSSHDropInFailedRewriteKeepsTheOld494(t *testing.T) {
	type deck struct {
		board, unit string
		etc, run    *string
	}
	for name, d := range map[string]deck{
		"first generation, read-only /etc": {"inmusic,jp07", "enginex-sshd", &gen1SSHDropInPath, &gen1SSHRunDropInPath},
		"first generation, writable /etc":  {"inmusic,jp07", "enginex-sshd", &gen1SSHDropInPath, &gen1SSHRunDropInPath},
		"second generation, writable /etc": {"inmusic,jp21", "sshd", &sshPortDropInPath, &sshRunDropInPath},
	} {
		t.Run(name, func(t *testing.T) {
			asDeck(t, d.board)
			u := &unitRunner{state: "active"}
			SetSystemRunner(u.run)
			defer SetSystemRunner(nil)
			dir := t.TempDir()
			if strings.Contains(name, "read-only") {
				os.WriteFile(filepath.Join(dir, "etc"), nil, 0o644)
			}
			savedEtc, savedRun := *d.etc, *d.run
			*d.etc = filepath.Join(dir, "etc", d.unit+".service.d", "51-port.conf")
			*d.run = filepath.Join(dir, "run", d.unit+".service.d", "51-port.conf")
			defer func() { *d.etc, *d.run = savedEtc, savedRun }()
			live := *d.etc
			if strings.Contains(name, "read-only") {
				live = *d.run
			}
			state := t.TempDir()
			s := New(Config{StateDir: state, UIDir: t.TempDir()}, nil)
			defer s.Close()
			if w := sshCall(s, http.MethodPost, `{"enabled":true,"port":2222}`); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			old, err := os.ReadFile(live)
			if err != nil || !strings.Contains(string(old), "-p 2222\n") {
				t.Fatalf("first drop-in: %v %q", err, old)
			}
			failReplacementsPartWay(t)
			u.cmds = nil
			w := sshCall(s, http.MethodPost, `{"port":2223}`)
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("a failed drop-in answered %d %s", w.Code, w.Body.String())
			}
			if b, _ := os.ReadFile(live); string(b) != string(old) {
				t.Fatalf("the old drop-in did not survive the failed rewrite: %q", b)
			}
			if names := dropInDir(t, live); len(names) != 1 {
				t.Fatalf("left beside the drop-in: %q", names)
			}
			if live == *d.etc {
				if _, err := os.Stat(*d.run); !os.IsNotExist(err) {
					t.Fatal("a /run copy under an /etc drop-in that could not be replaced")
				}
			}
			if u.ran("systemctl restart "+d.unit) || u.ran("systemctl daemon-reload") {
				t.Fatalf("sshd was restarted after a failed drop-in: %q", u.cmds)
			}
			if w := sshCall(s, http.MethodGet, ""); !strings.Contains(w.Body.String(), `"port":2222`) {
				t.Fatalf("settings changed although the drop-in was not: %s", w.Body.String())
			}
			// The boot path, first generation: no restart, the old drop-in stays.
			if d.unit == gen1SSHUnit {
				os.WriteFile(filepath.Join(state, "ssh-config.json"), []byte(`{"enabled":true,"port":2225}`), 0o600)
				u.cmds = nil
				New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
				if b, _ := os.ReadFile(live); string(b) != string(old) || u.ran("systemctl restart enginex-sshd") {
					t.Fatalf("RestoreSSH after a failed rewrite: %q %q", b, u.cmds)
				}
			}
			// Room again: the next save replaces it.
			writeAtomicFailForTest = nil
			if w := sshCall(s, http.MethodPost, `{"port":2223}`); w.Code != http.StatusOK {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if b, _ := os.ReadFile(live); !strings.Contains(string(b), "-p 2223\n") || len(dropInDir(t, live)) != 1 {
				t.Fatalf("after the failure: %q %q", b, dropInDir(t, live))
			}
		})
	}
}
