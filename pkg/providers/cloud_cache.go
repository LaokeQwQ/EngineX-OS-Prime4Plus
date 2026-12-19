package providers

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Cd1s/EngineX-OS/internal/audioheader"
)

// OpenCloudAudio opens one regular cache entry beneath the configured directory.
// OpenInRoot confines symlink resolution even if an entry is swapped after Lstat.
// Serve callers keep the verified descriptor; they must not reopen the pathname.
func OpenCloudAudio(dir, name string) (*os.File, os.FileInfo, error) {
	bad := errors.New("cloud: invalid audio cache entry")
	if filepath.Base(name) != name || !strings.HasPrefix(name, "cloud-") {
		return nil, nil, bad
	}
	before, e := os.Lstat(filepath.Join(dir, name))
	if e != nil || !before.Mode().IsRegular() || before.Size() < 12 || before.Size() > maxCloudAudio {
		return nil, nil, bad
	}
	f, e := os.OpenInRoot(dir, name)
	if e != nil {
		return nil, nil, bad
	}
	st, e := f.Stat()
	var h [12]byte
	if e != nil || !os.SameFile(before, st) || !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, bad
	}
	if _, e = f.ReadAt(h[:], 0); e != nil || !cloudAudioHeader(h[:], filepath.Ext(name)) {
		f.Close()
		return nil, nil, bad
	}
	return f, st, nil
}

// CloudCodec returns Engine's manifest codec and transport suffix. M4A may be
// AAC or ALAC; inspect the sample-table description, never infer AAC from .m4a.
func CloudCodec(dir, name string) (string, string, error) {
	f, st, e := OpenCloudAudio(dir, name)
	if e != nil {
		return "", "", e
	}
	defer f.Close()
	switch ext := filepath.Ext(name); ext {
	case ".mp3", ".flac", ".wav":
		return ext[1:], ext[1:], nil
	case ".aif", ".aiff":
		return "aiff", ext[1:], nil
	case ".ogg":
		return "vorbis", "ogg", nil
	case ".aac":
		var h [3]byte
		off, err := audioheader.SkipID3Seeker(f, st.Size())
		if err != nil {
			return "", "", err
		}
		_, e = f.ReadAt(h[:], off)
		if e == nil && h[0] == 0xff && h[1]&0xf6 == 0xf0 {
			return fmt.Sprintf("mp4a.40.%d", 1+(h[2]>>6)), "aac", nil
		}
	case ".m4a", ".alac":
		return cloudMP4Codec(f, st.Size())
	}
	return "", "", errors.New("cloud: unsupported audio codec")
}
func cloudMP4Codec(r io.ReaderAt, size int64) (string, string, error) {
	budget := 2048
	bad := errors.New("cloud: unsupported MP4 sample description")
	var walk func(int64, int64, int) string
	walk = func(off, end int64, depth int) string {
		if depth > 7 {
			return ""
		}
		for off+8 <= end && budget > 0 {
			budget--
			var b [16]byte
			if _, e := r.ReadAt(b[:8], off); e != nil {
				return ""
			}
			n := int64(binary.BigEndian.Uint32(b[:4]))
			header := int64(8)
			if n == 1 {
				if _, e := r.ReadAt(b[8:], off+8); e != nil {
					return ""
				}
				u := binary.BigEndian.Uint64(b[8:])
				if u > uint64(end-off) {
					return ""
				}
				n = int64(u)
				header = 16
			} else if n == 0 {
				n = end - off
			}
			if n < header || n > end-off {
				return ""
			}
			kind := string(b[4:8])
			switch kind {
			case "moov", "trak", "mdia", "minf", "stbl":
				if c := walk(off+header, off+n, depth+1); c != "" {
					return c
				}
			case "stsd":
				if n >= header+16 {
					if _, e := r.ReadAt(b[:], off+header); e == nil && binary.BigEndian.Uint32(b[4:8]) > 0 && binary.BigEndian.Uint32(b[8:12]) >= 8 && int64(binary.BigEndian.Uint32(b[8:12])) <= n-header-8 {
						switch string(b[12:16]) {
						case "mp4a":
							return "mp4a.40.2"
						case "alac":
							return "alac"
						}
					}
				}
			}
			off += n
		}
		return ""
	}
	if c := walk(0, size, 0); c != "" {
		return c, "mp4", nil
	}
	return "", "", bad
}
