// Package soundfile tells a sound file from something that a server sent in its place. It stands beside audioheader and not in it, because the
// published Mods have that one in their helper program, whose bytes are to stay as they are.
package soundfile

import (
	"encoding/binary"
	"io"
	"slices"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
)

// The first four bytes of sound files of the kinds we know, and the names of the boxes that an MP4 or QuickTime file can begin with.
var (
	soundStarts = []string{"fLaC", "OggS", "RIFF", "RF64", "BW64", "RIFX", "riff", "FORM", "APET", "ADIF"}
)

// soundScan is how far behind the leading tags the first frame of an MP3 is looked for.
const soundScan = 64 << 10

// BeginsAsSound says whether a file of size bytes begins like a sound file of a kind we know, whatever its name is. It is for telling a song from
// something that a server sent in its place: it does not say that the file is sound to its end.
func BeginsAsSound(r io.ReadSeeker, size int64) bool {
	at, err := audioheader.SkipID3Seeker(r, size)
	if err != nil {
		var tag [3]byte
		_, seek := r.Seek(0, io.SeekStart)
		_, read := io.ReadFull(r, tag[:])
		return seek != nil || read == nil && string(tag[:]) == "ID3" // a strange tag is the tag of a song all the same
	}
	if _, err := r.Seek(at, io.SeekStart); err != nil {
		return true // nothing can be said against it
	}
	b := make([]byte, soundScan)
	n, err := io.ReadFull(r, b)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return true
	}
	b = b[:n]
	if n < 8 {
		return false
	}
	switch {
	case n >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return false
	case slices.Contains(soundStarts, string(b[:4])), slices.Contains(audioheader.MP4Starts, string(b[4:8])):
		return true
	case b[0] == 0xff && b[1]&0xe0 == 0xe0 && b[1]&0x06 != 0x06: // an MPEG frame of layer II or III, or AAC with its own heads
		return true
	case b[0] == 0x56 && b[1]&0xe0 == 0xe0: // AAC as broadcasters send it
		return true
	}
	for at := 0; at+4 <= n; at++ { // an MP3 with something in front of its first frame: two frames that fit together
		_, rate, size, ok := audioheader.LayerIIIFrame(binary.BigEndian.Uint32(b[at:]))
		if !ok || at+size+4 > n {
			continue
		}
		if _, next, _, ok := audioheader.LayerIIIFrame(binary.BigEndian.Uint32(b[at+size:])); ok && next == rate {
			return true
		}
	}
	return false
}
