package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func wavFile(t *testing.T, rate uint32, sound []byte) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00")
	for _, v := range []any{uint16(1), uint16(2), rate, rate * 4, uint16(4), uint16(16)} {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	b.WriteString("LIST\x03\x00\x00\x00abc\x00data") // a part of odd length in between, as programs write it
	if err := binary.Write(&b, binary.LittleEndian, uint32(len(sound))); err != nil {
		t.Fatal(err)
	}
	b.Write(sound)
	b.WriteString("tail")
	path := filepath.Join(t.TempDir(), "a.wav")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlayWAV(t *testing.T) {
	sound := bytes.Repeat([]byte{1, 2, 3, 4}, 50000)
	pipe := filepath.Join(t.TempDir(), "pipe")
	state := filepath.Join(t.TempDir(), "state")
	good := wavFile(t, 48000, append(bytes.Clone(sound), 9)) // half a frame at its end
	refused := func(path, why string) {
		t.Helper()
		if err := playWAV(path); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, want %q", err, why)
		}
	}
	t.Setenv("ENGINEX_MOD_SOUND", "")
	refused(good, "cannot play")
	t.Setenv("ENGINEX_MOD_SOUND", pipe)
	t.Setenv("ENGINEX_MOD_SOUND_STATE", state)
	refused(good, "has not allowed")
	if _, err := os.Lstat(pipe); err == nil {
		t.Error("it made an ordinary file in the place of the pipe")
	}
	if err := os.WriteFile(state, []byte("none\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused(good, "no headphones")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	refused(good, "nobody listens")
	refused(wavFile(t, 44100, sound), "not 48 kHz")
	refused(state, "not a WAV file")

	listen := func() *os.File {
		f, err := os.OpenFile(pipe, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f, got := listen(), make(chan []byte)
	go func() {
		var all []byte
		b := make([]byte, 1000)
		for len(all) < len(sound) {
			n, err := f.Read(b)
			if err != nil && err != io.EOF {
				break
			}
			all = append(all, b[:n]...)
		}
		got <- all
	}()
	if err := playWAV(good); err != nil {
		t.Error(err)
	}
	if all := <-got; !bytes.Equal(all, sound) {
		t.Errorf("%d bytes arrived, want %d", len(all), len(sound))
	}
	f.Close()

	f = listen()
	go func() { // the DJ switches it off after a moment
		for n := 0; n < 4096; { // before somebody writes a pipe says that it has ended, and that is no reason to go
			k, err := f.Read(make([]byte, 1000))
			if err != nil && err != io.EOF {
				break
			}
			n += k
		}
		f.Close()
	}()
	refused(good, "switched the sound off")
}
