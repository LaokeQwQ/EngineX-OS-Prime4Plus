package prolink

// What a player asks the dbserver about a loaded song, answered in the players' own form: preview, scrolling
// waveform, beat grid, cues, the index of a variable-bitrate MP3, and single sections of the analysis files.
// The layouts were read from captures of two CDJ-2000nexus (Deep Symmetry, dysentery, doc/assets/captures) and its
// packet analysis (track_metadata), 0x2b04 and the length in front of a 0x2c04 section from what rekordbox answers
// (rekordbox_link.go).

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
)

// trackAnalysis is one song's analysis as the dbserver hands it out: the sections of its files as they are, and
// what they say.
type trackAnalysis struct {
	sections map[string][][]byte // "EXT/PWV5" -> the sections, in the file's order
	*rekordbox.Analysis
	of   *rekordbox.Analysis // what it was made from, for a song without files
	size int                 // bytes of the files
}

const maxAnalysisFile = 32 << 20 // a song of 12 hours has 26 MB of colour waveform

// eachSection goes through the sections of an analysis file as far as they are whole.
func eachSection(b []byte, take func(name string, section []byte)) {
	if len(b) < 12 || string(b[:4]) != "PMAI" {
		return
	}
	for p := uint64(binary.BigEndian.Uint32(b[4:])); p+12 <= uint64(len(b)); {
		n := uint64(binary.BigEndian.Uint32(b[p+8:]))
		if n < 12 || n > uint64(len(b))-p {
			return
		}
		take(string(b[p:p+4]), b[p:p+n:p+n])
		p += n
	}
}

// add takes the sections of one analysis file, named after its suffix.
func (a *trackAnalysis) add(ext string, b []byte) {
	a.size += len(b)
	eachSection(b, func(name string, section []byte) {
		a.sections[ext+"/"+name] = append(a.sections[ext+"/"+name], section)
	})
	if one, err := rekordbox.ParseAnalysis(b); err == nil {
		a.Merge(one)
	}
}

// readTrackAnalysis reads a song's .DAT, .EXT and .2EX through read; nil when there is none of them.
func readTrackAnalysis(path string, read func(string) ([]byte, error)) *trackAnalysis {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	if base == "" {
		return nil
	}
	a := &trackAnalysis{sections: map[string][][]byte{}, Analysis: &rekordbox.Analysis{}}
	found := false
	for _, ext := range []string{"DAT", "EXT", "2EX"} {
		b, err := read(base + "." + ext)
		if err != nil {
			continue
		}
		found = true
		a.add(ext, b)
	}
	if !found {
		return nil
	}
	return a
}

// analysisOf is a in the form the dbserver hands out, for songs that have no files.
func analysisOf(path string, a *rekordbox.Analysis) *trackAnalysis {
	if a == nil {
		return nil
	}
	dat, ext, two, err := analysisFiles(path, a)
	if err != nil {
		return nil
	}
	t := &trackAnalysis{sections: map[string][][]byte{}, Analysis: &rekordbox.Analysis{}}
	t.add("DAT", dat)
	t.add("EXT", ext)
	t.add("2EX", two)
	return t
}

// waveform is the section's columns, nil without them.
func (a *trackAnalysis) waveform(tag string) *rekordbox.Waveform {
	for i := range a.Waveforms {
		if w := &a.Waveforms[i]; w.Tag == tag && len(w.Data) > 0 && w.EntryBytes > 0 {
			return w
		}
	}
	return nil
}

// bands is the best detail waveform there is, to make a missing kind from.
func (a *trackAnalysis) bands() *rekordbox.Waveform {
	for _, tag := range []string{"PWV7", "PWV5"} {
		if w := a.waveform(tag); w != nil {
			return w
		}
	}
	return nil
}

// preview answers 0x2004: 400 columns of height (0..31) and whiteness (0..7), then the 100 columns of a CDJ-900.
func (a *trackAnalysis) preview() []byte {
	var mono, tiny []byte
	if w := a.waveform("PWAV"); w != nil && len(w.Data) == 400 {
		mono = w.Data
	}
	if s := a.sections["DAT/PWV2"]; len(s) > 0 && len(s[0]) == 20+100 {
		tiny = s[0][20:]
	}
	if mono == nil {
		w := a.bands()
		if w == nil {
			w = a.waveform("PWV6")
		}
		if w == nil {
			w = a.waveform("PWV4")
		}
		if w == nil {
			return nil
		}
		section, _, _ := previewSections(previewBands(*w))
		if section == nil {
			return nil
		}
		mono = section[20:]
	}
	if tiny == nil {
		tiny = tinyPreview(mono)
	}
	out := make([]byte, 0, 900)
	for _, c := range mono {
		out = append(out, c&31, c>>5)
	}
	return append(out, tiny...)
}

// tinyPreview is the 100 columns of a CDJ-900 (PWV2: four bits of height) from the 400 of the preview.
func tinyPreview(mono []byte) []byte {
	out := make([]byte, 100)
	for i := range out {
		for _, c := range mono[i*4 : i*4+4] {
			out[i] = max(out[i], (c&31)>>1)
		}
	}
	return out
}

// monoDetail is the blue scrolling waveform, one byte a column (PWV3: height 0..31, whiteness << 5), made from the
// colour or 3-band one.
func monoDetail(w rekordbox.Waveform) []byte {
	if w.EntryBytes == 0 {
		return nil
	}
	out := make([]byte, len(w.Data)/int(w.EntryBytes))
	for i := range out {
		c := enginedb.WaveRGB(w, i)
		var height, white int
		if w.Tag == "PWV5" { // its own five bits
			height = int(binary.BigEndian.Uint16(w.Data[2*i:])>>2) & 31
		} else {
			r, g, b := bandLevels(c)
			height = int(math.Round(max(r, g, b) * 31))
		}
		if peak := max(c[0], c[1], c[2]); peak > 0 {
			white = (int(c[2])*7 + int(peak)/2) / int(peak)
		}
		out[i] = byte(height) | byte(white)<<5
	}
	return out
}

// detail answers 0x2904: the count, 1 byte a column, the count again, 150 columns a second, a 1, then the columns.
func (a *trackAnalysis) detail() []byte {
	var data []byte
	if w := a.waveform("PWV3"); w != nil {
		data = w.Data
	} else if w := a.bands(); w != nil {
		data = monoDetail(*w)
	}
	if len(data) == 0 {
		return nil
	}
	out := make([]byte, 20, 20+len(data))
	binary.LittleEndian.PutUint32(out, uint32(len(data)))
	binary.LittleEndian.PutUint32(out[4:], 1)
	binary.LittleEndian.PutUint32(out[8:], uint32(len(data)))
	binary.LittleEndian.PutUint32(out[12:], 150)
	binary.LittleEndian.PutUint32(out[16:], 1)
	return append(out, data...)
}

// grid answers 0x2204: 20 bytes with the number of beats and of the bytes they take, then 16 per beat.
func (a *trackAnalysis) grid() []byte {
	if len(a.Beats) == 0 {
		return nil
	}
	out := make([]byte, 20, 20+16*len(a.Beats))
	binary.LittleEndian.PutUint32(out, 0x00080000)
	binary.LittleEndian.PutUint32(out[4:], uint32(len(a.Beats)))
	binary.LittleEndian.PutUint32(out[8:], uint32(16*len(a.Beats)))
	binary.LittleEndian.PutUint32(out[12:], 1)
	binary.LittleEndian.PutUint32(out[16:], 1)
	for _, beat := range a.Beats {
		e := [16]byte{8: 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
		binary.LittleEndian.PutUint16(e[:], beat.Number)
		binary.LittleEndian.PutUint16(e[2:], uint16(math.Round(beat.BPM*100)))
		binary.LittleEndian.PutUint32(e[4:], beat.TimeMS)
		out = append(out, e[:]...)
	}
	return out
}

// cueEnd is a loop's end, all ones for a cue.
func cueEnd(c rekordbox.Cue) uint32 {
	if c.Loop && c.EndMS > c.TimeMS {
		return c.EndMS
	}
	return 0xffffffff
}

// cueArgs answers 0x2104: 36 bytes a cue with its place in 1/150 s, the size of an entry, how many are hot cues and
// how many memory cues, and the same places once more in ms. This list knows hot cues A to C only.
func (a *trackAnalysis) cueArgs() []dbField {
	var list, times []byte
	var hot, memory uint32
	for _, c := range a.Cues {
		if c.HotCue > 3 {
			continue
		}
		e := make([]byte, 36)
		e[1], e[2] = 1, byte(c.HotCue)
		binary.LittleEndian.PutUint32(e[12:], uint32(uint64(c.TimeMS)*150/1000))
		end := cueEnd(c)
		if end != 0xffffffff {
			e[0] = 1
			binary.LittleEndian.PutUint32(e[16:], uint32(uint64(end)*150/1000))
		}
		if c.HotCue > 0 {
			hot++
		} else {
			memory++
		}
		list = append(list, e...)
		times = binary.LittleEndian.AppendUint32(times, c.TimeMS)
		times = binary.LittleEndian.AppendUint32(times, end)
	}
	return []dbField{dbNumber(uint32(len(list))), {tag: 0x14, data: list}, dbNumber(36), dbNumber(hot), dbNumber(memory),
		dbNumber(uint32(len(times))), {tag: 0x14, data: times}}
}

// cueArgsColor answers 0x2b04: the cues for a player from the NXS2 on, with names and colours. An entry is rekordbox's own, as a CDJ-3000
// got it (testdata/cdj3000-session.json): the unit of time at 0x0a (1000 a second), the places in the list of memory cues before and
// behind it at 0x20 and 0x22, what follows the first 0x38 bytes at 0x34, the name at 0x48, then the colour. Hot cues come first.
func (a *trackAnalysis) cueArgsColor() []dbField {
	var hot, memory []rekordbox.Cue
	for _, c := range a.Cues {
		switch {
		case c.HotCue > 8:
		case c.HotCue > 0:
			hot = append(hot, c)
		default:
			memory = append(memory, c)
		}
	}
	slices.SortStableFunc(hot, func(a, b rekordbox.Cue) int { return int(a.HotCue) - int(b.HotCue) })
	slices.SortStableFunc(memory, func(a, b rekordbox.Cue) int { return cmp.Compare(a.TimeMS, b.TimeMS) })
	var list []byte
	for i, c := range append(hot, memory...) {
		var name []byte
		if c.Name != "" {
			for _, u := range utf16.Encode([]rune(c.Name + "\x00")) {
				name = binary.LittleEndian.AppendUint16(name, u)
			}
		}
		const tail = 0x2c // the colour and what else a hot cue has
		n := 0x4a + len(name) + 4 + tail
		e := make([]byte, (n+3)&^3)
		le := binary.LittleEndian
		le.PutUint32(e, uint32(len(e)))
		e[4], e[6] = byte(c.HotCue), 1
		le.PutUint16(e[0x0a:], 1000)
		end := cueEnd(c)
		if end != 0xffffffff {
			e[6] = 2
			le.PutUint16(e[0x42:], c.LoopNumerator)
			le.PutUint16(e[0x44:], c.LoopDenominator)
		}
		le.PutUint32(e[0x0c:], c.TimeMS)
		le.PutUint32(e[0x10:], end)
		before, behind := uint16(0xffff), uint16(0xffff)
		if k := i - len(hot); k >= 0 {
			if k > 0 {
				before = uint16(k - 1)
			}
			if k+1 < len(memory) {
				behind = uint16(k + 1)
			}
			if c.ColorID > 0 {
				e[0x3a] = c.ColorID
			}
		}
		le.PutUint16(e[0x20:], before)
		le.PutUint16(e[0x22:], behind)
		le.PutUint32(e[0x34:], uint32(n-0x38))
		le.PutUint16(e[0x48:], uint16(len(name)))
		copy(e[0x4a:], name)
		at := 0x4a + len(name)
		le.PutUint32(e[at:], tail)
		if c.HotCue > 0 {
			e[at+4] = enginePioneerCueColor(c)
			copy(e[at+5:], c.Color[1:])
		}
		list = append(list, e...)
	}
	return []dbField{dbNumber(uint32(len(list))), {tag: 0x14, data: list}, dbNumber(uint32(len(hot) + len(memory)))}
}

// vbrIndex answers 0x2504: PVBR's 400 places and the word behind them; zeros where the song needs none.
func (a *trackAnalysis) vbrIndex() []byte {
	out := make([]byte, 1604)
	if s := a.sections["DAT/PVBR"]; len(s) > 0 && len(s[0]) == 16+1604 {
		copy(out, s[0][16:])
	}
	return out
}

// section answers 0x2c04: every section of that name in that file, each behind its length. A waveform the file does
// not have is made from the one it has.
func (a *trackAnalysis) section(tag, ext string) []byte {
	list := a.sections[ext+"/"+tag]
	if len(list) == 0 {
		if made := a.madeWaveform(tag); made != nil {
			list = [][]byte{made}
		}
	}
	var out []byte
	for _, s := range list {
		out = binary.LittleEndian.AppendUint32(out, uint32(len(s)))
		out = append(out, s...)
	}
	return out
}

func (a *trackAnalysis) madeWaveform(tag string) []byte {
	w := a.bands()
	if w == nil {
		return nil
	}
	switch tag {
	case "PWV3":
		return waveformSection(rekordbox.Waveform{Tag: "PWV3", EntryBytes: 1, Data: monoDetail(*w)})
	case "PWV5":
		return waveformSection(colorDetail(*w))
	case "PWV7":
		return waveformSection(bandDetail(*w))
	case "PWAV", "PWV4", "PWV6":
		mono, color, three := previewSections(previewBands(*w))
		return map[string][]byte{"PWAV": mono, "PWV4": color, "PWV6": three}[tag]
	}
	return nil
}

// bandLevels is how high the three bands of a column stand in a colour waveform, 0..1: the scales of Engine's bands,
// as the importer has them.
func bandLevels(c [3]byte) (r, g, b float64) {
	return min(1, float64(c[0])*0.0066), min(1, float64(c[1])*0.0035), min(1, float64(c[2])*0.0016)
}

// colorDetail is the colour scrolling waveform (PWV5: 3 bits red, green, blue, 5 bits height).
func colorDetail(w rekordbox.Waveform) rekordbox.Waveform {
	if w.Tag == "PWV5" {
		return w
	}
	n := len(w.Data) / int(w.EntryBytes)
	out := make([]byte, 2*n)
	for i := range n {
		r, g, b := bandLevels(enginedb.WaveRGB(w, i))
		height := max(r, g, b)
		var word uint16
		if height > 0 {
			word = uint16(math.Round(r/height*7))<<13 | uint16(math.Round(g/height*7))<<10 | uint16(math.Round(b/height*7))<<7 | uint16(math.Round(height*31))<<2
		}
		binary.BigEndian.PutUint16(out[2*i:], word)
	}
	return rekordbox.Waveform{Tag: "PWV5", EntryBytes: 2, Data: out}
}

// bandDetail is the 3-band scrolling waveform (PWV7: low, mid, high).
func bandDetail(w rekordbox.Waveform) rekordbox.Waveform {
	if w.Tag == "PWV7" {
		return w
	}
	n := len(w.Data) / int(w.EntryBytes)
	out := make([]byte, 3*n)
	for i := range n {
		c := enginedb.WaveRGB(w, i)
		copy(out[3*i:], c[:])
	}
	return rekordbox.Waveform{Tag: "PWV7", EntryBytes: 3, Data: playerRange(out)}
}

// playerCover is a cover as players keep them: a JPEG of 80 by 80 pixels, or 240 by 240 for one that asks for more. Engine's
// covers are larger, up to 4 MB, and of any kind.
func playerCover(b []byte, large bool) []byte {
	want := 80
	if large {
		want = 240
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil
	}
	if format == "jpeg" && cfg.Width <= want && cfg.Height <= want {
		return b
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	size := img.Bounds()
	w, h := want, want
	if size.Dx() > size.Dy() {
		h = max(1, want*size.Dy()/size.Dx())
	} else {
		w = max(1, want*size.Dx()/size.Dy())
	}
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := size.Min.Y+y*size.Dy()/h, size.Min.Y+(y+1)*size.Dy()/h
		for x := range w {
			x0, x1 := size.Min.X+x*size.Dx()/w, size.Min.X+(x+1)*size.Dx()/w
			var r, g, bl, n uint32
			// At most 4 by 4 samples a pixel: a cover of 1000 pixels stays a matter of milliseconds.
			for yy := y0; yy < max(y1, y0+1); yy += max(1, (y1-y0)/4) {
				for xx := x0; xx < max(x1, x0+1); xx += max(1, (x1-x0)/4) {
					cr, cg, cb, _ := img.At(xx, yy).RGBA()
					r, g, bl, n = r+cr>>8, g+cg>>8, bl+cb>>8, n+1
				}
			}
			small.SetRGBA(x, y, color.RGBA{byte(r / n), byte(g / n), byte(bl / n), 255})
		}
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, small, &jpeg.Options{Quality: 85}) != nil {
		return nil
	}
	return out.Bytes()
}

func readBounded(f *os.File) ([]byte, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxAnalysisFile {
		return nil, os.ErrInvalid
	}
	b := make([]byte, st.Size())
	n, err := f.ReadAt(b, 0)
	if int64(n) == st.Size() {
		err = nil
	}
	return b[:n], err
}
