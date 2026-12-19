package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	dualOSModID            = "dual-os-switch"
	defaultDualOSHelperURL = "http://127.0.0.1:17847"
	defaultRKBSwitchBin    = "/usr/local/bin/enginex-rkb-switch"
	defaultRKBActiveFile   = "/run/enginex/rkb-active"
	rkbSwitchActionTimeout = 45 * time.Second
)

// rkbSwitchStatus is the status contract bridged from the optional dual-os-switch Mod
// to the authenticated Web Console (:8080/api/rkb-switch). When the Mod is disabled
// and no alternate runtime is active, modEnabled/installed/active are all false and the
// Web Console row stays hidden.
type rkbSwitchStatus struct {
	ModEnabled        bool   `json:"modEnabled"`
	Installed         bool   `json:"installed"`
	Active            bool   `json:"active"`
	Target            string `json:"target"`
	Name              string `json:"name"`
	BootMode          string `json:"bootMode"`
	BootPromptPending bool   `json:"bootPromptPending,omitempty"`
	BootAutoPending   bool   `json:"bootAutoPending,omitempty"`
	ValidationError   string `json:"validationError,omitempty"`
	LastError         string `json:"lastError,omitempty"`
}

func defaultRKBSwitchStatus(modEnabled bool) rkbSwitchStatus {
	return rkbSwitchStatus{
		ModEnabled: modEnabled,
		Installed:  false,
		Active:     false,
		Target:     "rkb",
		Name:       "RKB System",
		BootMode:   "enginex",
	}
}

func normalizeRKBSwitchStatus(st rkbSwitchStatus) rkbSwitchStatus {
	switch st.Target {
	case "cdj3000", "xdj-az", "xdj-rx3", "primebox", "rkb":
	default:
		st.Target = "rkb"
	}
	switch st.BootMode {
	case "enginex", "ask", "runtime":
	default:
		st.BootMode = "enginex"
	}
	st.Name = strings.TrimSpace(st.Name)
	if runes := []rune(st.Name); len(runes) > 48 {
		st.Name = string(runes[:48])
	}
	if st.Name == "" {
		switch st.Target {
		case "cdj3000":
			st.Name = "CDJ-3000"
		case "xdj-az":
			st.Name = "XDJ-AZ"
		case "xdj-rx3":
			st.Name = "XDJ-RX3"
		case "primebox":
			st.Name = "PrimeBox"
		default:
			st.Name = "RKB System"
		}
	}
	if !st.Installed && !st.Active {
		st.Target = "rkb"
		st.Name = "RKB System"
	}
	return st
}

// rkbActive reports whether /run/enginex/rkb-active (regular non-symlink file) is present,
// so WebUI settings edits never restart engine.service on top of an active alternate OS.
func (s *Server) rkbActive() bool {
	p := s.rkbActiveFile
	if p == "" {
		p = defaultRKBActiveFile
	}
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

func (s *Server) dualOSModEnabled() bool {
	if s.rkbModEnabledFn != nil {
		return s.rkbModEnabledFn()
	}
	list, err := s.modsManager().Discover()
	if err != nil {
		return false
	}
	for _, m := range list {
		if m.ID == dualOSModID {
			return m.Enabled && m.Valid && !m.Quarantined
		}
	}
	return false
}

func (s *Server) dualOSHelperBaseURL() string {
	if s.rkbHelperURL != "" {
		return strings.TrimRight(s.rkbHelperURL, "/")
	}
	return defaultDualOSHelperURL
}

func (s *Server) runRKBSwitch(ctx context.Context, arg string) ([]byte, error) {
	if s.rkbSwitchRunner != nil {
		return s.rkbSwitchRunner(ctx, arg)
	}
	bin := s.rkbSwitchBin
	if bin == "" {
		bin = defaultRKBSwitchBin
	}
	cmd := exec.CommandContext(ctx, bin, arg)
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}

func (s *Server) callDualOSHelper(ctx context.Context, method, path string, payload []byte) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.dualOSHelperBaseURL()+path, body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: rkbSwitchActionTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

func (s *Server) queryDualOSStatus(ctx context.Context, modEnabled bool) rkbSwitchStatus {
	activeFile := s.rkbActive()
	if !modEnabled && !activeFile {
		return defaultRKBSwitchStatus(false)
	}
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	code, data, err := s.callDualOSHelper(tctx, http.MethodGet, "/status", nil)
	if err == nil && code == http.StatusOK {
		var st rkbSwitchStatus
		if json.Unmarshal(data, &st) == nil {
			st.ModEnabled = modEnabled
			if activeFile {
				st.Active = true
			}
			return normalizeRKBSwitchStatus(st)
		}
	}
	// Emergency recovery fallback: if an alternate runtime is active even while the Mod
	// helper is offline or disabled, keep Return to Engine OS reachable via CLI status/stop.
	if activeFile {
		st := defaultRKBSwitchStatus(modEnabled)
		st.Active = true
		if out, cerr := s.runRKBSwitch(tctx, "status"); cerr == nil {
			var cliSt rkbSwitchStatus
			if json.Unmarshal(out, &cliSt) == nil {
				st.Installed = cliSt.Installed
				st.Target = cliSt.Target
				st.Name = cliSt.Name
			}
		}
		return normalizeRKBSwitchStatus(st)
	}
	st := defaultRKBSwitchStatus(modEnabled)
	st.ValidationError = "Dual OS helper offline"
	return st
}

// handleRKBSwitch serves GET/POST /api/rkb-switch behind full Web Console authentication
// and same-origin checks. Inert and hidden unless the dual-os-switch Mod is enabled or an
// alternate OS session is currently active.
func (s *Server) handleRKBSwitch(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		modEnabled := s.dualOSModEnabled()
		respond(w, s.queryDualOSStatus(r.Context(), modEnabled))
	case http.MethodPost:
		var req struct {
			Action   string `json:"action"`
			BootMode string `json:"bootMode,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
			return
		}
		var trailing struct{}
		if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
			fail(w, http.StatusBadRequest, errors.New("invalid JSON request"))
			return
		}
		action := strings.TrimSpace(req.Action)
		switch action {
		case "start", "stop", "dismiss_boot_prompt":
			if req.BootMode != "" {
				fail(w, http.StatusBadRequest, errors.New("bootMode is only valid for set_boot_mode"))
				return
			}
		case "set_boot_mode":
			req.BootMode = strings.TrimSpace(req.BootMode)
			switch req.BootMode {
			case "enginex", "ask", "runtime":
			default:
				fail(w, http.StatusBadRequest, errors.New("invalid bootMode: must be enginex, ask, or runtime"))
				return
			}
		default:
			fail(w, http.StatusBadRequest, errors.New("invalid action: must be start, stop, set_boot_mode, or dismiss_boot_prompt"))
			return
		}

		s.rkbSwitchMu.Lock()
		defer s.rkbSwitchMu.Unlock()

		modEnabled := s.dualOSModEnabled()
		activeFile := s.rkbActive()
		if action != "stop" && !modEnabled {
			fail(w, http.StatusConflict, errors.New("dual-os-switch mod is not enabled"))
			return
		}
		if action == "stop" && !modEnabled && !activeFile {
			respond(w, defaultRKBSwitchStatus(false))
			return
		}

		payload, _ := json.Marshal(req)
		// Detach from request context for start/stop so stopping engine.service cannot abort
		// the transition mid-flight.
		actCtx := r.Context()
		var cancel context.CancelFunc
		if action == "start" || action == "stop" {
			actCtx, cancel = context.WithTimeout(context.Background(), rkbSwitchActionTimeout)
		} else {
			actCtx, cancel = context.WithTimeout(actCtx, 5*time.Second)
		}
		defer cancel()

		code, data, err := s.callDualOSHelper(actCtx, http.MethodPost, "/action", payload)
		if err == nil {
			if code == http.StatusOK {
				var st rkbSwitchStatus
				if json.Unmarshal(data, &st) == nil {
					st.ModEnabled = modEnabled
					respond(w, normalizeRKBSwitchStatus(st))
					return
				}
			}
			var errObj struct {
				Error string `json:"error"`
			}
			msg := strings.TrimSpace(string(data))
			if json.Unmarshal(data, &errObj) == nil && strings.TrimSpace(errObj.Error) != "" {
				msg = strings.TrimSpace(errObj.Error)
			}
			if msg == "" {
				msg = fmt.Sprintf("dual-os-switch helper returned HTTP %d", code)
			}
			httpCode := http.StatusInternalServerError
			if code == http.StatusBadRequest {
				httpCode = http.StatusConflict
			}
			fail(w, httpCode, errors.New(msg))
			return
		}

		// Emergency stop fallback: even if the Mod helper is unreachable while an alternate
		// runtime is active, stopping must still restore Engine OS.
		if action == "stop" && activeFile {
			if out, cerr := s.runRKBSwitch(actCtx, "stop"); cerr != nil {
				msg := strings.TrimSpace(string(out))
				if msg == "" {
					msg = cerr.Error()
				}
				fail(w, http.StatusInternalServerError, fmt.Errorf("return to Engine OS failed: %s", msg))
				return
			}
			respond(w, s.queryDualOSStatus(context.Background(), modEnabled))
			return
		}

		fail(w, http.StatusBadGateway, errors.New("dual-os-switch helper is not running"))
	default:
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}
