//go:build linux

package webui

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

const alongChildEnv = "ENGINEX_ALONG_CHILD"

// streamFiles is what stands in the folder of the saved songs: whole ones by their names, and unfinished downloads.
func (u *alongUnit) streamFiles() (saved, parts []string) {
	u.Helper()
	files, err := os.ReadDir(u.s.jobs.p.Deemix.DownloadDir)
	if err != nil {
		u.Fatal(err)
	}
	for _, f := range files {
		switch {
		case strings.HasPrefix(f.Name(), "nas-"):
			saved = append(saved, f.Name())
		case f.Name() != sourcesFile:
			parts = append(parts, f.Name())
		}
	}
	return saved, parts
}

// The service is killed while a deck plays a song that comes in: with all of the song but its last bytes here, and with the whole song saved but no
// word about it in the list yet. The next run has no half song among the saved ones and nothing left over; the deck hears of the end instead of
// playing silence as if it were the song; and the next LOAD brings the song, whole.
func TestAlongTheServiceIsKilled(t *testing.T) {
	if base := os.Getenv(alongChildEnv); base != "" { // the service that will be killed
		url, _ := os.ReadFile(filepath.Join(base, "url"))
		u := newAlongUnitIn(t, &alongLine{Server: &httptest.Server{URL: string(url)}}, base, 0)
		file, _, err := u.load(u.row("one.wav"))
		if err != nil || !ours(file) {
			t.Fatal(err, ours(file))
		}
		fmt.Println("PLAYS " + file)
		time.Sleep(time.Minute)
		return
	}
	song := noiseWAV(8, 21)
	for _, saved := range []bool{false, true} {
		t.Run(fmt.Sprintf("saved=%t", saved), func(t *testing.T) {
			line := newAlongLine(t, float64(len(song))/3, map[string][]byte{"one.wav": song})
			line.held.Store(1)
			base := t.TempDir()
			if err := os.WriteFile(filepath.Join(base, "url"), []byte(line.URL), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithTimeout(t.Context(), 50*time.Second)
			defer stop()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAlongTheServiceIsKilled$")
			cmd.Env = append(os.Environ(), alongChildEnv+"="+base, "TMPDIR="+base) // what it leaves behind goes with base
			said, err := cmd.StdoutPipe()
			if err == nil {
				err = cmd.Start()
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			file, all := "", ""
			for in := bufio.NewScanner(said); file == "" && in.Scan(); all += in.Text() + "\n" {
				_, file, _ = strings.Cut(in.Text(), "PLAYS ")
			}
			if file == "" {
				t.Fatal("no song came in:\n", all)
			}
			deck, err := os.Open(file) // Engine lives on
			if err != nil {
				t.Fatal(err)
			}
			defer deck.Close()
			stream := filepath.Join(base, "Stream")
			at := func(pattern string, size int) bool {
				names, _ := filepath.Glob(filepath.Join(stream, pattern))
				if len(names) != 1 {
					return false
				}
				st, err := os.Stat(names[0])
				return err == nil && st.Size() == int64(size)
			}
			waitUntil := func(what string, is func() bool) {
				t.Helper()
				for end := time.Now().Add(20 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatal(what)
					}
				}
			}
			if saved {
				line.held.Store(0)
				waitUntil("the song is not saved", func() bool { return at("nas-*.wav", len(song)) })
			} else {
				waitUntil("the song is not here but for its end", func() bool { return at(".tmp-download-*", len(song)-1) })
			}
			if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			line.held.Store(0)
			if saved {
				_ = os.Remove(filepath.Join(stream, sourcesFile))
			}

			u := newAlongUnitIn(t, line, base, cmd.Process.Pid)
			u.s.jobs.p.Deemix.RemoveStaleParts() // as stream-sync does when it starts
			whole, parts := u.streamFiles()
			if len(parts) != 0 || len(whole) != 0 != saved {
				t.Fatal("saved:", whole, "unfinished:", parts)
			}
			if left, _ := filepath.Glob(filepath.Join(u.dir, ".enginex-*")); len(left) != 0 {
				t.Fatal("left in Engine's folder:", left)
			}
			tr := providers.Track{ID: "/music/one.wav", Provider: "webdav"}
			if p := u.s.jobs.File(tr); p != "" {
				t.Fatal("a song that nobody has written down:", p)
			}
			_ = os.Remove(file) // the hook does so before a download of the same name begins (pal_opening)
			id := u.row("one.wav")
			again, _, err := u.load(id)
			if err != nil {
				t.Fatal(err)
			}
			sound, err := u.plays(again)
			if err != nil || !bytes.Equal(sound, song[44:]) {
				t.Fatalf("the next load: %d of %d bytes, %v", len(sound), len(song)-44, err)
			}
			u.kept("one.wav", song)
			if whole, parts := u.streamFiles(); len(whole) != 1 || len(parts) != 0 {
				t.Fatal("in the end:", whole, parts)
			}
			// The deck of before: its song is the song as far as it goes, and what did not come in is an error, no silence.
			var got []byte
			endsWithin(t, 30*time.Second, "the deck of before", func() { got, err = u.playsOpen(deck) })
			if !bytes.HasPrefix(song[44:], got) || err != nil && !errors.Is(err, errHookEIO) || err == nil && len(got) != len(song)-44 {
				t.Fatalf("the deck of before: %d of %d bytes, %v", len(got), len(song)-44, err)
			}
		})
	}
}

// The unit's own memory runs full while a song comes in: the WAV has its room, the song's own file does not get any. When there is room again in
// time, nobody notices; when there is none, the song breaks off, the deck keeps what it has, and nothing half is left. In a mount namespace of its
// own, with a small volume that everything of the unit is on.
func TestAlongTheMemoryRunsFull(t *testing.T) {
	if base := os.Getenv(alongChildEnv); base != "" {
		alongFullChild(t, base)
		return
	}
	if os.Geteuid() != 0 {
		t.Skip("needs root for a mount in a private namespace")
	}
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAlongTheMemoryRunsFull$", "-test.v")
	cmd.Env = append(os.Environ(), alongChildEnv+"="+t.TempDir())
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNS}
	out, err := cmd.CombinedOutput()
	if bytes.Contains(out, []byte("NO MOUNTS HERE")) {
		t.Skipf("%s", out)
	}
	if err != nil || !bytes.Contains(out, []byte("--- PASS: TestAlongTheMemoryRunsFull")) {
		t.Fatalf("%v\n%s", err, out)
	}
}

func alongFullChild(t *testing.T, base string) {
	err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, "")
	if err == nil {
		err = syscall.Mount("tmpfs", base, "tmpfs", 0, "size=24m,mode=755")
	}
	if err != nil {
		fmt.Println("NO MOUNTS HERE", err)
		t.Skip(err)
	}
	alongPatience = 3 * time.Second
	song := noiseWAV(12, 22)
	u := newAlongUnitIn(t, newAlongLine(t, float64(len(song))/4, map[string][]byte{"one.wav": song, "two.wav": song}), base, 0)
	fill := filepath.Join(base, "full")
	runFull := func() {
		f, err := os.Create(fill)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		for b := make([]byte, 1<<12); err == nil; {
			_, err = f.Write(b)
		}
		if !errors.Is(err, syscall.ENOSPC) {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name string
		back bool
	}{{"one.wav", true}, {"two.wav", false}} {
		id := u.row(c.name)
		file, _, err := u.load(id)
		if err != nil || !ours(file) {
			t.Fatal(c.name, err, ours(file))
		}
		f, err := os.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		runFull()
		if c.back {
			time.AfterFunc(1500*time.Millisecond, func() { _ = os.Remove(fill) })
		}
		var sound []byte
		endsWithin(t, 30*time.Second, "the deck", func() { sound, err = u.playsOpen(f) })
		if c.back {
			if err != nil || !bytes.Equal(sound, song[44:]) {
				t.Fatalf("%s: %d of %d bytes, %v", c.name, len(sound), len(song)-44, err)
			}
			u.kept(c.name, song)
			continue
		}
		if err != errHookEIO || len(sound) == 0 || !bytes.HasPrefix(song[44:], sound) {
			t.Fatalf("%s: %d of %d bytes, %v", c.name, len(sound), len(song)-44, err)
		}
		if got := u.s.along.troubles(); got[fmt.Sprint(id)] != "lost" {
			t.Fatal("the deck's screen:", got)
		}
		if saved, parts := u.streamFiles(); len(saved) != 1 || len(parts) != 0 { // the first song
			t.Fatal("left:", saved, parts)
		}
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("half a song under Engine's name:", err)
		}
		_ = os.Remove(fill)
		again, _, err := u.load(id)
		if err != nil {
			t.Fatal(err)
		}
		if sound, err = u.plays(again); err != nil || !bytes.Equal(sound, song[44:]) {
			t.Fatalf("room again, the next load: %d bytes, %v", len(sound), err)
		}
		u.kept(c.name, song)
	}
}
