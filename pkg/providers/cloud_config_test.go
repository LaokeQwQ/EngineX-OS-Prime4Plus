package providers

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloudConfigPersistedAndEnvPrecedence(t *testing.T) {
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "")

	cfgPath := filepath.Join(t.TempDir(), "cloud-config.json")
	SetCloudConfigPath(cfgPath)
	t.Cleanup(func() { SetCloudConfigPath("") })

	if CloudConfigured(OneDrive) || CloudConfigured(GoogleDrive) {
		t.Fatal("expected unconfigured cloud providers before saving cloud-config.json")
	}

	// Persisted OneDrive Client ID enables CloudConfigured & NewCloud without env vars.
	if err := SaveCloudAppConfig(cfgPath, CloudAppConfig{OneDriveClientID: "persisted-od-id"}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("cloud-config.json mode = %v, want 0600", st.Mode().Perm())
	}
	if !CloudConfigured(OneDrive) || CloudConfigured(GoogleDrive) {
		t.Fatalf("unexpected configured state: onedrive=%v googledrive=%v", CloudConfigured(OneDrive), CloudConfigured(GoogleDrive))
	}

	var gotOneDriveClient string
	od, err := NewCloud(OneDrive, "", cloudRT(func(r *http.Request) (*http.Response, error) {
		_ = r.ParseForm()
		gotOneDriveClient = r.Form.Get("client_id")
		return cloudResponse(200, `{"device_code":"dev","user_code":"ABCD","verification_uri":"https://www.microsoft.com/devicelogin","expires_in":600,"interval":5}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := od.BeginDeviceAuth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if gotOneDriveClient != "persisted-od-id" {
		t.Fatalf("OneDrive client_id = %q, want persisted-od-id", gotOneDriveClient)
	}

	// Persisted Google Drive config enables CloudConfigured & NewCloud without env vars.
	if err := SaveCloudAppConfig(cfgPath, CloudAppConfig{
		OneDriveClientID:        "persisted-od-id",
		GoogleDriveClientID:     "persisted-gd-id",
		GoogleDriveClientSecret: "persisted-gd-secret",
		GoogleDriveRedirectURI:  "https://deck.example/oauth/google/callback",
	}); err != nil {
		t.Fatal(err)
	}
	if !CloudConfigured(OneDrive) || !CloudConfigured(GoogleDrive) {
		t.Fatalf("expected both providers configured from cloud-config.json")
	}
	gd, err := NewCloud(GoogleDrive, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	login, err := gd.BeginDeviceAuth(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("client_id") != "persisted-gd-id" || u.Query().Get("redirect_uri") != "https://deck.example/oauth/google/callback" || strings.Contains(login.URL, "persisted-gd-secret") {
		t.Fatalf("unexpected Google auth URL: %s", login.URL)
	}

	// Runtime environment variables override persisted cloud-config.json.
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "env-od-id")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "env-gd-id")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "env-gd-secret")
	t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "https://env.example/oauth/google/callback")

	odEnv, err := NewCloud(OneDrive, "", cloudRT(func(r *http.Request) (*http.Response, error) {
		_ = r.ParseForm()
		gotOneDriveClient = r.Form.Get("client_id")
		return cloudResponse(200, `{"device_code":"dev","user_code":"EFGH","verification_uri":"https://www.microsoft.com/devicelogin","expires_in":600,"interval":5}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := odEnv.BeginDeviceAuth(t.Context()); err != nil {
		t.Fatal(err)
	}
	if gotOneDriveClient != "env-od-id" {
		t.Fatalf("env override OneDrive client_id = %q, want env-od-id", gotOneDriveClient)
	}

	gdEnv, err := NewCloud(GoogleDrive, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	loginEnv, err := gdEnv.BeginDeviceAuth(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	uEnv, _ := url.Parse(loginEnv.URL)
	if uEnv.Query().Get("client_id") != "env-gd-id" || uEnv.Query().Get("redirect_uri") != "https://env.example/oauth/google/callback" {
		t.Fatalf("env override Google auth URL = %s", loginEnv.URL)
	}

	// Corrupt persisted file fails closed when env vars are cleared.
	t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "")
	t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "")
	if err := os.WriteFile(cfgPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if CloudConfigured(OneDrive) || CloudConfigured(GoogleDrive) {
		t.Fatal("corrupt cloud-config.json must fail closed")
	}
}

func TestValidGoogleDriveRedirectURIMatrix(t *testing.T) {
	valid := []string{
		"https://deck/oauth/google/callback",
		"https://deck.example.com/oauth/google/callback",
		"https://deck.example.com:8443/oauth/google/callback",
		"https://[::1]:8443/oauth/google/callback",
	}
	for _, u := range valid {
		if !ValidGoogleDriveRedirectURI(u) {
			t.Errorf("expected valid redirect URI: %q", u)
		}
	}
	invalid := []string{
		"",
		"http://deck.example.com/oauth/google/callback",
		"HTTPS://deck.example.com/oauth/google/callback",
		"Https://deck.example.com/oauth/google/callback",
		"ftp://deck.example.com/oauth/google/callback",
		"https://deck:/oauth/google/callback",
		"https://[::1]:/oauth/google/callback",
		"https://deck:0/oauth/google/callback",
		"https://deck:65536/oauth/google/callback",
		"https://deck.example.com/oauth/callback",
		"https://deck.example.com/oauth/google/callback/",
		"https://deck.example.com/oauth/google/callback?foo=bar",
		"https://deck.example.com/oauth/google/callback?",
		"https://deck.example.com/oauth/google/callback#frag",
		"https://deck.example.com/oauth/google/callback#",
		"https://user:pass@deck.example.com/oauth/google/callback",
		"https:///oauth/google/callback",
		"https://deck.example.com/oauth/google/../google/callback",
		"https://deck.example.com/oauth/google/callback\n",
		"https://deck.example.com/oauth/google/callback extra",
	}
	for _, u := range invalid {
		if ValidGoogleDriveRedirectURI(u) {
			t.Errorf("expected invalid redirect URI to be rejected: %q", u)
		}
	}
}

func TestCloudConfigGoogleEnvDoesNotMixPersistedSecret(t *testing.T) {
	persisted := CloudAppConfig{
		OneDriveClientID:        "persisted-od",
		GoogleDriveClientID:     "persisted-gd-id",
		GoogleDriveClientSecret: "persisted-gd-secret",
		GoogleDriveRedirectURI:  "https://persisted.example/oauth/google/callback",
	}
	clearEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "")
		t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "")
		t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "")
		t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "")
	}

	t.Run("env-client-id-never-pairs-with-persisted-secret", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_ID", "env-other-id")
		got := ResolvedCloudAppConfig(persisted)
		if got.GoogleDriveClientID != "env-other-id" || got.GoogleDriveClientSecret != "" || got.GoogleDriveRedirectURI != "" {
			t.Fatalf("hybrid Google config leaked persisted secret/redirect: %+v", got)
		}
		if CloudConfiguredWith(GoogleDrive, persisted) {
			t.Fatal("partial Google env must fail closed instead of pairing with persisted secret")
		}
		if got.OneDriveClientID != "persisted-od" || !CloudConfiguredWith(OneDrive, persisted) {
			t.Fatalf("OneDrive persisted config should remain unaffected: %+v", got)
		}
	})

	t.Run("env-secret-never-pairs-with-persisted-client", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ENGINEX_GOOGLEDRIVE_CLIENT_SECRET", "env-secret")
		got := ResolvedCloudAppConfig(persisted)
		if got.GoogleDriveClientID != "" || got.GoogleDriveClientSecret != "env-secret" || got.GoogleDriveRedirectURI != "" {
			t.Fatalf("hybrid Google config leaked persisted client/redirect: %+v", got)
		}
		if CloudConfiguredWith(GoogleDrive, persisted) {
			t.Fatal("partial Google secret env must fail closed")
		}
	})

	t.Run("env-redirect-never-hijacks-persisted-client", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ENGINEX_GOOGLEDRIVE_REDIRECT_URI", "https://env.example/oauth/google/callback")
		got := ResolvedCloudAppConfig(persisted)
		if got.GoogleDriveClientID != "" || got.GoogleDriveClientSecret != "" || got.GoogleDriveRedirectURI != "https://env.example/oauth/google/callback" {
			t.Fatalf("hybrid Google config leaked persisted client/secret: %+v", got)
		}
		if CloudConfiguredWith(GoogleDrive, persisted) {
			t.Fatal("partial Google redirect env must fail closed")
		}
	})

	t.Run("onedrive-env-keeps-persisted-google", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ENGINEX_ONEDRIVE_CLIENT_ID", "env-od")
		got := ResolvedCloudAppConfig(persisted)
		if got.OneDriveClientID != "env-od" || !CloudConfiguredWith(GoogleDrive, persisted) || got.GoogleDriveClientSecret != "persisted-gd-secret" {
			t.Fatalf("OneDrive env unexpectedly altered Google persisted config: %+v", got)
		}
	})
}
