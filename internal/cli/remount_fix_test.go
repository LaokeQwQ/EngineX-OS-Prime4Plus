package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnginesMatchesEMainCmdlineAndQemu(t *testing.T) {
	fakeProc := t.TempDir()
	oldProc := procDir
	procDir = fakeProc
	t.Cleanup(func() { procDir = oldProc })

	mkProc := func(pid, comm, cmdline string) {
		dir := filepath.Join(fakeProc, pid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if comm != "" {
			if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if cmdline != "" {
			if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Engine 5.3.0+/5.4.0 renames its main thread to EMain while argv[0] is /usr/Engine/Engine.
	mkProc("1001", "EMain", "/usr/Engine/Engine\x00--platform\x00eglfs\x00")
	// Binfmt qemu-arm wrapper running Engine.
	mkProc("1002", "qemu-arm", "/usr/bin/qemu-arm\x00-L\x00/sysroot\x00/usr/Engine/Engine\x00")
	// Legacy proc entry with comm only.
	mkProc("1003", "Engine", "")
	// Unrelated process.
	mkProc("1004", "systemd", "/sbin/init\x00")

	got := map[string]bool{}
	for _, pid := range engines() {
		got[pid] = true
	}
	for _, want := range []string{"1001", "1002", "1003"} {
		if !got[want] {
			t.Fatalf("engines() missed pid %s; got %v", want, got)
		}
	}
	if got["1004"] {
		t.Fatalf("engines() matched unrelated pid 1004: %v", got)
	}
}
