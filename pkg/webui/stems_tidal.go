package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// TIDAL's own audio for Stems (#513). Engine's TIDAL requests pass through this gateway, so with the DJ's TIDAL account signed in on
// the deck EngineX can ask TIDAL for a track's stream the way Engine does when it loads one, with the same login. No other service is
// needed. Only a stream TIDAL sends in the clear is used: an encrypted one is left alone, and EngineX neither has a key nor takes one
// from Engine.

var (
	errTidalEncrypted = errors.New("TIDAL sends this track encrypted")
	errTidalNoTrack   = errors.New("TIDAL HTTP 404")
	errOtherSong      = errors.New("TIDAL has another song by this row's number")
	errTidalSignIn    = errors.New("TIDAL needs a new sign-in on this deck") // the notice on the deck looks for these words (scStemStream)
)

// tidalNewLoginWait is how long a Stems tap waits for Engine to bring the next token of a login that only Engine can renew.
var tidalNewLoginWait = 5 * time.Second

// officialRowToleranceMS is how far a row's length may be from the length TIDAL names for its number.
const officialRowToleranceMS = 2000

// tidalSignedIn reports whether the deck holds a real TIDAL login; a nil gateway holds none.
func (g *tidalGateway) tidalSignedIn() bool { return g != nil && g.hasRealAuth() }

// notePlay remembers how Engine asks TIDAL for a stream (its quality and session), for tidalSave to ask the same way.
func (g *tidalGateway) notePlay(r *http.Request, clean string) {
	if q := r.URL.Query(); strings.HasSuffix(clean, "/playbackinfopostpaywall") && strings.EqualFold(q.Get("playbackmode"), "STREAM") {
		g.mu.Lock()
		g.tidalPlay = q
		g.mu.Unlock()
	}
}

// stemsLogin renews the login after TIDAL refused the token failed. A login without a refresh grant (the Engine DJ profile's) is
// renewed by Engine alone, when a request of its own is refused: this waits for that and leaves the stored login as it is, so a tap
// never signs the DJ out.
func (g *tidalGateway) stemsLogin(ctx context.Context, failed string) (tidalAuth, error) {
	for end := time.Now().Add(tidalNewLoginWait); ; {
		a, state := g.loadRealAuth()
		switch {
		case !isSyntheticTidalToken(a.AccessToken) && a.AccessToken != failed:
			return a, nil
		case state == authStoreError || !isSyntheticTidalToken(a.RefreshToken):
			a, err := g.refreshRealAuth(ctx, failed)
			if errors.Is(err, errTidalAuthInvalid) {
				err = errTidalSignIn
			}
			return a, err
		case time.Now().After(end):
			return tidalAuth{}, errTidalSignIn
		case !sleepContext(ctx, 100*time.Millisecond):
			return tidalAuth{}, ctx.Err()
		}
	}
}

// tidalGet reads one answer of TIDAL's API with the deck's login, which is renewed once when it has expired.
func (g *tidalGateway) tidalGet(ctx context.Context, path string, q url.Values, dst any) error {
	a, _ := g.loadRealAuth()
	base := g.s.cfg.TidalAPIURL
	if base == "" {
		base = "https://api.tidal.com"
	}
	client := &http.Client{
		Transport:     &tidalRetryTransport{base: g.tidalTransport(), backoff: tidalRetryBackoff},
		Timeout:       tidalProxyTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for renewed := false; ; renewed = true {
		if isSyntheticTidalToken(a.AccessToken) {
			var err error
			if a, err = g.stemsLogin(ctx, a.AccessToken); err != nil {
				return err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path+"?"+q.Encode(), nil)
		if err != nil {
			return errors.New("invalid TIDAL address")
		}
		req.Header.Set("Authorization", "Bearer "+a.AccessToken)
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("could not reach TIDAL")
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20+1))
		resp.Body.Close()
		switch {
		case err != nil || len(body) > 4<<20:
			return errors.New("incomplete TIDAL answer")
		case resp.StatusCode == http.StatusUnauthorized && !renewed && isTidalSessionLogout401(body):
			if a, err = g.stemsLogin(ctx, a.AccessToken); err != nil {
				return err
			}
		case resp.StatusCode == http.StatusNotFound:
			return errTidalNoTrack
		case resp.StatusCode != http.StatusOK:
			return fmt.Errorf("TIDAL HTTP %d", resp.StatusCode)
		case json.Unmarshal(body, dst) != nil:
			return errors.New("unreadable TIDAL answer")
		default:
			return nil
		}
	}
}

// tidalSave stores the stream TIDAL gives this account for track id as name.flac or name.mp4.
func (g *tidalGateway) tidalSave(ctx context.Context, d *deemixclient.Client, name, id string) (*deemixclient.Download, error) {
	if !g.tidalSignedIn() {
		return nil, errNoOtherService
	}
	quality := "HIGH"
	if d.Lossless() {
		quality = "LOSSLESS"
	}
	q := url.Values{"playbackmode": {"STREAM"}, "assetpresentation": {"FULL"}, "audioquality": {quality}, "sessionid": {uuid.NewString()}}
	if country := g.realAuth().CountryCode; country != "" {
		q.Set("countryCode", country) // as TIDAL's own clients send it
	}
	g.mu.Lock()
	for k, v := range g.tidalPlay {
		q[k] = v
	}
	g.mu.Unlock()
	var info struct{ AssetPresentation, ManifestMimeType, Manifest string }
	err := g.tidalGet(ctx, "/v1/tracks/"+url.PathEscape(id)+"/playbackinfopostpaywall", q, &info)
	var m struct {
		Codecs, EncryptionType string
		URLs                   []string
	}
	if err == nil {
		raw, _ := base64.StdEncoding.DecodeString(info.Manifest)
		switch {
		case info.AssetPresentation != "" && info.AssetPresentation != "FULL":
			err = fmt.Errorf("TIDAL gives this account only a preview: %w", providers.ErrNoFullStream)
		case info.ManifestMimeType != "application/vnd.tidal.bts" || json.Unmarshal(raw, &m) != nil || len(m.URLs) == 0:
			err = fmt.Errorf("TIDAL's stream (%.40q) is not a plain file", info.ManifestMimeType)
		case m.EncryptionType != "" && m.EncryptionType != "NONE":
			err = errTidalEncrypted
		case g.s.cfg.TidalAPIURL == "" && slices.ContainsFunc(m.URLs, func(u string) bool { return !publicMediaAddress(u) }):
			err = errors.New("TIDAL's stream has an address that is not on the internet")
		}
	}
	var dl *deemixclient.Download
	if err == nil {
		if strings.HasPrefix(m.Codecs, "mp4a") {
			dl, err = d.SaveParts(ctx, name, "mp4", m.URLs)
		} else if len(m.URLs) == 1 {
			dl, err = d.SaveSplit(ctx, name, m.URLs[0])
		} else {
			err = errors.New("TIDAL's stream comes in parts")
		}
	}
	if err != nil {
		reason := err
		if u := (*url.Error)(nil); errors.As(err, &u) {
			reason = u.Err // the address is signed, and one in the line hides the whole line in the log download
		}
		log.Printf("stream-sync: stems source=tidal track=%s codec=%.12q encryption=%.12q: %v", id, m.Codecs, m.EncryptionType, reason)
		return nil, err
	}
	log.Printf("stream-sync: stems source=tidal track=%s codec=%.12q step=saved", id, m.Codecs)
	return dl, nil
}

// publicMediaAddress reports whether a manifest's address is an https address on the internet: never the deck or the LAN.
func publicMediaAddress(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	// A name has a domain, and its last part is no number ("127.1" is the deck to some resolvers).
	return last != host && strings.IndexFunc(last, unicode.IsLetter) >= 0 && last != "local" && last != "localhost"
}

// tidalSearch finds tracks in TIDAL's catalogue, for official rows of a service that hands no audio over.
func (g *tidalGateway) tidalSearch(ctx context.Context, query string) ([]providers.Track, error) {
	country, err := g.tidalCountry(ctx)
	if err != nil {
		return nil, err
	}
	var found struct{ Tracks struct{ Items []tidalTrack } }
	if err := g.tidalGet(ctx, "/v1/search", url.Values{"query": {query}, "types": {"TRACKS"}, "limit": {"25"}, "offset": {"0"}, "countryCode": {country}}, &found); err != nil {
		return nil, err
	}
	var out []providers.Track
	for _, v := range found.Tracks.Items {
		out = append(out, v.track())
	}
	return out, nil
}

// tidalCountry is the country TIDAL's catalogue is asked for.
func (g *tidalGateway) tidalCountry(ctx context.Context) (string, error) {
	if country := g.realAuth().CountryCode; country != "" {
		return country, nil
	}
	var session struct{ CountryCode string }
	err := g.tidalGet(ctx, "/v1/sessions", nil, &session)
	return session.CountryCode, err
}

// tidalTrack is a track as TIDAL's API gives it.
type tidalTrack struct {
	ID                   int64
	Title, Version, ISRC string
	Duration             int64
	Artists              []struct{ Name string }
}

func (v tidalTrack) track() providers.Track {
	t := providers.Track{Provider: "tidal", ID: strconv.FormatInt(v.ID, 10), Title: v.Title, ISRC: v.ISRC, DurationMS: v.Duration * 1000}
	if v.Version != "" && !strings.Contains(strings.ToLower(v.Title), strings.ToLower(v.Version)) {
		t.Title += " (" + v.Version + ")" // "Extended Mix" is another recording
	}
	for _, a := range v.Artists {
		t.Artists = append(t.Artists, a.Name)
	}
	t.Artist = strings.Join(t.Artists, ", ")
	return t
}

// rowOfTidalSlot tells whose track a row of Engine's TIDAL slot is (#513). A playlist, History, the Prepare list or a search on the deck
// keeps "streaming://TIDAL/Track/<number>" for TIDAL's own tracks and for the rows of every EngineX service alike, whatever service is
// open now. The number alone never decides, it could fetch another song: a row this gateway gave out (it keeps its ids and titles on
// disk) is its own and answers with its id; TIDAL's is the one TIDAL knows by that number with the row's title, artist and length, and
// answers 0. A row neither knows answers 0 too when nothing can be fetched by its number: it is then matched by title and artist.
func (g *tidalGateway) rowOfTidalSlot(ctx context.Context, number string, row providers.Track) (int64, error) {
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		return 0, nil // no catalogue number, so nothing is asked by it
	}
	g.mu.Lock()
	ref, known := g.tracks[id]
	g.mu.Unlock()
	known = known && ref.track.Provider != listNoticeProvider
	if id >= idFirst { // TIDAL has nothing there
		if !known && !g.adoptRow(id, []providers.Track{row}) {
			return 0, errAnotherPlayer
		}
		return id, nil
	}
	if known && (!g.tidalSignedIn() || strings.TrimSpace(ref.track.Title) == row.Title) {
		return id, nil
	}
	if !g.tidalSignedIn() {
		return 0, nil
	}
	country, err := g.tidalCountry(ctx)
	if err != nil {
		return 0, err
	}
	var v tidalTrack
	switch err = g.tidalGet(ctx, "/v1/tracks/"+number, url.Values{"countryCode": {country}}, &v); {
	case err == nil && v.ID == id && v.is(row):
		return 0, nil
	case err != nil && !errors.Is(err, errTidalNoTrack):
		return 0, err // not told apart: no guess
	case known: // no song of TIDAL's, so the DJ gave the gateway's row another title
		return id, nil
	case err != nil: // TIDAL has nothing by that number, so nothing is fetched by it
		return 0, nil
	}
	return 0, errOtherSong
}

// is reports whether row shows this track: its title with or without the version, one of its artists, and its length.
func (v tidalTrack) is(row providers.Track) bool {
	full, plain := v.track(), v.track()
	plain.Title = v.Title
	_, err := deemixclient.MatchNearby(row, []providers.Track{full, plain}, officialRowToleranceMS)
	return err == nil
}
