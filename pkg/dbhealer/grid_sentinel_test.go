package dbhealer

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func TestParseBeatsToleratesEngine530TrailingNaNSentinel(t *testing.T) {
	var raw bytes.Buffer
	putBE := func(v any) { _ = binary.Write(&raw, binary.BigEndian, v) }
	putLE := func(v any) { _ = binary.Write(&raw, binary.LittleEndian, v) }
	putBE(float64(44100))
	putBE(float64(441000))
	raw.WriteByte(1)
	for g := 0; g < 2; g++ {
		putBE(uint64(3))
		// Marker 0: beat 0, numBeats = 4
		putLE(float64(0))
		putLE(int64(0))
		putLE(uint32(4))
		putLE(uint32(0))
		// Marker 1: beat 4, numBeats = 0 (terminator)
		putLE(float64(88200))
		putLE(int64(4))
		putLE(uint32(0))
		putLE(uint32(0))
		// Marker 2: Engine 5.3.0 trailing NaN sentinel after numBeats==0
		putLE(math.NaN())
		putLE(int64(5))
		putLE(uint32(0))
		putLE(uint32(0))
	}
	raw.WriteByte(0)
	beatBlob := EncodeQCompress(raw.Bytes())

	grid, err := parseBeats(beatBlob)
	if err != nil {
		t.Fatalf("parseBeats rejected Engine 5.3.0 trailing NaN sentinel: %v", err)
	}
	if len(grid.markers) != 2 {
		t.Fatalf("expected 2 valid markers before sentinel, got %d", len(grid.markers))
	}

	// Verify healPerformance does NOT queue a valid Engine 5.3.0 trailing-NaN beatgrid for reanalysis.
	_, _, db := testlibrary.Create(t)
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,isAnalyzed,isAvailable) VALUES(1,'../Music/ok.mp3','ok.mp3',1,1)`); err != nil {
		t.Fatal(err)
	}
	ovBlob := placeholder(441000)
	tdRaw := make([]byte, 44)
	binary.BigEndian.PutUint64(tdRaw[0:8], math.Float64bits(44100))
	binary.BigEndian.PutUint64(tdRaw[8:16], 441000)
	tdBlob := EncodeQCompress(tdRaw)
	if _, err := db.Exec(`UPDATE PerformanceData SET trackData=?, overviewWaveFormData=?, beatData=? WHERE trackId=1`, tdBlob, ovBlob, beatBlob); err != nil {
		t.Fatal(err)
	}
	var rep Report
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := healPerformance(context.Background(), tx, &rep); err != nil {
		tx.Rollback()
		t.Fatalf("healPerformance: %v", err)
	}
	var queued int
	if err := tx.QueryRow(`SELECT count(*) FROM GuardianReanalysis`).Scan(&queued); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	tx.Rollback()
	if queued != 0 {
		t.Fatalf("Engine 5.3.0 trailing NaN sentinel beatgrid was queued in GuardianReanalysis (%d rows)", queued)
	}
	// An unterminated grid is still invalid.
	binary.LittleEndian.PutUint32(raw.Bytes()[25+24+16:], 1)
	if _, err := parseBeats(EncodeQCompress(raw.Bytes())); err == nil {
		t.Fatal("accepted NaN before end of grid")
	}
}
