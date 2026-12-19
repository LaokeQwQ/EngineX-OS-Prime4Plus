package providers

// Only the protocol packages belong here. session/player pull in CGO decoders.
import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	"github.com/devgianlu/go-librespot/ap"
	"github.com/devgianlu/go-librespot/apresolve"
	"github.com/devgianlu/go-librespot/audio"
	"github.com/devgianlu/go-librespot/login5"
	authpb "github.com/devgianlu/go-librespot/proto/spotify"
	pbdata "github.com/devgianlu/go-librespot/proto/spotify/clienttoken/data/v0"
	pbhttp "github.com/devgianlu/go-librespot/proto/spotify/clienttoken/http/v0"
	storagepb "github.com/devgianlu/go-librespot/proto/spotify/download"
	credpb "github.com/devgianlu/go-librespot/proto/spotify/login5/v3/credentials"
	metapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"github.com/devgianlu/go-librespot/spclient"
	"google.golang.org/protobuf/proto"
)

type spotifyCredentials struct {
	Username string `json:"username"`
	Data     []byte `json:"credentials"`
	DeviceID string `json:"device_id"`
}

type spotifyNative interface {
	Done() <-chan struct{}
	Close()
	Bearer(context.Context) (string, error)
	Metadata(context.Context, librespot.SpotifyId) (*metapb.Track, error)
	Key(context.Context, []byte, []byte) ([]byte, error)
	Storage(context.Context, *metapb.AudioFile) (*storagepb.StorageResolveResponse, error)
}

type spotifyProtocol struct {
	credentials  spotifyCredentials
	username     string
	ap           *ap.Accesspoint
	login        *login5.Login5
	sp           *spclient.Spclient
	key          *audio.KeyProvider
	country      atomic.Pointer[string]
	countryReady chan struct{}
	countryOnce  sync.Once
}

func (n *spotifyProtocol) Done() <-chan struct{} { return n.ap.Done() }
func (n *spotifyProtocol) Close()                { n.ap.Close() }
func (n *spotifyProtocol) Bearer(ctx context.Context) (string, error) {
	return n.login.AccessToken()(ctx, false)
}
func (n *spotifyProtocol) Metadata(ctx context.Context, id librespot.SpotifyId) (*metapb.Track, error) {
	return resolveSpotifyMetadata(ctx, id, n.countryCode(ctx), n.sp.ExtendedMetadataSimple)
}
func (n *spotifyProtocol) Key(ctx context.Context, gid, file []byte) ([]byte, error) {
	return n.key.Request(ctx, gid, file)
}
func (n *spotifyProtocol) Storage(ctx context.Context, f *metapb.AudioFile) (*storagepb.StorageResolveResponse, error) {
	return n.sp.ResolveStorageInteractive(ctx, f.FileId, f.Format, false)
}

func (s *Spotify) deviceID() string {
	if s.DeviceID != "" {
		return s.DeviceID
	}
	stateDir := ""
	if s.CredsPath != "" {
		stateDir = filepath.Dir(s.CredsPath)
	}
	s.mu.Lock()
	if s.cachedDeviceID != "" && s.cachedDeviceDir == stateDir {
		id := s.cachedDeviceID
		s.mu.Unlock()
		return id
	}
	s.mu.Unlock()
	id, err := LoadSpotifyDeviceID(stateDir)
	if err == nil && id != "" {
		s.mu.Lock()
		s.cachedDeviceDir = stateDir
		s.cachedDeviceID = id
		s.mu.Unlock()
	}
	return id
}

func (s *Spotify) invalidateCredsCache() {
	s.mu.Lock()
	s.credsCache = spotifyCredsCache{}
	s.mu.Unlock()
}

func (s *Spotify) storedCredentials() (spotifyCredentials, error) {
	var zero spotifyCredentials
	if s.CredsPath == "" {
		return zero, os.ErrNotExist
	}
	devID := s.deviceID()
	st, err := os.Stat(s.CredsPath)
	if err != nil {
		s.invalidateCredsCache()
		return zero, err
	}
	s.mu.Lock()
	cc := s.credsCache
	if cc.valid && cc.path == s.CredsPath && cc.deviceID == devID && cc.info != nil &&
		os.SameFile(cc.info, st) && cc.info.Size() == st.Size() && cc.info.ModTime().Equal(st.ModTime()) {
		c := cc.creds
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()
	b, err := os.ReadFile(s.CredsPath)
	if err != nil {
		s.invalidateCredsCache()
		return zero, err
	}
	var c spotifyCredentials
	if json.Unmarshal(b, &c) != nil || c.Username == "" || len(c.Data) == 0 || c.DeviceID != devID {
		s.invalidateCredsCache()
		return zero, errors.New("spotify: invalid stored credentials")
	}
	s.mu.Lock()
	s.credsCache = spotifyCredsCache{
		path:     s.CredsPath,
		deviceID: devID,
		info:     st,
		creds:    c,
		valid:    true,
	}
	s.mu.Unlock()
	return c, nil
}
func (s *Spotify) HasStoredCredentials() bool { _, err := s.storedCredentials(); return err == nil }

func (s *Spotify) retrieveClientToken(ctx context.Context) (string, error) {
	b, err := proto.Marshal(&pbhttp.ClientTokenRequest{
		RequestType: pbhttp.ClientTokenRequestType_REQUEST_CLIENT_DATA_REQUEST,
		Request: &pbhttp.ClientTokenRequest_ClientData{ClientData: &pbhttp.ClientDataRequest{
			ClientId: librespot.ClientIdHex, ClientVersion: librespot.SpotifyLikeClientVersion(),
			Data: &pbhttp.ClientDataRequest_ConnectivitySdkData{ConnectivitySdkData: &pbdata.ConnectivitySdkData{
				DeviceId: s.deviceID(), PlatformSpecificData: librespot.GetPlatformSpecificData(),
			}},
		}},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "https://clienttoken.spotify.com/v1/clienttoken", bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/x-protobuf")
	req.Header.Set("Content-Type", "application/x-protobuf")
	req.Header.Set("User-Agent", librespot.UserAgent())
	resp, err := client(s.HTTP).Do(req)
	if err != nil {
		return "", errors.New("spotify: client token request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("spotify: client token HTTP %d", resp.StatusCode)
	}
	b, err = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out pbhttp.ClientTokenResponse
	if proto.Unmarshal(b, &out) != nil || out.GetGrantedToken().GetToken() == "" {
		return "", errors.New("spotify: client token refused")
	}
	return out.GetGrantedToken().GetToken(), nil
}

// Existing protocol users serialize saves under nativeMu. A PKCE candidate
// instead dials without publishing any credential or touching the live session.
func (s *Spotify) connectProtocol(ctx context.Context, token Token, username string, blob []byte) (spotifyNative, error) {
	n, err := s.dialProtocol(ctx, token, username, blob)
	if err != nil {
		return nil, err
	}
	if err := SaveJSON(s.CredsPath, n.credentials); err != nil {
		n.Close()
		return nil, err
	}
	return n, nil
}

func (s *Spotify) dialProtocol(ctx context.Context, token Token, username string, blob []byte) (_ *spotifyProtocol, err error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	id := s.deviceID()
	raw, e := hex.DecodeString(id)
	if e != nil || len(raw) != 20 || id != strings.ToLower(id) {
		return nil, errors.New("spotify: invalid device ID")
	}
	log := &spotifyAPLogger{cancel: cancel} // No upstream messages reach application logs.
	resolver := apresolve.NewApResolver(log, client(s.HTTP), apresolve.FirewallFriendlyPorts)
	addr, err := resolver.GetAccesspoint(ctx)
	if err != nil {
		return nil, errors.New("spotify: accesspoint resolution failed")
	}
	a := ap.NewAccesspoint(log, addr, id)
	defer func() {
		if err != nil {
			a.Close()
		}
	}()
	switch {
	case blob != nil:
		err = a.ConnectBlob(ctx, username, blob)
	case token.AccessToken != "":
		if username == "" && token.ClientID != SpotifyBuiltinClientID {
			var me struct {
				ID string `json:"id"`
			}
			// Some device-flow tokens omit username; AP can also derive it from a token.
			if JSON(ctx, s.HTTP, "GET", s.base()+"/me", nil, http.Header{"Authorization": {"Bearer " + token.AccessToken}}, &me) == nil {
				username = me.ID
			}
		}
		err = a.ConnectSpotifyToken(ctx, username, token.AccessToken)
	default:
		var c spotifyCredentials
		c, err = s.storedCredentials()
		if err == nil {
			err = a.ConnectStored(ctx, c.Username, c.Data)
		}
	}
	if rejected := log.rejection(); rejected != nil {
		err = rejected
	}
	if err != nil {
		return nil, spotifyAPAuthenticationError(err, token.AccessToken != "" && !s.HasStoredCredentials())
	}
	n := &spotifyProtocol{ap: a, username: a.Username(), countryReady: make(chan struct{})}
	n.watchCountry(a.Receive(ap.PacketTypeCountryCode))
	ct, err := s.retrieveClientToken(ctx)
	if err != nil {
		return nil, err
	}
	l := login5.NewLogin5(log, client(s.HTTP), id, ct)
	if err = l.Login(ctx, &credpb.StoredCredential{Username: a.Username(), Data: a.StoredCredentials()}); err != nil {
		return nil, &spotifyAuthFailure{message: "spotify: login5 authentication failed", cause: err, permanent: func() bool { var rejected *login5.LoginError; return errors.As(err, &rejected) }()}
	}
	spaddr, err := resolver.GetSpclient(ctx)
	if err != nil {
		return nil, errors.New("spotify: storage resolution failed")
	}
	sp, err := spclient.NewSpclient(ctx, log, client(s.HTTP), spaddr, l.AccessToken(), id, ct)
	if err != nil {
		return nil, errors.New("spotify: storage initialization failed")
	}
	creds := spotifyCredentials{a.Username(), a.StoredCredentials(), id}
	if err = SaveJSON(s.CredsPath, creds); err != nil {
		return nil, err
	}
	if st, statErr := os.Stat(s.CredsPath); statErr == nil {
		s.mu.Lock()
		s.credsCache = spotifyCredsCache{
			path:     s.CredsPath,
			deviceID: id,
			info:     st,
			creds:    creds,
			valid:    true,
		}
		s.mu.Unlock()
	} else {
		s.invalidateCredsCache()
	}
	n.login = l
	n.sp = sp
	n.key = audio.NewAudioKeyProvider(log, a)
	return n, nil
}

func (s *Spotify) acquireNative(ctx context.Context) (spotifyNative, uint64, error) {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	if s.nativeClosed {
		return nil, 0, errors.New("spotify: session closed; login required")
	}
	if s.native != nil {
		select {
		case <-s.native.Done():
			s.native.Close()
			s.native = nil
			s.nativeGen++
		default:
			return s.native, s.nativeGen, nil
		}
	}
	s.mu.Lock()
	tok := s.Token
	s.mu.Unlock()
	loginToken := tok
	hasCreds := s.HasStoredCredentials()
	if hasCreds {
		loginToken = Token{}
	}
	if loginToken.AccessToken == "" && !hasCreds {
		return nil, 0, errors.New("spotify: please log in via Spotify Connect or QR code on the deck first")
	}
	var (
		n   spotifyNative
		err error
	)
	if s.nativeFactory != nil {
		n, err = s.nativeFactory(ctx)
	} else {
		n, err = s.connectProtocol(ctx, loginToken, tok.Username, nil)
	}
	if err != nil {
		return nil, 0, err
	}
	s.native = n
	s.nativeGen++
	return n, s.nativeGen, nil
}

func (s *Spotify) resetNativeIfGen(gen uint64, expected spotifyNative) {
	s.nativeMu.Lock()
	var old spotifyNative
	if s.native == expected && s.nativeGen == gen {
		old = s.native
		s.native = nil
		s.nativeGen++
	}
	s.nativeMu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (s *Spotify) withNative(ctx context.Context, fn func(spotifyNative) error) error {
	s.mu.Lock()
	tok := s.Token
	s.mu.Unlock()
	if !s.HasStoredCredentials() && !tok.Expiry.IsZero() && time.Now().Add(30*time.Second).After(tok.Expiry) {
		if _, err := s.authorization(ctx); err != nil {
			return err
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		n, gen, err := s.acquireNative(ctx)
		if err != nil {
			return err
		}
		err = fn(n)
		var ne net.Error
		if err == nil || (!errors.Is(err, ap.ErrAccesspointClosed) && !errors.As(err, &ne)) || ctx.Err() != nil {
			return err
		}
		s.resetNativeIfGen(gen, n)
		if attempt == 1 {
			return err
		}
	}
	return errors.New("spotify: reconnect failed")
}

// ConnectZeroconf accepts the decrypted outer DH payload. ConnectBlob implements
// the inner SHA1(deviceID)/PBKDF2/AES-192-ECB/XOR authentication envelope.
func (s *Spotify) ConnectZeroconf(ctx context.Context, username string, blob []byte) error {
	// Validate upstream's unchecked block/length parsing before calling it.
	if err := validateSpotifyInnerBlob(s.deviceID(), username, blob); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !s.nativeMu.TryLock() {
		return ErrSpotifyPairingBusy
	}
	if s.nativeClosed {
		s.nativeMu.Unlock()
		return errors.New("spotify: session closed")
	}
	n, err := s.connectProtocol(ctx, Token{}, username, blob)
	s.nativeMu.Unlock()
	if err != nil {
		return err
	}

	s.saveMu.Lock()
	s.nativeMu.Lock()
	if s.nativeClosed {
		s.nativeMu.Unlock()
		s.saveMu.Unlock()
		n.Close()
		return errors.New("spotify: session closed")
	}
	if s.TokenPath != "" {
		if rmErr := os.Remove(s.TokenPath); rmErr != nil && !os.IsNotExist(rmErr) {
			s.nativeMu.Unlock()
			s.saveMu.Unlock()
			n.Close()
			return rmErr
		}
	}
	s.mu.Lock()
	s.Token = Token{}
	s.mu.Unlock()
	old := s.native
	s.native = n
	s.nativeGen++
	s.nativeMu.Unlock()
	s.saveMu.Unlock()
	if old != nil {
		old.Close()
	}
	return nil
}

// Install a fully authenticated login. Keep the previous reusable AP credential
// until the token rename succeeds. Both live replacements use same-filesystem
// rename; on an ordinary I/O failure restore the exact old AP bytes.
func (s *Spotify) publishLogin(t Token, c *spotifyCredentials) error {
	if s.CredsPath == "" {
		return SaveJSON(s.TokenPath, t)
	}
	if filepath.Clean(s.CredsPath) == filepath.Clean(s.TokenPath) {
		return errors.New("spotify: credential paths overlap")
	}
	if err := os.MkdirAll(filepath.Dir(s.CredsPath), 0700); err != nil {
		return err
	}
	// Keep at most one small credential in memory for rollback. In particular,
	// never leave a forgotten copy of the old account in a temp dir after a reboot.
	var old []byte
	var err error
	if info, statErr := os.Lstat(s.CredsPath); statErr == nil {
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return errors.New("spotify: invalid existing AP credential file")
		}
		old, err = os.ReadFile(s.CredsPath)
		if err != nil {
			return err
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if c == nil && old == nil {
		return SaveJSON(s.TokenPath, t)
	}
	var tokenTmp string
	if s.TokenPath != "" {
		parent := filepath.Dir(s.TokenPath)
		if err := os.MkdirAll(parent, 0700); err != nil {
			return err
		}
		dir, err := os.MkdirTemp(parent, ".spotify-login-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		tokenTmp = filepath.Join(dir, "token")
		if err := SaveJSON(tokenTmp, t); err != nil {
			return err
		}
	}
	if c != nil {
		err = SaveJSON(s.CredsPath, c)
	} else if old != nil {
		err = os.Remove(s.CredsPath)
	}
	if err != nil {
		return err
	}
	if tokenTmp != "" {
		err = os.Rename(tokenTmp, s.TokenPath)
	}
	if err != nil {
		var undo error
		if old != nil {
			// Keep mode 0600 and restore atomically, including legacy formatting.
			var f *os.File
			f, undo = os.CreateTemp(filepath.Dir(s.CredsPath), ".credential-*")
			if undo == nil {
				defer os.Remove(f.Name())
				if _, undo = f.Write(old); undo == nil {
					undo = f.Sync()
				}
				closeErr := f.Close()
				if undo == nil {
					undo = closeErr
				}
				if undo == nil {
					undo = os.Rename(f.Name(), s.CredsPath)
				}
			}
		} else if c != nil {
			undo = os.Remove(s.CredsPath)
		}
		return errors.Join(err, undo)
	}
	return nil
}

func (s *Spotify) needsOAuthExchange(t Token) bool {
	return (s.BaseURL == "" || s.BaseURL == "https://api.spotify.com/v1") &&
		(s.AccountsURL == "" || s.AccountsURL == "https://accounts.spotify.com") &&
		(t.Scope == "" || strings.Contains(" "+t.Scope+" ", " streaming "))
}

// ExchangeOAuthCredentials turns streaming-scoped OAuth into reusable AP login.
// Custom HTTP endpoints retain the offline test/PKCE path.
func (s *Spotify) ExchangeOAuthCredentials(ctx context.Context) error {
	s.nativeMu.Lock()
	defer s.nativeMu.Unlock()
	if s.nativeClosed {
		return errors.New("spotify: session closed")
	}
	s.mu.Lock()
	t := s.Token
	s.mu.Unlock()
	if !s.needsOAuthExchange(t) {
		return nil
	}
	if t.AccessToken == "" {
		return errors.New("spotify: login required")
	}
	n, err := s.connectProtocol(ctx, t, t.Username, nil)
	if err != nil {
		return err
	}
	if s.native != nil {
		s.native.Close()
	}
	s.native = n
	s.nativeGen++
	return nil
}
func (s *Spotify) AcceptToken(ctx context.Context, t Token) error {
	if err := s.SetToken(t); err != nil {
		return err
	}
	return s.ExchangeOAuthCredentials(ctx)
}
func (s *Spotify) Close() {
	s.nativeMu.Lock()
	s.nativeClosed = true
	old := s.native
	s.native = nil
	s.nativeGen++
	s.nativeMu.Unlock()
	if old != nil {
		old.Close()
	}
	s.invalidateCredsCache()
}
func (s *Spotify) Logout() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.nativeMu.Lock()
	s.nativeClosed = true
	old := s.native
	s.native = nil
	s.nativeGen++
	s.nativeMu.Unlock()
	if old != nil {
		old.Close()
	}
	s.mu.Lock()
	s.Token = Token{}
	s.credsCache = spotifyCredsCache{}
	s.mu.Unlock()
	var errs []error
	for _, p := range []string{s.CredsPath, s.TokenPath} {
		if p != "" {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// selectSpotifyFile keeps the selected alternative's GID paired with its file.
func selectSpotifyFile(m *metapb.Track) ([]byte, *metapb.AudioFile) {
	if m == nil {
		return nil, nil
	}
	tracks := append([]*metapb.Track{m}, m.Alternative...)
	for _, t := range tracks {
		if t == nil || len(t.Gid) != 16 {
			continue
		}
		for _, format := range []metapb.AudioFile_Format{metapb.AudioFile_OGG_VORBIS_320, metapb.AudioFile_OGG_VORBIS_160, metapb.AudioFile_OGG_VORBIS_96} {
			for _, f := range t.File {
				if f != nil && f.Format != nil && f.GetFormat() == format && len(f.FileId) > 0 {
					return t.Gid, f
				}
			}
		}
	}
	return nil, nil
}
func (s *Spotify) downloadNativeAudio(ctx context.Context, trackID, dstDir string) (string, error) {
	// SpotifyIdFromUri is the v0.10.5 spelling of FromSpotifyUri.
	if len(trackID) != 22 {
		return "", errors.New("spotify: invalid track ID")
	}
	v, ok := new(big.Int).SetString(trackID, 62)
	if !ok || v.BitLen() > 128 {
		return "", errors.New("spotify: invalid track ID")
	}
	id, err := librespot.SpotifyIdFromUri("spotify:track:" + trackID)
	if err != nil {
		return "", errors.New("spotify: invalid track ID")
	}
	var key []byte
	var urls []string
	err = s.withNative(ctx, func(n spotifyNative) error {
		meta, err := n.Metadata(ctx, *id)
		if err != nil {
			return err
		}
		gid, file := selectSpotifyFile(meta)
		if file == nil {
			return errors.New("spotify: no Ogg Vorbis audio available")
		}
		key, err = n.Key(ctx, gid, file.FileId)
		var refused *audio.KeyProviderError
		if errors.As(err, &refused) {
			return fmt.Errorf("spotify: audio key refused (code %d; Spotify Premium account required)", refused.Code)
		}
		if err != nil {
			return err
		}
		if len(key) != 16 {
			return errors.New("spotify: invalid audio key")
		}
		storage, err := n.Storage(ctx, file)
		if err == nil {
			urls = storage.GetCdnurl()
		}
		return err
	})
	if err != nil {
		return "", err
	}
	last := errors.New("spotify: no CDN URL available")
	for _, u := range urls {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		path, err := s.streamSpotifyCDN(ctx, u, key, trackID, dstDir)
		if err == nil {
			return path, nil
		}
		last = err
	}
	return "", last
}

func (s *Spotify) openSpotifyCDN(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, errors.New("spotify: invalid CDN URL")
	}
	s.mediaOnce.Do(func() { s.mediaHTTP = spotifyMediaClient(s.HTTP) })
	resp, err := s.mediaHTTP.Do(req)
	if err != nil {
		return nil, errors.New("spotify: CDN request failed")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("spotify: CDN HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxSpotifyAudioBytes {
		resp.Body.Close()
		return nil, errors.New("spotify: audio response too large")
	}
	return resp, nil
}

func (s *Spotify) streamSpotifyCDN(ctx context.Context, u string, key []byte, trackID, dstDir string) (string, error) {
	resp, err := s.openSpotifyCDN(ctx, u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	return streamSpotifyAudio(ctx, resp.Body, resp.ContentLength, key, trackID, dstDir)
}

func (s *Spotify) fetchSpotifyCDN(ctx context.Context, u string) ([]byte, error) {
	resp, err := s.openSpotifyCDN(ctx, u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSpotifyAudioBytes+1))
	if len(body) > maxSpotifyAudioBytes {
		return nil, errors.New("spotify: audio response too large")
	}
	return body, err
}

// Ensure the base64 encoding is bounded and block aligned before the upstream
// ConnectBlob decoder (which assumes well-formed input) can see LAN input.
func decodeSpotifyInnerBlob(blob []byte) ([]byte, error) {
	if len(blob) > 65536 {
		return nil, errors.New("spotify: malformed login blob")
	}
	raw, err := base64.StdEncoding.DecodeString(string(blob))
	if err != nil || len(raw) == 0 || len(raw)%16 != 0 {
		return nil, errors.New("spotify: malformed login blob")
	}
	return raw, nil
}

const spotifyLegacyTokenMessage = "spotify: legacy Web API token cannot decrypt native audio; please select 'EngineX OS' in Spotify Connect or re-scan the Spotify QR code once"

func spotifyAPAuthenticationError(err error, tokenWithoutStoredCredentials bool) error {
	var rejected *ap.AccesspointLoginError
	permanent := errors.As(err, &rejected)
	message := "spotify: accesspoint authentication failed"
	if tokenWithoutStoredCredentials && permanent && rejected.Message.GetErrorCode() == authpb.ErrorCode_BadCredentials {
		message = spotifyLegacyTokenMessage
	}
	return &spotifyAuthFailure{message: message, cause: err, permanent: permanent}
}
