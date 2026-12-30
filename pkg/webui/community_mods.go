package webui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/docs/mods"
)

type communityMod struct {
	ID            string            `json:"id"`
	Name          map[string]string `json:"name"`
	Version       string            `json:"version"`
	Author        string            `json:"author"`
	Models        string            `json:"models"`
	Compatibility string            `json:"compatibility"`
	DownloadURL   string            `json:"downloadUrl"`
	SourceURL     string            `json:"sourceUrl"`
	SHA256        string            `json:"sha256"`
	Size          int64             `json:"size"`
}

// Tests can supply a catalog without changing the embedded one.
var communityCatalog []communityMod

// Only an explicitly reviewed community entry can be downloaded. Never use a
// URL from a browser request, an issue body or a locally installed manifest.
var loadCommunityCatalog = sync.OnceValue(func() []communityMod {
	var registry struct {
		Mods []struct {
			communityMod
			Official *bool `json:"official"`
		} `json:"mods"`
	}
	if json.Unmarshal([]byte(modregistry.JSON), &registry) != nil {
		return nil
	}
	var list []communityMod
	for _, m := range registry.Mods {
		if m.Official != nil && !*m.Official && m.Compatibility != "" && m.Size > 0 && m.Size <= 16<<20 &&
			m.DownloadURL == "mods/packages/"+m.filename() && !strings.ContainsAny(m.filename(), "/\\") {
			list = append(list, m.communityMod)
		}
	}
	return list
})

func currentCommunityCatalog() []communityMod {
	if communityCatalog != nil {
		return communityCatalog
	}
	return loadCommunityCatalog()
}

func (m communityMod) filename() string { return m.ID + "-" + m.Version + ".tar.gz" }

// A download is an attachment for the browser. Installation and activation
// stay separate and still pass through the existing device compatibility checks.
func (s *Server) downloadCommunityMod(w http.ResponseWriter, r *http.Request) {
	for _, m := range currentCommunityCatalog() {
		if m.ID != r.PathValue("id") {
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		url := "https://enginexdj.com/" + m.DownloadURL
		// Contributor releases are available even before a new Pages deployment.
		origin, tag, release := strings.Cut(m.SourceURL, "/releases/tag/")
		if release && strings.HasPrefix(origin, "https://github.com/") && tag == "v"+m.Version {
			url = origin + "/releases/download/" + tag + "/" + m.filename()
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) == 1 && via[0].URL.Host == "github.com" && next.URL.Scheme == "https" &&
				next.URL.Host == "release-assets.githubusercontent.com" && next.URL.User == nil {
				return nil
			}
			return http.ErrUseLastResponse
		}}
		if s.cfg.HTTP != nil {
			client.Transport = s.cfg.HTTP.Transport
		}
		res, err := client.Do(req)
		if err != nil {
			fail(w, http.StatusBadGateway, errors.New("mod download unavailable"))
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			fail(w, http.StatusBadGateway, errors.New("mod download unavailable"))
			return
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, m.Size+1))
		sum := sha256.Sum256(data)
		if err != nil || int64(len(data)) != m.Size || hex.EncodeToString(sum[:]) != m.SHA256 {
			fail(w, http.StatusBadGateway, errors.New("mod download failed verification"))
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", "attachment; filename="+m.filename())
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
		return
	}
	http.NotFound(w, r)
}
