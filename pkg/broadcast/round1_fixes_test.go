package broadcast

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestUSBAudioWhitelistAndZeroDACAuto(t *testing.T) {
	tmp := t.TempDir()
	logPath := filepath.Join(tmp, "helper.log")
	script := filepath.Join(tmp, "helper")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$@\" >> \""+logPath+"\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	emptyCards := filepath.Join(tmp, "cards")
	if err := os.WriteFile(emptyCards, []byte(" 0 [wm8960]: wm8960-sound - wm8960-sound\n"), 0644); err != nil {
		t.Fatal(err)
	}

	mgr := NewUSBAudioManager(filepath.Join(tmp, "usb-audio.json"), script, emptyCards)

	for _, bad := range []string{
		"file:'/tmp/pwn',raw",
		"-P",
		"--daemonize",
		"plughw:2,0",
		"hw:2",
		"hw:2,0;rm -rf /",
		"hw:a,0",
		"hw:2,0\nfoo",
	} {
		err := mgr.Apply(USBAudioConfig{HostDACMode: "external", HostDACCard: bad, SampleRate: 48000})
		if !errors.Is(err, ErrInvalidUSBAudioConfig) {
			t.Errorf("HostDACCard %q: err=%v, want ErrInvalidUSBAudioConfig", bad, err)
		}
	}

	// external + auto with 0 DACs must stop stale routing (route-dac default) and report error.
	err := mgr.Apply(USBAudioConfig{HostDACMode: "external", HostDACCard: "auto", SampleRate: 48000})
	if err == nil || !strings.Contains(err.Error(), "no external USB DAC") {
		t.Fatalf("external+auto with 0 DACs: err=%v, want no external USB DAC error", err)
	}
	gotLog, _ := os.ReadFile(logPath)
	if !strings.Contains(string(gotLog), "route-dac default") {
		t.Fatalf("external+auto with 0 DACs did not clear stale route: %q", string(gotLog))
	}
}

func TestUSBAudioHelperTimeoutPreventsDeadlock(t *testing.T) {
	oldTimeout := usbAudioHelperTimeout
	usbAudioHelperTimeout = 150 * time.Millisecond
	t.Cleanup(func() { usbAudioHelperTimeout = oldTimeout })

	tmp := t.TempDir()
	script := filepath.Join(tmp, "hanging-helper")
	// Spawn a background sleep inheriting stdout/stderr, simulating alsaloop -b &.
	if err := os.WriteFile(script, []byte("#!/bin/sh\nsleep 10 &\nsleep 10\n"), 0755); err != nil {
		t.Fatal(err)
	}
	mgr := NewUSBAudioManager(filepath.Join(tmp, "usb-audio.json"), script, filepath.Join(tmp, "no-cards"))

	start := time.Now()
	err := mgr.Apply(USBAudioConfig{HostDACMode: "default", SampleRate: 48000})
	if err == nil {
		t.Fatal("hanging helper returned nil error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Apply stalled for %s waiting on hanging helper", elapsed)
	}
	// Mutex must be released cleanly.
	_ = mgr.GetConfig()
}

func TestHandshakeIcecastBoundedAndStrictStatus(t *testing.T) {
	b := New(newTestGuard())
	defer b.Close()
	cfg := Config{Mountpoint: "/live", Username: "source", Password: "pw", StreamName: "Mix"}

	cases := []struct {
		name string
		resp string
		ok   bool
	}{
		{"ok_10", "HTTP/1.0 200 OK\r\n\r\n", true},
		{"ok_11_headers", "HTTP/1.1 200 OK\r\nServer: Icecast\r\n\r\n", true},
		{"401_containing_200", "HTTP/1.0 401 err 200\r\n\r\n", false},
		{"2000_status", "HTTP/1.0 2000 OK\r\n\r\n", false},
		{"non_http", "GARBAGE 200 OK\r\n\r\n", false},
		{"no_newline_overflow", strings.Repeat("X", maxIcecastHandshakeBytes+1024), false},
		{"too_many_headers", "HTTP/1.0 200 OK\r\n" + strings.Repeat("X: 1\r\n", maxIcecastHandshakeHeaders+5) + "\r\n", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			_ = client.SetDeadline(time.Now().Add(2 * time.Second))
			go func() {
				defer server.Close()
				_ = server.SetDeadline(time.Now().Add(2 * time.Second))
				buf := make([]byte, 512)
				_, _ = server.Read(buf)
				_, _ = io.WriteString(server, tc.resp)
			}()
			err := b.handshakeIcecast(client, cfg)
			if tc.ok && err != nil {
				t.Fatalf("expected success, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("expected rejection for %s", tc.name)
			}
		})
	}
}

func TestPCMReaderReopensReplacedFIFOAndReusesBuf(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "feed.pcm")
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Skip("mkfifo:", err)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		t.Fatal(err)
	}
	rd := &pcmReader{f: f, path: path, info: fi, fifo: true}
	defer func() {
		if rd.f != nil {
			rd.f.Close()
		}
	}()

	// Write a frame on FIFO #1 and verify buffer reuse.
	w1, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	frame1 := bytes.Repeat([]byte{1, 2, 3, 4}, 64)
	if _, err := w1.Write(frame1); err != nil {
		w1.Close()
		t.Fatal(err)
	}
	got1 := rd.read()
	if !bytes.Equal(got1, frame1) {
		w1.Close()
		t.Fatalf("first FIFO read mismatch: got %d bytes", len(got1))
	}
	ptr1 := &rd.buf[0]
	w1.Close()

	// Unlink and recreate FIFO #2 with a new inode.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o644); err != nil {
		t.Fatal(err)
	}
	// Trigger EOF on old FD -> should reopen new FIFO inode.
	_ = rd.read()
	if rd.f == nil {
		t.Fatal("rd.f became nil instead of reopening replacement FIFO")
	}

	// Now write to FIFO #2 and confirm data flows through the reopened FD with the same buf.
	w2, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("writer could not open replacement FIFO (reader did not reopen): %v", err)
	}
	defer w2.Close()
	frame2 := bytes.Repeat([]byte{5, 6, 7, 8}, 64)
	if _, err := w2.Write(frame2); err != nil {
		t.Fatal(err)
	}
	got2 := rd.read()
	if !bytes.Equal(got2, frame2) {
		t.Fatalf("replacement FIFO read mismatch: got %d bytes", len(got2))
	}
	if &rd.buf[0] != ptr1 {
		t.Fatal("pcmReader allocated a new buffer instead of reusing buf")
	}
}

func TestShoutcastCheckRespectsContextCancel(t *testing.T) {
	enc := newEncoderStarts(t)
	b := New(newTestGuard())
	b.encoderCmd = enc.command("hang-check")
	defer b.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := b.startEncoder(ctx, 192); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("startEncoder err=%v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("startEncoder --check ignored ctx cancel, took %s", elapsed)
	}
}

type failingWriteConn struct {
	net.Conn
	fail   *atomic.Bool
	closed atomic.Bool
}

func (c *failingWriteConn) Write(p []byte) (int, error) {
	if c.fail.Load() {
		return 0, &net.OpError{Op: "write", Net: "udp", Err: syscall.ENETUNREACH}
	}
	return c.Conn.Write(p)
}

func (c *failingWriteConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

func TestLANStreamerRecoversAfterUDPWriteFailure(t *testing.T) {
	ln, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var failWrite atomic.Bool
	var dials atomic.Int32
	realDial, realRetry := dialUDP, lanRetryEvery
	t.Cleanup(func() { dialUDP, lanRetryEvery = realDial, realRetry })
	lanRetryEvery = 20 * time.Millisecond
	dialUDP = func(target *net.UDPAddr) (net.Conn, error) {
		dials.Add(1)
		c, err := realDial(target)
		if err != nil {
			return nil, err
		}
		return &failingWriteConn{Conn: c, fail: &failWrite}, nil
	}

	s, err := NewLANStreamer(LANConfig{Mode: "rtp", Target: ln.LocalAddr().String(), SampleRate: 48000, Channels: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	pcm := bytes.Repeat([]byte{1, 2, 3, 4}, 64)
	if err := s.Push(pcm); err != nil {
		t.Fatalf("initial Push: %v", err)
	}

	// Simulate interface/route loss during Push.
	failWrite.Store(true)
	if err := s.Push(pcm); err == nil {
		t.Fatal("Push succeeded despite ENETUNREACH")
	}
	if s.Connected() {
		t.Fatal("LANStreamer stayed Connected() after ENETUNREACH")
	}
	if !strings.Contains(s.Err(), "network is unreachable") {
		t.Fatalf("LANStreamer.Err() = %q, want write failure", s.Err())
	}

	// Recover network and wait for lanRetryEvery.
	failWrite.Store(false)
	time.Sleep(35 * time.Millisecond)
	if err := s.Push(pcm); err != nil {
		t.Fatalf("recovery Push failed: %v", err)
	}
	if !s.Connected() || s.Err() != "" {
		t.Fatalf("after recovery: connected=%v err=%q", s.Connected(), s.Err())
	}
	if dials.Load() < 2 {
		t.Fatalf("expected reconnect dial, dials=%d", dials.Load())
	}
}
