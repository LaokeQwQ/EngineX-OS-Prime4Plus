package webui

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	dreamSkinFormatV2     = "enginex-dreamskin-v2"
	badgeMaxBytes         = 2 << 20  // 2 MiB for transparent PNG/WebP DJ logo or sticker
	skinPackMaxEntriesV2  = 24       // allows manifest + theme + main + browser + control + badge
	skinPackMaxExpandedV2 = 36 << 20 // 36 MiB total across multi-scene DIY assets
	defaultBadgeX         = 88
	defaultBadgeY         = 82
	defaultBadgeScale     = 100
	minBadgeScale         = 30
	maxBadgeScale         = 200
	defaultBadgeOpacity   = 88
	minBadgeOpacity       = 10
	defaultGlassBorderGlw = 70
)

var (
	validScrimStyles       = []string{"balanced", "cinema", "neon-top", "duotone", "clear"}
	validBoothTagPositions = []string{"off", "bottom-left", "bottom-right", "top-center"}
	badgeExts              = []string{"png", "webp"}
	diySlotOrder           = []string{"browser", "control", "badge"}
)

type diySlotSpec struct {
	Key      string
	Base     string
	Exts     []string
	MaxBytes int64
}

func lookupDIYSlot(raw string) (diySlotSpec, bool) {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case "browser":
		return diySlotSpec{Key: "browser", Base: "browser-bg", Exts: wallpaperExts, MaxBytes: wallpaperMaxBytes}, true
	case "control":
		return diySlotSpec{Key: "control", Base: "control-bg", Exts: wallpaperExts, MaxBytes: wallpaperMaxBytes}, true
	case "badge":
		return diySlotSpec{Key: "badge", Base: "badge", Exts: badgeExts, MaxBytes: badgeMaxBytes}, true
	default:
		return diySlotSpec{}, false
	}
}

type diySlotPayload struct {
	Slot string
	Ext  string
	Data []byte
}

func sanitizeBoothTag(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	if runes := []rune(s); len(runes) > 36 {
		s = string(runes[:36])
	}
	return s
}

func normalizeDIYFields(ct *customThemeFile) {
	if !slices.Contains(validScrimStyles, ct.ScrimStyle) {
		ct.ScrimStyle = "balanced"
	}
	ct.VignetteStrength = min(max(ct.VignetteStrength, 0), 100)
	ct.AmbientGlow = min(max(ct.AmbientGlow, 0), 100)
	if ct.GlassBorderGlow < 0 || ct.GlassBorderGlow > 100 {
		ct.GlassBorderGlow = defaultGlassBorderGlw
	}
	ct.BadgeX = min(max(ct.BadgeX, 0), 100)
	ct.BadgeY = min(max(ct.BadgeY, 0), 100)
	if ct.BadgeScale < minBadgeScale || ct.BadgeScale > maxBadgeScale {
		ct.BadgeScale = defaultBadgeScale
	}
	if ct.BadgeOpacity < minBadgeOpacity || ct.BadgeOpacity > 100 {
		ct.BadgeOpacity = defaultBadgeOpacity
	}
	ct.BoothTag = sanitizeBoothTag(ct.BoothTag)
	if !slices.Contains(validBoothTagPositions, ct.BoothTagPos) {
		ct.BoothTagPos = "off"
	}
}

func applyDefaultDIYFields(ct *customThemeFile) {
	ct.ScrimStyle = "balanced"
	ct.VignetteStrength = 0
	ct.AmbientGlow = 0
	ct.GlassBorderGlow = defaultGlassBorderGlw
	ct.BadgeX = defaultBadgeX
	ct.BadgeY = defaultBadgeY
	ct.BadgeScale = defaultBadgeScale
	ct.BadgeOpacity = defaultBadgeOpacity
	ct.BoothTagPos = "off"
}

func setSlotFilenameOnTheme(ct *customThemeFile, slotKey, filename string) {
	switch slotKey {
	case "browser":
		ct.BrowserBgFile = filename
	case "control":
		ct.ControlBgFile = filename
	case "badge":
		ct.BadgeFile = filename
	}
}

func getSlotFilenameOnTheme(ct customThemeFile, slotKey string) string {
	switch slotKey {
	case "browser":
		return ct.BrowserBgFile
	case "control":
		return ct.ControlBgFile
	case "badge":
		return ct.BadgeFile
	default:
		return ""
	}
}

// loadDIYSlotStatusLocked inspects all optional DIY slots ("browser", "control", "badge")
// in uiDir and updates the corresponding file fields on ct. Caller must hold s.themeMu.
func (s *Server) loadDIYSlotStatusLocked(ct *customThemeFile) map[string]themeAssetStatus {
	out := make(map[string]themeAssetStatus, len(diySlotOrder))
	for _, key := range diySlotOrder {
		spec, _ := lookupDIYSlot(key)
		st := themeAssetStatus{URL: "/v1/enginex/theme/slot/" + key}
		if file, mimeType, size, ok := s.findAssetLocked(spec.Base, spec.Exts, getSlotFilenameOnTheme(*ct, key)); ok {
			st.Present = true
			st.File = file
			st.MIME = mimeType
			st.Size = size
			setSlotFilenameOnTheme(ct, key, file)
		} else {
			setSlotFilenameOnTheme(ct, key, "")
		}
		out[key] = st
	}
	return out
}

func readDIYSlotsFromDir(dir string) map[string]diySlotPayload {
	res := map[string]diySlotPayload{}
	baseDir := filepath.Clean(dir)
	for _, key := range diySlotOrder {
		spec, _ := lookupDIYSlot(key)
		file, _, _, ok := findAssetInDir(baseDir, spec.Base, spec.Exts, "")
		if !ok || file == "" {
			continue
		}
		full := filepath.Clean(filepath.Join(baseDir, file))
		if !strings.HasPrefix(full, baseDir+string(filepath.Separator)) {
			continue
		}
		b, err := os.ReadFile(full)
		if err != nil || int64(len(b)) > spec.MaxBytes {
			continue
		}
		ext, _, valid := detectImageFormat(b, false)
		if !valid || !slices.Contains(spec.Exts, ext) {
			continue
		}
		res[key] = diySlotPayload{Slot: key, Ext: ext, Data: b}
	}
	return res
}

func writeDIYSlotsToDir(dir string, slots map[string]diySlotPayload, ct *customThemeFile) (map[string]string, map[string]string, error) {
	baseDir := filepath.Clean(dir)
	files := map[string]string{}
	hashes := map[string]string{}
	for _, key := range diySlotOrder {
		spec, _ := lookupDIYSlot(key)
		pl, present := slots[key]
		if present && len(pl.Data) > 0 && slices.Contains(spec.Exts, pl.Ext) {
			fname := spec.Base + "." + pl.Ext
			dst := filepath.Clean(filepath.Join(baseDir, fname))
			if !strings.HasPrefix(dst, baseDir+string(filepath.Separator)) {
				return nil, nil, errors.New("slot path escapes target directory")
			}
			if err := writeAtomicTemp(baseDir, "."+spec.Base+"-*", dst, pl.Data, 0o644); err != nil {
				return nil, nil, err
			}
			for _, other := range spec.Exts {
				if other != pl.Ext {
					_ = os.Remove(filepath.Join(baseDir, spec.Base+"."+other))
				}
			}
			files[key] = fname
			hashes[key] = sha256Hex(pl.Data)
			if ct != nil {
				setSlotFilenameOnTheme(ct, key, fname)
			}
		} else {
			for _, other := range spec.Exts {
				_ = os.Remove(filepath.Join(baseDir, spec.Base+"."+other))
			}
			if ct != nil {
				setSlotFilenameOnTheme(ct, key, "")
			}
		}
	}
	return files, hashes, nil
}

func (s *Server) handleSlotAssetGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	spec, ok := lookupDIYSlot(r.PathValue("slot"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.themeMu.Lock()
	ct := s.loadCustomThemeLocked()
	file, mimeType, _, found := s.findAssetLocked(spec.Base, spec.Exts, getSlotFilenameOnTheme(ct, spec.Key))
	var data []byte
	var err error
	if found {
		uiBase := filepath.Clean(s.uiDir())
		target := filepath.Clean(filepath.Join(uiBase, file))
		if strings.HasPrefix(target, uiBase+string(filepath.Separator)) {
			data, err = os.ReadFile(target)
		} else {
			found = false
		}
	}
	s.themeMu.Unlock()
	if !found || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) handleSlotAssetPost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	spec, ok := lookupDIYSlot(r.PathValue("slot"))
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("invalid DIY slot (use browser, control, or badge)"))
		return
	}
	data, status, err := readUploadedImage(w, r, spec.MaxBytes)
	if err != nil {
		fail(w, status, err)
		return
	}
	ext, _, valid := detectImageFormat(data, false)
	if !valid || !slices.Contains(spec.Exts, ext) {
		if spec.Key == "badge" {
			fail(w, http.StatusBadRequest, errors.New("unsupported badge format (use transparent PNG or WebP)"))
		} else {
			fail(w, http.StatusBadRequest, errors.New("unsupported scene image format (use PNG, JPEG, or WebP)"))
		}
		return
	}

	applyNow := false
	if raw := r.URL.Query().Get("apply"); raw != "" {
		if b, ok := parseBoolParam(raw); ok {
			applyNow = b
		}
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	dir := filepath.Clean(s.uiDir())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	filename := spec.Base + "." + ext
	target := filepath.Clean(filepath.Join(dir, filename))
	if !strings.HasPrefix(target, dir+string(filepath.Separator)) {
		fail(w, http.StatusBadRequest, errors.New("invalid slot target"))
		return
	}
	if err := writeAtomicTemp(dir, "."+spec.Base+"-*", target, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	for _, other := range spec.Exts {
		if other != ext {
			_ = os.Remove(filepath.Join(dir, spec.Base+"."+other))
		}
	}

	ct := s.loadCustomThemeLocked()
	setSlotFilenameOnTheme(&ct, spec.Key, filename)
	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	savedUI := false
	if applyNow {
		s.uiMu.Lock()
		v := s.loadUI()
		v.UiTheme = "custom"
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

func (s *Server) handleSlotAssetDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	spec, ok := lookupDIYSlot(r.PathValue("slot"))
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("invalid DIY slot"))
		return
	}
	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	dir := filepath.Clean(s.uiDir())
	for _, ext := range spec.Exts {
		_ = os.Remove(filepath.Join(dir, spec.Base+"."+ext))
	}
	ct := s.loadCustomThemeLocked()
	setSlotFilenameOnTheme(&ct, spec.Key, "")
	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	s.themeRev.Add(1)
	endMut(true)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleSkinSlotAssetGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	skinDir, err := safeSkinDir(s.skinsDir(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	spec, ok := lookupDIYSlot(r.PathValue("slot"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.themeMu.Lock()
	file, mimeType, _, found := findAssetInDir(skinDir, spec.Base, spec.Exts, "")
	var data []byte
	if found {
		target := filepath.Clean(filepath.Join(skinDir, file))
		if strings.HasPrefix(target, skinDir+string(filepath.Separator)) {
			data, err = os.ReadFile(target)
		} else {
			found = false
		}
	}
	s.themeMu.Unlock()
	if !found || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func matchDIYSlotZipFilename(base string) (diySlotSpec, bool) {
	for _, key := range diySlotOrder {
		spec, _ := lookupDIYSlot(key)
		if _, ok := isAllowedAssetFilename(spec.Base, base, spec.Exts); ok {
			return spec, true
		}
	}
	return diySlotSpec{}, false
}

func validateDIYThemePatch(scrimStyle *string, vignette, ambientGlow, glassBorder, badgeX, badgeY, badgeScale, badgeOpacity *int, boothTagPos *string) error {
	if scrimStyle != nil && !slices.Contains(validScrimStyles, strings.TrimSpace(*scrimStyle)) {
		return fmt.Errorf("invalid scrimStyle: %q", *scrimStyle)
	}
	if vignette != nil && (*vignette < 0 || *vignette > 100) {
		return errors.New("vignetteStrength must be between 0 and 100")
	}
	if ambientGlow != nil && (*ambientGlow < 0 || *ambientGlow > 100) {
		return errors.New("ambientGlow must be between 0 and 100")
	}
	if glassBorder != nil && (*glassBorder < 0 || *glassBorder > 100) {
		return errors.New("glassBorderGlow must be between 0 and 100")
	}
	if badgeX != nil && (*badgeX < 0 || *badgeX > 100) {
		return errors.New("badgeX must be between 0 and 100")
	}
	if badgeY != nil && (*badgeY < 0 || *badgeY > 100) {
		return errors.New("badgeY must be between 0 and 100")
	}
	if badgeScale != nil && (*badgeScale < minBadgeScale || *badgeScale > maxBadgeScale) {
		return fmt.Errorf("badgeScale must be between %d and %d", minBadgeScale, maxBadgeScale)
	}
	if badgeOpacity != nil && (*badgeOpacity < minBadgeOpacity || *badgeOpacity > 100) {
		return fmt.Errorf("badgeOpacity must be between %d and 100", minBadgeOpacity)
	}
	if boothTagPos != nil && !slices.Contains(validBoothTagPositions, strings.TrimSpace(*boothTagPos)) {
		return fmt.Errorf("invalid boothTagPos: %q", *boothTagPos)
	}
	return nil
}
