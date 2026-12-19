package enginedb

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/testfixture"
	"github.com/Cd1s/EngineX-OS/internal/testlibrary"
)

func TestFixMP3GridsWritesStampWhenZeroCandidatesPrimeParity(t *testing.T) {
	dbPath, root, db := testlibrary.Create(t)
	wavRel := "../Music/song.wav"
	testfixture.Write(t, root, "Music/song.wav", testfixture.WAV(false))
	if _, err := db.Exec(`INSERT INTO Track(id,path,filename,fileBytes,isAnalyzed) VALUES(1,?,?,100,1)`, wavRel, "song.wav"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	rep1, err := FixMP3Grids(context.Background(), root, MP3GridOptions{})
	if err != nil {
		t.Fatalf("FixMP3Grids pass 1: %v", err)
	}
	if rep1.Candidates != 0 || rep1.Bypassed {
		t.Fatalf("pass 1 = %+v, want Candidates=0 Bypassed=false", rep1)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dbPath), MP3GridStampFile)); err != nil {
		t.Fatalf("expected stamp file after 0-candidate scan: %v", err)
	}
	rep2, err := FixMP3Grids(context.Background(), root, MP3GridOptions{})
	if err != nil || !rep2.Bypassed {
		t.Fatalf("pass 2 = (%+v, %v), want Bypassed=true", rep2, err)
	}
}
