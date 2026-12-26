package deemixd

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/Cd1s/EngineX-OS/internal/deezer"
)

// #475: a song does not sign in to Deezer again while the last sign-in is good; one that Deezer has ended is replaced at once, and a bad line is no
// reason to sign in.
func TestDeezerSignInIsKept(t *testing.T) {
	logins, downloads := 0, 0
	var answers []error
	d := &deezerSessions{
		login: func(context.Context, string) (*deezer.Session, error) { logins++; return &deezer.Session{}, nil },
		download: func(*deezer.Session, context.Context, string, string, deezer.DownloadOptions) (string, error) {
			downloads++
			if len(answers) == 0 {
				return "flac", nil
			}
			err := answers[0]
			answers = answers[1:]
			return "", err
		},
	}
	load := func(arl string) error {
		_, err := d.track(t.Context(), arl, "1", "", deezer.DownloadOptions{})
		return err
	}
	for range 3 {
		if err := load("a"); err != nil {
			t.Fatal(err)
		}
	}
	if logins != 1 || downloads != 3 {
		t.Fatalf("%d sign-ins for three songs", logins)
	}
	answers = []error{&url.Error{Op: "Get", Err: errors.New("no line")}}
	if load("a") == nil || logins != 1 || load("a") != nil || logins != 1 {
		t.Fatalf("a bad line: %d sign-ins", logins)
	}
	answers = []error{deezer.TransferError{}}
	if load("a") == nil || logins != 1 {
		t.Fatalf("a song that did not come through: %d sign-ins", logins)
	}
	answers = []error{errors.New("VALID_TOKEN_REQUIRED")}
	if err := load("a"); err != nil || logins != 2 {
		t.Fatalf("a session Deezer ended: %v, %d sign-ins", err, logins)
	}
	if err := load("b"); err != nil || logins != 3 {
		t.Fatalf("another account: %v, %d sign-ins", err, logins)
	}
	d.drop(nil)
	answers = []error{errors.New("no rights"), nil}
	if load("b") == nil || logins != 4 {
		t.Fatalf("a fresh session's refusal is the answer: %d sign-ins", logins)
	}
}
