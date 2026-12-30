package main

// The tag converter on the deck (0.19.0, mockup G6): manual, two ways.
//
//   - "Add # to a word": a colour word written plain ("peak") gets its "#" ("#peak"). The deck lists the
//     colour words of the colours being edited, with how many comments have them plain.
//   - "Text → #tag": any text, whole words, capitals ignored ("I like this") becomes a #tag ("#liked").
//
// Both are the same change: every whole-word, not-yet-tagged occurrence of find becomes "#"+make. The
// tracks are those the edited colours colour (editDrivesLocked); tracks in a used rekordbox export are
// left alone. The deck shows how many comments change and a few examples first; nothing is saved until
// Change. Saves go through EngineX one by one like every edit (convRun), each only if the comment is
// still the one scanned, logged in the mod's settings folder, and "Undo that run" puts them back.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"track-tags/web"
)

// phraseTag replaces each whole-word occurrence of find in comment (capitals ignored; not right after a tag's
// symbol, and not in a "/* … */" block of rekordbox My Tags) with "#"+tag. n: how many.
func phraseTag(comment, find, tag string) (string, int) {
	fr := []rune(find)
	if len(fr) == 0 {
		return comment, 0
	}
	cr := []rune(comment)
	own := tagMask(cr, tagBlocks(cr))
	edge := func(r rune) bool { return colourAlnum(unicode.ToLower(r)) }
	var b strings.Builder
	n := 0
	for i := 0; i < len(cr); {
		e := i + len(fr)
		// whole words: a letter or digit at find's edge may not touch one in the comment
		if e <= len(cr) && strings.EqualFold(string(own[i:e]), find) &&
			(i == 0 || (!strings.ContainsRune(tagSymbols, cr[i-1]) && !(edge(fr[0]) && edge(cr[i-1])))) &&
			(e == len(cr) || !(edge(fr[len(fr)-1]) && edge(cr[e]))) {
			b.WriteString("#" + tag)
			i = e
			n++
			continue
		}
		b.WriteRune(cr[i])
		i++
	}
	if n == 0 {
		return comment, 0
	}
	return b.String(), n
}

// cleanFind: the text to look for (trimmed, 1 to 64 characters, at least one letter or digit).
func cleanFind(f string) (string, error) {
	f = strings.Join(strings.Fields(f), " ")
	r := []rune(f)
	if len(r) == 0 || len(r) > 64 {
		return "", fmt.Errorf("type the text to look for (up to 64 characters)")
	}
	for _, c := range r {
		if colourAlnum(unicode.ToLower(c)) {
			return f, nil
		}
	}
	return "", fmt.Errorf("the text to look for needs a letter or a digit")
}

// cleanTag: a #tag is one word: letters, digits, + and / (as the deck's colour words).
func cleanTag(t string) (string, error) {
	t = strings.ToLower(strings.TrimLeft(strings.TrimSpace(t), "#"))
	r := []rune(t)
	if len(r) == 0 || len(r) > 64 {
		return "", fmt.Errorf("pick or type the #tag to make")
	}
	for _, c := range r {
		if !colourAlnum(c) {
			return "", fmt.Errorf("#tags are one word: letters, digits, + and / only")
		}
	}
	return t, nil
}

// eachComment calls fn for every track on the drives with its comment as it is or will be (EngineX's
// queue, saves made here moments ago), leaving out tracks that show their rekordbox colour only and tracks EngineX
// imported from rekordbox (read-only; imported: those too).
func eachComment(drives []string, rbUsed func(string) bool, fresh map[string]string, imported bool, fn func(drive string, id int64, t idxTrack, cm string)) error {
	return eachTrack(drives, rbUsed, fresh, imported, func(d string, id int64, t idxTrack, cm string) {
		if strings.TrimSpace(cm) != "" {
			fn(d, id, t, cm)
		}
	})
}

// eachTrack: the same, also for tracks without a comment.
func eachTrack(drives []string, rbUsed func(string) bool, fresh map[string]string, imported bool, fn func(drive string, id int64, t idxTrack, cm string)) error {
	root := mediaRoot()
	for _, d := range drives {
		dir := path.Join(root, d)
		q, _, err := pendingRead(filepath.Join(dir, "Engine Library", "Database2", pendingFileName))
		if err != nil {
			return fmt.Errorf("couldn't read EngineX's queue on %s: %v", d, err)
		}
		queued := map[int64]string{}
		for _, m := range q.TrackMetadata {
			queued[m.TrackID] = m.Comment
		}
		rb, im := rbUsed(d) && rbReadable(dir), rbImportOf(dir)
		if err := idIndexEach(dir, func(id int64, t idxTrack) {
			if rb && rbInExport(dir, t.relPath) || !imported && im.has(dir, t.relPath, id) {
				return
			}
			cm := t.comment
			if c, ok := queued[id]; ok {
				cm = c
			}
			if f, ok := fresh[path.Join(dir, t.relPath)]; ok {
				cm = f
			}
			fn(d, id, t, cm)
		}); err != nil {
			return fmt.Errorf("couldn't read the Engine library on %s: %v", d, err)
		}
	}
	return nil
}

// convInput: what the deck asks for, checked. mode "word": make is find itself.
type convInput struct {
	Mode string `json:"mode"`
	Find string `json:"find"`
	Make string `json:"make"`
}

func (in convInput) clean() (find, tag string, err error) {
	if find, err = cleanFind(in.Find); err != nil {
		return
	}
	if in.Mode == "word" {
		tag, err = cleanTag(find)
		return
	}
	tag, err = cleanTag(in.Make)
	return
}

type convScanOut struct {
	words []map[string]any // the colour words written plain, with how many comments
	items []convItem
	n     int
}

// convScanDeck scans the tracks a target's colours colour: the plain colour words, and (find given)
// every comment that would change.
func (s *state) convScanDeck(target string, in *convInput) (convScanOut, error) {
	var out convScanOut
	s.refreshQueued()
	s.mu.Lock()
	c, err := s.targetCfgLocked(target)
	drives := s.editDrivesLocked(target)
	deck := s.deck
	fresh := s.freshLocked()
	s.mu.Unlock()
	if err != nil {
		return out, err
	}
	var words []string
	seen := map[string]bool{}
	var brackets [][]colourRule // a "[peak]" that is a tag of a group stays one
	for k := 0; k < c.setCount(); k++ {
		if sys := c.sysOf(k); sys != sysSymbol {
			if sys == sysBracket {
				brackets = append(brackets, compileRules(c.setView(k)))
			}
			continue
		}
		for _, r := range c.setRules(k) {
			if len(r.Words) > 0 && !strings.ContainsAny(r.Words[0][:1], tagSymbols) { // "#" words only (stored without)
				w := strings.ToLower(r.Words[0])
				if !seen[w] {
					seen[w] = true
					words = append(words, w)
				}
			}
		}
	}
	counts := make([]int, len(words))
	var find, tag string
	if in != nil {
		if find, tag, err = in.clean(); err != nil {
			return out, err
		}
	}
	convert := func(cm, find, tag string) (string, int) {
		to, n := phraseTag(cm, find, tag)
		for _, b := range brackets {
			if n > 0 && !slices.Equal(matchAll(b, cm), matchAll(b, to)) {
				return cm, 0
			}
		}
		return to, n
	}
	err = eachComment(drives, deck.rbUsed, fresh, false, func(d string, id int64, t idxTrack, cm string) {
		for i, w := range words {
			if _, n := convert(cm, w, w); n > 0 {
				counts[i]++
			}
		}
		if in == nil {
			return
		}
		if to, n := convert(cm, find, tag); n > 0 {
			out.n++
			if len(out.items) < convMaxItems {
				out.items = append(out.items, convItem{Drive: d, ID: id, Path: t.relPath, Title: t.title, Artist: t.artist,
					From: cm, To: to, Word: find, Sure: true})
			}
		}
	})
	if err != nil {
		return out, err
	}
	out.words = []map[string]any{}
	for i, w := range words {
		if counts[i] > 0 {
			out.words = append(out.words, map[string]any{"word": w, "n": counts[i]})
		}
	}
	sort.SliceStable(out.words, func(i, j int) bool { return out.words[i]["n"].(int) > out.words[j]["n"].(int) })
	sort.SliceStable(out.items, func(i, j int) bool {
		a, b := out.items[i], out.items[j]
		if a.Drive != b.Drive {
			return a.Drive < b.Drive
		}
		return strings.ToLower(a.Title) < strings.ToLower(b.Title)
	})
	return out, nil
}

// convLastLocked: the newest run (for "Last run: … Undo that run"), or nil.
func (s *state) convLast() map[string]any {
	if l := s.convLogs(); len(l) > 0 {
		return l[0]
	}
	return nil
}

func (s *state) deckConvertRoutes(mux *web.Mux, guard func(web.Handler) web.Handler) {
	targetOf := func(r *web.Request) string {
		if t, ok := r.URL.Query()["target"]; ok {
			return t[0]
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.active
	}
	status := func() map[string]any {
		s.mu.Lock()
		j := s.convStatusLocked()
		s.mu.Unlock()
		return map[string]any{"job": j, "last": s.convLast()}
	}
	// The plain colour words, and with find (and make) how many comments would change, a few examples.
	mux.Handle("GET /deck/convert", guard(func(w *web.Writer, r *web.Request) {
		s.refreshSticks(false)
		q := r.URL.Query()
		var in *convInput
		if q.Get("find") != "" {
			in = &convInput{Mode: q.Get("mode"), Find: q.Get("find"), Make: q.Get("make")}
		}
		sc, err := s.convScanDeck(targetOf(r), in)
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		v := status()
		v["words"], v["n"] = sc.words, sc.n
		ex := []map[string]string{}
		for i := 0; i < len(sc.items) && i < 3; i++ {
			ex = append(ex, map[string]string{"from": sc.items[i].From, "to": sc.items[i].To})
		}
		v["examples"] = ex
		reply(w, 200, v)
	}))
	mux.Handle("GET /deck/convert/status", guard(func(w *web.Writer, r *web.Request) {
		reply(w, 200, status())
	}))
	// Change: scans again and saves every comment that changes.
	mux.Handle("POST /deck/convert", guard(func(w *web.Writer, r *web.Request) {
		var in convInput
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
			reply(w, 400, map[string]string{"error": "expected JSON {mode, find, make}"})
			return
		}
		s.mu.Lock()
		busy := s.changingLocked()
		s.mu.Unlock()
		if busy != nil {
			reply(w, 422, map[string]string{"error": capFirst(busy.Error())})
			return
		}
		s.refreshSticks(true)
		sc, err := s.convScanDeck(targetOf(r), &in)
		if err != nil {
			reply(w, 422, map[string]string{"error": capFirst(err.Error())})
			return
		}
		if len(sc.items) == 0 {
			reply(w, 422, map[string]string{"error": "No comment has that text any more"})
			return
		}
		find, tag, _ := in.clean()
		what := find + " → #" + tag
		if in.Mode != "word" {
			what = "“" + find + "” → #" + tag
		}
		at := time.Now()
		name := "convert-" + at.Format("20060102-150405") + ".json"
		logPath := filepath.Join(s.dir, name)
		if err := writeJSON(logPath, convLog{At: at.Unix(), What: what, Items: sc.items}); err != nil {
			reply(w, 500, map[string]string{"error": "couldn't write the log on the deck: " + err.Error()})
			return
		}
		j := &convJob{Running: true, Total: len(sc.items), Log: name, items: sc.items, Errors: []string{}}
		s.mu.Lock()
		busy = s.changingLocked()
		if busy == nil {
			s.conv = j
		}
		s.mu.Unlock()
		if busy != nil {
			reply(w, 422, map[string]string{"error": capFirst(busy.Error())})
			return
		}
		go s.convRun(j, logPath, at.Unix(), what)
		reply(w, 200, status())
	}))
	// Undo a run: each comment it changed goes back, if it is still the changed one.
	mux.Handle("POST /deck/convert/undo", guard(func(w *web.Writer, r *web.Request) {
		var req struct {
			Log string `json:"log"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil || !convLogName(req.Log) {
			reply(w, 400, map[string]string{"error": "expected a log"})
			return
		}
		s.mu.Lock()
		busy := s.changingLocked()
		s.mu.Unlock()
		if busy != nil {
			reply(w, 422, map[string]string{"error": capFirst(busy.Error())})
			return
		}
		logPath := filepath.Join(s.dir, req.Log)
		var lg convLog
		b, err := os.ReadFile(logPath)
		if err == nil {
			err = json.Unmarshal(b, &lg)
		}
		if err != nil {
			reply(w, 422, map[string]string{"error": "That run's log can't be read"})
			return
		}
		n := 0
		for _, it := range lg.Items {
			if it.Status == "saved" {
				n++
			}
		}
		if n == 0 {
			reply(w, 422, map[string]string{"error": "Nothing of that run is left to undo"})
			return
		}
		j := &convJob{Running: true, Undo: true, Total: len(lg.Items), Log: req.Log, items: lg.Items, Errors: []string{}}
		s.mu.Lock()
		busy = s.changingLocked()
		if busy == nil {
			s.conv = j
		}
		s.mu.Unlock()
		if busy != nil {
			reply(w, 422, map[string]string{"error": capFirst(busy.Error())})
			return
		}
		go s.convRun(j, logPath, lg.At, lg.What)
		reply(w, 200, status())
	}))
}
