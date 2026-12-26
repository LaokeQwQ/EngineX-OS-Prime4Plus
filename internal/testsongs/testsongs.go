// Package testsongs stands in for the program that makes the Stems of whole songs (tools/stems/drive_stems.py --songs) in tests of the computer's service
// and of the unit's.
package testsongs

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const mark = "EngineX plain 1\x00"

// Stems is a finished Stems file of so many samples, laid out as drive_stems.py does. The packets hold no music.
func Stems(frames int64, rate int) []byte { return StemsWith(frames, rate, mark, 160) }

// StemsWith is Stems with another beginning of the packets and another size of them.
func StemsWith(frames int64, rate int, mark string, packet int) []byte {
	u := func(v ...uint32) []byte {
		var b []byte
		for _, x := range v {
			b = binary.BigEndian.AppendUint32(b, x)
		}
		return b
	}
	box := func(kind string, parts ...[]byte) []byte {
		b := bytes.Join(parts, nil)
		return append(append(u(uint32(8+len(b))), kind...), b...)
	}
	full := func(kind string, parts ...[]byte) []byte { return box(kind, append([][]byte{u(0)}, parts...)...) }
	n := int((frames+1023)/1024 + 1)
	one := append([]byte(mark), bytes.Repeat([]byte{0xa5}, packet-len(mark))...)
	data := bytes.Repeat(one, n)
	head := append(box("ftyp", []byte("isom"), u(512), []byte("isomiso2mp41")), box("free")...)
	sizes := make([]uint32, n)
	for i := range sizes {
		sizes[i] = uint32(packet)
	}
	ms := uint32((frames*1000 + int64(rate) - 1) / int64(rate))
	table := box("stbl", full("stsd", u(1), box("mp4a", make([]byte, 28), full("esds", sound(rate)))), full("stts", u(1, uint32(n), 1024)), full("stsc", u(1, 1, uint32(n), 1)),
		full("stsz", u(0, uint32(n)), u(sizes...)), full("stco", u(1, uint32(len(head)+8))))
	media := box("mdia", full("mdhd", u(0, 0, uint32(rate), uint32(n*1024)), []byte{0x55, 0xc4, 0, 0}), box("minf", table))
	track := box("trak", full("tkhd", u(0, 0, 1, 0, ms)), box("edts", full("elst", u(1, ms, 1024, 0x10000))), media)
	return bytes.Join([][]byte{head, u(uint32(8 + len(data))), []byte("mdat"), data, box("moov", full("mvhd", u(0, 0, 1000, ms)), track)}, nil)
}

func sound(rate int) []byte {
	b := []byte("\x05\x80\x80\x80\x1c\x12\x00\x05\x08\x48\x00\x20\x08\xc8\x20\x0e\x4c\x61\x76\x63\x35\x38\x2e\x31\x33\x34\x2e\x31\x30\x30\x56\xe5\x00")
	index := bytes.IndexByte([]byte{96, 88, 64, 48, 44, 32, 24, 22, 16, 12, 11, 8}, byte(rate/1000))
	bits := func(at int) {
		for i := range 4 {
			q := 40 + at + i
			b[q/8] = b[q/8]&^(0x80>>(q%8)) | byte(index>>(3-i)&1)<<(7-q%8)
		}
	}
	bits(5)
	bits(22)
	return b
}

// Song is a "song" for the stand-in: its words say what becomes of it, the rest fills it up to size.
//
//	seconds=<n>   how long it is (default 30)      pace=<duration>   how long a window of 7 s takes
//	no=<why>      nobody can make it               fail=<why>        this computer could not
//	die           the program ends in the middle   hang              nothing comes any more
//	rubbish       a file without our mark          short             half of the song
//	other         the Stems of another song
func Song(words string, size int) []byte {
	b := []byte(words + "\n")
	return append(b, bytes.Repeat([]byte{'.'}, max(0, size-len(b)))...)
}

// Program is the stand-in itself, between stdin and stdout. PACE in the environment multiplies every pace.
func Program(in io.Reader, out io.Writer, pace float64) {
	type line struct {
		Song, Size, Stop int64
		High             bool
		Hold             *bool
	}
	type job struct {
		line
		words map[string]string
		sum   [sha256.Size]byte
	}
	var mu sync.Mutex
	word := sync.NewCond(&mu)
	hold, stopped := false, map[int64]bool{}
	jobs := make(chan job, 8)
	go func() {
		r := bufio.NewReader(in)
		for {
			b, err := r.ReadBytes('\n')
			var v line
			if err != nil || json.Unmarshal(b, &v) != nil {
				os.Exit(0)
			}
			if v.Song > 0 {
				song := make([]byte, v.Size)
				if _, err := io.ReadFull(r, song); err != nil {
					os.Exit(0)
				}
				first, _, _ := strings.Cut(string(song), "\n")
				words := map[string]string{}
				for _, w := range strings.Fields(first) {
					k, x, _ := strings.Cut(w, "=")
					words[k] = x
				}
				jobs <- job{v, words, sha256.Sum256(song)}
				continue
			}
			mu.Lock()
			if v.Hold != nil {
				hold = *v.Hold
			} else {
				stopped[v.Stop] = true
			}
			word.Broadcast()
			mu.Unlock()
		}
	}()
	say := func(v map[string]any, file []byte) {
		b, _ := json.Marshal(v)
		_, _ = out.Write(append(append(b, '\n'), file...))
	}
	for j := range jobs {
		seconds, window := 30.0, time.Duration(0)
		_, _ = fmt.Sscan(j.words["seconds"], &seconds)
		if p := j.words["pace"]; p != "" {
			window, _ = time.ParseDuration(p)
		}
		on := func(at float64) bool {
			mu.Lock()
			if hold && !stopped[j.Song] {
				say(map[string]any{"held": true}, nil)
				for hold && !stopped[j.Song] {
					word.Wait()
				}
				say(map[string]any{"held": false}, nil)
			}
			no := stopped[j.Song]
			mu.Unlock()
			if no {
				say(map[string]any{"song": j.Song, "no": "stopped"}, nil)
				return false
			}
			say(map[string]any{"song": j.Song, "at": at}, nil)
			return true
		}
		_, dies := j.words["die"]
		_, hangs := j.words["hang"]
		ok := on(0)
		for at := 7.0; ok && at < seconds; at += 7 {
			if dies {
				os.Exit(3)
			}
			for hangs {
				time.Sleep(time.Second)
			}
			time.Sleep(time.Duration(float64(window) * pace))
			ok = on(at)
		}
		if !ok {
			continue
		}
		if why := j.words["no"]; why != "" {
			say(map[string]any{"song": j.Song, "no": "left_out", "why": why}, nil)
			continue
		}
		if why := j.words["fail"]; why != "" {
			say(map[string]any{"song": j.Song, "no": "failed", "why": why}, nil)
			continue
		}
		frames, model := int64(seconds*44100), "htdemucs"
		if j.High {
			model = "htdemucs_ft"
		}
		file := Stems(frames, 44100)
		if _, bad := j.words["rubbish"]; bad {
			file = StemsWith(frames, 44100, "somebody else  \x00", 160)
		}
		if _, half := j.words["short"]; half {
			frames /= 2
			file = Stems(frames, 44100)
		}
		if _, other := j.words["other"]; other {
			j.sum[0]++
		}
		say(map[string]any{"song": j.Song, "size": len(file), "frames": frames, "rate": 44100, "model": model, "sha256": hex.EncodeToString(j.sum[:])}, file)
	}
}
