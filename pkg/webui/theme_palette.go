package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// ExtractedPalette captures the dual-color extraction & WCAG 2.1 anti-collision /
// inverse-color telemetry computed automatically from a wallpaper image.
type ExtractedPalette struct {
	Accent1             string   `json:"accent1"`
	Accent2             string   `json:"accent2"`
	Swatches            []string `json:"swatches"`
	AmbientHex          string   `json:"ambientHex"`
	AvgLuminance        float64  `json:"avgLuminance"`
	TopLuminance        float64  `json:"topLuminance"`
	PeakLuminance       float64  `json:"peakLuminance"`
	RecommendedGlass    int      `json:"recommendedGlass"`
	RecommendedOpacity  int      `json:"recommendedOpacity"`
	ContrastText        float64  `json:"contrastText"`
	ContrastMuted       float64  `json:"contrastMuted"`
	ContrastAccent1     float64  `json:"contrastAccent1"`
	ContrastAccent2     float64  `json:"contrastAccent2"`
	Accent1InverseInk   string   `json:"accent1InverseInk"`
	Accent2InverseInk   string   `json:"accent2InverseInk"`
	InverseContrast1    float64  `json:"inverseContrast1"`
	InverseContrast2    float64  `json:"inverseContrast2"`
	WCAGLevel           string   `json:"wcagLevel"`
	AutoAdjustedGlass   bool     `json:"autoAdjustedGlass"`
	AntiCollisionShifts int      `json:"antiCollisionShifts"`
}

type rgb8 struct {
	r, g, b uint8
}

type wallpaperAnalysis struct {
	accent1    rgb8
	accent2    rgb8
	swatches   []rgb8
	ambient    rgb8
	avgLum     float64
	topLum     float64
	peakLum    float64
	hueDelta12 float64
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func rgbToHex(c rgb8) string {
	return fmt.Sprintf("#%02x%02x%02x", c.r, c.g, c.b)
}

func argbToHex(a uint8, c rgb8) string {
	return fmt.Sprintf("#%02x%02x%02x%02x", a, c.r, c.g, c.b)
}

func parseHexRGB(hex string) (rgb8, uint8, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) == 6 {
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return rgb8{}, 0, false
		}
		return rgb8{uint8(v >> 16), uint8(v >> 8), uint8(v)}, 255, true
	}
	if len(s) == 8 {
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return rgb8{}, 0, false
		}
		return rgb8{uint8(v >> 16), uint8(v >> 8), uint8(v)}, uint8(v >> 24), true
	}
	return rgb8{}, 0, false
}

func mixRGB(a, b rgb8, t float64) rgb8 {
	t = clamp01(t)
	return rgb8{
		r: clampU8(float64(a.r) + (float64(b.r)-float64(a.r))*t),
		g: clampU8(float64(a.g) + (float64(b.g)-float64(a.g))*t),
		b: clampU8(float64(a.b) + (float64(b.b)-float64(a.b))*t),
	}
}

func rgbDist(a, b rgb8) float64 {
	dr := float64(a.r) - float64(b.r)
	dg := float64(a.g) - float64(b.g)
	db := float64(a.b) - float64(b.b)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

func srgbToLinear(u uint8) float64 {
	v := float64(u) / 255.0
	if v <= 0.03928 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func linearToSrgbU8(l float64) uint8 {
	l = clamp01(l)
	var v float64
	if l <= 0.0031308 {
		v = l * 12.92
	} else {
		v = 1.055*math.Pow(l, 1.0/2.4) - 0.055
	}
	return clampU8(v * 255.0)
}

// relLuminance returns the WCAG 2.1 relative luminance in [0, 1].
func relLuminance(c rgb8) float64 {
	return 0.2126*srgbToLinear(c.r) + 0.7152*srgbToLinear(c.g) + 0.0722*srgbToLinear(c.b)
}

// wcagContrast returns the WCAG 2.1 contrast ratio in [1, 21].
func wcagContrast(a, b rgb8) float64 {
	la := relLuminance(a)
	lb := relLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// compositeOver blends fg (with alpha in [0,1]) over opaque bg in sRGB space.
func compositeOver(fg rgb8, alpha float64, bg rgb8) rgb8 {
	a := clamp01(alpha)
	return rgb8{
		r: clampU8(float64(fg.r)*a + float64(bg.r)*(1-a)),
		g: clampU8(float64(fg.g)*a + float64(bg.g)*(1-a)),
		b: clampU8(float64(fg.b)*a + float64(bg.b)*(1-a)),
	}
}

func rgbToHSV(c rgb8) (h, s, v float64) {
	rf := float64(c.r) / 255.0
	gf := float64(c.g) / 255.0
	bf := float64(c.b) / 255.0
	mx := math.Max(rf, math.Max(gf, bf))
	mn := math.Min(rf, math.Min(gf, bf))
	d := mx - mn
	v = mx
	if mx > 0 {
		s = d / mx
	}
	if d > 1e-6 {
		switch mx {
		case rf:
			h = math.Mod((gf-bf)/d, 6.0)
		case gf:
			h = (bf-rf)/d + 2.0
		default:
			h = (rf-gf)/d + 4.0
		}
		h *= 60.0
		if h < 0 {
			h += 360.0
		}
	}
	return h, s, v
}

func hsvToRGB(h, s, v float64) rgb8 {
	h = math.Mod(h, 360.0)
	if h < 0 {
		h += 360.0
	}
	s = clamp01(s)
	v = clamp01(v)
	c := v * s
	x := c * (1.0 - math.Abs(math.Mod(h/60.0, 2.0)-1.0))
	m := v - c
	var rf, gf, bf float64
	switch {
	case h < 60:
		rf, gf, bf = c, x, 0
	case h < 120:
		rf, gf, bf = x, c, 0
	case h < 180:
		rf, gf, bf = 0, c, x
	case h < 240:
		rf, gf, bf = 0, x, c
	case h < 300:
		rf, gf, bf = x, 0, c
	default:
		rf, gf, bf = c, 0, x
	}
	return rgb8{
		r: clampU8((rf + m) * 255.0),
		g: clampU8((gf + m) * 255.0),
		b: clampU8((bf + m) * 255.0),
	}
}

func hueDistDeg(h1, h2 float64) float64 {
	d := math.Abs(h1 - h2)
	if d > 180 {
		d = 360 - d
	}
	return d
}

// extractWallpaperDualPalette decodes PNG/JPEG image bytes, measures overall, top-bar,
// and 90th-percentile luminance, and extracts two distinct vibrant accents separated by
// at least 32° in hue (plus up to 5 clickable swatches and an ambient tint).
func extractWallpaperDualPalette(imgBytes []byte) (wallpaperAnalysis, bool) {
	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return wallpaperAnalysis{}, false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return wallpaperAnalysis{}, false
	}

	const gridW, gridH = 96, 60
	cols := min(w, gridW)
	rows := min(h, gridH)

	type hueBin struct {
		weight float64
		r, g   float64
		b      float64
	}
	const numBins = 36 // 10° per hue sector
	var bins [numBins]hueBin

	lums := make([]float64, 0, cols*rows)
	var sumLum, topLumSum float64
	var topCount int
	var ambW, ambR, ambG, ambB float64
	var allR, allG, allB float64

	topLimit := max(1, int(math.Round(float64(rows)*0.18)))

	for gy := 0; gy < rows; gy++ {
		sy := b.Min.Y + (gy*h)/rows
		for gx := 0; gx < cols; gx++ {
			sx := b.Min.X + (gx*w)/cols
			cr, cg, cb, ca := img.At(sx, sy).RGBA()
			if ca < 0x4000 {
				continue
			}
			px := rgb8{uint8(cr >> 8), uint8(cg >> 8), uint8(cb >> 8)}
			lum := relLuminance(px)
			lums = append(lums, lum)
			sumLum += lum
			if gy < topLimit {
				topLumSum += lum
				topCount++
			}
			allR += float64(px.r)
			allG += float64(px.g)
			allB += float64(px.b)

			hue, sat, val := rgbToHSV(px)
			if sat > 0.14 && val > 0.12 && val < 0.94 {
				wAmb := sat * (1.0 - math.Abs(val-0.48))
				ambW += wAmb
				ambR += float64(px.r) * wAmb
				ambG += float64(px.g) * wAmb
				ambB += float64(px.b) * wAmb
			}

			// Ignore washed-out sky/white or near-black shadows when scoring chromatic accents.
			if sat < 0.22 || val < 0.16 || (lum > 0.90 && sat < 0.42) {
				continue
			}
			// Favor vibrant, mid-bright DJ-readable tones over muddy darks or chalky whites.
			valFactor := 1.0 - math.Abs(val-0.74)*0.85
			if valFactor < 0.25 {
				valFactor = 0.25
			}
			weight := (0.30 + sat*sat*2.2) * valFactor
			bi := int(math.Floor(hue/10.0)) % numBins
			if bi < 0 {
				bi += numBins
			}
			bins[bi].weight += weight
			bins[bi].r += float64(px.r) * weight
			bins[bi].g += float64(px.g) * weight
			bins[bi].b += float64(px.b) * weight
		}
	}

	if len(lums) == 0 {
		return wallpaperAnalysis{}, false
	}
	avgLum := sumLum / float64(len(lums))
	topLum := avgLum
	if topCount > 0 {
		topLum = topLumSum / float64(topCount)
	}
	sort.Float64s(lums)
	p90Idx := int(float64(len(lums)-1) * 0.90)
	peakLum := lums[p90Idx]

	var ambient rgb8
	if ambW > 0 {
		ambient = rgb8{clampU8(ambR / ambW), clampU8(ambG / ambW), clampU8(ambB / ambW)}
	} else {
		n := float64(len(lums))
		ambient = rgb8{clampU8(allR / n), clampU8(allG / n), clampU8(allB / n)}
	}

	// Merge contiguous / neighboring hue sectors into smooth chromatic peaks.
	type cluster struct {
		weight float64
		rgb    rgb8
		hue    float64
	}
	var rawClusters []cluster
	for i := 0; i < numBins; i++ {
		if bins[i].weight <= 0 {
			continue
		}
		// Include ±1 neighbor (30° window) only if current bin is a local peak or strong isolated sector.
		prev := bins[(i+numBins-1)%numBins].weight
		next := bins[(i+1)%numBins].weight
		if bins[i].weight < prev || bins[i].weight < next {
			continue
		}
		wSum := bins[i].weight
		rSum := bins[i].r
		gSum := bins[i].g
		bSum := bins[i].b
		for _, off := range []int{-1, 1} {
			nb := bins[(i+off+numBins)%numBins]
			if nb.weight > 0 {
				wSum += nb.weight * 0.65
				rSum += nb.r * 0.65
				gSum += nb.g * 0.65
				bSum += nb.b * 0.65
			}
		}
		cRGB := rgb8{clampU8(rSum / wSum), clampU8(gSum / wSum), clampU8(bSum / wSum)}
		ch, _, _ := rgbToHSV(cRGB)
		rawClusters = append(rawClusters, cluster{weight: wSum, rgb: cRGB, hue: ch})
	}
	// Fallback: if circular plateaus suppressed all local peaks, include all non-empty bins.
	if len(rawClusters) == 0 {
		for i := 0; i < numBins; i++ {
			if bins[i].weight <= 0 {
				continue
			}
			cRGB := rgb8{
				clampU8(bins[i].r / bins[i].weight),
				clampU8(bins[i].g / bins[i].weight),
				clampU8(bins[i].b / bins[i].weight),
			}
			ch, _, _ := rgbToHSV(cRGB)
			rawClusters = append(rawClusters, cluster{weight: bins[i].weight, rgb: cRGB, hue: ch})
		}
	}
	sort.Slice(rawClusters, func(i, j int) bool {
		return rawClusters[i].weight > rawClusters[j].weight
	})

	// Pick Primary Accent 1 + Secondary Accent 2 (strictly ΔHue >= 32° & RGB dist >= 56) + up to 5 swatches.
	var accent1, accent2 rgb8
	var swatches []rgb8
	var hasA1, hasA2 bool
	var h1 float64

	if len(rawClusters) > 0 {
		accent1 = normalizeExtractedAccent(rawClusters[0].rgb)
		h1, _, _ = rgbToHSV(accent1)
		hasA1 = true
		swatches = append(swatches, accent1)
		for _, cl := range rawClusters[1:] {
			cand := normalizeExtractedAccent(cl.rgb)
			ch, _, _ := rgbToHSV(cand)
			if !hasA2 && hueDistDeg(h1, ch) >= 32.0 && rgbDist(accent1, cand) >= 56.0 {
				accent2 = cand
				hasA2 = true
				swatches = append(swatches, cand)
				continue
			}
		}
		for _, cl := range rawClusters[1:] {
			if len(swatches) >= 5 {
				break
			}
			cand := normalizeExtractedAccent(cl.rgb)
			ch, _, _ := rgbToHSV(cand)
			distinct := true
			for _, existing := range swatches {
				eh, _, _ := rgbToHSV(existing)
				if hueDistDeg(eh, ch) < 22.0 || rgbDist(existing, cand) < 48.0 {
					distinct = false
					break
				}
			}
			if distinct {
				swatches = append(swatches, cand)
			}
		}
	}

	if !hasA1 {
		// Pure grayscale/monochrome wallpaper fallback: warm gold + crisp cyan-teal.
		accent1 = rgb8{245, 184, 65}
		accent2 = rgb8{56, 224, 212}
		swatches = []rgb8{accent1, accent2}
	} else if !hasA2 {
		// Monochromatic wallpaper: synthesize harmonious split-accent rotated +48° in hue.
		h, s, v := rgbToHSV(accent1)
		accent2 = hsvToRGB(h+48.0, math.Max(0.62, math.Min(0.88, s)), math.Max(0.82, math.Min(0.96, v)))
		swatches = append([]rgb8{accent1, accent2}, swatches[1:]...)
		if len(swatches) > 5 {
			swatches = swatches[:5]
		}
	}

	h1Final, _, _ := rgbToHSV(accent1)
	h2Final, _, _ := rgbToHSV(accent2)
	return wallpaperAnalysis{
		accent1:    accent1,
		accent2:    accent2,
		swatches:   swatches,
		ambient:    ambient,
		avgLum:     avgLum,
		topLum:     topLum,
		peakLum:    peakLum,
		hueDelta12: hueDistDeg(h1Final, h2Final),
	}, true
}

func normalizeExtractedAccent(c rgb8) rgb8 {
	h, s, v := rgbToHSV(c)
	if s < 0.45 {
		s = 0.45
	}
	if s > 0.92 {
		s = 0.92
	}
	if v < 0.72 {
		v = 0.72
	}
	if v > 0.98 {
		v = 0.98
	}
	return hsvToRGB(h, s, v)
}

// chooseInverseInk returns the highest-contrast ink (#090b12 dark or #ffffff light)
// for text/icons rendered on top of an accent pill/button, along with its contrast ratio.
func chooseInverseInk(bg rgb8) (rgb8, float64) {
	darkInk := rgb8{9, 11, 18}
	lightInk := rgb8{255, 255, 255}
	crDark := wcagContrast(bg, darkInk)
	crLight := wcagContrast(bg, lightInk)
	if crDark >= crLight {
		return darkInk, crDark
	}
	return lightInk, crLight
}

// guardAccentWCAG enforces WCAG 2.1 contrast (>= minSurfaceCR against worst-case smoked glass),
// anti-collision against white text & elevated surfaces, and guarantees that the chosen
// inverse ink achieves >= minInkCR so active buttons/tabs/pads never lose legibility.
func guardAccentWCAG(c rgb8, glassBackdrop, surface3Solid, primaryText rgb8, minSurfaceCR, minInkCR float64) (rgb8, rgb8, float64, int) {
	shifts := 0
	h, s, v := rgbToHSV(c)
	cur := c

	// 1. Lift brightness if too dark against smoked glass or surface03.
	for i := 0; i < 28; i++ {
		crBg := wcagContrast(cur, glassBackdrop)
		crS3 := wcagContrast(cur, surface3Solid)
		if crBg >= minSurfaceCR && crS3 >= 3.1 {
			break
		}
		shifts++
		if v < 0.98 {
			v = math.Min(0.99, v+0.04)
		} else {
			// Pure blues/violets need slightly lower saturation to raise WCAG luminance.
			s = math.Max(0.38, s-0.05)
		}
		cur = hsvToRGB(h, s, v)
	}

	// 2. Anti-collision against bright primary text (prevent chalky near-white accents).
	if rgbDist(cur, primaryText) < 52.0 && s < 0.78 {
		s = math.Min(0.86, s+0.18)
		v = math.Max(0.76, v-0.06)
		cur = hsvToRGB(h, s, v)
		shifts++
		// Re-verify glass contrast after saturation boost.
		for i := 0; i < 10 && wcagContrast(cur, glassBackdrop) < minSurfaceCR; i++ {
			v = math.Min(0.98, v+0.03)
			s = math.Max(0.45, s-0.03)
			cur = hsvToRGB(h, s, v)
			shifts++
		}
	}

	// 3. Inverse-ink ("反色") dead-zone guard: avoid mid-luminance tones where neither
	// black nor white ink clears minInkCR (target >= 6.0:1).
	ink, inkCR := chooseInverseInk(cur)
	if inkCR < minInkCR {
		// Prefer lifting toward bright accent + dark ink so accent also stays vibrant on dark glass.
		best := cur
		bestInk := ink
		bestCR := inkCR
		hTry, sTry, vTry := rgbToHSV(cur)
		for i := 0; i < 14; i++ {
			vTry = math.Min(0.99, vTry+0.035)
			if vTry >= 0.98 {
				sTry = math.Max(0.42, sTry-0.04)
			}
			cand := hsvToRGB(hTry, sTry, vTry)
			if wcagContrast(cand, glassBackdrop) >= minSurfaceCR && rgbDist(cand, primaryText) >= 44.0 {
				ci, ccr := chooseInverseInk(cand)
				if ccr > bestCR {
					best, bestInk, bestCR = cand, ci, ccr
					shifts++
				}
				if bestCR >= minInkCR {
					break
				}
			}
		}
		cur, ink, inkCR = best, bestInk, bestCR
	}
	return cur, ink, inkCR, shifts
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// sanitizeFocusAccent prevents yellow/chartreuse hues (42°..98°) from turning into
// muddy olive-khaki when blended onto dark obsidian glass containers (e.g. SearchBox).
func sanitizeFocusAccent(c rgb8) rgb8 {
	h, s, v := rgbToHSV(c)
	if h >= 42.0 && h <= 98.0 {
		h = 26.0 // warm amber-coral glass tint instead of olive-green mud
		if s > 0.72 {
			s = 0.72
		}
		return hsvToRGB(h, s, v)
	}
	return c
}

// synthesizeDualToneDreamSkin builds a complete 50-token DreamSkin smoked-glass color map
// from two extracted accents + wallpaper luminance measurements, enforcing WCAG 2.1 contrast,
// anti-collision, bright-sky adaptive glass opacity, and automatic inverse-color ink.
func synthesizeDualToneDreamSkin(
	an wallpaperAnalysis,
	tintMode string,
	reqGlassOpacity int,
	reqWallpaperOpacity int,
	autoTuneGlass bool,
) (map[string]string, int, int, ExtractedPalette) {
	if !slices.Contains(validGlassTints, tintMode) {
		tintMode = "obsidian"
	}
	glassPct := reqGlassOpacity
	if glassPct < minGlassOpacity || glassPct > maxGlassOpacity {
		glassPct = defaultGlassOpacity
	}
	wpOpacity := reqWallpaperOpacity
	if wpOpacity <= 0 || wpOpacity > maxWallpaperOpacity {
		wpOpacity = defaultWallpaperOpacity
	}

	// Worst-case wallpaper luminance driving bright-sky/daylight adaptive scrim protection.
	effectiveBgLum := math.Max(an.avgLum, math.Max(an.topLum*0.82, an.peakLum*0.58))
	autoAdjusted := false
	if autoTuneGlass {
		// Bright top sky or daylight anime art (e.g. sunset crosswalk): balance crisp
		// smoked glass (56%-68%) with moderated wallpaper brightness so artwork shines
		// through smoothly while top-bar icons & list text stay WCAG AAA sharp.
		if effectiveBgLum > 0.34 || an.topLum > 0.48 {
			recGlass := int(math.Round(52.0 + (effectiveBgLum-0.28)*40.0))
			if recGlass < 58 {
				recGlass = 58
			}
			if recGlass > 68 {
				recGlass = 68
			}
			if glassPct < recGlass {
				glassPct = recGlass
				autoAdjusted = true
			}
			recWp := int(math.Round(74.0 - (effectiveBgLum-0.30)*24.0))
			if recWp < 60 {
				recWp = 60
			}
			if recWp > 72 {
				recWp = 72
			}
			if wpOpacity > recWp {
				wpOpacity = recWp
				autoAdjusted = true
			}
		} else {
			// Dark moody wallpaper: let more artwork glow through lighter smoked glass.
			if glassPct > 58 {
				glassPct = 50
				autoAdjusted = true
			}
			if wpOpacity < 72 {
				wpOpacity = 76
				autoAdjusted = true
			}
		}
	}

	// Compute smoked-glass base tint.
	baseRGB := rgb8{8, 9, 14}
	switch tintMode {
	case "tinted":
		baseRGB = mixRGB(rgb8{7, 8, 13}, an.ambient, 0.22)
	case "midnight":
		baseRGB = rgb8{6, 11, 24}
	}
	s1 := baseRGB
	s2 := mixRGB(baseRGB, rgb8{24, 28, 40}, 0.30)
	s3 := mixRGB(baseRGB, rgb8{40, 46, 64}, 0.42)
	s4 := mixRGB(baseRGB, rgb8{66, 74, 98}, 0.50)

	// Model worst-case background luminance after EmbeddedMainWindow's scrim gradient.
	scrimDim := clamp01(1.0 - float64(wpOpacity)/100.0)
	if scrimDim < 0.10 {
		scrimDim = 0.10
	}
	topScrim := math.Min(0.92, scrimDim+0.22)
	worstPanelBgLum := math.Max(effectiveBgLum*(1.0-scrimDim), an.topLum*(1.0-topScrim))
	bgGrayU8 := linearToSrgbU8(worstPanelBgLum)
	worstBgRGB := rgb8{bgGrayU8, bgGrayU8, bgGrayU8}

	// Primary & muted text start clean and slightly harmonized toward the wallpaper mood.
	font02 := mixRGB(rgb8{248, 250, 253}, an.accent1, 0.04)
	font01 := mixRGB(rgb8{198, 206, 222}, an.accent2, 0.05)

	// Guarantee alpha-composited text contrast >= 7.0:1 (AAA) on surface01/surface02.
	a1Pct := glassPct
	for a1Pct < 88 {
		effS1 := compositeOver(s1, float64(a1Pct)/100.0, worstBgRGB)
		effS2 := compositeOver(s2, math.Min(0.94, float64(a1Pct+10)/100.0), worstBgRGB)
		if wcagContrast(font02, effS1) >= 7.0 && wcagContrast(font02, effS2) >= 7.0 {
			break
		}
		a1Pct += 4
		autoAdjusted = true
	}
	if a1Pct > maxGlassOpacity {
		a1Pct = maxGlassOpacity
	}
	a2Pct := min(92, a1Pct+10)
	a3Pct := min(94, a1Pct+18)
	a4Pct := min(96, a1Pct+26)

	effS1 := compositeOver(s1, float64(a1Pct)/100.0, worstBgRGB)
	effS2 := compositeOver(s2, float64(a2Pct)/100.0, worstBgRGB)
	worstSurface := effS1
	if relLuminance(effS2) > relLuminance(effS1) {
		worstSurface = effS2
	}

	shifts := 0
	if wcagContrast(font02, worstSurface) < 7.0 {
		font02 = rgb8{255, 255, 255}
		shifts++
	}
	for i := 0; i < 12 && wcagContrast(font01, worstSurface) < 4.8; i++ {
		font01 = mixRGB(font01, rgb8{255, 255, 255}, 0.16)
		shifts++
	}

	// WCAG 2.1 Anti-Collision & Inverse-Color Guard on BOTH extracted accents!
	acc1, inv1, invCR1, s1Shifts := guardAccentWCAG(an.accent1, worstSurface, s3, font02, 4.8, 6.2)
	acc2, inv2, invCR2, s2Shifts := guardAccentWCAG(an.accent2, worstSurface, s3, font02, 4.8, 5.5)
	shifts += s1Shifts + s2Shifts

	// Verify Accent 2 remains visually distinct from Accent 1 after WCAG shifting.
	h1, _, _ := rgbToHSV(acc1)
	h2, s2H, v2H := rgbToHSV(acc2)
	if hueDistDeg(h1, h2) < 28.0 || rgbDist(acc1, acc2) < 52.0 {
		acc2 = hsvToRGB(h1+52.0, math.Max(0.62, s2H), math.Max(0.84, v2H))
		acc2, inv2, invCR2, _ = guardAccentWCAG(acc2, worstSurface, s3, font02, 4.8, 5.5)
		shifts++
	}

	// Pressed/hover companion active02Color: harmoniously blends primary + secondary
	// while keeping the exact same inverse-ink polarity as active01Color.
	accPressed := mixRGB(acc1, acc2, 0.24)
	if inv1.r < 128 {
		// Dark ink on bright accent -> darken slightly on press while staying >= 5.2:1 with dark ink.
		accPressed = mixRGB(accPressed, rgb8{0, 0, 0}, 0.12)
		if wcagContrast(accPressed, inv1) < 5.2 {
			accPressed = mixRGB(acc1, rgb8{0, 0, 0}, 0.10)
		}
	} else {
		// White ink on deep accent -> deepen slightly on press.
		accPressed = mixRGB(accPressed, rgb8{0, 0, 0}, 0.18)
	}
	acc3 := mixRGB(acc1, rgb8{0, 0, 0}, 0.68)
	accFaux := mixRGB(acc1, rgb8{0, 0, 0}, 0.78)

	// Cohesive translucent focus glass (used by SearchBox pill & active Breadcrumb headers):
	// always stay in the sanitized primary accent family so yellow secondary accents never
	// produce muddy olive-khaki glass on the search bar.
	focusBase := sanitizeFocusAccent(acc1)
	f1 := mixRGB(s2, focusBase, 0.16)
	f2 := mixRGB(s3, focusBase, 0.24)
	f1Alpha := min(80, a1Pct+12)
	f2Alpha := min(84, a1Pct+18)
	for i := 0; i < 8 && wcagContrast(font02, compositeOver(f1, float64(f1Alpha)/100.0, worstBgRGB)) < 7.0; i++ {
		f1 = mixRGB(f1, rgb8{8, 10, 16}, 0.22)
		shifts++
	}
	for i := 0; i < 8 && wcagContrast(font02, compositeOver(f2, float64(f2Alpha)/100.0, worstBgRGB)) < 7.0; i++ {
		f2 = mixRGB(f2, rgb8{8, 10, 16}, 0.22)
		shifts++
	}

	icon02 := mixRGB(font02, rgb8{255, 255, 255}, 0.20)
	icon01 := mixRGB(font01, rgb8{240, 244, 252}, 0.10)
	icon03 := mixRGB(font01, s3, 0.38)
	gridRGB := rgb8{
		clampU8(float64(s4.r) + 36),
		clampU8(float64(s4.g) + 36),
		clampU8(float64(s4.b) + 36),
	}

	colors := stockStyleColors()
	colors["base01Color"] = "#00000000"
	colors["opaqueBase01Color"] = argbToHex(clampU8(float64(min(92, a1Pct+26))*2.55), s1)
	colors["surfaceCast01Color"] = argbToHex(clampU8(float64(min(88, a1Pct+18))*2.55), s1)
	colors["surface01Color"] = argbToHex(clampU8(float64(a1Pct)*2.55), s1)
	colors["surface02Color"] = argbToHex(clampU8(float64(a2Pct)*2.55), s2)
	colors["surface03Color"] = argbToHex(clampU8(float64(a3Pct)*2.55), s3)
	colors["surface04Color"] = argbToHex(clampU8(float64(a4Pct)*2.55), s4)
	colors["font01Color"] = rgbToHex(font01)
	colors["font02Color"] = rgbToHex(font02)
	colors["fontStaticBrightColor"] = "#ffffff"
	colors["fontInverted02Color"] = rgbToHex(inv1)
	colors["icon01Color"] = rgbToHex(icon01)
	colors["icon02Color"] = rgbToHex(icon02)
	colors["icon03Color"] = rgbToHex(icon03)
	colors["iconStaticBrightColor"] = "#ffffff"
	colors["active01Color"] = rgbToHex(acc1)
	colors["active02Color"] = rgbToHex(accPressed)
	colors["active03Color"] = rgbToHex(acc3)
	colors["activeFauxOpacityColor"] = rgbToHex(accFaux)
	colors["activePadFontColor"] = rgbToHex(inv1)
	colors["focus01Color"] = argbToHex(clampU8(float64(f1Alpha)*2.55), f1)
	colors["focus02Color"] = argbToHex(clampU8(float64(f2Alpha)*2.55), f2)
	colors["disabled01Color"] = "#7b859a"
	colors["disabled02Color"] = argbToHex(clampU8(float64(a1Pct)*2.55), s1)
	colors["error01Color"] = "#ff546b"
	colors["loopActiveColor"] = argbToHex(158, acc1)
	colors["loopInactiveColor"] = argbToHex(96, acc2)
	colors["loopLabelBackgroundColor"] = argbToHex(214, s1)
	colors["stemsEnabledColor"] = rgbToHex(acc2)
	colors["slicer01Color"] = rgbToHex(acc1)
	colors["slicer02Color"] = rgbToHex(acc2)
	colors["gridlinesColor"] = argbToHex(110, gridRGB)
	colors["keyboardAlphanumericColor"] = argbToHex(clampU8(float64(max(92, min(96, a1Pct+26)))*2.55), s3)
	colors["keyboardNonAlphanumericColor"] = argbToHex(clampU8(float64(max(90, min(94, a1Pct+20)))*2.55), s2)
	colors["screenSaverBackgroundColor"] = "#05060b"
	colors["splashScreenBackgroundColor"] = "#05060b"

	swHex := make([]string, 0, len(an.swatches)+2)
	swHex = append(swHex, rgbToHex(acc1), rgbToHex(acc2))
	for _, sw := range an.swatches {
		hx := rgbToHex(sw)
		if !slices.Contains(swHex, hx) {
			swHex = append(swHex, hx)
		}
		if len(swHex) >= 5 {
			break
		}
	}

	crText := wcagContrast(font02, worstSurface)
	crMuted := wcagContrast(font01, worstSurface)
	crAcc1 := wcagContrast(acc1, worstSurface)
	crAcc2 := wcagContrast(acc2, worstSurface)
	wcagLevel := "AA"
	if crText >= 7.0 && crAcc1 >= 4.5 && crAcc2 >= 4.5 && invCR1 >= 6.0 {
		wcagLevel = "AAA"
	}

	pal := ExtractedPalette{
		Accent1:             rgbToHex(acc1),
		Accent2:             rgbToHex(acc2),
		Swatches:            swHex,
		AmbientHex:          rgbToHex(an.ambient),
		AvgLuminance:        round2(an.avgLum),
		TopLuminance:        round2(an.topLum),
		PeakLuminance:       round2(an.peakLum),
		RecommendedGlass:    a1Pct,
		RecommendedOpacity:  wpOpacity,
		ContrastText:        round2(crText),
		ContrastMuted:       round2(crMuted),
		ContrastAccent1:     round2(crAcc1),
		ContrastAccent2:     round2(crAcc2),
		Accent1InverseInk:   rgbToHex(inv1),
		Accent2InverseInk:   rgbToHex(inv2),
		InverseContrast1:    round2(invCR1),
		InverseContrast2:    round2(invCR2),
		WCAGLevel:           wcagLevel,
		AutoAdjustedGlass:   autoAdjusted,
		AntiCollisionShifts: shifts,
	}
	return colors, a1Pct, wpOpacity, pal
}

// handleAutoPalettePost runs automatic dual-color extraction + WCAG 2.1 anti-collision &
// inverse-color synthesis on the active custom wallpaper (or active preset art) and updates
// custom-theme.json immediately.
func (s *Server) handleAutoPalettePost(w http.ResponseWriter, r *http.Request) {
	if !s.requireThemeLocalGuard(w, r) {
		return
	}
	var req struct {
		GlassTint        *string `json:"glassTint"`
		GlassOpacity     *int    `json:"glassOpacity"`
		WallpaperOpacity *int    `json:"wallpaperOpacity"`
		AutoTuneGlass    *bool   `json:"autoTuneGlass"`
		Apply            bool    `json:"apply"`
	}
	if r.Body != nil {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, themeJSONMaxBytes))
		if err != nil {
			fail(w, http.StatusBadRequest, errors.New("invalid request body"))
			return
		}
		trimmed := bytes.TrimSpace(body)
		if len(trimmed) > 0 {
			dec := json.NewDecoder(bytes.NewReader(trimmed))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				fail(w, http.StatusBadRequest, errors.New("invalid auto-palette JSON"))
				return
			}
		}
	}
	if req.GlassTint != nil && !slices.Contains(validGlassTints, strings.TrimSpace(*req.GlassTint)) {
		fail(w, http.StatusBadRequest, fmt.Errorf("invalid glassTint: %q", *req.GlassTint))
		return
	}
	if req.GlassOpacity != nil && (*req.GlassOpacity < minGlassOpacity || *req.GlassOpacity > maxGlassOpacity) {
		fail(w, http.StatusBadRequest, fmt.Errorf("glassOpacity must be between %d and %d", minGlassOpacity, maxGlassOpacity))
		return
	}
	if req.WallpaperOpacity != nil && (*req.WallpaperOpacity < 0 || *req.WallpaperOpacity > maxWallpaperOpacity) {
		fail(w, http.StatusBadRequest, fmt.Errorf("wallpaperOpacity must be between 0 and %d", maxWallpaperOpacity))
		return
	}

	s.themeMu.Lock()
	defer s.themeMu.Unlock()

	ct := s.loadCustomThemeLocked()
	var imgBytes []byte
	if file, _, _, ok := s.findAssetLocked("wallpaper", wallpaperExts, ct.WallpaperFile); ok {
		imgBytes, _ = os.ReadFile(filepath.Join(s.uiDir(), file))
	} else if isBuiltinPresetArt(ct.PresetArt) {
		imgBytes, _ = assets.ReadFile("dreamskins/" + ct.PresetArt + ".jpg")
	}
	if len(imgBytes) == 0 {
		fail(w, http.StatusNotFound, errors.New("no active wallpaper or preset artwork available for palette extraction"))
		return
	}

	an, ok := extractWallpaperDualPalette(imgBytes)
	if !ok {
		fail(w, http.StatusUnprocessableEntity, errors.New("could not decode wallpaper pixels for dual-color extraction (use PNG or JPEG)"))
		return
	}

	tint := ct.GlassTint
	if req.GlassTint != nil {
		tint = strings.TrimSpace(*req.GlassTint)
	}
	if !slices.Contains(validGlassTints, tint) {
		tint = "obsidian"
	}
	glassPct := ct.GlassOpacity
	if req.GlassOpacity != nil {
		glassPct = *req.GlassOpacity
	}
	wpOp := ct.WallpaperOpacity
	if req.WallpaperOpacity != nil {
		wpOp = *req.WallpaperOpacity
	}
	autoTune := true
	if req.AutoTuneGlass != nil {
		autoTune = *req.AutoTuneGlass
	}

	colors, finalGlass, finalWp, pal := synthesizeDualToneDreamSkin(an, tint, glassPct, wpOp, autoTune)
	ct.Colors = colors
	ct.GlassTint = tint
	ct.GlassOpacity = finalGlass
	ct.WallpaperOpacity = finalWp
	ct.Palette = &pal
	if err := s.saveCustomThemeLocked(ct); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}

	endMut := s.beginUIMutation()
	savedUI := false
	if req.Apply {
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
