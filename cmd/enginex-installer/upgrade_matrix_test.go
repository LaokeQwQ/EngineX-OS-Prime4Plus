package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	releaseorder "github.com/Cd1s/EngineX-OS/internal/release"
	"github.com/Cd1s/EngineX-OS/internal/releasesig"
	"golang.org/x/crypto/ssh"
)

// Only the installer read of the version markers is supported. No sockets, shell,
// mount or deck access; the installer still parses the actual SSH session output.
type matrixSSH struct {
	ssh.Conn
	markers string
}

func (m matrixSSH) Wait() error  { return nil }
func (m matrixSSH) Close() error { return nil }
func (m matrixSSH) OpenChannel(kind string, _ []byte) (ssh.Channel, <-chan *ssh.Request, error) {
	if kind != "session" {
		return nil, nil, fmt.Errorf("unexpected channel %q", kind)
	}
	reqs := make(chan *ssh.Request, 1)
	reqs <- &ssh.Request{Type: "exit-status", Payload: ssh.Marshal(struct{ Status uint32 }{0})}
	close(reqs)
	return &matrixChannel{Reader: strings.NewReader(m.markers)}, reqs, nil
}

type matrixChannel struct{ *strings.Reader }

func (c *matrixChannel) SendRequest(kind string, _ bool, payload []byte) (bool, error) {
	var p struct{ Cmd string }
	return kind == "exec" && ssh.Unmarshal(payload, &p) == nil && p.Cmd == installedReleaseCmd, nil
}
func (*matrixChannel) Close() error                { return nil }
func (*matrixChannel) CloseWrite() error           { return nil }
func (*matrixChannel) Write(b []byte) (int, error) { return io.Discard.Write(b) }
func (*matrixChannel) Stderr() io.ReadWriter       { return new(bytes.Buffer) }

func matrixClient(markers string) *ssh.Client {
	chans, reqs := make(chan ssh.NewChannel), make(chan *ssh.Request)
	close(chans)
	close(reqs)
	return ssh.NewClient(matrixSSH{markers: markers}, chans, reqs)
}

func TestUpgradeMatrixRefuseOlder(t *testing.T) {
	versions := []string{"5.3.0.5", "5.3.0.6", "5.4.0", "5.4.0.1", "5.4.0.2"}
	check := func(t *testing.T, version, tag, offer string, older bool) {
		t.Helper()
		c := matrixClient("V " + version + "\nT " + tag + "\n")
		defer c.Close()
		err := refuseOlder(t.Context(), &options{release: offer}, c, "fixture")
		if older && (err == nil || !strings.Contains(err.Error(), "refusing to go back")) || !older && err != nil {
			t.Fatalf("installed %s %s, target %s: err=%v, want downgrade refusal=%v", version, tag, offer, err, older)
		}
	}
	for i, installed := range versions {
		for j, offered := range versions {
			t.Run(installed+"_to_"+offered, func(t *testing.T) { check(t, installed, "v"+installed, "v"+offered, j < i) })
		}
	}
	for _, tc := range []struct {
		name, version, tag, offer string
		refuse                    bool
	}{
		{"stable_to_beta", "5.3.0.5", "v5.3.0.5-r1", "v5.3.0.5-beta1", true},
		{"beta_to_stable", "5.3.0.5", "v5.3.0.5-beta1", "v5.3.0.5", false},
		{"beta_repair", "5.3.0.5", "v5.3.0.5-beta1", "v5.3.0.5-beta1", false},
		{"padded_markers_beta_repair", "05.03.00.05", "v5.3.0.5-beta1", "v5.3.0.5-beta1", false},
		{"dirty_markers_beta_repair", "5.3.0.5-dirty", "v5.3.0.5-beta1", "v5.3.0.5-beta1", false},
		{"dirty_to_previous", "5.4.0.2-dirty", "", "v5.4.0.1", true},
		{"foreign_tag", "5.4.0.1", "v5.4.0.2", "v5.4.0.1", false},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc.version, tc.tag, tc.offer, tc.refuse) })
	}
}

func TestUpgradeMatrixVersionPolicy(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		newer bool
	}{
		{"v5.3.0.5", "v5.3.0.5-beta1", true}, {"v5.3.0.5-r1", "v5.3.0.5-beta2", true},
		{"v5.3.0.5-beta11", "v5.3.0.5-beta2", true}, {"v5.4.0.2-rc1", "v5.4.0.2-beta9", true},
		{"v5.4.0.2-beta1", "v5.4.0.1-r99", true},
		{"v5.4.0.2", "5.4.0.2-dirty", false}, {"5.4.0.2-dirty", "v5.4.0.2", false},
		{"dev", "v5.4.0.2", false}, {"v5.4.0.2", "", false}, {"???", "release", false},
	} {
		if a, b := releaseorder.Newer(tc.a, tc.b), releasesig.NewerVersion(tc.a, tc.b); a != tc.newer || b != tc.newer {
			t.Errorf("compare(%q,%q) leave=%v installer=%v want %v", tc.a, tc.b, a, b, tc.newer)
		}
	}
	const version, beta, stable = "5.3.0.5", "v5.3.0.5-beta1", "v5.3.0.5"
	for _, tags := range [][]string{{beta, stable}, {stable, beta}, {beta}} {
		got := releasesig.InstalledRelease(version, tags)
		if len(tags) == 1 && got != beta || len(tags) > 1 && (releasesig.NewerVersion(stable, got) || releasesig.NewerVersion(got, stable)) {
			t.Errorf("installed(%s, %v) = %q", version, tags, got)
		}
	}
}

const matrixName = "PRIME4G2-5.4.0.2-EngineX-OS-fixture-Update.img"
const matrixTag = "v5.4.0.2"

func matrixFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeMatrixCacheIntegrity(t *testing.T) {
	want := []byte("synthetic cache fixture")
	for _, tc := range []string{"valid", "byte-changed", "truncated", "absent-file", "missing-entry", "untrusted-key", "manifest-changed", "bad-signature", "no-signature", "tag-mismatch", "non-basename"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, matrixName)
			files := map[string]string{matrixName: hexSHA(want)}
			key := testReleasePriv
			if tc == "missing-entry" {
				delete(files, matrixName)
			}
			if tc == "non-basename" {
				files["../other.img"] = hexSHA(want)
			}
			if tc == "untrusted-key" {
				_, other, err := ed25519.GenerateKey(nil)
				if err != nil {
					t.Fatal(err)
				}
				key = other
			}
			writeSidecars(t, dir, files, key, matrixTag)
			data := bytes.Clone(want)
			switch tc {
			case "byte-changed":
				data[len(data)/2] ^= 1
			case "truncated":
				data = data[:len(data)-1]
			case "no-signature":
				if err := os.Remove(filepath.Join(dir, sigFile)); err != nil {
					t.Fatal(err)
				}
			case "manifest-changed":
				sumsPath := filepath.Join(dir, sumsFile)
				sums, err := os.ReadFile(sumsPath)
				if err != nil {
					t.Fatal(err)
				}
				matrixFile(t, sumsPath, append(sums, '\n'))
			case "bad-signature":
				matrixFile(t, filepath.Join(dir, sigFile), []byte("incomplete"))
			case "tag-mismatch":
				matrixFile(t, filepath.Join(dir, releasesig.TagEntryName), []byte("v5.4.0.1\n"))
			}
			if tc != "absent-file" {
				matrixFile(t, p, data)
			}
			tag, err := verifyCached(p)
			if tc == "valid" {
				if err != nil || tag != matrixTag {
					t.Fatalf("tag=%q err=%v", tag, err)
				}
			} else if err == nil || tag != "" {
				t.Fatalf("expected rejection, tag=%q err=%v", tag, err)
			}
		})
	}
}

type matrixTransport func(*http.Request) (*http.Response, error)

func (f matrixTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func matrixHTTP(t *testing.T, path string, code int, body string) *http.Client {
	t.Helper()
	calls := 0
	t.Cleanup(func() {
		if calls != 1 {
			t.Errorf("expected one fixture request, got %d", calls)
		}
	})
	return &http.Client{Transport: matrixTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Scheme != "https" || r.URL.Host != "fixture.invalid" || r.URL.Path != path {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			return nil, fmt.Errorf("unexpected request")
		}
		return &http.Response{Request: r, StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

func TestUpgradeMatrixOfflineProxy(t *testing.T) {
	for _, status := range []int{403, 429, 500, 200} {
		for _, cached := range []string{"none", "valid", "damaged"} {
			t.Run(fmt.Sprintf("%d/cached=%v", status, cached), func(t *testing.T) {
				dir := t.TempDir()
				p := filepath.Join(dir, matrixName)
				if cached != "none" {
					b := []byte("signed fixture")
					matrixFile(t, p, b)
					writeSidecars(t, dir, map[string]string{matrixName: hexSHA(b)}, testReleasePriv, matrixTag)
					if cached == "damaged" {
						matrixFile(t, p, []byte("incomplete"))
					}
				}
				o := &options{API: "https://fixture.invalid", Repo: "example/repo", HTTP: matrixHTTP(t, "/repos/example/repo/releases/latest", status, "<html>portal</html>"), Out: io.Discard}
				got, err := fetchBundle(t.Context(), o, "PRIME4G2", dir)
				if cached == "valid" {
					if err != nil || got != p || o.release != matrixTag {
						t.Fatalf("path=%q tag=%q err=%v", got, o.release, err)
					}
				} else if err == nil || got != "" || o.release != "" || (cached == "none" && status != 200 && !strings.Contains(err.Error(), fmt.Sprintf("HTTP %d", status))) || (cached == "damaged" && !strings.Contains(err.Error(), "signed SHA-256")) {
					t.Fatalf("path=%q tag=%q err=%v", got, o.release, err)
				}
			})
		}
	}
}

func TestUpgradeMatrixFailedDownloadKeepsDestination(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		limit      int64
		want       string
	}{
		{"forbidden", "", 403, 100, "HTTP 403"}, {"rate-limited", "", 429, 100, "HTTP 429"}, {"server-error", "", 500, 100, "HTTP 500"},
		{"success-html", "<html>login</html>", 200, 100, "SHA-256 mismatch"}, {"truncated", "im", 200, 100, "SHA-256 mismatch"}, {"size-limit", "image", 200, 4, "size limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, matrixName)
			prev := []byte("previous verified package")
			matrixFile(t, dest, prev)
			o := &options{HTTP: matrixHTTP(t, "/package", tc.status, tc.body), Out: io.Discard}
			err := downloadLimit(t.Context(), o, "https://fixture.invalid/package", hexSHA([]byte("image")), dest, tc.limit)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v want %q", err, tc.want)
			}
			if b, err := os.ReadFile(dest); err != nil || !bytes.Equal(b, prev) {
				t.Fatalf("destination changed: %q %v", b, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
				t.Fatalf("leftover files: %v %v", files, err)
			}
		})
	}
}

func TestUpgradeMatrixRejectsCorruptArchive(t *testing.T) {
	var invalidTar bytes.Buffer
	gz := gzip.NewWriter(&invalidTar)
	if _, err := gz.Write(bytes.Repeat([]byte("not a tar header"), 40)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"bad-tar": invalidTar.Bytes(), "short-gzip": invalidTar.Bytes()[:6]} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			base := "PRIME4G2-5.4.0.2-EngineX-OS-Data-Bundle.tar.gz"
			path := filepath.Join(dir, base)
			matrixFile(t, path, b)
			writeSidecars(t, dir, map[string]string{base: hexSHA(b)}, testReleasePriv, matrixTag)
			o := &options{WorkDir: dir, Bundle: path, Out: io.Discard}
			if got, err := obtainBundle(t.Context(), o, "PRIME4G2"); got != nil || err == nil || !strings.Contains(err.Error(), base) {
				t.Fatalf("bundle=%v err=%v", got, err)
			}
			if files, err := os.ReadDir(dir); err != nil || len(files) != 4 {
				t.Fatalf("unexpected files %v: %v", files, err)
			}
		})
	}
}
