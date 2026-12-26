package deemixclient

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
)

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) {
	return 0, &fs.PathError{Op: "write", Path: "/x", Err: syscall.ENOSPC}
}

// A full disk is not a lost line: the song is not asked for again.
func TestAFullDiskIsNotALostLine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write(make([]byte, 64<<10))
	}))
	defer srv.Close()
	c := &Client{}
	for name, fetch := range map[string]func() error{
		"whole": func() error { return c.fetchWhole(t.Context(), fullDisk{}, srv.URL) },
		"split": func() error { return c.fetchSplit(t.Context(), fullDisk{}, srv.URL) },
	} {
		err := fetch()
		var cut lineCut
		if err == nil || errors.As(err, &cut) {
			t.Errorf("%s: %v (cut %q)", name, err, cut)
		}
	}
}
