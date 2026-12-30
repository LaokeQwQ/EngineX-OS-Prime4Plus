package offsetengine

import "slices"

// Atom is one structural quantity a decoder may trim from the start of the raw decode.
type Atom uint8

const (
	AtomF       Atom = 1 << iota // the tag frame
	AtomD                        // the extension's encoder delay
	AtomP                        // the 529-sample Layer III decoder delay, taken off with D by gapless decoders
	AtomSMPB                     // the iTunSMPB priming
	AtomElst                     // the edit list's first non-empty media_time
	AtomLastMP4                  // FFmpeg's MP4 rule: the priming parsed last wins (udta after trak: iTunSMPB, else elst)

	AtomEngineMP4Player // AAC trim in the player's cue coordinate, not the OfflineAnalyzer start
)

// AtomRBMapTag is a leading tag that rekordbox skips only on a frame-1 restart.
const AtomRBMapTag Atom = 1 << 7

// Status says how a rule is known.
type Status string

const (
	Measured Status = "measured" // reproduced by a decoder run with exact sample alignment (benchmark or real program)
	Inferred Status = "inferred" // consistent with indirect evidence (seek indexes, code reading) but not timeline-measured
	Open     Status = "open"     // contradictory or missing evidence: no Delta is produced
)

// Rule is the trim of one structural class in one decoder's timeline.
type Rule struct {
	Class    string // exact Facts.Class() value, or a prefix ending in '*'
	Trim     Atom
	Status   Status
	Evidence string
}

// Timeline is one decoder's (program's) start behaviour: an ordered rule list, first match wins.
type Timeline struct {
	Name    string
	Version int
	Rules   []Rule
	// Rates, when set, are the only sample rates the rules were established at; another rate is Open.
	Rates []int
}

// rule returns the first rule matching class.
func (t Timeline) rule(class string) (Rule, bool) {
	for _, r := range t.Rules {
		if r.Class == class || (len(r.Class) > 0 && r.Class[len(r.Class)-1] == '*' && len(class) >= len(r.Class)-1 &&
			class[:len(r.Class)-1] == r.Class[:len(r.Class)-1]) {
			return r, true
		}
	}
	return Rule{}, false
}

// ruleFor checks per-file evidence without changing encoder-based report
// classes or the Engine rules. Never turn an unobserved prefix into trim 0.
func (t Timeline) ruleFor(class string, f Facts) (Rule, bool) {
	r, ok := t.rule(class)
	if ok && t.Rates != nil && !slices.Contains(t.Rates, f.SampleRate) {
		r.Status, r.Evidence = Open, "not measured at this sample rate"
	}
	if r.Trim&AtomRBMapTag != 0 && (!f.RBMapKnown || f.RBMapStart < 0 || f.RBMapStart > 1 ||
		f.SampleRate <= 0 || f.F != frameSamples(f.SampleRate)) {
		r.Status, r.Evidence = Open, "unknown MPEG prefix, mixed timing, or restart after frame 1"
	}
	return r, ok
}

// trim evaluates a rule's atoms on f.
func trim(a Atom, f Facts) int {
	n := 0
	if a&AtomF != 0 {
		n += f.F
	}
	if a&AtomRBMapTag != 0 && f.RBMapKnown && f.RBMapStart == 1 {
		n += f.F
	}
	if a&AtomD != 0 && f.DelayField {
		n += f.D
	}
	if a&AtomP != 0 {
		n += 529 // the decoder delay; gapless decoders drop it with D, some (lame --decode, mpg123) on any MP3
	}
	if a&AtomSMPB != 0 {
		n += f.MP4.SMPBPriming
	}
	if a&AtomElst != 0 {
		n += f.MP4.ElstPriming
	}
	if a&(AtomLastMP4|AtomEngineMP4Player) != 0 {
		// libavformat mov.c parses iTunSMPB into the current stream's start_pad: before the trak there is no
		// stream yet and the tag is ignored; after it, it overrides the edit list's value.
		e := f.MP4.ElstPriming
		g := e
		if f.MP4.SMPBPriming > 0 && !f.MP4.UdtaBeforeTrak {
			g = f.MP4.SMPBPriming
		}
		if a&AtomLastMP4 != 0 {
			n += g
		}
		if a&AtomEngineMP4Player != 0 {
			// Discard at least the whole AAC packets preceding the edit.
			// Engine's player advances by e once more for the cue coordinate.
			n += max(e/1024*1024, g) + e
		}
	}
	return n
}

// Engine53 is the stock Engine 5.3.0 player timeline: libavformat 58.76.100 / libavcodec 58.134.100 (FFmpeg 4.4.3;
// 5.4.0 and Gen-2 aarch64 ship the same release). The decoder baseline was measured with H2's engine-decode,
// which replays the stock read path (open, probe, seek ts=-10000 ANY, avcodec_decode_audio4, swr) against the stock
// libraries and is bit-identical to PCM tapped inside the stock OfflineAnalyzer on 36 of 38 files (the 2 AAC files
// differ by < 1e-3). On the 98 kit-K1 files of three songs its start equals FFmpeg 7.1's in every class (lag 0).
var Engine53 = Timeline{Name: "engine-5.3", Version: 3, Rules: []Rule{
	{"mp3:Xing:LAME*", AtomF | AtomD | AtomP, Measured, ev53},
	{"mp3:Info:LAME*", AtomF | AtomD | AtomP, Measured, ev53 + "; #178 stock OfflineAnalyzer trackData = WAV count"},
	{"mp3:Xing:Lavc*", AtomF | AtomD | AtomP, Measured, ev53},
	{"mp3:Info:Lavc*", AtomF | AtomD | AtomP, Measured, ev53},
	{"mp3:Xing:Lavf*", AtomF | AtomD | AtomP, Measured, ev53 + " (K1 enc-Lavf)"},
	{"mp3:Info:Lavf*", AtomF | AtomD | AtomP, Measured, ev53 + " (K1 enc-Lavf)"},
	{"mp3:Xing:*", AtomF, Measured, ev53 + ": tag frame dropped, no delay without a LAME/Lavc/Lavf prefix (xingonly)"},
	{"mp3:Info:*", AtomF, Measured, ev53 + " (enc-Lame-mixed, enc-iTunes)"},
	{"mp3:VBRI:*", AtomF, Measured, ev53 + ": the VBRI frame is dropped (H2 pink-vbri-155, K1 vbri)"},
	// Junk before the first frame (E-R8-1, stock lavf58): FFmpeg reads no tag; a tag frame its resync accepts is decoded
	// as silent audio, one whose header differs from the audio frames is skipped with the junk. No gapless delay.
	{"mp3:junk:Xing:played", 0, Measured, "E-R8-1 (lavf58 engine-decode vs go-mp3 of the clean file)"},
	{"mp3:junk:Info:played", 0, Measured, "E-R8-1"},
	{"mp3:junk:Xing:skipped", AtomF, Measured, "E-R8-1; FFmpeg 7.1 junk 1-8 bytes before a Lavc file"},
	{"mp3:junk:Info:skipped", AtomF, Measured, "E-R8-1; FFmpeg 7.1 junk 1-8 bytes before a Lavc file"},
	{"mp3:junk:*", 0, Open, "VBRI after junk: not measured"},
	{"mp3:none:*", 0, Measured, ev53},
	// Late iTunSMPB disagreements stay open except the named E12 player profiles. After a
	// seek libavformat's timestamps follow the edit list (lead's engine-seek on K1 aac-smpbmismatch: every seek lands
	// 1088 = 2112 - 1024 samples off the linear timeline, exact match otherwise). No single offset is right for both.
	{"aac:smpb:elst:disagree", AtomLastMP4, Open, ev53 + "; seek timeline differs from linear by SMPB - elst"},
	{"aac:smpb:elst:emptyedit:disagree", AtomLastMP4, Open, ev53 + "; seek timeline differs from linear by SMPB - elst"},
	{"aac:smpb:elst:disagree:player", AtomEngineMP4Player, Measured, "AudioTimeline E12: measured cue coordinates only (3328/734, 512/2560)"},
	{"aac*", AtomEngineMP4Player, Measured, "AudioTimeline E5/E7/E11b/E15: 5.3 and 5.4 cue coordinate; empty-edit extension by rule"},
	{"alac", 0, Measured, ev53},
	{"flac", 0, Measured, ev53},
	{"wav", 0, Measured, ev53},
	{"aiff", 0, Measured, ev53},
}}

const ev53 = "lavf58.76 engine-decode = stock OfflineAnalyzer tap (H2, 2026-12-06), start = FFmpeg 7.1 on K1"

const evRBMap = "AudioTimeline E10c, E7-rb, E11-rb, E11c-rb: rekordbox 7.2.8 four-frame MPEG restart (64/64)"

// Rekordbox7 plays a leading MP3 tag as silence unless the MPEG header key
// changes. Encoder strings govern Engine's gapless trim only.
var Rekordbox7 = Timeline{Name: "rekordbox-7", Version: 2, Rules: []Rule{
	{"mp3:Info:*", AtomRBMapTag, Measured, evRBMap},
	{"mp3:Xing:*", AtomRBMapTag, Measured, evRBMap},
	{"mp3:VBRI:*", AtomRBMapTag, Measured, evRBMap},
	{"mp3:none:*", 0, Measured, "rekordbox 7.2.17 PQTZ on #178 headerless LAME/FFmpeg/shine fixtures"},
	{"mp3:*", 0, Open, "unknown extension or layout"},
	{"aac:elst*", 0, Measured, "AudioTimeline E7/E11b/E12: rekordbox keeps AAC priming"},
	{"aac:smpb:elst*", 0, Measured, "AudioTimeline E5/E7/E12: rekordbox keeps AAC priming in both box orders"},
	{"aac*", 0, Inferred, "priming kept (EngineX #318 maintainer runs; dj-usb-tkit)"},
	{"alac", 0, Inferred, "lossless"},
	{"flac", 0, Inferred, "lossless"},
	{"wav", 0, Measured, "#178 reference WAV"},
	{"aiff", 0, Inferred, "lossless"},
}}

const evTraktor = "reasoning, not a measurement (#505): Traktor is not a gapless player, so it keeps the encoder " +
	"delay and the 529-sample decoder delay, and it is taken to skip the Xing/Info/VBRI tag frame; DJ-software " +
	"conversion reports of a one-frame Traktor-rekordbox shift on files with a tag frame and none without one fit " +
	"this rule next to Rekordbox7 (not verified here); to be measured on a Traktor-prepared file"

// Traktor is Traktor Pro's MP3 timeline, used to place the cues and grids Traktor embeds in an MP3 (#505).
// Every rule is Inferred: no Traktor decode was measured here. Junk before the first frame stays Open.
var Traktor = Timeline{Name: "traktor", Version: 1, Rules: []Rule{
	{"mp3:Xing:*", AtomF, Inferred, evTraktor},
	{"mp3:Info:*", AtomF, Inferred, evTraktor},
	{"mp3:VBRI:*", AtomF, Inferred, evTraktor},
	{"mp3:none:*", 0, Inferred, evTraktor},
	{"mp3:*", 0, Open, "junk before the first frame: not known for Traktor"},
}}

const evSerato = "#591, not sample exact: Mixxx measured Serato = its libmad decode + 1152 samples at 44.1 and 48 kHz for every " +
	"MP3 header case, and that decode drops exactly the first frame and trims nothing; MP3s with a click at a known sample " +
	"and hot cues set in Serato DJ Lite (Lavc, LAME and headerless at 44.1 kHz, LAME at 48 kHz) agree within the 3 ms of a " +
	"cue placed by hand; a fixed 50 ms fits as well (SeratoToEngine takes the earlier of the two), no other rule is within 20 ms"

// Serato is Serato DJ's MP3 timeline, used to place the hot cues and loops Serato stores in an MP3 (#591): it counts
// from the first MPEG frame and trims nothing, neither the tag frame nor the encoder or decoder delay. Inferred; VBRI,
// junk before the first frame and other sample rates stay Open.
var Serato = Timeline{Name: "serato", Version: 1, Rates: []int{44100, 48000}, Rules: []Rule{
	{"mp3:Xing:*", 0, Inferred, evSerato},
	{"mp3:Info:*", 0, Inferred, evSerato},
	{"mp3:none:*", 0, Inferred, evSerato},
	{"mp3:VBRI:*", 0, Open, "VBRI: not measured for Serato"},
	{"mp3:*", 0, Open, "junk before the first frame: not measured for Serato"},
}}
