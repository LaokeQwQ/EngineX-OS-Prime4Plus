package analyzer

import (
	"bytes"
	"testing"
)

func TestMalformedAudioReadersDoNotPanic(t *testing.T) {
	for _, data := range [][]byte{nil, {}, []byte("RIFF"), []byte("fLaC"), []byte("ID3\x04\x00\x00\x00\xff\xff\xff\xff"), []byte("OggS\x00")} {
		data := data
		t.Run(string(data), func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("malformed audio panicked: %v", r)
				}
			}()
			_, _ = DecodeWAV(bytes.NewReader(data))
			_, _ = DecodeFLAC(bytes.NewReader(data))
			_, _ = DecodeMP3(bytes.NewReader(data))
			_, _, _ = ParseOverviewSidecar(data)
		})
	}
}

func FuzzMalformedAudioReaders(f *testing.F) {
	for _, seed := range [][]byte{nil, []byte("RIFF"), []byte("fLaC"), []byte("ID3"), []byte("OggS")} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = DecodeWAV(bytes.NewReader(data))
		_, _ = DecodeFLAC(bytes.NewReader(data))
		_, _ = DecodeMP3(bytes.NewReader(data))
		_, _, _ = ParseOverviewSidecar(data)
	})
}
