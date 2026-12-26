package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// playWAV plays a WAV file into the DJ's headphones: 48 kHz, 16 bit, stereo. mod.json needs "headphoneSound": true, and the DJ has to allow
// it on the Mod's card in the Web Console. It returns when the file is written, about 80 ms before its end is heard.
//
// Any other file becomes one with: ffmpeg -i song.mp3 -ar 48000 -ac 2 -c:a pcm_s16le song.wav
func playWAV(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sound, err := wavSound(f)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	pipe, err := openHeadphones()
	if err != nil {
		return err
	}
	defer pipe.Close()
	// The pipe is a sound card: Write waits until there is room, so this goes on at the speed of the music.
	if _, err := io.Copy(pipe, sound); errors.Is(err, syscall.EPIPE) {
		return errors.New("the DJ has switched the sound off")
	} else if err != nil {
		return err
	}
	return nil
}

// openHeadphones opens the pipe for writing. Never with O_CREATE: without the pipe that would make an ordinary file, in the unit's memory.
// With O_NONBLOCK it says at once when nobody listens (Engine is starting, or the unit is in Computer Mode). Go's Write still waits for room.
func openHeadphones() (*os.File, error) {
	path := os.Getenv("ENGINEX_MOD_SOUND")
	if path == "" {
		return nil, errors.New("this EngineX cannot play a Mod into the headphones, or mod.json does not ask for it")
	}
	pipe, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	switch {
	case errors.Is(err, syscall.ENXIO):
		return nil, errors.New("nobody listens now, try again in a second")
	case errors.Is(err, os.ErrNotExist):
		if word, _ := os.ReadFile(os.Getenv("ENGINEX_MOD_SOUND_STATE")); string(word) == "none\n" {
			return nil, errors.New("this unit has no headphones")
		}
		return nil, errors.New("the DJ has not allowed it: Web Console, Mods, Sound in the headphones")
	}
	return pipe, err
}

// wavSound finds the sound in a WAV file.
func wavSound(r io.Reader) (io.Reader, error) {
	var riff [12]byte
	if _, err := io.ReadFull(r, riff[:]); err != nil || string(riff[:4]) != "RIFF" || string(riff[8:]) != "WAVE" {
		return nil, errors.New("not a WAV file")
	}
	right := false
	for {
		var head [8]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return nil, errors.New("no sound in it")
		}
		size := int64(binary.LittleEndian.Uint32(head[4:]))
		if string(head[:4]) == "data" {
			if !right {
				return nil, errors.New("not 48 kHz, 16 bit, stereo")
			}
			return io.LimitReader(r, size&^3), nil // whole frames
		}
		if string(head[:4]) == "fmt " && size >= 16 && size < 1024 {
			format := make([]byte, size)
			if _, err := io.ReadFull(r, format); err != nil {
				return nil, errors.New("cut off")
			}
			right = binary.LittleEndian.Uint16(format[2:]) == 2 && binary.LittleEndian.Uint32(format[4:]) == 48000 && binary.LittleEndian.Uint16(format[14:]) == 16
			size = 0
		}
		if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
			return nil, errors.New("cut off")
		}
	}
}
