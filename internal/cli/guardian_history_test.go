package cli

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No mount repair sees the internal library, and a DJ who plays streamed songs without a drive has the history there. A song whose analysis came after
// it had been played has it in that history at the next start, by the call of the start script.
func TestGuardianGivesTheInternalHistoryItsAnalysis(t *testing.T) {
	q := newQueue505(t, t.TempDir(), 3, 0)
	schema, err := os.ReadFile("../../docs/re-report/ENGINE-5.0.4-hm.db-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	history, err := sql.Open("sqlite", filepath.Join(filepath.Dir(q.db), "hm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	history.SetMaxOpenConns(1)
	for _, s := range []string{
		strings.ReplaceAll(string(schema), "CREATE TABLE sqlite_sequence(name,seq);", ""),
		`INSERT INTO Information(id,uuid,schemaVersionMajor,schemaVersionMinor,schemaVersionPatch) VALUES(1,'internal-history',3,0,2)`,
		`ATTACH '` + q.db + `' AS library`,
		`INSERT INTO main.Track(id,path,isAnalyzed,key,originTrackId,originDatabaseUuid) SELECT 7,path,0,-1,originTrackId,originDatabaseUuid FROM library.Track WHERE id=2`,
		`DETACH library`,
	} {
		if _, err := history.Exec(s); err != nil {
			t.Fatal(s[:min(len(s), 60)], err)
		}
	}
	start := func() string {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := Guardian([]string{"--heal-mount", q.mount, "--normalize-reserve", "--fix-mp3-grids", "--timeout", "10s", "--ui-dir", t.TempDir()}, &out, &errOut); code != 0 {
			t.Fatalf("guardian exited %d: %s", code, &errOut)
		}
		return errOut.String()
	}
	if said := start(); !strings.Contains(said, "history: analysis given to songs=1") {
		t.Fatalf("said %q", said)
	}
	var analysed, key int
	var bpm float64
	if err := history.QueryRow(`SELECT isAnalyzed,bpmAnalyzed,key FROM Track WHERE id=7`).Scan(&analysed, &bpm, &key); err != nil || analysed != 1 || bpm != 124.9 || key != 3 {
		t.Fatalf("analysed %d, BPM %v, key %d, %v", analysed, bpm, key, err)
	}
	if said := start(); strings.Contains(said, "history") {
		t.Fatalf("the next start: %q", said)
	}
}
