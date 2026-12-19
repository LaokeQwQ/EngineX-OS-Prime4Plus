package providers

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
)

// CloudAppConfig holds owner-supplied OAuth client registration for personal
// OneDrive and Google Drive sources. Persisted atomically with mode 0600 as
// cloud-config.json in the state directory; no shared credentials ship in
// firmware.
type CloudAppConfig struct {
	OneDriveClientID        string `json:"onedriveClientId,omitempty"`
	GoogleDriveClientID     string `json:"googleDriveClientId,omitempty"`
	GoogleDriveClientSecret string `json:"googleDriveClientSecret,omitempty"`
	GoogleDriveRedirectURI  string `json:"googleDriveRedirectUri,omitempty"`
}

const maxCloudConfigFieldLen = 512

var (
	cloudCfgPathMu sync.RWMutex
	cloudCfgPath   string
)

// SetCloudConfigPath sets the default cloud-config.json path consulted by
// CloudConfigured and NewCloud when runtime environment variables are unset.
// Passing an empty string disables file lookup (environment variables only).
func SetCloudConfigPath(path string) {
	cloudCfgPathMu.Lock()
	cloudCfgPath = path
	cloudCfgPathMu.Unlock()
}

// CloudConfigPath returns the default cloud-config.json path, if set.
func CloudConfigPath() string {
	cloudCfgPathMu.RLock()
	p := cloudCfgPath
	cloudCfgPathMu.RUnlock()
	return p
}

// ValidCloudField validates bounded non-control-character OAuth identifiers and
// secrets supplied by the deck owner.
func ValidCloudField(s string) bool {
	return len(s) <= maxCloudConfigFieldLen && !strings.ContainsAny(s, "\r\n\x00")
}

// ValidGoogleDriveRedirectURI enforces an exact registered lowercase https://
// callback URL ending in /oauth/google/callback with no credentials, bare port
// colon, invalid port, query, or fragment.
func ValidGoogleDriveRedirectURI(raw string) bool {
	if raw == "" || len(raw) > maxCloudConfigFieldLen || !strings.HasPrefix(raw, "https://") || strings.ContainsAny(raw, " \t\r\n\x00#") {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.Fragment != "" || u.ForceQuery || u.RawQuery != "" || u.EscapedPath() != "/oauth/google/callback" {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}

// LoadCloudAppConfig reads persisted cloud OAuth configuration from path. A
// missing file returns a zero config and nil error.
func LoadCloudAppConfig(path string) (CloudAppConfig, error) {
	var cfg CloudAppConfig
	if path == "" {
		return cfg, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	defer f.Close()
	b, err := readCloud(f, 64<<10)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return CloudAppConfig{}, err
	}
	cfg.OneDriveClientID = strings.TrimSpace(cfg.OneDriveClientID)
	cfg.GoogleDriveClientID = strings.TrimSpace(cfg.GoogleDriveClientID)
	cfg.GoogleDriveClientSecret = strings.TrimSpace(cfg.GoogleDriveClientSecret)
	cfg.GoogleDriveRedirectURI = strings.TrimSpace(cfg.GoogleDriveRedirectURI)
	return cfg, nil
}

// SaveCloudAppConfig writes persisted cloud OAuth configuration atomically with
// mode 0600.
func SaveCloudAppConfig(path string, cfg CloudAppConfig) error {
	if path == "" {
		return errors.New("cloud: no configuration path")
	}
	return SaveJSON(path, cfg)
}

// ResolvedCloudAppConfig resolves effective settings with runtime environment
// variables taking precedence over persisted cloud-config.json values.
// Google Drive's (ClientID, ClientSecret, RedirectURI) tuple is resolved
// atomically: if any ENGINEX_GOOGLEDRIVE_* env var is set, all three Google
// fields come from env so an env client ID can never pair with a persisted
// secret or redirect URI from a different application.
func ResolvedCloudAppConfig(persisted CloudAppConfig) CloudAppConfig {
	out := CloudAppConfig{
		OneDriveClientID: strings.TrimSpace(persisted.OneDriveClientID),
	}
	if envOD := strings.TrimSpace(os.Getenv("ENGINEX_ONEDRIVE_CLIENT_ID")); envOD != "" {
		out.OneDriveClientID = envOD
	}
	envGID := strings.TrimSpace(os.Getenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID"))
	envGSecret := strings.TrimSpace(os.Getenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET"))
	envGRedirect := strings.TrimSpace(os.Getenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI"))
	if envGID != "" || envGSecret != "" || envGRedirect != "" {
		out.GoogleDriveClientID = envGID
		out.GoogleDriveClientSecret = envGSecret
		out.GoogleDriveRedirectURI = envGRedirect
	} else {
		out.GoogleDriveClientID = strings.TrimSpace(persisted.GoogleDriveClientID)
		out.GoogleDriveClientSecret = strings.TrimSpace(persisted.GoogleDriveClientSecret)
		out.GoogleDriveRedirectURI = strings.TrimSpace(persisted.GoogleDriveRedirectURI)
	}
	return out
}

func loadDefaultCloudAppConfig() CloudAppConfig {
	if p := CloudConfigPath(); p != "" {
		if loaded, err := LoadCloudAppConfig(p); err == nil {
			return loaded
		}
	}
	return CloudAppConfig{}
}

// CloudConfiguredWith validates kind against runtime environment variables
// overriding persisted cloud-config.json values.
func CloudConfiguredWith(kind string, persisted CloudAppConfig) bool {
	_, e := cloudRegistrationWith(kind, persisted)
	return e == nil
}

func cloudRegistrationWith(kind string, persisted CloudAppConfig) (*cloudConfig, error) {
	resolved := ResolvedCloudAppConfig(persisted)
	switch kind {
	case OneDrive:
		if resolved.OneDriveClientID == "" || !ValidCloudField(resolved.OneDriveClientID) {
			return nil, errors.New("cloud: configure a registered application")
		}
		return &cloudConfig{ClientID: resolved.OneDriveClientID, TokenURL: msBase + "token"}, nil
	case GoogleDrive:
		if resolved.GoogleDriveClientID == "" || !ValidCloudField(resolved.GoogleDriveClientID) {
			return nil, errors.New("cloud: configure a registered application")
		}
		if resolved.GoogleDriveClientSecret == "" || !ValidCloudField(resolved.GoogleDriveClientSecret) || !ValidGoogleDriveRedirectURI(resolved.GoogleDriveRedirectURI) {
			return nil, errors.New("cloud: configure an exact registered HTTPS Google callback and private client secret")
		}
		return &cloudConfig{
			ClientID:     resolved.GoogleDriveClientID,
			ClientSecret: resolved.GoogleDriveClientSecret,
			RedirectURL:  resolved.GoogleDriveRedirectURI,
			TokenURL:     "https://oauth2.googleapis.com/token",
		}, nil
	default:
		return nil, errors.New("cloud: unknown provider")
	}
}
