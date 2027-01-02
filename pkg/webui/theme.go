package webui

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
)

const (
	customThemeFilename          = "custom-theme.json"
	bootSplashMetaFilename       = "boot-splash.json"
	dreamSkinsDirName            = "skins"
	dreamSkinFormatV1            = "enginex-dreamskin-v1"
	bootSplashMaxBytes           = 12 << 20 // 12 MiB
	wallpaperMaxBytes            = 8 << 20  // 8 MiB
	skinPackZipMaxBytes          = 12 << 20 // 12 MiB
	skinPackMaxEntries           = 16
	skinPackMaxExpandedBytes     = 20 << 20 // 20 MiB
	skinLibraryMaxCount          = 32
	themeUploadMultipartOverhead = 256 << 10
	themeJSONMaxBytes            = 64 << 10
	defaultWallpaperOpacity      = 72
	maxWallpaperOpacity          = 90
	defaultFocalPos              = 50
	defaultWallpaperScale        = 100
	minWallpaperScale            = 100
	maxWallpaperScale            = 160
	defaultGlassOpacity          = 52
	minGlassOpacity              = 20
	maxGlassOpacity              = 90
	canonicalWallpaperWidth      = 1280
	canonicalWallpaperHeight     = 800
)

var (
	themeColorHexRE = lazyre.New(`^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	skinSlugRE      = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,47}$`)

	bootSplashExts = []string{"gif", "webp", "png", "jpg"}
	wallpaperExts  = []string{"png", "jpg", "webp"}

	builtinPresetArtIDs = []string{"gothic-void", "cyber-booth", "aurora-nebula", "sakura-night"}
	validGlassTints     = []string{"obsidian", "tinted", "midnight"}

	extToMIME = map[string]string{
		"gif":  "image/gif",
		"webp": "image/webp",
		"png":  "image/png",
		"jpg":  "image/jpeg",
	}

	// allowedThemeColorKeys is the verified allowlist of 50 writable EngineOS.UI.Style 1.0 tokens
	// (confirmed live against real PRIME 4+ Engine 5.4.0 in QEMU).
	allowedThemeColorKeys = map[string]bool{
		"base01Color":                  true,
		"opaqueBase01Color":            true,
		"surfaceCast01Color":           true,
		"surface01Color":               true,
		"surface02Color":               true,
		"surface03Color":               true,
		"surface04Color":               true,
		"font01Color":                  true,
		"font02Color":                  true,
		"fontStaticBrightColor":        true,
		"fontInverted02Color":          true,
		"icon01Color":                  true,
		"icon02Color":                  true,
		"icon03Color":                  true,
		"iconStaticBrightColor":        true,
		"active01Color":                true,
		"active02Color":                true,
		"active03Color":                true,
		"activeFauxOpacityColor":       true,
		"activePadFontColor":           true,
		"focus01Color":                 true,
		"focus02Color":                 true,
		"disabled01Color":              true,
		"disabled02Color":              true,
		"error01Color":                 true,
		"loopActiveColor":              true,
		"loopInactiveColor":            true,
		"loopLabelBackgroundColor":     true,
		"stemsEnabledColor":            true,
		"slicer01Color":                true,
		"slicer02Color":                true,
		"gridlinesColor":               true,
		"waveformRGBLowColor":          true,
		"waveformRGBMidColor":          true,
		"waveformRGBHighColor":         true,
		"waveformLowColor":             true,
		"waveformMidColor":             true,
		"waveformHighColor":            true,
		"keyboardAlphanumericColor":    true,
		"keyboardNonAlphanumericColor": true,
		"screenSaverBackgroundColor":   true,
		"splashScreenBackgroundColor":  true,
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

// normalizeUiTheme maps canonical DreamSkin IDs and legacy color-preset aliases
// (from pre-DreamSkin settings.conf files) to a valid uiThemes value.
func normalizeUiTheme(val string) (string, bool) {
	v := strings.TrimSpace(val)
	if slices.Contains(uiThemes, v) {
		return v, true
	}
	if mapped, ok := uiThemeAliases[v]; ok {
		return mapped, true
	}
	return "", false
}

func isBuiltinPresetArt(id string) bool {
	return slices.Contains(builtinPresetArtIDs, id)
}

func sanitizeSkinSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '_' || r == '-' || r == ' ':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" || !skinSlugRE.MatchString(out) {
		return fmt.Sprintf("skin-%d", time.Now().Unix()%1000000)
	}
	return out
}

type themePreset struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Description      string            `json:"description,omitempty"`
	Swatches         []string          `json:"swatches"`
	ArtURL           string            `json:"artUrl,omitempty"`
	ArtFile          string            `json:"artFile,omitempty"`
	WallpaperOpacity int               `json:"wallpaperOpacity,omitempty"`
	GlassOpacity     int               `json:"glassOpacity,omitempty"`
	FocalX           int               `json:"focalX,omitempty"`
	FocalY           int               `json:"focalY,omitempty"`
	WallpaperScale   int               `json:"wallpaperScale,omitempty"`
	Colors           map[string]string `json:"colors,omitempty"`
}

type bootAnimPreset struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type customThemeFile struct {
	Name             string            `json:"name"`
	Author           string            `json:"author,omitempty"`
	Colors           map[string]string `json:"colors"`
	WallpaperFile    string            `json:"wallpaperFile"`
	BrowserBgFile    string            `json:"browserBgFile,omitempty"`
	ControlBgFile    string            `json:"controlBgFile,omitempty"`
	BadgeFile        string            `json:"badgeFile,omitempty"`
	PresetArt        string            `json:"presetArt,omitempty"`
	WallpaperOpacity int               `json:"wallpaperOpacity"`
	FocalX           int               `json:"focalX"`
	FocalY           int               `json:"focalY"`
	WallpaperScale   int               `json:"wallpaperScale"`
	GlassOpacity     int               `json:"glassOpacity"`
	GlassTint        string            `json:"glassTint,omitempty"`
	ScrimStyle       string            `json:"scrimStyle,omitempty"`
	VignetteStrength int               `json:"vignetteStrength,omitempty"`
	AmbientGlow      int               `json:"ambientGlow,omitempty"`
	GlassBorderGlow  int               `json:"glassBorderGlow,omitempty"`
	BadgeX           int               `json:"badgeX,omitempty"`
	BadgeY           int               `json:"badgeY,omitempty"`
	BadgeScale       int               `json:"badgeScale,omitempty"`
	BadgeOpacity     int               `json:"badgeOpacity,omitempty"`
	BoothTag         string            `json:"boothTag,omitempty"`
	BoothTagPos      string            `json:"boothTagPos,omitempty"`
	ActiveSkinID     string            `json:"activeSkinId,omitempty"`
	Palette          *ExtractedPalette `json:"palette,omitempty"`
}

type savedSkinManifest struct {
	Format           string            `json:"format"`
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Author           string            `json:"author,omitempty"`
	CreatedAt        string            `json:"createdAt"`
	UpdatedAt        string            `json:"updatedAt"`
	BackgroundFile   string            `json:"backgroundFile,omitempty"`
	BackgroundSHA256 string            `json:"backgroundSha256,omitempty"`
	SlotFiles        map[string]string `json:"slotFiles,omitempty"`
	SlotSHA256       map[string]string `json:"slotSha256,omitempty"`
	PresetArt        string            `json:"presetArt,omitempty"`
	ThemeSHA256      string            `json:"themeSha256,omitempty"`
}

type savedSkinEntry struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Author           string            `json:"author,omitempty"`
	CreatedAt        string            `json:"createdAt,omitempty"`
	UpdatedAt        string            `json:"updatedAt,omitempty"`
	Active           bool              `json:"active"`
	HasArt           bool              `json:"hasArt"`
	ArtURL           string            `json:"artUrl,omitempty"`
	SlotURLs         map[string]string `json:"slotUrls,omitempty"`
	PresetArt        string            `json:"presetArt,omitempty"`
	WallpaperOpacity int               `json:"wallpaperOpacity"`
	FocalX           int               `json:"focalX"`
	FocalY           int               `json:"focalY"`
	WallpaperScale   int               `json:"wallpaperScale"`
	GlassOpacity     int               `json:"glassOpacity"`
	GlassTint        string            `json:"glassTint,omitempty"`
	ScrimStyle       string            `json:"scrimStyle,omitempty"`
	VignetteStrength int               `json:"vignetteStrength,omitempty"`
	AmbientGlow      int               `json:"ambientGlow,omitempty"`
	GlassBorderGlow  int               `json:"glassBorderGlow,omitempty"`
	BadgeX           int               `json:"badgeX,omitempty"`
	BadgeY           int               `json:"badgeY,omitempty"`
	BadgeScale       int               `json:"badgeScale,omitempty"`
	BadgeOpacity     int               `json:"badgeOpacity,omitempty"`
	BoothTag         string            `json:"boothTag,omitempty"`
	BoothTagPos      string            `json:"boothTagPos,omitempty"`
	Swatches         []string          `json:"swatches"`
	Colors           map[string]string `json:"colors"`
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
	Present   bool   `json:"present"`
	File      string `json:"file"`
	PresetArt string `json:"presetArt,omitempty"`
	MIME      string `json:"mime"`
	Size      int64  `json:"size"`
	Opacity   int    `json:"opacity"`
	FocalX    int    `json:"focalX"`
	FocalY    int    `json:"focalY"`
	Scale     int    `json:"scale"`
	URL       string `json:"url"`
}

type wallpaperBaselineSpec struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Aspect string `json:"aspect"`
}

type themeStatusResponse struct {
	UiTheme           string                      `json:"uiTheme"`
	BootAnim          string                      `json:"bootAnim"`
	StageLinqRelay    bool                        `json:"stageLinqRelay"`
	ThemeRev          int64                       `json:"themeRev"`
	BootPreviewSeq    int64                       `json:"bootPreviewSeq"`
	WallpaperBaseline wallpaperBaselineSpec       `json:"wallpaperBaseline"`
	Presets           []themePreset               `json:"presets"`
	BootPresets       []bootAnimPreset            `json:"bootPresets"`
	CustomTheme       customThemeFile             `json:"customTheme"`
	BootSplash        themeAssetStatus            `json:"bootSplash"`
	Wallpaper         wallpaperStatus             `json:"wallpaper"`
	Slots             map[string]themeAssetStatus `json:"slots"`
	SavedSkins        []savedSkinEntry            `json:"savedSkins"`
	ExtractedPalette  *ExtractedPalette           `json:"extractedPalette,omitempty"`
}

// stockStyleColors returns the exact Engine OS 5.4.0 EngineOS.UI.Style 1.0 stock defaults
// captured live from PRIME 4+ Engine 5.4.0 so the Web Skin Studio starts from true stock values.
func stockStyleColors() map[string]string {
	return map[string]string{
		"base01Color":                  "#0a0a0a",
		"opaqueBase01Color":            "#aa0a0a0a",
		"surfaceCast01Color":           "#aa0a0a0a",
		"surface01Color":               "#141414",
		"surface02Color":               "#191919",
		"surface03Color":               "#292929",
		"surface04Color":               "#444444",
		"font01Color":                  "#b7b7b7",
		"font02Color":                  "#f5f5f5",
		"fontStaticBrightColor":        "#f5f5f5",
		"fontInverted02Color":          "#0a0a0a",
		"icon01Color":                  "#b7b7b7",
		"icon02Color":                  "#f5f5f5",
		"icon03Color":                  "#7a7a7a",
		"iconStaticBrightColor":        "#f5f5f5",
		"active01Color":                "#00e871",
		"active02Color":                "#00ba5a",
		"active03Color":                "#0e5430",
		"activeFauxOpacityColor":       "#004622",
		"activePadFontColor":           "#0a0a0a",
		"focus01Color":                 "#282f47",
		"focus02Color":                 "#3c4a79",
		"disabled01Color":              "#666666",
		"disabled02Color":              "#111111",
		"error01Color":                 "#ff4d4d",
		"loopActiveColor":              "#8df5f5f5",
		"loopInactiveColor":            "#51f5f5f5",
		"loopLabelBackgroundColor":     "#bf0a0a0a",
		"stemsEnabledColor":            "#1571e2",
		"slicer01Color":                "#4b88e2",
		"slicer02Color":                "#00e871",
		"gridlinesColor":               "#63636363",
		"waveformRGBLowColor":          "#fd3d34",
		"waveformRGBMidColor":          "#6bfd3a",
		"waveformRGBHighColor":         "#4e49fe",
		"waveformLowColor":             "#f2126bfd",
		"waveformMidColor":             "#e601e771",
		"waveformHighColor":            "#f2ffffff",
		"keyboardAlphanumericColor":    "#444444",
		"keyboardNonAlphanumericColor": "#191919",
		"screenSaverBackgroundColor":   "#000000",
		"splashScreenBackgroundColor":  "#000000",
		"deckBlueColor":                "#2b84ef",
		"deckCyanColor":                "#1cd2e5",
		"deckGreenColor":               "#02c63e",
		"deckLimeColor":                "#86e012",
		"deckOrangeColor":              "#ea8f32",
		"deckPurpleColor":              "#bc3cc3",
		"deckRedColor":                 "#ea2828",
		"deckYellowColor":              "#f9ce19",
	}
}

// builtinThemePresets returns Denon Stock + 4 curated DreamSkin continuous-artwork
// smoked-glass themes + Custom Studio. Every DreamSkin uses transparent base01Color
// ("#00000000") and #AARRGGBB smoked-glass surfaces so full-screen 1280x800 artwork
// flows continuously behind real native Engine OS 5.4.0 widgets.
func builtinThemePresets() []themePreset {
	return []themePreset{
		{
			ID:          "stock",
			Name:        "Denon Stock",
			Description: "Original Engine OS factory look",
			Swatches:    []string{"#0a0a0a", "#191919", "#00e871", "#2b84ef"},
			Colors:      stockStyleColors(),
		},
		{
			ID:               "gothic-void",
			Name:             "Gothic Void",
			Description:      "Obsidian cathedral & celestial gold smoked glass",
			Swatches:         []string{"#0b0c12", "#2b2112", "#f5b841", "#ffd97d"},
			ArtURL:           "/api/theme/preset-art/gothic-void",
			ArtFile:          "gothic-void.jpg",
			WallpaperOpacity: 76,
			GlassOpacity:     50,
			FocalX:           50,
			FocalY:           50,
			WallpaperScale:   100,
			Colors: map[string]string{
				"base01Color":                  "#00000000",
				"opaqueBase01Color":            "#cc08090e",
				"surfaceCast01Color":           "#b008090e",
				"surface01Color":               "#7c08090e",
				"surface02Color":               "#9c10121a",
				"surface03Color":               "#b81a1c24",
				"surface04Color":               "#cc2c2a26",
				"font01Color":                  "#c9c5bd",
				"font02Color":                  "#fffaf0",
				"fontStaticBrightColor":        "#ffffff",
				"fontInverted02Color":          "#090806",
				"icon01Color":                  "#c4bfb4",
				"icon02Color":                  "#fff8e7",
				"icon03Color":                  "#807b70",
				"iconStaticBrightColor":        "#ffffff",
				"active01Color":                "#f5b841",
				"active02Color":                "#d49622",
				"active03Color":                "#4a340b",
				"activeFauxOpacityColor":       "#332408",
				"activePadFontColor":           "#090806",
				"focus01Color":                 "#b338280e",
				"focus02Color":                 "#cc573e14",
				"disabled01Color":              "#6d6b66",
				"disabled02Color":              "#80101116",
				"error01Color":                 "#ff5c5c",
				"loopActiveColor":              "#9ef5b841",
				"loopInactiveColor":            "#52f5b841",
				"loopLabelBackgroundColor":     "#cc08090e",
				"stemsEnabledColor":            "#ffb74d",
				"slicer01Color":                "#f5b841",
				"slicer02Color":                "#ffe082",
				"gridlinesColor":               "#66807458",
				"keyboardAlphanumericColor":    "#ba242220",
				"keyboardNonAlphanumericColor": "#a8111116",
				"screenSaverBackgroundColor":   "#050508",
				"splashScreenBackgroundColor":  "#050508",
			},
		},
		{
			ID:               "cyber-booth",
			Name:             "Cyber Booth",
			Description:      "Rain-slick neo-Tokyo neon cyan & magenta glass",
			Swatches:         []string{"#060a16", "#0f2c42", "#00e5ff", "#ff2a85"},
			ArtURL:           "/api/theme/preset-art/cyber-booth",
			ArtFile:          "cyber-booth.jpg",
			WallpaperOpacity: 78,
			GlassOpacity:     50,
			FocalX:           50,
			FocalY:           50,
			WallpaperScale:   100,
			Colors: map[string]string{
				"base01Color":                  "#00000000",
				"opaqueBase01Color":            "#cc060a16",
				"surfaceCast01Color":           "#b0060a16",
				"surface01Color":               "#7c060b18",
				"surface02Color":               "#9c0c1428",
				"surface03Color":               "#b8141f3b",
				"surface04Color":               "#cc223259",
				"font01Color":                  "#b5c9e8",
				"font02Color":                  "#f2f8ff",
				"fontStaticBrightColor":        "#ffffff",
				"fontInverted02Color":          "#060a16",
				"icon01Color":                  "#a9c2e6",
				"icon02Color":                  "#eef8ff",
				"icon03Color":                  "#687da3",
				"iconStaticBrightColor":        "#ffffff",
				"active01Color":                "#00e5ff",
				"active02Color":                "#00b4d8",
				"active03Color":                "#00445c",
				"activeFauxOpacityColor":       "#002e40",
				"activePadFontColor":           "#050912",
				"focus01Color":                 "#b30e2f4a",
				"focus02Color":                 "#cc1a4a70",
				"disabled01Color":              "#5e7094",
				"disabled02Color":              "#800a1021",
				"error01Color":                 "#ff3d7f",
				"loopActiveColor":              "#9e00e5ff",
				"loopInactiveColor":            "#5200e5ff",
				"loopLabelBackgroundColor":     "#cc060a16",
				"stemsEnabledColor":            "#ff2a85",
				"slicer01Color":                "#00e5ff",
				"slicer02Color":                "#ff2a85",
				"gridlinesColor":               "#663c598a",
				"keyboardAlphanumericColor":    "#ba1b2645",
				"keyboardNonAlphanumericColor": "#a80d1426",
				"screenSaverBackgroundColor":   "#04060d",
				"splashScreenBackgroundColor":  "#04060d",
			},
		},
		{
			ID:               "aurora-nebula",
			Name:             "Aurora Nebula",
			Description:      "Milky Way & boreal lake luminous teal glass",
			Swatches:         []string{"#060d18", "#0e2f3d", "#38e8d5", "#38bdf8"},
			ArtURL:           "/api/theme/preset-art/aurora-nebula",
			ArtFile:          "aurora-nebula.jpg",
			WallpaperOpacity: 74,
			GlassOpacity:     50,
			FocalX:           50,
			FocalY:           50,
			WallpaperScale:   100,
			Colors: map[string]string{
				"base01Color":                  "#00000000",
				"opaqueBase01Color":            "#cc060c17",
				"surfaceCast01Color":           "#b0060c17",
				"surface01Color":               "#7c060e1a",
				"surface02Color":               "#9c0c1829",
				"surface03Color":               "#b813243b",
				"surface04Color":               "#cc1e3654",
				"font01Color":                  "#b8d4e0",
				"font02Color":                  "#f0fcff",
				"fontStaticBrightColor":        "#ffffff",
				"fontInverted02Color":          "#050b12",
				"icon01Color":                  "#adcdd9",
				"icon02Color":                  "#ebfcff",
				"icon03Color":                  "#658594",
				"iconStaticBrightColor":        "#ffffff",
				"active01Color":                "#38e8d5",
				"active02Color":                "#0ea5e9",
				"active03Color":                "#0b4a4e",
				"activeFauxOpacityColor":       "#073136",
				"activePadFontColor":           "#050b12",
				"focus01Color":                 "#b30e3242",
				"focus02Color":                 "#cc184f66",
				"disabled01Color":              "#5c7887",
				"disabled02Color":              "#800a1421",
				"error01Color":                 "#ff5e73",
				"loopActiveColor":              "#9e38e8d5",
				"loopInactiveColor":            "#5238e8d5",
				"loopLabelBackgroundColor":     "#cc060c17",
				"stemsEnabledColor":            "#38bdf8",
				"slicer01Color":                "#38e8d5",
				"slicer02Color":                "#38bdf8",
				"gridlinesColor":               "#663b6478",
				"keyboardAlphanumericColor":    "#ba182b42",
				"keyboardNonAlphanumericColor": "#a80c1726",
				"screenSaverBackgroundColor":   "#04080f",
				"splashScreenBackgroundColor":  "#04080f",
			},
		},
		{
			ID:               "sakura-night",
			Name:             "Sakura Midnight",
			Description:      "Moonlit Kyoto sakura garden & rose-plum glass",
			Swatches:         []string{"#0e0914", "#381529", "#ff5e8e", "#ffb74d"},
			ArtURL:           "/api/theme/preset-art/sakura-night",
			ArtFile:          "sakura-night.jpg",
			WallpaperOpacity: 76,
			GlassOpacity:     50,
			FocalX:           50,
			FocalY:           50,
			WallpaperScale:   100,
			Colors: map[string]string{
				"base01Color":                  "#00000000",
				"opaqueBase01Color":            "#cc0c0812",
				"surfaceCast01Color":           "#b00c0812",
				"surface01Color":               "#7c0d0914",
				"surface02Color":               "#9c171022",
				"surface03Color":               "#b8241833",
				"surface04Color":               "#cc382447",
				"font01Color":                  "#d4bcc9",
				"font02Color":                  "#fff5f9",
				"fontStaticBrightColor":        "#ffffff",
				"fontInverted02Color":          "#10070d",
				"icon01Color":                  "#ccb2c0",
				"icon02Color":                  "#fff0f6",
				"icon03Color":                  "#856878",
				"iconStaticBrightColor":        "#ffffff",
				"active01Color":                "#ff5e8e",
				"active02Color":                "#e03e70",
				"active03Color":                "#57172d",
				"activeFauxOpacityColor":       "#3b0f1e",
				"activePadFontColor":           "#ffffff",
				"focus01Color":                 "#b33d152b",
				"focus02Color":                 "#cc5e2042",
				"disabled01Color":              "#7c6270",
				"disabled02Color":              "#80120c1a",
				"error01Color":                 "#ff4d6a",
				"loopActiveColor":              "#9effb74d",
				"loopInactiveColor":            "#52ffb74d",
				"loopLabelBackgroundColor":     "#cc0c0812",
				"stemsEnabledColor":            "#ffb74d",
				"slicer01Color":                "#ff5e8e",
				"slicer02Color":                "#ffb74d",
				"gridlinesColor":               "#666e465c",
				"keyboardAlphanumericColor":    "#ba291b33",
				"keyboardNonAlphanumericColor": "#a8140e1f",
				"screenSaverBackgroundColor":   "#07050a",
				"splashScreenBackgroundColor":  "#07050a",
			},
		},
		{
			ID:          "custom",
			Name:        "DreamSkin Studio",
			Description: "Drop any artwork for instant smoked-glass theme",
			Swatches:    []string{"#0b0f17", "#1e293b", "#f5b841", "#38e8d5"},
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

// RegisterThemeRoutes registers the DreamSkin / UI Skin / Boot Animation / Wallpaper API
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
		{http.MethodGet, "/watch", s.handleThemeWatch},
		{http.MethodGet, "/preset-art/{id}", s.handlePresetArtGet},
		{http.MethodGet, "/boot-splash", s.handleBootSplashGet},
		{http.MethodPost, "/boot-splash", s.handleBootSplashPost},
		{http.MethodDelete, "/boot-splash", s.handleBootSplashDelete},
		{http.MethodGet, "/wallpaper", s.handleWallpaperGet},
		{http.MethodPost, "/wallpaper", s.handleWallpaperPost},
		{http.MethodDelete, "/wallpaper", s.handleWallpaperDelete},
		{http.MethodGet, "/slot/{slot}", s.handleSlotAssetGet},
		{http.MethodPost, "/slot/{slot}", s.handleSlotAssetPost},
		{http.MethodDelete, "/slot/{slot}", s.handleSlotAssetDelete},
		{http.MethodPost, "/auto-palette", s.handleAutoPalettePost},
		{http.MethodPost, "/preview-boot", s.handleBootPreviewPost},
		{http.MethodGet, "/skins", s.handleSkinsList},
		{http.MethodPost, "/skins", s.handleSkinSave},
		{http.MethodPost, "/skins/import", s.handleSkinImport},
		{http.MethodPost, "/export-zip", s.handleActiveSkinExport},
		{http.MethodGet, "/skins/{id}/art", s.handleSkinArtGet},
		{http.MethodGet, "/skins/{id}/slot/{slot}", s.handleSkinSlotAssetGet},
		{http.MethodPost, "/skins/{id}/apply", s.handleSkinApply},
		{http.MethodGet, "/skins/{id}/export", s.handleSkinExport},
		{http.MethodDelete, "/skins/{id}", s.handleSkinDelete},
	}
	for _, rt := range routes {
		safeRegisterRoute(s.mux, rt.method+" /api/theme"+rt.suffix, rt.handler)
		safeRegisterRoute(s.mux, rt.method+" /v1/enginex/theme"+rt.suffix, rt.handler)
		if s.tidal != nil && s.tidal.mux != nil {
			safeRegisterRoute(s.tidal.mux, rt.method+" /v1/enginex/theme"+rt.suffix, rt.handler)
		}
	}
	safeRegisterRoute(s.mux, "GET /skin-editor", s.handleSkinEditor)
}

func (s *Server) handleSkinEditor(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if ok, _ := s.authorized(w, r); !ok {
		io.WriteString(w, consoleLoginPage)
		return
	}
	b, err := assets.ReadFile("skin_editor.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}

func (s *Server) handlePresetArtGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !isBuiltinPresetArt(id) {
		http.NotFound(w, r)
		return
	}
	data, err := assets.ReadFile("dreamskins/" + id + ".jpg")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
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

func readUploadedBytes(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, int, error) {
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

func readUploadedImage(w http.ResponseWriter, r *http.Request, maxBytes int64) ([]byte, int, error) {
	return readUploadedBytes(w, r, maxBytes)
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

func defaultCustomThemeFile() customThemeFile {
	ct := customThemeFile{
		Name:             "Custom",
		Colors:           map[string]string{},
		WallpaperOpacity: defaultWallpaperOpacity,
		FocalX:           defaultFocalPos,
		FocalY:           defaultFocalPos,
		WallpaperScale:   defaultWallpaperScale,
		GlassOpacity:     defaultGlassOpacity,
		GlassTint:        "obsidian",
	}
	applyDefaultDIYFields(&ct)
	return ct
}

func normalizeCustomTheme(ct customThemeFile) customThemeFile {
	if strings.TrimSpace(ct.Name) == "" {
		ct.Name = "Custom"
	} else if runes := []rune(strings.TrimSpace(ct.Name)); len(runes) > 64 {
		ct.Name = string(runes[:64])
	} else {
		ct.Name = strings.TrimSpace(ct.Name)
	}
	if runes := []rune(strings.TrimSpace(ct.Author)); len(runes) > 48 {
		ct.Author = string(runes[:48])
	} else {
		ct.Author = strings.TrimSpace(ct.Author)
	}
	if ct.Colors == nil {
		ct.Colors = map[string]string{}
	}
	ct.WallpaperOpacity = min(max(ct.WallpaperOpacity, 0), maxWallpaperOpacity)
	ct.FocalX = min(max(ct.FocalX, 0), 100)
	ct.FocalY = min(max(ct.FocalY, 0), 100)
	if ct.WallpaperScale < minWallpaperScale || ct.WallpaperScale > maxWallpaperScale {
		ct.WallpaperScale = defaultWallpaperScale
	}
	if ct.GlassOpacity < minGlassOpacity || ct.GlassOpacity > maxGlassOpacity {
		ct.GlassOpacity = defaultGlassOpacity
	}
	if !slices.Contains(validGlassTints, ct.GlassTint) {
		ct.GlassTint = "obsidian"
	}
	if ct.PresetArt != "" && !isBuiltinPresetArt(ct.PresetArt) {
		ct.PresetArt = ""
	}
	if ct.ActiveSkinID != "" && !skinSlugRE.MatchString(ct.ActiveSkinID) {
		ct.ActiveSkinID = ""
	}
	normalizeDIYFields(&ct)
	return ct
}

func parseCustomThemeJSON(b []byte) (customThemeFile, bool) {
	ct := defaultCustomThemeFile()
	var raw struct {
		Name             string            `json:"name"`
		Author           string            `json:"author"`
		Colors           map[string]string `json:"colors"`
		WallpaperFile    string            `json:"wallpaperFile"`
		BrowserBgFile    string            `json:"browserBgFile"`
		ControlBgFile    string            `json:"controlBgFile"`
		BadgeFile        string            `json:"badgeFile"`
		PresetArt        string            `json:"presetArt"`
		WallpaperOpacity *int              `json:"wallpaperOpacity"`
		FocalX           *int              `json:"focalX"`
		FocalY           *int              `json:"focalY"`
		WallpaperScale   *int              `json:"wallpaperScale"`
		GlassOpacity     *int              `json:"glassOpacity"`
		GlassTint        string            `json:"glassTint"`
		ScrimStyle       string            `json:"scrimStyle"`
		VignetteStrength *int              `json:"vignetteStrength"`
		AmbientGlow      *int              `json:"ambientGlow"`
		GlassBorderGlow  *int              `json:"glassBorderGlow"`
		BadgeX           *int              `json:"badgeX"`
		BadgeY           *int              `json:"badgeY"`
		BadgeScale       *int              `json:"badgeScale"`
		BadgeOpacity     *int              `json:"badgeOpacity"`
		BoothTag         string            `json:"boothTag"`
		BoothTagPos      string            `json:"boothTagPos"`
		ActiveSkinID     string            `json:"activeSkinId"`
		Palette          *ExtractedPalette `json:"palette,omitempty"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return ct, false
	}
	if name := strings.TrimSpace(raw.Name); name != "" {
		ct.Name = name
	}
	ct.Author = strings.TrimSpace(raw.Author)
	for k, v := range raw.Colors {
		trimmed := strings.TrimSpace(v)
		if allowedThemeColorKeys[k] && themeColorHexRE.MatchString(trimmed) {
			ct.Colors[k] = strings.ToLower(trimmed)
		}
	}
	if raw.WallpaperOpacity != nil {
		ct.WallpaperOpacity = min(max(*raw.WallpaperOpacity, 0), maxWallpaperOpacity)
	}
	if raw.FocalX != nil {
		ct.FocalX = min(max(*raw.FocalX, 0), 100)
	}
	if raw.FocalY != nil {
		ct.FocalY = min(max(*raw.FocalY, 0), 100)
	}
	if raw.WallpaperScale != nil {
		ct.WallpaperScale = min(max(*raw.WallpaperScale, minWallpaperScale), maxWallpaperScale)
	}
	if raw.GlassOpacity != nil {
		ct.GlassOpacity = min(max(*raw.GlassOpacity, minGlassOpacity), maxGlassOpacity)
	}
	if slices.Contains(validGlassTints, strings.TrimSpace(raw.GlassTint)) {
		ct.GlassTint = strings.TrimSpace(raw.GlassTint)
	}
	if slices.Contains(validScrimStyles, strings.TrimSpace(raw.ScrimStyle)) {
		ct.ScrimStyle = strings.TrimSpace(raw.ScrimStyle)
	}
	if raw.VignetteStrength != nil {
		ct.VignetteStrength = min(max(*raw.VignetteStrength, 0), 100)
	}
	if raw.AmbientGlow != nil {
		ct.AmbientGlow = min(max(*raw.AmbientGlow, 0), 100)
	}
	if raw.GlassBorderGlow != nil {
		ct.GlassBorderGlow = min(max(*raw.GlassBorderGlow, 0), 100)
	}
	if raw.BadgeX != nil {
		ct.BadgeX = min(max(*raw.BadgeX, 0), 100)
	}
	if raw.BadgeY != nil {
		ct.BadgeY = min(max(*raw.BadgeY, 0), 100)
	}
	if raw.BadgeScale != nil {
		ct.BadgeScale = min(max(*raw.BadgeScale, minBadgeScale), maxBadgeScale)
	}
	if raw.BadgeOpacity != nil {
		ct.BadgeOpacity = min(max(*raw.BadgeOpacity, minBadgeOpacity), 100)
	}
	ct.BoothTag = sanitizeBoothTag(raw.BoothTag)
	if slices.Contains(validBoothTagPositions, strings.TrimSpace(raw.BoothTagPos)) {
		ct.BoothTagPos = strings.TrimSpace(raw.BoothTagPos)
	}
	if isBuiltinPresetArt(strings.TrimSpace(raw.PresetArt)) {
		ct.PresetArt = strings.TrimSpace(raw.PresetArt)
	}
	if skinSlugRE.MatchString(strings.TrimSpace(raw.ActiveSkinID)) {
		ct.ActiveSkinID = strings.TrimSpace(raw.ActiveSkinID)
	}
	ct.WallpaperFile = strings.TrimSpace(raw.WallpaperFile)
	ct.BrowserBgFile = strings.TrimSpace(raw.BrowserBgFile)
	ct.ControlBgFile = strings.TrimSpace(raw.ControlBgFile)
	ct.BadgeFile = strings.TrimSpace(raw.BadgeFile)
	if raw.Palette != nil && themeColorHexRE.MatchString(raw.Palette.Accent1) && themeColorHexRE.MatchString(raw.Palette.Accent2) {
		ct.Palette = raw.Palette
	}
	return normalizeCustomTheme(ct), true
}

// loadCustomThemeLocked must be called with s.themeMu held.
func (s *Server) loadCustomThemeLocked() customThemeFile {
	ct := defaultCustomThemeFile()
	dir := s.uiDir()
	if b, err := os.ReadFile(filepath.Join(dir, customThemeFilename)); err == nil {
		if parsed, ok := parseCustomThemeJSON(b); ok {
			ct = parsed
		}
	}
	validWp := ""
	if _, ok := isAllowedAssetFilename("wallpaper", ct.WallpaperFile, wallpaperExts); ok {
		if _, ok := regularFileSize(filepath.Join(dir, ct.WallpaperFile)); ok {
			validWp = ct.WallpaperFile
		}
	}
	if validWp == "" {
		if file, _, _, ok := s.findAssetLocked("wallpaper", wallpaperExts, ""); ok {
			validWp = file
		}
	}
	ct.WallpaperFile = validWp
	return ct
}

// saveCustomThemeLocked must be called with s.themeMu held.
func (s *Server) saveCustomThemeLocked(ct customThemeFile) error {
	ct = normalizeCustomTheme(ct)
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
	return findAssetInDir(s.uiDir(), prefix, exts, preferredFile)
}

func findAssetInDir(dir, prefix string, exts []string, preferredFile string) (file, mimeType string, size int64, ok bool) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", "", 0, false
	}
	defer root.Close()
	if preferredFile != "" {
		if ext, valid := isAllowedAssetFilename(prefix, preferredFile, exts); valid {
			if st, serr := root.Lstat(preferredFile); serr == nil && st.Mode().IsRegular() {
				return preferredFile, extToMIME[ext], st.Size(), true
			}
		}
	}
	for _, ext := range exts {
		name := prefix + "." + ext
		if st, serr := root.Lstat(name); serr == nil && st.Mode().IsRegular() {
			return name, extToMIME[ext], st.Size(), true
		}
	}
	return "", "", 0, false
}

// findBootSplashLocked locates the active boot-splash.<ext> asset (preferring boot-splash.json).
// Caller must hold s.themeMu.
func (s *Server) findBootSplashLocked() (file, mimeType string, size int64, ok bool) {
	return findBootSplashInDir(s.uiDir())
}

// Only inspect the allowlisted filenames on disk: a deck save may read these
// without themeMu. The uploader publishes atomically and refreshes the snapshot
// once more under uiMu after the manifest has been replaced.
func findBootSplashInDir(dir string) (file, mimeType string, size int64, ok bool) {
	preferred := ""
	if b, err := readBootFile(dir, bootSplashMetaFilename, 4096); err == nil {
		var meta bootSplashManifest
		if json.Unmarshal(b, &meta) == nil {
			preferred = meta.File
		}
	}
	return findAssetInDir(dir, "boot-splash", bootSplashExts, preferred)
}

func swatchesFromColors(colors map[string]string) []string {
	pick := func(k, fb string) string {
		if v, ok := colors[k]; ok && themeColorHexRE.MatchString(v) {
			return v
		}
		return fb
	}
	return []string{
		pick("surface01Color", "#7c0a0d14"),
		pick("focus01Color", "#b3282f47"),
		pick("active01Color", "#f5b841"),
		pick("stemsEnabledColor", "#38e8d5"),
	}
}

func (s *Server) skinsDir() string {
	return filepath.Join(s.uiDir(), dreamSkinsDirName)
}

func (s *Server) lookupSavedSkinDir(id string) (skinID, skinDir string, ok bool) {
	if !skinSlugRE.MatchString(id) || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return "", "", false
	}
	base := filepath.Clean(s.skinsDir())
	entries, err := os.ReadDir(base)
	if err != nil {
		return "", "", false
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		name := ent.Name()
		if name == id && skinSlugRE.MatchString(name) {
			joined := filepath.Clean(filepath.Join(base, name))
			if strings.HasPrefix(joined, base+string(filepath.Separator)) {
				return name, joined, true
			}
		}
	}
	return "", "", false
}

// listSavedSkinsLocked returns all valid saved DreamSkins sorted by UpdatedAt desc, then ID.
// Caller must hold s.themeMu.
func (s *Server) listSavedSkinsLocked(activeTheme, activeSkinID string) []savedSkinEntry {
	entries := []savedSkinEntry{}
	dir := s.skinsDir()
	items, err := os.ReadDir(dir)
	if err != nil {
		return entries
	}
	for _, item := range items {
		if !item.IsDir() {
			continue
		}
		id := item.Name()
		if !skinSlugRE.MatchString(id) {
			continue
		}
		skinDir := filepath.Join(dir, id)
		themeBytes, err := os.ReadFile(filepath.Join(skinDir, "theme.json"))
		if err != nil {
			continue
		}
		ct, ok := parseCustomThemeJSON(themeBytes)
		if !ok {
			continue
		}
		var mf savedSkinManifest
		if mb, err := os.ReadFile(filepath.Join(skinDir, "manifest.json")); err == nil {
			_ = json.Unmarshal(mb, &mf)
		}
		name := strings.TrimSpace(mf.Name)
		if name == "" {
			name = ct.Name
		}
		author := strings.TrimSpace(mf.Author)
		if author == "" {
			author = ct.Author
		}
		bgFile, _, _, hasBg := findAssetInDir(skinDir, "background", wallpaperExts, mf.BackgroundFile)
		presetArt := ct.PresetArt
		if presetArt == "" && isBuiltinPresetArt(mf.PresetArt) {
			presetArt = mf.PresetArt
		}
		artURL := ""
		hasArt := false
		if hasBg && bgFile != "" {
			hasArt = true
			artURL = "/api/theme/skins/" + id + "/art"
		} else if isBuiltinPresetArt(presetArt) {
			hasArt = true
			artURL = "/api/theme/preset-art/" + presetArt
		}
		slotURLs := map[string]string{}
		for _, key := range diySlotOrder {
			spec, _ := lookupDIYSlot(key)
			if _, _, _, ok := findAssetInDir(skinDir, spec.Base, spec.Exts, mf.SlotFiles[key]); ok {
				slotURLs[key] = "/api/theme/skins/" + id + "/slot/" + key
			}
		}
		entries = append(entries, savedSkinEntry{
			ID:               id,
			Name:             name,
			Author:           author,
			CreatedAt:        mf.CreatedAt,
			UpdatedAt:        mf.UpdatedAt,
			Active:           activeTheme == "custom" && activeSkinID == id,
			HasArt:           hasArt,
			ArtURL:           artURL,
			SlotURLs:         slotURLs,
			PresetArt:        presetArt,
			WallpaperOpacity: ct.WallpaperOpacity,
			FocalX:           ct.FocalX,
			FocalY:           ct.FocalY,
			WallpaperScale:   ct.WallpaperScale,
			GlassOpacity:     ct.GlassOpacity,
			GlassTint:        ct.GlassTint,
			ScrimStyle:       ct.ScrimStyle,
			VignetteStrength: ct.VignetteStrength,
			AmbientGlow:      ct.AmbientGlow,
			GlassBorderGlow:  ct.GlassBorderGlow,
			BadgeX:           ct.BadgeX,
			BadgeY:           ct.BadgeY,
			BadgeScale:       ct.BadgeScale,
			BadgeOpacity:     ct.BadgeOpacity,
			BoothTag:         ct.BoothTag,
			BoothTagPos:      ct.BoothTagPos,
			Swatches:         swatchesFromColors(ct.Colors),
			Colors:           ct.Colors,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].UpdatedAt != entries[j].UpdatedAt {
			return entries[i].UpdatedAt > entries[j].UpdatedAt
		}
		return entries[i].ID < entries[j].ID
	})
	return entries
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
		Opacity:   ct.WallpaperOpacity,
		FocalX:    ct.FocalX,
		FocalY:    ct.FocalY,
		Scale:     ct.WallpaperScale,
		PresetArt: ct.PresetArt,
		URL:       "/v1/enginex/theme/wallpaper",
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
	slots := s.loadDIYSlotStatusLocked(&ct)

	return themeStatusResponse{
		UiTheme:        ui.UiTheme,
		BootAnim:       ui.BootAnim,
		StageLinqRelay: ui.StageLinqRelay,
		ThemeRev:       s.themeRev.Load(),
		BootPreviewSeq: s.bootPreviewSeq.Load(),
		WallpaperBaseline: wallpaperBaselineSpec{
			Width:  canonicalWallpaperWidth,
			Height: canonicalWallpaperHeight,
			Aspect: "16:10",
		},
		Presets:          builtinThemePresets(),
		BootPresets:      builtinBootAnimPresets(),
		CustomTheme:      ct,
		BootSplash:       bs,
		Wallpaper:        wp,
		Slots:            slots,
		SavedSkins:       s.listSavedSkinsLocked(ui.UiTheme, ct.ActiveSkinID),
		ExtractedPalette: ct.Palette,
	}
}

func (s *Server) themeWatchChan() <-chan struct{} {
	s.themeNotifyMu.Lock()
	defer s.themeNotifyMu.Unlock()
	if s.themeNotifyCh == nil {
		s.themeNotifyCh = make(chan struct{})
	}
	return s.themeNotifyCh
}

func (s *Server) notifyThemeWatchers() {
	s.themeNotifyMu.Lock()
	if s.themeNotifyCh != nil {
		close(s.themeNotifyCh)
		s.themeNotifyCh = make(chan struct{})
	}
	s.themeNotifyMu.Unlock()
}

func (s *Server) bumpThemeRev() int64 {
	rev := s.themeRev.Add(1)
	s.notifyThemeWatchers()
	return rev
}

func (s *Server) bumpBootPreviewSeq() int64 {
	seq := s.bootPreviewSeq.Add(1)
	s.notifyThemeWatchers()
	return seq
}

type themeWatchEvent struct {
	ThemeRev       int64  `json:"themeRev"`
	BootPreviewSeq int64  `json:"bootPreviewSeq"`
	UiTheme        string `json:"uiTheme"`
	BootAnim       string `json:"bootAnim"`
	BootSplashFile string `json:"bootSplashFile"`
	Changed        bool   `json:"changed"`
}

func (s *Server) snapshotThemeWatchEvent() themeWatchEvent {
	s.themeMu.Lock()
	defer s.themeMu.Unlock()
	s.uiMu.Lock()
	ui := s.loadUI()
	s.uiMu.Unlock()
	splashFile := ""
	if file, _, _, ok := s.findBootSplashLocked(); ok {
		splashFile = file
	}
	return themeWatchEvent{
		ThemeRev:       s.themeRev.Load(),
		BootPreviewSeq: s.bootPreviewSeq.Load(),
		UiTheme:        ui.UiTheme,
		BootAnim:       ui.BootAnim,
		BootSplashFile: splashFile,
	}
}

// handleThemeWatch provides an instant (<10ms) localhost long-poll wakeup for on-deck QML
// whenever WebUI changes the active DreamSkin, custom theme, wallpaper, or triggers a
// Boot Animation Preview — eliminating the up-to-3s blind poll lag at zero idle CPU.
func (s *Server) handleThemeWatch(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	hasFilter := q.Has("themeRev") || q.Has("bootPreviewSeq") || q.Has("uiTheme") || q.Has("bootAnim")
	wantThemeRev, hasThemeRev := int64(0), false
	if raw := strings.TrimSpace(q.Get("themeRev")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			wantThemeRev, hasThemeRev = n, true
		}
	}
	wantPreviewSeq, hasPreviewSeq := int64(0), false
	if raw := strings.TrimSpace(q.Get("bootPreviewSeq")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			wantPreviewSeq, hasPreviewSeq = n, true
		}
	}
	wantUiTheme := strings.TrimSpace(q.Get("uiTheme"))
	wantBootAnim := strings.TrimSpace(q.Get("bootAnim"))

	timeout := 20 * time.Second
	if raw := strings.TrimSpace(q.Get("timeoutMs")); raw != "" {
		if ms, err := strconv.Atoi(raw); err == nil {
			if ms < 50 {
				ms = 50
			} else if ms > 25000 {
				ms = 25000
			}
			timeout = time.Duration(ms) * time.Millisecond
		}
	}

	isDiff := func(ev themeWatchEvent) bool {
		if hasThemeRev && ev.ThemeRev != wantThemeRev {
			return true
		}
		if hasPreviewSeq && ev.BootPreviewSeq != wantPreviewSeq {
			return true
		}
		if wantUiTheme != "" && ev.UiTheme != wantUiTheme {
			return true
		}
		if wantBootAnim != "" && ev.BootAnim != wantBootAnim {
			return true
		}
		return false
	}

	// Subscribe BEFORE snapshotting so concurrent mutations can never be missed.
	ch := s.themeWatchChan()
	ev := s.snapshotThemeWatchEvent()
	if !hasFilter {
		respond(w, ev)
		return
	}
	if isDiff(ev) {
		ev.Changed = true
		respond(w, ev)
		return
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ch:
			ch = s.themeWatchChan()
			ev = s.snapshotThemeWatchEvent()
			if isDiff(ev) {
				ev.Changed = true
				respond(w, ev)
				return
			}
		case <-timer.C:
			ev = s.snapshotThemeWatchEvent()
			ev.Changed = isDiff(ev)
			respond(w, ev)
			return
		case <-s.closed:
			return
		case <-r.Context().Done():
			return
		}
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
		Author           *string           `json:"author"`
		UiTheme          *string           `json:"uiTheme"`
		BootAnim         *string           `json:"bootAnim"`
		StageLinqRelay   *bool             `json:"stageLinqRelay"`
		Colors           map[string]string `json:"colors"`
		ReplaceColors    bool              `json:"replaceColors"`
		ResetColors      bool              `json:"resetColors"`
		WallpaperOpacity *int              `json:"wallpaperOpacity"`
		FocalX           *int              `json:"focalX"`
		FocalY           *int              `json:"focalY"`
		WallpaperScale   *int              `json:"wallpaperScale"`
		GlassOpacity     *int              `json:"glassOpacity"`
		GlassTint        *string           `json:"glassTint"`
		ScrimStyle       *string           `json:"scrimStyle"`
		VignetteStrength *int              `json:"vignetteStrength"`
		AmbientGlow      *int              `json:"ambientGlow"`
		GlassBorderGlow  *int              `json:"glassBorderGlow"`
		BadgeX           *int              `json:"badgeX"`
		BadgeY           *int              `json:"badgeY"`
		BadgeScale       *int              `json:"badgeScale"`
		BadgeOpacity     *int              `json:"badgeOpacity"`
		BoothTag         *string           `json:"boothTag"`
		BoothTagPos      *string           `json:"boothTagPos"`
		PresetArt        *string           `json:"presetArt"`
		ActiveSkinID     *string           `json:"activeSkinId"`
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

	if req.UiTheme != nil {
		norm, ok := normalizeUiTheme(*req.UiTheme)
		if !ok {
			fail(w, http.StatusBadRequest, fmt.Errorf("invalid uiTheme: %q", *req.UiTheme))
			return
		}
		req.UiTheme = &norm
	}
	if req.BootAnim != nil && !slices.Contains(uiBootAnims, *req.BootAnim) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid bootAnim: %q", *req.BootAnim))
		return
	}
	if req.WallpaperOpacity != nil && (*req.WallpaperOpacity < 0 || *req.WallpaperOpacity > maxWallpaperOpacity) {
		fail(w, http.StatusBadRequest, fmt.Errorf("wallpaperOpacity must be between 0 and %d", maxWallpaperOpacity))
		return
	}
	if req.FocalX != nil && (*req.FocalX < 0 || *req.FocalX > 100) {
		fail(w, http.StatusBadRequest, errors.New("focalX must be between 0 and 100"))
		return
	}
	if req.FocalY != nil && (*req.FocalY < 0 || *req.FocalY > 100) {
		fail(w, http.StatusBadRequest, errors.New("focalY must be between 0 and 100"))
		return
	}
	if req.WallpaperScale != nil && (*req.WallpaperScale < minWallpaperScale || *req.WallpaperScale > maxWallpaperScale) {
		fail(w, http.StatusBadRequest, fmt.Errorf("wallpaperScale must be between %d and %d", minWallpaperScale, maxWallpaperScale))
		return
	}
	if req.GlassOpacity != nil && (*req.GlassOpacity < minGlassOpacity || *req.GlassOpacity > maxGlassOpacity) {
		fail(w, http.StatusBadRequest, fmt.Errorf("glassOpacity must be between %d and %d", minGlassOpacity, maxGlassOpacity))
		return
	}
	if req.GlassTint != nil && !slices.Contains(validGlassTints, strings.TrimSpace(*req.GlassTint)) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid glassTint: %q", *req.GlassTint))
		return
	}
	if err := validateDIYThemePatch(req.ScrimStyle, req.VignetteStrength, req.AmbientGlow, req.GlassBorderGlow, req.BadgeX, req.BadgeY, req.BadgeScale, req.BadgeOpacity, req.BoothTagPos); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.PresetArt != nil && strings.TrimSpace(*req.PresetArt) != "" && !isBuiltinPresetArt(strings.TrimSpace(*req.PresetArt)) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid presetArt: %q", *req.PresetArt))
		return
	}
	if req.ActiveSkinID != nil && strings.TrimSpace(*req.ActiveSkinID) != "" && !skinSlugRE.MatchString(strings.TrimSpace(*req.ActiveSkinID)) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid activeSkinId: %q", *req.ActiveSkinID))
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

	needCustomSave := req.Name != nil || req.Author != nil || req.Colors != nil || req.ResetColors ||
		req.WallpaperOpacity != nil || req.FocalX != nil || req.FocalY != nil || req.WallpaperScale != nil ||
		req.GlassOpacity != nil || req.GlassTint != nil || req.PresetArt != nil || req.ActiveSkinID != nil ||
		req.ScrimStyle != nil || req.VignetteStrength != nil || req.AmbientGlow != nil || req.GlassBorderGlow != nil ||
		req.BadgeX != nil || req.BadgeY != nil || req.BadgeScale != nil || req.BadgeOpacity != nil ||
		req.BoothTag != nil || req.BoothTagPos != nil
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
		if req.Author != nil {
			ct.Author = strings.TrimSpace(*req.Author)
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
		if req.FocalX != nil {
			ct.FocalX = *req.FocalX
		}
		if req.FocalY != nil {
			ct.FocalY = *req.FocalY
		}
		if req.WallpaperScale != nil {
			ct.WallpaperScale = *req.WallpaperScale
		}
		if req.GlassOpacity != nil {
			ct.GlassOpacity = *req.GlassOpacity
		}
		if req.GlassTint != nil {
			ct.GlassTint = strings.TrimSpace(*req.GlassTint)
		}
		if req.ScrimStyle != nil {
			ct.ScrimStyle = strings.TrimSpace(*req.ScrimStyle)
		}
		if req.VignetteStrength != nil {
			ct.VignetteStrength = *req.VignetteStrength
		}
		if req.AmbientGlow != nil {
			ct.AmbientGlow = *req.AmbientGlow
		}
		if req.GlassBorderGlow != nil {
			ct.GlassBorderGlow = *req.GlassBorderGlow
		}
		if req.BadgeX != nil {
			ct.BadgeX = *req.BadgeX
		}
		if req.BadgeY != nil {
			ct.BadgeY = *req.BadgeY
		}
		if req.BadgeScale != nil {
			ct.BadgeScale = *req.BadgeScale
		}
		if req.BadgeOpacity != nil {
			ct.BadgeOpacity = *req.BadgeOpacity
		}
		if req.BoothTag != nil {
			ct.BoothTag = sanitizeBoothTag(*req.BoothTag)
		}
		if req.BoothTagPos != nil {
			ct.BoothTagPos = strings.TrimSpace(*req.BoothTagPos)
		}
		if req.PresetArt != nil {
			ct.PresetArt = strings.TrimSpace(*req.PresetArt)
		}
		if req.ActiveSkinID != nil {
			ct.ActiveSkinID = strings.TrimSpace(*req.ActiveSkinID)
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

	s.writeBootSplashConfigQMLLocked()
	s.bumpThemeRev()
	endMut(!savedUI)

	respond(w, s.buildThemeStatusLocked())
}

// writeBootSplashConfigQMLLocked writes a tiny strictly-allowlisted QML QtObject
// to <uiDir>/boot-splash-config.qml so SplashScreen.qml can read bootAnim and
// customSplashFile at 0ms cold boot via Qt.createComponent without QML_XHR_ALLOW_FILE_READ.
// Caller must hold s.themeMu (and must NOT hold s.uiMu).
func (s *Server) writeBootSplashConfigQMLLocked() {
	s.uiMu.Lock()
	defer s.uiMu.Unlock()
	s.syncBootSplashConfigLocked(s.loadUI().BootAnim)
}

// Keep the snapshot ordered with settings.conf. Call with uiMu held and
// never take themeMu here: theme uploads acquire those locks in reverse.
func (s *Server) syncBootSplashConfigLocked(mode string) {
	if !slices.Contains(uiBootAnims, mode) {
		return
	}
	const name = "boot-splash-config.qml"
	dir := s.uiDir()
	before, err := readBootFile(dir, name, 1024)
	if mode == "stock" && errors.Is(err, os.ErrNotExist) {
		return // the default on a fresh install; do not create a file on boot
	}
	splashFile := ""
	if mode == "custom" {
		if file, _, size, ok := findBootSplashInDir(dir); ok && size > 0 && size <= bootSplashMaxBytes {
			splashFile = file
		}
	}
	qml := fmt.Sprintf("import QtQml\nQtObject {\n    readonly property string bootAnim: %q\n    readonly property string customSplashFile: %q\n}\n", mode, splashFile)
	if err == nil && string(before) == qml {
		return // also called once at startup to repair older/stale snapshots
	}
	// The early boot player cannot use a temporary /run configuration. Do
	// not overwrite the last persisted choice on a read error or a full disk.
	if _, fromRun, err := readSettingsSource(dir); err != nil || fromRun {
		return
	}
	if err := writeAtomicTemp(dir, ".boot-splash-cfg-*", filepath.Join(dir, name), []byte(qml), 0o644); err != nil {
		log.Printf("stream-sync: cannot update boot splash snapshot: %v", err)
	}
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
	s.writeBootSplashConfigQMLLocked()
	s.notifyThemeWatchers()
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

	s.writeBootSplashConfigQMLLocked()
	s.bumpThemeRev()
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
	ct.PresetArt = ""

	autoPalette := true
	if rawAP := strings.TrimSpace(r.URL.Query().Get("autoPalette")); rawAP != "" {
		if b, ok := parseBoolParam(rawAP); ok {
			autoPalette = b
		}
	}
	if autoPalette {
		if an, ok := extractWallpaperDualPalette(data); ok {
			tint := ct.GlassTint
			if !slices.Contains(validGlassTints, tint) {
				tint = "obsidian"
			}
			colors, finalGlass, finalWp, pal := synthesizeDualToneDreamSkin(an, tint, ct.GlassOpacity, ct.WallpaperOpacity, true)
			ct.Colors = colors
			ct.GlassTint = tint
			ct.GlassOpacity = finalGlass
			ct.WallpaperOpacity = finalWp
			ct.Palette = &pal
		}
	}

	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	savedUI := false
	if applyRaw := strings.TrimSpace(r.URL.Query().Get("apply")); applyRaw != "" {
		if b, ok := parseBoolParam(applyRaw); ok && b {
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
	}
	s.bumpThemeRev()
	endMut(!savedUI)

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
	ct.PresetArt = ""
	ct.Palette = nil
	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	s.bumpThemeRev()
	endMut(true)

	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleBootPreviewPost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	endMut := s.beginUIMutation()
	seq := s.bumpBootPreviewSeq()
	endMut(true)
	respond(w, map[string]any{
		"ok":             true,
		"bootPreviewSeq": seq,
	})
}

// --- Saved DreamSkins Library & Portable .zip Pack Handlers ---

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (s *Server) handleSkinsList(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	s.themeMu.Lock()
	s.uiMu.Lock()
	ui := s.loadUI()
	s.uiMu.Unlock()
	ct := s.loadCustomThemeLocked()
	list := s.listSavedSkinsLocked(ui.UiTheme, ct.ActiveSkinID)
	s.themeMu.Unlock()
	respond(w, map[string]any{"skins": list})
}

func safeSkinDir(skinsRoot, id string) (string, error) {
	if !skinSlugRE.MatchString(id) || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return "", errors.New("invalid skin id")
	}
	base := filepath.Clean(skinsRoot)
	joined := filepath.Clean(filepath.Join(base, id))
	if !strings.HasPrefix(joined, base+string(filepath.Separator)) {
		return "", errors.New("skin path escapes skins root")
	}
	return joined, nil
}

func (s *Server) writeSkinPackDirLocked(id string, ct customThemeFile, bgData []byte, bgExt string, slots map[string]diySlotPayload) error {
	skinsRoot := s.skinsDir()
	if err := os.MkdirAll(skinsRoot, 0o755); err != nil {
		return err
	}
	skinDir, err := safeSkinDir(skinsRoot, id)
	if err != nil {
		return err
	}
	// Enforce library cap when creating a brand-new skin.
	if _, err := os.Stat(skinDir); os.IsNotExist(err) {
		if items, err := os.ReadDir(skinsRoot); err == nil {
			count := 0
			for _, it := range items {
				if it.IsDir() && skinSlugRE.MatchString(it.Name()) {
					count++
				}
			}
			if count >= skinLibraryMaxCount {
				return fmt.Errorf("skin library limit reached (%d saved skins)", skinLibraryMaxCount)
			}
		}
	}
	if err := os.MkdirAll(skinDir, 0o755); err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	createdAt := now
	if prevBytes, err := os.ReadFile(filepath.Join(skinDir, "manifest.json")); err == nil {
		var prev savedSkinManifest
		if json.Unmarshal(prevBytes, &prev) == nil && prev.CreatedAt != "" {
			createdAt = prev.CreatedAt
		}
	}

	bgFile := ""
	bgHash := ""
	if len(bgData) > 0 && bgExt != "" {
		bgFile = "background." + bgExt
		bgHash = sha256Hex(bgData)
		if err := writeAtomicTemp(skinDir, ".bg-*", filepath.Join(skinDir, bgFile), bgData, 0o644); err != nil {
			return err
		}
		for _, other := range wallpaperExts {
			if other != bgExt {
				_ = os.Remove(filepath.Join(skinDir, "background."+other))
			}
		}
		ct.WallpaperFile = bgFile
		ct.PresetArt = ""
	} else {
		for _, other := range wallpaperExts {
			_ = os.Remove(filepath.Join(skinDir, "background."+other))
		}
		ct.WallpaperFile = ""
	}

	slotFiles, slotHashes, err := writeDIYSlotsToDir(skinDir, slots, &ct)
	if err != nil {
		return err
	}

	ct = normalizeCustomTheme(ct)
	ct.ActiveSkinID = id
	themeBytes, err := json.MarshalIndent(ct, "", "  ")
	if err != nil {
		return err
	}
	themeBytes = append(themeBytes, '\n')
	if err := writeAtomicTemp(skinDir, ".theme-*", filepath.Join(skinDir, "theme.json"), themeBytes, 0o644); err != nil {
		return err
	}

	fmtTag := dreamSkinFormatV1
	if len(slotFiles) > 0 {
		fmtTag = dreamSkinFormatV2
	}
	mf := savedSkinManifest{
		Format:           fmtTag,
		ID:               id,
		Name:             ct.Name,
		Author:           ct.Author,
		CreatedAt:        createdAt,
		UpdatedAt:        now,
		BackgroundFile:   bgFile,
		BackgroundSHA256: bgHash,
		SlotFiles:        slotFiles,
		SlotSHA256:       slotHashes,
		PresetArt:        ct.PresetArt,
		ThemeSHA256:      sha256Hex(themeBytes),
	}
	mfBytes, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return err
	}
	mfBytes = append(mfBytes, '\n')
	return writeAtomicTemp(skinDir, ".manifest-*", filepath.Join(skinDir, "manifest.json"), mfBytes, 0o644)
}

func (s *Server) applySavedSkinLocked(id string) error {
	skinID, skinDir, ok := s.lookupSavedSkinDir(id)
	if !ok {
		return os.ErrNotExist
	}
	skinRoot, err := os.OpenRoot(skinDir)
	if err != nil {
		return os.ErrNotExist
	}
	defer skinRoot.Close()
	themeBytes, err := skinRoot.ReadFile("theme.json")
	if err != nil {
		return os.ErrNotExist
	}
	ct, ok := parseCustomThemeJSON(themeBytes)
	if !ok {
		return errors.New("corrupt skin theme.json")
	}
	var mf savedSkinManifest
	if mb, err := skinRoot.ReadFile("manifest.json"); err == nil {
		_ = json.Unmarshal(mb, &mf)
	}

	dir := s.uiDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	bgFile, _, _, hasBg := findAssetInDir(skinDir, "background", wallpaperExts, mf.BackgroundFile)
	if hasBg && bgFile != "" {
		bgBytes, err := skinRoot.ReadFile(bgFile)
		if err != nil {
			return err
		}
		ext, _, valid := detectImageFormat(bgBytes, false)
		if !valid {
			return errors.New("saved skin background is not a valid image")
		}
		targetName := "wallpaper." + ext
		if err := writeAtomicTemp(dir, ".wallpaper-*", filepath.Join(dir, targetName), bgBytes, 0o644); err != nil {
			return err
		}
		for _, other := range wallpaperExts {
			if other != ext {
				_ = os.Remove(filepath.Join(dir, "wallpaper."+other))
			}
		}
		ct.WallpaperFile = targetName
		ct.PresetArt = ""
	} else {
		for _, other := range wallpaperExts {
			_ = os.Remove(filepath.Join(dir, "wallpaper."+other))
		}
		ct.WallpaperFile = ""
		if ct.PresetArt == "" && isBuiltinPresetArt(mf.PresetArt) {
			ct.PresetArt = mf.PresetArt
		}
	}

	slots := readDIYSlotsFromDir(skinDir)
	if _, _, err := writeDIYSlotsToDir(dir, slots, &ct); err != nil {
		return err
	}

	ct.ActiveSkinID = skinID
	if err := s.saveCustomThemeLocked(ct); err != nil {
		return err
	}

	endMut := s.beginUIMutation()
	s.uiMu.Lock()
	v := s.loadUI()
	v.UiTheme = "custom"
	saveErr := s.saveUI(v)
	s.uiMu.Unlock()
	if saveErr != nil {
		endMut(false)
		return saveErr
	}
	s.bumpThemeRev()
	endMut(false)
	return nil
}

func (s *Server) handleSkinSave(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themeJSONMaxBytes))
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	var req struct {
		ID               string            `json:"id"`
		Name             string            `json:"name"`
		Author           string            `json:"author"`
		Colors           map[string]string `json:"colors"`
		WallpaperOpacity *int              `json:"wallpaperOpacity"`
		FocalX           *int              `json:"focalX"`
		FocalY           *int              `json:"focalY"`
		WallpaperScale   *int              `json:"wallpaperScale"`
		GlassOpacity     *int              `json:"glassOpacity"`
		GlassTint        string            `json:"glassTint"`
		ScrimStyle       *string           `json:"scrimStyle"`
		VignetteStrength *int              `json:"vignetteStrength"`
		AmbientGlow      *int              `json:"ambientGlow"`
		GlassBorderGlow  *int              `json:"glassBorderGlow"`
		BadgeX           *int              `json:"badgeX"`
		BadgeY           *int              `json:"badgeY"`
		BadgeScale       *int              `json:"badgeScale"`
		BadgeOpacity     *int              `json:"badgeOpacity"`
		BoothTag         *string           `json:"boothTag"`
		BoothTagPos      *string           `json:"boothTagPos"`
		PresetArt        string            `json:"presetArt"`
		UseCurrentArt    *bool             `json:"useCurrentArt"`
		Apply            bool              `json:"apply"`
	}
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid skin payload"))
		return
	}
	if err := validateDIYThemePatch(req.ScrimStyle, req.VignetteStrength, req.AmbientGlow, req.GlassBorderGlow, req.BadgeX, req.BadgeY, req.BadgeScale, req.BadgeOpacity, req.BoothTagPos); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}

	var validColors map[string]string
	if req.Colors != nil {
		validColors, err = validateThemeColors(req.Colors)
		if err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
	}
	presetArt := strings.TrimSpace(req.PresetArt)
	if presetArt != "" && !isBuiltinPresetArt(presetArt) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid presetArt: %q", presetArt))
		return
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	cur := s.loadCustomThemeLocked()
	ct := cur
	if name := strings.TrimSpace(req.Name); name != "" {
		ct.Name = name
	}
	if req.Author != "" {
		ct.Author = strings.TrimSpace(req.Author)
	}
	if validColors != nil {
		ct.Colors = validColors
	}
	if req.WallpaperOpacity != nil {
		ct.WallpaperOpacity = min(max(*req.WallpaperOpacity, 0), maxWallpaperOpacity)
	}
	if req.FocalX != nil {
		ct.FocalX = min(max(*req.FocalX, 0), 100)
	}
	if req.FocalY != nil {
		ct.FocalY = min(max(*req.FocalY, 0), 100)
	}
	if req.WallpaperScale != nil {
		ct.WallpaperScale = min(max(*req.WallpaperScale, minWallpaperScale), maxWallpaperScale)
	}
	if req.GlassOpacity != nil {
		ct.GlassOpacity = min(max(*req.GlassOpacity, minGlassOpacity), maxGlassOpacity)
	}
	if slices.Contains(validGlassTints, strings.TrimSpace(req.GlassTint)) {
		ct.GlassTint = strings.TrimSpace(req.GlassTint)
	}
	if req.ScrimStyle != nil {
		ct.ScrimStyle = strings.TrimSpace(*req.ScrimStyle)
	}
	if req.VignetteStrength != nil {
		ct.VignetteStrength = *req.VignetteStrength
	}
	if req.AmbientGlow != nil {
		ct.AmbientGlow = *req.AmbientGlow
	}
	if req.GlassBorderGlow != nil {
		ct.GlassBorderGlow = *req.GlassBorderGlow
	}
	if req.BadgeX != nil {
		ct.BadgeX = *req.BadgeX
	}
	if req.BadgeY != nil {
		ct.BadgeY = *req.BadgeY
	}
	if req.BadgeScale != nil {
		ct.BadgeScale = *req.BadgeScale
	}
	if req.BadgeOpacity != nil {
		ct.BadgeOpacity = *req.BadgeOpacity
	}
	if req.BoothTag != nil {
		ct.BoothTag = sanitizeBoothTag(*req.BoothTag)
	}
	if req.BoothTagPos != nil {
		ct.BoothTagPos = strings.TrimSpace(*req.BoothTagPos)
	}

	id := strings.TrimSpace(req.ID)
	if id != "" {
		if !skinSlugRE.MatchString(id) {
			fail(w, http.StatusBadRequest, errors.New("invalid skin id"))
			return
		}
	} else {
		id = sanitizeSkinSlug(ct.Name)
	}

	var bgData []byte
	bgExt := ""
	useCurrent := req.UseCurrentArt == nil || *req.UseCurrentArt
	if presetArt != "" {
		ct.PresetArt = presetArt
	} else if useCurrent {
		if file, _, _, ok := s.findAssetLocked("wallpaper", wallpaperExts, cur.WallpaperFile); ok {
			if b, err := os.ReadFile(filepath.Join(s.uiDir(), file)); err == nil {
				if ext, _, valid := detectImageFormat(b, false); valid {
					bgData = b
					bgExt = ext
				}
			}
		} else if _, existingDir, ok := s.lookupSavedSkinDir(id); ok {
			if existingBg, _, _, ok := findAssetInDir(existingDir, "background", wallpaperExts, ""); ok {
				if root, rerr := os.OpenRoot(existingDir); rerr == nil {
					if b, err := root.ReadFile(existingBg); err == nil {
						if ext, _, valid := detectImageFormat(b, false); valid {
							bgData = b
							bgExt = ext
						}
					}
					_ = root.Close()
				}
			}
		}
	}
	slots := readDIYSlotsFromDir(s.uiDir())

	if err := s.writeSkinPackDirLocked(id, ct, bgData, bgExt, slots); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if req.Apply {
		if err := s.applySavedSkinLocked(id); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
	}
	status := s.buildThemeStatusLocked()
	respond(w, map[string]any{
		"ok":     true,
		"skinId": id,
		"theme":  status,
	})
}

func (s *Server) handleSkinArtGet(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	_, skinDir, ok := s.lookupSavedSkinDir(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.themeMu.Lock()
	file, mimeType, _, ok := findAssetInDir(skinDir, "background", wallpaperExts, "")
	var data []byte
	var err error
	if ok {
		if root, rerr := os.OpenRoot(skinDir); rerr == nil {
			data, err = root.ReadFile(file)
			_ = root.Close()
		} else {
			err = rerr
		}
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

func (s *Server) handleSkinApply(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !skinSlugRE.MatchString(id) {
		fail(w, http.StatusBadRequest, errors.New("invalid skin id"))
		return
	}
	s.themeMu.Lock()
	defer s.themeMu.Unlock()
	if err := s.applySavedSkinLocked(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		fail(w, http.StatusInternalServerError, err)
		return
	}
	respond(w, s.buildThemeStatusLocked())
}

func (s *Server) handleSkinDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	skinID, _, ok := s.lookupSavedSkinDir(id)
	if !ok {
		if !skinSlugRE.MatchString(id) {
			fail(w, http.StatusBadRequest, errors.New("invalid skin id"))
			return
		}
		http.NotFound(w, r)
		return
	}
	s.themeMu.Lock()
	defer s.themeMu.Unlock()
	skinsRoot, err := os.OpenRoot(s.skinsDir())
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rmErr := skinsRoot.RemoveAll(skinID)
	_ = skinsRoot.Close()
	if rmErr != nil {
		fail(w, http.StatusInternalServerError, rmErr)
		return
	}
	ct := s.loadCustomThemeLocked()
	if ct.ActiveSkinID == skinID {
		ct.ActiveSkinID = ""
		_ = s.saveCustomThemeLocked(ct)
	}
	respond(w, s.buildThemeStatusLocked())
}

func buildDreamSkinZip(id string, ct customThemeFile, bgData []byte, bgExt string, slots map[string]diySlotPayload) ([]byte, error) {
	ct = normalizeCustomTheme(ct)
	bgFile := ""
	bgHash := ""
	if len(bgData) > 0 && bgExt != "" {
		bgFile = "background." + bgExt
		bgHash = sha256Hex(bgData)
		ct.WallpaperFile = bgFile
		ct.PresetArt = ""
	} else {
		ct.WallpaperFile = ""
	}

	slotFiles := map[string]string{}
	slotHashes := map[string]string{}
	for _, key := range diySlotOrder {
		spec, _ := lookupDIYSlot(key)
		if pl, ok := slots[key]; ok && len(pl.Data) > 0 && slices.Contains(spec.Exts, pl.Ext) {
			fname := spec.Base + "." + pl.Ext
			slotFiles[key] = fname
			slotHashes[key] = sha256Hex(pl.Data)
			setSlotFilenameOnTheme(&ct, key, fname)
		} else {
			setSlotFilenameOnTheme(&ct, key, "")
		}
	}

	themeBytes, err := json.MarshalIndent(ct, "", "  ")
	if err != nil {
		return nil, err
	}
	themeBytes = append(themeBytes, '\n')

	fmtTag := dreamSkinFormatV1
	if len(slotFiles) > 0 {
		fmtTag = dreamSkinFormatV2
	}
	now := time.Now().UTC().Format(time.RFC3339)
	mf := savedSkinManifest{
		Format:           fmtTag,
		ID:               id,
		Name:             ct.Name,
		Author:           ct.Author,
		CreatedAt:        now,
		UpdatedAt:        now,
		BackgroundFile:   bgFile,
		BackgroundSHA256: bgHash,
		SlotFiles:        slotFiles,
		SlotSHA256:       slotHashes,
		PresetArt:        ct.PresetArt,
		ThemeSHA256:      sha256Hex(themeBytes),
	}
	mfBytes, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		return nil, err
	}
	mfBytes = append(mfBytes, '\n')

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	addEntry := func(name string, payload []byte, store bool) error {
		fh := &zip.FileHeader{
			Name:     name,
			Method:   zip.Deflate,
			Modified: time.Now().UTC(),
		}
		if store {
			fh.Method = zip.Store // images are already compressed
		}
		fw, err := zw.CreateHeader(fh)
		if err != nil {
			return err
		}
		_, err = fw.Write(payload)
		return err
	}
	if err := addEntry("manifest.json", mfBytes, false); err != nil {
		return nil, err
	}
	if err := addEntry("theme.json", themeBytes, false); err != nil {
		return nil, err
	}
	if bgFile != "" {
		if err := addEntry(bgFile, bgData, true); err != nil {
			return nil, err
		}
	}
	for _, key := range diySlotOrder {
		if fname, ok := slotFiles[key]; ok {
			if err := addEntry(fname, slots[key].Data, true); err != nil {
				return nil, err
			}
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeZipResponse(w http.ResponseWriter, filename string, data []byte) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.dreamskin.zip"`, filename))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

func (s *Server) handleSkinExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	skinID, skinDir, ok := s.lookupSavedSkinDir(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.themeMu.Lock()
	skinRoot, err := os.OpenRoot(skinDir)
	if err != nil {
		s.themeMu.Unlock()
		http.NotFound(w, r)
		return
	}
	themeBytes, err := skinRoot.ReadFile("theme.json")
	if err != nil {
		_ = skinRoot.Close()
		s.themeMu.Unlock()
		http.NotFound(w, r)
		return
	}
	ct, ok := parseCustomThemeJSON(themeBytes)
	if !ok {
		_ = skinRoot.Close()
		s.themeMu.Unlock()
		fail(w, http.StatusInternalServerError, errors.New("corrupt skin"))
		return
	}
	var bgData []byte
	bgExt := ""
	if bgFile, _, _, hasBg := findAssetInDir(skinDir, "background", wallpaperExts, ""); hasBg {
		if b, err := skinRoot.ReadFile(bgFile); err == nil {
			if ext, _, valid := detectImageFormat(b, false); valid {
				bgData = b
				bgExt = ext
			}
		}
	} else if isBuiltinPresetArt(ct.PresetArt) {
		if b, err := assets.ReadFile("dreamskins/" + ct.PresetArt + ".jpg"); err == nil {
			bgData = b
			bgExt = "jpg"
		}
	}
	_ = skinRoot.Close()
	slots := readDIYSlotsFromDir(skinDir)
	s.themeMu.Unlock()

	zipBytes, err := buildDreamSkinZip(skinID, ct, bgData, bgExt, slots)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeZipResponse(w, skinID, zipBytes)
}

func (s *Server) handleActiveSkinExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	var req struct {
		Name             string            `json:"name"`
		Author           string            `json:"author"`
		Colors           map[string]string `json:"colors"`
		WallpaperOpacity *int              `json:"wallpaperOpacity"`
		FocalX           *int              `json:"focalX"`
		FocalY           *int              `json:"focalY"`
		WallpaperScale   *int              `json:"wallpaperScale"`
		GlassOpacity     *int              `json:"glassOpacity"`
		GlassTint        string            `json:"glassTint"`
		ScrimStyle       *string           `json:"scrimStyle"`
		VignetteStrength *int              `json:"vignetteStrength"`
		AmbientGlow      *int              `json:"ambientGlow"`
		GlassBorderGlow  *int              `json:"glassBorderGlow"`
		BadgeX           *int              `json:"badgeX"`
		BadgeY           *int              `json:"badgeY"`
		BadgeScale       *int              `json:"badgeScale"`
		BadgeOpacity     *int              `json:"badgeOpacity"`
		BoothTag         *string           `json:"boothTag"`
		BoothTagPos      *string           `json:"boothTagPos"`
		PresetArt        string            `json:"presetArt"`
	}
	if r.Body != nil {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themeJSONMaxBytes))
		if err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid export payload"))
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				fail(w, http.StatusBadRequest, errors.New("invalid export JSON"))
				return
			}
		}
	}

	s.themeMu.Lock()
	ct := s.loadCustomThemeLocked()
	if strings.TrimSpace(req.Name) != "" {
		ct.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.Author) != "" {
		ct.Author = strings.TrimSpace(req.Author)
	}
	if len(req.Colors) > 0 {
		valid, err := validateThemeColors(req.Colors)
		if err != nil {
			s.themeMu.Unlock()
			fail(w, http.StatusBadRequest, err)
			return
		}
		ct.Colors = valid
	}
	if req.WallpaperOpacity != nil {
		ct.WallpaperOpacity = *req.WallpaperOpacity
	}
	if req.FocalX != nil {
		ct.FocalX = *req.FocalX
	}
	if req.FocalY != nil {
		ct.FocalY = *req.FocalY
	}
	if req.WallpaperScale != nil {
		ct.WallpaperScale = *req.WallpaperScale
	}
	if req.GlassOpacity != nil {
		ct.GlassOpacity = *req.GlassOpacity
	}
	if slices.Contains(validGlassTints, strings.TrimSpace(req.GlassTint)) {
		ct.GlassTint = strings.TrimSpace(req.GlassTint)
	}
	if req.ScrimStyle != nil && slices.Contains(validScrimStyles, strings.TrimSpace(*req.ScrimStyle)) {
		ct.ScrimStyle = strings.TrimSpace(*req.ScrimStyle)
	}
	if req.VignetteStrength != nil {
		ct.VignetteStrength = *req.VignetteStrength
	}
	if req.AmbientGlow != nil {
		ct.AmbientGlow = *req.AmbientGlow
	}
	if req.GlassBorderGlow != nil {
		ct.GlassBorderGlow = *req.GlassBorderGlow
	}
	if req.BadgeX != nil {
		ct.BadgeX = *req.BadgeX
	}
	if req.BadgeY != nil {
		ct.BadgeY = *req.BadgeY
	}
	if req.BadgeScale != nil {
		ct.BadgeScale = *req.BadgeScale
	}
	if req.BadgeOpacity != nil {
		ct.BadgeOpacity = *req.BadgeOpacity
	}
	if req.BoothTag != nil {
		ct.BoothTag = sanitizeBoothTag(*req.BoothTag)
	}
	if req.BoothTagPos != nil && slices.Contains(validBoothTagPositions, strings.TrimSpace(*req.BoothTagPos)) {
		ct.BoothTagPos = strings.TrimSpace(*req.BoothTagPos)
	}

	var bgData []byte
	bgExt := ""
	presetArt := strings.TrimSpace(req.PresetArt)
	if isBuiltinPresetArt(presetArt) {
		if b, err := assets.ReadFile("dreamskins/" + presetArt + ".jpg"); err == nil {
			bgData = b
			bgExt = "jpg"
		}
	} else if file, _, _, ok := s.findAssetLocked("wallpaper", wallpaperExts, ct.WallpaperFile); ok {
		if b, err := os.ReadFile(filepath.Join(s.uiDir(), file)); err == nil {
			if ext, _, valid := detectImageFormat(b, false); valid {
				bgData = b
				bgExt = ext
			}
		}
	} else if isBuiltinPresetArt(ct.PresetArt) {
		if b, err := assets.ReadFile("dreamskins/" + ct.PresetArt + ".jpg"); err == nil {
			bgData = b
			bgExt = "jpg"
		}
	}
	slots := readDIYSlotsFromDir(s.uiDir())
	s.themeMu.Unlock()

	slug := sanitizeSkinSlug(ct.Name)
	zipBytes, err := buildDreamSkinZip(slug, ct, bgData, bgExt, slots)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	writeZipResponse(w, slug, zipBytes)
}

func (s *Server) handleSkinImport(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	zipBytes, status, err := readUploadedBytes(w, r, skinPackZipMaxBytes*2)
	if err != nil {
		fail(w, status, err)
		return
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid .zip DreamSkin pack"))
		return
	}
	if len(zr.File) == 0 || len(zr.File) > skinPackMaxEntriesV2 {
		fail(w, http.StatusBadRequest, fmt.Errorf("DreamSkin pack must contain 1..%d entries", skinPackMaxEntriesV2))
		return
	}

	var (
		totalExpanded int64
		manifestRaw   []byte
		themeRaw      []byte
		bgRaw         []byte
		bgExt         string
		bgName        string
	)
	slotPayloads := map[string]diySlotPayload{}
	slotNames := map[string]string{}

	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			fail(w, http.StatusBadRequest, fmt.Errorf("unsafe zip path: %q", f.Name))
			return
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			fail(w, http.StatusBadRequest, errors.New("symlinks are not permitted in DreamSkin packs"))
			return
		}
		clean := path.Clean(name)
		// Allow flat files or single-level root folder wrapper (e.g. my-skin/theme.json).
		parts := strings.Split(clean, "/")
		if len(parts) > 2 || parts[0] == "" || parts[0] == "." || parts[0] == ".." {
			fail(w, http.StatusBadRequest, fmt.Errorf("unsupported nested path in DreamSkin pack: %q", f.Name))
			return
		}
		base := parts[len(parts)-1]
		if strings.HasPrefix(base, ".") || strings.HasPrefix(clean, "__MACOSX") {
			continue
		}

		rc, err := f.Open()
		if err != nil {
			fail(w, http.StatusBadRequest, errors.New("could not read zip entry"))
			return
		}
		remaining := skinPackMaxExpandedV2 - totalExpanded
		if remaining <= 0 {
			rc.Close()
			fail(w, http.StatusRequestEntityTooLarge, errors.New("DreamSkin pack exceeds expanded size limit"))
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, remaining+1))
		rc.Close()
		if readErr != nil {
			fail(w, http.StatusBadRequest, errors.New("could not read zip entry"))
			return
		}
		totalExpanded += int64(len(data))
		if totalExpanded > skinPackMaxExpandedV2 {
			fail(w, http.StatusRequestEntityTooLarge, errors.New("DreamSkin pack exceeds expanded size limit"))
			return
		}

		switch base {
		case "manifest.json":
			if len(data) > themeJSONMaxBytes {
				fail(w, http.StatusBadRequest, errors.New("manifest.json too large"))
				return
			}
			manifestRaw = data
		case "theme.json":
			if len(data) > themeJSONMaxBytes {
				fail(w, http.StatusBadRequest, errors.New("theme.json too large"))
				return
			}
			themeRaw = data
		default:
			if _, ok := isAllowedAssetFilename("background", base, wallpaperExts); ok {
				if int64(len(data)) > wallpaperMaxBytes {
					fail(w, http.StatusRequestEntityTooLarge, errors.New("background artwork exceeds 8 MiB limit"))
					return
				}
				ext, _, valid := detectImageFormat(data, false)
				if !valid {
					fail(w, http.StatusBadRequest, errors.New("background image has invalid format"))
					return
				}
				bgRaw = data
				bgExt = ext
				bgName = base
			} else if spec, ok := matchDIYSlotZipFilename(base); ok {
				if int64(len(data)) > spec.MaxBytes {
					fail(w, http.StatusRequestEntityTooLarge, fmt.Errorf("%s asset exceeds size limit", spec.Key))
					return
				}
				ext, _, valid := detectImageFormat(data, false)
				if !valid || !slices.Contains(spec.Exts, ext) {
					fail(w, http.StatusBadRequest, fmt.Errorf("%s image has invalid format", spec.Key))
					return
				}
				slotPayloads[spec.Key] = diySlotPayload{Slot: spec.Key, Ext: ext, Data: data}
				slotNames[spec.Key] = base
			}
		}
	}

	if len(themeRaw) == 0 {
		fail(w, http.StatusBadRequest, errors.New("DreamSkin pack is missing theme.json"))
		return
	}

	// Strictly validate all color tokens inside theme.json (reject unknown/invalid hex tokens).
	var strictCheck struct {
		Colors map[string]string `json:"colors"`
	}
	if err := json.Unmarshal(themeRaw, &strictCheck); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid theme.json in DreamSkin pack"))
		return
	}
	if strictCheck.Colors != nil {
		if _, err := validateThemeColors(strictCheck.Colors); err != nil {
			fail(w, http.StatusBadRequest, err)
			return
		}
	}
	ct, ok := parseCustomThemeJSON(themeRaw)
	if !ok {
		fail(w, http.StatusBadRequest, errors.New("invalid theme.json in DreamSkin pack"))
		return
	}

	var mf savedSkinManifest
	if len(manifestRaw) > 0 {
		if err := json.Unmarshal(manifestRaw, &mf); err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid manifest.json in DreamSkin pack"))
			return
		}
		if mf.Format != "" && mf.Format != dreamSkinFormatV1 && mf.Format != dreamSkinFormatV2 {
			fail(w, http.StatusBadRequest, fmt.Errorf("unsupported DreamSkin format: %q", mf.Format))
			return
		}
		if mf.ThemeSHA256 != "" && !strings.EqualFold(mf.ThemeSHA256, sha256Hex(themeRaw)) {
			fail(w, http.StatusBadRequest, errors.New("theme.json SHA-256 checksum mismatch"))
			return
		}
		if mf.BackgroundSHA256 != "" {
			if len(bgRaw) == 0 || !strings.EqualFold(mf.BackgroundSHA256, sha256Hex(bgRaw)) {
				fail(w, http.StatusBadRequest, errors.New("background artwork SHA-256 checksum mismatch"))
				return
			}
		}
		if mf.BackgroundFile != "" && bgName != "" && mf.BackgroundFile != bgName {
			fail(w, http.StatusBadRequest, errors.New("manifest backgroundFile does not match archive image"))
			return
		}
		for slotKey, wantHash := range mf.SlotSHA256 {
			if wantHash == "" {
				continue
			}
			pl, present := slotPayloads[slotKey]
			if !present || !strings.EqualFold(wantHash, sha256Hex(pl.Data)) {
				fail(w, http.StatusBadRequest, fmt.Errorf("%s asset SHA-256 checksum mismatch", slotKey))
				return
			}
		}
		for slotKey, wantName := range mf.SlotFiles {
			if wantName != "" && slotNames[slotKey] != "" && wantName != slotNames[slotKey] {
				fail(w, http.StatusBadRequest, fmt.Errorf("manifest slotFiles[%s] does not match archive image", slotKey))
				return
			}
		}
		if strings.TrimSpace(mf.Name) != "" {
			ct.Name = strings.TrimSpace(mf.Name)
		}
		if strings.TrimSpace(mf.Author) != "" {
			ct.Author = strings.TrimSpace(mf.Author)
		}
		if len(bgRaw) == 0 && isBuiltinPresetArt(mf.PresetArt) {
			ct.PresetArt = mf.PresetArt
		}
	}

	id := sanitizeSkinSlug(mf.ID)
	if !skinSlugRE.MatchString(strings.TrimSpace(mf.ID)) {
		id = sanitizeSkinSlug(ct.Name)
	}

	applyNow := false
	if rawApply := r.URL.Query().Get("apply"); rawApply != "" {
		if b, ok := parseBoolParam(rawApply); ok {
			applyNow = b
		}
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	if err := s.writeSkinPackDirLocked(id, ct, bgRaw, bgExt, slotPayloads); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	if applyNow {
		if err := s.applySavedSkinLocked(id); err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
	}
	respond(w, map[string]any{
		"ok":     true,
		"skinId": id,
		"theme":  s.buildThemeStatusLocked(),
	})
}
