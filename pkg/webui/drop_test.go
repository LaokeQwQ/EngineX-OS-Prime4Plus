package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
	"github.com/Cd1s/EngineX-OS/pkg/analyzer"
	"github.com/Cd1s/EngineX-OS/pkg/deemixclient"
	"github.com/Cd1s/EngineX-OS/pkg/resourceguard"
)

func dropPost(t *testing.T, srv *httptest.Server, query string, files map[string][]byte, token string) (int, dropResult) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, data := range files {
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write(data)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", srv.URL+"/api/drop?"+query, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var res dropResult
	json.NewDecoder(resp.Body).Decode(&res)
	return resp.StatusCode, res
}

func TestWiFiDropSavesSafely(t *testing.T) {
	media := t.TempDir()
	usb := filepath.Join(media, "USB 1")
	os.MkdirAll(usb, 0o755)
	os.MkdirAll(filepath.Join(media, ".hidden"), 0o755)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(media, "linked"))
	ui := New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()

	req, _ := http.NewRequest("GET", srv.URL+"/api/drives", nil)
	req.Header.Set("Authorization", "Bearer c")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var drives []dropDrive
	json.NewDecoder(resp.Body).Decode(&drives)
	resp.Body.Close()
	if len(drives) != 1 || drives[0].Name != "USB 1" || drives[0].Free <= 0 || drives[0].Total < drives[0].Free {
		t.Fatalf("drives: %+v", drives)
	}

	if code, _ := dropPost(t, srv, "drive=USB+1", map[string][]byte{"a.mp3": []byte("x")}, ""); code != 401 {
		t.Fatalf("no login: %d", code)
	}
	code, res := dropPost(t, srv, "drive=USB+1&playlist=Set+1", map[string][]byte{"../../evil.mp3": []byte("one"), `C:\Music\Artist: Track.flac`: []byte("two")}, "c")
	if code != 200 || len(res.Saved) != 2 {
		t.Fatalf("%d %+v", code, res)
	}
	set := filepath.Join(usb, "Wi-Fi Drop", "Set 1")
	if b, _ := os.ReadFile(filepath.Join(set, "evil.mp3")); string(b) != "one" {
		t.Fatal("traversal name not reduced to its base")
	}
	if b, _ := os.ReadFile(filepath.Join(set, "Artist_ Track.flac")); string(b) != "two" {
		t.Fatal("Windows path / FAT-invalid name not cleaned")
	}
	// The same name again is kept next to the first, never over it.
	if code, res = dropPost(t, srv, "drive=USB+1&playlist=Set+1", map[string][]byte{"evil.mp3": []byte("three")}, "c"); code != 200 || res.Saved[0] != "Wi-Fi Drop/Set 1/evil (2).mp3" {
		t.Fatalf("%d %+v", code, res)
	}
	if b, _ := os.ReadFile(filepath.Join(set, "evil.mp3")); string(b) != "one" {
		t.Fatal("existing file overwritten")
	}
	// Default folder, then refusals.
	if code, res = dropPost(t, srv, "drive=USB+1", map[string][]byte{"b.wav": []byte("w")}, "c"); code != 200 || res.Saved[0] != "Wi-Fi Drop/Wi-Fi Drop/b.wav" {
		t.Fatalf("default playlist: %d %+v", code, res)
	}
	for q, files := range map[string]map[string][]byte{
		"drive=linked":                 {"a.mp3": []byte("x")},
		"drive=.hidden":                {"a.mp3": []byte("x")},
		"drive=nope":                   {"a.mp3": []byte("x")},
		"drive=USB+1&playlist=..":      {"a.mp3": []byte("x")},
		"drive=USB+1&playlist=a%2Fb":   {"a.mp3": []byte("x")},
		"drive=USB+1&playlist=Set+1":   {"run.exe": []byte("MZ")},
		"drive=USB+1&playlist=Empty+1": {"e.mp3": nil},
	} {
		if code, _ := dropPost(t, srv, q, files, "c"); code < 400 {
			t.Errorf("%s accepted: %d", q, code)
		}
	}
	if _, err := os.Stat(filepath.Join(usb, "Wi-Fi Drop", "Empty 1", "e.mp3")); err == nil {
		t.Error("empty file kept")
	}
	// A symlinked Wi-Fi Drop folder is refused, so nothing lands outside the drive.
	os.RemoveAll(filepath.Join(usb, "Wi-Fi Drop"))
	os.Symlink(outside, filepath.Join(usb, "Wi-Fi Drop"))
	if code, _ := dropPost(t, srv, "drive=USB+1", map[string][]byte{"a.mp3": []byte("x")}, "c"); code != 500 {
		t.Fatalf("symlinked folder: %d", code)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote outside the drive: %v", entries)
	}
	filepath.Walk(media, func(p string, _ os.FileInfo, _ error) error {
		if strings.HasSuffix(p, ".part") {
			t.Errorf("leftover %s", p)
		}
		return nil
	})
}

func TestDriveKind(t *testing.T) {
	for _, c := range []struct{ dev, sys, want string }{
		{"/dev/mmcblk0p7", "/sys/devices/platform/mmc/mmcblk0/mmcblk0p7", "internal"}, // az01-internal eMMC
		{"/dev/mmcblk1p1", "/sys/devices/platform/mmc/mmcblk1/mmcblk1p1", "sd"},
		{"/dev/mmcblk2p1", "/sys/devices/platform/mmc/mmcblk2/mmcblk2p1", "sd"},
		{"/dev/sda1", "/sys/devices/platform/usb/usb1/1-1/host0/block/sda/sda1", "usb"},
		{"/dev/sdb1", "/sys/devices/platform/ahci/ata1/host1/block/sdb/sdb1", "hd"},
		{"", "", "drive"},
	} {
		if got := driveKind(c.dev, c.sys); got != c.want {
			t.Errorf("%s: %s, want %s", c.dev, got, c.want)
		}
	}
}

func TestDriveKindPRIME4PlusInternalSATA(t *testing.T) {
	mkUSB := func(host, port, vid, pid, rem, disk, part string) string {
		t.Helper()
		base := filepath.Join(t.TempDir(), "sys", "devices", "platform", host, "usb1", "1-1", port)
		blk := filepath.Join(base, port+":1.0", "host0", "target0:0:0", "0:0:0:0", "block", disk)
		target := blk
		if part != "" {
			target = filepath.Join(blk, part)
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "idVendor"), []byte(vid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "idProduct"), []byte(pid+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(blk, "removable"), []byte(rem+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return target
	}

	cases := []struct {
		name string
		dev  string
		sys  string
		want string
	}{
		{"internal JMS578 on port 1-1.4 partition", "/dev/sda1", mkUSB("ff500000.usb", "1-1.4", "152d", "0578", "1", "sda", "sda1"), "hd"},
		{"internal JMS578 on port 1-1.4 whole disk", "/dev/sda", mkUSB("ff500000.usb", "1-1.4", "152d", "0578", "0", "sda", ""), "hd"},
		{"internal JMS578 removable=0 on ff500000.usb", "/dev/sdb1", mkUSB("ff500000.usb", "1-1.3", "152d", "0578", "0", "sdb", "sdb1"), "hd"},
		{"external JMS578 removable=1 on other port", "/dev/sdc1", mkUSB("ff500000.usb", "1-1.2", "152d", "0578", "1", "sdc", "sdc1"), "usb"},
		{"external USB stick removable=0 on ff500000.usb", "/dev/sdd1", mkUSB("ff500000.usb", "1-1.4", "0781", "5581", "0", "sdd", "sdd1"), "usb"},
		{"JMS578 on different USB controller", "/dev/sde1", mkUSB("ff540000.usb", "1-1.4", "152d", "0578", "0", "sde", "sde1"), "usb"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := driveKind(tc.dev, tc.sys); got != tc.want {
				t.Fatalf("driveKind(%s, %s) = %q, want %q", tc.dev, tc.sys, got, tc.want)
			}
		})
	}
}

// A FLAC dropped on the drive stream-sync imports into is analysed and lands
// in a playlist named after the drop folder.
func TestWiFiDropImportsIntoLibraryDrive(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	lib, err := analyzer.OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	var flac bytes.Buffer
	if err := testaudio.FLAC(&flac, testaudio.Song(8)); err != nil {
		t.Fatal(err)
	}
	jobs := NewJobs(Pipeline{Guard: resourceguard.New(resourceguard.Config{Disabled: true}), Catalog: fixtureCatalog{}, Deemix: &deemixclient.Client{DownloadDir: t.TempDir()}, Library: lib})
	defer jobs.Close()
	ui := New(Config{AccessToken: "c", MediaRoot: filepath.Dir(root), StateDir: t.TempDir()}, jobs)
	srv := httptest.NewServer(ui)
	defer srv.Close()
	code, res := dropPost(t, srv, "drive="+filepath.Base(root)+"&playlist=Friday", map[string][]byte{"set opener.flac": flac.Bytes(), "notes.wav": testaudio.WAV(testaudio.Song(1))}, "c")
	if code != 200 || len(res.Saved) != 2 || res.Imported != 1 {
		t.Fatalf("%d %+v", code, res)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		var title string
		err := db.QueryRow("SELECT p.title FROM Track t JOIN PlaylistEntity pe ON pe.trackId=t.id JOIN Playlist p ON p.id=pe.listId WHERE t.filename='set opener.flac'").Scan(&title)
		if err == nil && title == "Friday" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not imported: %v %q %+v", err, title, jobs.List())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// stream-sync runs with ReadTimeout 30 s; an upload slower than the server's
// read timeout must still finish.
func TestWiFiDropOutlivesServerReadTimeout(t *testing.T) {
	media := t.TempDir()
	os.MkdirAll(filepath.Join(media, "SD"), 0o755)
	srv := httptest.NewUnstartedServer(New(Config{AccessToken: "c", MediaRoot: media, StateDir: t.TempDir()}, nil))
	srv.Config.ReadTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		fw, _ := mw.CreateFormFile("file", "slow.flac")
		for i := 0; i < 8; i++ {
			fw.Write(bytes.Repeat([]byte{byte(i)}, 4096))
			time.Sleep(100 * time.Millisecond)
		}
		mw.Close()
		pw.Close()
	}()
	req, _ := http.NewRequest("POST", srv.URL+"/api/drop?drive=SD", pr)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer c")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	st, err := os.Stat(filepath.Join(media, "SD", "Wi-Fi Drop", "Wi-Fi Drop", "slow.flac"))
	if resp.StatusCode != 200 || err != nil || st.Size() != 8*4096 {
		t.Fatalf("%d %v", resp.StatusCode, err)
	}
}

// #311: AZ04 decks (PRIME 4 G2 / SYSTEM ONE) mount /data without a
// /media/az01-internal bind mount. Wi-Fi Drop must still expose /data as
// internal storage, deduplicate when /media/az01-internal already points to
// /data, avoid name collisions with a removable drive named az01-internal,
// and refuse symlinks.
func TestWiFiDropInternalDataFallback(t *testing.T) {
	t.Run("az04 empty media exposes DataRoot", func(t *testing.T) {
		media := t.TempDir()
		data := t.TempDir()
		ui := New(Config{AccessToken: "c", MediaRoot: media, DataRoot: data, StateDir: t.TempDir()}, nil)
		srv := httptest.NewServer(ui)
		defer srv.Close()

		req, _ := http.NewRequest("GET", srv.URL+"/api/drives", nil)
		req.Header.Set("Authorization", "Bearer c")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var drives []dropDrive
		json.NewDecoder(resp.Body).Decode(&drives)
		resp.Body.Close()
		if len(drives) != 1 || drives[0].Name != internalDriveName || drives[0].Kind != "internal" || drives[0].Path != data || drives[0].Free <= 0 || drives[0].Total < drives[0].Free {
			t.Fatalf("drives: %+v", drives)
		}

		code, res := dropPost(t, srv, "drive=az01-internal&playlist=Warmup", map[string][]byte{"track.mp3": []byte("audio")}, "c")
		if code != 200 || len(res.Saved) != 1 || res.Saved[0] != "Wi-Fi Drop/Warmup/track.mp3" {
			t.Fatalf("%d %+v", code, res)
		}
		if b, _ := os.ReadFile(filepath.Join(data, "Wi-Fi Drop", "Warmup", "track.mp3")); string(b) != "audio" {
			t.Fatalf("saved content: %q", b)
		}

		// Placeholder label text or unknown drive is cleanly rejected with Connection: close.
		reqBad, _ := http.NewRequest("POST", srv.URL+"/api/drop?drive=No+writable+drive", strings.NewReader("payload"))
		reqBad.Header.Set("Authorization", "Bearer c")
		respBad, err := srv.Client().Do(reqBad)
		if err != nil {
			t.Fatal(err)
		}
		var errBody map[string]string
		json.NewDecoder(respBad.Body).Decode(&errBody)
		respBad.Body.Close()
		if respBad.StatusCode != 400 || errBody["error"] != "unknown or read-only drive" {
			t.Fatalf("bad drive: %d %+v", respBad.StatusCode, errBody)
		}
	})

	t.Run("deduplicates when media already holds DataRoot", func(t *testing.T) {
		media := t.TempDir()
		internal := filepath.Join(media, internalDriveName)
		os.MkdirAll(internal, 0o755)
		ui := New(Config{AccessToken: "c", MediaRoot: media, DataRoot: internal, StateDir: t.TempDir()}, nil)
		drives := ui.dropDrives()
		if len(drives) != 1 || drives[0].Name != internalDriveName || drives[0].Kind != "internal" || drives[0].Path != internal {
			t.Fatalf("expected single deduped internal drive, got %+v", drives)
		}
	})

	t.Run("avoids name collision with removable drive named az01-internal", func(t *testing.T) {
		media := t.TempDir()
		os.MkdirAll(filepath.Join(media, internalDriveName), 0o755)
		data := t.TempDir()
		ui := New(Config{AccessToken: "c", MediaRoot: media, DataRoot: data, StateDir: t.TempDir()}, nil)
		drives := ui.dropDrives()
		if len(drives) != 2 {
			t.Fatalf("expected 2 drives, got %+v", drives)
		}
		if drives[0].Name != internalDriveName || drives[0].Kind == "internal" {
			t.Fatalf("media drive misclassified: %+v", drives[0])
		}
		if drives[1].Name != "internal" || drives[1].Kind != "internal" || drives[1].Path != data {
			t.Fatalf("fallback internal drive mismatch: %+v", drives[1])
		}
	})

	t.Run("refuses symlinked DataRoot", func(t *testing.T) {
		media := t.TempDir()
		realData := t.TempDir()
		linkData := filepath.Join(t.TempDir(), "data-link")
		os.Symlink(realData, linkData)
		ui := New(Config{AccessToken: "c", MediaRoot: media, DataRoot: linkData, StateDir: t.TempDir()}, nil)
		if drives := ui.dropDrives(); len(drives) != 0 {
			t.Fatalf("symlinked DataRoot accepted: %+v", drives)
		}
	})
}

func TestWiFiDropConsoleUIContract(t *testing.T) {
	b, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{
		`o.value='';o.textContent=t('noDrive')`,
		`id==='rbWbDrive'?lastDrives.filter(d=>d.kind!=='internal'):lastDrives`,
		`x.onerror=x.onabort=x.ontimeout=()=>bad(Error(t('netDown')))`,
		`catch(err){$('dropState').textContent=(err&&err.message)||t('netDown')`,
		`finally{$('dropProgress').hidden=true;$('dropProgress').value=0;$('dropFiles').value=''}`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html missing %q", want)
		}
	}
}

func TestCJKUnicodeFAT32FilenamesAndSQLiteLookup(t *testing.T) {
	// 1. NFD Japanese dakuten (が), Korean Hangul Jamo (한글), Latin (Café) -> NFC.
	nfdJP := "か\u3099きくけこ - 夜に駆ける.flac"
	gotJP := dropFileName(nfdJP)
	if gotJP != "がきくけこ - 夜に駆ける.flac" {
		t.Fatalf("Japanese NFD not normalized to NFC: %q", gotJP)
	}
	nfdKR := "\u1112\u1161\u11ab\u1100\u1173\u11af.mp3" // 한글 in NFD Jamo
	gotKR := dropFileName(nfdKR)
	if gotKR != "한글.mp3" {
		t.Fatalf("Korean NFD Jamo not normalized to NFC: %q", gotKR)
	}
	nfdLatin := "Cafe\u0301: Mix*1?\"<>|.wav"
	gotLatin := dropFileName(nfdLatin)
	if gotLatin != "Café_ Mix_1_____.wav" {
		t.Fatalf("Latin NFD + FAT32 chars: got %q", gotLatin)
	}

	// 2. Trailing dots/spaces and ASCII control characters stripped; Windows reserved basenames neutralized.
	if got := dropFileName("Track\x01Name... .mp3"); got != "TrackName.mp3" {
		t.Fatalf("trailing dots/control chars: got %q", got)
	}
	for _, res := range []string{"CON.mp3", "prn.flac", "AUX.wav", "nul.aiff", "COM1.mp3", "lpt9.ogg"} {
		got := dropFileName(res)
		if !strings.HasPrefix(got, "_") || !plainName(got) {
			t.Fatalf("reserved name %q -> %q (plainName=%v)", res, got, plainName(got))
		}
	}

	// 3. Long CJK filename (>255 UTF-8 bytes) capped on valid rune boundary, and saveDrop collision suffix stays <= 255 bytes.
	longCJK := strings.Repeat("中文歌曲名", 30) + ".flac" // 455 bytes
	capped := dropFileName(longCJK)
	if len(capped) > 255 || !strings.HasSuffix(capped, ".flac") || !plainName(capped) {
		t.Fatalf("long CJK cap failed: len=%d name=%q", len(capped), capped)
	}
	dir := t.TempDir()
	first, err := saveDrop(dir, dir, capped, strings.NewReader("audio1"))
	if err != nil || len(first) > 255 {
		t.Fatalf("first saveDrop: %v len=%d", err, len(first))
	}
	second, err := saveDrop(dir, dir, capped, strings.NewReader("audio2"))
	if err != nil || len(second) > 255 || second == first || !strings.HasSuffix(second, " (2).flac") {
		t.Fatalf("collision saveDrop: err=%v len=%d second=%q", err, len(second), second)
	}

	// 4. dropPlaylist normalizes NFC CJK/JP, strips FAT32 chars, and still rejects traversal/hidden names.
	if got := dropPlaylist("夜に駆ける: Set*1... "); got != "夜に駆ける_ Set_1" || !plainName(got) {
		t.Fatalf("dropPlaylist CJK: %q", got)
	}
	for _, bad := range []string{"..", "../x", "a/b", `a\b`, ".hidden"} {
		if got := dropPlaylist(bad); got != "" {
			t.Fatalf("dropPlaylist(%q) = %q, want empty", bad, got)
		}
	}

	// 5. stemsFileName sanitizes FAT32 chars, NFC, reserved names, and caps to <=255 UTF-8 bytes.
	if got := stemsFileName("Cafe\u0301: DJ?", "Track*<1>|\"#", ".flac"); strings.ContainsAny(got, `:*?"<>|/#?%`) || !strings.HasPrefix(got, "Café") {
		t.Fatalf("stemsFileName sanitization: %q", got)
	}
	if got := stemsFileName("", "CON", ".mp3"); !strings.HasPrefix(got, "_") {
		t.Fatalf("stemsFileName reserved CON: %q", got)
	}
	if got := stemsFileName(strings.Repeat("日本語", 40), strings.Repeat("テスト", 40), ".flac"); len(got)+len(".flac") > 255 {
		t.Fatalf("stemsFileName exceeded 255 bytes: %d", len(got)+len(".flac"))
	}

	// 6. SQLite internalTrackID matches macOS NFD Track rows when queried by NFC path (and vice versa).
	dbPath := filepath.Join(t.TempDir(), "m.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, filename TEXT, path TEXT)`); err != nil {
		t.Fatal(err)
	}
	lib := t.TempDir()
	nfdFile := "か\u3099き.mp3"
	nfcFile := "がき.mp3"
	if _, err := db.Exec(`INSERT INTO Track (id, filename, path) VALUES (42, ?, ?)`, nfdFile, "../Music/"+nfdFile); err != nil {
		t.Fatal(err)
	}
	gotID, err := internalTrackID(context.Background(), db, lib, filepath.Join(lib, "..", "Music", nfcFile))
	if err != nil || gotID != 42 {
		t.Fatalf("internalTrackID NFC->NFD lookup: id=%d err=%v, want 42", gotID, err)
	}
}

func TestRound2DropStemsAndOfflineAtomicFilenameEdgeCases(t *testing.T) {
	// 1. Post-truncation Windows reserved name ("CON" + 250 spaces + "a.mp3") -> neutralized and passes plainName.
	postTruncRes := "CON" + strings.Repeat(" ", 250) + "a.mp3"
	if got := dropFileName(postTruncRes); got != "_CON.mp3" || !plainName(got) {
		t.Fatalf("post-truncation reserved dropFileName = %q (plainName=%v)", got, plainName(got))
	}
	// Reserved prefix with full-length stem ("CON." + 250 'a's + ".mp3") re-truncates after prepending "_".
	fullRes := "CON." + strings.Repeat("a", 250) + ".mp3"
	if got := dropFileName(fullRes); len(got) > maxFATNameBytes || !strings.HasPrefix(got, "_CON.") || !plainName(got) {
		t.Fatalf("full-length reserved dropFileName len=%d got=%q plain=%v", len(got), got, plainName(got))
	}

	// 2. Leading alternating dots and spaces (". .song.mp3") and full-width CJK space (U+3000).
	if got := dropFileName(". .song.mp3"); got != "song.mp3" || !plainName(got) {
		t.Fatalf("dropFileName(. .song.mp3) = %q (plain=%v)", got, plainName(got))
	}
	if got := dropFileName("歌单\u3000.mp3"); got != "歌单.mp3" || !plainName(got) {
		t.Fatalf("dropFileName(U+3000) = %q (plain=%v)", got, plainName(got))
	}
	longU3000 := strings.Repeat("歌", 82) + "\u3000" + "尾歌.mp3" // 246 + 3 + 6 + 4 = 259 bytes, truncates right after U+3000
	if got := dropFileName(longU3000); len(got) > maxFATNameBytes || !plainName(got) {
		t.Fatalf("dropFileName long U+3000 len=%d got=%q plain=%v", len(got), got, plainName(got))
	}

	// 3. dropPlaylist handles U+3000 and post-truncation reserved names cleanly.
	if got := dropPlaylist("歌单\u3000."); got != "歌单" || !plainName(got) {
		t.Fatalf("dropPlaylist(U+3000) = %q (plain=%v)", got, plainName(got))
	}
	if got := dropPlaylist("CON" + strings.Repeat(" ", 253) + "a"); got != "_CON" || !plainName(got) {
		t.Fatalf("dropPlaylist post-truncation reserved = %q (plain=%v)", got, plainName(got))
	}

	// 4. stemsFileName re-truncates if prepending "_" exceeds 255-len(ext).
	if got := stemsFileName("", "CON."+strings.Repeat("a", 250), ".flac"); len(got)+len(".flac") > maxFATNameBytes || !strings.HasPrefix(got, "_CON.") {
		t.Fatalf("stemsFileName reserved+max len=%d got=%q", len(got)+len(".flac"), got)
	}

	// 5. writeAtomicInRoot succeeds for a 255-byte CJK sidecar filename (previously ENAMETOOLONG at 260 bytes).
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	stem := stemsFileName("", strings.Repeat("音", 100), ".flac.analysis")
	sidecarName := stem + ".flac.analysis"
	if len(sidecarName) < 252 || len(sidecarName) > maxFATNameBytes {
		t.Fatalf("expected ~255-byte sidecar name, got len=%d (%q)", len(sidecarName), sidecarName)
	}
	wantData := []byte("RBXA1-test-analysis-payload")
	if err := writeAtomicInRoot(root, sidecarName, wantData); err != nil {
		t.Fatalf("writeAtomicInRoot(len=%d) failed: %v", len(sidecarName), err)
	}
	gotData, err := root.ReadFile(sidecarName)
	if err != nil || string(gotData) != string(wantData) {
		t.Fatalf("sidecar readback mismatch: err=%v got=%q", err, gotData)
	}
}
