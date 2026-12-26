package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Whose track a number of Engine's TIDAL slot is (#513).
//
// Engine loads "streaming://TIDAL/Track/<number>" by its number alone, for TIDAL's own tracks and for the rows of every EngineX service,
// and a playlist, History or the Prepare list keeps such rows after another service was opened. The open service does not say whose the
// row is, and the wrong answer plays another song. ownRow is the one place that decides, for every route that takes a number.

// loadHeader tells the UI whose track a number is, whatever service is open: "own" for the gateway's, "tidal" for TIDAL's.
const loadHeader = "X-Enginex-Load"

const (
	maxTidalRows = 4096    // numbers TIDAL listed that the gateway gave out too
	maxSlotLoads = 256     // loads remembered for the decks
	maxListBytes = 4 << 20 // of a TIDAL list, on the wire and unpacked
)

// The rows of another player's gateway are the third kind: a drive brings them here, by hand or over Link. New numbers lie from idFirst up,
// where TIDAL has nothing and each player has a place of its own (gateway_ids.go), so one there that is unknown here is another player's.
// Below, among the numbers of earlier versions, two players used the same ones: there the row in the library decides (settleRow).

// errAnotherPlayer: the row came from another player, and what it names cannot be told or found here.
var errAnotherPlayer = errors.New("this row was added on another player")

// ownRow is the gateway's row under a number, and whether the number is the gateway's: it gave the number out, and TIDAL has not listed a
// track under it since. TIDAL's numbers run past the gateway's, so one it never listed says nothing: TIDAL has some song there nearly
// always. Without a TIDAL login every number the gateway gave out is its own.
func (g *tidalGateway) ownRow(id int64) (trackRef, bool) {
	g.mu.Lock()
	ref, own := g.tracks[id]
	_, listed := g.tidalRows[id]
	g.mu.Unlock()
	if !own || listed && g.hasRealAuth() {
		return trackRef{}, false
	}
	return ref, true
}

// loadedRow is ownRow for what a deck holds: a list opened after the load changes nothing for the deck.
func (g *tidalGateway) loadedRow(net string) (int64, trackRef, bool) {
	id, ok := gatewayTrackID(net)
	if !ok {
		return 0, trackRef{}, false
	}
	g.mu.Lock()
	ref, known := g.tracks[id]
	tidals, asked := g.slotLoads[id]
	g.mu.Unlock()
	if !asked {
		ref, known = g.ownRow(id)
	} else if tidals {
		known = false
	}
	if !known {
		return 0, trackRef{}, false
	}
	return id, ref, true
}

// noteLoad remembers whose track a load got.
func (g *tidalGateway) noteLoad(id int64, tidals bool) {
	g.mu.Lock()
	was, asked := g.slotLoads[id]
	if g.slotLoads == nil {
		g.slotLoads, g.slotLoadSeen = map[int64]bool{}, map[int64]int64{}
	}
	g.seq++
	g.slotLoads[id], g.slotLoadSeen[id] = tidals, g.seq
	evict(g.slotLoadSeen, maxSlotLoads, func(id int64) { delete(g.slotLoads, id) })
	g.mu.Unlock()
	if sh := g.s.shadow; asked && was != tidals && sh != nil { // the other song's file
		sh.mu.Lock()
		delete(sh.streamFiles, streamingTrackURI+strconv.FormatInt(id, 10))
		sh.mu.Unlock()
	}
}

// settleRow decides whose track a load gets: ownRow, with the libraries on this deck asked where a number alone does not say it. True is
// the gateway's; false without an error goes to TIDAL, when the deck is signed in there. start: this request begins a load. The
// number is the one the gateway has the track under from now on (twinLoad).
func (g *tidalGateway) settleRow(ctx context.Context, id int64, tidalOpen, start bool) (int64, bool, error) {
	ref, own := g.ownRow(id)
	if own {
		g.mu.Lock()
		_, listed := g.listedNow[id]
		g.mu.Unlock()
		if id >= idFirst || ref.track.Provider == listNoticeProvider {
			return id, true, nil
		}
		if listed && !start { // the load's first request looked the row up
			if _, own := g.twinLoad(ctx, id, ref, listed, start); own {
				return id, true, nil
			}
			return id, false, errAnotherPlayer
		}
		// A number of an earlier version: a row that says another song is another player's.
		rows := g.libraryRows(ctx, id)
		if !slices.ContainsFunc(rows, func(row providers.Track) bool {
			return !alike(ref.track, row) && (anotherPlayers(ref.track) || !sameLength(ref.track, row))
		}) {
			return id, true, nil
		}
		if anotherPlayers(ref.track) {
			if g.adoptRow(id, rows) {
				return id, true, nil
			}
			return id, false, errAnotherPlayer
		}
		if n, own := g.twinLoad(ctx, id, ref, listed, start); own {
			return n, true, nil
		}
		return id, false, errAnotherPlayer
	}
	g.mu.Lock()
	_, shown := g.tidalRows[id] // TIDAL has listed it to Engine
	g.mu.Unlock()
	if shown {
		return id, false, nil
	}
	if id >= idFirst {
		if g.adoptRow(id, g.libraryRows(ctx, id)) {
			return id, true, nil
		}
		g.mu.Lock()
		dropped := id <= g.next && g.next-id < idNear // a row of ours that is gone: its server was removed, say
		g.mu.Unlock()
		if dropped {
			return id, false, errTidalNoTrack
		}
		return id, false, errAnotherPlayer
	}
	if !g.hasRealAuth() {
		return id, false, nil
	}
	err := g.tidalRow(ctx, id, tidalOpen)
	if errors.Is(err, errOtherSong) || errors.Is(err, errTidalNoTrack) {
		if g.adoptRow(id, g.libraryRows(ctx, id)) {
			return id, true, nil
		}
		return id, false, errAnotherPlayer
	}
	return id, false, err
}

// playerRowID starts the ID of a row of another player's: "player-" and the song it names, so the same song under two numbers is one file.
const playerRowID = "player-"

func anotherPlayers(t providers.Track) bool {
	return t.Provider == officialProvider && strings.HasPrefix(t.ID, playerRowID)
}

// adoptRow makes another player's row one of this gateway's, under its own number, when its library rows agree on the song. It plays the
// same recording from a service the DJ is signed in to here, as a Stems tap on an official streaming row does (acquireOfficial).
func (g *tidalGateway) adoptRow(id int64, rows []providers.Track) bool {
	if len(rows) == 0 || id <= 0 || id > maxTrackID {
		return false
	}
	t := rows[0]
	for _, row := range rows[1:] {
		if deemixclient.SearchTitle(row.Title) != deemixclient.SearchTitle(t.Title) {
			return false
		}
	}
	if t.Title == "" || t.Artist == "" || t.DurationMS <= 0 { // not enough to find the recording by
		return false
	}
	sum := sha256.Sum256([]byte(t.Title + "\x00" + t.Artist + "\x00" + strconv.FormatInt(t.DurationMS, 10)))
	ref := trackRef{track: providers.Track{Provider: officialProvider, ID: playerRowID + hex.EncodeToString(sum[:12]), Title: t.Title, Artist: t.Artist, DurationMS: t.DurationMS}}
	g.mu.Lock()
	defer g.mu.Unlock()
	if have, taken := g.tracks[id]; taken && !anotherPlayers(have.track) {
		return false
	}
	g.tracks[id] = ref
	if g.ids[refKey(ref)] == 0 {
		g.ids[refKey(ref)] = id
	}
	g.seq++
	g.trackSeen[id] = g.seq
	g.journal.track(id)
	g.scheduleSave()
	log.Printf("stream-sync: track=%d was added on another player; looking for it on the services here", id)
	return true
}

// alike reports whether two rows share their title or an artist: a DJ edits one of them now and then, not both.
func alike(a, b providers.Track) bool {
	if deemixclient.SearchTitle(a.Title) == deemixclient.SearchTitle(b.Title) {
		return true
	}
	theirs := artistNames(b)
	return slices.ContainsFunc(artistNames(a), func(n string) bool { return slices.Contains(theirs, n) })
}

// sameLength reports whether both lengths are known and the same to within a second. For a song of this player's own that is enough when
// neither title nor artist is the same: the DJ changed both, or the title alone where the service names no artist (a file's title is its
// name). r3 played such a row, and two songs hardly ever share an old number and the length.
func sameLength(a, b providers.Track) bool {
	off := a.DurationMS - b.DurationMS
	return a.DurationMS > 0 && b.DurationMS > 0 && max(off, -off) <= 1000
}

// artistNames are a row's artists, one by one: Engine keeps them in one field ("A & B").
func artistNames(t providers.Track) []string {
	names := strings.FieldsFunc(strings.ToLower(strings.Join(append([]string{t.Artist}, t.Artists...), ",")), func(r rune) bool { return strings.ContainsRune(",&;/", r) })
	for i := range names {
		names[i] = strings.TrimSpace(names[i])
	}
	return names
}

// trackRequest is the track Engine asks for when it loads one.
func trackRequest(method, clean string) (int64, bool) {
	rest, ok := strings.CutPrefix(clean, "/v1/tracks/")
	if !ok || method != http.MethodGet && method != http.MethodHead {
		return 0, false
	}
	number, endpoint, _ := strings.Cut(rest, "/")
	switch endpoint {
	case "", "playbackinfopostpaywall", "playbackinfopostpaywall/v4", "streamurl":
	default:
		return 0, false
	}
	id, err := strconv.ParseInt(number, 10, 64)
	return id, err == nil
}

// tidalRow clears a load that goes to TIDAL. The number is none of this gateway's, but a drive can hold rows that another player's gateway
// numbered: when the libraries on this deck know the row, TIDAL's track must be that song. With TIDAL open the row is TIDAL's nearly
// always: there only a track of another title and another artist is refused, and a slow or missing answer refuses nothing.
func (g *tidalGateway) tidalRow(ctx context.Context, id int64, tidalOpen bool) error {
	g.mu.Lock()
	cleared := g.slotLoads[id]
	g.mu.Unlock()
	if cleared {
		return nil
	}
	rows := g.libraryRows(ctx, id)
	if len(rows) == 0 {
		return nil
	}
	if tidalOpen {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	var v tidalTrack
	country, err := g.tidalCountry(ctx)
	if err == nil {
		err = g.tidalGet(ctx, "/v1/tracks/"+strconv.FormatInt(id, 10), url.Values{"countryCode": {country}}, &v)
	}
	if err != nil {
		if tidalOpen {
			return nil // Engine's own request gets TIDAL's answer
		}
		return err
	}
	for _, row := range rows {
		if row.DurationMS <= 0 {
			row.DurationMS = v.Duration * 1000
		}
		if v.ID == id && (v.is(row) || tidalOpen && alike(v.track(), row)) {
			return nil
		}
	}
	return errOtherSong
}

// libraryRows are the tracks this deck's libraries and drives hold under a number of the TIDAL slot. Read-only, one indexed query each.
func (g *tidalGateway) libraryRows(ctx context.Context, id int64) []providers.Track {
	if g.s.shadow == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dir := filepath.Join(g.s.shadow.dataRoot, "AppDataUser/AIR Music Technology/Engine/Engine Library/Database2")
	files := []string{filepath.Join(dir, "stm.db")}
	for _, mdb := range streamedRowLibraries(g.s.shadow.dataRoot, g.s.shadow.mediaRoot) {
		files = append(files, mdb, filepath.Join(filepath.Dir(mdb), "hm.db"))
	}
	var out []providers.Track
	for _, file := range files {
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			continue
		}
		db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: file}).String()+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(500)")
		if err != nil {
			continue
		}
		rows, err := db.QueryContext(ctx, `SELECT title, COALESCE(artist, ''), COALESCE(length, 0) FROM Track WHERE uri = ? AND title <> '' LIMIT 8`,
			streamingTrackURI+strconv.FormatInt(id, 10))
		for err == nil && rows.Next() {
			var t providers.Track
			if rows.Scan(&t.Title, &t.Artist, &t.DurationMS) == nil {
				t.DurationMS *= 1000
				out = append(out, t)
			}
		}
		if rows != nil {
			rows.Close()
		}
		db.Close()
	}
	return out
}

// tidalSignInNotice answers a load that needs a new TIDAL sign-in while another service is open. TIDAL's 401 would sign Engine out of
// the slot, which the open service uses too, and take the tracks off the decks (#336 S10, #224); a 403 only shows its message.
func (g *tidalGateway) tidalSignInNotice(w http.ResponseWriter) {
	g.loadNotice(w, "TIDAL needs a new sign-in on this deck. Open TIDAL in Sources.",
		"TIDAL 需要在本机重新登录。请在音源列表打开 TIDAL。", "TIDAL 需要在本機重新登入。請在音源列表開啟 TIDAL。",
		"TIDAL necesita que inicies sesión de nuevo en este equipo. Abre TIDAL en Fuentes.")
}

// loadNotice answers a load with a sentence for the DJ, in the deck's language.
func (g *tidalGateway) loadNotice(w http.ResponseWriter, msg, hans, hant, es string) {
	switch g.uiLang() {
	case "zh-Hans":
		msg = hans
	case "zh-Hant":
		msg = hant
	case "es":
		msg = es
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	json.NewEncoder(w).Encode(map[string]any{"status": http.StatusForbidden, "subStatus": 5002, "userMessage": msg, "error": msg})
}

// failTidalLoad answers a load that gets no track, never with a 401.
func (g *tidalGateway) failTidalLoad(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errTidalSignIn):
		g.tidalSignInNotice(w)
	case errors.Is(err, errAnotherPlayer):
		g.loadNotice(w, "This track was added on another player. Open it from its service on this deck.",
			"此曲目是在另一台播放器上添加的。请在本机从它的音源打开。", "此曲目是在另一台播放器上加入的。請在本機從它的音源開啟。",
			"Esta pista se añadió en otro reproductor. Ábrela desde su servicio en este equipo.")
	case errors.Is(err, errOtherSong), errors.Is(err, errTidalNoTrack):
		fail(w, http.StatusNotFound, errors.New("track not found; browse it on the deck first"))
	default:
		fail(w, http.StatusBadGateway, errors.New("could not reach TIDAL"))
	}
}

// trackInfoWriter keeps a refusal of the first request of a load, "/v1/tracks/<number>", from Engine. Engine 5.4.0 reads a 403, 502 or 503
// with a JSON body there as a track: it loads whatever number is in its memory, which TIDAL may have a song for, and writes that number
// over the DJ's row (seen in the real Engine: 0, 8, 114, 512). It takes a 404, a 401 and an empty 500 for what they are. So a row that a
// library here knows answers for itself, and the load's next request, playbackinfopostpaywall, gets the refusal: there Engine shows it.
type trackInfoWriter struct {
	http.ResponseWriter
	row           func() any // nil when no library knows the track
	wrote, refuse bool
}

func (w *trackInfoWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *trackInfoWriter) WriteHeader(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if code < 400 || code == http.StatusNotFound || code == http.StatusUnauthorized {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.refuse = true
	for _, k := range []string{"Content-Length", "Content-Encoding", "Content-Type", "ETag"} {
		w.Header().Del(k)
	}
	switch row := w.row(); {
	case row != nil:
		respond(w.ResponseWriter, row)
	case code == http.StatusForbidden:
		w.Header().Set("Content-Type", "application/json")
		w.ResponseWriter.WriteHeader(http.StatusNotFound)
		io.WriteString(w.ResponseWriter, `{"status":404,"subStatus":2001,"userMessage":"Track not found"}`)
	default:
		w.Header().Set("Content-Length", "0")
		w.ResponseWriter.WriteHeader(http.StatusInternalServerError)
	}
}

func (w *trackInfoWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.refuse {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// libraryTrack is a track as a library here knows it, nil when none does.
func (g *tidalGateway) libraryTrack(ctx context.Context, id int64) any {
	rows := g.libraryRows(context.WithoutCancel(ctx), id)
	if len(rows) == 0 {
		return nil
	}
	return g.trackJSON(id, rows[0])
}

// signedOut reports whether resp is a 401 that would sign Engine out. The body stays readable.
func signedOut(resp *http.Response) (bool, error) {
	if resp.StatusCode != http.StatusUnauthorized {
		return false, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	resp.Body.Close()
	if err != nil || len(b) > 65536 {
		return false, errTidalTransient
	}
	resp.Body = io.NopCloser(bytes.NewReader(b))
	return isTidalSessionLogout401(b), nil
}

// tidalListRequest reports whether TIDAL's answer can list tracks to Engine.
func tidalListRequest(method, clean string) bool {
	if _, load := trackRequest(method, clean); load || method != http.MethodGet {
		return false
	}
	return strings.HasPrefix(clean, "/v1/")
}

// noteTidalList reads along as a list of TIDAL's passes to Engine, and marks the numbers in it that the gateway gave out too as TIDAL's
// (ownRow), until a list of the gateway's shows them again (rowJSON). The list itself is neither held back nor changed.
func (g *tidalGateway) noteTidalList(resp *http.Response) {
	g.mu.Lock()
	none := len(g.tracks) == 0
	g.mu.Unlock()
	if !none {
		readAlong(resp, g.markTidalRows)
	}
}

// readAlong gives read an answer of TIDAL's once all of it has passed to Engine, and whether it is packed (unpacked opens it). An answer
// that is cut short, longer than maxListBytes, no JSON or packed in another way than gzip is not read.
func readAlong(resp *http.Response, read func(b []byte, zipped bool)) {
	encoding := resp.Header.Get("Content-Encoding")
	if resp.StatusCode != http.StatusOK || resp.Body == nil || !strings.Contains(resp.Header.Get("Content-Type"), "json") || encoding != "" && encoding != "gzip" {
		return
	}
	resp.Body = &listReader{ReadCloser: resp.Body, done: func(b []byte) { read(b, encoding == "gzip") }}
}

func unpacked(b []byte, zipped bool) []byte {
	if !zipped {
		return b
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	if b, err = io.ReadAll(io.LimitReader(z, maxListBytes)); err != nil {
		return nil
	}
	return b
}

type listReader struct {
	io.ReadCloser
	seen []byte
	done func([]byte)
}

func (l *listReader) Read(p []byte) (int, error) {
	n, err := l.ReadCloser.Read(p)
	if l.done != nil {
		if len(l.seen)+n > maxListBytes {
			l.seen, l.done = nil, nil
			return n, err
		}
		l.seen = append(l.seen, p[:n]...)
		if err == io.EOF {
			l.done(l.seen)
			l.seen, l.done = nil, nil
		}
	}
	return n, err
}

// tidalListItem is a track, or a playlist's entry around one. Albums, artists and videos number their own: only a track has both fields.
type tidalListItem struct {
	ID                        int64
	TrackNumber, AudioQuality json.RawMessage
	Item                      *tidalListItem
}

func (g *tidalGateway) markTidalRows(b []byte, zipped bool) {
	if b = unpacked(b, zipped); b == nil {
		return
	}
	var list struct {
		Items  []tidalListItem
		Tracks struct{ Items []tidalListItem } // a search
	}
	json.Unmarshal(b, &list) // a field of another type (an album's, a playlist's) leaves the rest
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, v := range append(list.Items, list.Tracks.Items...) {
		if v.Item != nil {
			v = *v.Item
		}
		if _, ours := g.tracks[v.ID]; !ours || v.TrackNumber == nil || v.AudioQuality == nil {
			continue
		}
		if g.tidalRows == nil {
			g.tidalRows = map[int64]int64{}
		}
		g.seq++
		g.tidalRows[v.ID] = g.seq
	}
	evict(g.tidalRows, maxTidalRows, func(int64) {})
}
