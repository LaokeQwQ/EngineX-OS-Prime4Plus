package deemixclient

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf16"
)

var tagInPlaceSeq atomic.Uint64

// TagInPlace embeds title, artist, and album tags into path in place when path
// is a FLAC, MP3 or MP4 without an existing title tag. It delegates to CopyTagged
// targeting a temp file in the same directory, preserves the file mode, and
// atomically renames it over path. It returns (false, nil) without rewriting
// when the file already has a TITLE/TIT2 tag or is an unsupported format.
func TagInPlace(path, title, artist, album string) (bool, error) {
	if path == "" || title == "" {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	tmpPath := filepath.Join(filepath.Dir(path), ".part-tag-"+strconv.Itoa(os.Getpid())+"-"+strconv.FormatUint(tagInPlaceSeq.Add(1), 10)+".tmp")
	tagged, err := CopyTagged(path, tmpPath, title, artist, album)
	if err != nil {
		_ = os.Remove(tmpPath)
		return false, err
	}
	if !tagged {
		return false, nil
	}
	if err := chmodPerm(tmpPath, info.Mode().Perm()); err != nil {
		_ = os.Remove(tmpPath)
		return false, err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return false, err
	}
	return true, nil
}

// CopyTagged writes dst as a copy of the download src with title, artist and
// album tags, when src is a FLAC, MP3 or MP4 that has no title of its own. Services
// send audio without tags and the cache names files by id, so a file Engine
// imports (streaming Stems) showed up as "<digits>.flac". The download itself
// is not touched: the import job may be embedding its cover at the same time.
// It reports false and writes nothing when src has a title already or is in a
// format it does not tag.
func CopyTagged(src, dst, title, artist, album string) (bool, error) {
	if title == "" {
		return false, nil
	}
	kind, err := coverAudioKind(src)
	if err != nil {
		return false, err
	}
	isFLAC := kind == "flac"
	isMP3 := kind == "mpeg" && strings.EqualFold(filepath.Ext(src), ".mp3")
	if !isFLAC && !isMP3 {
		return false, nil
	}
	f, err := os.Open(src)
	if err != nil {
		return false, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	head, _ := r.Peek(4)
	isFLAC := string(head) == "fLaC"
	isMP3 := !isFLAC && string(head) != "OggS" && strings.EqualFold(filepath.Ext(src), ".mp3")
	fields := [][2]string{{"TITLE", title}, {"ARTIST", artist}, {"ALBUM", album}}
	var moov mp4Box
	var made []byte
	var size int64
	has := true
	switch {
	case isMP4(src):
		if st, err := f.Stat(); err == nil {
			size = st.Size()
			moov, made, _ = mp4WithTags(f, size, fields)
			has = made == nil
		}
	case isFLAC:
		r.Discard(4)
		if found, err := flacHasVorbisField(r, "TITLE"); err == nil {
			has = found
		}
	case isMP3 && len(head) >= 3 && string(head[:3]) == "ID3":
		if tag, _, err := readID3(r); err == nil {
			has = id3HasFrame(tag, "TIT2")
		}
	case isMP3:
		has = false
	}
	if has {
		return false, nil
	}
	if made != nil {
		// moov and made hold places in the file that was just read, so its bytes are the ones copied: src opened again may
		// be the file another tagger of the same download has renamed there meanwhile, and its sound stands elsewhere.
		return true, rewriteFile(src, dst, func(_ io.Reader, out io.Writer) error {
			if _, err := io.CopyN(out, io.NewSectionReader(f, 0, moov.start), moov.start); err != nil {
				return err
			}
			if _, err := out.Write(made); err != nil {
				return err
			}
			_, err := io.CopyN(out, io.NewSectionReader(f, moov.end, size-moov.end), size-moov.end)
			return err
		})
	}
	if isFLAC {
		return true, rewriteFile(src, dst, func(in io.Reader, out io.Writer) error { return tagFLAC(in, out, fields) })
	}
	return true, rewriteFile(src, dst, func(in io.Reader, out io.Writer) error {
		return appendID3(in, out, func(tag id3Tag) []byte {
			var frames []byte
			for i, id := range []string{"TIT2", "TPE1", "TALB"} {
				// A frame the file has is kept: a tag holds one of each.
				if v := fields[i][1]; v != "" && !id3HasFrame(tag, id) {
					frames = append(frames, id3Frame(tag.version, id, id3Text(tag.version, v))...)
				}
			}
			return frames
		})
	})
}

const maxFLACMetaBytes = 16 << 20

type flacMeta struct {
	kind byte
	data []byte
}

// readFLACBlocks reads the metadata blocks that follow the "fLaC" marker.
func readFLACBlocks(r io.Reader) ([]flacMeta, error) {
	var blocks []flacMeta
	var total int64
	for {
		var h [4]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return nil, err
		}
		kind := h[0] & 0x7f
		size := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if len(blocks) == 0 && (kind != 0 || size != 34) {
			return nil, errors.New("tags: unexpected FLAC layout")
		}
		if total+int64(size) > maxFLACMetaBytes {
			return nil, errors.New("tags: FLAC metadata too large")
		}
		total += int64(size)
		data := make([]byte, size)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		blocks = append(blocks, flacMeta{kind, data})
		if h[0]&0x80 != 0 {
			break
		}
		if len(blocks) >= 128 {
			return nil, errors.New("tags: too many FLAC metadata blocks")
		}
	}
	return blocks, nil
}

// flacHasVorbisField walks FLAC metadata blocks after "fLaC" and skips
// non-VORBIS_COMMENT payloads without loading large PICTURE blocks into RAM.
func flacHasVorbisField(r *bufio.Reader, name string) (bool, error) {
	var total int64
	has := false
	for count := 0; ; {
		var h [4]byte
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return false, err
		}
		kind := h[0] & 0x7f
		size := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		if count == 0 && (kind != 0 || size != 34) {
			return false, errors.New("tags: unexpected FLAC layout")
		}
		if total+int64(size) > maxFLACMetaBytes {
			return false, errors.New("tags: FLAC metadata too large")
		}
		total += int64(size)
		if kind == 4 && !has {
			data := make([]byte, size)
			if _, err := io.ReadFull(r, data); err != nil {
				return false, err
			}
			has = vorbisHasField(data, name)
		} else {
			if _, err := r.Discard(size); err != nil {
				return false, err
			}
		}
		count++
		if h[0]&0x80 != 0 {
			return has, nil
		}
		if count >= 128 {
			return false, errors.New("tags: too many FLAC metadata blocks")
		}
	}
}

// parseVorbisComments decodes the user comment strings from a VORBIS_COMMENT block.
func parseVorbisComments(b []byte) []string {
	next := func() ([]byte, bool) {
		if len(b) < 4 {
			return nil, false
		}
		n := int(binary.LittleEndian.Uint32(b))
		if n < 0 || n > len(b)-4 {
			return nil, false
		}
		v := b[4 : 4+n]
		b = b[4+n:]
		return v, true
	}
	if _, ok := next(); !ok || len(b) < 4 { // vendor
		return nil
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	// Each comment needs at least a 4-byte length prefix, bounding count by len(b)/4.
	if int64(count) > int64(len(b)/4) {
		count = uint32(len(b) / 4)
	}
	out := make([]string, 0, count)
	for ; count > 0; count-- {
		v, ok := next()
		if !ok {
			break
		}
		out = append(out, string(v))
	}
	return out
}

// vorbisHasField reports whether a VORBIS_COMMENT block has a non-empty name= field.
func vorbisHasField(b []byte, name string) bool {
	next := func() ([]byte, bool) {
		if len(b) < 4 {
			return nil, false
		}
		n := int(binary.LittleEndian.Uint32(b))
		if n < 0 || n > len(b)-4 {
			return nil, false
		}
		v := b[4 : 4+n]
		b = b[4+n:]
		return v, true
	}
	if _, ok := next(); !ok || len(b) < 4 { // vendor
		return false
	}
	count := binary.LittleEndian.Uint32(b)
	b = b[4:]
	for ; count > 0; count-- {
		v, ok := next()
		if !ok {
			return false
		}
		if k, val, found := bytes.Cut(v, []byte("=")); found && len(val) > 0 && strings.EqualFold(string(k), name) {
			return true
		}
	}
	return false
}

// tagFLAC writes the file with one VORBIS_COMMENT block holding fields plus any
// existing Vorbis comments (BPM, KEY, ISRC, REPLAYGAIN, etc.), right after
// STREAMINFO, which must stay first. The other blocks are kept in order.
func tagFLAC(in io.Reader, out io.Writer, fields [][2]string) error {
	var magic [4]byte
	if _, err := io.ReadFull(in, magic[:]); err != nil {
		return err
	}
	if string(magic[:]) != "fLaC" {
		return errors.New("tags: not a FLAC file")
	}
	blocks, err := readFLACBlocks(in)
	if err != nil {
		return err
	}
	var entries []string
	overridden := make(map[string]bool, len(fields))
	for _, f := range fields {
		if f[1] != "" {
			entries = append(entries, f[0]+"="+f[1])
			overridden[strings.ToUpper(f[0])] = true
		}
	}
	for _, b := range blocks[1:] {
		if b.kind != 4 {
			continue
		}
		for _, existing := range parseVorbisComments(b.data) {
			if k, _, found := strings.Cut(existing, "="); found && overridden[strings.ToUpper(k)] {
				continue
			}
			entries = append(entries, existing)
		}
	}
	var comment []byte
	put := func(s string) {
		comment = binary.LittleEndian.AppendUint32(comment, uint32(len(s)))
		comment = append(comment, s...)
	}
	put("EngineX")
	comment = binary.LittleEndian.AppendUint32(comment, uint32(len(entries)))
	for _, e := range entries {
		put(e)
	}
	result := []flacMeta{blocks[0], {4, comment}}
	for _, b := range blocks[1:] {
		if b.kind != 4 {
			result = append(result, b)
		}
	}
	if _, err = out.Write(magic[:]); err != nil {
		return err
	}
	for i, b := range result {
		if len(b.data) >= 1<<24 {
			return errors.New("tags: FLAC block too large")
		}
		kind := b.kind
		if i == len(result)-1 {
			kind |= 0x80
		}
		if _, err = out.Write([]byte{kind, byte(len(b.data) >> 16), byte(len(b.data) >> 8), byte(len(b.data))}); err != nil {
			return err
		}
		if _, err = out.Write(b.data); err != nil {
			return err
		}
	}
	_, err = io.Copy(out, in)
	return err
}

// id3Text is a text frame's body: UTF-8 in ID3v2.4, UTF-16 with a byte order
// mark in ID3v2.3, which has no UTF-8.
func id3Text(version byte, s string) []byte {
	if version == 4 {
		return append([]byte{3}, s...)
	}
	b := []byte{1, 0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return b
}

// id3Frame is one frame of an ID3v2.3 or v2.4 tag.
func id3Frame(version byte, id string, body []byte) []byte {
	frame := []byte(id)
	if version == 4 {
		frame = append(frame, synchsafe(len(body))...)
	} else {
		frame = binary.BigEndian.AppendUint32(frame, uint32(len(body)))
	}
	return append(append(frame, 0, 0), body...)
}

// id3FramesEnd is where the tag's frames end and its padding starts, found by
// walking whole frames: a frame's own last bytes may be zero (UTF-16 text ends
// in one), so zeros cut from the end of the tag are not all padding.
func id3FramesEnd(tag id3Tag) (int, error) {
	f, end := tag.frames, 0
	for end < len(f) && f[end] != 0 {
		if len(f)-end < 10 {
			return 0, errors.New("tags: a broken ID3 frame header")
		}
		size := int(binary.BigEndian.Uint32(f[end+4 : end+8]))
		if tag.version == 4 {
			size = int(f[end+4]&0x7f)<<21 | int(f[end+5]&0x7f)<<14 | int(f[end+6]&0x7f)<<7 | int(f[end+7]&0x7f)
		}
		if size < 0 || size > len(f)-end-10 {
			return 0, errors.New("tags: an ID3 frame runs past its tag")
		}
		end += 10 + size
	}
	return end, nil
}

// appendID3 adds frames to the file's ID3v2 tag, or gives it a new tag.
func appendID3(in io.Reader, out io.Writer, frames func(tag id3Tag) []byte) error {
	r := bufio.NewReader(in)
	tag := id3Tag{version: 3}
	if head, err := r.Peek(3); err == nil && string(head) == "ID3" {
		if tag, _, err = readID3(r); err != nil {
			return err
		}
	}
	// Padding after the old frames would swallow a frame added behind it.
	end, err := id3FramesEnd(tag)
	if err != nil {
		return err
	}
	old, added := tag.frames[:end], frames(tag)
	if len(old)+len(added) >= 1<<28 {
		return errors.New("tags: tag too large")
	}
	for _, part := range [][]byte{{'I', 'D', '3', tag.version, 0, 0}, synchsafe(len(old) + len(added)), old, added} {
		if _, err := out.Write(part); err != nil {
			return err
		}
	}
	_, err = io.Copy(out, r)
	return err
}

// SameAudio reports whether the files a and b hold the same audio: one file, or the
// same bytes beside the tags CopyTagged and EmbedCover write (a FLAC's metadata
// blocks, an MP3's ID3v2 tag, an MP4's moov). A Stems import file made from a download, linked or
// tagged, holds that download's audio; a new download of other audio does not match.
func SameAudio(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	sa, err := fa.Stat()
	if err != nil {
		return false, err
	}
	sb, err := fb.Stat()
	if err != nil {
		return false, err
	}
	if os.SameFile(sa, sb) {
		return true, nil
	}
	tagA, tagB := tagSpan(fa, sa.Size()), tagSpan(fb, sb.Size())
	if sa.Size()-(tagA[1]-tagA[0]) != sb.Size()-(tagB[1]-tagB[0]) {
		return false, nil
	}
	beside := func(f *os.File, size int64, tag [2]int64) io.Reader {
		return io.MultiReader(io.NewSectionReader(f, 0, tag[0]), io.NewSectionReader(f, tag[1], size-tag[1]))
	}
	ra, rb := beside(fa, sa.Size(), tagA), beside(fb, sb.Size(), tagB)
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, errA := io.ReadFull(ra, bufA)
		m, errB := io.ReadFull(rb, bufB)
		if n != m || !bytes.Equal(bufA[:n], bufB[:m]) {
			return false, nil
		}
		if errA == io.EOF || errA == io.ErrUnexpectedEOF {
			return errB == io.EOF || errB == io.ErrUnexpectedEOF, nil
		}
		if errA != nil {
			return false, errA
		}
		if errB != nil {
			return false, errB
		}
	}
}

// tagSpan is the part of f that CopyTagged and EmbedCover write anew: a FLAC's metadata
// blocks and an MP3's ID3v2 tag from the start on, an MP4's moov; nothing in any other file.
func tagSpan(f *os.File, size int64) [2]int64 {
	r := bufio.NewReader(f)
	head, _ := r.Peek(4)
	switch {
	case isMP4(f.Name()):
		if moov, err := mp4Moov(f, size); err == nil {
			return [2]int64{moov.start, moov.end}
		}
	case string(head) == "fLaC":
		r.Discard(4)
		pos := int64(4)
		var total int64
		for count := 0; ; {
			var h [4]byte
			if _, err := io.ReadFull(r, h[:]); err != nil {
				return 0
			}
			kind := h[0] & 0x7f
			size := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
			if count == 0 && (kind != 0 || size != 34) {
				return 0
			}
			if total+int64(size) > maxFLACMetaBytes {
				return 0
			}
			total += int64(size)
			if _, err := r.Discard(size); err != nil {
				return 0
			}
			pos += 4 + int64(size)
			count++
			if h[0]&0x80 != 0 {
				return pos
			}
			if count >= 128 {
				return 0
			}
			return [2]int64{0, n}
		}
	case len(head) >= 3 && string(head[:3]) == "ID3":
		if tag, _, err := readID3(r); err == nil {
			return [2]int64{0, 10 + int64(len(tag.frames))}
		}
		if string(h[:3]) != "ID3" || (h[3] != 3 && h[3] != 4) || h[5] != 0 {
			return 0
		}
		size := int64(h[6]&0x7f)<<21 | int64(h[7]&0x7f)<<14 | int64(h[8]&0x7f)<<7 | int64(h[9]&0x7f)
		if size > maxID3Tag || 10+size > st.Size() {
			return 0
		}
		return 10 + size
	}
	return [2]int64{}
}
