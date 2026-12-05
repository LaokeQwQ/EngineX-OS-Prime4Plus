package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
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

func TestEngineTempCleanerSurvivesForwardClockJump(t *testing.T) {
	dir := t.TempDir()
	proc := t.TempDir()

	baseBtime := int64(1735689600) // 2025-01-01T00:00:00Z
	startTicks := int64(1000)      // +10s after boot
	writeProc := func(btime int64) {
		pdir := filepath.Join(proc, "4242")
		_ = os.MkdirAll(filepath.Join(pdir, "fd"), 0o755)
		_ = os.WriteFile(filepath.Join(pdir, "cmdline"), []byte("/usr/Engine/Engine\x00"), 0o644)
		// Field 22 (index 19 after ')') is start ticks.
		stat := "4242 (EMain) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 " + strconv.FormatInt(startTicks, 10) + " 0 0\n"
		_ = os.WriteFile(filepath.Join(pdir, "stat"), []byte(stat), 0o644)
		_ = os.WriteFile(filepath.Join(proc, "stat"), []byte("btime "+strconv.FormatInt(btime, 10)+"\n"), 0o644)
	}

	writeProc(baseBtime)
	cued := filepath.Join(dir, "1234_track.flac")
	if err := os.WriteFile(cued, []byte("audio-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	preJump := time.Unix(baseBtime+20, 0)
	if err := os.Chtimes(cued, preJump, preJump); err != nil {
		t.Fatal(err)
	}

	var cleaner engineTempCleaner
	if removed, _ := cleaner.cleanAt(dir, proc, 1<<20, 0, preJump.Add(5*time.Second)); removed != 0 {
		t.Fatalf("pre-jump sweep unexpectedly removed %d files", removed)
	}

	// Simulate NTP / SetTime stepping wall clock + btime forward by 24 hours on the same Engine run.
	jumpedBtime := baseBtime + 86400
	writeProc(jumpedBtime)
	postJumpNow := time.Unix(jumpedBtime+25, 0)
	if removed, _ := cleaner.cleanAt(dir, proc, 1<<20, 0, postJumpNow); removed != 0 {
		t.Fatalf("forward NTP jump deleted live cued track: removed=%d", removed)
	}
	if _, err := os.Stat(cued); err != nil {
		t.Fatalf("live cued track missing after NTP jump: %v", err)
	}
}

func TestWatchFileDirsReattachesAfterRemoveAndRecreate(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "conf")
	target := filepath.Join(sub, "settings.conf")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hits atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		watchFileDirs(ctx, []string{target}, func() { hits.Add(1) })
	}()
	time.Sleep(50 * time.Millisecond)

	// Delete the watched directory completely and recreate it (like rm -rf + mkdir -p).
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	before := hits.Load()
	if err := os.WriteFile(target, []byte("ok=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for hits.Load() == before && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() == before {
		t.Fatal("watchFileDirs did not fire after watched directory was removed and recreated")
	}
	cancel()
	<-done
}

func TestProlinkCleanupDepthLimit(t *testing.T) {
	mount := t.TempDir()
	cur := filepath.Join(mount, prolinkCacheDirName)
	for i := 0; i < prolinkCleanupMaxDepth+4; i++ {
		cur = filepath.Join(cur, "d")
	}
	if err := os.MkdirAll(cur, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cur, "deep.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cleanProlinkCache(context.Background(), mount, prolinkCleanupOptions{
		isBusy:     func() bool { return false },
		isEjecting: func() bool { return false },
	})
	if err != nil {
		t.Fatalf("cleanProlinkCache err: %v", err)
	}
	if !res.Stopped {
		t.Fatalf("expected Stopped=true when exceeding prolinkCleanupMaxDepth, got %+v", res)
	}
}
