package deemixclient

import (
	"errors"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

func TestNearbyMustNotUndoRecordingIdentityChecks(t *testing.T) {
	source := providers.Track{Provider: "spotify", ID: "request", Artist: "Band", Title: "Song", DurationMS: 300000, ISRC: "US-AA1-23-45678"}
	for _, tc := range []struct{ name, request, found, code string }{
		{"studio-to-live", "Song", "Song (Live)", ""},
		{"live-to-studio", "Song [Live]", "Song", ""},
		{"conflicting-isrc", "Song", "Song", "USAA12345679"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := source
			want.Title = tc.request
			wrong := providers.Track{Provider: "applemusic", ID: "1", Artist: "Band", Title: tc.found, DurationMS: 300000, ISRC: tc.code}
			if got, err := MatchNearby(want, []providers.Track{wrong}, 5000); !errors.Is(err, ErrNoMatch) {
				t.Errorf("selected incompatible recording: %q (%s), err=%v", got.Title, got.ISRC, err)
			}
			// A compatible result still wins even if the other one's duration is exact.
			right := wrong
			right.ID, right.Title, right.ISRC, right.DurationMS = "2", tc.request, "usaa12345678", 300250
			if got, err := MatchNearby(want, []providers.Track{wrong, right}, 5000); err != nil || got.ID != right.ID {
				t.Fatalf("selected ID %q, want %q, err=%v", got.ID, right.ID, err)
			}
			right.Title, right.ISRC = tc.request+" (Original Mix)", ""
			if got, err := MatchNearby(want, []providers.Track{right}, 5000); err != nil || got.ID != right.ID {
				t.Fatalf("compatible unlabelled ISRC fallback: id=%q err=%v", got.ID, err)
			}
		})
	}
}
