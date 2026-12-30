package webui

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/lazyre"
	"github.com/Cd1s/EngineX-OS/internal/migration"
	"github.com/Cd1s/EngineX-OS/internal/release"
	"github.com/Cd1s/EngineX-OS/internal/releasesig"
)

// EngineX checks its own GitHub repository for releases; the UI pack hides
// Engine's Denon firmware check, whose updates would replace the whole mod.

const (
	defaultGitHubRepo = "LaokeQwQ/EngineX-OS-Prime4Plus"
	// releaseTagName holds the tag of the release a build belongs to, e.g. v5.3.0.4-r2.
	// build-release.sh puts it in the image and build-data-bundle.py in the bundle.
	releaseTagName   = "release-tag"
	stagedUpdateFile = "/data/az01-update.img"
	updateCacheFor   = 10 * time.Minute

	bundleSuffix        = "-EngineX-OS-Data-Bundle.tar.gz"
	realDeckCustomDir   = "/data/enginex"
	realLegacyCustomDir = migration.DataDir
	bundleMaxDown       = 64 << 20  // compressed download
	bundleMaxUnpack     = 128 << 20 // all extracted files together
	gen2ImgPrefix       = "ENGINEX_DATA_BUNDLE"
	gen2ImgMagic        = "ENGINEX_DATA_BUNDLE_IMG_V1\n"
	gen2ImgHeader       = 128
)

// bundleInstallPeak is what a second-generation install needs on top of the download: the
// extracted bundle and, beside it, the copy install.sh stages before it swaps the parts in.
const bundleInstallPeak = 2 * bundleMaxUnpack

var (
	// versionFile: a second-generation deck whose bundle predates 5.3.0.3 still has the real
	// the legacy data directory (#103).
	versionFile = migration.DataDir + "/version.txt"
	// imageVersionFile is where images before 5.3.0.5 keep the version az01_packer.py
	// patch-rootfs --set-version writes (the legacy image config directory; newImageDir since, #234).
	imageVersionFile      = migration.ImageDir + "/version.txt"
	bundleCustomDir       = realDeckCustomDir
	legacyBundleCustomDir = realLegacyCustomDir
	az01UpdateTimeout     = 10 * time.Minute
	bundleInstallTimeout  = 5 * time.Minute
)

func isDeckDataDir(dir string) bool {
	return dir == realDeckCustomDir || dir == realLegacyCustomDir
}

var githubRepoRE = lazyre.New(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

type updateStatus struct {
	Repo            string `json:"repo"`
	Current         string `json:"currentVersion"`
	Latest          string `json:"latestVersion,omitempty"`
	URL             string `json:"releaseUrl,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	// DownloadURL is this model's upgrade image in the release, for Engine's
	// own online updater (Settings → Update).
	DownloadURL string  `json:"downloadUrl,omitempty"`
	Updating    bool    `json:"updating,omitempty"`
	Progress    float64 `json:"progress,omitempty"`
	Error       string  `json:"error,omitempty"`
	checked     time.Time
	mirror      string // invalidate a cached check when the user changes routes
}

func currentVersion(path string) string {
	if b, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(b)) != "" {
		return strings.TrimSpace(string(b))
	}
	return "dev"
}

// update answers GET /v1/enginex/update with the newest release of the repo.
func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	apply := r.URL.Path == "/v1/enginex/update" && r.URL.Query().Get("apply") == "1"
	for {
		s.uiMu.Lock()
		ui := s.loadUI()
		s.uiMu.Unlock()
		s.updateMu.Lock()
		v := s.updateCache
		if v.Updating || (v.Repo == ui.GitHubRepo && v.mirror == ui.GitHubMirror && time.Since(v.checked) <= updateCacheFor) {
			if apply && !v.Updating && v.UpdateAvailable && v.DownloadURL != "" {
				v.Updating, v.Progress, v.Error = true, 0.05, ""
				s.updateCache = v
				go s.applyOnlineUpdate(v.DownloadURL, v.Latest)
			}
			s.updateMu.Unlock()
			respond(w, v)
			return
		}

		// The panel and the deck may poll simultaneously. Only one request
		// fetches a release; neither network I/O nor the mirror settings
		// lookup holds updateMu. Re-check the settings before applying.
		if checking := s.updateChecking; checking != nil {
			s.updateMu.Unlock()
			select {
			case <-checking:
				continue
			case <-r.Context().Done():
				return
			}
		}
		s.updateChecking = make(chan struct{})
		s.updateMu.Unlock()

		// A deck page closing mid-check must not cache "unreachable" (#13).
		fresh := s.checkRelease(context.WithoutCancel(r.Context()), ui.GitHubRepo)
		fresh.mirror = ui.GitHubMirror
		s.updateMu.Lock()
		if !s.updateCache.Updating {
			s.updateCache = fresh
		}
		close(s.updateChecking)
		s.updateChecking = nil
		s.updateMu.Unlock()
	}
}

func hasValidAZ01Image(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 50*1024*1024 {
		return false
	}
	var head [4]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || string(head[:]) != "AZ01" {
		return false
	}
	var tail [16]byte
	if _, err := f.ReadAt(tail[:], st.Size()-16); err != nil {
		return false
	}
	return bytes.Equal(tail[:4], []byte("EOF\x00"))
}

func (s *Server) setUpdateProgress(p float64, errMsg string, done bool) {
	// #451: an update that failed or rolled back was only on the screen; the log download
	// (and the copy the next boot shows) now says so as well.
	if errMsg != "" {
		log.Printf("stream-sync: update: %s (at %.0f%%)", errMsg, p*100)
	} else if done && p >= 1 {
		log.Printf("stream-sync: update: installed")
	}
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.updateCache.Progress = p
	if errMsg != "" {
		s.updateCache.Error = errMsg
	}
	if done {
		s.updateCache.Updating = false
	}
}

// hasMatchingStagedImage reports whether path already holds the image of downloadURL with the
// signed SHA-256 want; a file of an earlier build under the same URL is downloaded again.
func hasMatchingStagedImage(path, downloadURL, want string) bool {
	if b, err := os.ReadFile(path + ".url"); err != nil || strings.TrimSpace(string(b)) != downloadURL {
		return false
	}
	return hasValidAZ01Image(path) && hasDigest(path, want)
}

// applyOnlineUpdate installs the update at downloadURL of the release tag (#239). It first
// verifies the release signature, that it is the signature of this tag and that the tag is newer
// than the installed release, and takes the file's signed SHA-256 from it, then downloads the file
// itself within the free-space budget and checks that digest before anything is applied. Engine's own updater is not handed the URL:
// it would download the file again, unchecked.
func (s *Server) applyOnlineUpdate(downloadURL, tag string) {
	want, msg := s.signedAssetDigest(downloadURL, tag)
	if msg != "" {
		s.setUpdateProgress(0, msg, true)
		return
	}
	if strings.HasSuffix(downloadURL, bundleSuffix) {
		s.applyDataBundleUpdate(downloadURL, want)
		return
	}
	customDir := s.customDir()
	staged := stagedUpdateFile
	if !isDeckDataDir(customDir) {
		_ = os.MkdirAll(customDir, 0o700)
		staged = filepath.Join(customDir, "az01-update.img")
	}
	if !hasMatchingStagedImage(staged, downloadURL, want) {
		part := staged + ".part"
		_ = os.Remove(part)
		_ = os.Remove(staged + ".url")
		_ = os.Remove(staged) // not this release's image: it only holds space the download may need
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		hc := s.cfg.HTTP
		if hc == nil {
			hc = &http.Client{Timeout: 20 * time.Minute}
		}
		// Second-generation images carry a bundle that is unpacked and staged next to the download.
		var unpack int64
		if dataBundleBoards[imagePrefix(deviceCompatible())] {
			unpack = bundleInstallPeak
		}
		candidates := s.githubCandidateURLs(ctx, downloadURL)
		downloaded := false
		lastMsg := "update download failed"
		for i, cand := range candidates {
			hasFallback := i < len(candidates)-1 && ctx.Err() == nil
			resp, err := githubDoCandidateGET(ctx, hc, downloadURL, cand.url, i, len(candidates), nil)
			if err != nil || resp.StatusCode != http.StatusOK {
				if resp != nil {
					resp.Body.Close()
				}
				lastMsg = "update download failed"
				if hasFallback {
					continue
				}
				cancel()
				s.setUpdateProgress(0, lastMsg, true)
				return
			}
			limit, nospace := downloadBudget(filepath.Dir(staged), resp.ContentLength, unpack, updateMaxDownload)
			if nospace != "" {
				resp.Body.Close()
				cancel()
				s.setUpdateProgress(0, nospace, true)
				return
			}
			out, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				resp.Body.Close()
				cancel()
				s.setUpdateProgress(0, "cannot write /data/az01-update.img", true)
				return
			}
			total := resp.ContentLength
			var written int64
			sum := sha256.New()
			buf := make([]byte, 256*1024)
			retry := false
			for {
				n, rerr := resp.Body.Read(buf)
				if n > 0 {
					written += int64(n)
					if written > limit {
						out.Close()
						resp.Body.Close()
						_ = os.Remove(part)
						if limit < updateMaxDownload {
							cancel()
							s.setUpdateProgress(0, msgUpdateNoSpace, true) // more than the room left for it
							return
						}
						lastMsg = "update download too large"
						if hasFallback {
							retry = true
							break
						}
						cancel()
						s.setUpdateProgress(0, lastMsg, true)
						return
					}
					sum.Write(buf[:n])
					if _, werr := out.Write(buf[:n]); werr != nil {
						out.Close()
						resp.Body.Close()
						cancel()
						_ = os.Remove(part)
						s.setUpdateProgress(0, "disk write failed", true)
						return
					}
					if total > 0 {
						p := 0.05 + 0.88*(float64(written)/float64(total))
						if p > 0.93 {
							p = 0.93
						}
						s.setUpdateProgress(p, "", false)
					}
				}
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					out.Close()
					resp.Body.Close()
					_ = os.Remove(part)
					lastMsg = "download interrupted"
					if hasFallback {
						retry = true
						break
					}
					cancel()
					s.setUpdateProgress(0, lastMsg, true)
					return
				}
			}
			if retry {
				continue
			}
			syncErr := out.Sync()
			closeErr := out.Close()
			resp.Body.Close()
			if syncErr != nil || closeErr != nil {
				_ = os.Remove(part)
				cancel()
				s.setUpdateProgress(0, "disk write failed", true)
				return
			}
			if hex.EncodeToString(sum.Sum(nil)) != want {
				_ = os.Remove(part)
				lastMsg = msgUpdateMismatch
				if hasFallback {
					continue
				}
				cancel()
				s.setUpdateProgress(0, msgUpdateMismatch, true)
				return
			}
			downloaded = true
			break
		}
		cancel()
		if !downloaded {
			s.setUpdateProgress(0, lastMsg, true)
			return
		}
		if s.tryApplyGen2Image(part) {
			return
		}
		if !hasValidAZ01Image(part) || os.Rename(part, staged) != nil {
			_ = os.Remove(part)
			s.setUpdateProgress(0, "downloaded image failed AZ01 check", true)
			return
		}
		_ = os.WriteFile(staged+".url", []byte(downloadURL+"\n"), 0o644)
	}
	s.setUpdateProgress(0.97, "", false)
	if err := guardHostCommand(az01UpdateBin); err != nil {
		s.setUpdateProgress(0, err.Error(), true)
		return
	}
	cmdCtx, cmdCancel := context.WithTimeout(context.Background(), az01UpdateTimeout)
	defer cmdCancel()
	cmd := exec.CommandContext(cmdCtx, az01UpdateBin, "--file", staged)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		s.setUpdateProgress(0, "az01-update: "+msg, true)
		return
	}
	// az01-update restarts the deck once it has installed the image, so the
	// deck shows "installing" until then. If the deck is still up after the
	// grace period nothing will restart it: release the state, or every later
	// try was refused as "updating" until a power cycle (BH-GC2-4).
	s.setUpdateProgress(1.0, "", false)
	time.AfterFunc(updateRebootGrace, func() {
		s.setUpdateProgress(0, "az01-update finished but the deck did not restart; try again", true)
	})
}

var (
	az01UpdateBin     = "/usr/sbin/az01-update"
	updateRebootGrace = 3 * time.Minute
)

// tryApplyGen2Image handles a 2nd-generation *-Update.img (128-byte ENGINEX_DATA_BUNDLE_IMG_V1
// header + Data-Bundle.tar.gz) when the background download fallback ran instead of Engine's
// Quit-to-Updater path. Returns false only if part is not a 2nd-gen bundle image.
func (s *Server) tryApplyGen2Image(part string) bool {
	f, err := os.Open(part)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [gen2ImgHeader]byte
	n, _ := io.ReadFull(f, head[:])
	if !bytes.HasPrefix(head[:n], []byte(gen2ImgPrefix)) && !dataBundleBoards[imagePrefix(deviceCompatible())] {
		return false
	}
	_ = os.Remove(part)
	if s.isGen2Locked() {
		s.setUpdateProgress(0, "gen2 .img update is locked", true)
		return true
	}
	st, err := f.Stat()
	if err != nil || n != gen2ImgHeader || string(head[:len(gen2ImgMagic)]) != gen2ImgMagic ||
		head[len(gen2ImgMagic)+64] != '\n' || st.Size() <= gen2ImgHeader || st.Size()-gen2ImgHeader > bundleMaxDown {
		s.setUpdateProgress(0, "downloaded image failed SHA-256 check", true)
		return true
	}
	wantHex := strings.ToLower(string(head[len(gen2ImgMagic) : len(gen2ImgMagic)+64]))
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil || hex.EncodeToString(h.Sum(nil)) != wantHex {
		s.setUpdateProgress(0, "downloaded image failed SHA-256 check", true)
		return true
	}
	if _, err := f.Seek(gen2ImgHeader, io.SeekStart); err != nil {
		s.setUpdateProgress(0, "downloaded image failed SHA-256 check", true)
		return true
	}
	s.applyDataBundleFromReader(f)
	return true
}

func (s *Server) installedVersion() string {
	if s.cfg.VersionFile != "" {
		return currentVersion(s.cfg.VersionFile)
	}
	current := "dev"
	// The newest installed runtime or flashed image release (#13, #218); the image's version is
	// in /etc/enginex since 5.3.0.5, in the legacy image config directory before (#234).
	for _, p := range []string{filepath.Join(s.customDir(), "version.txt"), versionFile, filepath.Join(newImageDir, "version.txt"), imageVersionFile} {
		if v := currentVersion(p); v != "dev" && (current == "dev" || releasesig.NewerVersion(v, current)) {
			current = v
		}
	}
	return current
}

// imageReleaseTagFile is the release tag of a first-generation image before 5.3.0.5.
var imageReleaseTagFile = migration.ImageDir + "/" + releaseTagName

// newImageDir is where first-generation images keep version.txt and release-tag since
// 5.3.0.5 (#234); the legacy image config directory is a link to it there. Read first, then the old directory.
var newImageDir = "/etc/enginex"

// installedRelease is what a release tag is compared with: the tag baked into the
// installed image or bundle, else the installed version (releasesig.InstalledRelease).
func (s *Server) installedRelease() string {
	candidates := []string{filepath.Join(newImageDir, releaseTagName), imageReleaseTagFile, filepath.Join(s.customDir(), "bundle", releaseTagName)}
	if s.cfg.VersionFile == "" {
		candidates = append(candidates, filepath.Join(bundleCustomDir, "bundle", releaseTagName))
	}
	tags := make([]string, len(candidates))
	for i, f := range candidates {
		tags[i] = currentVersion(f)
	}
	return releasesig.InstalledRelease(s.installedVersion(), tags)
}

var reReleaseSuffix = lazyre.New(`^r[1-9]\d?$`)

// installedReRelease is the "r3" of an installed v5.4.0.5-r3, "" for the version's first release.
func (s *Server) installedReRelease(version string) string {
	if tail, ok := strings.CutPrefix(strings.TrimPrefix(s.installedRelease(), "v"), version+"-"); ok && reReleaseSuffix.MatchString(tail) {
		return tail
	}
	return ""
}

var githubWebBase = "https://github.com"

type githubReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

type githubReleaseResp struct {
	Tag        string               `json:"tag_name"`
	URL        string               `json:"html_url"`
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Assets     []githubReleaseAsset `json:"assets"`
}

// API mirrors are a transport, not a source of download destinations.
// Require the advertised release and asset names to refer to the same
// GitHub repository and tag. The payload must still pass signedAssetDigest.
func (r githubReleaseResp) matchesGitHubRelease(repo string) bool {
	if r.Tag == "" || strings.ContainsAny(r.Tag, "/\\") || r.Tag == "." || r.Tag == ".." {
		return false
	}
	base := "https://github.com/" + repo + "/releases/"
	if r.URL != "" && !strings.EqualFold(r.URL, base+"tag/"+url.PathEscape(r.Tag)) {
		return false
	}
	for _, a := range r.Assets {
		if a.Name == "" || strings.ContainsAny(a.Name, "/\\") || a.Name == "." || a.Name == ".." {
			return false
		}
		u, err := url.Parse(a.URL)
		if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.User != nil ||
			u.RawQuery != "" || u.Fragment != "" || !strings.EqualFold(u.Path, "/"+repo+"/releases/download/"+r.Tag+"/"+a.Name) ||
			!strings.HasSuffix(u.Path, "/"+r.Tag+"/"+a.Name) {
			return false
		}
	}
	return true
}

func (r githubReleaseResp) hasSignedUpdateImage(prefix string) bool {
	if prefix == "" {
		return false
	}
	var hasImg, hasSums, hasSig bool
	for _, a := range r.Assets {
		if strings.HasPrefix(a.Name, prefix+"-") && strings.HasSuffix(a.Name, "-Update.img") && strings.HasPrefix(a.URL, "https://") {
			hasImg = true
		}
		if a.Name == releasesig.SumsAssetName {
			hasSums = true
		}
		if a.Name == releasesig.SigAssetName {
			hasSig = true
		}
	}
	return hasImg && hasSums && hasSig
}

func (s *Server) fetchJSONCandidates(ctx context.Context, hc *http.Client, rawURL string, h http.Header, decode func(io.Reader) bool) (lastStatus int, sawInvalidBody, sawTransportErr, ok bool) {
	candidates := s.githubCandidateURLs(ctx, rawURL)
	for i, cand := range candidates {
		hasFallback := i < len(candidates)-1 && ctx.Err() == nil
		resp, err := githubDoCandidateGET(ctx, hc, rawURL, cand.url, i, len(candidates), h)
		if err != nil {
			lastStatus = 0
			sawTransportErr = true
			if hasFallback {
				continue
			}
			return lastStatus, sawInvalidBody, sawTransportErr, false
		}
		if resp.StatusCode != http.StatusOK {
			lastStatus = resp.StatusCode
			resp.Body.Close()
			if hasFallback {
				continue
			}
			return lastStatus, sawInvalidBody, sawTransportErr, false
		}
		decodedOK := decode(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if !decodedOK {
			sawInvalidBody = true
			lastStatus = 0
			if hasFallback {
				continue
			}
			return lastStatus, sawInvalidBody, sawTransportErr, false
		}
		return http.StatusOK, false, false, true
	}
	return lastStatus, sawInvalidBody, sawTransportErr, false
}

var releaseHrefRE = lazyre.New(`href="([^"]+)"`)

func extractReleaseTagFromPath(urlPath string) string {
	const marker = "/releases/tag/"
	idx := strings.Index(urlPath, marker)
	if idx < 0 {
		return ""
	}
	tag := urlPath[idx+len(marker):]
	if q := strings.IndexAny(tag, "?#/\"'<> \t\r\n"); q >= 0 {
		tag = tag[:q]
	}
	if decoded, err := url.PathUnescape(tag); err == nil {
		tag = decoded
	}
	return strings.TrimSpace(tag)
}

func (s *Server) fetchWebExpandedAssets(ctx context.Context, hc *http.Client, repo, tag string) ([]githubReleaseAsset, bool) {
	webBase := strings.TrimRight(githubWebBase, "/")
	rawAssetsURL := webBase + "/" + repo + "/releases/expanded_assets/" + url.PathEscape(tag)
	cands := s.githubCandidateURLs(ctx, rawAssetsURL)
	for i, cand := range cands {
		hasFallback := i < len(cands)-1 && ctx.Err() == nil
		resp, err := githubDoCandidateGET(ctx, hc, rawAssetsURL, cand.url, i, len(cands), nil)
		if err != nil {
			if hasFallback {
				continue
			}
			return nil, false
		}
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		status := resp.StatusCode
		resp.Body.Close()
		if rerr != nil || status != http.StatusOK {
			if hasFallback {
				continue
			}
			return nil, false
		}
		needle := "/" + repo + "/releases/download/"
		seen := make(map[string]bool)
		var out []githubReleaseAsset
		for _, m := range releaseHrefRE.FindAllSubmatch(body, -1) {
			href := string(m[1])
			idx := strings.Index(href, needle)
			if idx < 0 {
				continue
			}
			rest := href[idx+len(needle):]
			parts := strings.SplitN(rest, "/", 2)
			if len(parts) != 2 {
				continue
			}
			if releaseTag, err := url.PathUnescape(parts[0]); err != nil || releaseTag != tag {
				continue
			}
			name := parts[1]
			if q := strings.IndexAny(name, "?#"); q >= 0 {
				name = name[:q]
			}
			if decoded, derr := url.PathUnescape(name); derr == nil {
				name = decoded
			}
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\") || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, githubReleaseAsset{
				Name: name,
				URL:  webBase + needle + url.PathEscape(tag) + "/" + url.PathEscape(name),
			})
		}
		if len(out) > 0 || !hasFallback {
			return out, true
		}
	}
	return nil, false
}

func (s *Server) checkReleaseWebFallback(ctx context.Context, hc *http.Client, repo, prefix string) (githubReleaseResp, bool) {
	webBase := strings.TrimRight(githubWebBase, "/")
	if !strings.HasPrefix(webBase, "https://") {
		return githubReleaseResp{}, false
	}
	latestWebURL := webBase + "/" + repo + "/releases/latest"
	cands := s.githubCandidateURLs(ctx, latestWebURL)
	var latestTag string
	for i, cand := range cands {
		hasFallback := i < len(cands)-1 && ctx.Err() == nil
		resp, err := githubDoCandidateGET(ctx, hc, latestWebURL, cand.url, i, len(cands), nil)
		if err != nil {
			if hasFallback {
				continue
			}
			break
		}
		finalPath := ""
		if resp.Request != nil && resp.Request.URL != nil {
			finalPath = resp.Request.URL.Path
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		status := resp.StatusCode
		resp.Body.Close()
		if status == http.StatusOK {
			latestTag = extractReleaseTagFromPath(finalPath)
			if latestTag == "" {
				latestTag = extractReleaseTagFromPath(string(body))
			}
			if latestTag != "" {
				break
			}
		}
		if !hasFallback {
			break
		}
	}
	if latestTag != "" {
		if assets, ok := s.fetchWebExpandedAssets(ctx, hc, repo, latestTag); ok {
			rel := githubReleaseResp{
				Tag:    latestTag,
				URL:    webBase + "/" + repo + "/releases/tag/" + url.PathEscape(latestTag),
				Assets: assets,
			}
			if prefix == "" || rel.hasSignedUpdateImage(prefix) {
				return rel, true
			}
		}
	}
	if prefix == "" {
		return githubReleaseResp{}, false
	}
	// If latest web tag had no assets, inspect recent release tags on the HTML releases page.
	listWebURL := webBase + "/" + repo + "/releases"
	cands = s.githubCandidateURLs(ctx, listWebURL)
	var tags []string
	for i, cand := range cands {
		hasFallback := i < len(cands)-1 && ctx.Err() == nil
		resp, err := githubDoCandidateGET(ctx, hc, listWebURL, cand.url, i, len(cands), nil)
		if err != nil {
			if hasFallback {
				continue
			}
			break
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		status := resp.StatusCode
		resp.Body.Close()
		if status != http.StatusOK {
			if hasFallback {
				continue
			}
			break
		}
		needle := "/" + repo + "/releases/tag/"
		for _, m := range releaseHrefRE.FindAllSubmatch(body, -1) {
			href := string(m[1])
			if !strings.Contains(href, needle) {
				continue
			}
			t := extractReleaseTagFromPath(href)
			if t != "" && !slices.Contains(tags, t) {
				tags = append(tags, t)
				if len(tags) >= 8 {
					break
				}
			}
		}
		break
	}
	for _, t := range tags {
		if t == latestTag {
			continue
		}
		assets, ok := s.fetchWebExpandedAssets(ctx, hc, repo, t)
		if !ok {
			continue
		}
		cand := githubReleaseResp{
			Tag:    t,
			URL:    webBase + "/" + repo + "/releases/tag/" + url.PathEscape(t),
			Assets: assets,
		}
		if cand.hasSignedUpdateImage(prefix) {
			return cand, true
		}
	}
	return githubReleaseResp{}, false
}

func (s *Server) checkRelease(ctx context.Context, repo string) updateStatus {
	current := s.installedVersion()
	v := updateStatus{Repo: repo, Current: current, checked: time.Now()}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	base := s.cfg.GitHubURL
	if base == "" {
		base = "https://api.github.com"
	}
	rawURL := base + "/repos/" + repo + "/releases/latest"
	h := http.Header{"Accept": {"application/vnd.github+json"}}
	hc := s.cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	prefix := imagePrefix(deviceCompatible())

	var rel githubReleaseResp
	var missingTag bool
	lastStatus, sawInvalidBody, sawTransportErr, decoded := s.fetchJSONCandidates(ctx, hc, rawURL, h, func(body io.Reader) bool {
		var cand githubReleaseResp
		if json.NewDecoder(body).Decode(&cand) != nil {
			return false
		}
		// Missing tags are a failed attempt, not proof the deck is current.
		if strings.TrimSpace(cand.Tag) == "" {
			missingTag = true
			return false
		}
		if cand.Draft || cand.Prerelease || (s.cfg.GitHubURL == "" && !cand.matchesGitHubRelease(repo)) {
			return false
		}
		rel = cand
		return true
	})
	webAllowed := s.cfg.GitHubURL == "" || (githubWebBase != "https://github.com" && strings.HasPrefix(githubWebBase, "https://"))
	rateLimited := lastStatus == http.StatusForbidden || lastStatus == http.StatusTooManyRequests
	if !decoded && webAllowed && (rateLimited || (sawTransportErr && !sawInvalidBody && prefix != "")) {
		if webRel, ok := s.checkReleaseWebFallback(ctx, hc, repo, prefix); ok {
			rel = webRel
			decoded = true
		}
	}
	if !decoded {
		v.Error = "GitHub unreachable"
		if lastStatus == http.StatusNotFound {
			v.Error = "no release found (no releases yet, or the repository is private)"
		} else if missingTag && lastStatus == 0 {
			v.Error = "missing release tag"
		}
		v.checked = time.Now().Add(time.Minute - updateCacheFor) // retry failures after a minute
		return v
	}

	// If /releases/latest points to an asset-less release (e.g. a tag whose asset build failed),
	// fall back to recent signed releases that actually ship this model's *-Update.img.
	if prefix != "" && (!dataBundleBoards[prefix] || !s.isGen2Locked()) && len(rel.Assets) == 0 {
		var list []githubReleaseResp
		listURL := base + "/repos/" + repo + "/releases?per_page=10"
		if listStatus, listInvalid, listTransportErr, ok := s.fetchJSONCandidates(ctx, hc, listURL, h, func(body io.Reader) bool {
			var items []githubReleaseResp
			if json.NewDecoder(body).Decode(&items) != nil {
				return false
			}
			list = items
			return true
		}); ok {
			for _, cand := range list {
				if cand.Draft || cand.Prerelease || strings.TrimSpace(cand.Tag) == "" {
					continue
				}
				if (s.cfg.GitHubURL != "" || cand.matchesGitHubRelease(repo)) && cand.hasSignedUpdateImage(prefix) {
					rel = cand
					break
				}
			}
		} else if webAllowed && (listStatus == http.StatusForbidden || listStatus == http.StatusTooManyRequests || (listTransportErr && !listInvalid)) {
			if webRel, ok := s.checkReleaseWebFallback(ctx, hc, repo, prefix); ok && len(webRel.Assets) > 0 {
				rel = webRel
			}
		}
	}

	v.Latest, v.URL = rel.Tag, rel.URL
	v.UpdateAvailable = releasesig.NewerVersion(rel.Tag, s.installedRelease())
	if prefix != "" {
		// All models use <PREFIX>-<version>-...Update.img; Gen-2 images carry the /data bundle.
		find := func(suffix string) string {
			for _, a := range rel.Assets {
				if strings.HasPrefix(a.Name, prefix+"-") && strings.HasSuffix(a.Name, suffix) && strings.HasPrefix(a.URL, "https://") {
					return a.URL
				}
			}
			return ""
		}
		// Phased Gen-2 *-Update.img migration (#215):
		//   - 5.3.0.4: checkRelease preferred -Update.img with a legacy bundle fallback.
		//   - 5.3.0.5 (this bridge build): detect only -Update.img. Releases keep the legacy bundles
		//     one final time for 5.3.0.2/5.3.0.3/early-5.3.0.4 updaters and installer compatibility.
		//   - 5.3.0.6+ (final): Retire *-Data-Bundle.tar.gz from build-release.sh and GitHub Releases; all 16 models
		//     use *-Update.img exclusively for USB, OTA, and EngineX-Installer.
		if !dataBundleBoards[prefix] || !s.isGen2Locked() {
			v.DownloadURL = find("-Update.img")
		}
	}
	return v
}

// deviceCompatiblePath lists the board's device-tree compatible strings.
var deviceCompatiblePath = sysfsCompatiblePath

const sysfsCompatiblePath = "/sys/firmware/devicetree/base/compatible"

// The deck's own device tree does not change while it runs, and deviceCompatible has dozens of callers, several
// in every answer to the UI pack's poll (about a sixth of its CPU): the sysfs file is read until it gives a
// value, then that value is kept. A test that points deviceCompatiblePath elsewhere reads its file every time.
var (
	deviceCompatibleMu     sync.Mutex
	deviceCompatibleCached []string
	readDeviceCompatible   = os.ReadFile
)

func deviceCompatible() []string {
	path := deviceCompatiblePath
	if path != sysfsCompatiblePath {
		return parseCompatible(readDeviceCompatible(path))
	}
	deviceCompatibleMu.Lock()
	defer deviceCompatibleMu.Unlock()
	if deviceCompatibleCached == nil {
		deviceCompatibleCached = parseCompatible(readDeviceCompatible(path))
	}
	return slices.Clone(deviceCompatibleCached)
}

func parseCompatible(b []byte, err error) []string {
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
}

// imagePrefixes name each model's upgrade image as Denon does (SC5000-…-Update.img).
var imagePrefixes = map[string]string{
	"inmusic,jp07": "SC5000", "inmusic,jp08": "SC5000M", "inmusic,jp11": "PRIMEGO",
	"inmusic,jp13": "SC6000", "inmusic,jp14": "SC6000M",
	"inmusic,jc11": "PRIME4", "inmusic,jc16": "PRIME2", "inmusic,nh08": "MIXSTREAMPRO",
	// The second generation (SC LIVE 4/2, PRIME 4+, PRIME GO+, Mixstream Pro+ / Pro Go;
	// #61, #68, #69) installs the bundle inside its own .img. Its prefix keeps a PRIME 4+ off
	// the first PRIME 4 image and a Mixstream Pro+ off the Mixstream Pro one.
	"inmusic,jp21": "SCLIVE4", "inmusic,jp20": "SCLIVE2",
	"inmusic,jc11s": "PRIME4PLUS", "inmusic,jp11s": "PRIMEGOPLUS",
	"inmusic,nh08s": "MIXSTREAMPROPLUS", "inmusic,nh10": "MIXSTREAMPROGO",
	// PRIME 4 G2 / SYSTEM ONE: the 64-bit AZ04 bundle-carrying images (#76).
	"inmusic,jp24": "PRIME4G2", "inmusic,rmz2": "SYSTEMONE",
}

// dataBundleBoards install their .img payload under /data rather than replacing rootfs (#86, #215).
var dataBundleBoards = map[string]bool{"SCLIVE4": true, "SCLIVE2": true, "PRIME4PLUS": true, "PRIMEGOPLUS": true,
	"MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true, "PRIME4G2": true, "SYSTEMONE": true}

// playerBoards are the standalone players: no channel faders, no built-in mixer (#52).
var playerBoards = map[string]bool{"SC5000": true, "SC5000M": true, "SC6000": true, "SC6000M": true}

// fourDeckBoards support 4-deck layout and shadow decks: the 4 standalone 2-layer
// players (#49) plus the 4 native 4-deck all-in-one consoles (#160).
var fourDeckBoards = map[string]bool{
	"SC5000": true, "SC5000M": true, "SC6000": true, "SC6000M": true,
	"PRIME4": true, "PRIME4PLUS": true, "SCLIVE4": true, "PRIME4G2": true,
}

// consoleLineBoards are the all-in-ones that can show a linked unit on a channel set to
// Line / AUX (console_line_view, console linking stage 1): PRIME 4, PRIME 4+, SC LIVE 4, PRIME 4 G2.
var consoleLineBoards = map[string]bool{"PRIME4": true, "PRIME4PLUS": true, "SCLIVE4": true, "PRIME4G2": true}

// mixstreamBoards are the compact 4-pad Numark Mixstream consoles (hasNHFx, no AutoLoop knob; #166).
var mixstreamBoards = map[string]bool{"MIXSTREAMPRO": true, "MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true}

// parameterButtonBoards have physical Parameter arrows and the controller's Parameter module.
var parameterButtonBoards = map[string]bool{
	"JP07": true, "JP08": true, "JP13": true, "JP14": true,
	"JC11": true, "JC11S": true, "JC16": true, "JC20": true,
	"JP20": true, "JP21": true, "JP24": true, "RMZ2": true,
	"SC5000": true, "SC5000M": true, "SC6000": true, "SC6000M": true,
	"PRIME4": true, "PRIME2": true, "SCLIVE4": true, "SCLIVE2": true,
	"PRIME4PLUS": true, "PRIME4G2": true, "SYSTEMONE": true,
}

// noTrackSkipKeyBoards lack physical Previous/Next Track keys (#146).
var noTrackSkipKeyBoards = map[string]bool{
	"PRIMEGO": true, "PRIMEGOPLUS": true,
	"MIXSTREAMPRO": true, "MIXSTREAMPROPLUS": true, "MIXSTREAMPROGO": true,
}

// sharedFXBoards have two effect units for all channels (Engine's sendEffectSlots) and no effect of a channel's own.
var sharedFXBoards = map[string]bool{"PRIME4": true, "PRIME4PLUS": true, "PRIME4G2": true}

// az04Boards run the 64-bit AZ04 Engine (Stems stays stock).
var az04Boards = map[string]bool{"PRIME4G2": true, "SYSTEMONE": true}

// dvsBoards have an input for a turntable that the software hears by itself (tools/ui-mod/dvs_rt.h has the same list).
// PRIME GO, PRIME GO+ and PRIME 2 mix AUX in after Engine and capture only the finished mix; SC LIVE 2 and the Mixstreams
// have no such input; the players have none at all.
var dvsBoards = map[string]bool{"PRIME4": true, "PRIME4PLUS": true, "PRIME4G2": true, "SCLIVE4": true, "SYSTEMONE": true}

// dvsMicBoards take Deck 2's turntable on their two microphone inputs, MIC 1 left and MIC 2 right (dvs_rt_mic_pair): both are silent
// for as long as Deck 2 has DVS on.
var dvsMicBoards = map[string]bool{"SYSTEMONE": true, "SCLIVE4": true}

// dvsDecks is how many decks, from Deck 1 on, a turntable can play on a board: SC LIVE 4 and SYSTEM ONE have one line input for it
// (AUX), and that is Deck 1's (dvs_rt_capture_pair_for_board); Deck 2's goes to their microphones.
func dvsDecks(board string) int {
	switch {
	case !dvsBoards[board]:
		return 0
	case dvsMicBoards[board]:
		return 2
	}
	return 4
}

// motorizedBoards use motorized platters (HighSpeedMotorAssignment / timecode) rather
// than capacitive jog wheels with HighSpeedJogWheelAssignment.invert (#213).
var motorizedBoards = map[string]bool{"SC5000M": true, "SC6000M": true, "SYSTEMONE": true}

func imagePrefix(compatible []string) string {
	for _, c := range compatible {
		if p := imagePrefixes[c]; p != "" {
			return p
		}
	}
	return ""
}

// customDir is where the deck keeps EngineX's /data install (/data/enginex, or the dir of the test VersionFile).
func (s *Server) customDir() string {
	if s.cfg.VersionFile != "" {
		return filepath.Dir(s.cfg.VersionFile)
	}
	if st, err := os.Lstat(bundleCustomDir); err == nil && st.IsDir() {
		if _, berr := os.Stat(filepath.Join(bundleCustomDir, "bundle")); berr == nil {
			return bundleCustomDir
		}
		if _, verr := os.Stat(filepath.Join(bundleCustomDir, "version.txt")); verr == nil {
			return bundleCustomDir
		}
	}
	if target, err := filepath.EvalSymlinks(legacyBundleCustomDir); err == nil && target != "" {
		return target
	}
	return bundleCustomDir
}

// isGen2Unlocked reports whether the *-Update.img upgrade path is open (#119, #215):
// true whenever gen2-locked is absent and either customDir is the deck's /data runtime dir
// or gen2-unlocked exists, keeping GET /v1/enginex/unlock-gen2 consistent with checkRelease.
func (s *Server) isGen2Unlocked() bool {
	if s.isGen2Locked() {
		return false
	}
	dir := s.customDir()
	if isDeckDataDir(dir) {
		return true
	}
	_, err := os.Stat(filepath.Join(dir, "gen2-unlocked"))
	return err == nil
}

// isGen2Locked reports whether the *-Update.img path was explicitly disabled via gen2-locked (#215).
func (s *Server) isGen2Locked() bool {
	_, err := os.Stat(filepath.Join(s.customDir(), "gen2-locked"))
	return err == nil
}

// applyDataBundleUpdate downloads a second-generation /data bundle, unpacks it
// into a scratch directory next to the install and lets its own install.sh
// verify SHA256SUMS and swap the parts in (#86).
func (s *Server) applyDataBundleUpdate(downloadURL, want string) {
	fail := func(msg string) { s.setUpdateProgress(0, msg, true) }
	customDir := s.customDir()
	if err := os.MkdirAll(customDir, 0o700); err != nil {
		fail("cannot write " + customDir)
		return
	}
	work, err := os.MkdirTemp(customDir, ".ota-bundle-*")
	if err != nil {
		fail("cannot write " + customDir)
		return
	}
	doneWork := registerActiveWorkDir(work)
	defer doneWork()
	defer os.RemoveAll(work)
	archive := filepath.Join(work, "bundle.tar.gz")
	if msg := s.downloadBundle(downloadURL, archive, want); msg != "" {
		fail(msg)
		return
	}
	f, err := os.Open(archive)
	if err != nil {
		fail("invalid data bundle archive")
		return
	}
	defer f.Close()
	s.installDataBundleReader(f, work)
}

// applyDataBundleFromReader unpacks a Data-Bundle.tar.gz stream into a scratch directory
// under customDir and runs its install.sh (#119).
func (s *Server) applyDataBundleFromReader(r io.Reader) {
	fail := func(msg string) { s.setUpdateProgress(0, msg, true) }
	customDir := s.customDir()
	if err := os.MkdirAll(customDir, 0o700); err != nil {
		fail("cannot write " + customDir)
		return
	}
	work, err := os.MkdirTemp(customDir, ".ota-bundle-*")
	if err != nil {
		fail("cannot write " + customDir)
		return
	}
	doneWork := registerActiveWorkDir(work)
	defer doneWork()
	defer os.RemoveAll(work)
	s.installDataBundleReader(r, work)
}

func (s *Server) installDataBundleReader(r io.Reader, work string) {
	fail := func(msg string) { s.setUpdateProgress(0, msg, true) }
	customDir := s.customDir()
	top, err := unpackBundleReader(r, filepath.Join(work, "x"))
	if err != nil {
		fail(err.Error())
		return
	}
	s.setUpdateProgress(0.90, "", false)
	// Decided before anything is written: an older release than the installed one is not
	// activated in place (#234).
	older := release.Older(s.installedVersion(), s.installedRelease(),
		currentVersion(filepath.Join(top, "version.txt")), currentVersion(filepath.Join(top, releaseTagName)))
	if older {
		fail("bundle downgrade is no longer supported; upgrade to the latest EngineX OS")
		return
	}
	cmdCtx, cmdCancel := context.WithTimeout(context.Background(), bundleInstallTimeout)
	defer cmdCancel()
	cmd := exec.CommandContext(cmdCtx, "sh", filepath.Join(top, "install.sh"))
	cmd.Env = os.Environ()
	if !isDeckDataDir(customDir) { // sandbox / test: no /data to write the runtime dir or ALSA file to
		// Tests install outside the deck's /data.
		alsa := filepath.Join(customDir, "alsa-conf.d")
		cmd.Env = append(cmd.Env,
			"ENGINEX_CUSTOM="+customDir, "ENGINEX_ALSA_OVERLAY="+alsa,
		)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		fail("bundle install: " + msg)
		return
	}
	os.RemoveAll(work) // before reporting done: a client polling for Done must not see the scratch dir
	customDir = s.customDir()
	s.updateMu.Lock()
	s.updateCache.Current = s.installedVersion()
	s.updateCache.UpdateAvailable = false
	s.updateMu.Unlock()
	if activatesOnDeck(customDir) {
		if launchActivation(activationScript(customDir)) {
			s.setUpdateProgress(1.0, "", true)
		} else {
			// systemd-run unavailable/failed: do not kill stream-sync in a shared cgroup.
			// Keep stream-sync running so the screen displays the prompt to reboot.
			s.setUpdateProgress(1.0, "Update installed. Please reboot your deck.", true)
		}
	} else {
		s.setUpdateProgress(1.0, "", true)
	}
}

// activationScript restarts the current services after a repair or upgrade.
func activationScript(customDir string) string {
	return `sleep 2; pkill -f '[e]nginex-suite (stream-sync|rb-bridge|enginex-deemixd)|` + migration.SuitePattern + ` (stream-sync|rb-bridge|` + migration.Deemix + `)'; sleep 1; exec sh ` +
		customDir + `/bundle/boot-activate.sh`
}

var (
	// activatesOnDeck: only the deck's own /data install is activated; tests replace it.
	activatesOnDeck = isDeckDataDir
	// launchActivation runs script in a transient systemd service, so ending stream-sync does not
	// end the activation along with stream-sync's cgroup; false when it could not. Tests replace it.
	launchActivation = func(script string) bool {
		if err := guardHostCommand("systemd-run"); err != nil {
			log.Printf("stream-sync: %v", err)
			return false
		}
		if _, err := exec.LookPath("systemd-run"); err != nil {
			return false
		}
		// systemd-run submits the transient unit to PID 1 and returns immediately.
		if out, err := exec.Command("systemd-run", "--description=EngineX OTA Activation", "sh", "-c", script).CombinedOutput(); err != nil {
			log.Printf("stream-sync: systemd-run ota activation failed: %v (%s)", err, strings.TrimSpace(string(out)))
			return false
		}
		return true
	}
)

// downloadBundle fetches url into dest, at most bundleMaxDown bytes, and checks that its
// SHA-256 is want (from the signed SHA256SUMS.txt); it returns an error message or "".
func (s *Server) downloadBundle(rawURL, dest, want string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	hc := s.cfg.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute}
	}
	candidates := s.githubCandidateURLs(ctx, rawURL)
	lastMsg := "update download failed"
	for i, cand := range candidates {
		hasFallback := i < len(candidates)-1 && ctx.Err() == nil
		resp, err := githubDoCandidateGET(ctx, hc, rawURL, cand.url, i, len(candidates), nil)
		if err != nil {
			lastMsg = "update download failed"
			if hasFallback {
				continue
			}
			return lastMsg
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastMsg = "update download failed"
			if hasFallback {
				continue
			}
			return lastMsg
		}
		// The unpacked bundle and the install's staged copy need room next to the download.
		limit, nospace := downloadBudget(filepath.Dir(dest), resp.ContentLength, bundleInstallPeak, bundleMaxDown)
		if nospace != "" {
			resp.Body.Close()
			return nospace
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			resp.Body.Close()
			return "disk write failed"
		}
		var written int64
		sum := sha256.New()
		buf := make([]byte, 128*1024)
		retry := false
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				written += int64(n)
				if written > limit {
					out.Close()
					resp.Body.Close()
					_ = os.Remove(dest)
					if limit < bundleMaxDown {
						return msgUpdateNoSpace
					}
					lastMsg = "update download too large"
					if hasFallback {
						retry = true
						break
					}
					return lastMsg
				}
				sum.Write(buf[:n])
				if _, werr := out.Write(buf[:n]); werr != nil {
					out.Close()
					resp.Body.Close()
					_ = os.Remove(dest)
					return "disk write failed"
				}
				if total := resp.ContentLength; total > 0 {
					s.setUpdateProgress(0.05+0.80*float64(written)/float64(total), "", false)
				}
			}
			if rerr == io.EOF {
				closeErr := out.Close()
				resp.Body.Close()
				if closeErr != nil {
					_ = os.Remove(dest)
					return "disk write failed"
				}
				if hex.EncodeToString(sum.Sum(nil)) != want {
					_ = os.Remove(dest)
					lastMsg = msgUpdateMismatch
					if hasFallback {
						retry = true
						break
					}
					return msgUpdateMismatch
				}
				return ""
			}
			if rerr != nil {
				out.Close()
				resp.Body.Close()
				_ = os.Remove(dest)
				lastMsg = "download interrupted"
				if hasFallback {
					retry = true
					break
				}
				return lastMsg
			}
		}
		if retry {
			continue
		}
	}
	return lastMsg
}

// unpackBundle extracts a bundle into dir, refusing anything but plain files
// and directories under one top directory, and returns that directory.
func unpackBundle(archive, dir string) (string, error) {
	f, err := os.Open(archive)
	if err != nil {
		return "", errors.New("invalid data bundle archive")
	}
	defer f.Close()
	return unpackBundleReader(f, dir)
}

func unpackBundleReader(r io.Reader, dir string) (string, error) {
	bad := errors.New("invalid data bundle archive")
	gz, err := gzip.NewReader(r)
	if err != nil {
		return "", bad
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var top string
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", bad
		}
		name := strings.TrimSuffix(h.Name, "/")
		parts := strings.Split(name, "/")
		if name == "" || strings.HasPrefix(h.Name, "/") {
			return "", bad
		}
		for _, p := range parts {
			if p == ".." || p == "" || p == "." {
				return "", bad
			}
		}
		if top == "" {
			top = parts[0]
		} else if parts[0] != top {
			return "", bad
		}
		if strings.Contains(name, "..") || strings.Contains(name, "\\") {
			return "", bad
		}
		dirClean := filepath.Clean(dir)
		dest := filepath.Clean(filepath.Join(dirClean, filepath.FromSlash(name)))
		rel, rErr := filepath.Rel(dirClean, dest)
		if rErr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || !strings.HasPrefix(dest, dirClean+string(filepath.Separator)) {
			return "", bad
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return "", bad
			}
		case tar.TypeReg:
			total += h.Size
			if h.Size < 0 || total > bundleMaxUnpack {
				return "", bad
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return "", bad
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return "", bad
			}
			_, cerr := io.Copy(out, io.LimitReader(tr, h.Size))
			if out.Close() != nil || cerr != nil {
				return "", bad
			}
		default:
			return "", bad
		}
	}
	root := filepath.Join(dir, top)
	for _, need := range []string{"install.sh", "SHA256SUMS"} {
		if st, err := os.Stat(filepath.Join(root, need)); top == "" || err != nil || !st.Mode().IsRegular() {
			return "", bad
		}
	}
	return root, nil
}
