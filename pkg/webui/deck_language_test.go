package webui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// Every sentence of ours on the deck's screen is in the deck's language: the hint of a source that failed, and Beatport's
// notices. They were "English / 简体中文" on every deck, or English on a Spanish one.
func TestDeckNoticesFollowTheDecksLanguage(t *testing.T) {
	want := map[string][3]string{
		"en":      {"log in again (401)", "subscription required", "No Beatport playlists yet"},
		"es":      {"inicia sesión de nuevo (401)", "suscripción", "Todavía no tienes listas"},
		"zh-Hans": {"请重新登录 (401)", "订阅", "暂无个人歌单"},
		"zh-Hant": {"請重新登入 (401)", "訂閱", "暫無個人清單"},
	}
	for lang, w := range want {
		t.Run(lang, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "settings.conf"), []byte("lang="+lang+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			s := New(Config{UIDir: dir, StateDir: t.TempDir()}, nil)
			defer s.Close()
			_, hint := s.tidal.incompleteMessage("spotify", providers.StatusError(401))
			_, searchHint := s.tidal.failedMessage("spotify", providers.StatusError(401), true)
			empty, emptyHint := s.tidal.beatportEmptyNotice(context.Background(), nil)
			for _, c := range []struct{ got, want string }{
				{hint, w[0]}, {searchHint, w[0]}, {s.tidal.beatportSubscriptionMessage(), w[1]}, {empty, w[2]},
			} {
				if !strings.Contains(c.got, c.want) {
					t.Errorf("%q does not say %q", c.got, c.want)
				}
			}
			for _, got := range []string{hint, searchHint, s.tidal.beatportSubscriptionMessage(), empty, emptyHint} {
				chinese := strings.ContainsFunc(got, func(r rune) bool { return unicode.Is(unicode.Han, r) })
				if chinese != strings.HasPrefix(lang, "zh") {
					t.Errorf("a %s deck reads %q", lang, got)
				}
			}
		})
	}
}
