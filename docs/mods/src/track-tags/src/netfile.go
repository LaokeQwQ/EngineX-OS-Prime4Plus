package main

// Songs on a stick in another deck (0.47.0).
//
// Engine names a file on a stick in another deck on the network "net://<that deck's id>/<stick>/<path>". It names a
// song that is loaded from a stick in this deck the same way, with this deck's own id. The screen reads that id
// from Engine and sends it with every request (header X-Track-Tags-Net), so the two can be told apart.

import (
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
)

var (
	errOtherDeck  = errors.New("This song is on a stick in another deck. Tag or pair it on that deck") // as ccNetWhy in the QML
	errNetUnknown = errors.New("Can't tell which deck's stick this song is on. Tag it from the track list instead")
)

var ownNet atomic.Value // string: this deck's own id, once the screen has sent it

// netID is an id in the form it is compared in, "" when it isn't one.
func netID(s string) string {
	s = strings.ToLower(strings.NewReplacer("{", "", "}", "").Replace(strings.TrimSpace(s)))
	if s == "" || len(s) > 64 || strings.Trim(s, "0123456789abcdef-") != "" {
		return ""
	}
	return s
}

func noteNetID(s string) {
	if id := netID(s); id != "" {
		ownNet.Store(id)
	}
}

// netParts splits "net://<id>/<volume>/<path>". ok is false for any other name.
func netParts(p string) (host, volume string, ok bool) {
	p = strings.TrimSpace(p)
	if len(p) < 6 || !strings.EqualFold(p[:6], "net://") {
		return "", "", false
	}
	host, rest, _ := strings.Cut(p[6:], "/")
	volume, _, _ = strings.Cut(rest, "/")
	if h, err := url.PathUnescape(host); err == nil {
		host = h
	}
	return netID(host), volume, true
}

// netFile refuses a song that is, or could be, on a stick in another deck.
func netFile(p string) error {
	host, _, ok := netParts(p)
	if !ok {
		return nil
	}
	own, _ := ownNet.Load().(string)
	switch {
	case own == "":
		return errNetUnknown
	case host != own:
		return errOtherDeck
	}
	return nil
}

// netVolumeIs: the deck's name for the file states this drive ("MIX" or "MIX (USB 1)").
func netVolumeIs(file DeckRow, drive string) bool {
	for _, p := range []string{file.Path, file.URI} {
		_, v, ok := netParts(p)
		if !ok {
			continue
		}
		for _, x := range []string{v, unescaped(v)} {
			if i := strings.LastIndex(x, " ("); x == drive || i > 0 && strings.HasSuffix(x, ")") && x[:i] == drive {
				return drive != ""
			}
		}
	}
	return false
}

func unescaped(s string) string {
	if d, err := url.PathUnescape(s); err == nil {
		return d
	}
	return s
}
