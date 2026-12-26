package bridge

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func setupFakeEngineProc(t *testing.T, fdTarget string, fdFlags string) (string, func()) {
	t.Helper()
	proc := t.TempDir()
	pidDir := filepath.Join(proc, "4242")
	if err := os.MkdirAll(filepath.Join(pidDir, "fd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pidDir, "fdinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "comm"), []byte("Engine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fdTarget != "" {
		if err := os.Symlink(fdTarget, filepath.Join(pidDir, "fd", "7")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pidDir, "fdinfo", "7"), []byte("pos:\t0\nflags:\t"+fdFlags+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	origProc := engineProcDir
	origMedia := engineMediaDir
	engineProcDir = proc
	enginePIDMu.Lock()
	enginePIDProc = ""
	enginePIDMu.Unlock()
	return pidDir, func() {
		engineProcDir = origProc
		engineMediaDir = origMedia
		enginePIDMu.Lock()
		enginePIDProc = ""
		enginePIDMu.Unlock()
	}
}

func TestIsEngineRecordingDistinguishesWriteFromPlaybackAndMount(t *testing.T) {
	mediaRoot := t.TempDir()
	mountA := filepath.Join(mediaRoot, "RB-USB")
	mountB := filepath.Join(mediaRoot, "OTHER-USB")
	wavA := filepath.Join(mountA, "Engine Library", "Recordings", "Rec-001.WAV")

	// Read-only WAV (track playback on a deck) must NOT report recording.
	pidDir, cleanup := setupFakeEngineProc(t, wavA, "0100000") // O_RDONLY | O_LARGEFILE
	defer cleanup()
	engineMediaDir = mediaRoot + "/"

	if IsEngineRecording(mountA) {
		t.Fatal("O_RDONLY .wav fd must not report IsEngineRecording")
	}
	if IsAnyEngineRecording() {
		t.Fatal("O_RDONLY .wav fd must not report IsAnyEngineRecording")
	}

	// Writable WAV (O_WRONLY = 1) must report recording on mountA only, not mountB.
	if err := os.WriteFile(filepath.Join(pidDir, "fdinfo", "7"), []byte("pos:\t4096\nflags:\t0100001\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsEngineRecording(mountA) {
		t.Fatal("O_WRONLY .wav fd must report IsEngineRecording on target mount")
	}
	if IsEngineRecording(mountB) {
		t.Fatal("recording on mountA must not report IsEngineRecording on mountB")
	}
	if !IsAnyEngineRecording() {
		t.Fatal("O_WRONLY .wav fd under mediaRoot must report IsAnyEngineRecording")
	}

	// Non-WAV writable file (e.g. m.db) must not falsely trigger recording.
	_ = os.Remove(filepath.Join(pidDir, "fd", "7"))
	if err := os.Symlink(filepath.Join(mountA, "Engine Library", "Database2", "m.db"), filepath.Join(pidDir, "fd", "7")); err != nil {
		t.Fatal(err)
	}
	if IsEngineRecording(mountA) {
		t.Fatal("writable m.db fd must not report IsEngineRecording")
	}
}

func TestPacerPacesGentlyWhileRecordingWithoutHaltingForever(t *testing.T) {
	mediaRoot := t.TempDir()
	mountA := filepath.Join(mediaRoot, "RB-USB")
	mountB := filepath.Join(mediaRoot, "OTHER-USB")
	wavA := filepath.Join(mountA, "Engine Library", "Recordings", "set.wav")

	pidDir, cleanup := setupFakeEngineProc(t, wavA, "0100002") // O_RDWR
	defer cleanup()
	engineMediaDir = mediaRoot + "/"

	origRecGap := recordingReadGap
	origPlayGap := playingReadGap
	recordingReadGap = 30 * time.Millisecond
	playingReadGap = 5 * time.Millisecond
	defer func() {
		recordingReadGap = origRecGap
		playingReadGap = origPlayGap
	}()

	// Pacer on unrelated mountB is neither busy nor paced.
	pB := newPacer(context.Background(), mountB)
	pB.active = func() bool { return false }
	pB.loading = func() bool { return false }
	if pB.isBusy() || pB.isRecording() {
		t.Fatal("pacer for mountB must not report busy/recording when recording on mountA")
	}
	if err := pB.afterStat(false, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if pB.pauses != 0 {
		t.Fatalf("mountB should not pause while recording on mountA, got %d pauses", pB.pauses)
	}

	// Pacer on mountA must NOT halt indefinitely in waitNotLoading() (multi-hour recording must
	// still let newly inserted sticks finish playlist import), and flushWindow shrinks to 1 MiB.
	pA := newPacer(context.Background(), mountA)
	pA.active = func() bool { return false }
	pA.loading = func() bool { return false }
	if pA.isLoading() {
		t.Fatal("recording must not set isLoading() or block waitNotLoading() indefinitely")
	}
	if err := pA.waitNotLoading(); err != nil {
		t.Fatalf("waitNotLoading must return immediately while recording: %v", err)
	}
	if !pA.isRecording() || !pA.isBusy() {
		t.Fatal("pacer for mountA must report recording and busy while recording on mountA")
	}
	if got := flushWindow(); got != playingFlushBytes {
		t.Fatalf("flushWindow during recording = %d, want playingFlushBytes (%d)", got, playingFlushBytes)
	}

	// Gentle pacing: stick I/O pauses for at least max(2*took, recordingReadGap) and returns cleanly.
	_, paced := pA.readOptions()
	if !paced {
		t.Fatal("readOptions must mark paced while recording even with decks paused")
	}
	start := time.Now()
	if err := pA.chunkPause(64<<10, 20*time.Millisecond); err != nil {
		t.Fatalf("chunkPause failed: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed < 35*time.Millisecond {
		t.Fatalf("expected gentle recording pause >= ~40ms (2*20ms), got %v", elapsed)
	}
	if pA.pauses != 1 || pA.idle < 40*time.Millisecond {
		t.Fatalf("expected 1 pause with idle >= 40ms, got pauses=%d idle=%v", pA.pauses, pA.idle)
	}

	// Once recording stops, mountA returns to unpaced idle speed and full flushWindow.
	if err := os.Remove(filepath.Join(pidDir, "fd", "7")); err != nil {
		t.Fatal(err)
	}
	if pA.isRecording() || pA.isBusy() {
		t.Fatal("pacer must clear recording/busy once recording fd closes")
	}
	if err := pA.afterStat(false, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if pA.pauses != 1 {
		t.Fatalf("expected no additional pauses after recording stopped, got %d", pA.pauses)
	}
}

func TestCueWatcherDefersWriteBackWhileRecording(t *testing.T) {
	mediaRoot := t.TempDir()
	mountA := filepath.Join(mediaRoot, "RB-USB")
	if err := os.MkdirAll(filepath.Join(mountA, "Engine Library", "Database2"), 0o755); err != nil {
		t.Fatal(err)
	}
	wavA := filepath.Join(mountA, "Engine Library", "Recordings", "set.wav")

	pidDir, cleanup := setupFakeEngineProc(t, wavA, "0100001") // O_WRONLY
	defer cleanup()
	engineMediaDir = mediaRoot + "/"

	var passCalls atomic.Int32
	w := &CueWatcher{
		poll:   10 * time.Millisecond,
		quiet:  10 * time.Millisecond,
		retry:  15 * time.Millisecond,
		sticks: map[string]*cueStick{},
		pass: func(ctx context.Context, mount string, opts WriteBackOptions) (WriteBackResult, error) {
			passCalls.Add(1)
			return WriteBackResult{}, nil
		},
	}
	st := &cueStick{}
	w.sticks[mountA] = st

	// Pass 1 while recording: must skip write-back and schedule a retry.
	done1 := make(chan struct{})
	st.running = done1
	w.run(context.Background(), mountA, st, done1)
	if got := passCalls.Load(); got != 0 {
		t.Fatalf("expected 0 cue write-back passes while recording, got %d", got)
	}
	if st.due.IsZero() {
		t.Fatal("expected deferred cue write-back to schedule a retry")
	}

	// Stop recording (remove WAV fd) -> next pass executes normally.
	if err := os.Remove(filepath.Join(pidDir, "fd", "7")); err != nil {
		t.Fatal(err)
	}
	done2 := make(chan struct{})
	st.running = done2
	st.due = time.Time{}
	w.run(context.Background(), mountA, st, done2)
	if got := passCalls.Load(); got != 1 {
		t.Fatalf("expected 1 cue write-back pass after recording stopped, got %d", got)
	}
}
