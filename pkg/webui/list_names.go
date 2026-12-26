package webui

import (
	"slices"
	"strings"

	"github.com/Cd1s/EngineX-OS/pkg/providers"
)

// The names of the lists that are ours, not the DJ's, in the order of uiLanguages.
// A provider gives such a list one title for every language, and the title in the
// caches, the journal and the offline library stays that one: a list is known by its
// ID, and its name is chosen here each time it is shown.
var ownListNames = map[string][4]string{
	"soundcloud:likes":                          {"Liked Tracks & Sets", "我点赞的音乐", "我按讚的音樂", "Pistas que me gustan"},
	"spotify:" + providers.SpotifyLikedID:       {"Liked Songs", "已点赞的歌曲", "已點讚的歌曲", "Canciones que te gustan"},
	"applemusic:" + providers.AppleMusicLikedID: {"Library Songs", "资料库歌曲", "資料庫歌曲", "Canciones de la biblioteca"},
}

// ownListMarks stand before the DJ's own name of a list that is not one of his playlists.
var ownListMarks = map[string][4]string{
	providers.LikedListMark: {"Liked: ", "【收藏】", "【收藏】", "Me gusta: "},
	providers.AlbumListMark: {"Album: ", "【专辑】", "【專輯】", "Álbum: "},
	providers.RadioListMark: {"Radio: ", "【电台】", "【電台】", "Radio: "},
}

// inLanguage picks the text of lang from those in the order of uiLanguages.
func inLanguage(lang string, texts ...string) string {
	return texts[max(0, slices.Index(uiLanguages, lang))]
}

// listName is the name of a service's list on a screen in the language lang returns.
// lang is asked only for a list of ours: it reads the settings.
func listName(lang func() string, provider string, p providers.Playlist) string {
	source := "[" + providerLabels[provider] + "] " // OmniSource's, before the title
	title, omni := strings.CutPrefix(p.Title, source)
	if !omni {
		source = ""
	}
	if names, ok := ownListNames[provider+":"+p.ID]; ok {
		return source + inLanguage(lang(), names[:]...)
	}
	switch provider {
	case "soundcloud", "applemusic", "netease": // the ones that mark
		for mark, names := range ownListMarks {
			if name, ok := strings.CutPrefix(title, mark); ok {
				return source + inLanguage(lang(), names[:]...) + name
			}
		}
	}
	return p.Title
}

// namedJSON is refJSON of a service's list, named for the deck's language.
func (g *tidalGateway) namedJSON(id string, ref playlistRef, lang func() string) map[string]any {
	v := g.refJSON(id, ref)
	v["title"] = listName(lang, ref.provider, ref.list)
	return v
}
