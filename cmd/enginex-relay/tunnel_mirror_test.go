package main

import (
	"slices"
	"testing"
)

func TestRelayGitHubMirrorWrapAndCandidates(t *testing.T) {
	u := "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-arm"
	got, ok := relayWrapGitHubMirrorURL(u)
	if !ok || got != "https://gh-proxy.org/"+u {
		t.Fatalf("relayWrapGitHubMirrorURL = (%q, %v)", got, ok)
	}
	for _, blocked := range []string{"http://127.0.0.1:8080/dl", "https://localhost:9443/dl", "https://example.com/dl"} {
		if m, ok := relayWrapGitHubMirrorURL(blocked); ok || m != "" {
			t.Fatalf("blocked URL %q wrapped to %q", blocked, m)
		}
	}

	t.Setenv("ENGINEX_GITHUB_MIRROR", "gh-proxy")
	if c := relayCloudflaredCandidateURLs(u); !slices.Equal(c, []string{"https://gh-proxy.org/" + u}) {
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
