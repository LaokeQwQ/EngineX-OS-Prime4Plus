package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testsmb"
)

func TestNetworkDriveMountValidation(t *testing.T) {
	mockMountCapabilities(t)
	media := t.TempDir()
	s := New(Config{StateDir: t.TempDir(), UIDir: t.TempDir(), MediaRoot: media}, nil)
	defer s.Close()
	var calls []string
	SetSystemRunner(func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil, nil
	})
	defer SetSystemRunner(nil)
	oldMounted := mountedAt
	mountedAt = func(string) bool { return false }
	defer func() { mountedAt = oldMounted }()

	post := func(v map[string]any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(v)
		w := httptest.NewRecorder()
		s.handleMounts(w, httptest.NewRequest(http.MethodPost, "/api/mounts", bytes.NewReader(b)))
		return w
	}
	base := func(name, point string) map[string]any {
		return map[string]any{"name": name, "protocol": "smb", "host": "nas.local", "mountPoint": point, "enabled": true}
	}
	invalid := func(label string, body map[string]any) {
		t.Run(label, func(t *testing.T) {
			before := len(calls)
			if w := post(body); w.Code != http.StatusBadRequest {
				t.Fatalf("got %d %s, want 400", w.Code, w.Body.String())
			}
			if len(calls) != before {
				t.Fatalf("runner called for rejected request: %v", calls[before:])
			}
		})
	}

	for i, name := range []string{"../escape", "a/b", `a\b`, ".", "..", "bad\nname"} {
		invalid("name_"+string(rune('a'+i)), func() map[string]any {
			v := base("valid", filepath.Join(media, "name-"+string(rune('a'+i))))
			v["name"] = name
			return v
		}())
	}
	outside := filepath.Join(t.TempDir(), "outside")
	for i, point := range []string{outside, media, filepath.Join(media, "a", "b"), media + "/a/../b"} {
		invalid("mount_point_"+string(rune('a'+i)), base("valid", point))
	}
	// One that is switched off is only kept, wherever it was: nothing is mounted.
	off := base("off", outside)
	off["enabled"] = false
	if w := post(off); w.Code != http.StatusOK || len(calls) != 0 {
		t.Fatalf("an entry that is switched off: %d %s, ran %v", w.Code, w.Body.String(), calls)
	}
	link := filepath.Join(media, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	invalid("mount_point_symlink", base("valid", link))

	mountedAt = func(p string) bool { return p == filepath.Join(media, "SD1") }
	invalid("drive_mount", base("drive", filepath.Join(media, "SD1")))
	mountedAt = func(string) bool { return false }
	usb := filepath.Join(media, "USB1")
	if err := os.MkdirAll(filepath.Join(usb, "Engine Library"), 0o755); err != nil {
		t.Fatal(err)
	}
	invalid("drive_folder", base("drive-folder", usb))

	// A saved mount owns its place, but a second saved entry may not reuse it.
	first := base("ShareA", filepath.Join(media, "ShareA"))
	if w := post(first); w.Code != http.StatusOK {
		t.Fatalf("save first mount: %d %s", w.Code, w.Body.String())
	}
	invalid("saved_mount_collision", base("ShareB", filepath.Join(media, "ShareA")))

	for i, host := range []string{"-oProxyCommand=id", "nas.local extra", "nas.local\t1", "nas.local\n1", "nas.local\x00"} {
		v := base("host", filepath.Join(media, "host-"+string(rune('a'+i))))
		v["host"] = host
		invalid("host_"+string(rune('a'+i)), v)
	}
	for i, user := range []string{"-oProxyCommand=id", "dj user", "dj\nuser"} {
		v := base("user", filepath.Join(media, "user-"+string(rune('a'+i))))
		v["protocol"], v["username"] = "sftp", user
		invalid("username_"+string(rune('a'+i)), v)
	}

	for i, field := range []string{"username", "password"} {
		v := base("comma", filepath.Join(media, "comma-"+string(rune('a'+i))))
		v[field] = "dj,club"
		invalid("smb_comma_"+field, v)
	}
	v := map[string]any{"name": "dav-comma", "protocol": "webdav", "host": "dav.local", "mountPoint": filepath.Join(media, "dav-comma"), "enabled": true, "password": "x,y"}
	invalid("webdav_comma", v)

	// Stored legacy paths remain removable, without invoking umount on them.
	legacyOutside := filepath.Join(t.TempDir(), "legacy-outside")
	legacyLink := filepath.Join(media, "legacy-link")
	if err := os.Symlink(outside, legacyLink); err != nil {
		t.Fatal(err)
	}
	legacy := []RemoteMount{
		{ID: "legacy-out", Name: "legacy-out", Protocol: "smb", MountPoint: legacyOutside},
		{ID: "legacy-link", Name: "legacy-link", Protocol: "smb", MountPoint: legacyLink},
	}
	b, _ := json.Marshal(legacy)
	if err := os.WriteFile(s.mountsConfigPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	calls = nil
	for _, id := range []string{"legacy-out", "legacy-link"} {
		w := httptest.NewRecorder()
		s.handleMounts(w, httptest.NewRequest(http.MethodDelete, "/api/mounts?id="+id, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("delete %s: %d %s", id, w.Code, w.Body.String())
		}
	}
	if len(calls) != 0 {
		t.Fatalf("legacy delete invoked runner: %v", calls)
	}

	// A valid WebDAV URL gets a safe single-component default name.
	w := post(map[string]any{"protocol": "webdav", "host": "https://dav.example.com", "enabled": false})
	if w.Code != http.StatusOK {
		t.Fatalf("valid WebDAV mount rejected: %d %s", w.Code, w.Body.String())
	}

	t.Run("smb", func(t *testing.T) { // without the kernel's SMB a password may have a comma. A short name: Samba's sockets lie in the test's folder
		oldProc, oldLook := procFilesystems, mountLookPath
		defer func() { procFilesystems, mountLookPath = oldProc, oldLook }()
		procFilesystems = filepath.Join(t.TempDir(), "filesystems")
		if err := os.WriteFile(procFilesystems, []byte("nodev\\tfuse\\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		mountLookPath = func(string) (string, error) { return "", os.ErrNotExist }
		smb := testsmb.Start(t)
		before := len(calls)
		body := map[string]any{"name": "userspace", "protocol": "smb", "host": smb.Host, "port": smb.Port, "remotePath": "music", "username": smb.User, "password": "pass,word"}
		w := post(body)
		if w.Code == http.StatusBadRequest || w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "SMB") {
			t.Fatalf("userspace SMB comma password did not reach SMB verification: %d %s", w.Code, w.Body.String())
		}
		if len(calls) != before {
			t.Fatalf("userspace SMB invoked a mount runner: %v", calls[before:])
		}
	})
}
