package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	customThemeFilename          = "custom-theme.json"
	bootSplashMetaFilename       = "boot-splash.json"
	bootSplashMaxBytes           = 12 << 20 // 12 MiB
	wallpaperMaxBytes            = 8 << 20  // 8 MiB
	themeUploadMultipartOverhead = 256 << 10
	themeJSONMaxBytes            = 64 << 10
	defaultWallpaperOpacity      = 45
	maxWallpaperOpacity          = 90
)

var (
	themeColorHexRE = regexp.MustCompile(`^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

	bootSplashExts = []string{"gif", "webp", "png", "jpg"}
	wallpaperExts  = []string{"png", "jpg", "webp"}

	extToMIME = map[string]string{
		"gif":  "image/gif",
		"webp": "image/webp",
		"png":  "image/png",
		"jpg":  "image/jpeg",
	}

	// allowedThemeColorKeys is the verified allowlist of writable EngineOS.UI.Style 1.0 tokens.
	allowedThemeColorKeys = map[string]bool{
		"base01Color":                  true,
		"opaqueBase01Color":            true,
		"surface01Color":               true,
		"surface02Color":               true,
		"surface03Color":               true,
		"surface04Color":               true,
		"font01Color":                  true,
		"font02Color":                  true,
		"fontStaticBrightColor":        true,
		"icon01Color":                  true,
		"icon02Color":                  true,
		"icon03Color":                  true,
		"active01Color":                true,
		"active02Color":                true,
		"active03Color":                true,
		"focus01Color":                 true,
		"focus02Color":                 true,
		"loopActiveColor":              true,
		"loopInactiveColor":            true,
		"stemsEnabledColor":            true,
		"gridlinesColor":               true,
		"keyboardAlphanumericColor":    true,
		"keyboardNonAlphanumericColor": true,
		"screenSaverBackgroundColor":   true,
		"deckBlueColor":                true,
		"deckCyanColor":                true,
		"deckGreenColor":               true,
		"deckLimeColor":                true,
		"deckOrangeColor":              true,
		"deckPurpleColor":              true,
		"deckRedColor":                 true,
		"deckYellowColor":              true,
	}
)

type themePreset struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Swatches []string          `json:"swatches"`
	Colors   map[string]string `json:"colors,omitempty"`
}

type bootAnimPreset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type customThemeFile struct {
	Name             string            `json:"name"`
	Colors           map[string]string `json:"colors"`
	WallpaperFile    string            `json:"wallpaperFile"`
	WallpaperOpacity int               `json:"wallpaperOpacity"`
}

type bootSplashManifest struct {
	File string `json:"file"`
	MIME string `json:"mime"`
	Rev  int64  `json:"rev"`
}

type themeAssetStatus struct {
	Present bool   `json:"present"`
	File    string `json:"file"`
	MIME    string `json:"mime"`
	Size    int64  `json:"size"`
	URL     string `json:"url"`
}

type wallpaperStatus struct {
	Present bool   `json:"present"`
	File    string `json:"file"`
	MIME    string `json:"mime"`
	Size    int64  `json:"size"`
	Opacity int    `json:"opacity"`
	URL     string `json:"url"`
}

type themeStatusResponse struct {
	UiTheme        string           `json:"uiTheme"`
	BootAnim       string           `json:"bootAnim"`
	StageLinqRelay bool             `json:"stageLinqRelay"`
	ThemeRev       int64            `json:"themeRev"`
	BootPreviewSeq int64            `json:"bootPreviewSeq"`
	Presets        []themePreset    `json:"presets"`
	BootPresets    []bootAnimPreset `json:"bootPresets"`
	CustomTheme    customThemeFile  `json:"customTheme"`
	BootSplash     themeAssetStatus `json:"bootSplash"`
	Wallpaper      wallpaperStatus  `json:"wallpaper"`
}

func builtinThemePresets() []themePreset {
	return []themePreset{
		{
			ID:       "stock",
			Name:     "Denon Stock",
			Swatches: []string{"#141414", "#1f1f1f", "#00c853", "#29b6f6"},
		},
		{
			ID:       "club-oled",
			Name:     "Club OLED",
			Swatches: []string{"#050608", "#0d1015", "#ffb300", "#ff8f00"},
			Colors: map[string]string{
				"base01Color":                  "#050608",
				"opaqueBase01Color":            "#050608",
				"surface01Color":               "#0d1015",
				"surface02Color":               "#12161d",
				"surface03Color":               "#171c24",
				"surface04Color":               "#1d222b",
				"font01Color":                  "#f5f7fa",
				"font02Color":                  "#a8b0bd",
				"fontStaticBrightColor":        "#ffffff",
				"icon01Color":                  "#f5f7fa",
				"icon02Color":                  "#9aa3b2",
				"icon03Color":                  "#6c7585",
				"active01Color":                "#ffb300",
				"active02Color":                "#ff8f00",
				"active03Color":                "#ffd54f",
				"focus01Color":                 "#ffb300",
				"focus02Color":                 "#ff8f00",
				"loopActiveColor":              "#ffb300",
				"loopInactiveColor":            "#5c4714",
				"stemsEnabledColor":            "#ff8f00",
				"gridlinesColor":               "#282f3b",
				"keyboardAlphanumericColor":    "#171c24",
				"keyboardNonAlphanumericColor": "#0d1015",
				"screenSaverBackgroundColor":   "#000000",
			},
		},
		{
			ID:       "cyber-neon",
			Name:     "Cyber Neon",
			Swatches: []string{"#080a14", "#11162a", "#00e5ff", "#ff2a85"},
			Colors: map[string]string{
				"base01Color":                  "#080a14",
				"opaqueBase01Color":            "#080a14",
				"surface01Color":               "#11162a",
				"surface02Color":               "#161c36",
				"surface03Color":               "#1b2340",
				"surface04Color":               "#20294a",
				"font01Color":                  "#eef6ff",
				"font02Color":                  "#8fa8d6",
				"fontStaticBrightColor":        "#ffffff",
				"icon01Color":                  "#00e5ff",
				"icon02Color":                  "#8fa8d6",
				"icon03Color":                  "#5c6f9c",
				"active01Color":                "#00e5ff",
				"active02Color":                "#00b8d4",
				"active03Color":                "#84ffff",
				"focus01Color":                 "#ff2a85",
				"focus02Color":                 "#d81b60",
				"loopActiveColor":              "#00e5ff",
				"loopInactiveColor":            "#1a4654",
				"stemsEnabledColor":            "#ff2a85",
				"gridlinesColor":               "#253059",
				"keyboardAlphanumericColor":    "#161c36",
				"keyboardNonAlphanumericColor": "#0f1326",
				"screenSaverBackgroundColor":   "#05070d",
			},
		},
		{
			ID:       "pioneer-pro",
			Name:     "Club Pro Blue",
			Swatches: []string{"#121417", "#1b1f26", "#1e90ff", "#ff6b00"},
			Colors: map[string]string{
				"base01Color":                  "#121417",
				"opaqueBase01Color":            "#121417",
				"surface01Color":               "#1b1f26",
				"surface02Color":               "#21262e",
				"surface03Color":               "#262c36",
				"surface04Color":               "#2c333d",
				"font01Color":                  "#f2f5f9",
				"font02Color":                  "#9ea8b8",
				"fontStaticBrightColor":        "#ffffff",
				"icon01Color":                  "#f2f5f9",
				"icon02Color":                  "#9ea8b8",
				"icon03Color":                  "#687385",
				"active01Color":                "#1e90ff",
				"active02Color":                "#1565c0",
				"active03Color":                "#64b5f6",
				"focus01Color":                 "#ff6b00",
				"focus02Color":                 "#e65100",
				"loopActiveColor":              "#ff6b00",
				"loopInactiveColor":            "#613414",
				"stemsEnabledColor":            "#1e90ff",
				"gridlinesColor":               "#313947",
				"keyboardAlphanumericColor":    "#21262e",
				"keyboardNonAlphanumericColor": "#181c22",
				"screenSaverBackgroundColor":   "#0c0e11",
			},
		},
		{
			ID:       "emerald-pulse",
			Name:     "Emerald Pulse",
			Swatches: []string{"#07110d", "#0f1f19", "#00e676", "#1de9b6"},
			Colors: map[string]string{
				"base01Color":                  "#07110d",
				"opaqueBase01Color":            "#07110d",
				"surface01Color":               "#0f1f19",
				"surface02Color":               "#142820",
				"surface03Color":               "#183027",
				"surface04Color":               "#1c382d",
				"font01Color":                  "#effaf4",
				"font02Color":                  "#8eb8a4",
				"fontStaticBrightColor":        "#ffffff",
				"icon01Color":                  "#00e676",
				"icon02Color":                  "#8eb8a4",
				"icon03Color":                  "#527d69",
				"active01Color":                "#00e676",
				"active02Color":                "#00c853",
				"active03Color":                "#69f0ae",
				"focus01Color":                 "#00e676",
				"focus02Color":                 "#1de9b6",
				"loopActiveColor":              "#00e676",
				"loopInactiveColor":            "#154a30",
				"stemsEnabledColor":            "#1de9b6",
				"gridlinesColor":               "#1f4033",
				"keyboardAlphanumericColor":    "#142820",
				"keyboardNonAlphanumericColor": "#0d1c16",
				"screenSaverBackgroundColor":   "#040a08",
			},
		},
		{
			ID:       "crimson-booth",
			Name:     "Crimson Booth",
			Swatches: []string{"#11090c", "#1d1015", "#ff3b5c", "#ff9100"},
			Colors: map[string]string{
				"base01Color":                  "#11090c",
				"opaqueBase01Color":            "#11090c",
				"surface01Color":               "#1d1015",
				"surface02Color":               "#24141a",
				"surface03Color":               "#2a181f",
				"surface04Color":               "#301b23",
				"font01Color":                  "#fcf2f4",
				"font02Color":                  "#bfa0a9",
				"fontStaticBrightColor":        "#ffffff",
				"icon01Color":                  "#ff3b5c",
				"icon02Color":                  "#bfa0a9",
				"icon03Color":                  "#825e69",
				"active01Color":                "#ff3b5c",
				"active02Color":                "#d81b60",
				"active03Color":                "#ff80ab",
				"focus01Color":                 "#ff9100",
				"focus02Color":                 "#ff6d00",
				"loopActiveColor":              "#ff9100",
				"loopInactiveColor":            "#5e3410",
				"stemsEnabledColor":            "#ff3b5c",
				"gridlinesColor":               "#3d222c",
				"keyboardAlphanumericColor":    "#24141a",
				"keyboardNonAlphanumericColor": "#190d11",
				"screenSaverBackgroundColor":   "#0a0507",
			},
		},
		{
			ID:       "custom",
			Name:     "Custom Studio",
			Swatches: []string{"#0b0f17", "#161d2b", "#2ee59d", "#ff6b35"},
		},
	}
}

func builtinBootAnimPresets() []bootAnimPreset {
	return []bootAnimPreset{
		{ID: "stock", Name: "Denon Stock"},
		{ID: "cyber", Name: "Cyber Pulse"},
		{ID: "vinyl", Name: "Vinyl Spin"},
		{ID: "minimal", Name: "Minimal Dark"},
		{ID: "custom", Name: "Custom Upload"},
	}
}

// RegisterThemeRoutes registers the UI Skin / Boot Animation / Wallpaper API
// under /api/theme* (authenticated console) and /v1/enginex/theme* (both s.mux and s.tidal.mux).
func (s *Server) RegisterThemeRoutes() {
	if s == nil {
		return
	}
	routes := []struct {
		method, suffix string
		handler        http.HandlerFunc
	}{
		{http.MethodGet, "", s.handleThemeGet},
		{http.MethodPost, "", s.handleThemePost},
		{http.MethodGet, "/boot-splash", s.handleBootSplashGet},
		{http.MethodPost, "/boot-splash", s.handleBootSplashPost},
		{http.MethodDelete, "/boot-splash", s.handleBootSplashDelete},
		{http.MethodGet, "/wallpaper", s.handleWallpaperGet},
		{http.MethodPost, "/wallpaper", s.handleWallpaperPost},
		{http.MethodDelete, "/wallpaper", s.handleWallpaperDelete},
		{http.MethodPost, "/preview-boot", s.handleBootPreviewPost},
	}
	for _, rt := range routes {
		safeRegisterRoute(s.mux, rt.method+" /api/theme"+rt.suffix, rt.handler)
		safeRegisterRoute(s.mux, rt.method+" /v1/enginex/theme"+rt.suffix, rt.handler)
		if s.tidal != nil && s.tidal.mux != nil {
			safeRegisterRoute(s.tidal.mux, rt.method+" /v1/enginex/theme"+rt.suffix, rt.handler)
		}
	}
}

func (s *Server) requireThemeLocalGuard(w http.ResponseWriter, r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/v1/") && !isLoopbackRequest(r) {
		fail(w, http.StatusForbidden, errors.New("the streaming gateway is local to the deck"))
		return false
	}
	return true
}

func validateThemeColors(colors map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(colors))
	for k, v := range colors {
		if !allowedThemeColorKeys[k] {
			return nil, fmt.Errorf("unsupported theme color token: %s", k)
		}
		trimmed := strings.TrimSpace(v)
		if !themeColorHexRE.MatchString(trimmed) {
			return nil, fmt.Errorf("invalid hex color for %s: %q", k, v)
		}
		out[k] = strings.ToLower(trimmed)
	}
	return out, nil
}

func detectImageFormat(data []byte, allowGIF bool) (ext, mimeType string, ok bool) {
	if allowGIF && len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "gif", "image/gif", true
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "webp", "image/webp", true
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "png", "image/png", true
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "jpg", "image/jpeg", true
	}
	return "", "", false
}

func readUploadedImage(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, int, error) {
	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType := ""
	if ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err == nil {
			mediaType = mt
		}
	}
	if mediaType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, maxBytes+themeUploadMultipartOverhead)
		if err := r.ParseMultipartForm(min(maxBytes, 4<<20)); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, http.StatusRequestEntityTooLarge, errors.New("uploaded file exceeds size limit")
			}
			return nil, http.StatusBadRequest, errors.New("invalid multipart upload")
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			return nil, http.StatusBadRequest, errors.New("multipart field \"file\" is required")
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return nil, http.StatusRequestEntityTooLarge, errors.New("uploaded file exceeds size limit")
			}
			return nil, http.StatusBadRequest, errors.New("could not read uploaded file")
		}
		if int64(len(data)) > maxBytes {
			return nil, http.StatusRequestEntityTooLarge, errors.New("uploaded file exceeds size limit")
		}
		if len(data) == 0 {
			return nil, http.StatusBadRequest, errors.New("uploaded file is empty")
		}
		return data, 0, nil
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, errors.New("uploaded file exceeds size limit")
		}
		return nil, http.StatusBadRequest, errors.New("could not read request body")
	}
	if int64(len(data)) > maxBytes {
		return nil, http.StatusRequestEntityTooLarge, errors.New("uploaded file exceeds size limit")
	}
	if len(data) == 0 {
		return nil, http.StatusBadRequest, errors.New("uploaded file is empty")
	}
	return data, 0, nil
}

func regularFileSize(path string) (int64, bool) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return 0, false
	}
	return st.Size(), true
}

func isAllowedAssetFilename(prefix, name string, exts []string) (string, bool) {
	for _, ext := range exts {
		if name == prefix+"."+ext {
			return ext, true
		}
	}
	return "", false
}

// loadCustomThemeLocked must be called with s.themeMu held.
func (s *Server) loadCustomThemeLocked() customThemeFile {
	ct := customThemeFile{
		Name:             "Custom",
		Colors:           map[string]string{},
		WallpaperOpacity: defaultWallpaperOpacity,
	}
	dir := s.uiDir()
	b, err := os.ReadFile(filepath.Join(dir, customThemeFilename))
	if err == nil {
		var raw struct {
			Name             string            `json:"name"`
			Colors           map[string]string `json:"colors"`
			WallpaperFile    string            `json:"wallpaperFile"`
			WallpaperOpacity *int              `json:"wallpaperOpacity"`
		}
		if json.Unmarshal(b, &raw) == nil {
			if name := strings.TrimSpace(raw.Name); name != "" {
				ct.Name = name
			}
			for k, v := range raw.Colors {
				trimmed := strings.TrimSpace(v)
				if allowedThemeColorKeys[k] && themeColorHexRE.MatchString(trimmed) {
					ct.Colors[k] = strings.ToLower(trimmed)
				}
			}
			if raw.WallpaperOpacity != nil {
				ct.WallpaperOpacity = min(max(*raw.WallpaperOpacity, 0), maxWallpaperOpacity)
			}
			if _, ok := isAllowedAssetFilename("wallpaper", raw.WallpaperFile, wallpaperExts); ok {
				if _, ok := regularFileSize(filepath.Join(dir, raw.WallpaperFile)); ok {
					ct.WallpaperFile = raw.WallpaperFile
				}
			}
		}
	}
	if ct.WallpaperFile == "" {
		if file, _, _, ok := s.findAssetLocked("wallpaper", wallpaperExts, ""); ok {
			ct.WallpaperFile = file
		}
	}
	return ct
}

// saveCustomThemeLocked must be called with s.themeMu held.
func (s *Server) saveCustomThemeLocked(ct customThemeFile) error {
	if strings.TrimSpace(ct.Name) == "" {
		ct.Name = "Custom"
	}
	if ct.Colors == nil {
		ct.Colors = map[string]string{}
	}
	ct.WallpaperOpacity = min(max(ct.WallpaperOpacity, 0), maxWallpaperOpacity)
	dir := s.uiDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(ct, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeAtomicTemp(dir, ".custom-theme-*", filepath.Join(dir, customThemeFilename), data, 0o644)
}

// findAssetLocked resolves an allowlisted asset file in s.uiDir() without following symlinks.
// Caller must hold s.themeMu.
func (s *Server) findAssetLocked(prefix string, exts []string, preferredFile string) (file, mimeType string, size int64, ok bool) {
	dir := s.uiDir()
	if preferredFile != "" {
		if ext, valid := isAllowedAssetFilename(prefix, preferredFile, exts); valid {
			if sz, exists := regularFileSize(filepath.Join(dir, preferredFile)); exists {
				return preferredFile, extToMIME[ext], sz, true
			}
		}
	}
	for _, ext := range exts {
		name := prefix + "." + ext
		if sz, exists := regularFileSize(filepath.Join(dir, name)); exists {
			return name, extToMIME[ext], sz, true
		}
	}
	return "", "", 0, false
}

// findBootSplashLocked locates the active boot-splash.<ext> asset (preferring boot-splash.json).
// Caller must hold s.themeMu.
func (s *Server) findBootSplashLocked() (file, mimeType string, size int64, ok bool) {
	preferred := ""
	if b, err := os.ReadFile(filepath.Join(s.uiDir(), bootSplashMetaFilename)); err == nil {
		var meta bootSplashManifest
		if json.Unmarshal(b, &meta) == nil {
			preferred = meta.File
		}
	}
	return s.findAssetLocked("boot-splash", bootSplashExts, preferred)
}

// buildThemeStatusLocked collects the full GET /v1/enginex/theme payload.
// Caller must hold s.themeMu (and must NOT hold s.uiMu).
func (s *Server) buildThemeStatusLocked() themeStatusResponse {
	s.uiMu.Lock()
	ui := s.loadUI()
	s.uiMu.Unlock()

	ct := s.loadCustomThemeLocked()

	bs := themeAssetStatus{URL: "/v1/enginex/theme/boot-splash"}
	if file, mimeType, size, ok := s.findBootSplashLocked(); ok {
		bs.Present = true
		bs.File = file
		bs.MIME = mimeType
		bs.Size = size
	}

	wp := wallpaperStatus{
		Opacity: ct.WallpaperOpacity,
		URL:     "/v1/enginex/theme/wallpaper",
	}
	if file, mimeType, size, ok := s.findAssetLocked("wallpaper", wallpaperExts, ct.WallpaperFile); ok {
		wp.Present = true
		wp.File = file
		wp.MIME = mimeType
		wp.Size = size
		ct.WallpaperFile = file
	} else {
		ct.WallpaperFile = ""
	}

	return themeStatusResponse{
		UiTheme:        ui.UiTheme,
		BootAnim:       ui.BootAnim,
		StageLinqRelay: ui.StageLinqRelay,
		ThemeRev:       s.themeRev.Load(),
		BootPreviewSeq: s.bootPreviewSeq.Load(),
		Presets:        builtinThemePresets(),
		BootPresets:    builtinBootAnimPresets(),
		CustomTheme:    ct,
		BootSplash:     bs,
		Wallpaper:      wp,
	}
}

func (s *Server) handleThemeGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	s.themeMu.Lock()
	resp := s.buildThemeStatusLocked()
	s.themeMu.Unlock()
	respond(w, resp)
}

func (s *Server) handleThemePost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	var req struct {
		Name             *string           `json:"name"`
		UiTheme          *string           `json:"uiTheme"`
		BootAnim         *string           `json:"bootAnim"`
		StageLinqRelay   *bool             `json:"stageLinqRelay"`
		Colors           map[string]string `json:"colors"`
		ReplaceColors    bool              `json:"replaceColors"`
		ResetColors      bool              `json:"resetColors"`
		WallpaperOpacity *int              `json:"wallpaperOpacity"`
	}
	if r.Body != nil {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themeJSONMaxBytes))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				fail(w, http.StatusRequestEntityTooLarge, errors.New("theme payload too large"))
				return
			}
			fail(w, http.StatusBadRequest, errors.New("invalid request body"))
			return
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				fail(w, http.StatusBadRequest, errors.New("invalid theme JSON"))
				return
			}
			var extra any
			if dec.Decode(&extra) != io.EOF {
				fail(w, http.StatusBadRequest, errors.New("invalid theme JSON"))
				return
			}
		}
	}

	q := r.URL.Query()
	if req.UiTheme == nil && (q.Has("uiTheme") || q.Has("ui_theme")) {
		val := q.Get("uiTheme")
		if !q.Has("uiTheme") {
			val = q.Get("ui_theme")
		}
		req.UiTheme = &val
	}
	if req.BootAnim == nil && (q.Has("bootAnim") || q.Has("boot_anim")) {
		val := q.Get("bootAnim")
		if !q.Has("bootAnim") {
			val = q.Get("boot_anim")
		}
		req.BootAnim = &val
	}
	if req.StageLinqRelay == nil && (q.Has("stageLinqRelay") || q.Has("stagelinq_relay")) {
		raw := q.Get("stageLinqRelay")
		if !q.Has("stageLinqRelay") {
			raw = q.Get("stagelinq_relay")
		}
		b, ok := parseBoolParam(raw)
		if !ok {
			fail(w, http.StatusBadRequest, errors.New("invalid stageLinqRelay value"))
			return
		}
		req.StageLinqRelay = &b
	}

	if req.UiTheme != nil && !slices.Contains(uiThemes, *req.UiTheme) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid uiTheme: %q", *req.UiTheme))
		return
	}
	if req.BootAnim != nil && !slices.Contains(uiBootAnims, *req.BootAnim) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid bootAnim: %q", *req.BootAnim))
		return
	}
	if req.WallpaperOpacity != nil && (*req.WallpaperOpacity < 0 || *req.WallpaperOpacity > maxWallpaperOpacity) {
		fail(w, http.StatusBadRequest, fmt.Errorf("wallpaperOpacity must be between 0 and %d", maxWallpaperOpacity))
		return
	}
	var validColors map[string]string
	if req.Colors != nil {
		var err error
		validColors, err = validateThemeColors(req.Colors)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	needCustomSave := req.Name != nil || req.Colors != nil || req.ResetColors || req.WallpaperOpacity != nil
	if needCustomSave {
		ct := s.loadCustomThemeLocked()
		if req.Name != nil {
			name := strings.TrimSpace(*req.Name)
			if runes := []rune(name); len(runes) > 64 {
				name = string(runes[:64])
			}
			if name == "" {
				name = "Custom"
			}
			ct.Name = name
		}
		if req.ResetColors {
			ct.Colors = map[string]string{}
		}
		if validColors != nil {
			if req.ReplaceColors || len(validColors) == 0 {
				ct.Colors = validColors
			} else {
				if ct.Colors == nil {
					ct.Colors = map[string]string{}
				}
				maps.Copy(ct.Colors, validColors)
			}
		}
		if req.WallpaperOpacity != nil {
			ct.WallpaperOpacity = *req.WallpaperOpacity
		}
		if err := s.saveCustomThemeLocked(ct); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
	}

	endMut := s.beginUIMutation()
	savedUI := false
	if req.UiTheme != nil || req.BootAnim != nil || req.StageLinqRelay != nil {
		s.uiMu.Lock()
		v := s.loadUI()
		if req.UiTheme != nil {
			v.UiTheme = *req.UiTheme
		}
		if req.BootAnim != nil {
			v.BootAnim = *req.BootAnim
		}
		if req.StageLinqRelay != nil {
			v.StageLinqRelay = *req.StageLinqRelay
		}
		err := s.saveUI(v)
		s.uiMu.Unlock()
		if err != nil {
			endMut(false)
			fail(w, http.StatusInternalServerError, err)
			return
		}
		savedUI = true
	}

	s.themeRev.Add(1)
	endMut(!savedUI)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleBootSplashGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	s.themeMu.Lock()
	file, mimeType, _, ok := s.findBootSplashLocked()
	var data []byte
	var err error
	if ok {
		data, err = os.ReadFile(filepath.Join(s.uiDir(), file))
	}
	s.themeMu.Unlock()
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) handleBootSplashPost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	data, status, err := readUploadedImage(w, r, bootSplashMaxBytes)
	if err != nil {
		fail(w, status, err)
		return
	}
	ext, mimeType, ok := detectImageFormat(data, true)
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("unsupported boot splash image format (use GIF, WebP, PNG, or JPEG)"))
		return
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	dir := s.uiDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	filename := "boot-splash." + ext
	target := filepath.Join(dir, filename)
	if err := writeAtomicTemp(dir, ".boot-splash-*", target, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	for _, other := range bootSplashExts {
		if other != ext {
			_ = os.Remove(filepath.Join(dir, "boot-splash."+other))
		}
	}

	endMut := s.beginUIMutation()
	rev := s.themeRev.Add(1)
	metaBytes, err := json.Marshal(bootSplashManifest{
		File: filename,
		MIME: mimeType,
		Rev:  rev,
	})
	if err != nil {
		endMut(false)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	metaBytes = append(metaBytes, '\n')
	if err := writeAtomicTemp(dir, ".boot-splash-meta-*", filepath.Join(dir, bootSplashMetaFilename), metaBytes, 0o644); err != nil {
		endMut(false)
		fail(w, http.StatusInternalServerError, err)
		return
	}

	s.uiMu.Lock()
	v := s.loadUI()
	v.BootAnim = "custom"
	saveErr := s.saveUI(v)
	s.uiMu.Unlock()
	if saveErr != nil {
		endMut(false)
		fail(w, http.StatusInternalServerError, saveErr)
		return
	}
	endMut(false)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleBootSplashDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	dir := s.uiDir()
	for _, ext := range bootSplashExts {
		_ = os.Remove(filepath.Join(dir, "boot-splash."+ext))
	}
	_ = os.Remove(filepath.Join(dir, bootSplashMetaFilename))

	endMut := s.beginUIMutation()
	savedUI := false
	s.uiMu.Lock()
	v := s.loadUI()
	if v.BootAnim == "custom" {
		v.BootAnim = "stock"
		if err := s.saveUI(v); err != nil {
			s.uiMu.Unlock()
			endMut(false)
			fail(w, http.StatusInternalServerError, err)
			return
		}
		savedUI = true
	}
	s.uiMu.Unlock()

	s.themeRev.Add(1)
	endMut(!savedUI)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleWallpaperGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	s.themeMu.Lock()
	ct := s.loadCustomThemeLocked()
	file, mimeType, _, ok := s.findAssetLocked("wallpaper", wallpaperExts, ct.WallpaperFile)
	var data []byte
	var err error
	if ok {
		data, err = os.ReadFile(filepath.Join(s.uiDir(), file))
	}
	s.themeMu.Unlock()
	if !ok || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) handleWallpaperPost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	data, status, err := readUploadedImage(w, r, wallpaperMaxBytes)
	if err != nil {
		fail(w, status, err)
		return
	}
	ext, _, ok := detectImageFormat(data, false)
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("unsupported wallpaper image format (use PNG, JPEG, or WebP)"))
		return
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	dir := s.uiDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	filename := "wallpaper." + ext
	target := filepath.Join(dir, filename)
	if err := writeAtomicTemp(dir, ".wallpaper-*", target, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	for _, other := range wallpaperExts {
		if other != ext {
			_ = os.Remove(filepath.Join(dir, "wallpaper."+other))
		}
	}

	ct := s.loadCustomThemeLocked()
	ct.WallpaperFile = filename
	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	s.themeRev.Add(1)
	endMut(true)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleWallpaperDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	dir := s.uiDir()
	for _, ext := range wallpaperExts {
		_ = os.Remove(filepath.Join(dir, "wallpaper."+ext))
	}
	ct := s.loadCustomThemeLocked()
	ct.WallpaperFile = ""
	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	s.themeRev.Add(1)
	endMut(true)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleBootPreviewPost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	endMut := s.beginUIMutation()
	seq := s.bootPreviewSeq.Add(1)
	endMut(true)
	respond(w, map[string]any{
		"ok":             true,
		"bootPreviewSeq": seq,
	})
}
