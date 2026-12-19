// Package offsetengine converts time positions between the audio timelines of different decoders of the same file.
//
// A decoder's timeline differs from another's only by how many leading samples each one drops or inserts, so every
// timeline here is one number per file: the trim, in samples, that a decoder takes off the raw decode of all frames
// (tag frames included, no gapless handling). The trim is a sum of structural atoms that the file header states:
//
//	F  the leading Xing/Info/VBRI tag frame (1152 or 576 samples)
//	D  the encoder delay from a LAME/Lavf/Lavc extension
//	P  529, the MPEG Layer III decoder delay that gapless decoders take off together with D
//	S  the iTunSMPB priming of an MP4, E its first non-empty edit (in samples)
//
// For a position t in a source timeline, the same sound in a target timeline is at t - Delta with
// Delta = trim(target) - trim(source). Which atoms a decoder trims is a rule per structural class, held as data with
// the evidence behind it (Timeline). A class whose rule is not measured on both sides gives no Delta: the caller keeps
// its earlier behaviour, and the class is listed as open. The engine reads headers only. It never decodes, rewrites or
// re-encodes audio, and it runs nowhere near Engine's audio thread.
package offsetengine

import (
	"io"
	"os"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/compat"
)

// ModelVersion changes whenever a Timeline rule changes a Delta. It goes with every applied Delta so that a row knows
// which model placed it.
const ModelVersion = 2

// Facts is everything the header says about where decoders start a file.
type Facts struct {
	Format     string // "mp3", "aac", "alac", "flac", "wav", "aiff", "" (unknown)
	SampleRate int

	// MP3
	Tag          string // "Xing", "Info", "VBRI", ""
	F            int    // samples of the tag frame, 0 without one
	RBMapStart   int    // last change of the MPEG key in frames 0..3, including the tag
	RBMapKnown   bool   // false for an absent or unsafe prefix; zero alone is not evidence
	Encoder      string // the extension's 9-byte encoder string, trimmed
	Family       string // "LAME", "Lavc", "Lavf", "Lame" (mixed case), "iTunes", "other", "" (no extension)
	D            int    // encoder delay of a LAME/Lavc/Lavf extension (FFmpeg reads no other)
	DelayField   bool   // the extension is one FFmpeg takes a delay from
	TagCRC       string // see audioheader.MP3Info.TagCRC
	CRCProtected bool
	JunkTag      string // a tag frame around junk before the first frame (no tag is read from it)
	JunkSkipped  bool   // that tag frame was skipped with the junk (else it is decoded as audio)

	// MP4
	MP4 compat.MP4Timing
}

// Class is the structural class key used by Timeline rules and reports.
func (f Facts) Class() string {
	switch f.Format {
	case "mp3":
		if f.Tag == "" && f.JunkTag != "" {
			if f.JunkSkipped {
				return "mp3:junk:" + f.JunkTag + ":skipped"
			}
			return "mp3:junk:" + f.JunkTag + ":played"
		}
		c := "mp3:" + orNone(f.Tag) + ":" + orNone(f.Family)
		if f.CRCProtected {
			c += ":crcprot"
		}
		return c
	case "aac":
		c := "aac"
		if f.MP4.SMPBPriming > 0 {
			c += ":smpb"
		}
		if f.MP4.ElstPriming > 0 {
			c += ":elst"
		}
		if f.MP4.EmptyEdits > 0 {
			c += ":emptyedit"
		}
		if f.MP4.SMPBPriming > 0 && f.MP4.UdtaBeforeTrak {
			c += ":udtafirst" // libavformat ignores this iTunSMPB
		}
		if f.MP4.SMPBPriming > 0 && f.MP4.ElstPriming > 0 && f.MP4.SMPBPriming != f.MP4.ElstPriming {
			c += ":disagree"
			// Only these E12 cue profiles are admitted despite a conflicting late tag.
			// Don't infer seek consistency for neighbours or leading empty edits.
			e, s := f.MP4.ElstPriming, f.MP4.SMPBPriming
			if !f.MP4.UdtaBeforeTrak && f.MP4.EmptyEdits == 0 &&
				((e == 3328 && s == 734) || (e == 512 && s == 2560)) {
				c += ":player"
			}
		}
		return c
	}
	return orNone(f.Format)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// family preserves the report class and FFmpeg's byte-exact prefix distinction, not rekordbox's trim.
func family(enc string) string {
	switch {
	case enc == "":
		return ""
	case strings.HasPrefix(enc, "LAME"):
		return "LAME"
	case strings.HasPrefix(enc, "Lavc"):
		return "Lavc"
	case strings.HasPrefix(enc, "Lavf"):
		return "Lavf"
	case strings.HasPrefix(enc, "Lame"):
		return "Lame"
	case strings.HasPrefix(enc, "iTunes"):
		return "iTunes"
	}
	return "other"
}

// Probe reads Facts from the file at path.
func Probe(path string) (Facts, error) {
	f, err := os.Open(path)
	if err != nil {
		return Facts{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return Facts{}, err
	}
	return ProbeReader(f, st.Size(), path)
}

// FactsOf builds Facts from what compat's header parse already read (no further I/O).
func FactsOf(info compat.AudioInfo) Facts {
	tl := info.Timeline
	f := Facts{Format: info.Format, SampleRate: info.SampleRate}
	if !tl.Parsed {
		// No facts were read (a hand-built or partial AudioInfo): no class, so the caller's legacy value stands.
		f.Format = ""
		return f
	}
	switch info.Format {
	case "mp3":
		f.Tag, f.F, f.Encoder = tl.Tag, tl.TagFrameSamples, tl.Encoder
		f.RBMapStart, f.RBMapKnown = tl.RBMapStart, tl.RBMapKnown
		if tl.Tag == "Xing" || tl.Tag == "Info" {
			f.Family = family(tl.Encoder)
		}
		f.D, f.DelayField = tl.EncoderDelay, tl.DelayField
		f.TagCRC, f.CRCProtected = tl.TagCRC, tl.CRCProtected
		if tl.Tag == "" && tl.JunkTag != "" {
			f.JunkTag, f.JunkSkipped, f.F = tl.JunkTag, tl.JunkTagSkipped, frameSamples(info.SampleRate)
		}
	case "aac":
		f.MP4 = tl.MP4
	}
	return f
}

// RekordboxOffset is the rekordbox-to-Engine offset of the file info describes: the engine's Delta where its rules
// allow, else info.RekordboxOffset() (see RekordboxToEngine).
func RekordboxOffset(info compat.AudioInfo) int {
	return RekordboxToEngine(FactsOf(info), info.RekordboxOffset()).Delta
}

// ProbeReader reads Facts from r (of the given size); nameHint gives the extension.
func ProbeReader(r io.ReaderAt, size int64, nameHint string) (Facts, error) {
	info, err := compat.AudioHeaderReader(r, size, nameHint)
	if err != nil {
		return Facts{}, err
	}
	f := FactsOf(info)
	if f.Format == "" && compat.IsMP4AudioPath(nameHint) {
		if t := compat.ReadMP4Timing(r, size); t.OK && t.Codec == "alac" {
			f.Format, f.MP4, f.SampleRate = "alac", t, t.SampleRate
		}
	}
	return f, nil
}

// frameSamples is the Layer III frame length at a sample rate: 1152 for MPEG-1 rates, 576 for MPEG-2/2.5.
func frameSamples(rate int) int {
	if rate >= 32000 {
		return 1152
	}
	return 576
}
