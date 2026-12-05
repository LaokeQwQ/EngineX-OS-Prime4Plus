package deemixclient

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
)

type Quality struct {
	Label      string `json:"label"`
	Format     string `json:"format"`
	Bits       int    `json:"bits"`
	SampleRate int    `json:"sampleRate"`
	Bitrate    int    `json:"bitrate"`
	Lossless   bool   `json:"lossless"`
}

func (q Quality) Comment() string {
	if q.Format == "ogg" {
		return fmt.Sprintf("%s OGG %d Hz", q.Label, q.SampleRate)
	}
	if q.Lossless {
		return fmt.Sprintf("[FLAC] %d-bit/%d Hz", q.Bits, q.SampleRate)
	}
	return fmt.Sprintf("%s MP3 %d Hz; FLAC unavailable", q.Label, q.SampleRate)
}

// mpeg1Layer3Kbps and mpeg2Layer3Kbps map MPEG-1 and MPEG-2/2.5 Layer III bitrate indices to kbit/s.
var (
	mpeg1Layer3Kbps = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mpeg2Layer3Kbps = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mpegBaseRates   = [3]int{44100, 48000, 32000}
)

// decodeMP3FrameHeader decodes an MPEG-1, MPEG-2, or MPEG-2.5 Layer III header.
func decodeMP3FrameHeader(v uint32) (kbps, rate, size int, ok bool) {
	if v&0xffe00000 != 0xffe00000 {
		return 0, 0, 0, false
	}
	verBits := (v >> 19) & 3
	if verBits == 1 {
		return 0, 0, 0, false
	}
	layerBits := (v >> 17) & 3
	if layerBits != 1 { // Layer III only
		return 0, 0, 0, false
	}
	brIdx := (v >> 12) & 0xf
	srIdx := (v >> 10) & 3
	if brIdx == 0 || brIdx == 0xf || srIdx == 3 {
		return 0, 0, 0, false
	}
	lsf, mpeg25 := 0, 0
	switch verBits {
	case 3: // MPEG-1
	case 2: // MPEG-2
		lsf = 1
	default: // MPEG-2.5
		lsf, mpeg25 = 1, 1
	}
	if lsf == 0 {
		kbps = mpeg1Layer3Kbps[brIdx]
	} else {
		kbps = mpeg2Layer3Kbps[brIdx]
	}
	if kbps == 0 {
		return 0, 0, 0, false
	}
	rate = mpegBaseRates[srIdx] >> (lsf + mpeg25)
	if rate <= 0 {
		return 0, 0, 0, false
	}
	size = (kbps*144000)/(rate<<lsf) + int((v>>9)&1)
	if size < 4 {
		return 0, 0, 0, false
	}
	return kbps, rate, size, true
}

func isAPEv2Tag(b []byte) bool {
	if len(b) < 32 || string(b[:8]) != "APETAGEX" {
		return false
	}
	ver := binary.LittleEndian.Uint32(b[8:12])
	return ver == 1000 || ver == 2000
}

// Trailing bytes after this many good frames are a tag or padding, not damage.
const trustedFrames = 100

// Inspect reads the actual container/frame headers, never the extension or
// queue's advertised quality. An MP3 is labelled with the bitrate it really has.
// At most trustedFrames MPEG frames are validated so cached lookups do not scan
// multi-hour files to EOF.
func Inspect(path string) (Quality, error) {
	f, err := os.Open(path)
	if err != nil {
		return Quality{}, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	if err := audioheader.SkipID3(r); err != nil {
		return Quality{}, err
	}
	head, err := r.Peek(4)
	if err != nil {
		return Quality{}, err
	}
	if string(head) == "fLaC" {
		var b [42]byte
		if _, err = io.ReadFull(r, b[:]); err != nil {
			return Quality{}, err
		}
		if b[4]&127 != 0 || b[5] != 0 || b[6] != 0 || b[7] != 34 {
			return Quality{}, errors.New("quality: invalid FLAC STREAMINFO")
		}
		v := binary.BigEndian.Uint64(b[18:26])
		sr := int(v >> 44)
		bits := int((v>>36)&31) + 1
		if sr < 8000 || sr > 192000 || bits < 8 || bits > 32 {
			return Quality{}, errors.New("quality: invalid FLAC sample format")
		}
		return Quality{Label: "[FLAC]", Format: "flac", Bits: bits, SampleRate: sr, Lossless: true}, nil
	}
	if string(head) == "OggS" {
		return inspectOggVorbis(r)
	}
	count := 0
	sr := 0
	var totalKbps int
	for count < trustedFrames {
		h, err := r.Peek(4)
		if err == io.EOF {
			break
		}
		if err != nil {
			return Quality{}, err
		}
		v := binary.BigEndian.Uint32(h)
		kbps, rate, size, ok := decodeMP3FrameHeader(v)
		if !ok {
			if string(h[:3]) == "TAG" {
				break
			}
			if ape, apeErr := r.Peek(32); apeErr == nil && isAPEv2Tag(ape) {
				break
			}
			return Quality{}, errors.New("quality: expected MPEG Layer III MP3")
		}
		if sr != 0 && sr != rate {
			return Quality{}, errors.New("quality: changing MP3 sample rate")
		}
		sr = rate
		if _, err = r.Discard(size); err != nil {
			return Quality{}, errors.New("quality: truncated MP3 frame")
		}
		totalKbps += kbps
		count++
	}
	if count < 2 {
		return Quality{}, errors.New("quality: no complete audio frames")
	}
	average := totalKbps / count
	return Quality{Label: fmt.Sprintf("[%dk]", average), Format: "mp3", SampleRate: sr, Bitrate: average * 1000}, nil
}

// inspectOggVorbis reads one bounded page, not the complete audio stream.
// Vorbis requires the 30-byte identification packet on its first page.
func inspectOggVorbis(r io.Reader) (Quality, error) {
	var header [27]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return Quality{}, err
	}
	if string(header[:4]) != "OggS" || header[4] != 0 || header[5]&3 != 2 || header[26] == 0 {
		return Quality{}, errors.New("quality: invalid Ogg first page")
	}
	segments := make([]byte, int(header[26]))
	if _, err := io.ReadFull(r, segments); err != nil {
		return Quality{}, err
	}
	if segments[0] != 30 {
		return Quality{}, errors.New("quality: invalid Vorbis identification packet size")
	}
	size := 0
	for _, n := range segments {
		size += int(n)
	}
	payload := make([]byte, size) // At most 255 * 255 bytes per Ogg page.
	if _, err := io.ReadFull(r, payload); err != nil {
		return Quality{}, err
	}
	id := payload[:30]
	sr := binary.LittleEndian.Uint32(id[12:16])
	blockSmall, blockLarge := id[28]&15, id[28]>>4
	if string(id[:7]) != "\x01vorbis" || binary.LittleEndian.Uint32(id[7:11]) != 0 ||
		id[11] == 0 || sr < 8000 || sr > 192000 || id[29]&1 == 0 ||
		blockSmall < 6 || blockLarge > 13 || blockSmall > blockLarge {
		return Quality{}, errors.New("quality: invalid Vorbis identification header")
	}
	// All three bitrate fields are signed; zero/negative values mean unspecified.
	bitrates := [3]int32{
		int32(binary.LittleEndian.Uint32(id[16:20])), // maximum
		int32(binary.LittleEndian.Uint32(id[20:24])), // nominal
		int32(binary.LittleEndian.Uint32(id[24:28])), // minimum
	}
	label := "[OGG]"
	if bitrates[1] > 0 {
		label = fmt.Sprintf("[%dk]", bitrates[1]/1000)
	}
	return Quality{Label: label, Format: "ogg", SampleRate: int(sr), Bitrate: max(0, int(bitrates[1])), Lossless: false}, nil
}
