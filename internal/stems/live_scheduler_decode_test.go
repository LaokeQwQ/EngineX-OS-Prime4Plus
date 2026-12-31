//go:build unix

package stems

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"reflect"
	"testing"
	"testing/iotest"
)

func schedulerDecodeFixture(t testing.TB, frames uint32, channels uint16, planes uint8) (LiveSegmentRequest, []byte) {
	t.Helper()
	q := LiveSegmentRequest{
		Generation: 1<<40 + 5, StartFrame: 7, TotalFrames: int64(frames) + 10,
		CoreFrames: frames, PadLeft: 7, PadRight: 3, SampleRate: 44100, Channels: channels,
	}
	resp, err := schedulerResponse(q)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if planes == 4 {
		// Extend the scheduler's three-plane fixture with one more PCM plane.
		plane := int(frames) * int(channels) * 2
		raw = append(raw, raw[liveResponseHeader:liveResponseHeader+plane]...)
		raw[34] = 4
		binary.LittleEndian.PutUint32(raw[36:], uint32(len(raw)-liveResponseHeader))
	}
	return q, raw
}

func TestLiveSchedulerDecodeMatchesBuffered(t *testing.T) {
	for _, tc := range []struct {
		name     string
		frames   uint32
		channels uint16
		planes   uint8
	}{
		{"tiny", 1, 1, 3},
		{"odd-mono", 32767, 1, 3}, // three full decode blocks, odd sample count
		{"stereo-tail", 12345, 2, 3},
		{"four-planes", 16385, 2, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, raw := schedulerDecodeFixture(t, tc.frames, tc.channels, tc.planes)
			want, err := DecodeLiveSegmentResponse(raw, q)
			if err != nil {
				t.Fatal(err)
			}
			for name, r := range map[string]io.Reader{
				"one-byte":      iotest.OneByteReader(bytes.NewReader(raw)),
				"data-with-EOF": iotest.DataErrReader(bytes.NewReader(raw)),
			} {
				got, err := readLiveSegmentResponse(r, q)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s: decoded %d samples, want %d with identical metadata and PCM: %v",
						name, len(got.PCM), len(want.PCM), err)
				}
			}
		})
	}
}

func TestLiveSchedulerDecodeRejectsPartialOrStale(t *testing.T) {
	q, raw := schedulerDecodeFixture(t, 16385, 2, 4)
	stale := bytes.Clone(raw)
	stale[8]++
	oversize := bytes.Clone(raw[:liveResponseHeader])
	binary.LittleEndian.PutUint32(oversize[36:], liveMaxPayload+1)
	for name, body := range map[string]io.Reader{
		"short-header":              bytes.NewReader(raw[:liveResponseHeader-1]),
		"short-block":               bytes.NewReader(raw[:liveResponseHeader+65537]),
		"missing-last-byte":         bytes.NewReader(raw[:len(raw)-1]),
		"trailing-byte":             io.MultiReader(bytes.NewReader(raw), bytes.NewReader([]byte{1})),
		"read-error-instead-of-EOF": io.MultiReader(bytes.NewReader(raw), iotest.ErrReader(io.ErrClosedPipe)),
		"unexpected-EOF-after-PCM":  io.MultiReader(bytes.NewReader(raw), iotest.ErrReader(io.ErrUnexpectedEOF)),
		"unexpected-EOF-with-PCM":   iotest.DataErrReader(io.MultiReader(bytes.NewReader(raw), iotest.ErrReader(io.ErrUnexpectedEOF))),
		"wrong-generation":          bytes.NewReader(stale),
		"oversize":                  bytes.NewReader(oversize),
	} {
		if got, err := readLiveSegmentResponse(body, q); err == nil || got.PCM != nil {
			t.Errorf("%s: invalid response returned %d samples, err=%v", name, len(got.PCM), err)
		}
	}
}

// Yield EOF to io.MultiReader only after a seek has superseded this request.
type schedulerDecodePause func()

func (pause schedulerDecodePause) Read([]byte) (int, error) {
	pause()
	return 0, io.EOF
}

func TestLiveSchedulerDecodeSeekMidResponse(t *testing.T) {
	calls := make(chan LiveSegmentRequest, 2)
	o := schedulerOpts(t, 96000, func(ctx context.Context, q LiveSegmentRequest) (*http.Response, error) {
		resp, err := schedulerResponse(q)
		if err != nil {
			return nil, err
		}
		// Even after cancellation the transport delivers a valid old payload.
		// Pause the replacement too, so any visible PCM must be stale.
		pause := schedulerDecodePause(func() {
			calls <- q
			<-ctx.Done()
		})
		resp.Body = io.NopCloser(io.MultiReader(
			io.LimitReader(resp.Body, liveResponseHeader+70001), pause, resp.Body))
		return resp, nil
	})
	s := NewLiveScheduler(o)
	defer s.Close()
	if err := s.OnTrackLoad(1, TrackLoadSpec{}); err != nil {
		t.Fatal(err)
	}
	first := schedulerTake(t, calls)
	if err := s.OnSeek(1, 68000); err != nil {
		t.Fatal(err)
	}
	next := schedulerTake(t, calls)
	c := s.Coverage(1)
	if next.Generation <= first.Generation || c.Generation != next.Generation || c.Active ||
		c.SegmentsDone != 0 || len(c.ReadyRanges) != 0 {
		t.Fatalf("old payload visible after seek: first=%d next=%d coverage=%+v", first.Generation, next.Generation, c)
	}
}

func BenchmarkLiveSchedulerDecode(b *testing.B) {
	q, raw := schedulerDecodeFixture(b, 44100*4, 2, 4)
	for _, mode := range []string{"buffered", "chunked"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			r := bytes.NewReader(nil)
			for b.Loop() {
				r.Reset(raw)
				var got LiveSegmentResponse
				var err error
				if mode == "buffered" {
					// Give the whole-buffer baseline the exact size up front.
					buf := make([]byte, len(raw)+1)
					if n, e := io.ReadFull(r, buf); n != len(raw) || e != io.ErrUnexpectedEOF {
						b.Fatalf("read %d bytes: %v", n, e)
					}
					got, err = DecodeLiveSegmentResponse(buf[:len(raw)], q)
				} else {
					got, err = readLiveSegmentResponse(r, q)
				}
				if err != nil || len(got.PCM)*2 != len(raw)-liveResponseHeader {
					b.Fatalf("decoded %d samples: %v", len(got.PCM), err)
				}
			}
		})
	}
}
