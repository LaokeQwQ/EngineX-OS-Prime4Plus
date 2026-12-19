package analyzer

import (
	"errors"
	"path/filepath"
	"sort"
	"strings"
)

// ErrUnsupportedAudio marks a file this build cannot decode: an extension outside AudioExtensions, a
// container or codec no decoder here reads, or a format that needs the enginex-avdec helper when it
// is not installed. Its text always says why, so a job report or a console line can show it as is.
var ErrUnsupportedAudio = errors.New("analyzer: unsupported audio format")

// audioExtensions are the file extensions of the audio Engine plays that the analyzer can decode,
// lower case. This is the one list every analysis entry point uses (the folder walk, the single
// file check, the analyzer socket), so a format cannot be accepted in one place and refused in
// another. The decoders behind it:
//
//   - WAV, FLAC, MP3, Ogg Vorbis and uncompressed AIFF/AIFC: pure Go, always available;
//   - AAC/M4A/MP4 and ALAC, raw AAC (ADTS), Opus in Ogg, compressed AIFC: the enginex-avdec helper
//     (the stock libav of the Engine OS image), or ffmpeg where one is installed.
var audioExtensions = map[string]bool{
	".wav": true, ".flac": true, ".mp3": true, ".ogg": true, ".oga": true, ".opus": true,
	".aif": true, ".aiff": true, ".aifc": true,
	".m4a": true, ".mp4": true, ".aac": true, ".alac": true,
}

// IsAudioExt reports whether path has the extension of an audio format the analyzer accepts,
// whatever its letter case ("Track.M4A" counts).
func IsAudioExt(path string) bool {
	return audioExtensions[strings.ToLower(filepath.Ext(path))]
}

// AudioExtensions lists the accepted extensions, sorted, each with its leading dot.
func AudioExtensions() []string {
	out := make([]string, 0, len(audioExtensions))
	for e := range audioExtensions {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// AudioFormatsText names the accepted formats the way a person reads them, for error messages.
const AudioFormatsText = "WAV, FLAC, MP3, OGG, AAC/M4A, ALAC and AIFF"
