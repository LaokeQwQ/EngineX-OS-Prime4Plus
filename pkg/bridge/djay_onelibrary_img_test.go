package bridge

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"github.com/Cd1s/EngineX-OS/pkg/rekordbox"
	"golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite"
)

func buildDjayANLZ(t *testing.T, beats []rekordbox.Beat, wave []byte) []byte {
	t.Helper()
	var sections bytes.Buffer
	if len(beats) > 0 {
		pqtzLen := uint32(24 + len(beats)*8)
		var s bytes.Buffer
		s.WriteString("PQTZ")
		_ = binary.Write(&s, binary.BigEndian, uint32(24))
		_ = binary.Write(&s, binary.BigEndian, pqtzLen)
		_ = binary.Write(&s, binary.BigEndian, uint32(0))
		_ = binary.Write(&s, binary.BigEndian, uint32(0x80000))
		_ = binary.Write(&s, binary.BigEndian, uint32(len(beats)))
		for _, b := range beats {
			_ = binary.Write(&s, binary.BigEndian, b.Number)
			_ = binary.Write(&s, binary.BigEndian, uint16(b.BPM*100+0.5))
			_ = binary.Write(&s, binary.BigEndian, b.TimeMS)
		}
		sections.Write(s.Bytes())
	}
	if len(wave) > 0 {
		hdr := uint32(24)
		pwvLen := hdr + uint32(len(wave))
		var s bytes.Buffer
		s.WriteString("PWV7")
		_ = binary.Write(&s, binary.BigEndian, hdr)
		_ = binary.Write(&s, binary.BigEndian, pwvLen)
		_ = binary.Write(&s, binary.BigEndian, uint32(3))
		_ = binary.Write(&s, binary.BigEndian, uint32(len(wave)/3))
		_ = binary.Write(&s, binary.BigEndian, uint32(0x00960000))
		s.Write(wave)
		sections.Write(s.Bytes())
	}
	var out bytes.Buffer
	out.WriteString("PMAI")
	_ = binary.Write(&out, binary.BigEndian, uint32(28))
	_ = binary.Write(&out, binary.BigEndian, uint32(28+sections.Len()))
	out.Write(make([]byte, 16))
	out.Write(sections.Bytes())
	return out.Bytes()
}

func TestOneLibraryWithFirmwareImgCJKAndDjayQuantizeHotCues(t *testing.T) {
	t.Setenv("ENGINEX_STAGE_ROOT", t.TempDir())
	mount := t.TempDir()

	// Firmware .img files in USB root alongside OneLibrary export must never break recognition.
	testfixture.Write(t, mount, "PRIME4PLUS-5.4.0.1-EngineX-OS-Denon-PRIME-4-Plus-JC11S-Update.img", []byte("ENGINEX_DATA_BUNDLE_IMG_V1\n"))
	testfixture.Write(t, mount, "PRIME4PLUS-5.4.0-Update.img", []byte("AZ01-STOCK-IMAGE-PLACEHOLDER"))

	// CJK, Japanese NFD/NFC, Korean, Latin, colon, and special-char audio files.
	wav := testfixture.WAV(false)
	t1Rel := "中文歌单/周杰伦 - Re:Zero #1? [Live].wav"
	t2Rel := "日本語/" + norm.NFD.String("がく.wav")
	t3Rel := "한국어/한글 - Café.wav"
	testfixture.Write(t, mount, t1Rel, wav)
	testfixture.Write(t, mount, t2Rel, wav)
	testfixture.Write(t, mount, t3Rel, wav)

	wave := bytes.Repeat([]byte{90, 70, 50}, 128)
	// Track 1: djay fluid beatgrid with Beat.Number==0 + duplicate/backtracking TimeMS.
	dat1 := buildDjayANLZ(t, []rekordbox.Beat{
		{Number: 0, BPM: 120, TimeMS: 100},
		{Number: 0, BPM: 120, TimeMS: 600},
		{Number: 0, BPM: 120, TimeMS: 600}, // duplicate
		{Number: 0, BPM: 120, TimeMS: 599}, // backtracking
		{Number: 0, BPM: 122, TimeMS: 1092},
	}, wave)
	// Track 2: djay single-anchor beatgrid.
	dat2 := buildDjayANLZ(t, []rekordbox.Beat{
		{Number: 1, BPM: 128, TimeMS: 250},
	}, wave)
	// Track 3: djay waveform-only ANLZ with NO PQTZ beats (must synthesize BPM grid for Quantize).
	dat3 := buildDjayANLZ(t, nil, wave)

	testfixture.Write(t, mount, "PIONEER/USBANLZ/P001/ANLZ0000.DAT", dat1)
	testfixture.Write(t, mount, "PIONEER/USBANLZ/P002/ANLZ0000.DAT", dat2)
	testfixture.Write(t, mount, "PIONEER/USBANLZ/P003/ANLZ0000.DAT", dat3)

	// Plaintext djay Pro OneLibrary exportLibrary.db (with djay vendor tables + playlists + cues).
	dbPath := filepath.Join(mount, "PIONEER", "rekordbox", "exportLibrary.db")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		PRAGMA journal_mode=DELETE;
		CREATE TABLE djay_migrations(id INTEGER PRIMARY KEY, version TEXT);
		CREATE TABLE djay_content(content_id INTEGER PRIMARY KEY);
		CREATE TABLE content(
			content_id INTEGER PRIMARY KEY,
			title TEXT,
			bpmx100 INTEGER,
			length INTEGER,
			path TEXT,
			samplingRate INTEGER,
			analysisDataFilePath TEXT
		);
		CREATE TABLE cue(
			cue_id INTEGER PRIMARY KEY,
			content_id INTEGER,
			kind INTEGER,
			colorTableIndex INTEGER,
			cueComment TEXT,
			isActiveLoop INTEGER,
			beatLoopNumerator INTEGER,
			beatLoopDenominator INTEGER,
			inUsec INTEGER,
			outUsec INTEGER
		);
		CREATE TABLE playlist(
			playlist_id INTEGER PRIMARY KEY,
			playlist_id_parent INTEGER,
			sequenceNo INTEGER,
			name TEXT,
			attribute INTEGER
		);
		CREATE TABLE playlistContent(
			playlist_id INTEGER,
			sequenceNo INTEGER,
			content_id INTEGER
		);
		INSERT INTO djay_migrations VALUES (1, '5.2');
		INSERT INTO playlist VALUES (1, 0, 1, 'djay 中文测试列表', 0);
	`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	// Note Track 2 in DB uses NFC while disk has NFD, verifying NFC/NFD resolution end-to-end.
	_, err = db.Exec(`INSERT INTO content VALUES
		(1, '周杰伦 - Re:Zero', 12000, 12, ?, 48000, '/PIONEER/USBANLZ/P001/ANLZ0000.DAT'),
		(2, 'がく', 12800, 12, ?, 48000, '/PIONEER/USBANLZ/P002/ANLZ0000.DAT'),
		(3, '한글 Café', 12800, 12, ?, 48000, '/PIONEER/USBANLZ/P003/ANLZ0000.DAT')`,
		"/"+t1Rel, "/日本語/がく.wav", "/"+t3Rel)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	// Hot Cues: Track 1 has sub-ms dummy outUsec=inUsec+1 (must stay regular Hot Cue, NOT 1ms loop!).
	_, err = db.Exec(`INSERT INTO cue VALUES
		(1, 1, 1, 1, 'Intro', 0, 0, 0, 600000, 600001),
		(2, 2, 1, 2, 'Drop', 0, 0, 0, 250000, -1),
		(3, 3, 1, 3, 'Break', 0, 0, 0, 1000000, 1000200)`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO playlistContent VALUES (1, 1, 1), (1, 2, 2), (1, 3, 3)`)
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	res, err := ConvertAtMount(ctx, mount, MountOptions{OnDemand: true, Full: true})
	if err != nil {
		t.Fatalf("ConvertAtMount with .img + djay OneLibrary failed: %v", err)
	}
	if res.Bypassed || res.Added != 3 || !res.PlaylistsChanged {
		t.Fatalf("ConvertAtMount = %+v, want Added=3 PlaylistsChanged=true Bypassed=false", res)
	}

	// Verify Engine m.db has the OneLibrary playlist and all 3 CJK/colon/NFD tracks.
	mdb, err := sql.Open("sqlite", filepath.Join(mount, "Engine Library", "Database2", "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer mdb.Close()
	var plCount int
	if err := mdb.QueryRow(`SELECT COUNT(*) FROM Playlist WHERE title='djay 中文测试列表'`).Scan(&plCount); err != nil || plCount != 1 {
		t.Fatalf("OneLibrary playlist missing when .img present: count=%d err=%v", plCount, err)
	}
	var uuid string
	if err := mdb.QueryRow(`SELECT uuid FROM Information`).Scan(&uuid); err != nil {
		t.Fatal(err)
	}

	// Verify OnDemandBuilder produces valid multi-anchor beatData + regular Hot Cues (no 1ms phantom loops)
	// for ALL 3 djay tracks so Engine Quantize Q triggers every Hot Cue cleanly.
	builder := NewOnDemandBuilder()
	rows, err := mdb.Query(`SELECT id, path, COALESCE(bpmAnalyzed, 0), COALESCE(length, 0) FROM Track ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	builtCount := 0
	for rows.Next() {
		var id int64
		var p string
		var bpm float64
		var length int
		if err := rows.Scan(&id, &p, &bpm, &length); err != nil {
			t.Fatal(err)
		}
		od, err := builder.Build(ctx, OnDemandRequest{
			Mount:      mount,
			UUID:       uuid,
			EnginePath: p,
			EngineID:   id,
			EngineKey:  -1,
			EngineBPM:  bpm,
			EngineLen:  length,
		})
		if err != nil {
			t.Fatalf("OnDemandBuilder.Build(track %d %q) failed: %v", id, p, err)
		}
		perf, err := rbstate.DecodePerf(od.RBXA1)
		if err != nil {
			t.Fatalf("DecodePerf(track %d): %v", id, err)
		}
		if len(perf.Beats) == 0 || !perf.Complete {
			t.Fatalf("track %d (%q): missing beatData or incomplete: beats=%d complete=%v", id, p, len(perf.Beats), perf.Complete)
		}
		if _, err := enginedb.ParseDisplayPerformance(perf.TrackData, perf.Overview, perf.Beats, perf.QuickCues, perf.Loops); err != nil {
			t.Fatalf("track %d (%q): ParseDisplayPerformance rejected beatData/cues: %v", id, p, err)
		}
		deck, err := enginedb.ParseDeckCuesAndLoops(perf.TrackData, perf.QuickCues, perf.Loops, int64(perf.ActiveLoops))
		if err != nil {
			t.Fatalf("track %d (%q): ParseDeckCuesAndLoops: %v", id, p, err)
		}
		if deck.HotCues[0] == nil {
			t.Fatalf("track %d (%q): Hot Cue 1 missing", id, p)
		}
		if deck.Loops[0] != nil {
			t.Fatalf("track %d (%q): sub-ms dummy outUsec turned Hot Cue 1 into a loop: %+v", id, p, deck.Loops[0])
		}
		if strings.Contains(p, "Re:Zero") && !strings.HasSuffix(p, ".wav") {
			t.Fatalf("unexpected colon track path: %q", p)
		}
		builtCount++
	}
	if builtCount != 3 {
		t.Fatalf("builtCount=%d, want 3", builtCount)
	}

	// Verify OnDemand nextRoomFor succeeds with 20 MiB free (USB stick carrying a 1.5 GB firmware .img),
	// whereas 1 MiB still safely returns errNoNext.
	origFree := stickFree
	defer func() { stickFree = origFree }()
	dbDirPath := filepath.Join(mount, "Engine Library", "Database2")
	stickFree = func(string) (int64, bool) { return 20 << 20, true }
	if err := nextRoomFor(dbDirPath, uuid, true); err != nil {
		t.Fatalf("nextRoomFor(20 MiB, onDemand=true) = %v, want nil", err)
	}
	stickFree = func(string) (int64, bool) { return 1 << 20, true }
	if err := nextRoomFor(dbDirPath, uuid, true); !errors.Is(err, errNoNext) {
		t.Fatalf("nextRoomFor(1 MiB, onDemand=true) = %v, want errNoNext", err)
	}
}
