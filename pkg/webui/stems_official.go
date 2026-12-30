package webui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Stems for a track of Engine's own streaming services (#513): TIDAL with the DJ's account, Apple Music, SoundCloud, Amazon Music.
// Engine makes no Stems of a streamed track, so EngineX gets the audio and hands it to the selected Stems target (this deck, a LAN
// Computer or a Server): from the official service itself where that hands out a plain file (TIDAL with the deck's own login,
// SoundCloud's public tracks), else the same recording from a service the DJ is signed in to, as for Spotify.
//
// The track's ID is "<service>-<id at that service>" ("tidal-77640617"), so it never meets a gateway row of the same number.
const officialProvider = "official"

// officialMatchToleranceMS is how far a match's length may be from the row's: the deck swaps the match in for the track it shows.
const officialMatchToleranceMS = 2000

var officialURI = lazyre.New(`^(?i:streaming)://([A-Za-z0-9 ]{1,32})/(?i:Track)/([A-Za-z0-9._]{1,128})$`)

// officialTrackID is the ID of the track Engine names by uri ("streaming://AppleMusic/Track/1440818588").
func officialTrackID(uri string) (string, bool) {
	if plain, err := url.PathUnescape(uri); err == nil {
		uri = plain // "Amazon%20Music"
	}
	m := officialURI.FindStringSubmatch(strings.TrimSpace(uri))
	if m == nil {
		return "", false
	}
	return strings.ToLower(strings.ReplaceAll(m[1], " ", "")) + "-" + m[2], true
}

// rowLengthMS reads the length a track row shows: "3:45", "1:02:03" or seconds; 0 when it says nothing.
func rowLengthMS(s string) int64 {
	var sec float64
	for _, part := range strings.Split(strings.TrimSpace(s), ":") {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil || !(n >= 0 && n < 1e6) {
			return 0
		}
		sec = sec*60 + n
	}
	return int64(sec * 1000)
}

// stemsOfficial gives an official streaming row a gateway id: its Stems then go the way of every EngineX row (stems/source). A number
// of Engine's TIDAL slot can be another service's row, so rowOfTidalSlot first tells whose it is.
func (g *tidalGateway) stemsOfficial(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, ok := officialTrackID(q.Get("uri"))
	title, artist := strings.TrimSpace(q.Get("title")), strings.TrimSpace(q.Get("artist"))
	if !ok || title == "" || len(title) > 1024 || len(artist) > 1024 || !utf8.ValidString(title+artist) {
		fail(w, http.StatusBadRequest, errors.New("a streaming track's uri and title are required"))
		return
	}
	t := providers.Track{Provider: officialProvider, ID: id, Title: title, Artist: artist, DurationMS: rowLengthMS(q.Get("length"))}
	if number, tidal := strings.CutPrefix(id, "tidal-"); tidal {
		row, err := g.rowOfTidalSlot(r.Context(), number, t)
		if err != nil {
			log.Printf("stream-sync: stems row track=%s: %v", number, err)
			status := http.StatusBadGateway
			if errors.Is(err, errOtherSong) || errors.Is(err, errAnotherPlayer) {
				status = http.StatusNotFound
			}
			fail(w, status, err)
			return
		}
		if row != 0 {
			respond(w, map[string]any{"id": row})
			return
		}
	}
	respond(w, map[string]any{"id": g.addTrack(trackRef{track: t})})
}

// acquireOfficial fetches the recording: from the same service (the ID is the same) when it hands the file to the deck's login or the
// DJ's EngineX sign-in there, else by matching it on TIDAL and the other services they are signed in to. A match is the same song in the same version, within two
// seconds of the row's length.
func (j *Jobs) acquireOfficial(ctx context.Context, session string, t providers.Track, guest bool, progress func(deemixclient.QueueStatus)) (*deemixclient.Download, error) {
	name := officialProvider + "-" + t.ID
	if cached := j.p.Deemix.Cached(name); cached != nil {
		return cached, nil
	}
	service, id, _ := strings.Cut(t.ID, "-") // "player" is no service: a row of another player's is only matched (adoptRow)
	dl, own := j.sameServiceDownload(ctx, service, id, t)
	if own == nil {
		return j.p.Deemix.LinkAs(dl, name)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, source := range []string{"tidal", "deezer", "netease", "beatport", "applemusic", "soundcloud"} {
		if source == service && source == "tidal" {
			continue // just asked by number
		}
		if dl, err := j.matchAudioSource(ctx, session, t, guest, name, source, progress); err == nil {
			return dl, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if errors.Is(own, errTidalEncrypted) || errors.Is(own, errTidalSignIn) { // the notice on the deck looks for these words (scStemStream)
		return nil, fmt.Errorf("%w, and no other service you are signed in to under Settings > Services has it", own)
	}
	return nil, errors.New("no service you are signed in to under Settings > Services has this track in full")
}

func (j *Jobs) sameServiceDownload(ctx context.Context, service, id string, t providers.Track) (*deemixclient.Download, error) {
	j.mu.Lock()
	beatport, soundcloud, deezerReady, tidal := j.beatport, j.soundcloud, j.deezerReady, j.tidal
	j.mu.Unlock()
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return nil, errNoOtherService // a library item, not the service's catalogue number
	}
	t.ID = id
	switch service {
	case "tidal":
		return tidal.tidalSave(ctx, j.p.Deemix, officialProvider+"-tidal-"+id, id)
	case "applemusic":
		t.Provider = "applemusic"
		return j.fromAppleMusic(ctx, t)
	case "beatport":
		if beatport != nil && beatport() != nil {
			t.Provider = "beatport"
			return j.fromBeatport(ctx, t)
		}
	case "soundcloud":
		if soundcloud != nil { // public tracks need no sign-in; one that does answers with an error
			t.Provider = "soundcloud"
			return j.fromSoundCloud(ctx, t)
		}
	case "deezer":
		if deezerReady != nil && deezerReady() {
			t.Provider = "deezer"
			return j.p.Deemix.Download(ctx, t, nil)
		}
	}
	return nil, errNoOtherService
}
