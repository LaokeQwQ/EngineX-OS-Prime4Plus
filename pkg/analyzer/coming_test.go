package analyzer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

// mp3Song is an MP3 of n silent frames at a constant 320 kbit/s, 44100 Hz, stereo, with the padding bytes an encoder puts in.
func mp3Song(n int) []byte {
	var b []byte
	for i := range n {
		size := 144*320000*(i+1)/44100 - 144*320000*i/44100
		frame := make([]byte, size)
		copy(frame, []byte{0xff, 0xfb, 0xe0, 0x00})
		if size > 1044 {
			frame[2] |= 2
		}
		b = append(b, frame...)
	}
	return b
}

// mp3Tag is the frame that an encoder puts in front: how many frames and bytes follow, and with an encoder's name its delay and padding.
func mp3Tag(name, encoder string, frames, size, delay, padding int) []byte {
	b := make([]byte, 1044)
	copy(b, []byte{0xff, 0xfb, 0xe0, 0x00})
	p := b[36:]
	copy(p, name)
	binary.BigEndian.PutUint32(p[4:], 15)
	binary.BigEndian.PutUint32(p[8:], uint32(frames))
	binary.BigEndian.PutUint32(p[12:], uint32(size))
	copy(p[120:], encoder)
	d := uint32(delay)<<12 | uint32(padding)
	p[141], p[142], p[143] = byte(d>>16), byte(d>>8), byte(d)
	return b
}

// noTag is size bytes of an MP3 at 44100 Hz without a tag; rate is the third byte of its frames' heads.
func noTag(size int, rate byte) []byte {
	b := make([]byte, 0, size+2000)
	kbps := map[byte]int{0x90: 128, 0xb0: 192, 0xe0: 320}[rate]
	for i := 0; len(b) < size; i++ {
		n := 144000*kbps*(i+1)/44100 - 144000*kbps*i/44100
		frame := make([]byte, n)
		copy(frame, []byte{0xff, 0xfb, rate, 0x00})
		if n > 144000*kbps/44100 {
			frame[2] |= 2
		}
		b = append(b, frame...)
	}
	return b[:size]
}

// endTags is an APEv2 tag with a picture and an ID3v1 tag, size bytes together.
func endTags(size int) []byte {
	b := bytes.Repeat([]byte{7}, size)
	copy(b, "APETAGEX")
	copy(b[size-128-32:], "APETAGEX")
	copy(b[size-128:], "TAG")
	return b
}

func id3(size int) []byte {
	b := make([]byte, 10+size)
	copy(b, "ID3\x04\x00\x00")
	b[6], b[7], b[8], b[9] = byte(size>>21&0x7f), byte(size>>14&0x7f), byte(size>>7&0x7f), byte(size&0x7f)
	return b
}

// Of a song that is still being downloaded its beginning says how long it will be, by the rules the unit's FFmpeg counts with. What does not
// say it has to come in whole.
func TestTheBeginningSaysHowLongTheSongIs(t *testing.T) {
	song := mp3Song(2000)
	vbr := bytes.Clone(song)
	copy(vbr[144*320000*40/44100:], []byte{0xff, 0xfb, 0xb0, 0x00}) // the 41st frame has another bit rate
	pcm := make([]int32, 3*44100)
	for i := range pcm {
		pcm[i] = int32(i % 20000)
	}
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, pcm); err != nil {
		t.Fatal(err)
	}
	longFLAC := append(flac.Bytes(), make([]byte, 400<<10)...)
	wav := func(size uint32, change func([]byte)) []byte {
		b := testaudio.WAV(pcm)
		b = append(b, make([]byte, 400<<10)...)
		binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
		if i := bytes.Index(b, []byte("data")); i > 0 {
			if size == 0 {
				size = uint32(len(b) - i - 8)
			}
			binary.LittleEndian.PutUint32(b[i+4:], size)
		}
		if change != nil {
			change(b)
		}
		return b
	}
	wavFrames := func(b []byte) int64 {
		i := bytes.Index(b, []byte("data"))
		return int64(binary.LittleEndian.Uint32(b[i+4:])) / int64(binary.LittleEndian.Uint16(b[32:]))
	}
	for _, c := range []struct {
		name    string
		file    []byte
		frames  int64 // -1: it has to be whole
		counted bool
	}{
		{"LAME, delay and padding", append(mp3Tag("Info", "LAME3.100", 2000, len(song)+1044, 576, 1344), song...), 2000*1152 - (576 + 529) - (1344 - 529), false},
		{"LAME, a padding that is shorter than the decoder's delay", append(mp3Tag("Info", "LAME3.100", 2000, len(song)+1044, 576, 200), song...), 2000*1152 - (576 + 529), false},
		{"Xing without an encoder's name", append(mp3Tag("Xing", "", 2000, len(song)+1044, 0, 0), song...), 2000 * 1152, false},
		{"behind an ID3 tag with a picture", append(id3(300_000), append(mp3Tag("Info", "Lavc58.13", 2000, len(song)+1044, 1105, 700), song...)...), 2000*1152 - (1105 + 529) - (700 - 529), false},
		{"no tag, a constant rate", song, 2000*1152 - 1, true},
		// What the real Engine 5.4.0 has written into its library for whole files of these sizes and rates.
		{"no tag, 192 kbit/s", noTag(1440705, 0xb0), 2647295, true},
		{"no tag, a picture tag of 300 KB at the end", append(noTag(1440705, 0xb0), endTags(1740923-1440705)...), 3198946, true},
		{"no tag, 320 kbit/s for 12 s, then less", append(noTag(480653, 0xe0), noTag(1372620-480653, 0x90)...), 1513314, true},
		{"no tag, a rate that changes", vbr, -1, false},
		{"a tag of another file", append(mp3Tag("Info", "LAME3.100", 900, len(song)/2, 576, 1344), song...), -1, false},
		{"a tag that does not say how many", func() []byte {
			b := append(mp3Tag("Info", "LAME3.100", 0, 0, 576, 1344), song...)
			b[36+7] = 0
			return b
		}(), -1, false},
		{"FLAC", longFLAC, int64(len(pcm)), false},
		{"FLAC that does not say it", func() []byte {
			b := bytes.Clone(longFLAC)
			b[21] &= 0xf0
			clear(b[22:26])
			return b
		}(), -1, false},
		{"WAV", wav(0, nil), wavFrames(wav(0, nil)), false},
		{"WAV without channels", wav(0, func(b []byte) {
			clear(b[22:24])
			clear(b[32:34])
		}), -1, false},
		{"WAV with a zero byte frame", wav(0, func(b []byte) {
			binary.LittleEndian.PutUint16(b[22:], 1)
			clear(b[32:34])
			binary.LittleEndian.PutUint16(b[34:], 1)
		}), -1, false},
		{"WAV written without an end", wav(0xffffffff, func(b []byte) { binary.LittleEndian.PutUint32(b[4:], 0xffffffff) }), -1, false},
		{"WAV with an MP3 in it", wav(0, func(b []byte) { b[20], b[21] = 0x55, 0 }), -1, false},
		{"AIFF", testaudio.AIFF(append(pcm, make([]int32, 100_000)...), 48000, false), int64(len(pcm) + 100_000), false},
		{"AIFF, the other byte order", testaudio.AIFF(append(pcm, make([]int32, 100_000)...), 44100, true), int64(len(pcm) + 100_000), false},
		{"an Ogg", append(testaudio.SpotifyOggMetadataPage(100), make([]byte, 400<<10)...), -1, false},
		{"nothing known", make([]byte, 400<<10), -1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			// It never says anything else on the way than at its end; and until it can say it, it asks for more.
			var at int
			var h ComingHead
			var err error
			for at = 1000; ; at += 50_000 {
				at = min(at, len(c.file))
				if h, err = ReadComingHead(bytes.NewReader(c.file[:at]), int64(at), int64(len(c.file))); !errors.Is(err, ErrComingMore) {
					break
				}
				if at == len(c.file) {
					t.Fatal("the whole file is here, and it asks for more")
				}
			}
			if c.frames < 0 {
				if !errors.Is(err, ErrComingUnfit) {
					t.Fatalf("%+v, %v after %d bytes: this song cannot say it", h, err, at)
				}
				return
			}
			if err != nil || h.Frames != c.frames || h.FramesCounted != c.counted || h.Shift != 0 {
				t.Fatalf("%+v, %v, want %d frames", h, err, c.frames)
			}
			if at >= len(c.file) || at > 520_000 {
				t.Fatalf("only after %d of %d bytes", at, len(c.file))
			}
			whole, err := ReadComingHead(bytes.NewReader(c.file), int64(len(c.file)), int64(len(c.file)))
			if err != nil || whole != h {
				t.Fatalf("the whole file says %+v, %v; its beginning %+v", whole, err, h)
			}
		})
	}
}

// The decoder gets the song through a pipe while it comes in, and its sound is there before the song's end.
func TestADecoderReadsASongThatComesIn(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("/proc")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no shell")
	}
	// It stands for enginex-avdec: a head of 44100 Hz, two channels, and the bytes as they come.
	dec := filepath.Join(t.TempDir(), "enginex-avdec")
	script := `#!/bin/sh
[ "$1 $2 $3" = "--framed-stereo /proc/self/fd/0 0" ] || exit 7
printf 'EXA3\104\254\000\000\002\000\000\000\020\000\000\000'
printf 'mp3\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000\000'
exec cat /proc/self/fd/0
`
	if err := os.WriteFile(dec, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENGINEX_AVDEC", dec)
	r, w := io.Pipe()
	pid := 0
	s, err := OpenComing(t.Context(), r, func(p int) { pid = p })
	if err != nil {
		t.Fatal(err)
	}
	if m := s.Meta(); m.SampleRate != 44100 || m.Channels != 2 || s.OutChannels() != 2 || pid == 0 {
		t.Fatalf("%+v, process %d", m, pid)
	}
	piece := bytes.Repeat([]byte("12345678"), 1024)
	for i := range 3 {
		if _, err := w.Write(piece); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, len(piece))
		if n, err := s.ReadInterleaved(b); n != len(b) || err != nil || !bytes.Equal(b, piece) {
			t.Fatalf("piece %d: %d bytes, %v", i, n, err)
		}
	}
	_, _ = w.Write(piece[:804])
	w.Close()
	if n, err := s.ReadInterleaved(make([]byte, 8192)); n != 800 || err != io.EOF {
		t.Fatalf("the end: %d bytes in whole frames, %v", n, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Nobody wants the song any more while the line stands still: the decoder goes, and nobody waits for the line.
	ctx, stop := context.WithCancel(t.Context())
	r, w = io.Pipe()
	defer w.Close()
	if s, err = OpenComing(ctx, r, nil); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, stop)
	start := time.Now()
	if n, err := s.ReadInterleaved(make([]byte, 8192)); n != 0 || err == nil || strings.Contains(err.Error(), "EOF") {
		t.Fatalf("%d bytes, %v", n, err)
	}
	_ = s.Close()
	if took := time.Since(start); took > 5*time.Second {
		t.Fatal(took)
	}
}

// With the unit's own decoder (ENGINEX_AVDEC) and a folder of songs (ENGINEX_ALONG_SONGS): what comes out while a song comes in is, bit for
// bit, what comes out of the finished file, and as many samples as its beginning said. On a build host; see tools/avdec.
func TestTheComingSongIsTheFinishedOne(t *testing.T) {
	dir := os.Getenv("ENGINEX_ALONG_SONGS")
	if dir == "" || FindAVDecBinary() == "" {
		t.Skip("no songs or no decoder")
	}
	files, _ := os.ReadDir(dir)
	for _, e := range files {
		t.Run(e.Name(), func(t *testing.T) {
			path := filepath.Join(dir, e.Name())
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			st, _ := f.Stat()
			h, err := ReadComingHead(f, st.Size(), st.Size())
			if err != nil {
				t.Skip("comes whole: ", err)
			}
			read := func(s *AVDecStereoStream, err error) []byte {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				var all []byte
				for b := make([]byte, 1<<20); ; {
					n, err := s.ReadInterleaved(b)
					all = append(all, b[:n]...)
					if err == io.EOF {
						return all
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			whole := read(OpenAVDecFramedStereo(path, 0, nil))
			coming := read(OpenComing(t.Context(), f, nil))
			if !bytes.Equal(whole, coming) {
				t.Fatalf("%d bytes from the file, %d while it comes", len(whole), len(coming))
			}
			if n := int64(len(whole) / 4 / h.Channels); n != h.Frames && !h.FramesCounted {
				t.Fatalf("%d frames, its beginning said %d (%+v)", n, h.Frames, h)
			}
		})
	}
}
