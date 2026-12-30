// Package audioheader shares container-prefix handling between inspection and
// decoding so that both pipelines see precisely the same first audio byte.
package audioheader

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

func parseID3Header(h [10]byte) (int64, bool, error) {
	if h[3] < 2 || h[3] > 4 {
		return 0, false, errors.New("audio: unsupported ID3 version")
	}
	for _, b := range h[6:10] {
		if b&128 != 0 {
			return 0, false, errors.New("audio: invalid ID3 size")
		}
	}
	n := int64(h[6])<<21 | int64(h[7])<<14 | int64(h[8])<<7 | int64(h[9])
	if n > 16<<20 {
		return 0, false, errors.New("audio: ID3 too large")
	}
	if h[5]&16 != 0 {
		if h[3] != 4 {
			return 0, false, errors.New("audio: invalid ID3 footer flag")
		}
		return n, true, nil
	}
	return n, false, nil
}

func checkID3Footer(r io.Reader, h [10]byte) error {
	var footer [10]byte
	if _, err := io.ReadFull(r, footer[:]); err != nil {
		return err
	}
	if string(footer[:3]) != "3DI" || !bytes.Equal(footer[3:], h[3:]) {
		return errors.New("audio: invalid ID3 footer")
	}
	return nil
}

const (
	maxID3Tags    = 8
	maxID3Padding = 64 << 10
)

func SkipID3(r *bufio.Reader) error {
	var padded int
	for count := 0; ; count++ {
		if count > 0 {
			for {
				b, err := r.Peek(1)
				if err == io.EOF {
					return nil
				}
				if err != nil {
					return err
				}
				if b[0] != 0 {
					break
				}
				if padded >= maxID3Padding {
					return errors.New("audio: excessive post-ID3 padding")
				}
				_, _ = r.ReadByte()
				padded++
			}
		}
		prefix, err := r.Peek(3)
		if err != nil {
			if count == 0 {
				return err
			}
			if err == io.EOF {
				if len(prefix) > 0 && bytes.HasPrefix([]byte("ID3"), prefix) {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
			return err
		}
		if string(prefix) != "ID3" {
			return nil
		}
		if count >= maxID3Tags {
			return errors.New("audio: too many ID3 headers")
		}
		var h [10]byte
		if _, err = io.ReadFull(r, h[:]); err != nil {
			return err
		}
		n, footer, err := parseID3Header(h)
		if err != nil {
			return err
		}
		if _, err = io.CopyN(io.Discard, r, n); err != nil {
			return err
		}
		if footer {
			if err := checkID3Footer(r, h); err != nil {
				return err
			}
		}
	}
}

// SkipID3NoPadding skips validated ID3v2 tags but leaves bytes after the final
// tag untouched. MP3's lavf58 resync starts at the exact post-tag offset, so
// zero padding there must remain visible as junk to the MP3 parser.
func SkipID3NoPadding(r *bufio.Reader) error {
	for count := 0; ; count++ {
		prefix, err := r.Peek(3)
		if err != nil {
			if count == 0 {
				return err
			}
			if err == io.EOF {
				return nil
			}
			return err
		}
		if string(prefix) != "ID3" {
			return nil
		}
		if count >= maxID3Tags {
			return errors.New("audio: too many ID3 headers")
		}
		var h [10]byte
		if _, err = io.ReadFull(r, h[:]); err != nil {
			return err
		}
		n, footer, err := parseID3Header(h)
		if err != nil {
			return err
		}
		if _, err = io.CopyN(io.Discard, r, n); err != nil {
			return err
		}
		if footer {
			if err := checkID3Footer(r, h); err != nil {
				return err
			}
		}
	}
}

// MP4Starts are the box names that can begin an MP4 or QuickTime file.
var MP4Starts = []string{"ftyp", "styp", "moov", "mdat", "wide", "free", "skip", "pnot"}

func MP4BoxAt(b []byte) int {
	for i := 1; i <= 3 && i+4 <= len(b); i++ {
		for _, name := range MP4Starts {
			if string(b[i:i+4]) == name {
				return i
			}
		}
	}
	return 0
}

// SkipID3Seeker skips zero or more consecutive validated ID3v2 tags (plus
// bounded post-tag NUL padding) at the start of r using Seek so large embedded
// pictures are never read into memory.
func SkipID3Seeker(r io.ReadSeeker, fileSize int64) (int64, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	var off int64
	var padded int
	var zbuf [512]byte
	for count := 0; ; count++ {
		if count > 0 && off < fileSize {
			for off < fileSize {
				toRead := int(min(int64(len(zbuf)), fileSize-off))
				if _, err := r.Seek(off, io.SeekStart); err != nil {
					return 0, err
				}
				if _, err := io.ReadFull(r, zbuf[:toRead]); err != nil {
					return 0, err
				}
				nz := 0
				for nz < toRead && zbuf[nz] == 0 {
					nz++
				}
				// An MP4 box may follow an ID3 tag with its first one to
				// three size bytes equal to zero. Keep the box start so
				// callers see the complete size-and-ftyp header.
				if nz > 0 && off+int64(nz)+7 <= fileSize {
					var probe [7]byte
					if _, err := r.Seek(off+int64(nz), io.SeekStart); err == nil {
						if _, err = io.ReadFull(r, probe[:]); err == nil {
							if at := MP4BoxAt(probe[:]); at > 0 {
								start := off + int64(nz) - int64(4-at)
								if _, err := r.Seek(start, io.SeekStart); err != nil {
									return 0, err
								}
								return start, nil
							}
						}
					}
				}
				if padded+nz > maxID3Padding {
					return 0, errors.New("audio: excessive post-ID3 padding")
				}
				padded += nz
				off += int64(nz)
				if nz < toRead {
					break
				}
			}
			if _, err := r.Seek(off, io.SeekStart); err != nil {
				return 0, err
			}
		}
		if fileSize-off < 3 {
			break
		}
		var h [10]byte
		readLen := int(min(int64(len(h)), fileSize-off))
		if _, err := io.ReadFull(r, h[:readLen]); err != nil {
			return 0, err
		}
		if string(h[:3]) != "ID3" {
			if _, err := r.Seek(off, io.SeekStart); err != nil {
				return 0, err
			}
			break
		}
		if count >= maxID3Tags {
			return 0, errors.New("audio: too many ID3 headers")
		}
		if readLen < 10 {
			return 0, io.ErrUnexpectedEOF
		}
		n, footer, err := parseID3Header(h)
		if err != nil {
			return 0, err
		}
		off += 10 + n
		if off > fileSize {
			return 0, io.ErrUnexpectedEOF
		}
		if _, err = r.Seek(off, io.SeekStart); err != nil {
			return 0, err
		}
		if footer {
			if fileSize-off < 10 {
				return 0, io.ErrUnexpectedEOF
			}
			if err = checkID3Footer(r, h); err != nil {
				return 0, err
			}
			off += 10
		}
	}
	return off, nil
}

// SkipID3SeekerNoPadding is the seeker equivalent of SkipID3NoPadding.
func SkipID3SeekerNoPadding(r io.ReadSeeker, fileSize int64) (int64, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	var off int64
	for count := 0; ; count++ {
		if fileSize-off < 3 {
			break
		}
		if _, err := r.Seek(off, io.SeekStart); err != nil {
			return 0, err
		}
		var h [10]byte
		readLen := int(min(int64(len(h)), fileSize-off))
		if _, err := io.ReadFull(r, h[:readLen]); err != nil {
			return 0, err
		}
		if string(h[:3]) != "ID3" {
			break
		}
		if count >= maxID3Tags {
			return 0, errors.New("audio: too many ID3 headers")
		}
		if readLen < 10 {
			return 0, io.ErrUnexpectedEOF
		}
		n, footer, err := parseID3Header(h)
		if err != nil {
			return 0, err
		}
		off += 10 + n
		if off > fileSize {
			return 0, io.ErrUnexpectedEOF
		}
		if footer {
			if fileSize-off < 10 {
				return 0, io.ErrUnexpectedEOF
			}
			if _, err := r.Seek(off, io.SeekStart); err != nil {
				return 0, err
			}
			if err := checkID3Footer(r, h); err != nil {
				return 0, err
			}
			off += 10
		}
	}
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return off, nil
}
