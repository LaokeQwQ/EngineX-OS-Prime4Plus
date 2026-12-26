package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/Cd1s/EngineX-OS/internal/redirect"
)

// DeezerProfile is a selectable profile on a Deezer account (e.g. a Family sub-profile).
type DeezerProfile struct {
	ID   string
	Name string
}

type Deezer struct {
	BaseURL string
	mu      sync.RWMutex
	UserID  string
	// ARL is the owner's Deezer login cookie, kept with the linked profile.
	ARL string
	// GatewayURL overrides https://www.deezer.com in tests.
	GatewayURL string
	HTTP       *http.Client
	mu         sync.Mutex
}

// SetUserID updates the active Deezer user ID safely under d.mu.
func (d *Deezer) SetUserID(id string) {
	d.mu.Lock()
	d.UserID = id
	d.mu.Unlock()
}

func (d *Deezer) userID() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.UserID
}

var (
	deezerUserRefs = []*regexp.Regexp{
		regexp.MustCompile(`/profile/(\d{1,20})`),
		regexp.MustCompile(`\buser-(\d{1,20})`),
		regexp.MustCompile(`[?&]host=(\d{1,20})`),
	}
	deezerPlaylistRef = regexp.MustCompile(`/playlist/(\d{1,20})`)
	deezerUserID      = regexp.MustCompile(`^\d{1,20}$`)
	deezerARL         = regexp.MustCompile(`^[0-9A-Za-z]{32,512}$`)
	deezerPictureHash = regexp.MustCompile(`^[0-9A-Za-z_-]{8,128}$`)
)

// Short links only ever lead here; nothing else is fetched on a phone's say-so.
var deezerLinkHosts = map[string]bool{"link.deezer.com": true, "deezer.page.link": true, "dzr.page.link": true, "www.deezer.com": true, "deezer.com": true}

// SetOwner updates the linked profile ID and ARL cookie safely.
func (d *Deezer) SetOwner(userID, arl string) {
	d.mu.Lock()
	d.UserID = userID
	d.ARL = arl
	d.mu.Unlock()
}

func (d *Deezer) owner() (userID, arl string) {
	d.mu.Lock()
	userID, arl = d.UserID, d.ARL
	d.mu.Unlock()
	return userID, arl
}

// Ready reports whether this Deezer provider has a linked profile ID or login cookie.
func (d *Deezer) Ready() bool {
	userID, arl := d.owner()
	return userID != "" || arl != ""
}

// CacheNamespace scopes cached browse/search entries to the current owner without
// exposing the raw ARL cookie.
func (d *Deezer) CacheNamespace() string {
	userID, arl := d.owner()
	if arl == "" {
		return userID
	}
	sum := sha256.Sum256([]byte(arl))
	return userID + ":" + hex.EncodeToString(sum[:8])
}

// IsDeezerUserID reports whether s has the form of a positive Deezer user ID.
func IsDeezerUserID(s string) bool {
	return deezerUserID.MatchString(s) && strings.Trim(s, "0") != ""
}

func (d *Deezer) deezerRef(ctx context.Context, s string) string {
	if decoded, err := url.QueryUnescape(s); err == nil {
		s = decoded
	}
	for _, re := range deezerUserRefs {
		if m := re.FindStringSubmatch(s); m != nil && IsDeezerUserID(m[1]) {
			return m[1]
		}
	}
	if m := deezerPlaylistRef.FindStringSubmatch(s); m != nil {
		var p struct {
			Creator struct {
				ID int64 `json:"id"`
			} `json:"creator"`
		}
		if d.get(ctx, "/playlist/"+m[1], nil, &p) == nil && p.Creator.ID > 0 {
			return strconv.FormatInt(p.Creator.ID, 10)
		}
	}
	return ""
}

// ResolveUser finds the user ID in an ID, a profile or playlist link, or a
// short link, whose redirects are followed only within Deezer's own hosts.
func (d *Deezer) ResolveUser(ctx context.Context, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if IsDeezerUserID(raw) {
		return raw, nil
	}
	if id := d.deezerRef(ctx, raw); id != "" {
		return id, nil
	}
	c := *client(d.HTTP)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	next, err := url.Parse(raw)
	for hop := 0; err == nil && hop < 6; hop++ {
		if next.Scheme != "https" || next.User != nil || !deezerLinkHosts[next.Hostname()] {
			break
		}
		req, e := http.NewRequestWithContext(ctx, "GET", next.String(), nil)
		if e != nil {
			break
		}
		resp, e := c.Do(req)
		if e != nil {
			return "", errors.New("deezer: could not open the link")
		}
		resp.Body.Close()
		location, e := resp.Location()
		if e != nil {
			break
		}
		if location.Scheme != "https" || location.User != nil || !deezerLinkHosts[location.Hostname()] {
			break
		}
		if id := d.deezerRef(ctx, location.String()); id != "" {
			return id, nil
		}
		next = location
	}
	return "", errors.New("deezer: no user ID in that link")
}

type gwID string

func (id *gwID) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*id = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*id = gwID(strings.TrimSpace(s))
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*id = gwID(n.String())
	return nil
}

type gwInt int64

func (n *gwInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*n = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if s == "" {
			*n = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*n = gwInt(v)
		return nil
	}
	v, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return err
	}
	*n = gwInt(v)
	return nil
}

func (d *Deezer) gatewayBase() string {
	if d.GatewayURL != "" {
		return d.GatewayURL
	}
	return "https://www.deezer.com"
}

func (d *Deezer) useGateway(arl string) bool {
	if !deezerARL.MatchString(arl) {
		return false
	}
	// Mock tests that configure only BaseURL without GatewayURL must stay offline on BaseURL.
	if d.BaseURL != "" && d.GatewayURL == "" {
		return false
	}
	return true
}

func (d *Deezer) gatewayClient(arl string) (*http.Client, error) {
	gwURL, err := url.Parse(d.gatewayBase())
	if err != nil || gwURL.Scheme == "" || gwURL.Host == "" {
		return nil, errors.New("deezer: invalid gateway URL")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	jar.SetCookies(gwURL, []*http.Cookie{{Name: "arl", Value: arl, Path: "/"}})
	hc := *client(d.HTTP)
	var origRedirect func(*http.Request, []*http.Request) error
	if d.HTTP != nil {
		origRedirect = d.HTTP.CheckRedirect
	}
	hc.Jar = jar
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := redirect.SameOrigin(req, via); err != nil {
			return err
		}
		if origRedirect != nil {
			return origRedirect(req, via)
		}
		return nil
	}
	return &hc, nil
}

func (d *Deezer) gwPost(ctx context.Context, hc *http.Client, method, apiToken string, body any, out any) error {
	if apiToken == "" {
		apiToken = "null"
	}
	q := url.Values{"method": {method}, "input": {"3"}, "api_version": {"1.0"}, "api_token": {apiToken}}
	var payload []byte
	if body == nil {
		payload = []byte("{}")
	} else {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	var env struct {
		Error   json.RawMessage `json:"error"`
		Results json.RawMessage `json:"results"`
	}
	if err := JSON(ctx, hc, "POST", endpoint(d.gatewayBase(), "/ajax/gw-light.php", q), bytes.NewReader(payload), http.Header{"Content-Type": {"application/json"}}, &env); err != nil {
		return err
	}
	if errMsg := bytes.TrimSpace(env.Error); len(errMsg) > 0 && string(errMsg) != "null" && string(errMsg) != "[]" && string(errMsg) != "{}" {
		return errors.New("deezer: gateway API rejected request")
	}
	if out == nil {
		return nil
	}
	res := bytes.TrimSpace(env.Results)
	if len(res) == 0 || string(res) == "null" {
		return errors.New("deezer: empty gateway response")
	}
	if err := json.Unmarshal(res, out); err != nil {
		return errors.New("deezer: invalid gateway JSON response")
	}
	return nil
}

type gwUserData struct {
	CheckForm string `json:"checkForm"`
	User      struct {
		ID           gwID   `json:"USER_ID"`
		BlogName     string `json:"BLOG_NAME"`
		MultiAccount struct {
			Enabled      bool `json:"ENABLED"`
			IsSubAccount bool `json:"IS_SUB_ACCOUNT"`
		} `json:"MULTI_ACCOUNT"`
	} `json:"USER"`
}

func (d *Deezer) gatewayUserSession(ctx context.Context, arl string) (*http.Client, gwUserData, error) {
	if !deezerARL.MatchString(arl) {
		return nil, gwUserData{}, errors.New("deezer: malformed arl")
	}
	hc, err := d.gatewayClient(arl)
	if err != nil {
		return nil, gwUserData{}, err
	}
	var ud gwUserData
	if err := d.gwPost(ctx, hc, "deezer.getUserData", "null", nil, &ud); err != nil {
		return nil, gwUserData{}, err
	}
	if !IsDeezerUserID(string(ud.User.ID)) {
		return nil, gwUserData{}, errors.New("deezer: arl is not logged in")
	}
	return hc, ud, nil
}

// IdentifyARLProfiles asks Deezer whose login cookie this is (never echoing it)
// and, for Family master accounts, lists selectable child profiles via getChildAccounts.
func (d *Deezer) IdentifyARLProfiles(ctx context.Context, arl string) (string, []DeezerProfile, error) {
	hc, ud, err := d.gatewayUserSession(ctx, arl)
	if err != nil {
		return "", nil, err
	}
	id := string(ud.User.ID)
	primary := []DeezerProfile{{ID: id, Name: strings.TrimSpace(ud.User.BlogName)}}
	if !ud.User.MultiAccount.Enabled || ud.User.MultiAccount.IsSubAccount || ud.CheckForm == "" {
		return id, primary, nil
	}
	var children []struct {
		ID          gwID   `json:"USER_ID"`
		BlogName    string `json:"BLOG_NAME"`
		ExtraFamily struct {
			IsLoggableAs bool `json:"IS_LOGGABLE_AS"`
		} `json:"EXTRA_FAMILY"`
	}
	if err := d.gwPost(ctx, hc, "deezer.getChildAccounts", ud.CheckForm, nil, &children); err != nil {
		return id, primary, nil
	}
	seen := make(map[string]bool, len(children))
	profiles := make([]DeezerProfile, 0, len(children))
	for _, c := range children {
		cid := string(c.ID)
		if !c.ExtraFamily.IsLoggableAs || !IsDeezerUserID(cid) || seen[cid] {
			continue
		}
		seen[cid] = true
		profiles = append(profiles, DeezerProfile{ID: cid, Name: strings.TrimSpace(c.BlogName)})
	}
	if len(profiles) == 0 {
		return id, primary, nil
	}
	return id, profiles, nil
}

// IdentifyARL asks Deezer whose login cookie this is, and never echoes it.
func (d *Deezer) IdentifyARL(ctx context.Context, arl string) (string, error) {
	_, ud, err := d.gatewayUserSession(ctx, arl)
	if err != nil {
		return "", err
	}
	return string(ud.User.ID), nil
}

type dzTrack struct {
	Contributors []struct {
		Name string `json:"name"`
	} `json:"contributors"`
	ID       int64   `json:"id"`
	Title    string  `json:"title"`
	Duration int64   `json:"duration"`
	ISRC     string  `json:"isrc"`
	BPM      float64 `json:"bpm"`
	Preview  string  `json:"preview"`
	Artist   struct {
		Name string `json:"name"`
	} `json:"artist"`
	Album struct {
		Title    string `json:"title"`
		CoverBig string `json:"cover_big"`
	} `json:"album"`
}

func (t dzTrack) track() Track {
	artists := []string{}
	seen := map[string]bool{}
	for _, a := range append([]struct {
		Name string `json:"name"`
	}{t.Artist}, t.Contributors...) {
		if a.Name != "" && !seen[a.Name] {
			artists = append(artists, a.Name)
			seen[a.Name] = true
		}
	}
	return Track{ID: strconv.FormatInt(t.ID, 10), Title: t.Title, Artist: strings.Join(artists, ", "), Artists: artists, Album: t.Album.Title, ISRC: t.ISRC, DurationMS: t.Duration * 1000, Provider: "deezer", BPM: t.BPM, Preview: t.Preview, CoverURL: t.Album.CoverBig}
}
func (d *Deezer) base() string {
	if d.BaseURL != "" {
		return d.BaseURL
	}
	return "https://api.deezer.com"
}
func (d *Deezer) get(ctx context.Context, path string, q url.Values, out any) error {
	var raw json.RawMessage
	if err := JSON(ctx, d.HTTP, "GET", endpoint(d.base(), path, q), nil, nil, &raw); err != nil {
		return err
	}
	var check struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &check) == nil && len(check.Error) > 0 && string(check.Error) != "null" {
		return errors.New("deezer: API rejected request")
	}
	return json.Unmarshal(raw, out)
}

type gwFloat float64

func (f *gwFloat) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		*f = gwFloat(v)
		return nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return err
	}
	*f = gwFloat(v)
	return nil
}

type gwSong struct {
	ID         gwID   `json:"SNG_ID"`
	Title      string `json:"SNG_TITLE"`
	Version    string `json:"VERSION"`
	ArtistName string `json:"ART_NAME"`
	Artists    []struct {
		Name string `json:"ART_NAME"`
	} `json:"ARTISTS"`
	AlbumTitle string  `json:"ALB_TITLE"`
	AlbPicture string  `json:"ALB_PICTURE"`
	ISRC       string  `json:"ISRC"`
	Duration   gwInt   `json:"DURATION"`
	BPM        gwFloat `json:"BPM"`
	Media      []struct {
		Type string `json:"TYPE"`
		Href string `json:"HREF"`
	} `json:"MEDIA"`
}

func (s gwSong) track() (Track, bool) {
	id := string(s.ID)
	// Personal MP3s use negative SNG_IDs and cannot be streamed via Deezer APIs.
	if !IsDeezerUserID(id) {
		return Track{}, false
	}
	title := strings.TrimSpace(s.Title)
	if ver := strings.TrimSpace(s.Version); ver != "" && !strings.Contains(title, ver) {
		if title != "" {
			title += " " + ver
		} else {
			title = ver
		}
	}
	artists := []string{}
	seen := map[string]bool{}
	if name := strings.TrimSpace(s.ArtistName); name != "" {
		artists = append(artists, name)
		seen[name] = true
	}
	for _, a := range s.Artists {
		if name := strings.TrimSpace(a.Name); name != "" && !seen[name] {
			artists = append(artists, name)
			seen[name] = true
		}
	}
	var cover string
	if deezerPictureHash.MatchString(s.AlbPicture) {
		cover = "https://cdn-images.dzcdn.net/images/cover/" + s.AlbPicture + "/500x500-000000-80-0-0.jpg"
	}
	var preview string
	for _, m := range s.Media {
		if strings.HasPrefix(m.Href, "https://") {
			preview = m.Href
			break
		}
	}
	return Track{
		ID:         id,
		Title:      title,
		Artist:     strings.Join(artists, ", "),
		Artists:    artists,
		Album:      strings.TrimSpace(s.AlbumTitle),
		ISRC:       strings.TrimSpace(s.ISRC),
		DurationMS: int64(s.Duration) * 1000,
		Provider:   "deezer",
		BPM:        float64(s.BPM),
		Preview:    preview,
		CoverURL:   cover,
	}, true
}

func (d *Deezer) publicPlaylists(ctx context.Context, userID string) ([]Playlist, error) {
	return collectPages(ctx, deezerPages, 100, 1000, func(page int) (listPage[Playlist], error) {
		var r struct {
			Data []struct {
				ID    int64
				Title string
				Count int `json:"nb_tracks"`
			}
			Next  string
			Total int
		}
		err := d.get(ctx, "/user/"+url.PathEscape(userID)+"/playlists", url.Values{"index": {strconv.Itoa(page * 100)}, "limit": {"100"}}, &r)
		out := listPage[Playlist]{more: r.Next != "", total: r.Total}
		for _, p := range r.Data {
			out.items = append(out.items, Playlist{strconv.FormatInt(p.ID, 10), p.Title, p.Count})
		}
		return out, err
	})
}

func (d *Deezer) gatewayPlaylists(ctx context.Context, userID, arl string) ([]Playlist, error) {
	hc, ud, err := d.gatewayUserSession(ctx, arl)
	if err != nil {
		return nil, err
	}
	if userID == "" {
		userID = string(ud.User.ID)
	}
	var resp struct {
		Tab struct {
			Playlists struct {
				Data []struct {
					ID     gwID   `json:"PLAYLIST_ID"`
					Title  string `json:"TITLE"`
					NbSong gwInt  `json:"NB_SONG"`
				} `json:"data"`
			} `json:"playlists"`
		} `json:"TAB"`
	}
	if err := d.gwPost(ctx, hc, "deezer.pageProfile", ud.CheckForm, map[string]any{
		"USER_ID": userID,
		"tab":     "playlists",
		"nb":      200,
	}, &resp); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(resp.Tab.Playlists.Data))
	out := make([]Playlist, 0, len(resp.Tab.Playlists.Data))
	for _, p := range resp.Tab.Playlists.Data {
		pid := string(p.ID)
		if !IsDeezerUserID(pid) || seen[pid] {
			continue
		}
		seen[pid] = true
		out = append(out, Playlist{ID: pid, Title: p.Title, Count: int(p.NbSong)})
	}
	return out, nil
}

func mergePlaylists(primary, secondary []Playlist) []Playlist {
	out := make([]Playlist, 0, len(primary)+len(secondary))
	idx := make(map[string]int, len(primary))
	for _, p := range primary {
		if _, ok := idx[p.ID]; ok {
			continue
		}
		idx[p.ID] = len(out)
		out = append(out, p)
	}
	for _, p := range secondary {
		if i, ok := idx[p.ID]; ok {
			if out[i].Title == "" {
				out[i].Title = p.Title
			}
			if out[i].Count == 0 && p.Count > 0 {
				out[i].Count = p.Count
			}
			continue
		}
		idx[p.ID] = len(out)
		out = append(out, p)
	}
	return out
}

func (d *Deezer) Playlists(ctx context.Context) ([]Playlist, error) {
	userID, arl := d.owner()
	if d.useGateway(arl) {
		if (d.BaseURL == "" && d.GatewayURL != "") || userID == "" {
			return d.gatewayPlaylists(ctx, userID, arl)
		}
		// Both are always asked, so at the same time: on a line without internet each waits ten seconds for nothing (#570).
		var pubLists []Playlist
		var pubErr error
		public := make(chan struct{})
		go func() {
			defer close(public)
			pubLists, pubErr = d.publicPlaylists(ctx, userID)
		}()
		gwLists, gwErr := d.gatewayPlaylists(ctx, userID, arl)
		<-public
		if gwErr == nil {
			if pubErr != nil || len(pubLists) == 0 {
				return gwLists, nil
			}
			return mergePlaylists(gwLists, pubLists), nil
		}
		if pubErr == nil && len(pubLists) > 0 {
			return pubLists, nil
		}
		return nil, gwErr
	}
	if userID == "" {
		return nil, errors.New("deezer: set a public user ID or open a playlist ID")
	}
	return d.publicPlaylists(ctx, userID)
}

func (d *Deezer) publicTracks(ctx context.Context, id string) ([]Track, error) {
	return collectPages(ctx, deezerPages, 100, 1000, func(page int) (listPage[Track], error) {
		var r struct {
			Data  []dzTrack
			Next  string
			Total int
		}
		err := d.get(ctx, "/playlist/"+url.PathEscape(id)+"/tracks", url.Values{"index": {strconv.Itoa(page * 100)}, "limit": {"100"}}, &r)
		out := listPage[Track]{more: r.Next != "", total: r.Total}
		for _, t := range r.Data {
			out.items = append(out.items, t.track())
		}
		return out, err
	})
}

func (d *Deezer) gatewayTracks(ctx context.Context, id, arl string) ([]Track, error) {
	hc, ud, err := d.gatewayUserSession(ctx, arl)
	if err != nil {
		return nil, err
	}
	const pageSize = 1000
	const maxTracks = 100000
	var out []Track
	for start := 0; start < maxTracks; {
		var resp struct {
			Songs struct {
				Data  []gwSong `json:"data"`
				Total gwInt    `json:"total"`
			} `json:"SONGS"`
		}
		if err := d.gwPost(ctx, hc, "deezer.pagePlaylist", ud.CheckForm, map[string]any{
			"PLAYLIST_ID": id,
			"lang":        "en",
			"header":      true,
			"tab":         0,
			"nb":          pageSize,
			"start":       start,
		}, &resp); err != nil {
			return out, err
		}
		for _, s := range resp.Songs.Data {
			if t, ok := s.track(); ok {
				out = append(out, t)
			}
		}
		got := len(resp.Songs.Data)
		total := int(resp.Songs.Total)
		if got == 0 || (total > 0 && start+got >= total) || (total == 0 && got < pageSize) {
			break
		}
		start += got
	}
	return out, nil
}

func (d *Deezer) Tracks(ctx context.Context, id string) ([]Track, error) {
	_, arl := d.owner()
	if d.useGateway(arl) && d.BaseURL == "" && d.GatewayURL != "" {
		return d.gatewayTracks(ctx, id, arl)
	}
	public, pubErr := d.publicTracks(ctx, id)
	if pubErr == nil && len(public) > 0 {
		return public, nil
	}
	if !d.useGateway(arl) {
		return public, pubErr
	}
	gwTracks, gwErr := d.gatewayTracks(ctx, id, arl)
	if gwErr != nil {
		if pubErr == nil {
			return public, nil
		}
		return nil, gwErr
	}
	return gwTracks, nil
}
func (d *Deezer) Search(ctx context.Context, query string) ([]Track, error) {
	var r struct{ Data []dzTrack }
	if err := d.get(ctx, "/search", url.Values{"q": {query}, "limit": {"100"}}, &r); err != nil {
		return nil, err
	}
	out := make([]Track, 0, len(r.Data))
	for _, t := range r.Data {
		out = append(out, t.track())
	}
	return out, nil
}
func (d *Deezer) ChartPlaylists(ctx context.Context) ([]Playlist, error) {
	var r struct {
		Data []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
			Count int    `json:"nb_tracks"`
		}
	}
	if err := d.get(ctx, "/chart/0/playlists", url.Values{"limit": {"10"}}, &r); err != nil {
		return nil, err
	}
	out := make([]Playlist, 0, len(r.Data))
	for _, v := range r.Data {
		out = append(out, Playlist{strconv.FormatInt(v.ID, 10), v.Title, v.Count})
	}
	return out, nil
}
func (d *Deezer) SearchPlaylists(ctx context.Context, query string) ([]Playlist, error) {
	var r struct {
		Data []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
			Count int    `json:"nb_tracks"`
		}
	}
	if err := d.get(ctx, "/search/playlist", url.Values{"q": {query}, "limit": {"25"}}, &r); err != nil {
		return nil, err
	}
	out := make([]Playlist, 0, len(r.Data))
	for _, v := range r.Data {
		out = append(out, Playlist{strconv.FormatInt(v.ID, 10), v.Title, v.Count})
	}
	return out, nil
}
func (d *Deezer) ByISRC(ctx context.Context, isrc string) (Track, error) {
	var t dzTrack
	err := d.get(ctx, "/track/isrc:"+url.PathEscape(isrc), nil, &t)
	if err != nil {
		return Track{}, err
	}
	if t.ID == 0 {
		return Track{}, fmt.Errorf("deezer: ISRC unavailable")
	}
	return t.track(), nil
}

func (d *Deezer) ByID(ctx context.Context, id string) (Track, error) {
	var t dzTrack
	if err := d.get(ctx, "/track/"+url.PathEscape(id), nil, &t); err != nil {
		return Track{}, err
	}
	if t.ID == 0 {
		return Track{}, errors.New("deezer: missing track")
	}
	return t.track(), nil
}
