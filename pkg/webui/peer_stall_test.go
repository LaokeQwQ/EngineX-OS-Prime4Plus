package webui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The other deck is switched off or drops out half way through a shared server's
// track: the load must fail and leave nothing behind, not wait for TCP to give up.
func TestPeerTrackTransferThatStopsIsGivenUp(t *testing.T) {
	old := peerBodyIdle
	peerBodyIdle = 300 * time.Millisecond
	defer func() { peerBodyIdle = old }()
	release := make(chan struct{})
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Enginex-Ext", ".mp3")
		w.Header().Set("Content-Length", "4096")
		_, _ = io.WriteString(w, "ID3")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer peer.Close()
	defer close(release)

	rig := newWebDAVRig(t, "", "sources=\nscope=\n")
	linkPeerForTest(t, rig.s, rig.s, peer.URL)
	key, server := peerKeyOf("127.0.0.1"), strings.Repeat("a", 32)
	rig.s.peerServers.mu.Lock()
	rig.s.peerServers.peers = map[string]peerServerSnapshot{key: {IP: "127.0.0.1", PeerKey: key, FetchedAt: time.Now(),
		Servers: []peerServerMeta{{ID: server, Kind: kindWebDAV.scope, Name: "DAV"}}}}
	rig.s.peerServers.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	path, err := rig.s.downloadPeerServerTrack(ctx, peerWebDAVProvider, peerServerScopedID(key, server, "t-"+strings.Repeat("b", 32)), dir)
	if err == nil || path != "" || ctx.Err() != nil {
		t.Fatalf("silent peer: path=%q err=%v ctx=%v", path, err, ctx.Err())
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("partial files left: %v", left)
	}
}
