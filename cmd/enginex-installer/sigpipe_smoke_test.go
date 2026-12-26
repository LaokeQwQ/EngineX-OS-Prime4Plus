//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// Exercise run's signal disposition without root, any USB device, a network
// listener, Python or filesystem tools. The full simulated flash stays in
// TestSigpipeStdoutSubprocess on hosts that can build its release fixture.
func TestInstallerBrokenStdoutWithoutDeck(t *testing.T) {
	const child = "ENGINEX_TEST_BROKEN_STDOUT_CHILD"
	if os.Getenv(child) == "1" {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		opts := &options{USB: &testUSB{}, Out: os.Stdout}
		err := run(ctx, opts)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("run = %v", err)
		}
		if _, err := os.Stdout.WriteString("probe"); !errors.Is(err, syscall.EPIPE) {
			t.Fatalf("stdout: got %v, want EPIPE", err)
		}
		return
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestInstallerBrokenStdoutWithoutDeck$")
	cmd.Env = append(os.Environ(), child+"=1")
	var stderr bytes.Buffer
	cmd.Stdout = w
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		t.Fatalf("installer child: %v; stderr: %s", err, stderr.String())
	}
}
