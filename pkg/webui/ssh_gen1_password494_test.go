package webui

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gen1PasswordDeck is a first-generation deck (JP07) whose /etc cannot be written, as on 5.3.0+:
// the drop-in goes to /run. The password script runs for real against a copy of the image's
// /etc/shadow; mount, umount and systemctl are only recorded. All paths are the test's own.
func gen1PasswordDeck(t *testing.T) (u *unitRunner, state, source string) {
	t.Helper()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("needs openssl")
	}
	asDeck(t, "inmusic,jp07")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "etc"), nil, 0o644); err != nil { // a file: /etc cannot be written
		t.Fatal(err)
	}
	savedEtc, savedRun := gen1SSHDropInPath, gen1SSHRunDropInPath
	gen1SSHDropInPath = filepath.Join(dir, "etc", "systemd", "system", "enginex-sshd.service.d", "51-port.conf")
	gen1SSHRunDropInPath = filepath.Join(dir, "run", "systemd", "system", "enginex-sshd.service.d", "51-port.conf")
	t.Cleanup(func() { gen1SSHDropInPath, gen1SSHRunDropInPath = savedEtc, savedRun })
	source = filepath.Join(dir, "shadow")
	// The image's shadow: a random root hash nobody knows (az01_packer.py), other accounts locked.
	if err := os.WriteFile(source, []byte("root:$6$imagesalt$unreachable:15069:0:99999:7:::\ndaemon:*:15069:0:99999:7:::\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	u = &unitRunner{state: "active"}
	SetSystemRunner(func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "sh" && len(args) > 1 && strings.Contains(args[1], "openssl passwd") {
			args = append([]string(nil), args...)
			for i, arg := range args {
				if arg == "/etc/shadow" {
					args[i] = source
				}
			}
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
		return u.run(ctx, name, args...)
	})
	t.Cleanup(func() { SetSystemRunner(nil) })
	state = filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	return u, state, source
}

// ranLike: a recorded "sh -c <script> sh <args>" whose script contains what and whose arguments are args.
func (u *unitRunner) ranLike(what, args string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, c := range u.cmds {
		if strings.HasPrefix(c, "sh -c ") && strings.Contains(c, what) && strings.HasSuffix(c, " sh "+args) {
			return true
		}
	}
	return false
}

func gen1DropIn(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(gen1SSHRunDropInPath)
	if err != nil {
		t.Fatalf("no drop-in in /run: %v", err)
	}
	return string(b)
}

// #494: a first-generation deck refused the root password ("this deck's SSH takes public keys
// only", HTTP 400) that second-generation decks take. It now stores the hash beside the keys,
// makes it root's password over the read-only /etc/shadow, turns password login on in EngineX's
// own sshd (not the stock one, BH-GC2-9), starts SSH without a key, and does it all again after a
// boot. Keys keep working beside it; removing the password turns password login off again.
func TestSSHGen1PasswordLogin494(t *testing.T) {
	u, state, source := gen1PasswordDeck(t)
	before, _ := os.ReadFile(source)
	s := New(Config{StateDir: state, UIDir: t.TempDir()}, nil)
	defer s.Close()
	const password = "test-only-494"
	if w := sshCall(s, http.MethodPost, `{"enabled":true,"port":22,"password":"`+password+`"}`); w.Code != http.StatusOK {
		t.Fatalf("password on a first-generation deck: HTTP %d %s", w.Code, w.Body.String())
	}
	store, keys := filepath.Join(state, "ssh-shadow"), filepath.Join(state, "authorized_keys")
	b, err := os.ReadFile(store)
	if err != nil || !strings.HasPrefix(string(b), "root:$6$") || strings.Contains(string(b), "imagesalt") ||
		!strings.Contains(string(b), "daemon:*:15069:0:99999:7:::") || strings.Contains(string(b), password) {
		t.Fatalf("stored shadow is missing, malformed, or holds the password: %v", err)
	}
	if st, err := os.Stat(store); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("store permissions: %v %v", st.Mode(), err)
	}
	if b, _ := os.ReadFile(source); string(b) != string(before) {
		t.Fatal("wrote the image's /etc/shadow")
	}
	bound := func() bool { return u.ranLike("mount --bind", store+" /etc/shadow") }
	if !bound() {
		t.Fatalf("the password was not made root's: %q", u.cmds)
	}
	drop := gen1DropIn(t)
	for _, want := range []string{
		"[Unit]\nConditionFileNotEmpty=\nConditionFileNotEmpty=|" + keys + "\nConditionFileNotEmpty=|" + store + "\n",
		"ExecStart=\nExecStart=/usr/sbin/sshd -D -e -f /usr/share/enginex/sshd_config -p 22 -o PasswordAuthentication=yes -o PermitRootLogin=yes -o AuthenticationMethods=any",
	} {
		if !strings.Contains(drop, want) {
			t.Fatalf("drop-in misses %q:\n%s", want, drop)
		}
	}
	if !u.ran("systemctl daemon-reload") || !u.ran("systemctl restart enginex-sshd") ||
		u.ran("systemctl restart sshd") || u.ran("systemctl unmask sshd") {
		t.Fatalf("password not applied to EngineX's sshd: %q", u.cmds)
	}
	if w := sshCall(s, http.MethodGet, ""); !strings.Contains(w.Body.String(), `"hasPassword":true`) ||
		!strings.Contains(w.Body.String(), `"canClearPassword":true`) ||
		strings.Contains(w.Body.String(), password) || strings.Contains(w.Body.String(), "$6$") {
		t.Fatalf("status: %s", w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(state, "ssh-config.json")); strings.Contains(string(b), password) || strings.Contains(string(b), "$6$") {
		t.Fatal("the password or its hash is in ssh-config.json")
	}

	// A boot: /run is empty and the bind is gone. RestoreSSH puts both back and restarts sshd.
	os.RemoveAll(filepath.Dir(gen1SSHRunDropInPath))
	u.cmds = nil
	New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
	if !bound() || !u.ran("systemctl daemon-reload") || !u.ran("systemctl restart enginex-sshd") {
		t.Fatalf("the password was not restored after a boot: %q", u.cmds)
	}
	if gen1DropIn(t) != drop {
		t.Fatalf("restored drop-in differs:\n%s", gen1DropIn(t))
	}
	// The console service restarts in the same boot: nothing changed, so sshd and its sessions stay.
	u.cmds = nil
	New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
	if u.ran("systemctl restart enginex-sshd") {
		t.Fatalf("a console restart restarted sshd: %q", u.cmds)
	}

	// A key still logs in beside the password.
	u.cmds = nil
	if w := sshCall(s, http.MethodPost, `{"authorizedKey":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEngineXTestKey test"}`); w.Code != http.StatusOK {
		t.Fatalf("key upload: %d %s", w.Code, w.Body.String())
	}
	if !u.ran("systemctl start enginex-sshd") || !strings.Contains(gen1DropIn(t), "PasswordAuthentication=yes") {
		t.Fatalf("key upload: %q\n%s", u.cmds, gen1DropIn(t))
	}

	// Removing the password: password login off, the image's shadow back, the hash gone.
	u.cmds = nil
	if w := sshCall(s, http.MethodPost, `{"clearPassword":true}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"hasPassword":false`) {
		t.Fatalf("remove password: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Lstat(store); !os.IsNotExist(err) {
		t.Fatalf("the stored hash is still there: %v", err)
	}
	drop = gen1DropIn(t)
	if strings.Contains(drop, "Password") || strings.Contains(drop, "PermitRootLogin") || strings.Contains(drop, "[Unit]") {
		t.Fatalf("password login still on:\n%s", drop)
	}
	if !u.ranLike("umount", "/etc/shadow") || u.ranLike("mount --bind", store+" /etc/shadow") || !u.ran("systemctl daemon-reload") || !u.ran("systemctl restart enginex-sshd") {
		t.Fatalf("remove password: %q", u.cmds)
	}
	// After the next boot it stays off: port 22 and no password need no drop-in at all.
	os.RemoveAll(filepath.Dir(gen1SSHRunDropInPath))
	u.cmds = nil
	New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
	if len(u.cmds) != 0 {
		t.Fatalf("a boot without a password: %q", u.cmds)
	}
	if _, err := os.Stat(gen1SSHRunDropInPath); !os.IsNotExist(err) {
		t.Fatal("a drop-in was written for a deck without a password on port 22")
	}
}

// #46 with #494: a password alone starts SSH (the drop-in replaces the image's "a key" start
// condition by "a key or a password"); once it is removed and no key is stored, the image's
// condition is back and SSH stays off. A password on another port keeps that port.
func TestSSHGen1PasswordWithoutKeyAndPort494(t *testing.T) {
	u, state, _ := gen1PasswordDeck(t)
	s := New(Config{StateDir: state, UIDir: t.TempDir()}, nil)
	defer s.Close()
	if w := sshCall(s, http.MethodPost, `{"enabled":true,"port":2222,"password":"test-only-494"}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(state, "authorized_keys")); !os.IsNotExist(err) {
		t.Fatal("a key appeared")
	}
	drop := gen1DropIn(t)
	if !strings.Contains(drop, "ConditionFileNotEmpty=\n") || !strings.Contains(drop, "-p 2222 -o PasswordAuthentication=yes") {
		t.Fatalf("password without a key:\n%s", drop)
	}
	if !u.ran("systemctl unmask --runtime enginex-sshd") || !u.ran("systemctl restart enginex-sshd") {
		t.Fatalf("SSH not started: %q", u.cmds)
	}
	if w := sshCall(s, http.MethodPost, `{"clearPassword":true}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	drop = gen1DropIn(t)
	if strings.Contains(drop, "Condition") || !strings.Contains(drop, "-p 2222\n") {
		t.Fatalf("no key and no password must leave the image's start condition:\n%s", drop)
	}
	// Off: a stored password does not start SSH at boot either.
	if w := sshCall(s, http.MethodPost, `{"enabled":false,"password":"test-only-494"}`); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	u.cmds = nil
	New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
	if !u.ran("systemctl stop enginex-sshd") || !u.ran("systemctl mask --runtime enginex-sshd") || u.ran("systemctl restart enginex-sshd") {
		t.Fatalf("off with a password: %q", u.cmds)
	}
}

// #494: a failed password step never turns password login on and never leaks the password or the
// command's output. A store that is not a regular file of its own (a link) is never mounted.
func TestSSHGen1PasswordFailuresKeepItOff494(t *testing.T) {
	for _, stage := range []string{"openssl passwd", "mount --bind"} {
		t.Run(stage, func(t *testing.T) {
			u, state, _ := gen1PasswordDeck(t)
			inner := getSystemRunner()
			SetSystemRunner(func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if name == "sh" && len(args) > 1 && strings.Contains(args[1], stage) {
					return []byte("private-process-output"), errors.New("fixture failure")
				}
				return inner(ctx, name, args...)
			})
			s := New(Config{StateDir: state, UIDir: t.TempDir()}, nil)
			defer s.Close()
			w := sshCall(s, http.MethodPost, `{"enabled":true,"password":"test-only-494"}`)
			if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "private-process-output") || strings.Contains(w.Body.String(), "test-only-494") {
				t.Fatalf("failed password step: %d %s", w.Code, w.Body.String())
			}
			if s.loadSSHConfig().HasPassword || u.ran("systemctl restart enginex-sshd") || u.ran("systemctl start enginex-sshd") {
				t.Fatalf("a failed password step turned SSH on: %q", u.cmds)
			}
			if b, err := os.ReadFile(gen1SSHRunDropInPath); err == nil && strings.Contains(string(b), "Password") {
				t.Fatalf("password login on after a failure:\n%s", b)
			}
		})
	}
	t.Run("store is a link", func(t *testing.T) {
		u, state, source := gen1PasswordDeck(t)
		if err := os.Symlink(source, filepath.Join(state, "ssh-shadow")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, "ssh-config.json"), []byte(`{"enabled":true,"port":22,"hasPassword":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
		for _, c := range u.cmds {
			if strings.Contains(c, "mount --bind") {
				t.Fatalf("a linked store was mounted: %q", u.cmds)
			}
		}
		if _, err := os.Stat(gen1SSHRunDropInPath); !os.IsNotExist(err) {
			t.Fatal("password login turned on from a linked store")
		}
	})
}

// #494: removing the password is a first-generation request; the second generation's behaviour is
// unchanged (it never had one), and setting and removing it at once is refused.
func TestSSHClearPasswordRequests494(t *testing.T) {
	asDeck(t, "inmusic,jp21")
	u := &unitRunner{state: "active"}
	SetSystemRunner(u.run)
	defer SetSystemRunner(nil)
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
	defer s.Close()
	if w := sshCall(s, http.MethodPost, `{"clearPassword":true}`); w.Code != http.StatusBadRequest || len(u.cmds) != 0 {
		t.Fatalf("second generation: %d %s %q", w.Code, w.Body.String(), u.cmds)
	}
	if w := sshCall(s, http.MethodGet, ""); !strings.Contains(w.Body.String(), `"canClearPassword":false`) {
		t.Fatalf("second generation status: %s", w.Body.String())
	}
	asDeck(t, "inmusic,jp07")
	u.cmds = nil
	if w := sshCall(s, http.MethodPost, `{"clearPassword":true,"password":"test-only-494"}`); w.Code != http.StatusBadRequest || len(u.cmds) != 0 {
		t.Fatalf("set and remove at once: %d %s %q", w.Code, w.Body.String(), u.cmds)
	}
}
