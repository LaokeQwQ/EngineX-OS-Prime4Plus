package serato

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/id3tag"
)

// Serato also writes into other containers than MP3. Their positions are not imported (their timing
// is not measured), but a song that carries Serato data is named in the report instead of passing for
// one without.

const (
	maxBoxRead = 16 << 20
	maxChunks  = 512
)

// OtherExtensions are the file name endings Carries looks into.
var OtherExtensions = []string{".m4a", ".mp4", ".flac", ".aif", ".aiff", ".wav"}

// Carries reports whether the file (not an MP3) holds Serato markers. It reads headers and tag blocks
// only, and reads nothing of a file it does not understand.
func Carries(r io.ReaderAt, size int64, ext string) bool {
	switch strings.ToLower(ext) {
	case ".flac":
		return inFLAC(r, size)
	case ".m4a", ".mp4":
		return inMP4(r, size)
	case ".aif", ".aiff":
		return inChunks(r, size, "FORM", binary.BigEndian)
	case ".wav":
		return inChunks(r, size, "RIFF", binary.LittleEndian)
	}
	return false
}

func read(r io.ReaderAt, at, n int64) []byte {
	b := make([]byte, n)
	if _, err := r.ReadAt(b, at); err != nil {
		return nil
	}
	return b
}

// inFLAC looks for SERATO_MARKERS... among the Vorbis comments.
func inFLAC(r io.ReaderAt, size int64) bool {
	var at int64
	if h := read(r, 0, min(size, 10)); len(h) == 10 && string(h[:3]) == "ID3" {
		if n, ok := id3tag.Syncsafe(h[6:10]); ok {
			at = 10 + int64(n)
		}
	}
	if string(read(r, at, 4)) != "fLaC" {
		return false
	}
	at += 4
	for range maxChunks {
		h := read(r, at, 4)
		if h == nil {
			return false
		}
		n := int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3])
		at += 4
		if at+n > size {
			return false
		}
		if h[0]&0x7f == 4 { // VORBIS_COMMENT
			b := read(r, at, min(n, maxBoxRead))
			return bytes.Contains(bytes.ToUpper(b), []byte("SERATO_MARKERS"))
		}
		if h[0]&0x80 != 0 {
			return false
		}
		at += n
	}
	return false
}

// inMP4 looks for Serato's free-form atoms in the moov box.
func inMP4(r io.ReaderAt, size int64) bool {
	var at int64
	for range maxChunks {
		h := read(r, at, 8)
		if h == nil {
			return false
		}
		n, head := int64(binary.BigEndian.Uint32(h)), int64(8)
		switch n {
		case 0:
			n = size - at
		case 1:
			l := read(r, at+8, 8)
			if l == nil {
				return false
			}
			n, head = int64(binary.BigEndian.Uint64(l)), 16
		}
		if n < head || n > size-at {
			return false
		}
		if string(h[4:8]) == "moov" {
			b := read(r, at+head, min(n-head, maxBoxRead))
			return bytes.Contains(b, []byte("com.serato.dj")) && bytes.Contains(b, []byte("markers"))
		}
		at += n
	}
	return false
}

// inChunks looks for an ID3 chunk with Serato's frames in an AIFF or WAV file.
func inChunks(r io.ReaderAt, size int64, magic string, order binary.ByteOrder) bool {
	if string(read(r, 0, 4)) != magic {
		return false
	}
	at := int64(12)
	for range maxChunks {
		h := read(r, at, 8)
		if h == nil {
			return false
		}
		n := int64(order.Uint32(h[4:]))
		if n > size-at-8 {
			return false
		}
		if id := strings.ToUpper(string(h[:4])); id == "ID3 " {
			_, err := Find(io.NewSectionReader(r, at+8, n), n)
			return err == nil
		}
		at += 8 + n + n&1
	}
	return false
}
