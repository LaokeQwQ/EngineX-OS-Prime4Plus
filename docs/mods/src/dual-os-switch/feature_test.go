package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeValidRuntime(t *testing.T, dir, meta string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	launch := filepath.Join(dir, "launch.sh")
	if err := os.WriteFile(launch, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(launch, 0755); err != nil {
		t.Fatal(err)
	}
	if meta != "" {
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(meta), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestValidateRuntimeAndRejectBadLaunch(t *testing.T) {
	base := t.TempDir()
	// 1. Missing dir
	c := &controller{stateDir: t.TempDir(), rkbDir: filepath.Join(base, "absent"), runDir: t.TempDir()}
	st := c.Status()
	if st.Installed || st.ValidationError == "" {
		t.Fatalf("missing dir should fail validation: %+v", st)
	}
	if _, err := c.Action(actionRequest{Action: "start"}); !errors.Is(err, errBadRequest) {
		t.Fatalf("start on missing dir: want errBadRequest, got %v", err)
	}

	// 2. Symlink launch.sh rejected
	symDir := filepath.Join(base, "bad-sym")
	elsewhere := filepath.Join(base, "elsewhere")
	_ = os.MkdirAll(symDir, 0755)
	_ = os.MkdirAll(elsewhere, 0755)
	_ = os.Chmod(symDir, 0755)
	_ = os.Chmod(elsewhere, 0755)
	target := filepath.Join(elsewhere, "evil.sh")
	_ = os.WriteFile(target, []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.Symlink(target, filepath.Join(symDir, "launch.sh"))
	c.rkbDir = symDir
	if st = c.Status(); st.Installed || !strings.Contains(st.ValidationError, "symlink") {
		t.Fatalf("symlink launch.sh must fail validation: %+v", st)
	}

	// 3. Symlink directory rejected
	linkDir := filepath.Join(base, "link-dir")
	_ = os.WriteFile(filepath.Join(elsewhere, "launch.sh"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.Symlink(elsewhere, linkDir)
	c.rkbDir = linkDir
	if st = c.Status(); st.Installed || !strings.Contains(st.ValidationError, "symlink") {
		t.Fatalf("symlink dir must fail validation: %+v", st)
	}

	// 4. Non-executable launch.sh rejected
	noExec := filepath.Join(base, "no-exec")
	makeValidRuntime(t, noExec, "")
	_ = os.Chmod(filepath.Join(noExec, "launch.sh"), 0644)
	c.rkbDir = noExec
	if st = c.Status(); st.Installed || !strings.Contains(st.ValidationError, "executable") {
		t.Fatalf("non-executable launch.sh must fail validation: %+v", st)
	}

	// 5. Group/world-writable launch.sh and dir rejected
	gw := filepath.Join(base, "gw")
	makeValidRuntime(t, gw, "")
	_ = os.Chmod(filepath.Join(gw, "launch.sh"), 0775)
	c.rkbDir = gw
	if st = c.Status(); st.Installed || !strings.Contains(st.ValidationError, "writable") {
		t.Fatalf("group-writable launch.sh must fail validation: %+v", st)
	}
	_ = os.Chmod(filepath.Join(gw, "launch.sh"), 0755)
	_ = os.Chmod(gw, 0775)
	if st = c.Status(); st.Installed || !strings.Contains(st.ValidationError, "writable") {
		t.Fatalf("group-writable dir must fail validation: %+v", st)
	}

	// 6. Unsafe system path rejected
	c.rkbDir = "/etc/rkb"
	if st = c.Status(); st.Installed || !strings.Contains(st.ValidationError, "unsafe") {
		t.Fatalf("unsafe dir must fail validation: %+v", st)
	}

	// 7. Valid runtime + UTF-8 48-rune truncation + primebox target + stop.sh detection
	good := filepath.Join(base, "good")
	longName := strings.Repeat("双机", 30) // 60 runes
	makeValidRuntime(t, good, `{"target":"primebox","name":"`+longName+`"}`)
	_ = os.WriteFile(filepath.Join(good, "stop.sh"), []byte("#!/bin/sh\nexit 0\n"), 0755)
	_ = os.Chmod(filepath.Join(good, "stop.sh"), 0755)
	c.rkbDir = good
	st = c.Status()
	if !st.Installed || !st.HasStopHook || st.Target != "primebox" || st.Name != strings.Repeat("双机", 24) {
		t.Fatalf("unexpected valid status: %+v", st)
	}
}

func TestStartStopAndCrashFailureRecovery(t *testing.T) {
	rkbDir := filepath.Join(t.TempDir(), "rkb")
	runDir := t.TempDir()
	makeValidRuntime(t, rkbDir, `{"target":"primebox","name":"PrimeBox"}`)

	var mu sync.Mutex
	var calls []string
	failStart := false

	c := &controller{
		stateDir: t.TempDir(),
		rkbDir:   rkbDir,
		runDir:   runDir,
		cfg:      config{BootMode: "enginex", BootTimeoutSec: 10},
		runner: func(ctx context.Context, arg string) ([]byte, error) {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, arg)
			switch arg {
			case "start":
				if failStart {
					return []byte("runtime crashed; restored engine.service"), errors.New("exit 1")
				}
				_ = os.WriteFile(filepath.Join(runDir, "rkb-active"), []byte("target=primebox\n"), 0644)
				return nil, nil
			case "stop":
				_ = os.Remove(filepath.Join(runDir, "rkb-active"))
				return nil, nil
			default:
				return nil, errors.New("unexpected")
			}
		},
	}

	// Start failure records lastError and stays inactive
	failStart = true
	if _, err := c.Action(actionRequest{Action: "start"}); err == nil {
		t.Fatal("expected start error when runtime fails")
	}
	if st := c.Status(); st.Active || !strings.Contains(st.LastError, "restored engine.service") {
		t.Fatalf("unexpected status after failed start: %+v", st)
	}

	// Start succeeds -> active=true; stop -> active=false
	failStart = false
	res, err := c.Action(actionRequest{Action: "start"})
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	if st := res.(statusResponse); !st.Active || st.LastError != "" {
		t.Fatalf("expected active=true after start: %+v", st)
	}
	res, err = c.Action(actionRequest{Action: "stop"})
	if err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	if st := res.(statusResponse); st.Active {
		t.Fatalf("expected active=false after stop: %+v", st)
	}
}

func TestBootChoiceAskAndRuntimeOncePerBoot(t *testing.T) {
	rkbDir := filepath.Join(t.TempDir(), "rkb")
	runDir := t.TempDir()
	stateDir := t.TempDir()
	makeValidRuntime(t, rkbDir, `{"target":"primebox","name":"PrimeBox"}`)

	c := &controller{
		stateDir:  stateDir,
		rkbDir:    rkbDir,
		runDir:    runDir,
		autoDelay: 20 * time.Millisecond,
		cfg:       config{BootMode: "enginex", BootTimeoutSec: 10},
	}

	// 1. Default mode is enginex -> bootPromptPending false
	if st := c.Status(); st.BootMode != "enginex" || st.BootPromptPending {
		t.Fatalf("default boot mode should be enginex with no prompt: %+v", st)
	}

	// 2. Switch bootMode to ask -> persisted, claim_boot_prompt succeeds ONCE only
	if _, err := c.Action(actionRequest{Action: "set_boot_mode", BootMode: "ask"}); err != nil {
		t.Fatalf("set_boot_mode ask: %v", err)
	}
	if st := c.Status(); st.BootMode != "ask" || !st.BootPromptPending {
		t.Fatalf("expected bootPromptPending=true: %+v", st)
	}
	claim1, err := c.Action(actionRequest{Action: "claim_boot_prompt"})
	if err != nil || !claim1.(claimPromptResponse).Show {
		t.Fatalf("first claim should show prompt: %+v err=%v", claim1, err)
	}
	claim2, err := c.Action(actionRequest{Action: "claim_boot_prompt"})
	if err != nil || claim2.(claimPromptResponse).Show {
		t.Fatalf("second claim on same boot must not double-prompt: %+v err=%v", claim2, err)
	}

	// 3. Boot mode "runtime" on a fresh boot triggers auto-switch ONCE and never crash-loops
	runDir2 := t.TempDir()
	var mu sync.Mutex
	autoStarts := 0
	done := make(chan struct{}, 1)
	c2 := &controller{
		stateDir:  stateDir,
		rkbDir:    rkbDir,
		runDir:    runDir2,
		autoDelay: 25 * time.Millisecond,
		cfg:       config{BootMode: "runtime", BootTimeoutSec: 10},
		runner: func(ctx context.Context, arg string) ([]byte, error) {
			mu.Lock()
			autoStarts++
			mu.Unlock()
			select {
			case done <- struct{}{}:
			default:
			}
			// Simulate crash: leave rkb-active absent and return failure.
			return []byte("stub crashed"), errors.New("exit 1")
		},
	}
	c2.maybeScheduleBootAuto()
	defer c2.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("boot auto-switch did not trigger")
	}
	// A second boot-schedule call on the same boot must NOT trigger again (crash-loop guard).
	c2.maybeScheduleBootAuto()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	gotStarts := autoStarts
	mu.Unlock()
	if gotStarts != 1 {
		t.Fatalf("expected exactly 1 boot auto-switch attempt per boot, got %d", gotStarts)
	}
}

func TestLoopbackHTTPHostAndOriginGuards(t *testing.T) {
	rkbDir := filepath.Join(t.TempDir(), "rkb")
	makeValidRuntime(t, rkbDir, `{"target":"primebox","name":"PrimeBox"}`)
	c := &controller{
		stateDir: t.TempDir(),
		rkbDir:   rkbDir,
		runDir:   t.TempDir(),
		cfg:      config{BootMode: "enginex", BootTimeoutSec: 10},
	}
	h := httpHandler{port: "17847", ctrl: c}

	roundTrip := func(raw string) (int, string) {
		t.Helper()
		client, server := net.Pipe()
		go h.handle(server)
		go func() { _, _ = io.WriteString(client, raw) }()
		resp, err := http.ReadResponse(bufio.NewReader(client), nil)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = client.Close()
		return resp.StatusCode, string(b)
	}

	// Bad Host (DNS rebinding) -> 403
	if code, _ := roundTrip("GET /status HTTP/1.1\r\nHost: evil.invalid\r\n\r\n"); code != 403 {
		t.Fatalf("bad Host: got %d, want 403", code)
	}
	// Cross-site Origin -> 403
	if code, _ := roundTrip("POST /action HTTP/1.1\r\nHost: 127.0.0.1:17847\r\nOrigin: https://evil.invalid\r\nContent-Type: application/json\r\nContent-Length: 18\r\n\r\n{\"action\":\"start\"}"); code != 403 {
		t.Fatalf("bad Origin: got %d, want 403", code)
	}
	// Valid loopback GET /status -> 200
	code, body := roundTrip("GET /status HTTP/1.1\r\nHost: 127.0.0.1:17847\r\n\r\n")
	if code != 200 || !strings.Contains(body, `"installed":true`) {
		t.Fatalf("valid GET /status: code=%d body=%s", code, body)
	}
}
