package webui

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/dbhealer"
)

func TestHotCuesGetAndPost(t *testing.T) {
	mediaRoot := t.TempDir()
	driveName := "USB_DRIVE"
	driveDir := filepath.Join(mediaRoot, driveName)
	dbDir := filepath.Join(driveDir, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ui := New(Config{
		AccessToken: "test-token",
		MediaRoot:   mediaRoot,
		UIDir:       t.TempDir(),
		StateDir:    t.TempDir(),
	}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()

	client := srv.Client()

	// 1. Initial GET on an empty drive: should return 8 default slots & palette
	getURL := srv.URL + "/v1/enginex/hotcues?drive=" + driveName + "&trackId=123"
	resp, err := client.Get(getURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	var getRes hotCuesResponse
	if err := json.NewDecoder(resp.Body).Decode(&getRes); err != nil {
		t.Fatal(err)
	}
	if getRes.Drive != driveName || getRes.TrackID != 123 {
		t.Fatalf("response mismatch: drive=%s, trackId=%d", getRes.Drive, getRes.TrackID)
	}
	if len(getRes.Cues) != 8 || len(getRes.Slots) != 8 {
		t.Fatalf("expected 8 slots, got cues=%d slots=%d", len(getRes.Cues), len(getRes.Slots))
	}
	if len(getRes.Palette) != 16 {
		t.Fatalf("expected 16 palette colors, got %d", len(getRes.Palette))
	}
	for i, slot := range getRes.Cues {
		if slot.Index != i || slot.Label != "" || slot.Color != "" {
			t.Fatalf("slot %d not empty: %+v", i, slot)
		}
	}

	// 2. POST update slot 0: label="Drop", color="#E53935", positionMs=15000
	pos := 15000.0
	postBody, _ := json.Marshal(map[string]any{
		"drive":      driveName,
		"trackId":    123,
		"index":      0,
		"label":      "Drop",
		"color":      "#E53935",
		"positionMs": pos,
	})
	postResp, err := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody))
	if err != nil {
		t.Fatal(err)
	}
	defer postResp.Body.Close()
	if postResp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", postResp.StatusCode)
	}
	var postRes hotCuesResponse
	if err := json.NewDecoder(postResp.Body).Decode(&postRes); err != nil {
		t.Fatal(err)
	}
	if postRes.Cues[0].Label != "Drop" || postRes.Cues[0].Color != "#E53935" || postRes.Cues[0].PositionMS != 15000 {
		t.Fatalf("post response slot 0 mismatch: %+v", postRes.Cues[0])
	}

	// 3. POST update slot 3: label="Break", color="#00ACC1"
	postBody2, _ := json.Marshal(map[string]any{
		"drive":   driveName,
		"trackId": 123,
		"index":   3,
		"label":   "Break",
		"color":   "#00ACC1",
	})
	postResp2, err := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody2))
	if err != nil {
		t.Fatal(err)
	}
	defer postResp2.Body.Close()
	if postResp2.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", postResp2.StatusCode)
	}

	// 4. Verify persistence in enginex_hotcues.json
	jsonPath := filepath.Join(dbDir, "enginex_hotcues.json")
	jsonBytes, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatalf("file not created: %v", err)
	}
	var diskMap map[string][]HotCueSlot
	if err := json.Unmarshal(jsonBytes, &diskMap); err != nil {
		t.Fatalf("invalid json on disk: %v", err)
	}
	diskSlots, ok := diskMap["123"]
	if !ok || len(diskSlots) != 8 {
		t.Fatalf("track 123 missing or wrong slot count on disk: %+v", diskMap)
	}
	if diskSlots[0].Label != "Drop" || diskSlots[0].Color != "#E53935" {
		t.Fatalf("slot 0 on disk mismatch: %+v", diskSlots[0])
	}
	if diskSlots[3].Label != "Break" || diskSlots[3].Color != "#00ACC1" {
		t.Fatalf("slot 3 on disk mismatch: %+v", diskSlots[3])
	}

	// 5. GET again and verify updated slots
	resp2, err := client.Get(getURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	var getRes2 hotCuesResponse
	json.NewDecoder(resp2.Body).Decode(&getRes2)
	if getRes2.Cues[0].Label != "Drop" || getRes2.Cues[0].Color != "#E53935" {
		t.Fatalf("get slot 0 mismatch: %+v", getRes2.Cues[0])
	}
	if getRes2.Cues[3].Label != "Break" || getRes2.Cues[3].Color != "#00ACC1" {
		t.Fatalf("get slot 3 mismatch: %+v", getRes2.Cues[3])
	}
}

func TestHotCuesValidationAndSecurity(t *testing.T) {
	mediaRoot := t.TempDir()
	driveName := "VALID_DRIVE"
	driveDir := filepath.Join(mediaRoot, driveName)
	os.MkdirAll(filepath.Join(driveDir, "Engine Library", "Database2"), 0o755)

	ui := New(Config{
		AccessToken: "test-token",
		MediaRoot:   mediaRoot,
		UIDir:       t.TempDir(),
		StateDir:    t.TempDir(),
	}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()

	client := srv.Client()

	// 1. Path traversal attacks
	traversals := []string{
		"../etc",
		"..",
		"../../",
		"/root",
		"foo/bar",
		"drive\\escape",
	}
	for _, badDrive := range traversals {
		resp, _ := client.Get(srv.URL + "/v1/enginex/hotcues?drive=" + badDrive + "&trackId=1")
		if resp.StatusCode != 400 {
			t.Errorf("expected 400 for GET traversal %q, got %d", badDrive, resp.StatusCode)
		}
		resp.Body.Close()

		postBody, _ := json.Marshal(map[string]any{
			"drive":   badDrive,
			"trackId": 1,
			"index":   0,
			"label":   "Bad",
			"color":   "#E53935",
		})
		pResp, _ := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody))
		if pResp.StatusCode != 400 {
			t.Errorf("expected 400 for POST traversal %q, got %d", badDrive, pResp.StatusCode)
		}
		pResp.Body.Close()
	}

	// 2. Out of bounds index
	for _, badIndex := range []int{-1, 8, 99} {
		postBody, _ := json.Marshal(map[string]any{
			"drive":   driveName,
			"trackId": 1,
			"index":   badIndex,
			"label":   "Bad",
			"color":   "#E53935",
		})
		pResp, _ := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody))
		if pResp.StatusCode != 400 {
			t.Errorf("expected 400 for index %d, got %d", badIndex, pResp.StatusCode)
		}
		pResp.Body.Close()
	}

	// 3. Invalid color format
	for _, badColor := range []string{"red", "#12345", "#1234567", "#GGGGGG", "E53935", "#12"} {
		postBody, _ := json.Marshal(map[string]any{
			"drive":   driveName,
			"trackId": 1,
			"index":   0,
			"label":   "Bad",
			"color":   badColor,
		})
		pResp, _ := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody))
		if pResp.StatusCode != 400 {
			t.Errorf("expected 400 for color %q, got %d", badColor, pResp.StatusCode)
		}
		pResp.Body.Close()
	}

	// 4. Invalid trackId
	for _, badTrackID := range []any{-1, 0, "not-a-number"} {
		postBody, _ := json.Marshal(map[string]any{
			"drive":   driveName,
			"trackId": badTrackID,
			"index":   0,
			"label":   "Bad",
			"color":   "#E53935",
		})
		pResp, _ := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody))
		if pResp.StatusCode != 400 {
			t.Errorf("expected 400 for trackId %v, got %d", badTrackID, pResp.StatusCode)
		}
		pResp.Body.Close()
	}
}

func TestHotCuesSyncWithMDB(t *testing.T) {
	mediaRoot := t.TempDir()
	driveName := "SYNC_DRIVE"
	driveDir := filepath.Join(mediaRoot, driveName)
	dbDir := filepath.Join(driveDir, "Engine Library", "Database2")
	os.MkdirAll(dbDir, 0o755)

	dbPath := filepath.Join(dbDir, "m.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE PerformanceData (
			trackId INTEGER PRIMARY KEY,
			quickCues BLOB
		);
	`)
	if err != nil {
		t.Fatal(err)
	}

	// Create an initial raw quickCues blob with 8 slots
	var raw bytes.Buffer
	_ = binaryWriteBigEndian(&raw, uint64(8))
	for i := 0; i < 8; i++ {
		raw.WriteByte(0)                     // label length 0
		_ = binaryWriteBigEndian(&raw, -1.0) // position
		raw.Write([]byte{0, 0, 0, 0})        // ARGB
	}
	compressed := dbhealer.EncodeQCompress(raw.Bytes())
	_, err = db.Exec("INSERT INTO PerformanceData (trackId, quickCues) VALUES (10, ?)", compressed)
	if err != nil {
		t.Fatal(err)
	}

	ui := New(Config{
		AccessToken: "test-token",
		MediaRoot:   mediaRoot,
		UIDir:       t.TempDir(),
		StateDir:    t.TempDir(),
	}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()

	client := srv.Client()

	// Update slot 1 via POST
	postBody, _ := json.Marshal(map[string]any{
		"drive":   driveName,
		"trackId": 10,
		"index":   1,
		"label":   "Chorus",
		"color":   "#FB8C00",
	})
	resp, err := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(postBody))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	// Verify that m.db PerformanceData was updated
	var updatedBlob []byte
	err = db.QueryRow("SELECT quickCues FROM PerformanceData WHERE trackId = 10").Scan(&updatedBlob)
	if err != nil {
		t.Fatal(err)
	}
	decomp, err := dbhealer.DecodeQCompress(updatedBlob)
	if err != nil {
		t.Fatal(err)
	}

	// Decode decompressed slots to verify slot 1
	slots, ok := readHotCuesFromDB(dbPath, 10)
	if !ok || len(slots) != 8 {
		t.Fatalf("readHotCuesFromDB failed: ok=%v, slots=%+v, decompLen=%d", ok, slots, len(decomp))
	}
	if slots[1].Label != "Chorus" || slots[1].Color != "#FB8C00" {
		t.Fatalf("synced slot 1 mismatch in m.db: %+v", slots[1])
	}

	// Update slot 1 label only (empty color) via trackUri without drive/trackId:
	// must resolve the track and preserve the existing #FB8C00 color.
	_, err = db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT); INSERT INTO Track VALUES (10, 'Music/Test.mp3', 'Test.mp3')`)
	if err != nil {
		t.Fatal(err)
	}
	labelOnlyBody, _ := json.Marshal(map[string]any{
		"trackUri":  "file:///media/SYNC_DRIVE/Music/Test.mp3",
		"stockEdit": true,
		"index":     1,
		"label":     "Vocal Drop",
	})
	lResp, err := client.Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(labelOnlyBody))
	if err != nil {
		t.Fatal(err)
	}
	defer lResp.Body.Close()
	if lResp.StatusCode != 200 {
		t.Fatalf("expected 200 for label-only update, got %d", lResp.StatusCode)
	}
	slots, ok = readHotCuesFromDB(dbPath, 10)
	if !ok || slots[1].Label != "Vocal Drop" || slots[1].Color != "#FB8C00" {
		t.Fatalf("label-only update did not preserve color or update label: %+v", slots[1])
	}
}

func TestHotCuesRefusedOnReadOnlyMedia(t *testing.T) {
	mediaRoot := t.TempDir()
	driveName := "RO_DRIVE"
	driveDir := filepath.Join(mediaRoot, driveName)
	dbDir := filepath.Join(driveDir, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dbDir, "m.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT);
		INSERT INTO Track VALUES (10, 'Music/Test.mp3', 'Test.mp3');
		CREATE TABLE PerformanceData (trackId INTEGER PRIMARY KEY, quickCues BLOB);
		INSERT INTO PerformanceData VALUES (10, NULL);
	`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	uiDir := t.TempDir()
	ui := New(Config{
		AccessToken: "test-token",
		MediaRoot:   mediaRoot,
		UIDir:       uiDir,
		StateDir:    t.TempDir(),
	}, nil)
	srv := httptest.NewServer(ui)
	defer srv.Close()

	// 1. Read-only media setting = always must refuse with 403 even with stockEdit=true.
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("read_only_media=always\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"drive":     driveName,
		"trackUri":  "file:///media/RO_DRIVE/Music/Test.mp3",
		"stockEdit": true,
		"index":     0,
		"label":     "ShouldNotSave",
	})
	resp, err := srv.Client().Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("read_only_media=always status = %d, want 403", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dbDir, "enginex_hotcues.json")); !os.IsNotExist(err) {
		t.Fatalf("sidecar should not be created under read_only_media=always")
	}

	// 2. Read-only drive directory (0555) under read_only_media=ask must also refuse with 403 and zero writes.
	if err := os.WriteFile(filepath.Join(uiDir, "settings.conf"), []byte("read_only_media=ask\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dbDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dbDir, 0o755) })
	resp2, err := srv.Client().Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 403 {
		t.Fatalf("read-only dir status = %d, want 403", resp2.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dbDir, "enginex_hotcues.json")); !os.IsNotExist(err) {
		t.Fatalf("sidecar should not be created on read-only drive")
	}
}

func TestHotCuesPropagatesMDBStatError(t *testing.T) {
	mediaRoot := t.TempDir()
	driveName := "BAD_STAT_DRIVE"
	driveDir := filepath.Join(mediaRoot, driveName)
	dbDir := filepath.Join(driveDir, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// A self-referencing m.db symlink causes os.Stat(m.db) to fail with ELOOP
	// (a non-ErrNotExist error even when tests run as root) while dbDir stays writable.
	if err := os.Symlink("m.db", filepath.Join(dbDir, "m.db")); err != nil {
		t.Fatal(err)
	}

	ui := New(Config{
		AccessToken: "test-token",
		MediaRoot:   mediaRoot,
		UIDir:       t.TempDir(),
		StateDir:    t.TempDir(),
	}, nil)
	defer ui.Close()
	srv := httptest.NewServer(ui)
	defer srv.Close()

	body, _ := json.Marshal(map[string]any{
		"drive":   driveName,
		"trackId": 10,
		"index":   0,
		"label":   "Drop",
		"color":   "#E53935",
	})
	resp, err := srv.Client().Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 409 {
		t.Fatalf("expected 409 Conflict on m.db stat error, got %d", resp.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dbDir, "enginex_hotcues.json")); !os.IsNotExist(err) {
		t.Fatalf("sidecar must not be published when m.db stat fails: %v", err)
	}
}

func TestHotCuesUnresolvedStockEditReturnsError(t *testing.T) {
	mediaRoot := t.TempDir()
	driveName := "PRESENT_DRIVE"
	driveDir := filepath.Join(mediaRoot, driveName)
	dbDir := filepath.Join(driveDir, "Engine Library", "Database2")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dbDir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE Track (id INTEGER PRIMARY KEY, path TEXT, filename TEXT);`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	ui := New(Config{
		AccessToken: "test-token",
		MediaRoot:   mediaRoot,
		UIDir:       t.TempDir(),
		StateDir:    t.TempDir(),
	}, nil)
	defer ui.Close()
	srv := httptest.NewServer(ui)
	defer srv.Close()

	// 1. Missing drive with stockEdit=true must fail (400), never 200 Pending:true.
	missingDriveBody, _ := json.Marshal(map[string]any{
		"drive":     "ABSENT_USB",
		"trackUri":  "file:///media/ABSENT_USB/Music/Track.mp3",
		"stockEdit": true,
		"index":     0,
		"label":     "Intro",
	})
	resp1, err := srv.Client().Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(missingDriveBody))
	if err != nil {
		t.Fatal(err)
	}
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusBadRequest {
		t.Fatalf("unresolved drive stockEdit status = %d, want 400", resp1.StatusCode)
	}

	// 2. Present drive but unresolved track with stockEdit=true must fail (409), never 200 Pending:true.
	missingTrackBody, _ := json.Marshal(map[string]any{
		"drive":     driveName,
		"trackUri":  "file:///media/PRESENT_DRIVE/Music/Unknown.mp3",
		"stockEdit": true,
		"index":     0,
		"label":     "Intro",
	})
	resp2, err := srv.Client().Post(srv.URL+"/v1/enginex/hotcues", "application/json", bytes.NewReader(missingTrackBody))
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusConflict {
		t.Fatalf("unresolved track stockEdit status = %d, want 409", resp2.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(dbDir, "enginex_hotcues.json")); !os.IsNotExist(err) {
		t.Fatalf("sidecar should not be created for unresolved track")
	}
}

func binaryWriteBigEndian(buf *bytes.Buffer, v any) error {
	switch val := v.(type) {
	case uint64:
		var b [8]byte
		b[0] = byte(val >> 56)
		b[1] = byte(val >> 48)
		b[2] = byte(val >> 40)
		b[3] = byte(val >> 32)
		b[4] = byte(val >> 24)
		b[5] = byte(val >> 16)
		b[6] = byte(val >> 8)
		b[7] = byte(val)
		buf.Write(b[:])
	case float64:
		var b [8]byte
		bits := math.Float64bits(val)
		b[0] = byte(bits >> 56)
		b[1] = byte(bits >> 48)
		b[2] = byte(bits >> 40)
		b[3] = byte(bits >> 32)
		b[4] = byte(bits >> 24)
		b[5] = byte(bits >> 16)
		b[6] = byte(bits >> 8)
		b[7] = byte(bits)
		buf.Write(b[:])
	}
	return nil
}
