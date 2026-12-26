package deezer

import (
	"bytes"
	"context"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/crypto/blowfish"
)

// A song as Deezer keeps it, and as it has to arrive.
func stripedSong(t *testing.T, sngID string, size int) (stored, plain []byte) {
	t.Helper()
	plain = make([]byte, size)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range plain {
		plain[i] = byte(r.Uint32())
	}
	copy(plain, "fLaC")
	stored = bytes.Clone(plain)
	bf, err := blowfish.NewCipher(blowfishKey(sngID))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i*2048+2048 <= size; i += 3 {
		b := stored[i*2048 : i*2048+2048]
		cipher.NewCBCEncrypter(bf, []byte{0, 1, 2, 3, 4, 5, 6, 7}).CryptBlocks(b, b)
	}
	return stored, plain
}

// #475: on weak Wi-Fi 23 LOADs of two songs failed in a row. A connection that broke threw away all that had arrived, and the next LOAD began
// with the first byte, so a song longer than the line held never came. Each connection here breaks after 150 kB of a song of 2 MB.
func TestSongGoesOnWhereTheLineBroke(t *testing.T) {
	const size, holds = 2<<20 + 777, 150_000
	stored, plain := stripedSong(t, "123", size)
	for _, knowsRange := range []bool{true, false} {
		t.Run(fmt.Sprintf("range=%v", knowsRange), func(t *testing.T) {
			var sent, asked atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := asked.Add(1)
				from := 0
				if v := r.Header.Get("Range"); v != "" && knowsRange {
					from, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(v, "bytes="), "-"))
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, size-1, size))
				}
				w.Header().Set("Content-Length", strconv.Itoa(size-from))
				if from > 0 {
					w.WriteHeader(http.StatusPartialContent)
				}
				part := stored[from:]
				cut := len(part) > holds && (knowsRange || n < 3)
				if cut {
					part = part[:holds]
				}
				w.Write(part)
				sent.Add(int64(len(part)))
				if cut {
					w.(http.Flusher).Flush()
					c, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						c.(*net.TCPConn).CloseWrite()
						io.Copy(io.Discard, c)
						c.Close()
					}
				}
			}))
			defer srv.Close()
			s := &Session{hc: &http.Client{Transport: &http.Transport{}}}
			dst := filepath.Join(t.TempDir(), "song")
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			if err := s.fetchDecrypt(ctx, srv.URL, "123", dst); err != nil {
				t.Fatalf("the song did not arrive after %d connection(s): %v", asked.Load(), err)
			}
			if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, plain) {
				t.Fatalf("the song is not whole: %d of %d bytes, %v", len(got), len(plain), err)
			}
			if knowsRange && sent.Load() > size*11/10 {
				t.Fatalf("%d bytes sent for a song of %d: it was started again instead of gone on with", sent.Load(), size)
			}
		})
	}
}

// A connection that stands still is replaced after ten seconds, for as long as each one brings something.
func TestStalledSongGoesOn(t *testing.T) {
	const size = 10 * mediaStripe
	stored, plain := stripedSong(t, "123", size)
	dst := filepath.Join(t.TempDir(), "song")
	synctest.Test(t, func(t *testing.T) {
		var ranges []string
		s := &Session{hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			from := 0
			h := http.Header{}
			status := http.StatusOK
			if v := r.Header.Get("Range"); v != "" {
				ranges = append(ranges, v)
				from, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(v, "bytes="), "-"))
				h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, size-1, size))
				status = http.StatusPartialContent
			}
			part := stored[from:]
			body := io.Reader(bytes.NewReader(part))
			if len(part) > 3*mediaStripe { // three stripes and a bit, then nothing
				body = io.MultiReader(bytes.NewReader(part[:3*mediaStripe+100]), &pacedBody{ctx: r.Context(), stall: true})
			}
			return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(body), ContentLength: int64(len(part))}, nil
		})}}
		start := time.Now()
		if err := s.fetchDecrypt(t.Context(), "https://media.invalid/track", "123", dst); err != nil {
			t.Fatal(err)
		}
		if got := time.Since(start); got < 30*time.Second || got > 32*time.Second {
			t.Errorf("%v for three stalls, want ten seconds each", got)
		}
		if want := []string{"bytes=18432-", "bytes=36864-", "bytes=55296-"}; fmt.Sprint(ranges) != fmt.Sprint(want) {
			t.Errorf("asked for %v, want %v", ranges, want)
		}
	})
	if got, err := os.ReadFile(dst); err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("the song is not whole: %d of %d bytes, %v", len(got), len(plain), err)
	}
}

// Another file behind the address, or nothing new again and again, ends the transfer.
func TestSongIsNotSplicedOrAskedForForever(t *testing.T) {
	stored, _ := stripedSong(t, "123", 4*mediaStripe)
	for _, tc := range []struct {
		name, contentRange string
		status             int
	}{
		{"another size", "bytes 6144-9999/10000", http.StatusPartialContent},
		{"another place", "bytes 0-24575/24576", http.StatusPartialContent},
		{"gone", "", http.StatusForbidden},
		{"nothing new", "bytes 6144-24575/24576", http.StatusPartialContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				asked := 0
				s := &Session{hc: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if asked++; asked == 1 {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(stored[:mediaStripe+10])), ContentLength: int64(len(stored))}, nil
					}
					return &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Range": {tc.contentRange}},
						Body: io.NopCloser(strings.NewReader("")), ContentLength: int64(len(stored) - mediaStripe)}, nil
				})}}
				err := s.fetchDecrypt(t.Context(), "https://media.invalid/track", "123", filepath.Join(dir, "song"))
				if !errors.As(err, new(TransferError)) || asked > 2+mediaFruitless {
					t.Fatalf("%v after %d connections", err, asked)
				}
			})
			if left, _ := os.ReadDir(dir); len(left) != 0 {
				t.Fatalf("left %v", left)
			}
		})
	}
}

// The account's questions: one lost on the way is asked again, long before the 30 s it used to fail after.
func TestLostQuestionIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		asked := 0
		s := &Session{hc: &http.Client{Timeout: 30 * time.Second, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			if string(b) != `{"sng_id":"1"}` {
				t.Errorf("question %d: %q", asked, b)
			}
			if asked++; asked < 3 {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"results":7}`)), Header: http.Header{}}, nil
		})}}
		start := time.Now()
		var out struct{ Results int }
		if err := s.gw(t.Context(), url.Values{}, map[string]string{"sng_id": "1"}, &out); err != nil || out.Results != 7 {
			t.Fatalf("no answer after %v: %v", time.Since(start), err)
		}
		if got := time.Since(start); got != 20*time.Second {
			t.Errorf("answered after %v, want 20s", got)
		}
	})
}
