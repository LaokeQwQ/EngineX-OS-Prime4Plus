package webui

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// dvsSupervisor manages the standalone GPL-3.0 enginex-dvsd timecode decoder
// process (#333). Keeping Mixxx/xwax in a separate process keeps libengine-ui-hook.so
// 100% original EngineX code under LICENSE-EXCEPTION, and uses zero RAM/CPU when
// all four DVS deck selectors are off.
type dvsSupervisor struct {
	mu      sync.Mutex
	want    bool
	running bool
	cancel  context.CancelFunc
	done    chan struct{}
}

func dvsAnyActive(v uiSettings) bool {
	return (v.DVSDeck1 != "" && v.DVSDeck1 != uiDVSDefault) ||
		(v.DVSDeck2 != "" && v.DVSDeck2 != uiDVSDefault) ||
		(v.DVSDeck3 != "" && v.DVSDeck3 != uiDVSDefault) ||
		(v.DVSDeck4 != "" && v.DVSDeck4 != uiDVSDefault)
}

func findDVSDBin() string {
	if p := os.Getenv("ENGINEX_DVSD_BIN"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "enginex-dvsd"))
	}
	candidates = append(candidates,
		"/usr/local/lib/enginex/enginex-dvsd",
		"/data/enginex/bundle/bin/enginex-dvsd",
		"/usr/local/bin/enginex-dvsd",
	)
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}

func (s *Server) syncDVSProcess(v uiSettings) {
	want := dvsAnyActive(v) && boardCapabilities(s.board).DVS
	if !want {
		s.stopDVSProcess()
		return
	}
	bin := findDVSDBin()
	if bin == "" || guardHostCommand(bin) != nil {
		return
	}
	s.dvs.mu.Lock()
	defer s.dvs.mu.Unlock()
	if s.dvs.running {
		s.dvs.want = true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.dvs.want = true
	s.dvs.running = true
	s.dvs.cancel = cancel
	s.dvs.done = done
	go s.runDVSDLoop(ctx, bin, done)
}

func (s *Server) stopDVSProcess() {
	s.dvs.mu.Lock()
	s.dvs.want = false
	cancel := s.dvs.cancel
	done := s.dvs.done
	s.dvs.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (s *Server) runDVSDLoop(ctx context.Context, bin string, done chan struct{}) {
	defer func() {
		s.dvs.mu.Lock()
		s.dvs.running = false
		s.dvs.cancel = nil
		s.dvs.done = nil
		s.dvs.mu.Unlock()
		close(done)
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		args := []string{"--status", dvsStatusPath}
		if sock := os.Getenv("ENGINEX_DVS_SOCK"); sock != "" {
			args = append(args, "--sock", sock)
		}
		cmd := exec.Command(bin, args...)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			log.Printf("stream-sync: enginex-dvsd start failed: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(1 * time.Second):
				continue
			}
		}

		waitCh := make(chan error, 1)
		go func() { waitCh <- cmd.Wait() }()

		select {
		case <-ctx.Done():
			if cmd.Process != nil {
				_ = cmd.Process.Signal(syscall.SIGTERM)
			}
			select {
			case <-waitCh:
			case <-time.After(2 * time.Second):
				if cmd.Process != nil {
					_ = cmd.Process.Kill()
				}
				<-waitCh
			}
			return
		case err := <-waitCh:
			if ctx.Err() != nil {
				return
			}
			log.Printf("stream-sync: enginex-dvsd exited (%v); restarting", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
}
