package analyzer

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
)

func BenchmarkDecodeWAV(b *testing.B) {
	data := testaudio.WAV(testaudio.Song(3))
	benchmarkDecoded(b, func() (*Audio, error) {
		return DecodeWAV(bytes.NewReader(data))
	})
}

func BenchmarkDecodeFLAC(b *testing.B) {
	var data bytes.Buffer
	if err := testaudio.FLAC(&data, testaudio.Song(3)); err != nil {
		b.Fatal(err)
	}
	benchmarkDecoded(b, func() (*Audio, error) {
		return DecodeFLAC(bytes.NewReader(data.Bytes()))
	})
}

func BenchmarkDecodeAIFF(b *testing.B) {
	data := testaudio.AIFF(testaudio.Song(3), testaudio.Rate, false)
	benchmarkDecoded(b, func() (*Audio, error) {
		return DecodeAIFF(bytes.NewReader(data))
	})
}

func BenchmarkDecodeCorpus(b *testing.B) {
	root := os.Getenv("ENGINEX_BENCH_CORPUS")
	if root == "" {
		b.Skip("set ENGINEX_BENCH_CORPUS to the generated format corpus")
	}
	for _, name := range []string{"mp3-320.mp3", "mp3-128.mp3", "vorbis.ogg", "opus.opus", "aac.m4a", "alac.m4a"} {
		path := filepath.Join(root, name)
		if _, err := os.Stat(path); err != nil {
			b.Run(name, func(b *testing.B) { b.Skip("fixture missing") })
			continue
		}
		b.Run(name, func(b *testing.B) {
			benchmarkStreamPath(b, path)
		})
	}
}

func benchmarkDecoded(b *testing.B, decode func() (*Audio, error)) {
	b.Helper()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		audio, err := decode()
		if err != nil {
			b.Fatal(err)
		}
		if len(audio.Samples) == 0 {
			b.Fatal("decoder returned no samples")
		}
	}
}

func benchmarkStreamPath(b *testing.B, path string) {
	b.Helper()
	b.ReportAllocs()
	buf := make([]float32, 16384)
	for i := 0; i < b.N; i++ {
		stream, err := OpenStream(path, nil)
		if err != nil {
			b.Fatal(err)
		}
		for {
			n, rerr := stream.ReadMono(buf)
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				_ = stream.Close()
				b.Fatal(rerr)
			}
			if n == 0 {
				_ = stream.Close()
				b.Fatal("decoder returned no samples")
			}
		}
		if err := stream.Close(); err != nil {
			b.Fatal(err)
		}
	}
}
