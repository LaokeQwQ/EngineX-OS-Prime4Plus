package analyzer

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testaudio"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func uncompress(t *testing.T, b []byte) []byte {
	t.Helper()
	if len(b) < 4 {
		t.Fatal("missing qCompress header")
	}
	r, err := zlib.NewReader(bytes.NewReader(b[4:]))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	v, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != int(binary.BigEndian.Uint32(b)) {
		t.Fatal("qCompress length mismatch")
	}
	return v
}
func TestEngine504AtomicImport(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	library, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	song := testaudio.Song(8)
	a, err := DecodeWAV(bytes.NewReader(testaudio.WAV(song)))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Analyze(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "first.wav")
	os.WriteFile(file, testaudio.WAV(song), 0600)
	input := Import{Path: file, Title: "First", Artist: "Artist", Comment: "[FLAC]", Playlist: "[Guest / 临时加歌]", Result: res}
	ctx := context.Background()
	id, err := library.Import(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var storedPath string
	if err = db.QueryRow("SELECT path FROM Track WHERE id=?", id).Scan(&storedPath); err != nil {
		t.Fatal(err)
	}
	if storedPath != "../first.wav" || filepath.Clean(filepath.Join(root, "Engine Library", filepath.FromSlash(storedPath))) != file {
		t.Fatal("track path is not relative to Engine Library", storedPath)
	}
	// #34: Engine stores kbit/s; the 16-bit mono test WAV is about Rate*16/1000.
	var bitrate int
	db.QueryRow("SELECT bitrate FROM Track WHERE id=?", id).Scan(&bitrate)
	if want := int(testaudio.Rate * 16 / 1000); bitrate < want*9/10 || bitrate > want*11/10 {
		t.Fatalf("bitrate %d, want about %d kbit/s", bitrate, want)
	}
	var track, overview, beats, cues []byte
	if err = db.QueryRow("SELECT trackData,overviewWaveFormData,beatData,quickCues FROM PerformanceData WHERE trackId=?", id).Scan(&track, &overview, &beats, &cues); err != nil {
		t.Fatal(err)
	}
	if len(cues) != 0 {
		t.Fatal("automatic Hot Cues")
	}
	tr := uncompress(t, track)
	ov := uncompress(t, overview)
	bt := uncompress(t, beats)
	if len(tr) != 68 || len(ov) != 3099 || len(bt) != 130 {
		t.Fatalf("blob lengths %d %d %d", len(tr), len(ov), len(bt))
	}
	if binary.BigEndian.Uint64(tr[8:16]) != uint64(len(song)) || math.Float64frombits(binary.BigEndian.Uint64(tr[:8])) != testaudio.Rate {
		t.Fatal("track units")
	}
	if binary.BigEndian.Uint64(ov[:8]) != 1024 || binary.BigEndian.Uint64(bt[17:25]) != 2 {
		t.Fatal("wrong byte order/count")
	}
	if math.Float64frombits(binary.LittleEndian.Uint64(bt[25:33])) != res.Beatgrid[0].SampleOffset {
		t.Fatal("beat marker order")
	}
	// Reimport must retain existing DJ cues and loops and avoid duplicate rows.
	if _, err = db.Exec("UPDATE PerformanceData SET quickCues=?,loops=? WHERE trackId=?", []byte("DJ cue"), []byte("DJ loop"), id); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE Track SET isBeatGridLocked=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	res.Beatgrid[0].SampleOffset += 1000
	again, err := library.Import(ctx, input)
	if err != nil || again != id {
		t.Fatalf("reimport %d %v", again, err)
	}
	var count int
	db.QueryRow("SELECT count(*) FROM PlaylistEntity").Scan(&count)
	if count != 1 {
		t.Fatalf("memberships=%d", count)
	}
	db.QueryRow("SELECT quickCues FROM PerformanceData WHERE trackId=?", id).Scan(&cues)
	if string(cues) != "DJ cue" {
		t.Fatal("existing cue overwritten")
	}
	var kept []byte
	db.QueryRow("SELECT beatData FROM PerformanceData WHERE trackId=?", id).Scan(&kept)
	if !bytes.Equal(kept, beats) {
		t.Fatal("locked beatgrid overwritten")
	}
	// #34: some databases end a list with NULL instead of 0.
	if _, err = db.Exec("UPDATE PlaylistEntity SET nextEntityId=NULL"); err != nil {
		t.Fatal(err)
	}
	file2 := filepath.Join(root, "second.wav")
	os.WriteFile(file2, testaudio.WAV(song), 0600)
	input.Path = file2
	input.Title = "Second"
	_, err = library.Import(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	var tail, head int
	db.QueryRow("SELECT count(*) FROM PlaylistEntity WHERE coalesce(nextEntityId,0)=0").Scan(&tail)
	db.QueryRow("SELECT count(*) FROM PlaylistEntity p WHERE NOT EXISTS(SELECT 1 FROM PlaylistEntity q WHERE q.nextEntityId=p.id)").Scan(&head)
	if tail != 1 || head != 1 {
		t.Fatalf("broken membership chain head=%d tail=%d", head, tail)
	}
	// A late failing playlist trigger must roll back Track and PerformanceData.
	if _, err = db.Exec("CREATE TRIGGER reject_import BEFORE INSERT ON PlaylistEntity BEGIN SELECT RAISE(ABORT,'fixture rejection'); END"); err != nil {
		t.Fatal(err)
	}
	input.Path = filepath.Join(root, "rollback.wav")
	os.WriteFile(input.Path, testaudio.WAV(song), 0600)
	if _, err = library.Import(ctx, input); err == nil {
		t.Fatal("expected transaction failure")
	}
	db.QueryRow("SELECT count(*) FROM Track").Scan(&count)
	if count != 2 {
		t.Fatalf("partial import persisted: %d tracks", count)
	}
	var integrity string
	if err = db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity=%s %v", integrity, err)
	}
	outside := filepath.Join(t.TempDir(), "outside.wav")
	os.WriteFile(outside, testaudio.WAV(song), 0600)
	input.Path = outside
	if _, err = library.Import(ctx, input); err == nil {
		t.Fatal("off-volume path accepted")
	}
}

func TestPerformanceBlobsWritesNonZeroBandPeaksAndTrailer(t *testing.T) {
	song := testaudio.Song(6)
	a, err := DecodeWAV(bytes.NewReader(testaudio.WAV(song)))
	if err != nil {
		t.Fatal(err)
	}
	res, err := Analyze(a, Options{})
	if err != nil {
		t.Fatal(err)
	}
	track, overview, _, err := PerformanceBlobs(res)
	if err != nil {
		t.Fatal(err)
	}
	tr := uncompress(t, track)
	ov := uncompress(t, overview)
	if len(tr) != 68 || len(ov) != 3099 {
		t.Fatalf("unexpected blob sizes: tr=%d ov=%d", len(tr), len(ov))
	}
	if bytes.Equal(tr[20:44], make([]byte, 24)) {
		t.Fatal("trackData low/mid/high peaks are all zero")
	}
	if !bytes.Equal(tr[44:68], make([]byte, 24)) {
		t.Fatal("trackData stem peaks must be zero before stems render")
	}
	if bytes.Equal(ov[len(ov)-3:], []byte{0, 0, 0}) {
		t.Fatal("overviewWaveFormData 3-byte band-max trailer is all zero")
	}

	// A quiet 80 Hz sine wave stretches Overview.LowValue to 255, but trackData must carry
	// the actual measured band peaks (near the sine's RMS 0.25 low, near-zero mid/high) rather than stretched
	// overview estimates. Engine's band peak is the largest band RMS over ~14.5 ms (overview_model.go), so
	// a 0.35 sine measures 0.25, not its 0.35 sample peak. Engine's 150 Hz 2nd-order split lets an 80 Hz tone
	// leak ~0.07 into mid (-11 dB), where the old 200 Hz 4th-order split leaked less than 0.05.
	bassSamples := make([]float32, 6*testaudio.Rate)
	for i := range bassSamples {
		bassSamples[i] = float32(0.35 * math.Sin(2*math.Pi*80*float64(i)/testaudio.Rate))
	}
	bassRes, err := Analyze(&Audio{SampleRate: testaudio.Rate, Channels: 1, Samples: bassSamples}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	bassTrack, _, _, err := PerformanceBlobs(bassRes)
	if err != nil {
		t.Fatal(err)
	}
	btRaw := uncompress(t, bassTrack)
	lowPeak := math.Float64frombits(binary.BigEndian.Uint64(btRaw[20:28]))
	midPeak := math.Float64frombits(binary.BigEndian.Uint64(btRaw[28:36]))
	highPeak := math.Float64frombits(binary.BigEndian.Uint64(btRaw[36:44]))
	if lowPeak < 0.20 || lowPeak > 0.42 || midPeak > 0.10 || highPeak > 0.01 {
		t.Fatalf("trackData band peaks derived from stretched overview instead of measured peaks: low=%.4f mid=%.4f high=%.4f", lowPeak, midPeak, highPeak)
	}

	// Analysing the same full-band song at volumes 1.0, 0.25, and 0.05 must produce three distinct decreasing peak triples.
	var triples [3][3]float64
	for vi, vol := range []float32{1.0, 0.25, 0.05} {
		scaled := make([]float32, len(a.Samples))
		for i, s := range a.Samples {
			scaled[i] = s * vol
		}
		vr, err := Analyze(&Audio{SampleRate: testaudio.Rate, Channels: 1, Samples: scaled}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		vt, _, _, err := PerformanceBlobs(vr)
		if err != nil {
			t.Fatal(err)
		}
		vRaw := uncompress(t, vt)
		if len(vRaw) != 68 {
			t.Fatalf("vol %v trackData len=%d, want 68", vol, len(vRaw))
		}
		for c := 0; c < 3; c++ {
			triples[vi][c] = math.Float64frombits(binary.BigEndian.Uint64(vRaw[20+8*c:]))
		}
	}
	for c := 0; c < 3; c++ {
		if !(triples[0][c] > triples[1][c] && triples[1][c] > triples[2][c] && triples[2][c] > 0) {
			t.Fatalf("band %d peaks did not follow audio volume (1.0 / 0.25 / 0.05): %v", c, [3]float64{triples[0][c], triples[1][c], triples[2][c]})
		}
	}
}
func TestLibraryRejectsUnknownSchemaAndOffVolume(t *testing.T) {
	p, _, db := testlibrary.Create(t)
	db.Exec("UPDATE Information SET schemaVersionPatch=99")
	if l, err := OpenLibrary(p); err == nil {
		l.Close()
		t.Fatal("unknown schema accepted")
	}
}

func TestCommitExistingRepreparesAfterAnalyzedTOCTOUAndPreservesZeroKey(t *testing.T) {
	mdb, root, db := testlibrary.Create(t)
	lib, err := OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	path := filepath.Join(root, "toctou.wav")
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	audio, err := DecodeFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Analyze(audio, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Import(context.Background(), Import{Path: path, Playlist: "Analysis", Result: result}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := db.QueryRow(`SELECT id FROM Track WHERE path='../toctou.wav'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	prepared, err := lib.PrepareExisting(context.Background(), path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if prepared.result != nil {
		t.Fatal("already analyzed track unexpectedly decoded during preparation")
	}
	if _, err := db.Exec(`UPDATE Track SET isAnalyzed=0,key=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE PerformanceData SET thirdPartySourceId=7 WHERE trackId=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := lib.CommitExisting(context.Background(), prepared, Options{}); !errors.Is(err, ErrAnalysisNotPrepared) {
		t.Fatalf("TOCTOU commit error=%v, want ErrAnalysisNotPrepared", err)
	}
	force := Options{Force: true}
	prepared, err = lib.PrepareExisting(context.Background(), path, force)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := lib.CommitExisting(context.Background(), prepared, Options{}); err != nil {
		t.Fatal(err)
	}
	var key sql.NullInt64
	if err := db.QueryRow(`SELECT key FROM Track WHERE id=?`, id).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if !key.Valid || key.Int64 != 0 {
		t.Fatalf("key=%+v, want valid zero", key)
	}
	var thirdParty sql.NullInt64
	if err := db.QueryRow(`SELECT thirdPartySourceId FROM PerformanceData WHERE trackId=?`, id).Scan(&thirdParty); err != nil {
		t.Fatal(err)
	}
	if !thirdParty.Valid || thirdParty.Int64 != 7 {
		t.Fatalf("thirdPartySourceId=%+v, want preserved 7 on non-forced TOCTOU commit", thirdParty)
	}
	// Case-insensitive Engine Library guard (FAT/exFAT volumes).
	lowerLib := filepath.Join(root, "engine library", "bad.wav")
	if err := os.MkdirAll(filepath.Dir(lowerLib), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lowerLib, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lib.PrepareExisting(context.Background(), lowerLib, Options{}); err == nil || !strings.Contains(err.Error(), "Engine Library") {
		t.Fatalf("lowercase engine library path error=%v, want rejection", err)
	}
}

func TestCommitExistingInsertsUntrackedFolderFile(t *testing.T) {
	mdb, root, db := testlibrary.Create(t)
	lib, err := OpenLibrary(mdb)
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	path := filepath.Join(root, "NewCrate", "untracked.wav")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, testaudio.WAV(testaudio.Song(6)), 0o600); err != nil {
		t.Fatal(err)
	}
	analyzed, err := lib.ExistingTrackAnalyzed(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if analyzed {
		t.Fatal("untracked file reported as already analyzed")
	}
	id, res, err := lib.AnalyzeExisting(context.Background(), path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 || res == nil || res.BPM <= 0 {
		t.Fatalf("AnalyzeExisting id=%d res=%+v", id, res)
	}
	var title string
	var isAnalyzed int
	var trackData, overviewData, beatData []byte
	if err := db.QueryRow(`SELECT t.title,t.isAnalyzed,p.trackData,p.overviewWaveFormData,p.beatData FROM Track t JOIN PerformanceData p ON p.trackId=t.id WHERE t.id=?`, id).Scan(&title, &isAnalyzed, &trackData, &overviewData, &beatData); err != nil {
		t.Fatal(err)
	}
	if title != "untracked" || isAnalyzed != 1 || len(trackData) == 0 || len(overviewData) == 0 || len(beatData) == 0 {
		t.Fatalf("inserted row incomplete: title=%q isAnalyzed=%d lens=%d/%d/%d", title, isAnalyzed, len(trackData), len(overviewData), len(beatData))
	}
}

func TestLibraryResolvesDatabaseSymlinkBeforeVolumeRoot(t *testing.T) {
	p, root, _ := testlibrary.Create(t)
	link := filepath.Join(t.TempDir(), "alias.db")
	if err := os.Symlink(p, link); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLibrary(link)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if l.root != root {
		t.Fatalf("root=%s want=%s", l.root, root)
	}
	// A real database in a non-Engine directory must not imply root=/.
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	wrong := filepath.Join(t.TempDir(), "m.db")
	os.WriteFile(wrong, b, 0600)
	if l, err := OpenLibrary(wrong); err == nil {
		l.Close()
		t.Fatal("non-Engine path accepted")
	}
}

func TestUnanalyzedLockedTrackGetsWaveformsAndMetadata(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	file := filepath.Join(root, "old.wav")
	song := testaudio.Song(4)
	os.WriteFile(file, testaudio.WAV(song), 0600)
	_, err := db.Exec("INSERT INTO Track(path,title,isAnalyzed,isBeatGridLocked,bpm,bpmAnalyzed) VALUES('../old.wav','Old title',0,1,121,121)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE PerformanceData SET beatData=?,quickCues=?", []byte("locked grid"), []byte("DJ cues")); err != nil {
		t.Fatal(err)
	}
	audio, err := DecodeWAV(bytes.NewReader(testaudio.WAV(song)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Analyze(audio, Options{})
	if err != nil {
		t.Fatal(err)
	}
	l, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err = l.Import(context.Background(), Import{Path: file, Title: "Fresh title", Artist: "Artist", Comment: "[FLAC]", Format: "wav", Playlist: "Stream", Result: r}); err != nil {
		t.Fatal(err)
	}
	var title, format string
	var analyzed, bpm int
	var size int64
	var track, wave, beat, cue []byte
	err = db.QueryRow("SELECT title,fileType,isAnalyzed,bpm,fileBytes,trackData,overviewWaveFormData,beatData,quickCues FROM Track JOIN PerformanceData ON trackId=Track.id").Scan(&title, &format, &analyzed, &bpm, &size, &track, &wave, &beat, &cue)
	if err != nil {
		t.Fatal(err)
	}
	if title != "Fresh title" || format != "wav" || analyzed != 1 || bpm != 121 || size == 0 || len(track) == 0 || len(wave) == 0 || string(beat) != "locked grid" || string(cue) != "DJ cues" {
		t.Fatalf("incomplete or destructive reimport: %s %s %d %d", title, format, analyzed, bpm)
	}
}

func TestLibraryImportRejectsInvalidAnalysisBounds(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	l, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	file := filepath.Join(root, "bounds.wav")
	if err := os.WriteFile(file, testaudio.WAV(testaudio.Song(4)), 0600); err != nil {
		t.Fatal(err)
	}
	base := Result{
		SampleRate: testaudio.Rate, TotalSamples: 4 * testaudio.Rate, Duration: 4, BPM: 120,
		OverviewSamplesPerEntry: 4.0 * testaudio.Rate / OverviewEntries,
		Overview:                make([]WavePoint, OverviewEntries),
		Beatgrid:                buildBeatgrid(120, .25, testaudio.Rate, 4*testaudio.Rate),
	}
	for _, tc := range []struct {
		name   string
		change func(*Result)
	}{
		{"rate_zero", func(r *Result) { r.SampleRate = 0 }},
		{"rate_low", func(r *Result) { r.SampleRate = 7999 }},
		{"rate_high", func(r *Result) { r.SampleRate = 384001 }},
		{"overview_zero", func(r *Result) { r.OverviewSamplesPerEntry = 0 }},
		{"overview_negative", func(r *Result) { r.OverviewSamplesPerEntry = -1 }},
		{"overview_nan", func(r *Result) { r.OverviewSamplesPerEntry = math.NaN() }},
		{"overview_positive_inf", func(r *Result) { r.OverviewSamplesPerEntry = math.Inf(1) }},
		{"overview_negative_inf", func(r *Result) { r.OverviewSamplesPerEntry = math.Inf(-1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.change(&r)
			id, err := l.Import(context.Background(), Import{Path: file, Playlist: "Bounds", Result: &r})
			if err == nil || err.Error() != "library: incomplete analysis" || id != 0 {
				t.Fatalf("invalid analysis was not rejected before import: id=%d err=%v", id, err)
			}
		})
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM Track").Scan(&count); err != nil || count != 0 {
		t.Fatalf("invalid analysis changed Track: count=%d err=%v", count, err)
	}
	// Both endpoints are valid and must survive serialization into Engine blobs.
	for _, sr := range []int{8000, 384000} {
		// A separate track is required: reimport preserves an existing analysis.
		rateFile := filepath.Join(root, fmt.Sprintf("%d.wav", sr))
		if err := os.WriteFile(rateFile, testaudio.WAV(testaudio.Song(4)), 0600); err != nil {
			t.Fatal(err)
		}
		r := base
		r.SampleRate = sr
		r.TotalSamples = int64(sr * 4)
		r.OverviewSamplesPerEntry = float64(r.TotalSamples) / OverviewEntries
		r.Beatgrid = buildBeatgrid(120, .25, sr, r.TotalSamples)
		id, err := l.Import(context.Background(), Import{Path: rateFile, Playlist: "Bounds", Result: &r})
		if err != nil {
			t.Fatalf("valid sample rate %d rejected: %v", sr, err)
		}
		var track, overview []byte
		if err := db.QueryRow("SELECT trackData,overviewWaveFormData FROM PerformanceData WHERE trackId=?", id).Scan(&track, &overview); err != nil {
			t.Fatal(err)
		}
		if got := math.Float64frombits(binary.BigEndian.Uint64(uncompress(t, track)[:8])); got != float64(sr) {
			t.Fatalf("serialized sample rate = %v, want %d", got, sr)
		}
		if got := math.Float64frombits(binary.BigEndian.Uint64(uncompress(t, overview)[16:24])); got != r.OverviewSamplesPerEntry {
			t.Fatalf("serialized overview scale = %v, want %v", got, r.OverviewSamplesPerEntry)
		}
	}
}

func TestOggDecodeAnalyzeAndLibraryImport(t *testing.T) {
	path, root, db := testlibrary.Create(t)
	library, err := OpenLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	defer library.Close()
	file := filepath.Join(root, "spotify-4uLU6hMCjMI75M1A2tKUQC.ogg")
	if err := os.WriteFile(file, oggStereo(t), 0600); err != nil {
		t.Fatal(err)
	}
	audio, result, err := AnalyzeFile(file, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if audio.Format != "ogg" || result.SampleRate != 16000 || result.TotalSamples != 128000 || result.Duration != 8 ||
		result.BPM <= 0 || result.Key.EngineID < 1 || result.Key.EngineID > 24 || len(result.Waveform) == 0 || len(result.Overview) != OverviewEntries {
		t.Fatalf("incomplete Ogg analysis: %+v", result)
	}
	for _, format := range []string{"ogg", ""} {
		// Test explicit format on insert and extension inference on reimport.
		id, err := library.Import(context.Background(), Import{Path: file, Title: "Ogg stereo", Playlist: "Ogg", Format: format, Result: result})
		if err != nil {
			t.Fatal(err)
		}
		var storedPath, storedType string
		var analyzed bool
		var bpm float64
		var key int
		if err := db.QueryRow("SELECT path,fileType,isAnalyzed,bpmAnalyzed,key FROM Track WHERE id=?", id).Scan(&storedPath, &storedType, &analyzed, &bpm, &key); err != nil {
			t.Fatal(err)
		}
		if storedType != "ogg" || storedPath != "../"+filepath.Base(file) || !analyzed || bpm != result.BPM || key != result.Key.EngineID {
			t.Fatalf("Ogg metadata: %q %q analyzed=%v bpm=%g key=%d", storedPath, storedType, analyzed, bpm, key)
		}
		var track, overview, beats []byte
		if err := db.QueryRow("SELECT trackData,overviewWaveFormData,beatData FROM PerformanceData WHERE trackId=?", id).Scan(&track, &overview, &beats); err != nil {
			t.Fatal(err)
		}
		tr := uncompress(t, track)
		if binary.BigEndian.Uint64(tr[8:16]) != 128000 || len(uncompress(t, overview)) != 3099 || len(uncompress(t, beats)) < 25 {
			t.Fatal("missing or incorrect Ogg performance data")
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM PlaylistEntity").Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate membership: %d %v", count, err)
	}
	var integrity string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity: %q %v", integrity, err)
	}
}

// Engine keeps trackData's band peaks as 32-bit floats and rounds what it is handed to one, so a result the deck takes
// over is stored as the rounded bytes. The service sends the rounded value itself, which keeps the stored trackData
// equal to the delivered one byte for byte (the first-load proof's trackData check).
func TestPerformanceBlobsRawBandPeaksAreFloat32Exact(t *testing.T) {
	// Peaks a model computes in float64 are not float32 values: these three are not representable.
	res := &Result{SampleRate: 44100, TotalSamples: 7938000, BandPeaks: [3]float64{0.42614254, 0.25991391, 0.3190011}}
	for _, pk := range res.BandPeaks {
		if pk == float64(float32(pk)) {
			t.Fatalf("test input %v is already a float32 value", pk)
		}
	}
	track, _, _ := PerformanceBlobsRaw(res)
	if len(track) != 68 {
		t.Fatalf("trackData is %d bytes, want 68", len(track))
	}
	for b := 0; b < 3; b++ {
		got := math.Float64frombits(binary.BigEndian.Uint64(track[20+8*b:]))
		want := float64(float32(res.BandPeaks[b]))
		if got != want {
			t.Errorf("band %d peak %v, want the float32 value %v", b, got, want)
		}
		if got != float64(float32(got)) {
			t.Errorf("band %d peak %v is not representable as a float32", b, got)
		}
	}
	// The compressed blobs the library import writes carry the same bytes.
	compressed, _, _, err := PerformanceBlobs(res)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(uncompress(t, compressed), track) {
		t.Error("PerformanceBlobs and PerformanceBlobsRaw disagree on trackData")
	}
}

// A silent track measures all-zero band peaks, which Engine ignores, so trackData gets fallback peaks instead: the
// defaults, or the overview's band maxima scaled. Those are rounded to float32 like measured peaks, so a silent
// track's stored trackData is also the very bytes the service sent.
func TestPerformanceBlobsRawFallbackPeaksAreFloat32Exact(t *testing.T) {
	loud := make([]WavePoint, OverviewEntries)
	for i := range loud {
		loud[i] = WavePoint{LowValue: uint8(i % 101), MidValue: uint8(i % 67), HighValue: uint8(i % 29)}
	}
	for _, tc := range []struct {
		name     string
		overview []WavePoint
	}{
		{"silent overview, default peaks", make([]WavePoint, OverviewEntries)},
		{"zero measured peaks, overview maxima", loud},
	} {
		res := &Result{SampleRate: 44100, TotalSamples: 441000, Overview: tc.overview, OverviewSamplesPerEntry: 441000.0 / OverviewEntries}
		track, _, _ := PerformanceBlobsRaw(res)
		if len(track) != 68 {
			t.Fatalf("%s: trackData is %d bytes, want 68", tc.name, len(track))
		}
		for b := 0; b < 3; b++ {
			got := math.Float64frombits(binary.BigEndian.Uint64(track[20+8*b:]))
			if got <= 0 {
				t.Fatalf("%s: band %d has no fallback peak (%v)", tc.name, b, got)
			}
			if got != float64(float32(got)) {
				t.Errorf("%s: band %d fallback peak %v is not a float32 value (Engine stores %v)", tc.name, b, got, float64(float32(got)))
			}
		}
	}
}
