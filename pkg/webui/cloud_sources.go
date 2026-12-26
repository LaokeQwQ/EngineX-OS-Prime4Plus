package webui

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/compat"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/providers"
	"golang.org/x/text/language"
)

func isCloud(name string) bool { return name == providers.OneDrive || name == providers.GoogleDrive }
func (s *Server) newCloud(name string, guest bool) (providers.Provider, error) {
	var transport http.RoundTripper
	if s.cfg.HTTP != nil {
		transport = s.cfg.HTTP.Transport
	}
	path := ""
	if !guest && s.cfg.StateDir != "" {
		path = filepath.Join(s.cfg.StateDir, name+"-owner.json")
	}
	return providers.NewCloudWithConfig(name, path, s.loadCloudAppConfig(), transport)
}

func (s *Server) cloudConfigPath() string {
	if s.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(s.cfg.StateDir, "cloud-config.json")
}

func (s *Server) loadCloudAppConfig() providers.CloudAppConfig {
	s.cloudCfgMu.Lock()
	defer s.cloudCfgMu.Unlock()
	cfg, err := providers.LoadCloudAppConfig(s.cloudConfigPath())
	if err != nil {
		return providers.CloudAppConfig{}
	}
	return cfg
}

// cloudConfigStatus reports effective OAuth readiness and non-secret values.
// googleDriveClientSecret is write-only and is never echoed in responses.
type cloudConfigStatus struct {
	OneDriveConfigured     bool   `json:"onedriveConfigured"`
	OneDriveClientID       string `json:"onedriveClientId"`
	OneDriveFromEnv        bool   `json:"onedriveFromEnv,omitempty"`
	GoogleDriveConfigured  bool   `json:"googleDriveConfigured"`
	GoogleDriveClientID    string `json:"googleDriveClientId"`
	GoogleDriveSecretSet   bool   `json:"googleDriveSecretSet"`
	GoogleDriveRedirectURI string `json:"googleDriveRedirectUri"`
	GoogleDriveFromEnv     bool   `json:"googleDriveFromEnv,omitempty"`
}

func (s *Server) cloudConfigView() cloudConfigStatus {
	persisted := s.loadCloudAppConfig()
	effective := providers.ResolvedCloudAppConfig(persisted)
	return cloudConfigStatus{
		OneDriveConfigured:     providers.CloudConfiguredWith(providers.OneDrive, persisted),
		OneDriveClientID:       effective.OneDriveClientID,
		OneDriveFromEnv:        strings.TrimSpace(os.Getenv("ENGINEX_ONEDRIVE_CLIENT_ID")) != "",
		GoogleDriveConfigured:  providers.CloudConfiguredWith(providers.GoogleDrive, persisted),
		GoogleDriveClientID:    effective.GoogleDriveClientID,
		GoogleDriveSecretSet:   effective.GoogleDriveClientSecret != "",
		GoogleDriveRedirectURI: effective.GoogleDriveRedirectURI,
		GoogleDriveFromEnv:     strings.TrimSpace(os.Getenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID")) != "" || strings.TrimSpace(os.Getenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET")) != "" || strings.TrimSpace(os.Getenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI")) != "",
	}
}

func (s *Server) cloudConfigGet(w http.ResponseWriter, r *http.Request) {
	respond(w, s.cloudConfigView())
}

type cloudConfigInput struct {
	OneDriveClientID        *string `json:"onedriveClientId,omitempty"`
	GoogleDriveClientID     *string `json:"googleDriveClientId,omitempty"`
	GoogleDriveClientSecret *string `json:"googleDriveClientSecret,omitempty"`
	GoogleDriveRedirectURI  *string `json:"googleDriveRedirectUri,omitempty"`
	ClearOneDrive           bool    `json:"clearOneDrive,omitempty"`
	ClearGoogleDrive        bool    `json:"clearGoogleDrive,omitempty"`
	ClearGoogleDriveSecret  bool    `json:"clearGoogleDriveSecret,omitempty"`
}

func (s *Server) cloudConfigPost(w http.ResponseWriter, r *http.Request) {
	var in cloudConfigInput
	if !input(w, r, &in) {
		return
	}
	path := s.cloudConfigPath()
	if path == "" {
		fail(w, http.StatusServiceUnavailable, errors.New("cloud: state directory unavailable"))
		return
	}
	var oneID, gID, gSecret, gRedirect string
	if in.OneDriveClientID != nil {
		oneID = strings.TrimSpace(*in.OneDriveClientID)
		if !providers.ValidCloudField(oneID) {
			fail(w, http.StatusBadRequest, errors.New("cloud: invalid OneDrive client ID"))
			return
		}
	}
	if in.GoogleDriveClientID != nil {
		gID = strings.TrimSpace(*in.GoogleDriveClientID)
		if !providers.ValidCloudField(gID) {
			fail(w, http.StatusBadRequest, errors.New("cloud: invalid Google Drive client ID"))
			return
		}
	}
	if in.GoogleDriveClientSecret != nil {
		gSecret = strings.TrimSpace(*in.GoogleDriveClientSecret)
		if !providers.ValidCloudField(gSecret) {
			fail(w, http.StatusBadRequest, errors.New("cloud: invalid Google Drive client secret"))
			return
		}
	}
	if in.GoogleDriveRedirectURI != nil {
		gRedirect = strings.TrimSpace(*in.GoogleDriveRedirectURI)
		if gRedirect != "" && !providers.ValidGoogleDriveRedirectURI(gRedirect) {
			fail(w, http.StatusBadRequest, errors.New("cloud: googleDriveRedirectUri must be an exact https://<host>/oauth/google/callback URL"))
			return
		}
	}

	endMut := s.beginUIMutation()
	committed := false
	defer func() { endMut(committed) }()

	s.cloudCfgMu.Lock()
	prev, _ := providers.LoadCloudAppConfig(path)
	prevEff := providers.ResolvedCloudAppConfig(prev)
	next := prev

	if in.ClearOneDrive {
		next.OneDriveClientID = ""
	} else if in.OneDriveClientID != nil {
		next.OneDriveClientID = oneID
	}

	if in.ClearGoogleDrive {
		next.GoogleDriveClientID = ""
		next.GoogleDriveClientSecret = ""
		next.GoogleDriveRedirectURI = ""
	} else {
		clientIDChanged := false
		if in.GoogleDriveClientID != nil {
			clientIDChanged = prev.GoogleDriveClientID != "" && gID != prev.GoogleDriveClientID
			next.GoogleDriveClientID = gID
		}
		if in.GoogleDriveRedirectURI != nil {
			next.GoogleDriveRedirectURI = gRedirect
		}
		switch {
		case in.ClearGoogleDriveSecret:
			next.GoogleDriveClientSecret = ""
		case in.GoogleDriveClientSecret != nil && gSecret != "":
			next.GoogleDriveClientSecret = gSecret
		case in.GoogleDriveClientID != nil && gID == "":
			next.GoogleDriveClientSecret = ""
		case clientIDChanged:
			next.GoogleDriveClientSecret = ""
		}
	}

	var saveErr error
	if next == (providers.CloudAppConfig{}) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			saveErr = err
		}
	} else {
		saveErr = providers.SaveCloudAppConfig(path, next)
	}
	nextEff := providers.ResolvedCloudAppConfig(next)
	s.cloudCfgMu.Unlock()

	if saveErr != nil {
		fail(w, http.StatusInternalServerError, errors.New("cloud: could not save configuration"))
		return
	}

	oneChanged := prevEff.OneDriveClientID != nextEff.OneDriveClientID
	googleChanged := prevEff.GoogleDriveClientID != nextEff.GoogleDriveClientID ||
		prevEff.GoogleDriveClientSecret != nextEff.GoogleDriveClientSecret ||
		prevEff.GoogleDriveRedirectURI != nextEff.GoogleDriveRedirectURI
	if oneChanged || googleChanged {
		s.evictCloudSessions(oneChanged, googleChanged)
	}
	committed = true
	endMut(true)
	s.cloudConfigGet(w, r)
}

func (s *Server) evictCloudSessions(oneDrive, googleDrive bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cloudCfgGen++
	drop := func(kind string) {
		for id, v := range s.sessions {
			if v.Provider == kind {
				delete(s.sessions, id)
			}
		}
		delete(s.logins, kind)
	}
	if oneDrive {
		drop(providers.OneDrive)
	}
	if googleDrive {
		drop(providers.GoogleDrive)
	}
}

// A saved owner's token is never a fallback for a missing or expired guest.
func (s *Server) cloudFor(session, kind string, guest bool) *providers.Cloud {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.sessions[session]
	if v == nil || v.Guest != guest || v.Provider != kind || guest && !time.Now().Before(v.expires) {
		return nil
	}
	p, _ := v.p.(*providers.Cloud)
	return p
}
func (s *Server) cloudActive(t providers.Track) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.sessions {
		if v.Provider == t.Provider && (!v.Guest || time.Now().Before(v.expires)) {
			if p, ok := v.p.(*providers.Cloud); ok && p.Owns(t.ID) {
				return true
			}
		}
	}
	return false
}
func (j *Jobs) cloudAllowed(session string, t providers.Track, guest bool) bool {
	if !isCloud(t.Provider) {
		return true
	}
	if j.cloud == nil {
		return false
	}
	p := j.cloud(session, t.Provider, guest)
	return p != nil && p.Owns(t.ID)
}
func (j *Jobs) fromCloud(ctx context.Context, session string, t providers.Track, guest bool) (*deemixclient.Download, error) {
	if j.p.Deemix == nil || j.cloud == nil {
		return nil, providers.ErrCloudSignIn
	}
	p := j.cloud(session, t.Provider, guest)
	if p == nil {
		return nil, providers.ErrCloudSignIn
	}
	file, e := p.DownloadTrack(ctx, t.ID, j.p.Deemix.DownloadDir)
	if e != nil {
		return nil, e
	}
	return j.cloudDownload(file)
}
func (j *Jobs) cloudDownload(file string) (*deemixclient.Download, error) {
	ext := strings.ToLower(filepath.Ext(file))
	var q deemixclient.Quality
	switch ext {
	case ".flac", ".mp3", ".ogg":
		var err error
		q, err = deemixclient.Inspect(file)
		if err != nil {
			return nil, err
		}
		if q.Format != ext[1:] {
			return nil, errors.New("cloud: codec disagrees with suffix")
		}
	default:
		codec, _, err := providers.CloudCodec(j.p.Deemix.DownloadDir, filepath.Base(file))
		if err != nil {
			return nil, err
		}
		q = deemixclient.Quality{Format: ext[1:], Label: "[" + strings.ToUpper(ext[1:]) + "]"}
		switch codec {
		case "wav", "aiff":
			info, err := compat.AudioHeader(file)
			if err != nil {
				return nil, err
			}
			q.SampleRate, q.Bits, q.Lossless = info.SampleRate, info.BitDepth, true
		case "alac":
			q.Lossless = true
			q.Label = "[ALAC]"
		}
	}
	j.p.Deemix.Trim(file)
	return &deemixclient.Download{Path: file, Quality: q}, nil
}

// Engine decodes these formats natively; this Go analyzer does not. Import a
// real unanalyzed library row and leave its analysis to Engine on the deck.
func (j *Jobs) cloudMetadataImport(ctx context.Context, v Job, dl *deemixclient.Download) error {
	lib, ok := j.p.Library.(interface {
		Root() string
		ImportCloudUnanalyzed(context.Context, analyzer.Import, os.FileInfo) (int64, error)
	})
	if !ok {
		return errors.New("library does not support native cloud formats")
	}
	j.importMu.Lock()
	defer j.importMu.Unlock()
	held, release, err := enginedb.HoldForEdit(ctx, lib.Root())
	if err != nil {
		return err
	}
	defer release()
	if !j.cloudAllowed(v.SessionID, v.Track, v.Playlist == providers.GuestPlaylist) {
		return providers.ErrCloudSignIn
	}
	f, st, err := providers.OpenCloudAudio(j.p.Deemix.DownloadDir, filepath.Base(dl.Path))
	if err != nil {
		return err
	}
	defer f.Close()
	id, err := lib.ImportCloudUnanalyzed(held, analyzer.Import{Path: dl.Path, Title: v.Track.Title, Artist: v.Track.Artist, Album: v.Track.Album, Format: dl.Quality.Format, Comment: dl.Quality.Label, Playlist: v.Playlist}, st)
	if err == nil {
		j.update(v.ID, func(v *Job) { v.State = "done"; v.Progress = 1; v.TrackID = id; v.Quality = dl.Quality.Label })
	}
	return err
}

func (s *Server) cloudLogin(w http.ResponseWriter, r *http.Request, v *Session, p *providers.Cloud) {
	d, e := s.beginCloud(r.Context(), v, p)
	if e != nil {
		fail(w, 502, e)
		return
	}
	respond(w, d)
}
func (s *Server) cloudPoll(w http.ResponseWriter, r *http.Request, v *Session, p *providers.Cloud) {
	done, e := p.PollDeviceAuth(r.Context())
	code := 801
	if errors.Is(e, providers.ErrCloudGrant) {
		code = 800
	} else if e != nil {
		fail(w, 502, e)
		return
	} else if done {
		end := s.beginUIMutation()
		s.mu.Lock()
		live := s.sessions[v.ID] == v
		if live {
			v.Ready = true
		}
		s.mu.Unlock()
		end(live && !v.Guest)
		if !live {
			fail(w, 404, providers.ErrCloudSignIn)
			return
		}
		code = 803
	}
	respond(w, map[string]int{"code": code})
}

// Published at startup and on every successful save. The selected source already
// has its own search: one atomic read captures both scope and enabled switches.
func cloudExtraMask(v uiSettings) uint32 {
	var mask uint32
	for i, name := range [...]string{providers.GoogleDrive, providers.OneDrive} {
		if name != v.Scope && slices.Contains(v.Sources, name) {
			mask |= 1 << i
		}
	}
	return mask
}

// cloudSearch runs both independent, opt-in owner sources concurrently. A slow save,
// expired account or rate limit cannot suppress another provider's successful rows.
func (g *tidalGateway) cloudSearch(ctx context.Context, query string, put func(int, int, []trackRef, func() bool)) {
	names := []string{providers.GoogleDrive, providers.OneDrive}
	mask := g.s.cloudExtras.Load()
	if mask == 0 || ctx.Err() != nil {
		return
	}
	each(ctx, names, func(ctx context.Context, name string) ([]struct{}, error) {
		if mask&(1<<slices.Index(names, name)) == 0 {
			return nil, nil
		}
		for _, v := range g.sourcesFor(name) {
			if v.Guest {
				continue
			}
			p, ok := v.p.(*providers.Cloud)
			if !ok {
				continue
			}
			list, e := g.searchTracks(ctx, name, v.ID, p, query)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			refs := make([]trackRef, 0, len(list))
			for _, t := range list {
				refs = append(refs, trackRef{session: v.ID, track: t})
			}
			put(slices.Index(names, name), len(names), refs, func() bool { return len(refs) > 0 && p.Owns(refs[0].track.ID) })
			return nil, e
		}
		return nil, nil
	})
}

func (s *Server) beginCloud(ctx context.Context, v *Session, p *providers.Cloud) (providers.CloudLogin, error) {
	d, e := p.BeginDeviceAuth(ctx)
	if e != nil {
		return d, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[v.ID] != v {
		return providers.CloudLogin{}, providers.ErrCloudSignIn
	}
	v.qr = providers.QRLogin{URL: d.URL}
	if v.Provider == providers.GoogleDrive {
		u, _ := url.Parse(d.URL)
		v.cloudState = u.Query().Get("state")
	}
	return d, nil
}
func (s *Server) cloudCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.TLS == nil || relayedFromOutside(r) {
		fail(w, 403, providers.ErrCloudGrant)
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	if len(state) != 43 || len(q["state"]) != 1 || len(q["code"]) > 1 || len(q["error"]) > 1 {
		fail(w, 400, providers.ErrCloudGrant)
		return
	}
	s.prune()
	s.mu.Lock()
	var v *Session
	for _, candidate := range s.sessions {
		if candidate.Provider == providers.GoogleDrive && candidate.cloudState == state {
			v = candidate
			v.cloudState = ""
			break
		}
	}
	s.mu.Unlock()
	if v == nil {
		fail(w, 400, providers.ErrCloudGrant)
		return
	}
	p, ok := v.p.(*providers.Cloud)
	if !ok {
		fail(w, 400, providers.ErrCloudGrant)
		return
	}
	code := q.Get("code")
	if q.Get("error") != "" {
		code = ""
	}
	if e := p.CompleteGoogle(r.Context(), state, code); e != nil {
		fail(w, 400, providers.ErrCloudGrant)
		return
	}
	end := s.beginUIMutation()
	s.mu.Lock()
	live := s.sessions[v.ID] == v
	if live {
		v.Ready = true
	}
	s.mu.Unlock()
	end(live && !v.Guest)
	if !live {
		fail(w, 404, providers.ErrCloudSignIn)
		return
	}
	cloudLinkedPage(w, r)
}

var cloudPageLanguages = language.NewMatcher([]language.Tag{language.English, language.SimplifiedChinese, language.TraditionalChinese, language.Spanish})

func cloudLinkedPage(w http.ResponseWriter, r *http.Request) {
	// Never reflect the one-time code/state in mobile language-switch URLs.
	_, lang := language.MatchStrings(cloudPageLanguages, r.Header.Get("Accept-Language"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><html lang="%s"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>EngineX OS</title><main><h1>Google Drive: %s</h1><p>%s</p></main></html>`, phoneLangs[lang].id, html.EscapeString(tr(lang, "done")), html.EscapeString(tr(lang, "doneHint")))
}

// cloudCacheSession is whose lists a cached list is: the account's, so that the copy on
// disk is found again after a restart (a session's ID is random at every start), and a
// login of another account never gets it. A service that cannot name its account
// (Spotify's token names none) has the session's ID instead.
func cloudCacheSession(session string, p any) string {
	if v, ok := p.(interface{ CacheNamespace() string }); ok {
		if account := v.CacheNamespace(); account != "" {
			return "account@" + account
		}
	}
	return session
}
