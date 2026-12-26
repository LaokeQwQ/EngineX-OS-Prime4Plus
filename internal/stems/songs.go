package stems

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

// Whole songs (#548). Engine's own way needs Engine for every song: it decodes the song, sends the sound, waits, encodes and writes, one song after
// the other. A computer that can (tools/stems/drive_stems.py) takes the song's file instead and gives the finished Stems file back, so that the unit has
// next to nothing to do and as many computers can work at once as there are.
//
// The unit asks, the computer answers, as with /v1/engine: POST SongPath, the body is the song's file. The computer learns what kind of file it is and
// which quality is wanted, never a name or a place. It has no way to write to the unit. /healthz lists the ability as "songs" (SongAbility).
//
// The answer comes in frames, as with FramingHeader: a letter, four bytes of length, the payload.
//
//	'W' nothing: the song waits, for its turn or, begun already, for somebody who needs the model at once; at least every songBeat
//	'P' {"at": 12.3}: so many seconds of the song are separated; at least every songBeat while it is made
//	'D' a piece of the finished Stems file
//	'E' {"size", "frames", "rate", "model", "sha256"}: that was all of it, and the song's file as the computer's program had it; or {"no", "why"}:
//	    there is none
const (
	SongPath     = "/v1/stems/song"
	SongProtocol = 1
	// SongHeader carries the version of this protocol in a request.
	SongHeader = "X-Stems-Song"
	// SongKindHeader says what kind of file the song is: its name's ending without the dot.
	SongKindHeader = "X-Stems-Song-Kind"

	// What a computer keeps in its memory. Engine makes the longer ones, as ever.
	MaxSongFile  = 400 << 20
	MaxSongStems = 256 << 20

	songBeat = 5 * time.Second
)

// Why a computer gives no Stems (the "no" of the last frame).
const (
	SongLeftOut = "left_out" // nobody can make this song this way
	SongFailed  = "failed"   // this computer could not
	SongNoRoom  = "no_room"  // it is made, but the computer has no memory for it now: neither the song's fault nor the computer's
)

// SongAbility is what a computer says of itself in /healthz.
type SongAbility struct {
	Protocol int `json:"protocol"`
	// ID names this run of the computer's service: one that answers under two addresses is one computer.
	ID string `json:"id"`
	// AtOnce songs are made at the same time, and Ahead more are taken so that the next one is there when one is finished.
	AtOnce    int      `json:"at_once"`
	Ahead     int      `json:"ahead"`
	Qualities []string `json:"quality"`
}

type songEnd struct {
	Size   int64  `json:"size,omitempty"`
	Frames int64  `json:"frames,omitempty"`
	Rate   int    `json:"rate,omitempty"`
	Model  string `json:"model,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	No     string `json:"no,omitempty"`
	Why    string `json:"why,omitempty"`
}

// songKinds are the endings of the files that drive_stems.py knows.
var songKinds = map[string]bool{"mp3": true, "flac": true, "wav": true, "wave": true, "aif": true, "aiff": true, "aifc": true, "m4a": true, "mp4": true, "alac": true,
	"ogg": true, "oga": true, "opus": true}

// SongKind is the kind of a song's file, by its name; false: Engine has to make this one's Stems.
func SongKind(name string) (string, bool) {
	at := strings.LastIndexByte(name, '.')
	kind := strings.ToLower(name[at+1:])
	return kind, at >= 0 && songKinds[kind]
}

func newSongID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
