package webui

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// dropInDir lists what else lies beside a drop-in: a temporary copy left behind would show here.
func dropInDir(t *testing.T, p string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// Review of #494: the SSH drop-ins were rewritten in place (os.WriteFile truncates the unit file systemd
// reads first), so a power cut or a crash part-way left half an ExecStart, and on a writable /etc that
// survives a reboot and can keep SSH from starting. A new drop-in now replaces the old one by a rename:
// a new file (not the old one rewritten), mode 0644, nothing left beside it. First generation with /etc
// read-only (/run) and writable (/etc), and the second generation's stock sshd drop-in.
func TestSSHDropInsAreReplacedNotRewritten494(t *testing.T) {
	check := func(t *testing.T, p, want string, before os.FileInfo) {
		t.Helper()
		after, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if os.SameFile(before, after) {
			t.Fatalf("%s was rewritten in place, not replaced", p)
		}
		if after.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode %v", p, after.Mode().Perm())
		}
		if b, _ := os.ReadFile(p); !strings.Contains(string(b), want) {
			t.Fatalf("%s: %q", p, b)
		}
		if names := dropInDir(t, p); len(names) != 1 {
			t.Fatalf("left beside the drop-in: %q", names)
		}
	}
	t.Run("first generation, read-only /etc", func(t *testing.T) {
		asDeck(t, "inmusic,jp07")
		u := &unitRunner{state: "active"}
		SetSystemRunner(u.run)
		defer SetSystemRunner(nil)
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, "etc"), nil, 0o644) // a file: /etc cannot be written
		savedEtc, savedRun := gen1SSHDropInPath, gen1SSHRunDropInPath
		gen1SSHDropInPath = filepath.Join(dir, "etc", "enginex-sshd.service.d", "51-port.conf")
		gen1SSHRunDropInPath = filepath.Join(dir, "run", "enginex-sshd.service.d", "51-port.conf")
		defer func() { gen1SSHDropInPath, gen1SSHRunDropInPath = savedEtc, savedRun }()
		s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
		defer s.Close()
		if w := sshCall(s, http.MethodPost, `{"enabled":true,"port":2222}`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		before, err := os.Stat(gen1SSHRunDropInPath)
		if err != nil {
			t.Fatal(err)
		}
		if w := sshCall(s, http.MethodPost, `{"port":2223}`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		check(t, gen1SSHRunDropInPath, "-p 2223\n", before)
	})
	t.Run("first generation, writable /etc", func(t *testing.T) {
		asDeck(t, "inmusic,jp07")
		u := &unitRunner{state: "active"}
		SetSystemRunner(u.run)
		defer SetSystemRunner(nil)
		dir := t.TempDir()
		savedEtc, savedRun := gen1SSHDropInPath, gen1SSHRunDropInPath
		gen1SSHDropInPath = filepath.Join(dir, "etc", "enginex-sshd.service.d", "51-port.conf")
		gen1SSHRunDropInPath = filepath.Join(dir, "run", "enginex-sshd.service.d", "51-port.conf")
		defer func() { gen1SSHDropInPath, gen1SSHRunDropInPath = savedEtc, savedRun }()
		state := t.TempDir()
		s := New(Config{StateDir: state, UIDir: t.TempDir()}, nil)
		defer s.Close()
		if w := sshCall(s, http.MethodPost, `{"enabled":true,"port":2222}`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		before, err := os.Stat(gen1SSHDropInPath)
		if err != nil {
			t.Fatal(err)
		}
		// The boot path rewrites it too (RestoreSSH, after the settings changed).
		os.WriteFile(filepath.Join(state, "ssh-config.json"), []byte(`{"enabled":true,"port":2224}`), 0o600)
		New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
		check(t, gen1SSHDropInPath, "-p 2224\n", before)
	})
	t.Run("second generation", func(t *testing.T) {
		asDeck(t, "inmusic,jp21")
		u := &unitRunner{state: "active"}
		SetSystemRunner(u.run)
		defer SetSystemRunner(nil)
		dir := t.TempDir()
		savedEtc, savedRun := sshPortDropInPath, sshRunDropInPath
		sshPortDropInPath = filepath.Join(dir, "etc", "sshd.service.d", "51-port.conf")
		sshRunDropInPath = filepath.Join(dir, "run", "sshd.service.d", "51-port.conf")
		defer func() { sshPortDropInPath, sshRunDropInPath = savedEtc, savedRun }()
		s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir()}, nil)
		defer s.Close()
		if w := sshCall(s, http.MethodPost, `{"enabled":true,"port":2222}`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		before, err := os.Stat(sshPortDropInPath)
		if err != nil {
			t.Fatal(err)
		}
		if w := sshCall(s, http.MethodPost, `{"port":2223}`); w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		check(t, sshPortDropInPath, "-p 2223\n", before)
	})
}

// Review of #494: the password store replaces all of /etc/shadow, so a damaged one (cut off by a power
// cut: no final newline, no root line, a root line without a hash) must never be mounted, or root could
// lose its key logins too. Password login stays off and the keys keep working.
func TestSSHGen1DamagedStoreIsNeverMounted494(t *testing.T) {
	for name, store := range map[string]string{
		"cut off":      "root:" + wholeHash494 + ":20000:0:99999:7:::\ndaemon:*:20000:0:9",
		"no root line": "daemon:*:20000:0:99999:7:::\n",
		"root no hash": "root::20000:0:99999:7:::\n",
		"root hash $":  "root:$:20000:0:99999:7:::\n",
		"root cut":     "root:" + wholeHash494 + ":20000\n",
		"two roots":    "root:" + wholeHash494 + ":20000:0:99999:7:::\nroot:" + wholeHash494 + ":20000:0:99999:7:::\n",
	} {
		t.Run(name, func(t *testing.T) {
			asDeck(t, "inmusic,jp07")
			u := &unitRunner{state: "active"}
			SetSystemRunner(u.run)
			defer SetSystemRunner(nil)
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "etc"), nil, 0o644)
			savedEtc, savedRun := gen1SSHDropInPath, gen1SSHRunDropInPath
			gen1SSHDropInPath = filepath.Join(dir, "etc", "enginex-sshd.service.d", "51-port.conf")
			gen1SSHRunDropInPath = filepath.Join(dir, "run", "enginex-sshd.service.d", "51-port.conf")
			defer func() { gen1SSHDropInPath, gen1SSHRunDropInPath = savedEtc, savedRun }()
			state := t.TempDir()
			os.WriteFile(filepath.Join(state, "ssh-shadow"), []byte(store), 0o600)
			os.WriteFile(filepath.Join(state, "ssh-config.json"), []byte(`{"enabled":true,"port":2222,"hasPassword":true}`), 0o600)
			New(Config{StateDir: state, UIDir: t.TempDir()}, nil).RestoreSSH(context.Background())
			for _, c := range u.cmds {
				if strings.Contains(c, "mount --bind") {
					t.Fatalf("a damaged store was mounted: %q", u.cmds)
				}
			}
			if b, err := os.ReadFile(gen1SSHRunDropInPath); err != nil || strings.Contains(string(b), "Password") || !strings.Contains(string(b), "-p 2222\n") {
				t.Fatalf("drop-in with a damaged store: %v %q", err, b)
			}
		})
	}
}

// wholeHash494 has the shape of a SHA-512 crypt hash from `openssl passwd -6`: 16-character salt, 86-character hash.
var wholeHash494 = "$6$abcdefghABCDEFGH$" + strings.Repeat("./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", 2)[:86]

// Re-check of #494: the store check took any root field that began with "$", so a store cut off inside
// the hash ("$", "$6$", "$6$salt$...") could still be mounted over /etc/shadow. Only a whole SHA-512
// crypt hash of the shape the store's own script writes is taken; a store that script makes from a
// shadow laid out like the 5.4.0.4 image's is taken (the real image's store: test_gen1_ssh_password.sh).
func TestSSHGen1StoreNeedsAWholeHash494(t *testing.T) {
	body := wholeHash494[len("$6$abcdefghABCDEFGH$"):]
	cases := map[string]bool{
		wholeHash494: true,
		"$6$rounds=5000$abcdefghABCDEFGH$" + body: true,
		"$6$ab$" + body:                          true,
		"":                                       false,
		"$":                                      false,
		"$6":                                     false,
		"$6$":                                    false,
		"$6$salt":                                false,
		"$6$salt$":                               false,
		"$6$salt$" + body[:85]:                   false, // short hash
		"$6$salt$" + body + "x":                  false, // long hash
		"$6$salt$" + body[:40]:                   false, // cut inside the hash
		"$6$salt$" + body[:40] + "!" + body[41:]: false, // a character crypt never writes
		"$6$salt:x$" + body:                      false,
		"$6$abcdefghABCDEFGHI$" + body:           false, // 17-character salt
		"$6$rounds=$abcdefghABCDEFGH$" + body:    false,
		"$5$abcdefghABCDEFGH$" + body[:43]:       false, // SHA-256 crypt: not what the script writes
		"!" + wholeHash494:                       false, // locked
		"*":                                      false,
	}
	dir := t.TempDir()
	for hash, want := range cases {
		store := filepath.Join(dir, "ssh-shadow")
		if err := os.WriteFile(store, []byte("root:"+hash+":20000:0:99999:7:::\ndaemon:*:20000:0:99999:7:::\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := usableShadowStore(store); got != want {
			t.Errorf("root hash %q: usable=%v, want %v", hash, got, want)
		}
	}
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("needs openssl for the store script")
	}
	// The 5.4.0.4 image's accounts and ageing fields, its root hash replaced by one nobody knows.
	image := filepath.Join(dir, "image-shadow")
	lines := "root:" + wholeHash494 + ":15069:0:99999:7:::\n"
	for _, a := range []string{"daemon", "bin", "sys", "sync", "games", "man", "lp", "mail", "news", "uucp", "proxy", "www-data", "backup", "list", "irc", "_apt"} {
		lines += a + ":*:15069:0:99999:7:::\n"
	}
	for _, a := range []string{"systemd-timesync", "systemd-resolve", "systemd-network"} {
		lines += a + ":!*:15069::::::\n"
	}
	if err := os.WriteFile(image, []byte(lines), 0o400); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(dir, "made-by-the-script")
	if out, err := exec.Command("sh", "-c", sshSetPassword, "sh", "test-only-494", store, image).CombinedOutput(); err != nil {
		t.Fatalf("store script: %v %s", err, out)
	}
	if !usableShadowStore(store) {
		b, _ := os.ReadFile(store)
		t.Fatalf("the script's own store is not taken: %d bytes", len(b))
	}
}
