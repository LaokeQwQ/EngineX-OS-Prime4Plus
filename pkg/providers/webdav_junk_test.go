package providers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// A Mac leaves an invisible ._Song.mp3 beside every song it copies to a server, and a NAS
// has folders of its own. Over SMB they were hidden; over WebDAV each was a song that
// cannot be played, or an empty playlist.
func TestWebDAVHidesWhatSMBHides(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PROPFIND" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		fmt.Fprint(w, `<?xml version="1.0"?><D:multistatus xmlns:D="DAV:">`)
		row := func(href string, folder bool) {
			kind := ""
			if folder {
				kind = "<D:collection/>"
			}
			fmt.Fprintf(w, `<D:response><D:href>%s</D:href><D:propstat><D:prop><D:resourcetype>%s</D:resourcetype></D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>`, href, kind)
		}
		base := strings.TrimSuffix(r.URL.Path, "/") + "/"
		row(base, true)
		for _, f := range []string{"House", ".Trashes", ".sync", "@eaDir", "#recycle", "Mr. Fingers"} {
			if own := f == "House" || f == "Mr. Fingers"; !own || base == "/dav/.shared/" {
				row(base+url.PathEscape(f)+"/", true)
			}
		}
		for _, f := range []string{"One.mp3", "._One.mp3", ".hidden.flac", "Two. Three.mp3"} {
			row(base+url.PathEscape(f), false)
		}
		fmt.Fprint(w, `</D:multistatus>`)
	}))
	defer srv.Close()
	p := NewSelfHostedProvider(NASConfig{Protocol: "webdav", URL: srv.URL + "/dav/.shared/", Enabled: true}, srv.Client()) // the DJ may well have chosen such a folder
	lists, err := p.Playlists(t.Context())
	var names []string
	for _, l := range lists {
		names = append(names, fmt.Sprintf("%s:%d", l.Title, l.Count))
	}
	if err != nil || strings.Join(names, "|") != "Root:2|House:2|Mr. Fingers:2" {
		t.Errorf("playlists %q, %v", names, err)
	}
	for _, l := range lists[:2] {
		tracks, err := p.Tracks(t.Context(), l.ID)
		names = nil
		for _, tr := range tracks {
			names = append(names, tr.Title)
		}
		if err != nil || strings.Join(names, "|") != "One|Two. Three" {
			t.Errorf("%s: %q, %v", l.Title, names, err)
		}
	}
}
