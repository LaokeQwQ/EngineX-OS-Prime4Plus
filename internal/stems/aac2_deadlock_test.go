package stems

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestAAC2DeadlockWhenInFlightFullAndHoldReleasesBeforeNoPCM reproduces the
// real-deck deadlock with MLX threaded AAC encoding:
//  1. Engine feeds maxInFlight of audio fast while pipeline.hold is true (getting
//     returnFrames=0 for every block), so uploader.pump blocks in pipeline.waitRoom.
//  2. The renderer blasts 3s of PCM before its encoder thread flushes the AAC
//     packets for [0, 2s), then flushes the AAC packets and immediately sends pcm=0.
//  3. The real Engine hook (stems_encode.h) ONLY sends "V" once Engine receives
//     its first non-zero stem frames and calls avcodec_send_frame().
//
// Before the fix, pipeline.Write blocks in waitVerified(aacWindowWait) while
// uploader.pump sleeps in waitRoom(), timing out with errAACNotVerified, closing
// the LAN connection, and triggering local on-deck fallback.
func TestAAC2DeadlockWhenInFlightFullAndHoldReleasesBeforeNoPCM(t *testing.T) {
	oldMaxInFlight := maxInFlight
	oldWindowWait := aacWindowWait
	oldHookAddr := hookAddr
	oldFallback := Fallback
	maxInFlight = 4.0 // 4s window so test stays fast while exercising waitRoom()
	aacWindowWait = 1200 * time.Millisecond
	t.Cleanup(func() {
		maxInFlight = oldMaxInFlight
		aacWindowWait = oldWindowWait
		hookAddr = oldHookAddr
		Fallback = oldFallback
	})

	sockPath := filepath.Join(t.TempDir(), "stems-aac.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sockPath, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hookAddr = func() string { return sockPath }

	var fallbackCalls atomic.Int32
	Fallback = func() { fallbackCalls.Add(1) }

	// Signal from fake Engine to fake hook once Engine actually receives >=1024 non-zero stem frames.
	engineGotFirstStems := make(chan struct{})
	var engineFirstOnce sync.Once

	hookDone := make(chan struct{})
	go func() {
		defer close(hookDone)
		// Real stems_encode.h does NOT accept or verify until Engine calls avcodec_send_frame()!
		select {
		case <-engineGotFirstStems:
		case <-time.After(5 * time.Second):
			return
		}
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1<<17)
		sawS, sawW, lastEnd := false, false, int64(-1024)
		for {
			_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, err := c.Read(b)
			if err != nil || n == 0 {
				return
			}
			switch b[0] {
			case 'S':
				sawS = true
			case 'W':
				if b[1] == 1 {
					sawW = true
				}
			case 'P':
				if n >= 24 {
					pts := int64(binary.LittleEndian.Uint64(b[8:16]))
					dur := int64(binary.LittleEndian.Uint64(b[16:24]))
					lastEnd = pts + dur
				}
			}
			if sawS && sawW && lastEnd >= 2*44100-3*1024 {
				_, _ = c.Write([]byte("V"))
				// Drain remaining messages until closed.
				for {
					_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
					if _, err := c.Read(b); err != nil {
						return
					}
				}
			}
		}
	}()

	const (
		rate        = 44100
		blockSize   = 1024
		totalBlocks = 400 // ~9.3s (> maxInFlight=4.0s + 3.0s PCM, so p.done is still false when pcm=0 arrives)
		pcmBlocks   = 130 // ~3.02s PCM before pcm=0
	)

	var serverClosedEarly atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/engine" {
			http.NotFound(w, r)
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			http.Error(w, "no full duplex", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Stems-Protocol", Protocol)
		w.Header().Set(FramingHeader, "2")
		w.Header().Set(EncodeHeader, EncodeAAC2)
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()

		fw := frameWriter{&flushWriter{w: w}}
		pw := newPackWriter(fw)
		pw.aac = func(m []byte) error { return fw.frame('A', m) }
		pw.allowNoPCM = true

		// Read Engine upload in background and signal exact block milestones.
		var upMu sync.Mutex
		upCond := sync.NewCond(&upMu)
		seenBlocks := 0
		uploadDone := false
		initGot := make(chan struct{})
		go func() {
			defer func() {
				upMu.Lock()
				uploadDone = true
				upCond.Broadcast()
				upMu.Unlock()
			}()
			pr, pwPipe := io.Pipe()
			go func() {
				u := newUnpackWriter(pwPipe)
				_, _ = io.Copy(u, r.Body)
				pwPipe.Close()
			}()
			br := bufio.NewReader(pr)
			readHdr := func() (map[string]string, error) {
				f := map[string]string{}
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return nil, err
					}
					line = strings.TrimRight(line, "\r\n")
					if line == "" {
						if len(f) == 0 {
							continue
						}
						return f, nil
					}
					k, v, _ := strings.Cut(line, "=")
					f[k] = v
				}
			}
			if _, err := readHdr(); err != nil {
				return
			}
			close(initGot)
			buf := make([]byte, blockSize*2*4)
			for {
				f, err := readHdr()
				if err != nil {
					return
				}
				if f["action"] == "done" {
					return
				}
				n, _ := strconv.Atoi(f["numSamples"])
				if _, err := io.ReadFull(br, buf[:n*2*4]); err != nil {
					return
				}
				upMu.Lock()
				seenBlocks++
				upCond.Broadcast()
				upMu.Unlock()
			}
		}()
		waitSeen := func(want int) bool {
			stop := context.AfterFunc(r.Context(), func() {
				upMu.Lock()
				upCond.Broadcast()
				upMu.Unlock()
			})
			defer stop()
			upMu.Lock()
			defer upMu.Unlock()
			for seenBlocks < want && !uploadDone && r.Context().Err() == nil {
				upCond.Wait()
			}
			return seenBlocks >= want
		}

		_, _ = pw.Write([]byte("session=FFFFFFFFFFFFFFFF\n\n"))
		select {
		case <-initGot:
		case <-r.Context().Done():
			return
		}
		_, _ = pw.Write([]byte("preparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n"))
		_, _ = pw.Write(record(aacSession(rate)))

		// Wait until Engine has filled maxInFlight (173 blocks = 4.0s) and uploader.pump parks in waitRoom().
		if !waitSeen(173) {
			serverClosedEarly.Store(true)
			return
		}

		// Build one active 1024-frame 8-plane float32 chunk (440 Hz tone, loud on all planes).
		plane := make([]float32, 8*blockSize)
		for ch := 0; ch < 8; ch++ {
			for i := 0; i < blockSize; i++ {
				plane[ch*blockSize+i] = 0.25 * float32(math.Sin(2*math.Pi*440*float64(i)/rate))
			}
		}
		planeBytes := f32s(plane)

		// Phase 1: blast ALL 3.0s (pcmBlocks) of PCM BEFORE AAC packets arrive (simulating
		// MLX threaded encoder lagging behind main thread write_reply_bytes).
		for i := 0; i < pcmBlocks; i++ {
			if _, err := pw.Write([]byte("returnFrames=1024\n\n")); err != nil {
				serverClosedEarly.Store(true)
				return
			}
			if _, err := pw.Write(planeBytes); err != nil {
				serverClosedEarly.Store(true)
				return
			}
		}
		// Wait deterministically until uploader.pump consumes all 130 blocks of inFlight headroom
		// while p.hold is STILL true and re-parks in waitRoom() at maxInFlight (seen == 173+130)!
		if !waitSeen(173 + pcmBlocks) {
			serverClosedEarly.Store(true)
			return
		}
		time.Sleep(30 * time.Millisecond)

		// Phase 2: encoder thread flushes AAC packets (jobs.join()), then main thread
		// immediately switches to pcm=0 (only answering blocks already uploaded, like real worker.py)!
		pts := int64(-blockSize)
		for i := 0; i < pcmBlocks; i++ {
			if _, err := pw.Write(record(aacPacket(pts, blockSize, 64))); err != nil {
				serverClosedEarly.Store(true)
				return
			}
			pts += blockSize
		}
		for i := pcmBlocks; i < totalBlocks; i++ {
			if !waitSeen(i + 1) {
				serverClosedEarly.Store(true)
				return
			}
			if _, err := pw.Write(record(aacPacket(pts, blockSize, 64))); err != nil {
				serverClosedEarly.Store(true)
				return
			}
			pts += blockSize
			if _, err := pw.Write([]byte("returnFrames=1024\npcm=0\n\n")); err != nil {
				serverClosedEarly.Store(true)
				return
			}
		}
		for {
			upMu.Lock()
			done := uploadDone
			upMu.Unlock()
			if done || r.Context().Err() != nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		_, _ = pw.Write(record(aacEnd(uint64(totalBlocks * blockSize))))
		_, _ = pw.Write([]byte("returnFrames=0\n\n"))
		_ = fw.frame('E', []byte("ok"))
	}))
	defer srv.Close()

	// Synchronous lock-step fake Engine matching RenderStemsJob stdin/stdout protocol.
	engToProcR, engToProcW := io.Pipe()
	procToEngR, procToEngW := io.Pipe()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	proxyDone := make(chan error, 1)
	go func() {
		err := ProxyAAC2(ctx, srv.URL, secret, engToProcR, procToEngW)
		procToEngW.Close()
		proxyDone <- err
	}()

	// Fake Engine goroutine: send init, read greeting, send 1 block -> read 1 reply, then done -> drain.
	engErr := make(chan error, 1)
	go func() {
		defer engToProcW.Close()
		br := bufio.NewReader(procToEngR)
		readHdr := func() (map[string]string, error) {
			f := map[string]string{}
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return nil, err
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if len(f) == 0 {
						continue
					}
					return f, nil
				}
				k, v, _ := strings.Cut(line, "=")
				f[k] = v
			}
		}
		// Read session= greeting, send init, read preparing=ready + numReturnChannels=8.
		if _, err := readHdr(); err != nil {
			engErr <- fmt.Errorf("read session: %w", err)
			return
		}
		if _, err := fmt.Fprintf(engToProcW, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate, blockSize); err != nil {
			engErr <- err
			return
		}
		for {
			f, err := readHdr()
			if err != nil {
				engErr <- fmt.Errorf("read ready: %w", err)
				return
			}
			if f["numReturnChannels"] == "8" {
				break
			}
		}

		// Build one stereo float32 input block (440 Hz tone).
		inBlk := make([]float32, 2*blockSize)
		for i := range inBlk {
			inBlk[i] = 0.5 * float32(math.Sin(2*math.Pi*440*float64(i%blockSize)/rate))
		}
		inBytes := f32s(inBlk)
		discard := make([]byte, blockSize*8*4)
		gotFrames := int64(0)

		for i := 0; i < totalBlocks; i++ {
			if _, err := fmt.Fprintf(engToProcW, "action=block\nnumSamples=%d\n\n", blockSize); err != nil {
				engErr <- err
				return
			}
			if _, err := engToProcW.Write(inBytes); err != nil {
				engErr <- err
				return
			}
			f, err := readHdr()
			if err != nil {
				engErr <- fmt.Errorf("block %d reply: %w", i, err)
				return
			}
			n, _ := strconv.Atoi(f["returnFrames"])
			if n > 0 {
				if _, err := io.ReadFull(br, discard[:n*8*4]); err != nil {
					engErr <- err
					return
				}
				gotFrames += int64(n)
				if gotFrames >= blockSize {
					engineFirstOnce.Do(func() { close(engineGotFirstStems) })
				}
			}
		}
		if _, err := engToProcW.Write([]byte("action=done\n\n")); err != nil {
			engErr <- err
			return
		}
		for {
			f, err := readHdr()
			if err != nil {
				engErr <- fmt.Errorf("drain reply: %w", err)
				return
			}
			n, _ := strconv.Atoi(f["returnFrames"])
			if n == 0 {
				break
			}
			if _, err := io.ReadFull(br, discard[:n*8*4]); err != nil {
				engErr <- err
				return
			}
			gotFrames += int64(n)
			if gotFrames >= blockSize {
				engineFirstOnce.Do(func() { close(engineGotFirstStems) })
			}
		}
		if gotFrames != totalBlocks*blockSize {
			engErr <- fmt.Errorf("got %d frames, want %d", gotFrames, totalBlocks*blockSize)
			return
		}
		engErr <- nil
	}()

	if err := <-proxyDone; err != nil {
		t.Fatalf("ProxyAAC2 failed: %v", err)
	}
	if err := <-engErr; err != nil {
		t.Fatalf("Engine side failed: %v", err)
	}
	<-hookDone
	if fallbackCalls.Load() != 0 {
		t.Fatalf("local Fallback ran %d times; want 0 (LAN aac2 deadlocked and fell back to local!)", fallbackCalls.Load())
	}
	if serverClosedEarly.Load() {
		t.Fatal("deck closed LAN renderer connection early")
	}
}

// TestAAC2HookRejectionResumesOnLANInsteadOfLocalFallback verifies that when the
// hook rejects the check window ("F...") on an aac2 session, ProxyAAC2 does NOT
// degrade to on-deck local HPSS: it resumes on the same LAN renderer with plain
// packed PCM (no X-Stems-Encode) and completes every frame with neural stems.
func TestAAC2HookRejectionResumesOnLANInsteadOfLocalFallback(t *testing.T) {
	oldMaxInFlight := maxInFlight
	oldWindowWait := aacWindowWait
	oldHookAddr := hookAddr
	oldFallback := Fallback
	maxInFlight = 4.0
	aacWindowWait = 2 * time.Second
	t.Cleanup(func() {
		maxInFlight = oldMaxInFlight
		aacWindowWait = oldWindowWait
		hookAddr = oldHookAddr
		Fallback = oldFallback
	})

	sockPath := filepath.Join(t.TempDir(), "stems-aac-reject.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sockPath, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hookAddr = func() string { return sockPath }

	var fallbackCalls atomic.Int32
	Fallback = func() { fallbackCalls.Add(1) }

	go func() {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1<<17)
		for {
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, err := c.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				_, _ = c.Write([]byte("Fcheck window too quiet"))
				return
			}
		}
	}()

	const (
		rate        = 44100
		blockSize   = 1024
		totalBlocks = 180 // ~4.18s
		pcmBlocks   = 130 // ~3.02s
	)

	var reqCount atomic.Int32
	var gotEncodes []string
	var gotHeaders []http.Header
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/engine" {
			http.NotFound(w, r)
			return
		}
		attempt := reqCount.Add(1)
		enc := r.Header.Get(EncodeHeader)
		mu.Lock()
		gotEncodes = append(gotEncodes, enc)
		gotHeaders = append(gotHeaders, r.Header.Clone())
		mu.Unlock()

		// Simulate single-slot enginex-stemsd briefly returning 503 while tearing down attempt 1.
		if attempt == 2 {
			http.Error(w, "renderer busy", http.StatusServiceUnavailable)
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			http.Error(w, "no full duplex", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Stems-Protocol", Protocol)
		w.Header().Set(FramingHeader, "2")
		if enc == EncodeAAC2 {
			w.Header().Set(EncodeHeader, EncodeAAC2)
		}
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()

		fw := frameWriter{&flushWriter{w: w}}
		pw := newPackWriter(fw)
		if enc == EncodeAAC2 {
			pw.aac = func(m []byte) error { return fw.frame('A', m) }
			pw.allowNoPCM = true
		}

		// Read unpacked upload frames and mirror back vocals=0.25*in, bass=0, drums=0, melody=0.75*in.
		pr, pwPipe := io.Pipe()
		go func() {
			u := newUnpackWriter(pwPipe)
			_, _ = io.Copy(u, r.Body)
			pwPipe.Close()
		}()
		br := bufio.NewReader(pr)
		readHdr := func() (map[string]string, error) {
			f := map[string]string{}
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return nil, err
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if len(f) == 0 {
						continue
					}
					return f, nil
				}
				k, v, _ := strings.Cut(line, "=")
				f[k] = v
			}
		}
		if _, err := readHdr(); err != nil {
			return
		}
		_, _ = pw.Write([]byte("session=FFFFFFFFFFFFFFFF\n\npreparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n"))
		if enc == EncodeAAC2 {
			_, _ = pw.Write(record(aacSession(rate)))
		}
		inBuf := make([]byte, blockSize*2*4)
		pts := int64(-blockSize)
		sent := 0
		for {
			f, err := readHdr()
			if err != nil {
				return
			}
			if f["action"] == "done" {
				break
			}
			n, _ := strconv.Atoi(f["numSamples"])
			if _, err := io.ReadFull(br, inBuf[:n*2*4]); err != nil {
				return
			}
			if enc == EncodeAAC2 && sent >= pcmBlocks {
				if _, err := pw.Write(record(aacPacket(pts, int64(n), 64))); err != nil {
					return
				}
				pts += int64(n)
				if _, err := pw.Write([]byte(fmt.Sprintf("returnFrames=%d\npcm=0\n\n", n))); err != nil {
					return
				}
				sent++
				continue
			}
			// Build 8-plane float32 stems: vocals=0.5*in, bass=0, drums=0, melody=0.5*in.
			outStems := make([]float32, 8*n)
			for ch := 0; ch < 2; ch++ {
				for j := 0; j < n; j++ {
					v := math.Float32frombits(binary.LittleEndian.Uint32(inBuf[(ch*n+j)*4:]))
					outStems[ch*n+j] = 0.5 * v     // vocals
					outStems[(6+ch)*n+j] = 0.5 * v // melody
				}
			}
			if _, err := pw.Write([]byte(fmt.Sprintf("returnFrames=%d\n\n", n))); err != nil {
				return
			}
			if _, err := pw.Write(f32s(outStems)); err != nil {
				return
			}
			if enc == EncodeAAC2 {
				if _, err := pw.Write(record(aacPacket(pts, int64(n), 64))); err != nil {
					return
				}
				pts += int64(n)
			}
			sent++
		}
		if enc == EncodeAAC2 {
			_, _ = pw.Write(record(aacEnd(uint64(sent * blockSize))))
		}
		_, _ = pw.Write([]byte("returnFrames=0\n\n"))
		_ = fw.frame('E', []byte("ok"))
	}))
	defer srv.Close()

	// Build a complete Engine session buffer.
	var engIn bytes.Buffer
	fmt.Fprintf(&engIn, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate, blockSize)
	inBlk := make([]float32, 2*blockSize)
	for i := 0; i < blockSize; i++ {
		v := 0.4 * float32(math.Sin(2*math.Pi*440*float64(i)/rate))
		inBlk[i] = v
		inBlk[blockSize+i] = v
	}
	inBytes := f32s(inBlk)
	for i := 0; i < totalBlocks; i++ {
		fmt.Fprintf(&engIn, "action=block\nnumSamples=%d\n\n", blockSize)
		engIn.Write(inBytes)
	}
	engIn.WriteString("action=done\n\n")

	inR, inW := io.Pipe()
	defer inW.Close()
	var out syncBuffer
	ctx, cancel := context.WithTimeout(WithVersions(context.Background(), "1.2.3", "1.6.0"), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ProxyAAC2(ctx, srv.URL, secret, inR, &out) }()
	go func() {
		_, _ = inW.Write(engIn.Bytes())
	}()

	if err := <-done; err != nil {
		t.Fatalf("ProxyAAC2 failed: %v", err)
	}
	if fallbackCalls.Load() != 0 {
		t.Fatalf("local Fallback ran %d times; want 0 (should resume on LAN without aac2!)", fallbackCalls.Load())
	}
	mu.Lock()
	encodes := append([]string(nil), gotEncodes...)
	headers := append([]http.Header(nil), gotHeaders...)
	mu.Unlock()
	if len(encodes) < 3 || encodes[0] != EncodeAAC2 || encodes[len(encodes)-1] != "" {
		t.Fatalf("unexpected LAN encode attempts: %v (want aac2 -> retry without aac2)", encodes)
	}
	// A resumed request must negotiate exactly what the first one did (4-stem packing, host/protocol versions);
	// only X-Stems-Encode may differ, or the pipeline's packedStems expectations desync (#440 overlap).
	for k := 1; k < len(headers); k++ {
		for _, h := range []string{"Authorization", "Content-Type", "X-Stems-Protocol", FramingHeader, PackedStemsHeader, HostVersionHeader, ProtocolVersionHeader} {
			if headers[k].Get(h) != headers[0].Get(h) || headers[0].Get(h) == "" {
				t.Fatalf("attempt %d header %s = %q, first attempt %q", k, h, headers[k].Get(h), headers[0].Get(h))
			}
		}
	}
	got := out.Bytes()
	var seen Session
	seen.FeedIn(engIn.Bytes())
	seen.FeedOut(got)
	if err := seen.Complete(); err != nil {
		t.Fatalf("Engine session incomplete: %v", err)
	}
	head := strings.Index(string(got), "numReturnChannels=8\n\n")
	if head < 0 {
		t.Fatalf("missing numReturnChannels=8")
	}
	streams, _, last := engineReplies(t, got[head+len("numReturnChannels=8\n\n"):], 8, blockSize)
	if last != 0 || len(streams[0]) != totalBlocks*blockSize {
		t.Fatalf("Engine got %d of %d frames (last=%d)", len(streams[0]), totalBlocks*blockSize, last)
	}
	// Verify every frame sums back to input AND vocals matches LAN renderer (0.5*in), proving LAN rendered the tail.
	for k := 0; k < totalBlocks*blockSize; k++ {
		want := inBlk[k%blockSize]
		sum := streams[0][k] + streams[2][k] + streams[4][k] + streams[6][k]
		if math.Abs(float64(sum-want)) > 1e-3 {
			t.Fatalf("frame %d L sum=%v want=%v", k, sum, want)
		}
		if math.Abs(float64(streams[0][k]-0.5*want)) > 1e-3 {
			t.Fatalf("frame %d vocals=%v want=%v (tail did not come from LAN renderer!)", k, streams[0][k], 0.5*want)
		}
	}
}

// TestAACActiveWindowRejectsHighFreqNullMatchingHookLowPass verifies that a bright
// fs/8 (5512.5 Hz) tone whose 8-tap moving average is zero is NOT selected by active().
func TestAACActiveWindowRejectsHighFreqNullMatchingHookLowPass(t *testing.T) {
	const rate = 44100
	n := 2 * rate
	planes := make([][]byte, 8)
	for c := range planes {
		b := make([]byte, n*4)
		// Exact fs/8 = 5512.5 Hz sine: unfiltered power = 0.08 >> 2e-5, 8-tap LPF power == 0!
		for i := 0; i < n; i++ {
			v := float32(0.4 * math.Sin(2*math.Pi*float64(i)/8.0))
			binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
		}
		planes[c] = b
	}
	if active(planes, 0, n) {
		t.Fatal("active() accepted an fs/8 tone whose 8-tap low-pass power is zero (stems_encode.h se_check rejects it)")
	}
}

// TestAAC2ResumeFallsBackLocallyWhenLANRendererActuallyDies proves that if the LAN
// renderer genuinely stops answering (e.g. stays 503 / dead) when aac2 tries to
// resume without aac2, ProxyAAC2 still falls back cleanly to local on-deck separation
// (#197 round 4) with zero lost frames.
func TestAAC2ResumeFallsBackLocallyWhenLANRendererActuallyDies(t *testing.T) {
	oldMaxInFlight := maxInFlight
	oldWindowWait := aacWindowWait
	oldHookAddr := hookAddr
	oldFallback := Fallback
	oldBusyWait := lanResumeBusyWait
	oldBusyPoll := lanResumeBusyPoll
	maxInFlight = 4.0
	aacWindowWait = 2 * time.Second
	lanResumeBusyWait = 200 * time.Millisecond
	lanResumeBusyPoll = 30 * time.Millisecond
	t.Cleanup(func() {
		maxInFlight = oldMaxInFlight
		aacWindowWait = oldWindowWait
		hookAddr = oldHookAddr
		Fallback = oldFallback
		lanResumeBusyWait = oldBusyWait
		lanResumeBusyPoll = oldBusyPoll
	})

	sockPath := filepath.Join(t.TempDir(), "stems-aac-dead.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sockPath, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hookAddr = func() string { return sockPath }

	var fallbackCalls atomic.Int32
	Fallback = func() { fallbackCalls.Add(1) }

	go func() {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1<<17)
		for {
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, err := c.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				_, _ = c.Write([]byte("Fcheck window too quiet"))
				return
			}
		}
	}()

	const (
		rate        = 44100
		blockSize   = 1024
		totalBlocks = 160
		pcmBlocks   = 130
	)
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqCount.Add(1) > 1 {
			http.Error(w, "renderer offline", http.StatusServiceUnavailable)
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			http.Error(w, "no full duplex", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Stems-Protocol", Protocol)
		w.Header().Set(FramingHeader, "2")
		w.Header().Set(EncodeHeader, EncodeAAC2)
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()

		fw := frameWriter{&flushWriter{w: w}}
		pw := newPackWriter(fw)
		pw.aac = func(m []byte) error { return fw.frame('A', m) }
		pw.allowNoPCM = true

		pr, pwPipe := io.Pipe()
		go func() {
			u := newUnpackWriter(pwPipe)
			_, _ = io.Copy(u, r.Body)
			pwPipe.Close()
		}()
		br := bufio.NewReader(pr)
		readHdr := func() (map[string]string, error) {
			f := map[string]string{}
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return nil, err
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if len(f) == 0 {
						continue
					}
					return f, nil
				}
				k, v, _ := strings.Cut(line, "=")
				f[k] = v
			}
		}
		if _, err := readHdr(); err != nil {
			return
		}
		_, _ = pw.Write([]byte("session=FFFFFFFFFFFFFFFF\n\npreparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n"))
		_, _ = pw.Write(record(aacSession(rate)))
		inBuf := make([]byte, blockSize*2*4)
		pts := int64(-blockSize)
		for sent := 0; ; sent++ {
			f, err := readHdr()
			if err != nil || f["action"] == "done" {
				return
			}
			n, _ := strconv.Atoi(f["numSamples"])
			if _, err := io.ReadFull(br, inBuf[:n*2*4]); err != nil {
				return
			}
			if sent >= pcmBlocks {
				_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
				_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\npcm=0\n\n", n)))
				return
			}
			outStems := make([]float32, 8*n)
			for ch := 0; ch < 2; ch++ {
				for j := 0; j < n; j++ {
					v := math.Float32frombits(binary.LittleEndian.Uint32(inBuf[(ch*n+j)*4:]))
					outStems[ch*n+j] = 0.5 * v
					outStems[(6+ch)*n+j] = 0.5 * v
				}
			}
			_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\n\n", n)))
			_, _ = pw.Write(f32s(outStems))
			_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
			pts += int64(n)
		}
	}))
	defer srv.Close()

	var engIn bytes.Buffer
	fmt.Fprintf(&engIn, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate, blockSize)
	inBlk := make([]float32, 2*blockSize)
	for i := 0; i < blockSize; i++ {
		v := 0.4 * float32(math.Sin(2*math.Pi*440*float64(i)/rate))
		inBlk[i], inBlk[blockSize+i] = v, v
	}
	inBytes := f32s(inBlk)
	for i := 0; i < totalBlocks; i++ {
		fmt.Fprintf(&engIn, "action=block\nnumSamples=%d\n\n", blockSize)
		engIn.Write(inBytes)
	}
	engIn.WriteString("action=done\n\n")

	inR, inW := io.Pipe()
	defer inW.Close()
	var out syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ProxyAAC2(ctx, srv.URL, secret, inR, &out) }()
	go func() { _, _ = inW.Write(engIn.Bytes()) }()

	if err := <-done; err != nil {
		t.Fatalf("ProxyAAC2 should have succeeded via local fallback when LAN died: %v", err)
	}
	if fallbackCalls.Load() != 1 {
		t.Fatalf("local Fallback ran %d times; want 1 when LAN resume genuinely failed", fallbackCalls.Load())
	}
	var seen Session
	seen.FeedIn(engIn.Bytes())
	seen.FeedOut(out.Bytes())
	if err := seen.Complete(); err != nil {
		t.Fatalf("Engine session incomplete after local fallback: %v", err)
	}
}

// TestAAC2ResumeSilentAcceptFallsBackWithinResumeHeaderTimeout: a resume attempt the renderer accepts but never
// answers must fall back locally after lanResumeHeaderTimeout, not after the 30 s startupTimeout.
func TestAAC2ResumeSilentAcceptFallsBackWithinResumeHeaderTimeout(t *testing.T) {
	oldMaxInFlight := maxInFlight
	oldWindowWait := aacWindowWait
	oldHookAddr := hookAddr
	oldFallback := Fallback
	oldBusyWait := lanResumeBusyWait
	oldBusyPoll := lanResumeBusyPoll
	oldHdr := lanResumeHeaderTimeout
	maxInFlight = 4.0
	aacWindowWait = 2 * time.Second
	lanResumeBusyWait = 200 * time.Millisecond
	lanResumeBusyPoll = 30 * time.Millisecond
	lanResumeHeaderTimeout = 400 * time.Millisecond
	t.Cleanup(func() {
		maxInFlight = oldMaxInFlight
		aacWindowWait = oldWindowWait
		hookAddr = oldHookAddr
		Fallback = oldFallback
		lanResumeBusyWait = oldBusyWait
		lanResumeBusyPoll = oldBusyPoll
		lanResumeHeaderTimeout = oldHdr
	})

	sockPath := filepath.Join(t.TempDir(), "stems-aac-silent.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sockPath, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hookAddr = func() string { return sockPath }

	var fallbackCalls atomic.Int32
	Fallback = func() { fallbackCalls.Add(1) }

	go func() {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1<<17)
		for {
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, err := c.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				_, _ = c.Write([]byte("Fcheck window too quiet"))
				return
			}
		}
	}()

	const (
		rate        = 44100
		blockSize   = 1024
		totalBlocks = 160
		pcmBlocks   = 130
	)
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqCount.Add(1) > 1 {
			// Accepted but silent: no response header ever arrives (a wedged renderer behind an open socket).
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			http.Error(w, "no full duplex", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Stems-Protocol", Protocol)
		w.Header().Set(FramingHeader, "2")
		w.Header().Set(EncodeHeader, EncodeAAC2)
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()

		fw := frameWriter{&flushWriter{w: w}}
		pw := newPackWriter(fw)
		pw.aac = func(m []byte) error { return fw.frame('A', m) }
		pw.allowNoPCM = true

		pr, pwPipe := io.Pipe()
		go func() {
			u := newUnpackWriter(pwPipe)
			_, _ = io.Copy(u, r.Body)
			pwPipe.Close()
		}()
		br := bufio.NewReader(pr)
		readHdr := func() (map[string]string, error) {
			f := map[string]string{}
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return nil, err
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if len(f) == 0 {
						continue
					}
					return f, nil
				}
				k, v, _ := strings.Cut(line, "=")
				f[k] = v
			}
		}
		if _, err := readHdr(); err != nil {
			return
		}
		_, _ = pw.Write([]byte("session=FFFFFFFFFFFFFFFF\n\npreparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n"))
		_, _ = pw.Write(record(aacSession(rate)))
		inBuf := make([]byte, blockSize*2*4)
		pts := int64(-blockSize)
		for sent := 0; ; sent++ {
			f, err := readHdr()
			if err != nil || f["action"] == "done" {
				return
			}
			n, _ := strconv.Atoi(f["numSamples"])
			if _, err := io.ReadFull(br, inBuf[:n*2*4]); err != nil {
				return
			}
			if sent >= pcmBlocks {
				_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
				_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\npcm=0\n\n", n)))
				return
			}
			outStems := make([]float32, 8*n)
			for ch := 0; ch < 2; ch++ {
				for j := 0; j < n; j++ {
					v := math.Float32frombits(binary.LittleEndian.Uint32(inBuf[(ch*n+j)*4:]))
					outStems[ch*n+j] = 0.5 * v
					outStems[(6+ch)*n+j] = 0.5 * v
				}
			}
			_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\n\n", n)))
			_, _ = pw.Write(f32s(outStems))
			_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
			pts += int64(n)
		}
	}))
	defer srv.Close()

	var engIn bytes.Buffer
	fmt.Fprintf(&engIn, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate, blockSize)
	inBlk := make([]float32, 2*blockSize)
	for i := 0; i < blockSize; i++ {
		v := 0.4 * float32(math.Sin(2*math.Pi*440*float64(i)/rate))
		inBlk[i], inBlk[blockSize+i] = v, v
	}
	inBytes := f32s(inBlk)
	for i := 0; i < totalBlocks; i++ {
		fmt.Fprintf(&engIn, "action=block\nnumSamples=%d\n\n", blockSize)
		engIn.Write(inBytes)
	}
	engIn.WriteString("action=done\n\n")

	inR, inW := io.Pipe()
	defer inW.Close()
	var out syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	began := time.Now()
	go func() { done <- ProxyAAC2(ctx, srv.URL, secret, inR, &out) }()
	go func() { _, _ = inW.Write(engIn.Bytes()) }()

	if err := <-done; err != nil {
		t.Fatalf("ProxyAAC2 should have succeeded via local fallback when LAN died: %v", err)
	}
	if d := time.Since(began); d > 8*time.Second {
		t.Fatalf("silent resume took %v to fall back; the resume header timeout must bound it", d)
	}
	if fallbackCalls.Load() != 1 {
		t.Fatalf("local Fallback ran %d times; want 1 when LAN resume genuinely failed", fallbackCalls.Load())
	}
	var seen Session
	seen.FeedIn(engIn.Bytes())
	seen.FeedOut(out.Bytes())
	if err := seen.Complete(); err != nil {
		t.Fatalf("Engine session incomplete after local fallback: %v", err)
	}
}

// TestAAC2ResumeHeaderTimeoutIsOneBudgetAcrossBusyRetries (107 P3): lanResumeHeaderTimeout bounds the whole resume
// phase. The renderer answers 503 for the first second of the resume, then accepts and stays silent; the local
// fallback must start within the 400 ms budget (plus teardown) measured from the first resume request, not after
// 1 s + 400 ms.
func TestAAC2ResumeHeaderTimeoutIsOneBudgetAcrossBusyRetries(t *testing.T) {
	oldMaxInFlight := maxInFlight
	oldWindowWait := aacWindowWait
	oldHookAddr := hookAddr
	oldFallback := Fallback
	oldBusyWait := lanResumeBusyWait
	oldBusyPoll := lanResumeBusyPoll
	oldHdr := lanResumeHeaderTimeout
	maxInFlight = 4.0
	aacWindowWait = 2 * time.Second
	lanResumeBusyWait = 2 * time.Second
	lanResumeBusyPoll = 30 * time.Millisecond
	lanResumeHeaderTimeout = 400 * time.Millisecond
	t.Cleanup(func() {
		maxInFlight = oldMaxInFlight
		aacWindowWait = oldWindowWait
		hookAddr = oldHookAddr
		Fallback = oldFallback
		lanResumeBusyWait = oldBusyWait
		lanResumeBusyPoll = oldBusyPoll
		lanResumeHeaderTimeout = oldHdr
	})

	sockPath := filepath.Join(t.TempDir(), "stems-aac-silent.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sockPath, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hookAddr = func() string { return sockPath }

	var fallbackCalls atomic.Int32
	var firstResume, fallbackAt atomic.Int64
	Fallback = func() { fallbackCalls.Add(1); fallbackAt.Store(time.Now().UnixNano()) }

	go func() {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1<<17)
		for {
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, err := c.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				_, _ = c.Write([]byte("Fcheck window too quiet"))
				return
			}
		}
	}()

	const (
		rate        = 44100
		blockSize   = 1024
		totalBlocks = 160
		pcmBlocks   = 130
	)
	var reqCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqCount.Add(1) > 1 {
			firstResume.CompareAndSwap(0, time.Now().UnixNano())
			if time.Since(time.Unix(0, firstResume.Load())) < time.Second {
				http.Error(w, "busy", http.StatusServiceUnavailable)
				return
			}
			// Accepted but silent: no response header ever arrives (a wedged renderer behind an open socket).
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			http.Error(w, "no full duplex", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Stems-Protocol", Protocol)
		w.Header().Set(FramingHeader, "2")
		w.Header().Set(EncodeHeader, EncodeAAC2)
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()

		fw := frameWriter{&flushWriter{w: w}}
		pw := newPackWriter(fw)
		pw.aac = func(m []byte) error { return fw.frame('A', m) }
		pw.allowNoPCM = true

		pr, pwPipe := io.Pipe()
		go func() {
			u := newUnpackWriter(pwPipe)
			_, _ = io.Copy(u, r.Body)
			pwPipe.Close()
		}()
		br := bufio.NewReader(pr)
		readHdr := func() (map[string]string, error) {
			f := map[string]string{}
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return nil, err
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if len(f) == 0 {
						continue
					}
					return f, nil
				}
				k, v, _ := strings.Cut(line, "=")
				f[k] = v
			}
		}
		if _, err := readHdr(); err != nil {
			return
		}
		_, _ = pw.Write([]byte("session=FFFFFFFFFFFFFFFF\n\npreparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n"))
		_, _ = pw.Write(record(aacSession(rate)))
		inBuf := make([]byte, blockSize*2*4)
		pts := int64(-blockSize)
		for sent := 0; ; sent++ {
			f, err := readHdr()
			if err != nil || f["action"] == "done" {
				return
			}
			n, _ := strconv.Atoi(f["numSamples"])
			if _, err := io.ReadFull(br, inBuf[:n*2*4]); err != nil {
				return
			}
			if sent >= pcmBlocks {
				_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
				_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\npcm=0\n\n", n)))
				return
			}
			outStems := make([]float32, 8*n)
			for ch := 0; ch < 2; ch++ {
				for j := 0; j < n; j++ {
					v := math.Float32frombits(binary.LittleEndian.Uint32(inBuf[(ch*n+j)*4:]))
					outStems[ch*n+j] = 0.5 * v
					outStems[(6+ch)*n+j] = 0.5 * v
				}
			}
			_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\n\n", n)))
			_, _ = pw.Write(f32s(outStems))
			_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
			pts += int64(n)
		}
	}))
	defer srv.Close()

	var engIn bytes.Buffer
	fmt.Fprintf(&engIn, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate, blockSize)
	inBlk := make([]float32, 2*blockSize)
	for i := 0; i < blockSize; i++ {
		v := 0.4 * float32(math.Sin(2*math.Pi*440*float64(i)/rate))
		inBlk[i], inBlk[blockSize+i] = v, v
	}
	inBytes := f32s(inBlk)
	for i := 0; i < totalBlocks; i++ {
		fmt.Fprintf(&engIn, "action=block\nnumSamples=%d\n\n", blockSize)
		engIn.Write(inBytes)
	}
	engIn.WriteString("action=done\n\n")

	inR, inW := io.Pipe()
	defer inW.Close()
	var out syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	began := time.Now()
	go func() { done <- ProxyAAC2(ctx, srv.URL, secret, inR, &out) }()
	go func() { _, _ = inW.Write(engIn.Bytes()) }()

	if err := <-done; err != nil {
		t.Fatalf("ProxyAAC2 should have succeeded via local fallback when LAN died: %v", err)
	}
	if d := time.Since(began); d > 8*time.Second {
		t.Fatalf("silent resume took %v to fall back; the resume header timeout must bound it", d)
	}
	if fallbackCalls.Load() != 1 {
		t.Fatalf("local Fallback ran %d times; want 1 when LAN resume genuinely failed", fallbackCalls.Load())
	}
	if d := time.Duration(fallbackAt.Load() - firstResume.Load()); d > 1200*time.Millisecond {
		t.Fatalf("the resume phase took %v from its first request; one 400 ms budget must bound it across the 503 retries", d)
	}
	var seen Session
	seen.FeedIn(engIn.Bytes())
	seen.FeedOut(out.Bytes())
	if err := seen.Complete(); err != nil {
		t.Fatalf("Engine session incomplete after local fallback: %v", err)
	}
}

// TestAAC2ResumeRejectsPackedStemsMismatch: the first response negotiated all 4 packed stems, so a resume
// response that does not repeat X-Stems-Packed-Stems: 4 would be misread by the pipeline; it must be rejected and
// the session must finish through the local fallback, never on the mismatched stream.
func TestAAC2ResumeRejectsPackedStemsMismatch(t *testing.T) {
	oldMaxInFlight := maxInFlight
	oldWindowWait := aacWindowWait
	oldHookAddr := hookAddr
	oldFallback := Fallback
	oldBusyWait := lanResumeBusyWait
	oldBusyPoll := lanResumeBusyPoll
	oldHdr := lanResumeHeaderTimeout
	maxInFlight = 4.0
	aacWindowWait = 2 * time.Second
	lanResumeBusyWait = 200 * time.Millisecond
	lanResumeBusyPoll = 30 * time.Millisecond
	lanResumeHeaderTimeout = 400 * time.Millisecond
	t.Cleanup(func() {
		maxInFlight = oldMaxInFlight
		aacWindowWait = oldWindowWait
		hookAddr = oldHookAddr
		Fallback = oldFallback
		lanResumeBusyWait = oldBusyWait
		lanResumeBusyPoll = oldBusyPoll
		lanResumeHeaderTimeout = oldHdr
	})

	sockPath := filepath.Join(t.TempDir(), "stems-aac-silent.sock")
	ln, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: sockPath, Net: "unixpacket"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	hookAddr = func() string { return sockPath }

	var fallbackCalls atomic.Int32
	Fallback = func() { fallbackCalls.Add(1) }

	go func() {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		b := make([]byte, 1<<17)
		for {
			_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, err := c.Read(b)
			if err != nil || n == 0 {
				return
			}
			if b[0] == 'W' && b[1] == 1 {
				_, _ = c.Write([]byte("Fcheck window too quiet"))
				return
			}
		}
	}()

	const (
		rate        = 44100
		blockSize   = 1024
		totalBlocks = 160
		pcmBlocks   = 130
	)
	var reqCount, resumeHeaders atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if reqCount.Add(1) > 1 {
			// A resume answer that forgets the packing: valid protocol and framing, no X-Stems-Packed-Stems.
			resumeHeaders.Add(1)
			w.Header().Set("X-Stems-Protocol", Protocol)
			w.Header().Set(FramingHeader, "2")
			w.WriteHeader(200)
			http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			return
		}
		if err := http.NewResponseController(w).EnableFullDuplex(); err != nil {
			http.Error(w, "no full duplex", 500)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Stems-Protocol", Protocol)
		w.Header().Set(FramingHeader, "2")
		w.Header().Set(PackedStemsHeader, "4")
		w.Header().Set(EncodeHeader, EncodeAAC2)
		w.WriteHeader(200)
		http.NewResponseController(w).Flush()

		fw := frameWriter{&flushWriter{w: w}}
		pw := newPackWriter(fw)
		pw.aac = func(m []byte) error { return fw.frame('A', m) }
		pw.allowNoPCM = true
		pw.allStems = true

		pr, pwPipe := io.Pipe()
		go func() {
			u := newUnpackWriter(pwPipe)
			_, _ = io.Copy(u, r.Body)
			pwPipe.Close()
		}()
		br := bufio.NewReader(pr)
		readHdr := func() (map[string]string, error) {
			f := map[string]string{}
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return nil, err
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					if len(f) == 0 {
						continue
					}
					return f, nil
				}
				k, v, _ := strings.Cut(line, "=")
				f[k] = v
			}
		}
		if _, err := readHdr(); err != nil {
			return
		}
		_, _ = pw.Write([]byte("session=FFFFFFFFFFFFFFFF\n\npreparing=ready\n\npreparing=ready\nnumReturnChannels=8\n\n"))
		_, _ = pw.Write(record(aacSession(rate)))
		inBuf := make([]byte, blockSize*2*4)
		pts := int64(-blockSize)
		for sent := 0; ; sent++ {
			f, err := readHdr()
			if err != nil || f["action"] == "done" {
				return
			}
			n, _ := strconv.Atoi(f["numSamples"])
			if _, err := io.ReadFull(br, inBuf[:n*2*4]); err != nil {
				return
			}
			if sent >= pcmBlocks {
				_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
				_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\npcm=0\n\n", n)))
				return
			}
			outStems := make([]float32, 8*n)
			for ch := 0; ch < 2; ch++ {
				for j := 0; j < n; j++ {
					v := math.Float32frombits(binary.LittleEndian.Uint32(inBuf[(ch*n+j)*4:]))
					outStems[ch*n+j] = 0.5 * v
					outStems[(6+ch)*n+j] = 0.5 * v
				}
			}
			_, _ = pw.Write([]byte(fmt.Sprintf("returnFrames=%d\n\n", n)))
			_, _ = pw.Write(f32s(outStems))
			_, _ = pw.Write(record(aacPacket(pts, int64(n), 64)))
			pts += int64(n)
		}
	}))
	defer srv.Close()

	var engIn bytes.Buffer
	fmt.Fprintf(&engIn, "numChannels=2\nsampleRate=%d\nmaxBlockSize=%d\n\n", rate, blockSize)
	inBlk := make([]float32, 2*blockSize)
	for i := 0; i < blockSize; i++ {
		v := 0.4 * float32(math.Sin(2*math.Pi*440*float64(i)/rate))
		inBlk[i], inBlk[blockSize+i] = v, v
	}
	inBytes := f32s(inBlk)
	for i := 0; i < totalBlocks; i++ {
		fmt.Fprintf(&engIn, "action=block\nnumSamples=%d\n\n", blockSize)
		engIn.Write(inBytes)
	}
	engIn.WriteString("action=done\n\n")

	inR, inW := io.Pipe()
	defer inW.Close()
	var out syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	began := time.Now()
	go func() { done <- ProxyAAC2(ctx, srv.URL, secret, inR, &out) }()
	go func() { _, _ = inW.Write(engIn.Bytes()) }()

	if err := <-done; err != nil {
		t.Fatalf("ProxyAAC2 should have succeeded via local fallback when LAN died: %v", err)
	}
	if d := time.Since(began); d > 8*time.Second {
		t.Fatalf("mismatched resume took %v to fall back; it must be rejected at once", d)
	}
	if resumeHeaders.Load() == 0 {
		t.Fatal("the LAN resume was never attempted; the test did not exercise the mismatch check")
	}
	if fallbackCalls.Load() != 1 {
		t.Fatalf("local Fallback ran %d times; want 1 when LAN resume genuinely failed", fallbackCalls.Load())
	}
	var seen Session
	seen.FeedIn(engIn.Bytes())
	seen.FeedOut(out.Bytes())
	if err := seen.Complete(); err != nil {
		t.Fatalf("Engine session incomplete after local fallback: %v", err)
	}
}
