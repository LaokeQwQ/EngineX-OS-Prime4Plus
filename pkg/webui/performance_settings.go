package webui

import (
	"net/url"
	"strconv"
	"strings"
)

// The API uses camel case. The deck watches the same settings.conf as
// Key Shift (snake case, 0/1 flags). Keep old files valid and write only
// differences from the defaults; the display resets omitted keys on reload.
type performanceSetting struct {
	name, disk, initial string
	field               any // *bool, *int or *string in the caller's settings
}

func (v *uiSettings) performanceSettings() [20]performanceSetting {
	return [...]performanceSetting{
		{"rollShiftLayer", "roll_shift_layer", "0", &v.RollShiftLayer},
		{"keyPlayHold", "key_play_hold", "0", &v.KeyPlayHold},
		{"keyPlayScale", "key_play_scale", "chromatic", &v.KeyPlayScale},
		{"keyPlayGlide", "key_play_glide", "off", &v.KeyPlayGlide},
		{"keyPlayVocal", "key_play_vocal", "0", &v.KeyPlayVocal},
		{"buildCurve", "build_curve", "even", &v.BuildCurve},
		{"buildSpace", "build_space", "0", &v.BuildSpace},
		{"wordPitch", "word_pitch", "0", &v.WordPitch},
		{"wordDecay", "word_decay", "0", &v.WordDecay},
		{"relayLatch", "relay_latch", "0", &v.RelayLatch},
		{"streamStemsAuto", "stream_stems_auto", "1", &v.StreamStemsAuto},
		{"mixMemory", "mix_memory", "1", &v.MixMemory},
		{"gigMemory", "gig_memory", "1", &v.GigMemory},
		{"dropGuide", "drop_guide", "0", &v.DropGuide},
		{"vocalRadar", "vocal_radar", "0", &v.VocalRadar},
		{"guideA", "guide_a", "1", &v.GuideA},
		{"guideB", "guide_b", "2", &v.GuideB},
		{"guideCueA", "guide_cue_a", "1", &v.GuideCueA},
		{"guideCueB", "guide_cue_b", "1", &v.GuideCueB},
		{"radarBars", "radar_bars", "16", &v.RadarBars},
	}
}

func (p performanceSetting) assign(raw string) bool {
	switch dst := p.field.(type) {
	case *bool:
		switch raw {
		case "1", "true":
			*dst = true
		case "0", "false":
			*dst = false
		default:
			return false
		}
	case *string:
		if !validSceneValue(p.name, raw) {
			return false
		}
		*dst = raw
	case *int:
		if !validSceneValue(p.name, raw) {
			return false
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return false
		}
		*dst = n
	default:
		return false
	}
	return true
}

func (p performanceSetting) value() string {
	switch src := p.field.(type) {
	case *bool:
		if *src {
			return "1"
		}
		return "0"
	case *int:
		return strconv.Itoa(*src)
	case *string:
		return *src
	}
	return ""
}

func (v *uiSettings) performanceConfig() string {
	var out strings.Builder
	for _, p := range v.performanceSettings() {
		val := p.value()
		_, flag := p.field.(*bool)
		if val == p.initial || (!flag && !validSceneValue(p.name, val)) {
			continue
		}
		out.WriteString(p.disk)
		out.WriteByte('=')
		out.WriteString(val)
		out.WriteByte('\n')
	}
	return out.String()
}

// The caller works on a private copy. Apply the whole pair before checking
// it so a single request can swap decks without a transient A == B.
func (v *uiSettings) updatePerformanceSettings(q url.Values) bool {
	for _, p := range v.performanceSettings() {
		values, camel := q[p.name]
		if stored, ok := q[p.disk]; ok {
			if camel {
				return false
			}
			values = stored
		}
		if len(values) > 0 && (len(values) != 1 || !p.assign(values[0])) {
			return false
		}
	}
	return v.GuideA != v.GuideB
}
