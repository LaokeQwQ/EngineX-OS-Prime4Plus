package stems

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// maxSongComputers is how many computers a unit works with at once.
const maxSongComputers = 16

var (
	songGone     = 45 * time.Second // a computer that says nothing for this long is gone
	songNoTaking = 60 * time.Second // and one that takes nothing of the song
)

// SongComputer is a computer of the network that makes whole songs.
type SongComputer struct {
	SongAbility
	Endpoint string
	Name     string
}

// FindSongComputers looks at the known addresses and asks the network. A computer that answers under two addresses is there once.
func FindSongComputers(ctx context.Context, known []string, timeout time.Duration) []SongComputer {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var found []SongComputer
	asked := map[string]bool{}
	ask := func(endpoint string) {
		endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
		mu.Lock()
		again := asked[endpoint] || len(asked) >= 4*maxSongComputers
		asked[endpoint] = true
		mu.Unlock()
		if again {
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, ok := LookAtSongComputer(ctx, endpoint, timeout)
			mu.Lock()
			defer mu.Unlock()
			if ok && len(found) < maxSongComputers && !slices.ContainsFunc(found, func(o SongComputer) bool { return o.ID == c.ID }) {
				found = append(found, c)
			}
		}()
	}
	for _, e := range known {
		ask(e)
	}
	_ = discoverLANServers(ctx, timeout, func(endpoint string, _ Beacon) bool { ask(endpoint); return false })
	wg.Wait()
	return found
}

// LookAtSongComputer asks one computer what it can do; false: it is not there, or does not make whole songs.
func LookAtSongComputer(ctx context.Context, endpoint string, timeout time.Duration) (SongComputer, bool) {
	c := SongComputer{Endpoint: endpoint}
	if !lanEndpoint(endpoint) {
		return c, false
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint+"/healthz", nil)
	if err != nil {
		return c, false
	}
	req.Close = true
	resp, err := (&http.Transport{Proxy: nil, DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		return c, false
	}
	defer resp.Body.Close()
	var h struct {
		OK      bool         `json:"ok"`
		Backend string       `json:"backend"`
		Device  string       `json:"device"`
		Songs   *SongAbility `json:"songs"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&h) != nil || !h.OK || !IsNeural(h.Backend) || h.Songs == nil ||
		h.Songs.Protocol != SongProtocol || h.Songs.ID == "" || len(h.Songs.ID) > 64 {
		return c, false
	}
	c.SongAbility, c.Name = *h.Songs, cleanComputerName(h.Device)
	if u, err := url.Parse(endpoint); err == nil && c.Name == "" {
		c.Name = u.Hostname() // whoever gets songs has a name in the Web Console
	}
	c.AtOnce, c.Ahead, c.Qualities = min(max(c.AtOnce, 1), 4), min(max(c.Ahead, 0), 4), offeredQualities(c.Qualities, QualityProtocol)
	return c, true
}

// cleanComputerName keeps a computer's name short and printable: it is shown in the Web Console.
func cleanComputerName(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(cleanWhy(s)), ".local")
	r := []rune(s)
	return string(r[:min(len(r), 40)])
}

// Song is what a computer is asked for.
type Song struct {
	File    io.Reader
	Size    int64
	Kind    string // SongKind
	High    bool
	Seconds float64 // as the library has it; 0: not known
	// Sent is told that the computer has the whole song, and At how many seconds of it are separated; -1: it waits. Either may be nil.
	Sent func()
	At   func(seconds float64)
}

// SongMade is what came back.
type SongMade struct {
	Size    int64
	Seconds float64
	Model   string
}

var (
	// ErrSongBusy: the computer has no place for the song now.
	ErrSongBusy = errors.New("the computer has no place now")
	// ErrSongGone: the computer cannot be reached, or not any more.
	ErrSongGone = errors.New("the computer is gone")
)

// SongRefused: the computer says that nobody can make this song this way.
type SongRefused struct{ Why string }

func (e *SongRefused) Error() string { return "the song cannot be made this way: " + e.Why }

// SongDriveError: the song could not be read, or its Stems not be written. The computer is not to blame.
type SongDriveError struct{ Err error }

func (e *SongDriveError) Error() string { return e.Err.Error() }
func (e *SongDriveError) Unwrap() error { return e.Err }

// songReader remembers that a transfer broke on the drive's side, and what was sent.
type songReader struct {
	r    io.Reader
	left int64
	sent func(sum string)
	sum  hash.Hash
	err  atomic.Pointer[error]
}

func (s *songReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p[:min(int64(len(p)), max(s.left, 1))])
	s.sum.Write(p[:n])
	if s.left -= int64(n); s.left < 0 {
		err = errors.New("the song became longer")
	} else if s.left == 0 && s.sent != nil {
		s.sent(hex.EncodeToString(s.sum.Sum(nil)))
		s.sent = nil
	} else if errors.Is(err, io.EOF) && s.left > 0 {
		err = io.ErrUnexpectedEOF
	}
	if err != nil && !errors.Is(err, io.EOF) {
		s.err.Store(&err)
	}
	return n, err
}

// songConn bounds how long a computer may be silent, once it has the song.
type songConn struct {
	net.Conn
	sent atomic.Bool
}

func (c *songConn) Read(p []byte) (int, error) {
	if c.sent.Load() {
		c.SetReadDeadline(time.Now().Add(songGone))
	}
	return c.Conn.Read(p)
}

func (c *songConn) Write(p []byte) (int, error) {
	c.SetWriteDeadline(time.Now().Add(songNoTaking))
	return c.Conn.Write(p)
}

// Make has the computer make a song and writes the finished file to out. The file is checked while it comes in; when Make returns an error, what is in out
// is worth nothing. A slow out only makes the computer wait.
func (c SongComputer) Make(ctx context.Context, song Song, out io.Writer) (SongMade, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var conn atomic.Pointer[songConn]
	var sum atomic.Pointer[string]
	body := &songReader{r: song.File, left: song.Size, sum: sha256.New(), sent: func(s string) {
		sum.Store(&s)
		if k := conn.Load(); k != nil {
			k.sent.Store(true)
			k.SetReadDeadline(time.Now().Add(songGone + songNoTaking)) // for a read that waits already: the last of it is still on its way
		}
		if song.Sent != nil {
			song.Sent()
		}
	}}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Endpoint+SongPath, io.NopCloser(body))
	if err != nil {
		return SongMade{}, err
	}
	req.ContentLength, req.Close = song.Size, true
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Expect", "100-continue") // a computer that has no place says so before the song is sent
	req.Header.Set(SongHeader, strconv.Itoa(SongProtocol))
	req.Header.Set(SongKindHeader, song.Kind)
	if song.High {
		req.Header.Set(QualityHeader, QualityHigh)
	}
	tr := &http.Transport{Proxy: nil, DisableCompression: true, DisableKeepAlives: true, ExpectContinueTimeout: 10 * time.Second, WriteBufferSize: 64 << 10,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			k, err := dialStems(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			sc := &songConn{Conn: k}
			conn.Store(sc)
			return sc, nil
		}}
	defer tr.CloseIdleConnections()
	resp, err := tr.RoundTrip(req)
	if e := body.err.Load(); e != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return SongMade{}, &SongDriveError{*e}
	}
	if err != nil {
		return SongMade{}, fmt.Errorf("%w: %w", ErrSongGone, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusServiceUnavailable:
		return SongMade{}, ErrSongBusy
	case resp.StatusCode != http.StatusOK || resp.Header.Get(SongHeader) != strconv.Itoa(SongProtocol):
		return SongMade{}, fmt.Errorf("the computer answers %d", resp.StatusCode)
	}
	return readSongAnswer(resp.Body, song, func() string {
		if s := sum.Load(); s != nil {
			return *s
		}
		return ""
	}, out)
}

// readSongAnswer reads the frames. sum is the SHA-256 of the song's file as it was sent, known when all of it was.
func readSongAnswer(body io.Reader, song Song, sum func() string, out io.Writer) (SongMade, error) {
	r := bufio.NewReaderSize(body, 64<<10)
	var file songFile
	var got int64
	var head [5]byte
	var buf []byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return SongMade{}, fmt.Errorf("%w: %w", ErrSongGone, err)
		}
		n := binary.BigEndian.Uint32(head[1:])
		if n > maxFrame {
			return SongMade{}, errors.New("the computer's answer makes no sense")
		}
		buf = slices.Grow(buf[:0], int(n))[:n]
		if _, err := io.ReadFull(r, buf); err != nil {
			return SongMade{}, fmt.Errorf("%w: %w", ErrSongGone, err)
		}
		switch head[0] {
		case 'W':
			if song.At != nil {
				song.At(-1)
			}
		case 'P':
			var v struct {
				At float64 `json:"at"`
			}
			if json.Unmarshal(buf, &v) == nil && song.At != nil && v.At >= 0 {
				song.At(v.At)
			}
		case 'D':
			got += int64(n)
			if _, err := file.Write(buf); err != nil {
				return SongMade{}, err
			}
			if _, err := out.Write(buf); err != nil {
				return SongMade{}, &SongDriveError{err}
			}
		case 'E':
			var v songEnd
			if json.Unmarshal(buf, &v) != nil {
				return SongMade{}, errors.New("the computer's answer makes no sense")
			}
			if v.No == SongLeftOut {
				return SongMade{}, &SongRefused{cleanWhy(v.Why)}
			} else if v.No == SongNoRoom {
				return SongMade{}, ErrSongBusy
			} else if v.No != "" {
				return SongMade{}, fmt.Errorf("the computer could not make it: %s", cleanWhy(v.Why))
			}
			// Two units, two programs, one that hangs behind: whatever mixes them up on the way, a song never gets another one's Stems.
			if v.SHA256 == "" || v.SHA256 != sum() {
				return SongMade{}, errors.New("these are the Stems of another song")
			}
			ms, rate, err := file.finish()
			if err != nil {
				return SongMade{}, err
			}
			seconds := float64(v.Frames) / float64(rate)
			if v.Size != got || v.Rate != rate || v.Frames <= 0 || math.Abs(seconds*1000-float64(ms)) > 1 {
				return SongMade{}, errors.New("the file is not what the computer says it is")
			}
			// A song's length in the library is rounded, and a guess for some files; Stems that end long before the song or after it are not its Stems.
			if song.Seconds > 0 && math.Abs(seconds-song.Seconds) > 3+song.Seconds*0.03 {
				return SongMade{}, fmt.Errorf("the Stems have %.0f s, the song %.0f s", seconds, song.Seconds)
			}
			return SongMade{Size: got, Seconds: seconds, Model: cleanModel(v.Model)}, nil
		default:
			return SongMade{}, errors.New("the computer's answer makes no sense")
		}
	}
}
