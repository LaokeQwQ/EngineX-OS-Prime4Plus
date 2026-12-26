package webui

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/Cd1s/EngineX-OS/pkg/prolink"
)

// fakeWindowsRekordboxNFS models Windows rekordbox 7.3.0's NFSv2 server (#512):
// MOUNT "/" always returns NFSERR_ACCES (13), while per-drive or subfolder exports
// are served in either Pioneer UTF-16LE or UTF-8, with optional MOUNTPROC_EXPORT.
type fakeWindowsRekordboxNFS struct {
	conn         *net.UDPConn
	exports      map[string]string // exact export string -> local temp root dir
	utf8         bool
	listExports  bool
	exportOrder  []string
	done         chan struct{}
	handles      map[uint32]string
	handleByPath map[string]uint32
}

func startFakeWindowsRekordboxNFS(t *testing.T, exports map[string]string, order []string, utf8, listExports bool) *fakeWindowsRekordboxNFS {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeWindowsRekordboxNFS{
		conn:         conn,
		exports:      exports,
		utf8:         utf8,
		listExports:  listExports,
		exportOrder:  order,
		done:         make(chan struct{}),
		handles:      map[uint32]string{},
		handleByPath: map[string]uint32{},
	}
	go f.serve()
	t.Cleanup(func() { conn.Close(); <-f.done })
	return f
}

func (f *fakeWindowsRekordboxNFS) port() int {
	return f.conn.LocalAddr().(*net.UDPAddr).Port
}

func (f *fakeWindowsRekordboxNFS) fhFor(p string) []byte {
	id, ok := f.handleByPath[p]
	if !ok {
		id = uint32(len(f.handles) + 1)
		f.handles[id] = p
		f.handleByPath[p] = id
	}
	var fh [32]byte
	binary.BigEndian.PutUint32(fh[:4], id)
	return fh[:]
}

func (f *fakeWindowsRekordboxNFS) encName(s string) []byte {
	if f.utf8 {
		return []byte(s)
	}
	u := utf16.Encode([]rune(s))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return b
}

func (f *fakeWindowsRekordboxNFS) decName(b []byte) (string, bool) {
	if f.utf8 {
		if bytes.IndexByte(b, 0) >= 0 {
			return "", false
		}
		return string(b), true
	}
	if len(b)%2 != 0 {
		return "", false
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u)), true
}

func (f *fakeWindowsRekordboxNFS) serve() {
	defer close(f.done)
	putU32 := func(b *bytes.Buffer, v uint32) {
		var raw [4]byte
		binary.BigEndian.PutUint32(raw[:], v)
		b.Write(raw[:])
	}
	putOpaque := func(b *bytes.Buffer, data []byte) {
		putU32(b, uint32(len(data)))
		b.Write(data)
		b.Write(make([]byte, (4-len(data)%4)%4))
	}
	putAttr := func(b *bytes.Buffer, fi os.FileInfo) {
		attr := make([]byte, 68)
		if fi.IsDir() {
			binary.BigEndian.PutUint32(attr[0:], 2) // NFDIR
		} else {
			binary.BigEndian.PutUint32(attr[0:], 1) // NFREG
		}
		binary.BigEndian.PutUint32(attr[20:], uint32(fi.Size()))
		binary.BigEndian.PutUint32(attr[52:], uint32(fi.ModTime().Unix()))
		b.Write(attr)
	}

	port := uint32(f.port())
	buf := make([]byte, 16384)
	for {
		n, addr, err := f.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		r := bytes.NewReader(buf[:n])
		var hdr [6]uint32
		for i := range hdr {
			_ = binary.Read(r, binary.BigEndian, &hdr[i])
		}
		for range 2 {
			var fl, ln uint32
			_ = binary.Read(r, binary.BigEndian, &fl)
			_ = binary.Read(r, binary.BigEndian, &ln)
			_, _ = r.Seek(int64((ln+3)&^3), 1)
		}
		var out bytes.Buffer
		putU32(&out, hdr[0])
		putU32(&out, 1) // REPLY
		putU32(&out, 0) // MSG_ACCEPTED
		putU32(&out, 0) // AUTH_NULL
		putU32(&out, 0)
		prog, proc := hdr[3], hdr[5]
		switch {
		case prog == 100000 && proc == 3: // GETPORT
			putU32(&out, 0)
			putU32(&out, port)
		case prog == 100005 && proc == 5: // EXPORT
			if !f.listExports {
				putU32(&out, 3) // PROC_UNAVAIL
			} else {
				putU32(&out, 0)
				for _, ex := range f.exportOrder {
					putU32(&out, 1)
					putOpaque(&out, f.encName(ex))
					putU32(&out, 0)
				}
				putU32(&out, 0)
			}
		case prog == 100005 && proc == 1: // MNT
			putU32(&out, 0)
			var ln uint32
			_ = binary.Read(r, binary.BigEndian, &ln)
			raw := make([]byte, ln)
			_, _ = r.Read(raw)
			dir, ok := f.decName(raw)
			root, found := f.exports[dir]
			if !ok || !found {
				putU32(&out, 13) // NFSERR_ACCES (exact #512 Windows rekordbox error)
			} else {
				putU32(&out, 0)
				out.Write(f.fhFor(root))
			}
		case prog == 100003 && proc == 4: // LOOKUP
			putU32(&out, 0)
			var fh [32]byte
			_, _ = r.Read(fh[:])
			var ln uint32
			_ = binary.Read(r, binary.BigEndian, &ln)
			raw := make([]byte, ln)
			_, _ = r.Read(raw)
			name, ok := f.decName(raw)
			parent := f.handles[binary.BigEndian.Uint32(fh[:4])]
			if !ok || parent == "" {
				putU32(&out, 2)
				break
			}
			child := filepath.Join(parent, name)
			fi, err := os.Stat(child)
			if err != nil {
				putU32(&out, 2)
				break
			}
			putU32(&out, 0)
			out.Write(f.fhFor(child))
			putAttr(&out, fi)
		case prog == 100003 && proc == 6: // READ
			putU32(&out, 0)
			var fh [32]byte
			_, _ = r.Read(fh[:])
			var off, count, total uint32
			_ = binary.Read(r, binary.BigEndian, &off)
			_ = binary.Read(r, binary.BigEndian, &count)
			_ = binary.Read(r, binary.BigEndian, &total)
			file := f.handles[binary.BigEndian.Uint32(fh[:4])]
			data, err := os.ReadFile(file)
			fi, serr := os.Stat(file)
			if err != nil || serr != nil || uint64(off) > uint64(len(data)) {
				putU32(&out, 5)
				break
			}
			end := min(len(data), int(off)+int(count))
			putU32(&out, 0)
			putAttr(&out, fi)
			putOpaque(&out, data[off:end])
		default:
			putU32(&out, 3)
		}
		_, _ = f.conn.WriteToUDP(out.Bytes(), addr)
	}
}

// #512 regression: Windows rekordbox 7.3.0 rejects MOUNT "/" with NFS error 13
// (NFSERR_ACCES) and serves tracks from per-drive or subfolder exports (J:, C:).
func TestRekordboxWindowsNFSDriveExportsAndEncodings_512(t *testing.T) {
	cases := []struct {
		name        string
		exportJ     string
		exportC     string
		utf8        bool
		listExports bool
		trackJ      string
		trackC      string
	}{
		{
			name:        "utf16_pioneer_drive_exports",
			exportJ:     "/J/",
			exportC:     "/C/",
			utf8:        false,
			listExports: true,
			trackJ:      `J:\Music\TrackJ.flac`,
			trackC:      `C:\Users\DJ\Music\TrackC.mp3`,
		},
		{
			name:        "utf8_windows_colon_exports",
			exportJ:     "J:/",
			exportC:     "C:/",
			utf8:        true,
			listExports: true,
			trackJ:      `J:/Music/TrackJ.flac`,
			trackC:      `C:\Users\DJ\Music\TrackC.mp3`,
		},
		{
			name:        "no_export_proc_fallback_utf16",
			exportJ:     "/J/",
			exportC:     `C:\`,
			utf8:        false,
			listExports: false,
			trackJ:      `J:\Music\TrackJ.flac`,
			trackC:      `C:\Users\DJ\Music\TrackC.mp3`,
		},
		{
			name:        "no_export_proc_fallback_utf8",
			exportJ:     "J:/",
			exportC:     "/C:/",
			utf8:        true,
			listExports: false,
			trackJ:      `/J:/Music/TrackJ.flac`,
			trackC:      `c:\Users\DJ\Music\TrackC.mp3`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jRoot := t.TempDir()
			cRoot := t.TempDir()
			os.MkdirAll(filepath.Join(jRoot, "Music"), 0o755)
			os.MkdirAll(filepath.Join(cRoot, "Users", "DJ", "Music"), 0o755)
			wantJ := append([]byte("fLaC"), bytes.Repeat([]byte("J"), 12000)...)
			wantC := append([]byte("ID3\x03"), bytes.Repeat([]byte("C"), 10000)...)
			os.WriteFile(filepath.Join(jRoot, "Music", "TrackJ.flac"), wantJ, 0o644)
			os.WriteFile(filepath.Join(cRoot, "Users", "DJ", "Music", "TrackC.mp3"), wantC, 0o644)

			srv := startFakeWindowsRekordboxNFS(t,
				map[string]string{tc.exportJ: jRoot, tc.exportC: cRoot},
				[]string{tc.exportJ, tc.exportC},
				tc.utf8,
				tc.listExports,
			)

			e := newRbxEnv(t, map[uint32]string{1: tc.trackJ, 2: tc.trackC})
			os.WriteFile(filepath.Join(e.s.cfg.UIDir, "settings.conf"), []byte("scope=rekordbox\nprolink_share=1\n"), 0o644)
			os.RemoveAll(e.share)
			oldRoom, oldNFS := rbxRoom, rbxNFS
			t.Cleanup(func() { rbxRoom, rbxNFS = oldRoom, oldNFS })
			rbxRoom = func(*syscall.Statfs_t, int64) int64 { return 1 << 30 }
			rbxNFS = func(ip net.IP) *prolink.NFSClient {
				return &prolink.NFSClient{IP: ip, Portmap: srv.port(), Timeout: time.Second}
			}

			ids, names := e.trackIDs(t, "Tracks")
			if strings.Join(names, "|") != "First|Second" {
				t.Fatalf("unexpected notice row on Windows NFS: %v", names)
			}

			check := func(id int64, ext string, want []byte) {
				t.Helper()
				tidalGet(t, e.base, "/v1/tracks/"+strconv.FormatInt(id, 10)+"/playbackinfopostpaywall", 200, nil)
				resp, err := http.Get(e.base + "/v1/stream/" + strconv.FormatInt(id, 10) + ext)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 || !bytes.Equal(body, want) {
					t.Fatalf("stream %s: status=%d len=%d want=%d", ext, resp.StatusCode, len(body), len(want))
				}
			}
			check(ids["First"], ".flac", wantJ)
			check(ids["Second"], ".mp3", wantC)
		})
	}
}

func TestRekordboxWindowsNFSSubfolderExport_512(t *testing.T) {
	musicRoot := t.TempDir()
	want := append([]byte("fLaC"), bytes.Repeat([]byte("S"), 4096)...)
	os.WriteFile(filepath.Join(musicRoot, "Set.flac"), want, 0o644)

	srv := startFakeWindowsRekordboxNFS(t,
		map[string]string{`J:\Music`: musicRoot},
		[]string{`J:\Music`},
		false,
		true,
	)
	c := &prolink.NFSClient{IP: net.IPv4(127, 0, 0, 1), Portmap: srv.port(), Timeout: time.Second}
	target, info, err := rbxResolveNFS(context.Background(), c, `j:\Music\Set.flac`)
	if err != nil {
		t.Fatalf("rbxResolveNFS subfolder export: %v", err)
	}
	if target.export != `J:\Music` || target.path != "/Set.flac" || int(info.Size) != len(want) {
		t.Fatalf("got target=%+v info=%+v", target, info)
	}
}

func TestRekordboxWindowsMultiFolderAndDriveCaseShare_512(t *testing.T) {
	e := newRbxEnv(t, map[uint32]string{
		1: `j:\Music\TrackJ.flac`,
		2: `C:\Sets\TrackC.mp3`,
	})
	shareJ := t.TempDir()
	shareC := t.TempDir()
	os.WriteFile(filepath.Join(shareJ, "TrackJ.flac"), []byte("fLaC-J"), 0o644)
	os.WriteFile(filepath.Join(shareC, "TrackC.mp3"), []byte("ID3-C"), 0o644)
	os.WriteFile(filepath.Join(e.s.cfg.UIDir, "settings.conf"),
		[]byte("scope=rekordbox\nprolink_share=1\nrekordbox_share=J:\\Music; C:\\Sets\n"), 0o644)
	mounts, _ := json.Marshal([]RemoteMount{
		{ID: "mj", Name: "DriveJ", MountPoint: shareJ, Enabled: true},
		{ID: "mc", Name: "DriveC", MountPoint: shareC, Enabled: true},
	})
	os.WriteFile(e.s.mountsConfigPath(), mounts, 0o644)
	mountedAt = func(p string) bool { return p == shareJ || p == shareC }

	fileJ, rootJ := e.s.rbxShareFile(`j:\Music\TrackJ.flac`)
	if fileJ != filepath.Join(shareJ, "TrackJ.flac") || rootJ != shareJ {
		t.Fatalf("J drive share match failed: file=%q root=%q", fileJ, rootJ)
	}
	fileC, rootC := e.s.rbxShareFile(`c:/Sets/TrackC.mp3`)
	if fileC != filepath.Join(shareC, "TrackC.mp3") || rootC != shareC {
		t.Fatalf("C drive share match failed: file=%q root=%q", fileC, rootC)
	}

	// A single folder whose name literally contains ';' still matches verbatim.
	semiShare := t.TempDir()
	os.WriteFile(filepath.Join(semiShare, "ok.flac"), []byte("fLaC"), 0o644)
	os.WriteFile(filepath.Join(e.s.cfg.UIDir, "settings.conf"),
		[]byte("scope=rekordbox\nprolink_share=1\nrekordbox_share=/Users/dj/A;B\n"), 0o644)
	mounts, _ = json.Marshal([]RemoteMount{{ID: "ms", Name: "Semi", MountPoint: semiShare, Enabled: true}})
	os.WriteFile(e.s.mountsConfigPath(), mounts, 0o644)
	mountedAt = func(p string) bool { return p == semiShare }
	if f, _ := e.s.rbxShareFile("/Users/dj/A;B/ok.flac"); f != filepath.Join(semiShare, "ok.flac") {
		t.Fatalf("literal semicolon folder failed: %q", f)
	}
}

func TestProlinkDiagProbesRekordboxExports_512(t *testing.T) {
	ui := t.TempDir()
	os.WriteFile(filepath.Join(ui, "settings.conf"), []byte("prolink_share=1\n"), 0o644)
	procNetDir = t.TempDir()
	t.Cleanup(func() { procNetDir = "/proc/net" })
	srv := New(Config{StateDir: t.TempDir(), UIDir: ui, AccessToken: "tok"}, nil)
	defer srv.Close()
	t.Setenv("ENGINEX_PROLINK_STATE", filepath.Join(t.TempDir(), "none.json"))

	// Stand up a fake Windows rekordbox NFS server and register a rekordbox peer on 127.0.0.1.
	jRoot := t.TempDir()
	nfs := startFakeWindowsRekordboxNFS(t, map[string]string{"/J/": jRoot}, []string{"/J/"}, false, true)
	oldPM := rbxDiagPortmap
	rbxDiagPortmap = nfs.port()
	t.Cleanup(func() { rbxDiagPortmap = oldPM })

	prolinkMu.Lock()
	postedDevices[srv] = map[string]prolink.Device{
		"17": {Number: 17, Name: "rekordbox", Address: "127.0.0.1", LastSeen: time.Now()},
	}
	prolinkMu.Unlock()
	defer func() { prolinkMu.Lock(); delete(postedDevices, srv); prolinkMu.Unlock() }()

	req := httptest.NewRequest(http.MethodGet, "/v1/enginex/prolink/diag", nil)
	req.RemoteAddr = "127.0.0.1:1"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var d prolinkDiag
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Peers) != 1 || !strings.Contains(d.Peers[0].NFS, "/J/[utf16]") {
		t.Fatalf("rekordbox peer NFS exports missing from diag: %+v", d.Peers)
	}
}
