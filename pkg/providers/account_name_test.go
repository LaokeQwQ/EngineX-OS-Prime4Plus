package providers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What the lists on disk are filed under: the same for an account after a restart and
// after its login was renewed, another one for another login, and no secret in it.
func TestCacheNamespaceNamesTheAccount(t *testing.T) {
	l, srv := newRotatingLogin(t)
	close(l.answer)
	path := filepath.Join(t.TempDir(), "beatport.json")
	b := &Beatport{BaseURL: srv.URL, Path: path}
	if b.CacheNamespace() != "" {
		t.Error("a name without a login")
	}
	if err := b.SetToken(BeatportToken{Access: "access-0", Refresh: "refresh-0", Expiry: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	first := b.CacheNamespace()
	if got, err := b.access(t.Context(), ""); err != nil || got != "access-1" {
		t.Fatal(got, err)
	}
	if again := (&Beatport{Path: path}).CacheNamespace(); first == "" || b.CacheNamespace() != first || again != first {
		t.Errorf("one login has the names %q, renewed %q, after a restart %q", first, b.CacheNamespace(), again)
	}
	if err := b.SetToken(BeatportToken{Access: "other"}); err != nil || b.CacheNamespace() == first {
		t.Error("another login has the name of the one before", err)
	}
	if err := os.WriteFile(path, []byte(`{"access_token":"x","refresh_token":"y"}`), 0o600); err != nil { // saved by an earlier version
		t.Fatal(err)
	}
	old, next := (&Beatport{Path: path}).CacheNamespace(), &Beatport{Path: path}
	if tok := next.Token(); old == "" || next.CacheNamespace() != old || tok.Access != "x" || tok.Refresh != "y" {
		t.Errorf("a login of an earlier version is %q, at the next start %q, with %+v", old, next.CacheNamespace(), tok)
	}
	for _, c := range []struct {
		a, same, other, none interface{ CacheNamespace() string }
	}{
		{&SoundCloud{UserID: 7}, &SoundCloud{UserID: 7, Username: "dj"}, &SoundCloud{UserID: 8}, &SoundCloud{ClientID: "app"}},
		{&SoundCloud{UserID: 7, Token: "secret-1"}, &SoundCloud{Token: "secret-1"}, &SoundCloud{UserID: 7}, &SoundCloud{}},
		{&SoundCloud{Token: "secret-1"}, &SoundCloud{Token: "secret-1"}, &SoundCloud{Token: "secret-2"}, &SoundCloud{}},
		{&Netease{UserID: 7, Cookie: "secret-1"}, &Netease{UserID: 7, Cookie: "secret-2"}, &Netease{UserID: 8, Cookie: "secret-3"}, &Netease{UserID: 7}},
		{&AppleMusic{owner: AppleMusicOwner{UserToken: "secret-1"}}, &AppleMusic{owner: AppleMusicOwner{UserToken: "secret-1"}}, &AppleMusic{owner: AppleMusicOwner{UserToken: "secret-1", Links: []string{"l"}}}, &AppleMusic{}},
	} {
		n := c.a.CacheNamespace()
		if n == "" || n != c.same.CacheNamespace() || n == c.other.CacheNamespace() || c.none.CacheNamespace() != "" || strings.Contains(n, "secret") {
			t.Errorf("%T: %q, the same account %q, another %q, none %q", c.a, n, c.same.CacheNamespace(), c.other.CacheNamespace(), c.none.CacheNamespace())
		}
	}
}

// A guest gives the profile of the DJ who is signed in; the DJ signs in beside the profile
// of somebody else; he signs out and in as another account. Nobody may get lists that were
// saved for another login, its private ones above all.
func TestSoundCloudListsAreNamedAfterTheLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soundcloud.json")
	auth := &SoundCloudAuth{Path: path}
	name := func(a *SoundCloudAuth, id int64) string {
		return (&SoundCloud{ClientID: "app", Secret: "s", Auth: a, UserID: id}).CacheNamespace()
	}
	public := name(auth, 7)
	if public == "" || public == name(auth, 8) {
		t.Fatalf("the public profiles are %q and %q", public, name(auth, 8))
	}
	if err := auth.SetUser("secret-1", "secret-2", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	mine := name(auth, 7)
	if mine == "" || mine == public || strings.Contains(mine, "secret") {
		t.Errorf("signed in: %q, the same profile without a login: %q", mine, public)
	}
	if web := (&SoundCloud{Auth: auth, UserID: 7}).CacheNamespace(); web != public {
		t.Errorf("without the app's keys the lists are those of the public profile, named %q", web)
	}
	if got := name(auth, 9); got != mine {
		t.Errorf("the login beside another profile is %q, want %q", got, mine)
	}
	if got := name(&SoundCloudAuth{Path: path}, 7); got != mine {
		t.Errorf("after a restart %q, want %q", got, mine)
	}
	if err := auth.SetUser("", "", time.Time{}); err != nil || name(auth, 7) != public {
		t.Errorf("signed out: %q, %v", name(auth, 7), err)
	}
	if err := auth.SetUser("secret-3", "secret-4", time.Now().Add(time.Hour)); err != nil || name(auth, 7) == mine {
		t.Error("the next login has the name of the one before", err)
	}
	if err := os.WriteFile(path, []byte(`{"client_id":"app","access_token":"a","user_access_token":"x","user_refresh_token":"y"}`), 0o600); err != nil { // saved by an earlier version
		t.Fatal(err)
	}
	old := name(&SoundCloudAuth{Path: path}, 7)
	if old == "" || old == public || name(&SoundCloudAuth{Path: path}, 7) != old {
		t.Errorf("a login of an earlier version is %q, at the next start %q", old, name(&SoundCloudAuth{Path: path}, 7))
	}
}
