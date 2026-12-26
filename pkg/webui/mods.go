package webui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/mods"
)

const (
	modMaxCompressedBytes = 16 << 20
	modMaxUnpackedBytes   = 64 << 20
	modMaxArchiveEntries  = 512
	modFreeReserveBytes   = 32 << 20
)

var (
	modsFreeSpace = freeSpace
	modsReserve   = int64(modFreeReserveBytes)
)

type modItemResponse struct {
	Category    string `json:"category,omitempty"`
	Official    bool   `json:"official,omitempty"`
	Installed   bool   `json:"installed"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Author      string `json:"author"`
	Description string `json:"description"`
	Drive       string `json:"drive"`
	Enabled     bool   `json:"enabled"`
	Valid       bool   `json:"valid"`
	Error       string `json:"error"`
	QMLCount    int    `json:"qmlCount"`
	// Quarantined: the Mod is switched on but not loaded. Set by itself, never by the DJ: an overlay file of
	// the Mod could not be copied, a crash loop put every Mod in quarantine, or the Mod does not fit this
	// firmware. It stays (across restarts and updates) until the Mod is switched off and on again or the
	// quarantine is reset, so the console shows it (clean-state lane, 2026-12-19).
	Quarantined bool `json:"quarantined,omitempty"`
	// HiddenBy: the running Mods that change the same screen and are the ones to be seen there.
	HiddenBy []string `json:"hiddenBy,omitempty"`
	// Carried: its screens were made of an older version and are fitted to this one (pkg/mods, carry.go).
	Carried *mods.Carried `json:"carried,omitempty"`
	// HeadphoneSound: the Mod asks to play into the headphones (#534); Sound is the DJ's switch and level for it.
	HeadphoneSound bool           `json:"headphoneSound,omitempty"`
	Sound          *mods.ModSound `json:"sound,omitempty"`
	SoundWaits     bool           `json:"soundWaits,omitempty"` // allowed, but four others play already
}

type modsListResponse struct {
	Community           []communityMod    `json:"community,omitempty"`
	Mods                []modItemResponse `json:"mods"`
	SafeModeQuarantined bool              `json:"safeModeQuarantined"`
	// Headphones: whether a Mod can play into them here: "yes", "none" (a player), "off" (the running Engine's hook does not do it).
	// Only said when a Mod asks for it.
	Headphones string `json:"headphones,omitempty"`
}

type modPostRequest struct {
	ID      string `json:"id,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
	Action  string `json:"action,omitempty"`
	On      *bool  `json:"on,omitempty"`    // action "sound"
	Level   int    `json:"level,omitempty"` // 1 to 10; 0 leaves it
}

// modHeadphones is Headphones of the list.
func modHeadphones(mgr *mods.Manager) string {
	switch {
	case !mgr.HasHeadphones():
		return "none"
	case slices.Contains(runningFeaturesOff(), "mod-sound"):
		return "off"
	}
	return "yes"
}

func (s *Server) modsManager() *mods.Manager {
	return mods.NewManager(s.mediaRoot(), s.uiDir())
}

// modsResume re-runs the start script of every enabled mod after a reboot.
func (s *Server) modsResume() { s.modsManager().StartEnabled() }

// modsSwitchedOff reports whether engine-ui-guard switched the DJ's Mods off and EngineX is up without them (#514). It waits
// for the main view of this start (boot-ready), so the notice never lands behind the boot picture, and it is silent in safe
// mode, where the stock interface runs, and when no Mod was on.
func (s *Server) modsSwitchedOff() bool {
	dir := s.uiDir()
	if _, err := os.Stat(filepath.Join(dir, "mods-quarantined")); err != nil || bootMarker(dir, "safe-mode") {
		return false
	}
	token, err := currentBootToken(dir)
	if err != nil {
		return false
	}
	ready, err := readBootState(dir, "boot-ready", 129)
	return err == nil && strings.TrimSuffix(string(ready), "\n") == token && s.modsManager().AnyModEnabled()
}

func (s *Server) activePackDir() string {
	active := filepath.Join(s.uiDir(), "active")
	if st, err := os.Stat(active); err == nil && st.IsDir() {
		return active
	}
	return ""
}

// handleMods handles GET and POST requests for /v1/enginex/mods.
func (s *Server) handleMods(w http.ResponseWriter, r *http.Request) {
	mgr := s.modsManager()
	switch r.Method {
	case http.MethodGet:
		discovered, err := mgr.Discover()
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		res := modsListResponse{
			Community:           communityCatalog,
			Mods:                make([]modItemResponse, 0, len(discovered)),
			SafeModeQuarantined: mgr.IsSafeModeQuarantined(),
		}
		res.Mods = append(res.Mods, modItemResponse{ID: "tailscale-remote", Name: "Tailscale / Headscale Remote Access", Version: tailscaleVersion, Author: "EngineX Official", Category: "network", Official: true, Drive: "system", Valid: true, Installed: s.tailscaleInstalled(), Enabled: s.loadTailscaleConfig().Enabled})
		for _, m := range discovered {
			if m.ID == "tailscale-remote" {
				continue
			}
			res.Mods = append(res.Mods, modItemResponse{
				Category: m.Category, Official: m.Official, Installed: true,
				ID:          m.ID,
				Name:        m.Name,
				Version:     m.Version,
				Author:      m.Author,
				Description: m.Description,
				Drive:       m.Drive,
				Enabled:     m.Enabled,
				Valid:       m.Valid,
				Error:       m.Error,
				QMLCount:    m.QMLCount,
				Quarantined: m.Quarantined,
				HiddenBy:    m.HiddenBy,
				Carried:     m.Carried,

				HeadphoneSound: m.HeadphoneSound,
				Sound:          m.Sound,
				SoundWaits:     m.SoundWaits,
			})
			if m.HeadphoneSound && res.Headphones == "" {
				res.Headphones = modHeadphones(mgr)
			}
		}
		respond(w, res)

	case http.MethodPost:
		var req modPostRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid JSON"))
			return
		}
		if req.Action == "quarantine_reset" {
			if err := mgr.ResetQuarantine(); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			if err := mgr.ApplyActiveOverlay(s.activePackDir()); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			respond(w, map[string]any{"ok": true, "safeModeQuarantined": false})
			return
		}
		if req.ID == "tailscale-remote" {
			tailscaleMu.Lock()
			defer tailscaleMu.Unlock()
			cfg := s.loadTailscaleConfig()
			if req.Action == "uninstall" {
				cfg.Enabled = false
				if err := s.saveTailscaleConfig(cfg); err != nil {
					fail(w, 500, err)
					return
				}
				s.tailscaleStop(r.Context())
				for _, path := range []string{s.tailscaleCLI(), s.tailscaleBin()} {
					if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
						fail(w, 500, err)
						return
					}
				}
			} else {
				if req.Action != "" && req.Action != "install" {
					fail(w, 400, errors.New("invalid action"))
					return
				}
				if req.Action == "install" || (req.Enabled != nil && *req.Enabled && !s.tailscaleInstalled()) {
					if err := s.tailscaleInstall(r.Context()); err != nil {
						fail(w, 500, err)
						return
					}
				}
				if req.Enabled != nil {
					cfg.Enabled = *req.Enabled
					if cfg.Enabled {
						if err := s.tailscaleStart(r.Context()); err != nil {
							fail(w, 500, err)
							return
						}
					} else {
						s.tailscaleStop(r.Context())
					}
					if err := s.saveTailscaleConfig(cfg); err != nil {
						fail(w, 500, err)
						return
					}
				} else if req.Action == "" {
					fail(w, 400, errors.New("missing action or enabled"))
					return
				}
			}
			respond(w, map[string]any{"ok": true})
			return
		}
		if req.Action == "uninstall" && req.ID != "" {
			if err := mgr.UninstallMod(req.ID); err != nil {
				fail(w, 400, err)
				return
			}
			if err := mgr.ApplyActiveOverlay(s.activePackDir()); err != nil {
				fail(w, 500, err)
				return
			}
			s.notifyModsChange()
			respond(w, map[string]any{"ok": true})
			return
		}
		if req.Action == "sound" && req.ID != "" {
			if err := mgr.SetModSound(req.ID, req.On, req.Level); err != nil {
				fail(w, http.StatusBadRequest, err)
				return
			}
			respond(w, map[string]any{"ok": true})
			return
		}
		if req.ID != "" && req.Enabled != nil {
			if err := mgr.SetModEnabled(req.ID, *req.Enabled); err != nil {
				fail(w, http.StatusBadRequest, err)
				return
			}
			if err := mgr.ApplyActiveOverlay(s.activePackDir()); err != nil {
				fail(w, http.StatusInternalServerError, err)
				return
			}
			s.notifyModsChange()
			respond(w, map[string]any{"ok": true})
			return
		}
		fail(w, http.StatusBadRequest, errors.New("missing mod id/enabled or action"))

	default:
		fail(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func validateModArchiveLimits(compressed []byte) (int64, error) {
	if len(compressed) > modMaxCompressedBytes {
		return 0, errors.New("archive exceeds 16 MiB")
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: modMaxUnpackedBytes + 1}
	tr := tar.NewReader(limited)
	var entries int
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		entries++
		if entries > modMaxArchiveEntries {
			return 0, fmt.Errorf("archive exceeds %d entries", modMaxArchiveEntries)
		}
		if h.Size < 0 || h.Size > modMaxUnpackedBytes-total {
			return 0, errors.New("archive contents exceed unpacked size limit")
		}
		total += h.Size
	}
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return 0, err
	}
	if limited.N == 0 {
		return 0, errors.New("archive expands beyond unpacked size limit")
	}
	return total, nil
}

func (s *Server) checkModsFreeSpace(need int64) error {
	if modsFreeSpace == nil {
		return nil
	}
	root := filepath.Join(filepath.Dir(s.uiDir()), "mods")
	probe := root
	if _, err := os.Stat(probe); err != nil {
		probe = filepath.Dir(root)
		if _, err := os.Stat(probe); err != nil {
			probe = s.uiDir()
		}
	}
	free, _, readOnly, err := modsFreeSpace(probe)
	if err != nil {
		return nil
	}
	if readOnly || free < modsReserve+need {
		return errors.New("insufficient free space to install mod")
	}
	return nil
}

func (s *Server) handleModsUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, (16<<20)+(1<<20))
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		fail(w, 400, err)
		return
	}
	var input io.Reader = r.Body
	switch mediaType {
	case "multipart/form-data":
		file, _, err := r.FormFile("file")
		if err != nil {
			fail(w, 400, err)
			return
		}
		defer file.Close()
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		input = file
	case "application/gzip", "application/x-gzip", "application/octet-stream":
	default:
		fail(w, 415, errors.New("unsupported content type"))
		return
	}
	compressed, err := io.ReadAll(io.LimitReader(input, modMaxCompressedBytes+1))
	if err != nil {
		fail(w, 400, err)
		return
	}
	unpackedBytes, err := validateModArchiveLimits(compressed)
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.checkModsFreeSpace(unpackedBytes); err != nil {
		fail(w, http.StatusInsufficientStorage, err)
		return
	}
	mgr := s.modsManager()
	mod, err := mgr.InstallArchive(bytes.NewReader(compressed))
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := mgr.ApplyActiveOverlay(s.activePackDir()); err != nil {
		fail(w, 500, err)
		return
	}
	respond(w, mod)
}
