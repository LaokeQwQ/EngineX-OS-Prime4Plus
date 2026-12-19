package stems

import "strings"

// maxSourceTagModelLen caps the model suffix of an htdemucs source tag.
const maxSourceTagModelLen = 24

// SourceTag returns the short machine tag naming what made a stem file:
// "htdemucs" (with ":"+model when a non-default model is recorded), "engine"
// (official Engine), "hpss" (the local renderer, including on-deck fallback
// renders), "stock" (the player's own stock Engine) or "desktop" (Engine DJ
// Desktop). An empty or unknown engine returns "" so the UI shows no label.
func SourceTag(info StemFileInfo) string {
	if strings.TrimSpace(info.Engine) == "" {
		return ""
	}
	switch NormalizeEngine(info.Engine) {
	case EngineHTDemucs:
		model := SanitizeProvenanceTag(info.Model)
		if r := []rune(model); len(r) > maxSourceTagModelLen {
			model = strings.TrimSpace(string(r[:maxSourceTagModelLen]))
		}
		if model == "" || strings.EqualFold(model, EngineHTDemucs) {
			return EngineHTDemucs
		}
		return EngineHTDemucs + ":" + model
	case EngineOfficial:
		return "engine"
	case EngineHPSS:
		return "hpss"
	case EngineStock:
		return "stock"
	case EngineDesktop:
		return "desktop"
	}
	return ""
}
