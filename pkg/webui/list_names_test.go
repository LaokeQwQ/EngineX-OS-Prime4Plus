package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// ownLists is an account whose service lists have the titles it gives them, or an
// earlier version gave them (they are still in the caches and the journal).
type ownLists struct {
	*browseTestProvider
	lists []providers.Playlist
	err   error
}

func (p ownLists) Playlists(context.Context) ([]providers.Playlist, error) {
	return append([]providers.Playlist(nil), p.lists...), p.err
}

func listServer(t *testing.T, provider, settings string, p ownLists) *Server {
	t.Helper()
	s := searchServer(t, provider)
	deckLanguage(t, s, provider, "en", settings)
	s.sessions["a"] = &Session{ID: "a", Provider: provider, Ready: true, p: p}
	return s
}

func deckLanguage(t *testing.T, s *Server, scope, lang, more string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.uiDir(), "settings.conf"), []byte("scope="+scope+"\nlang="+lang+"\n"+more), 0o600); err != nil {
		t.Fatal(err)
	}
}

type shownList struct{ UUID, Title string }

func shownLists(t *testing.T, s *Server, path string) []shownList {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", path, nil)
	r.RemoteAddr = "127.0.0.1:12345"
	s.tidal.ServeHTTP(w, r)
	var v struct{ Items []shownList }
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != 200 {
		t.Fatalf("%s: HTTP %d, %v", path, w.Code, err)
	}
	return v.Items
}

func joinTitles(lists []shownList) string {
	var out []string
	for _, l := range lists {
		out = append(out, l.Title)
	}
	return strings.Join(out, "|")
}

// The lists that are ours have a name in the deck's language, and in no other, at once
// when it is switched; and they stay the lists they were.
func TestOwnListNamesFollowTheLanguage(t *testing.T) {
	for _, c := range []struct {
		provider string
		lists    []providers.Playlist
		want     map[string]string
	}{
		{"soundcloud", []providers.Playlist{{ID: "likes", Title: "Liked Tracks & Sets"}, {ID: "5", Title: "Mine 专辑"}, {ID: "6", Title: "【收藏】Saved"}}, map[string]string{
			"en": "Liked Tracks & Sets|Mine 专辑|Liked: Saved", "zh-Hans": "我点赞的音乐|Mine 专辑|【收藏】Saved",
			"zh-Hant": "我按讚的音樂|Mine 专辑|【收藏】Saved", "es": "Pistas que me gustan|Mine 专辑|Me gusta: Saved"}},
		{"soundcloud", []providers.Playlist{{ID: "likes", Title: "Liked Tracks & Sets（我点赞的音乐）"}}, map[string]string{
			"en": "Liked Tracks & Sets", "zh-Hans": "我点赞的音乐", "zh-Hant": "我按讚的音樂", "es": "Pistas que me gustan"}},
		{"spotify", []providers.Playlist{{ID: "liked", Title: "已點讚的歌曲 (Liked Songs)"}, {ID: "x", Title: "Liked Songs"}}, map[string]string{
			"en": "Liked Songs|Liked Songs", "zh-Hans": "已点赞的歌曲|Liked Songs", "zh-Hant": "已點讚的歌曲|Liked Songs", "es": "Canciones que te gustan|Liked Songs"}},
		{"applemusic", []providers.Playlist{{ID: "liked", Title: "资料库歌曲 (Library Songs)"}, {ID: "l.1", Title: "【专辑】LP"}}, map[string]string{
			"en": "Library Songs|Album: LP", "zh-Hans": "资料库歌曲|【专辑】LP", "zh-Hant": "資料庫歌曲|【專輯】LP", "es": "Canciones de la biblioteca|Álbum: LP"}},
		{"netease", []providers.Playlist{{ID: "1", Title: "我喜欢的音乐"}, {ID: "dj:6", Title: "【电台】Talk"}}, map[string]string{
			"en": "我喜欢的音乐|Radio: Talk", "zh-Hans": "我喜欢的音乐|【电台】Talk", "zh-Hant": "我喜欢的音乐|【電台】Talk", "es": "我喜欢的音乐|Radio: Talk"}},
	} {
		s := listServer(t, c.provider, "", ownLists{lists: c.lists})
		var first []shownList
		for _, lang := range uiLanguages {
			deckLanguage(t, s, c.provider, lang, "")
			got := shownLists(t, s, "/v1/users/1/playlists?limit=50")
			if joinTitles(got) != c.want[lang] {
				t.Errorf("%s, %s deck: %q, want %q", c.provider, lang, joinTitles(got), c.want[lang])
			}
			if first == nil {
				first = got
			}
			for i := range got {
				if got[i].UUID != first[i].UUID {
					t.Errorf("%s, %s deck: %q is another list now", c.provider, lang, got[i].Title)
				}
				w := httptest.NewRecorder() // the head of the open list
				r := httptest.NewRequest("GET", "/v1/playlists/"+got[i].UUID, nil)
				r.RemoteAddr = "127.0.0.1:12345"
				s.tidal.ServeHTTP(w, r)
				var one shownList
				if json.Unmarshal(w.Body.Bytes(), &one); one != got[i] {
					t.Errorf("%s, %s deck: opened as %q, in the list as %q", c.provider, lang, one, got[i])
				}
			}
			// The Web Console has its own language; without one it has the deck's.
			for ask, want := range map[string]string{"": c.want[lang], "?lang=es": c.want["es"], "?lang=xx": c.want[lang]} {
				w := httptest.NewRecorder()
				r := httptest.NewRequest("GET", "/api/sessions/a/playlists"+ask, nil)
				r.SetPathValue("id", "a")
				s.playlists(w, r)
				var all []shownList
				if json.Unmarshal(w.Body.Bytes(), &all); joinTitles(all) != want {
					t.Errorf("%s, console%s, %s deck: %q, want %q", c.provider, ask, lang, joinTitles(all), want)
				}
			}
		}
	}
}

// With OmniSource the lists of the other services come with their service's name before them.
func TestOwnListNamesInOmniSource(t *testing.T) {
	s := listServer(t, "beatport", "omni_source=1\n", ownLists{lists: []providers.Playlist{{ID: "1", Title: "Port"}}})
	s.sessions["b"] = &Session{ID: "b", Provider: "soundcloud", Ready: true, p: ownLists{lists: []providers.Playlist{{ID: "likes", Title: "Liked Tracks & Sets"}, {ID: "6", Title: "【收藏】Saved"}}}}
	for lang, want := range map[string]string{"en": "Port|[SoundCloud] Liked Tracks & Sets|[SoundCloud] Liked: Saved", "zh-Hans": "Port|[SoundCloud] 我点赞的音乐|[SoundCloud] 【收藏】Saved"} {
		deckLanguage(t, s, "beatport", lang, "omni_source=1\n")
		if got := joinTitles(shownLists(t, s, "/v1/users/1/playlists?limit=50")); got != want {
			t.Errorf("%s deck: %q, want %q", lang, got, want)
		}
	}
}

// The offline library keeps the name a list had when it was saved, and shows it the same way.
func TestOwnListNamesInTheOfflineLibrary(t *testing.T) {
	s := searchServer(t, "soundcloud")
	s.offline.mu.Lock()
	store := s.loadOfflineStoreLocked()
	for id, name := range map[string]string{"likes": "Liked Tracks & Sets（我点赞的音乐）", "5": "Mine"} {
		store.Playlists[offlinePlaylistKey("soundcloud", id)] = offlinePlaylistRec{ID: id, Service: "soundcloud", Name: name}
	}
	err := s.saveOfflineStoreLocked(store)
	s.offline.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for lang, want := range map[string]string{"en": "Liked Tracks & Sets|Mine", "zh-Hans": "Mine|我点赞的音乐"} {
		deckLanguage(t, s, "soundcloud", lang, "")
		var got []string
		for _, l := range s.scanOfflineLibrary().Playlists["soundcloud"] {
			got = append(got, l.Name)
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%s deck: %q, want %q", lang, got, want)
		}
	}
}

// The rows that say a list or a search failed speak the deck's language too.
func TestFailedRowsFollowTheLanguage(t *testing.T) {
	s := listServer(t, "beatport", "", ownLists{})
	for lang, want := range map[string][2]string{
		"en": {"List incomplete — go back", "Search failed — search again"}, "zh-Hans": {"列表未完成 — ", "搜索失败 — "},
		"zh-Hant": {"清單未完成 — ", "搜尋失敗 — "}, "es": {"Lista incompleta — vuelve atrás", "La búsqueda falló — busca de nuevo"},
	} {
		deckLanguage(t, s, "beatport", lang, "")
		for i, search := range []bool{false, true} {
			if title, hint := s.tidal.failedMessage("beatport", errors.New("cut"), search); !strings.HasPrefix(title, want[i]) || hint == "" {
				t.Errorf("%s deck, search %v: %q (%q), want %q", lang, search, title, hint, want[i])
			}
		}
	}
}

// A service without a login says where to sign in, in the deck's language.
func TestSignInRowFollowsTheLanguage(t *testing.T) {
	s := searchServer(t, "beatport")
	for lang, want := range map[string]string{"en": "Sign in at ", "zh-Hans": "请登录：", "zh-Hant": "請登入：", "es": "Inicia sesión en "} {
		deckLanguage(t, s, "beatport", lang, "")
		if got := joinTitles(shownLists(t, s, "/v1/users/1/playlists?limit=50")); got != want+lanHost()+":8080" {
			t.Errorf("%s deck: %q", lang, got)
		}
	}
}

// The console page asks for the names again when its language is switched. Its own code, run in node.
func TestConsoleListNamesFollowThePage(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	fn := regexp.MustCompile(`(?m)^async function playlists\(\).*$`).Find(page)
	if fn == nil {
		t.Fatal("no playlists() in the page")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := `let lang='en',current='a',redrawList=null,rows=[];const t=k=>k,svcOf=()=>'',refreshSessions=async()=>{},tracks=()=>{},el={style:{},replaceChildren(){rows=[]},append(r){rows.push(r)}},$=()=>el,row=x=>x;
const api=async u=>[{id:'likes',title:u,count:1}];` + string(fn) + `
(async()=>{await playlists();const out=[rows[0]];lang='es';redrawList();await new Promise(r=>setTimeout(r,20));out.push(rows[0]);lang='en';redrawList();lang='es';redrawList();await new Promise(r=>setTimeout(r,20));out.push(rows[0]);process.stdout.write(out.join(' '))})()`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if want := "sessions/a/playlists?lang=en sessions/a/playlists?lang=es sessions/a/playlists?lang=es"; err != nil || string(out) != want {
		t.Errorf("got %q (%v), want %q", out, err, want)
	}
}
