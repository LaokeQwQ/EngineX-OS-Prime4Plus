package main

import (
	"net/url"
	"slices"
	"testing"
)

func TestRelayGitHubMirrorWrapAndCandidates(t *testing.T) {
	u := "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm"
	got, ok := relayWrapGitHubMirrorURL("  " + u + "  ")
	if !ok || got != "https://gh-proxy.org/"+u {
		t.Fatalf("relayWrapGitHubMirrorURL = (%q, %v)", got, ok)
	}
	for _, blocked := range []string{
		"http://127.0.0.1:8080/dl",
		"https://localhost:9443/dl",
		"https://example.com/dl",
		"https://user:secret@github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm",
		"https://github.com:8443/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm",
	} {
		if m, ok := relayWrapGitHubMirrorURL(blocked); ok || m != "" {
			t.Fatalf("blocked URL %q wrapped to %q", blocked, m)
		}
	}

	t.Setenv("ENGINEX_GITHUB_MIRROR", "gh-proxy")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{"https://gh-proxy.org/" + u, u}) {
		t.Fatalf("gh-proxy mode = %v", c)
	}
	t.Setenv("ENGINEX_GITHUB_MIRROR", "off")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{u}) {
		t.Fatalf("off mode = %v", c)
	}
	t.Setenv("ENGINEX_GITHUB_MIRROR", "auto")
	t.Setenv("TZ", "Asia/Shanghai")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{"https://gh-proxy.org/" + u, u}) {
		t.Fatalf("auto CN TZ = %v", c)
	}
	t.Setenv("TZ", "UTC")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{u, "https://gh-proxy.org/" + u}) {
		t.Fatalf("auto non-CN TZ = %v", c)
	}
}

func TestRelayRedirectPolicyBlocksDowngradeAndPrivateAddresses(t *testing.T) {
	for _, bad := range []string{
		"http://github.com/a",
		"https://user:pass@github.com/a",
		"https://127.0.0.1/a",
		"https://localhost/a",
		"https://10.0.0.1/a",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/a",
		"https://[::ffff:127.0.0.1]/a",
	} {
		u, err := url.Parse(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateRelayRedirectURL(u); err == nil {
			t.Errorf("validateRelayRedirectURL(%q) = nil, want error", bad)
		}
	}
	good, _ := url.Parse("https://objects.githubusercontent.com/release/cloudflared")
	if err := validateRelayRedirectURL(good); err != nil {
		t.Fatalf("validateRelayRedirectURL(valid) = %v", err)
	}
}
