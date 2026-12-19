package bridge

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/engineproc"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
)

// How the job shares the stick with a playing or loading deck (design §1.5, handbook §3.11).
// The decks' I/O schedulers do not honour the job's idle class:
//   - While any deck is loading a track (/Track/SongLoading or Engine copying into
//     /data/inMusicTempFiles/), the job blocks and performs zero stick I/O, even on a paused deck.
//   - While a deck plays, cue-previews, scratches or moves its platter (the deck-activity file),
//     reads take at most playingReadChunk, and each that went to the stick (slower than fromCache)
//     is followed by a pause as long as it took, at least playingReadGap: the stick is free half
//     the time. A stat or write that missed the cache pauses alike.
//   - While Engine is recording a WAV onto the stick, the job does NOT halt indefinitely (a set
//     lasts hours, and waiting for recording to finish would leave a newly inserted stick without
//     its lists). Instead it paces more gently (at least recordingReadGap and twice the stick I/O
//     duration) and drops flushWindow to playingFlushBytes so initial import still finishes while
//     leaving the USB bus predominantly free for recording and track loads.
//   - No deck loading, playing, or recording: full speed, still checking before every chunk so a
//     mid-track load, play, or record edge takes effect immediately.
//   - Writes follow the same rules (the next library, the snapshot): none while a deck loads,
//     small paced batches while one plays or records. The job never waits for the decks to be idle.
var (
	playingReadChunk = 64 << 10
	playingReadGap   = 20 * time.Millisecond
	recordingReadGap = 50 * time.Millisecond
	fromCache        = 2 * time.Millisecond // a USB 2.0 read takes 10-15 ms; a page-cache copy well under 1 ms
	loadingPollGap   = 50 * time.Millisecond

	engineProcDir   = "/proc"
	engineCopiesDir = "/data/inMusicTempFiles/"
	engineMediaDir  = "/media/"
	enginePIDMu     sync.Mutex
	enginePIDProc   string
	enginePIDAt     time.Time
	enginePIDs      []string
)

// What the job writes to the stick between two syncs: 16 MiB while no deck plays (a library of a
// few MiB has no sync barrier in its middle), 1 MiB while one plays, each sync followed by a pause
// as long as it took.
var (
	idleFlushBytes    = int64(16 << 20)
	playingFlushBytes = int64(1 << 20)
)

// flushWindow is how much the job writes to the stick between two syncs just now.
func flushWindow() int64 {
	if IsDeckActive() || IsAnyEngineRecording() {
		return playingFlushBytes
	}
	return idleFlushBytes
}

func init() { enginedb.MirrorFlushLimit = flushWindow }

// isEngineProcDir reports whether the /proc/<pid> directory belongs to Engine.
// Engine 5.3.0+/5.4.0 renames its main thread to EMain so /proc/<pid>/comm reads "EMain",
// while cmdline argv[0] remains /usr/Engine/Engine (or follows a qemu-* wrapper under binfmt).
func isEngineProcDir(dir string) bool {
	if cmd, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil && len(cmd) > 0 {
		args := strings.Split(string(cmd), "\x00")
		arg0 := args[0]
		if strings.HasPrefix(filepath.Base(arg0), "qemu-") {
			arg0 = ""
			for i := 1; i < len(args); i++ {
				if args[i] == "" {
					continue
				}
				if strings.HasPrefix(args[i], "-") {
					if i+1 < len(args) && filepath.Base(args[i+1]) != "Engine" && !strings.HasPrefix(args[i+1], "-") {
						i++
					}
					continue
				}
				arg0 = args[i]
				break
			}
		}
		return filepath.Base(arg0) == "Engine"
	}
	comm, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err != nil {
		return false
	}
	name := strings.TrimSpace(string(comm))
	return name == "Engine" || name == "EMain"
}

func engineProcessIDs() []string {
	enginePIDMu.Lock()
	defer enginePIDMu.Unlock()
	if enginePIDProc == engineProcDir && engineProcDir == "/proc" && time.Since(enginePIDAt) < 2*time.Second {
		return append([]string(nil), enginePIDs...)
	}
	entries, _ := os.ReadDir(engineProcDir)
	var pids []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		if engineproc.IsEngine(filepath.Join(engineProcDir, e.Name())) {
			pids = append(pids, e.Name())
		}
	}
	enginePIDProc, enginePIDAt, enginePIDs = engineProcDir, time.Now(), pids
	return append([]string(nil), pids...)
}

// IsEngineCopying reports Engine writing a copy of a track it loads into /data/inMusicTempFiles/.
func IsEngineCopying() bool {
	if _, err := os.Stat(engineCopiesDir); err != nil {
		return false
	}
	for _, pid := range engineProcessIDs() {
		fds, err := os.ReadDir(filepath.Join(engineProcDir, pid, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(engineProcDir, pid, "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(target, engineCopiesDir) {
				continue
			}
			info, err := os.ReadFile(filepath.Join(engineProcDir, pid, "fdinfo", fd.Name()))
			if err != nil {
				return true
			}
			for _, line := range strings.Split(string(info), "\n") {
				if v, ok := strings.CutPrefix(line, "flags:"); ok {
					if flags, err := strconv.ParseUint(strings.TrimSpace(v), 8, 32); err != nil || flags&3 != 0 {
						return true // O_WRONLY or O_RDWR
					}
				}
			}
		}
	}
	return false
}

// isEngineWritingWAV reports Engine holding an open writable (O_WRONLY or O_RDWR) .wav
// file descriptor under prefix, distinguishing active set recording from read-only WAV
// track playback. If fdinfo cannot be read, it returns false to avoid false positives.
func isEngineWritingWAV(prefix string) bool {
	if prefix == "" || prefix == "/" {
		return false
	}
	for _, pid := range engineProcessIDs() {
		fds, err := os.ReadDir(filepath.Join(engineProcDir, pid, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(engineProcDir, pid, "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(target, prefix) {
				continue
			}
			trimmed := strings.TrimSuffix(target, " (deleted)")
			if !strings.HasSuffix(strings.ToLower(trimmed), ".wav") {
				continue
			}
			info, err := os.ReadFile(filepath.Join(engineProcDir, pid, "fdinfo", fd.Name()))
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(info), "\n") {
				if v, ok := strings.CutPrefix(line, "flags:"); ok {
					if flags, err := strconv.ParseUint(strings.TrimSpace(v), 8, 32); err == nil && flags&3 != 0 {
						return true // O_WRONLY or O_RDWR
					}
				}
			}
		}
	}
	return false
}

// IsEngineRecording reports Engine actively recording a WAV file onto mount.
func IsEngineRecording(mount string) bool {
	if strings.TrimSpace(mount) == "" {
		return false
	}
	clean := filepath.Clean(mount)
	if clean == "/" || clean == "." {
		return false
	}
	return isEngineWritingWAV(clean + "/")
}

// IsAnyEngineRecording reports Engine actively recording a WAV file onto any /media/* volume.
func IsAnyEngineRecording() bool {
	return isEngineWritingWAV(engineMediaDir)
}

// pacer decides, before each track or stick operation, how the job yields, and counts what the
// pacing did.
type pacer struct {
	ctx       context.Context
	active    func() bool // IsDeckActive
	loading   func() bool // IsDeckLoading || IsEngineCopying (short bounded loads only)
	recording func() bool // IsEngineRecording(mount) or IsAnyEngineRecording (gentler pacing)
	// while a deck played or recorded: paced tracks, pauses, the reads' time and the time the stick was left alone
	tracks, pauses int
	busy, idle     time.Duration
}

func newPacer(ctx context.Context, mounts ...string) *pacer {
	mount := ""
	if len(mounts) > 0 {
		mount = mounts[0]
	}
	return &pacer{
		ctx:     ctx,
		active:  IsDeckActive,
		loading: func() bool { return IsDeckLoading() || IsEngineCopying() },
		recording: func() bool {
			if mount != "" {
				return IsEngineRecording(mount)
			}
			return IsAnyEngineRecording()
		},
	}
}

func (p *pacer) isRecording() bool {
	return p != nil && p.recording != nil && p.recording()
}

func (p *pacer) isBusy() bool {
	if p == nil {
		return false
	}
	return p.active() || p.isRecording() || (p.loading != nil && p.loading())
}

// isLoading reports a deck loading a track: the one state in which the job does no stick I/O.
// A load ends within seconds, so waiting for it is bounded. A playing deck is not waited for: a
// set lasts hours, and a job that waited for idle left a stick inserted during one without its
// lists (the HFS+ stick of 2026-11-29: four minutes in the wait, nothing written). While a deck
// plays the job goes on in small batches, each followed by a pause as long as it took (pause).
func (p *pacer) isLoading() bool {
	return p != nil && p.loading != nil && p.loading()
}

// waitNotLoading blocks while any deck is loading a track, performing zero stick I/O until loading
// clears or ctx ends.
func (p *pacer) waitNotLoading() error {
	if p == nil {
		return nil
	}
	if err := p.ctx.Err(); err != nil {
		return err
	}
	if p.loading == nil || !p.loading() {
		return nil
	}
	t := time.NewTicker(loadingPollGap)
	defer t.Stop()
	for p.loading() {
		select {
		case <-p.ctx.Done():
			return p.ctx.Err()
		case <-t.C:
		}
	}
	return p.ctx.Err()
}

// readOptions are the read options of the next track and whether a deck is playing.
// Chunking stays enabled with chunkPause even on a paused deck so a mid-track SongLoading or Play
// edge halts or paces the very next 64 KiB read instead of running at full speed.
func (p *pacer) readOptions() (enginedb.ReadOptions, bool) {
	playing := p.active() || p.isRecording()
	if playing {
		p.tracks++
	}
	return enginedb.ReadOptions{Chunk: playingReadChunk, Pause: p.chunkPause}, playing
}

// chunkPause runs after each 64 KiB read chunk: halts while any deck is loading, and paces when a
// deck is playing or recording; when idle it returns immediately without sleeping.
func (p *pacer) chunkPause(n int, took time.Duration) error {
	if err := p.waitNotLoading(); err != nil {
		return err
	}
	if !p.active() && !p.isRecording() {
		return p.ctx.Err()
	}
	return p.pause(n, took)
}

// pause waits as long as a read took and at least playingReadGap (or twice as long and at least
// recordingReadGap while recording onto the stick), or until the job is stopped.
func (p *pacer) pause(_ int, took time.Duration) error {
	if took < fromCache {
		return p.waitNotLoading()
	}
	wait := max(took, playingReadGap)
	if p.isRecording() {
		wait = max(2*took, recordingReadGap)
	}
	p.pauses++
	p.busy += took
	p.idle += wait
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case <-t.C:
		return p.waitNotLoading()
	}
}

// String is the pacing of a job for its log line.
func (p *pacer) String() string {
	if p.tracks == 0 && p.pauses == 0 {
		return "no deck playing"
	}
	return fmt.Sprintf("%d tracks while a deck played: %d reads and writes of the stick in %s, then left alone %s",
		p.tracks, p.pauses, p.busy.Round(time.Millisecond), p.idle.Round(time.Millisecond))
}

// afterStat pauses after a track's stat or write that read/wrote the disk while a deck plays or
// records, and always blocks while a deck is loading.
func (p *pacer) afterStat(playing bool, took time.Duration) error {
	if err := p.waitNotLoading(); err != nil {
		return err
	}
	if !playing && !p.active() && !p.isRecording() {
		return p.ctx.Err()
	}
	return p.pause(0, took)
}
