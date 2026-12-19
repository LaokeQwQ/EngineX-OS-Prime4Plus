package providers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const maxCloudAudio int64 = 2 << 30 // int64 even on ARMv7
var cloudMIME = map[string]string{"audio/mpeg": ".mp3", "audio/flac": ".flac", "audio/x-flac": ".flac", "audio/wav": ".wav", "audio/x-wav": ".wav", "audio/wave": ".wav", "audio/aiff": ".aiff", "audio/x-aiff": ".aiff", "audio/mp4": ".m4a", "audio/aac": ".aac", "audio/ogg": ".ogg", "application/ogg": ".ogg", "audio/alac": ".alac"}

func cleanCloudPart(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 512 && !strings.ContainsAny(s, "/\\\x00\r\n")
}
func cloudExt(name, mime string) string {
	if !cleanCloudPart(name) {
		return ""
	}
	switch e := strings.ToLower(path.Ext(name)); e {
	case ".mp3", ".flac", ".wav", ".aiff", ".aif", ".m4a", ".aac", ".ogg", ".alac":
		return e
	case "":
		return cloudMIME[strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))]
	}
	return ""
}
func driveString(s string) string {
	return "'" + strings.NewReplacer("\\", "\\\\", "'", "\\'").Replace(s) + "'"
}

type cloudItem struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	MIME    string    `json:"mimeType"`
	Version string    `json:"version"`
	ETag    string    `json:"eTag"`
	Folder  *struct{} `json:"folder"`
	Root    *struct{} `json:"root"`
	Deleted *struct{} `json:"deleted"`
	Remote  *struct{} `json:"remoteItem"`
	File    *struct {
		MIME string `json:"mimeType"`
	} `json:"file"`
	Audio *struct {
		Title    string
		Artist   string
		Album    string
		Duration int64
	} `json:"audio"`
}

func (i cloudItem) folder() bool {
	return i.Folder != nil || i.MIME == "application/vnd.google-apps.folder"
}
func (c *Cloud) track(i cloudItem, ns string) (Track, bool) {
	if !cleanCloudPart(i.ID) || i.folder() || i.Deleted != nil || i.Remote != nil || c.kind == OneDrive && i.File == nil {
		return Track{}, false
	}
	mime := i.MIME
	if i.File != nil {
		mime = i.File.MIME
	}
	ext := cloudExt(i.Name, mime)
	if ext == "" {
		return Track{}, false
	}
	ver := sha256.Sum256([]byte(i.Version + i.ETag))
	id := ns + ":" + base64.RawURLEncoding.EncodeToString([]byte(i.ID)) + ":" + hex.EncodeToString(ver[:8]) + ext
	t := Track{ID: id, Title: i.Name, Provider: c.kind}
	if i.Audio != nil {
		if i.Audio.Title != "" {
			t.Title = i.Audio.Title
		}
		t.Artist = i.Audio.Artist
		t.Album = i.Audio.Album
		t.DurationMS = i.Audio.Duration
	}
	return t, true
}
func (c *Cloud) walk(ctx context.Context, folder, search string, folders bool, visit func(cloudItem, string)) error {
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	var endpoint string
	params := url.Values{}
	if c.kind == GoogleDrive {
		q := "trashed = false"
		switch {
		case folders:
			q += " and mimeType = 'application/vnd.google-apps.folder'"
		case search != "":
			q += " and name contains " + driveString(search)
		default:
			q += " and " + driveString(folder) + " in parents"
		}
		params.Set("q", q)
		params.Set("pageSize", "500")
		params.Set("fields", "nextPageToken,files(id,name,mimeType,version)")
		endpoint = googleAPI + "?" + params.Encode()
	} else {
		switch {
		case folders:
			endpoint = c.graph(c.current()) + "/root/delta"
		case search != "":
			endpoint = c.graph(c.current()) + "/root/search(q='" + url.PathEscape(strings.ReplaceAll(search, "'", "''")) + "')"
		case folder == "root":
			endpoint = c.graph(c.current()) + "/root/children"
		default:
			endpoint = c.graph(c.current()) + "/items/" + url.PathEscape(folder) + "/children"
		}
		endpoint += "?" + url.Values{"$select": {"id,name,file,folder,root,deleted,remoteItem,eTag,audio"}}.Encode()
	}
	ns := c.current().Namespace
	firstURL, _ := url.Parse(endpoint)
	seen := map[string]bool{}
	count := 0
	for endpoint != "" {
		if len(endpoint) > 16384 {
			return errors.New("cloud: pagination URL is too large")
		}
		if c.kind == OneDrive {
			u, e := exactCloudURL(endpoint, "graph.microsoft.com")
			if e != nil || u.EscapedPath() != firstURL.EscapedPath() {
				return errors.New("cloud: pagination changed resource")
			}
		}
		if seen[endpoint] || len(seen) >= 128 {
			return errors.New("cloud: invalid or excessive pagination")
		}
		seen[endpoint] = true
		resp, t, e := c.api(ctx, endpoint, ns)
		if e != nil {
			return e
		}
		if ns == "" {
			ns = t.Namespace
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			return StatusError(resp.StatusCode)
		}
		b, e := readCloud(resp.Body, 4<<20)
		resp.Body.Close()
		if e != nil {
			return e
		}
		var page struct {
			Files []cloudItem `json:"files"`
			Value []cloudItem `json:"value"`
			Next  string      `json:"@odata.nextLink"`
			Token string      `json:"nextPageToken"`
		}
		if e = json.Unmarshal(b, &page); e != nil {
			return errors.New("cloud: invalid listing")
		}
		items := page.Value
		endpoint = page.Next
		if c.kind == GoogleDrive {
			items = page.Files
			endpoint = ""
			if page.Token != "" {
				if len(page.Token) > 8192 {
					return errors.New("cloud: invalid page token")
				}
				params.Set("pageToken", page.Token)
				endpoint = googleAPI + "?" + params.Encode()
			}
		}
		count += len(items)
		if count > 50000 {
			return errors.New("cloud: listing exceeds item limit")
		}
		for _, i := range items {
			visit(i, ns)
		}
	}
	return nil
}
func (c *Cloud) Playlists(ctx context.Context) ([]Playlist, error) {
	out := []Playlist{{ID: "root", Title: "/"}}
	seen := map[string]bool{}
	e := c.walk(ctx, "", "", true, func(i cloudItem, _ string) {
		if i.folder() && i.Root == nil && i.Deleted == nil && i.Remote == nil && cleanCloudPart(i.ID) && cleanCloudPart(i.Name) && !seen[i.ID] {
			seen[i.ID] = true
			out = append(out, Playlist{ID: i.ID, Title: i.Name})
		}
	})
	return out, e
}
func (c *Cloud) Tracks(ctx context.Context, id string) ([]Track, error) {
	if !cleanCloudPart(id) {
		return nil, errors.New("cloud: invalid folder")
	}
	return c.rows(ctx, id, "")
}
func (c *Cloud) Search(ctx context.Context, q string) ([]Track, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Track{}, nil
	}
	if len(q) > 512 || strings.ContainsAny(q, "\x00\r\n") {
		return nil, errors.New("cloud: invalid search")
	}
	return c.rows(ctx, "", q)
}
func (c *Cloud) rows(ctx context.Context, folder, query string) ([]Track, error) {
	out := []Track{}
	e := c.walk(ctx, folder, query, false, func(i cloudItem, ns string) {
		if t, ok := c.track(i, ns); ok {
			out = append(out, t)
		}
	})
	return out, e
}
func (c *Cloud) cdn(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Port() != "" || u.Host != u.Hostname() {
		return false
	}
	h := strings.ToLower(u.Hostname())
	suffix := []string{".files.1drv.com", ".files.1drvusercontent.com", ".storage.live.com", ".sharepoint.com"}
	if c.kind == GoogleDrive {
		suffix = []string{".googleusercontent.com", ".usercontent.google.com"}
	}
	for _, d := range suffix {
		if strings.HasSuffix(h, d) && len(h) > len(d) {
			return true
		}
	}
	return false
}

// CloudCacheName is opaque: never join provider-supplied names or IDs to a cache directory.
func CloudCacheName(provider, id string) string {
	sum := sha256.Sum256([]byte(provider + "\x00" + id))
	return "cloud-" + hex.EncodeToString(sum[:])
}
func (c *Cloud) DownloadTrack(ctx context.Context, id, dir string) (string, error) {
	ns, rest, ok := strings.Cut(id, ":")
	enc, suffix, ok2 := strings.Cut(rest, ":")
	ext := path.Ext(suffix)
	item, e := base64.RawURLEncoding.DecodeString(enc)
	if !ok || !ok2 || e != nil || !c.Owns(id) || !cleanCloudPart(string(item)) || ext == "" || cloudExt("x"+ext, "") != ext {
		return "", errors.New("cloud: invalid track reference")
	}
	if e = os.MkdirAll(dir, 0755); e != nil {
		return "", e
	}
	dest := filepath.Join(dir, CloudCacheName(c.kind, id)+ext)
	if f, _, e := OpenCloudAudio(dir, filepath.Base(dest)); e == nil {
		f.Close()
		return dest, nil
	}
	endpoint := c.graph(c.current()) + "/items/" + url.PathEscape(string(item)) + "/content"
	if c.kind == GoogleDrive {
		endpoint = googleAPI + "/" + url.PathEscape(string(item)) + "?alt=media"
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	resp, _, e := c.api(ctx, endpoint, ns)
	if e != nil {
		return "", e
	}
	for hops := 0; resp.StatusCode == 301 || resp.StatusCode == 302 || resp.StatusCode == 303 || resp.StatusCode == 307 || resp.StatusCode == 308; hops++ {
		loc, err := resp.Location()
		resp.Body.Close()
		if err != nil || hops >= 3 || !c.cdn(loc.String()) {
			return "", errors.New("cloud: rejected download redirect")
		}
		// Fresh request, zero OAuth headers, no cookie jar or Referer, even for approved CDNs.
		resp, e = c.request(ctx, "GET", loc.String(), nil, "")
		if e != nil {
			return "", e
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", StatusError(resp.StatusCode)
	}
	if resp.ContentLength > maxCloudAudio {
		return "", errors.New("cloud: audio too large")
	}
	content := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.HasPrefix(content, "text/") || strings.Contains(content, "json") || strings.Contains(content, "xml") {
		return "", errors.New("cloud: non-audio response")
	}
	f, e := os.CreateTemp(dir, ".cloud-*.part")
	if e != nil {
		return "", e
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, e := io.Copy(f, io.LimitReader(resp.Body, maxCloudAudio+1))
	if e != nil {
		return "", e
	}
	if n == 0 || n > maxCloudAudio || resp.ContentLength >= 0 && n != resp.ContentLength {
		return "", errors.New("cloud: incomplete or excessive audio")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return "", e
	}
	var h [12]byte
	k, _ := io.ReadFull(f, h[:])
	if !cloudAudioHeader(h[:k], ext) {
		return "", errors.New("cloud: unexpected audio container")
	}
	if e = f.Sync(); e != nil {
		return "", e
	}
	if e = f.Close(); e != nil {
		return "", e
	}
	if !c.Owns(id) {
		return "", ErrCloudSignIn
	}
	if e = os.Rename(f.Name(), dest); e != nil {
		return "", e
	}
	return dest, nil
}
func cloudAudioHeader(h []byte, ext string) bool {
	if len(h) < 12 {
		return false
	}
	switch ext {
	case ".mp3":
		return bytes.HasPrefix(h, []byte("ID3")) || h[0] == 0xff && h[1]&0xe6 == 0xe2
	case ".aac":
		return bytes.HasPrefix(h, []byte("ID3")) || h[0] == 0xff && h[1]&0xf6 == 0xf0
	case ".flac":
		return bytes.HasPrefix(h, []byte("fLaC")) || bytes.HasPrefix(h, []byte("ID3"))
	case ".m4a", ".alac":
		return string(h[4:8]) == "ftyp"
	case ".aif", ".aiff":
		return string(h[:4]) == "FORM" && (string(h[8:12]) == "AIFF" || string(h[8:12]) == "AIFC")
	case ".wav":
		return (string(h[:4]) == "RIFF" || string(h[:4]) == "RF64") && string(h[8:12]) == "WAVE"
	case ".ogg":
		return string(h[:4]) == "OggS"
	}
	return false
}
