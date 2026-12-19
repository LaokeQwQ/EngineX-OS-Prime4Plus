package webui

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestLibraryAnalysisRecordErrorItemsKeepPathAndMessage(t *testing.T) {
	s := New(Config{AccessToken: "test", UIDir: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()

	j, queued, ok := s.libraryAnalysis.create("/music")
	if !ok {
		t.Fatalf("create job failed: %+v", queued)
	}
	s.recordLibraryAnalysisError(j, "/music/a.wav", errors.New("stat /music/a.wav: no such file or directory"))
	s.recordLibraryAnalysisError(j, "/music/b.wav", errors.New("something odd happened"))

	st, ok := s.libraryAnalysis.get(queued.ID)
	if !ok {
		t.Fatal("job not found")
	}
	wantErrors := []string{
		"/music/a.wav: stat /music/a.wav: no such file or directory",
		"/music/b.wav: something odd happened",
	}
	if !reflect.DeepEqual(st.Errors, wantErrors) {
		t.Fatalf("Errors = %v, want %v", st.Errors, wantErrors)
	}
	wantItems := []libraryAnalyzeError{
		{Path: "/music/a.wav", Message: "stat /music/a.wav: no such file or directory"},
		{Path: "/music/b.wav", Message: "something odd happened"},
	}
	if !reflect.DeepEqual(st.ErrorItems, wantItems) {
		t.Fatalf("ErrorItems = %+v, want %+v", st.ErrorItems, wantItems)
	}

	encoded, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"errorItems":[{"path":"/music/a.wav","message":"stat /music/a.wav: no such file or directory"}`,
		`{"path":"/music/b.wav","message":"something odd happened"}`,
	} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("status JSON %s does not contain %s", encoded, want)
		}
	}
}
