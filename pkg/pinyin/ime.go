package pinyin

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed lexicon.tsv.gz
var lexiconGZ []byte

const (
	defaultQueryLimit   = 24
	maxQueryLimit       = 64
	defaultPredictLimit = 16
	maxInputLetters     = 48
	maxPhraseSyls       = 7
	maxUserWords        = 2048
	maxUserBigrams      = 2048
)

// QueryOptions configures a single Pinyin IME lookup.
type QueryOptions struct {
	Fuzzy   bool
	Correct bool
	Limit   int
}

// Candidate is one selectable item in the IME candidate bar.
type Candidate struct {
	Text     string `json:"text"`
	Pinyin   string `json:"pinyin"`
	Consumed int    `json:"consumed"`
	Kind     string `json:"kind"` // "user", "exact", "sentence", "abbr", "prefix", "fuzzy", "corrected"
}

// QueryResult is the JSON-serializable response returned for a composing buffer.
type QueryResult struct {
	Query      string      `json:"query"`
	Preedit    string      `json:"preedit"`
	Corrected  string      `json:"corrected"`
	Candidates []Candidate `json:"candidates"`
}

type lexEntry struct {
	word   string
	pinyin string
	weight uint32
	sylLen uint8
}

type entrySpan struct {
	off uint32
	n   uint32
}

type fuzzyTarget struct {
	syl   string
	edits uint8
}

type lexiconIndex struct {
	rawText          string // single backing buffer for all word/pinyin slices
	entries          []lexEntry
	validSyl         map[string]bool
	validPrefix      map[string]bool
	sylListByLen     [7][]string // valid syllables grouped by byte length (1..6)
	fuzzyExpand      map[string][]fuzzyTarget
	byPinyin         map[string]entrySpan
	pinyinIdx        []uint32
	sortedPinyinKeys []string
	byInitials       map[string]entrySpan
	initIdx          []uint32
	sortedInitKeys   []string
	sortedWords      []uint32 // multi-char entry indices sorted lexicographically by word
}

var (
	sharedLexOnce sync.Once
	sharedLex     *lexiconIndex
)

func getLexicon() *lexiconIndex {
	sharedLexOnce.Do(func() {
		sharedLex = buildLexiconIndex()
	})
	return sharedLex
}

func buildLexiconIndex() *lexiconIndex {
	idx := &lexiconIndex{
		validSyl:    make(map[string]bool, len(cjkSyllables)+16),
		validPrefix: make(map[string]bool, 1200),
		fuzzyExpand: make(map[string][]fuzzyTarget, 600),
	}

	for _, s := range cjkSyllables[1:] {
		if s != "" {
			idx.validSyl[s] = true
		}
	}

	gr, err := gzip.NewReader(bytes.NewReader(lexiconGZ))
	if err == nil {
		rawBytes, rerr := io.ReadAll(gr)
		_ = gr.Close()
		if rerr == nil {
			idx.rawText = string(rawBytes)
		}
	}

	// Parse lines directly as slices of idx.rawText to keep heap allocations minimal.
	entries := make([]lexEntry, 0, 75000)
	text := idx.rawText
	for len(text) > 0 {
		var line string
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			line = text[:nl]
			text = text[nl+1:]
		} else {
			line = text
			text = ""
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		t1 := strings.IndexByte(line, '\t')
		if t1 <= 0 {
			continue
		}
		rest := line[t1+1:]
		t2 := strings.IndexByte(rest, '\t')
		if t2 <= 0 {
			continue
		}
		word := line[:t1]
		py := rest[:t2]
		wt, err := strconv.ParseUint(rest[t2+1:], 10, 32)
		if err != nil {
			continue
		}
		sylCount := 1
		for i := 0; i < len(py); i++ {
			if py[i] == ' ' {
				sylCount++
			}
		}
		if sylCount > 255 {
			continue
		}
		// Register any lexicon syllable into validSyl.
		s := py
		for {
			sp := strings.IndexByte(s, ' ')
			var tok string
			if sp < 0 {
				tok = s
			} else {
				tok = s[:sp]
			}
			if tok != "" && !idx.validSyl[tok] {
				idx.validSyl[tok] = true
			}
			if sp < 0 {
				break
			}
			s = s[sp+1:]
		}
		entries = append(entries, lexEntry{
			word:   word,
			pinyin: py,
			weight: uint32(wt),
			sylLen: uint8(sylCount),
		})
	}
	idx.entries = entries

	// Build prefix table, length buckets, and reverse fuzzy expansion map.
	for syl := range idx.validSyl {
		if len(syl) >= 1 && len(syl) < len(idx.sylListByLen) {
			idx.sylListByLen[len(syl)] = append(idx.sylListByLen[len(syl)], syl)
		}
		for k := 1; k <= len(syl); k++ {
			idx.validPrefix[syl[:k]] = true
		}
		for _, fv := range fuzzyVariants(syl) {
			edits := uint8(1)
			if fuzzyEditDistance(syl, fv) > 1 {
				edits = 2
			}
			list := idx.fuzzyExpand[fv]
			dup := false
			for _, ex := range list {
				if ex.syl == syl {
					dup = true
					break
				}
			}
			if !dup {
				idx.fuzzyExpand[fv] = append(list, fuzzyTarget{syl: syl, edits: edits})
			}
		}
	}
	for i := range idx.sylListByLen {
		sort.Strings(idx.sylListByLen[i])
	}
	for fv, list := range idx.fuzzyExpand {
		sort.Slice(list, func(i, j int) bool {
			if list[i].edits != list[j].edits {
				return list[i].edits < list[j].edits
			}
			return list[i].syl < list[j].syl
		})
		idx.fuzzyExpand[fv] = list
	}

	// Build flat byPinyin index (entries are already sorted descending by weight).
	pyCounts := make(map[string]uint32, 48000)
	initCounts := make(map[string]uint32, 16000)
	multiCount := 0
	for i := range entries {
		e := &entries[i]
		pyCounts[e.pinyin]++
		if e.sylLen >= 2 {
			multiCount++
			ini := pinyinInitials(e.pinyin)
			if len(ini) >= 2 {
				initCounts[ini]++
			}
		}
	}

	// Lay out pinyinIdx spans deterministically.
	idx.sortedPinyinKeys = make([]string, 0, len(pyCounts))
	for k := range pyCounts {
		idx.sortedPinyinKeys = append(idx.sortedPinyinKeys, k)
	}
	sort.Strings(idx.sortedPinyinKeys)

	idx.byPinyin = make(map[string]entrySpan, len(pyCounts))
	idx.pinyinIdx = make([]uint32, len(entries))
	pyCursor := make(map[string]uint32, len(pyCounts))
	var off uint32
	for _, k := range idx.sortedPinyinKeys {
		n := pyCounts[k]
		idx.byPinyin[k] = entrySpan{off: off, n: n}
		pyCursor[k] = off
		off += n
	}

	// Lay out initIdx spans deterministically.
	idx.sortedInitKeys = make([]string, 0, len(initCounts))
	for k := range initCounts {
		idx.sortedInitKeys = append(idx.sortedInitKeys, k)
	}
	sort.Strings(idx.sortedInitKeys)

	idx.byInitials = make(map[string]entrySpan, len(initCounts))
	idx.initIdx = make([]uint32, multiCount)
	initCursor := make(map[string]uint32, len(initCounts))
	var initOff uint32
	for _, k := range idx.sortedInitKeys {
		n := initCounts[k]
		idx.byInitials[k] = entrySpan{off: initOff, n: n}
		initCursor[k] = initOff
		initOff += n
	}

	idx.sortedWords = make([]uint32, 0, multiCount)
	for i := range entries {
		e := &entries[i]
		id := uint32(i)
		p := pyCursor[e.pinyin]
		idx.pinyinIdx[p] = id
		pyCursor[e.pinyin] = p + 1

		if e.sylLen >= 2 {
			idx.sortedWords = append(idx.sortedWords, id)
			ini := pinyinInitials(e.pinyin)
			if len(ini) >= 2 {
				ip := initCursor[ini]
				idx.initIdx[ip] = id
				initCursor[ini] = ip + 1
			}
		}
	}
	idx.initIdx = idx.initIdx[:initOff]

	// Sort multi-char words lexicographically for O(log N) continuation lookup.
	sort.Slice(idx.sortedWords, func(i, j int) bool {
		wi := entries[idx.sortedWords[i]].word
		wj := entries[idx.sortedWords[j]].word
		if wi != wj {
			return wi < wj
		}
		return entries[idx.sortedWords[i]].weight > entries[idx.sortedWords[j]].weight
	})

	return idx
}

func fuzzyEditDistance(a, b string) int {
	// Measure whether both initial and final changed (2 aspects) vs 1 aspect.
	changes := 0
	if a[0] != b[0] || (strings.HasPrefix(a, "zh") != strings.HasPrefix(b, "zh")) ||
		(strings.HasPrefix(a, "ch") != strings.HasPrefix(b, "ch")) ||
		(strings.HasPrefix(a, "sh") != strings.HasPrefix(b, "sh")) {
		changes++
	}
	if strings.HasSuffix(a, "ng") != strings.HasSuffix(b, "ng") {
		changes++
	}
	if strings.ContainsRune(a, 'v') != strings.ContainsRune(b, 'v') {
		changes++
	}
	if changes == 0 {
		return 1
	}
	return changes
}

func pinyinInitials(py string) string {
	var b strings.Builder
	b.Grow(8)
	start := true
	for i := 0; i < len(py); i++ {
		c := py[i]
		if c == ' ' {
			start = true
			continue
		}
		if start {
			b.WriteByte(c)
			start = false
		}
	}
	return b.String()
}

func normalizePinyin(py string) string {
	var b strings.Builder
	b.Grow(len(py))
	needSpace := false
	for i := 0; i < len(py); i++ {
		c := py[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c >= 'a' && c <= 'z' {
			if needSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte(c)
			needSpace = false
		} else if c == ' ' || c == '\'' || c == '\t' || c == '-' {
			needSpace = true
		}
	}
	return b.String()
}

func derivePinyinFromText(text string) string {
	var parts []string
	for _, r := range text {
		if syl := primarySyllable(r); syl != "" {
			parts = append(parts, syl)
		}
	}
	return strings.Join(parts, " ")
}

// --- Persistent User Memory (Frequency & Bigram Learning) ---

type userWordEntry struct {
	Text     string `json:"text"`
	Pinyin   string `json:"pinyin"`
	Initials string `json:"initials"`
	Count    uint32 `json:"count"`
	LastUsed int64  `json:"lastUsed"`
}

type userBigramEntry struct {
	Prev     string `json:"prev"`
	Next     string `json:"next"`
	Count    uint32 `json:"count"`
	LastUsed int64  `json:"lastUsed"`
}

type userDictDisk struct {
	Version int               `json:"version"`
	Words   []userWordEntry   `json:"words"`
	Bigrams []userBigramEntry `json:"bigrams"`
}

// Engine is a thread-safe 26-key Chinese Pinyin IME engine backed by a shared
// lazy-loaded read-only lexicon and an optional per-instance persistent user
// dictionary for frequency promotion and bigram prediction.
type Engine struct {
	userDictPath string

	mu             sync.RWMutex
	dictRevision   uint64 // incremented under mu for every commit
	maxLastUsed    int64
	userByKey      map[string]*userWordEntry // text + "\x00" + pinyin
	userByPinyin   map[string][]*userWordEntry
	userByInitials map[string][]*userWordEntry
	userBigrams    map[string]map[string]*userBigramEntry // prev -> next -> entry
	bigramCount    int

	saveMu        sync.Mutex
	savedRevision uint64 // protected by saveMu; only advances after a successful rename
}

// NewEngine creates an IME engine. When userDictPath is non-empty, learned user
// word frequencies and bigrams are loaded from (and atomically saved to) that
// JSON file. The shared lexicon is initialized lazily on the first Query/Predict.
func NewEngine(userDictPath string) *Engine {
	e := &Engine{
		userDictPath:   userDictPath,
		userByKey:      make(map[string]*userWordEntry),
		userByPinyin:   make(map[string][]*userWordEntry),
		userByInitials: make(map[string][]*userWordEntry),
		userBigrams:    make(map[string]map[string]*userBigramEntry),
	}
	if userDictPath != "" {
		e.loadUserDict()
	}
	return e
}

func userWordKey(text, py string) string {
	return text + "\x00" + py
}

func (e *Engine) loadUserDict() {
	b, err := os.ReadFile(e.userDictPath)
	if err != nil || len(b) == 0 {
		return
	}
	var disk userDictDisk
	if err := json.Unmarshal(b, &disk); err != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, w := range disk.Words {
		if w.Text == "" || w.Count == 0 {
			continue
		}
		py := normalizePinyin(w.Pinyin)
		if py == "" {
			py = derivePinyinFromText(w.Text)
		}
		ini := w.Initials
		if ini == "" && py != "" {
			ini = pinyinInitials(py)
		}
		if len(e.userByKey) >= maxUserWords {
			break
		}
		entry := &userWordEntry{
			Text:     w.Text,
			Pinyin:   py,
			Initials: ini,
			Count:    w.Count,
			LastUsed: w.LastUsed,
		}
		if entry.LastUsed > e.maxLastUsed {
			e.maxLastUsed = entry.LastUsed
		}
		e.insertUserWordLocked(entry)
	}
	for _, bg := range disk.Bigrams {
		if bg.Prev == "" || bg.Next == "" || bg.Count == 0 {
			continue
		}
		if e.bigramCount >= maxUserBigrams {
			break
		}
		m := e.userBigrams[bg.Prev]
		if m == nil {
			m = make(map[string]*userBigramEntry)
			e.userBigrams[bg.Prev] = m
		}
		if _, exists := m[bg.Next]; !exists {
			e.bigramCount++
		}
		entry := &userBigramEntry{
			Prev:     bg.Prev,
			Next:     bg.Next,
			Count:    bg.Count,
			LastUsed: bg.LastUsed,
		}
		if entry.LastUsed > e.maxLastUsed {
			e.maxLastUsed = entry.LastUsed
		}
		m[bg.Next] = entry
	}
}

func (e *Engine) insertUserWordLocked(entry *userWordEntry) {
	key := userWordKey(entry.Text, entry.Pinyin)
	if _, exists := e.userByKey[key]; exists {
		return
	}
	e.userByKey[key] = entry
	if entry.Pinyin != "" {
		e.userByPinyin[entry.Pinyin] = append(e.userByPinyin[entry.Pinyin], entry)
	}
	if len(entry.Initials) >= 2 {
		e.userByInitials[entry.Initials] = append(e.userByInitials[entry.Initials], entry)
	}
}

func (e *Engine) removeUserWordLocked(entry *userWordEntry) {
	key := userWordKey(entry.Text, entry.Pinyin)
	delete(e.userByKey, key)
	if entry.Pinyin != "" {
		list := e.userByPinyin[entry.Pinyin]
		for i, item := range list {
			if item == entry {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(e.userByPinyin, entry.Pinyin)
		} else {
			e.userByPinyin[entry.Pinyin] = list
		}
	}
	if len(entry.Initials) >= 2 {
		list := e.userByInitials[entry.Initials]
		for i, item := range list {
			if item == entry {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(e.userByInitials, entry.Initials)
		} else {
			e.userByInitials[entry.Initials] = list
		}
	}
}

func (e *Engine) evictOneUserWordLocked() {
	var victim *userWordEntry
	for _, item := range e.userByKey {
		if victim == nil || item.Count < victim.Count || (item.Count == victim.Count && item.LastUsed < victim.LastUsed) {
			victim = item
		}
	}
	if victim != nil {
		e.removeUserWordLocked(victim)
	}
}

func (e *Engine) evictOneUserBigramLocked() {
	var victim *userBigramEntry
	for _, m := range e.userBigrams {
		for _, item := range m {
			if victim == nil || item.Count < victim.Count || (item.Count == victim.Count && item.LastUsed < victim.LastUsed) {
				victim = item
			}
		}
	}
	if victim != nil {
		if m := e.userBigrams[victim.Prev]; m != nil {
			delete(m, victim.Next)
			if len(m) == 0 {
				delete(e.userBigrams, victim.Prev)
			}
			e.bigramCount--
		}
	}
}

// Commit records a user-selected candidate and optional preceding phrase so
// frequently chosen words, custom user phrases, and bigrams are remembered and
// promoted to the front of future candidate and prediction lists.
func (e *Engine) Commit(text, pinyin, prev string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	py := normalizePinyin(pinyin)
	if py == "" {
		py = derivePinyinFromText(text)
	}
	ini := ""
	if py != "" {
		ini = pinyinInitials(py)
	}
	prev = strings.TrimSpace(prev)

	e.mu.Lock()
	now := time.Now().UnixNano()
	if now <= e.maxLastUsed {
		now = e.maxLastUsed + 1
	}
	e.maxLastUsed = now

	key := userWordKey(text, py)
	if existing, ok := e.userByKey[key]; ok {
		existing.Count++
		existing.LastUsed = now
	} else {
		for len(e.userByKey) >= maxUserWords {
			e.evictOneUserWordLocked()
		}
		e.insertUserWordLocked(&userWordEntry{
			Text:     text,
			Pinyin:   py,
			Initials: ini,
			Count:    1,
			LastUsed: now,
		})
	}

	if prev != "" {
		m := e.userBigrams[prev]
		if m == nil {
			m = make(map[string]*userBigramEntry)
			e.userBigrams[prev] = m
		}
		if bg, ok := m[text]; ok {
			bg.Count++
			bg.LastUsed = now
		} else {
			for e.bigramCount >= maxUserBigrams {
				e.evictOneUserBigramLocked()
			}
			if e.userBigrams[prev] == nil {
				e.userBigrams[prev] = make(map[string]*userBigramEntry)
			}
			e.userBigrams[prev][text] = &userBigramEntry{
				Prev:     prev,
				Next:     text,
				Count:    1,
				LastUsed: now,
			}
			e.bigramCount++
		}
	}

	e.dictRevision++
	revision := e.dictRevision
	e.mu.Unlock()

	if e.userDictPath != "" {
		e.saveUserDict(revision)
	}
}

func (e *Engine) snapshotUserDictLocked() *userDictDisk {
	disk := &userDictDisk{
		Version: 1,
		Words:   make([]userWordEntry, 0, len(e.userByKey)),
		Bigrams: make([]userBigramEntry, 0, e.bigramCount),
	}
	for _, w := range e.userByKey {
		disk.Words = append(disk.Words, *w)
	}
	for _, m := range e.userBigrams {
		for _, bg := range m {
			disk.Bigrams = append(disk.Bigrams, *bg)
		}
	}
	return disk
}

func (disk *userDictDisk) sortEntries() {
	sort.Slice(disk.Words, func(i, j int) bool {
		if disk.Words[i].Count != disk.Words[j].Count {
			return disk.Words[i].Count > disk.Words[j].Count
		}
		if disk.Words[i].LastUsed != disk.Words[j].LastUsed {
			return disk.Words[i].LastUsed > disk.Words[j].LastUsed
		}
		return disk.Words[i].Text < disk.Words[j].Text
	})
	sort.Slice(disk.Bigrams, func(i, j int) bool {
		if disk.Bigrams[i].Count != disk.Bigrams[j].Count {
			return disk.Bigrams[i].Count > disk.Bigrams[j].Count
		}
		if disk.Bigrams[i].LastUsed != disk.Bigrams[j].LastUsed {
			return disk.Bigrams[i].LastUsed > disk.Bigrams[j].LastUsed
		}
		if disk.Bigrams[i].Prev != disk.Bigrams[j].Prev {
			return disk.Bigrams[i].Prev < disk.Bigrams[j].Prev
		}
		return disk.Bigrams[i].Next < disk.Bigrams[j].Next
	})
}

// Commit releases mu before queueing here. Writers may arrive out of order:
// take the latest snapshot once per batch, skipping revisions already on disk.
// Only the copy needs the read lock, not sorting, JSON encoding or file I/O.
func (e *Engine) saveUserDict(requested uint64) {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	if requested <= e.savedRevision {
		return
	}

	e.mu.RLock()
	revision := e.dictRevision
	disk := e.snapshotUserDictLocked()
	e.mu.RUnlock()

	disk.sortEntries()
	data, err := json.Marshal(disk)
	if err != nil {
		return
	}
	dir := filepath.Dir(e.userDictPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".ime-user-dict-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmpName, 0o600)
	}
	if err != nil {
		return
	}
	if err := os.Rename(tmpName, e.userDictPath); err == nil {
		e.savedRevision = revision
	}
}

type userSnapshot struct {
	byPinyin   map[string][]userWordEntry
	byInitials map[string][]userWordEntry
	allWords   []userWordEntry
}

func (e *Engine) snapshotUserForQuery() userSnapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.userByKey) == 0 {
		return userSnapshot{}
	}
	snap := userSnapshot{
		byPinyin:   make(map[string][]userWordEntry, len(e.userByPinyin)),
		byInitials: make(map[string][]userWordEntry, len(e.userByInitials)),
		allWords:   make([]userWordEntry, 0, len(e.userByKey)),
	}
	for k, list := range e.userByPinyin {
		cp := make([]userWordEntry, len(list))
		for i, item := range list {
			cp[i] = *item
		}
		snap.byPinyin[k] = cp
	}
	for k, list := range e.userByInitials {
		cp := make([]userWordEntry, len(list))
		for i, item := range list {
			cp[i] = *item
		}
		snap.byInitials[k] = cp
	}
	for _, item := range e.userByKey {
		snap.allWords = append(snap.allWords, *item)
	}
	return snap
}

func (u *userSnapshot) lookupExact(text, py string) (uint32, int64) {
	if len(u.byPinyin) == 0 {
		return 0, 0
	}
	for _, w := range u.byPinyin[py] {
		if w.Text == text {
			return w.Count, w.LastUsed
		}
	}
	return 0, 0
}

// --- Input Cleaning & Syllable Lattice ---

type parsedInput struct {
	raw         string
	letters     string // lowercased ASCII [a-z]
	rawEnd      []int  // rawEnd[i] = byte offset in raw after letters[i] (+ trailing separators)
	forcedBreak []bool // forcedBreak[i] = separator appeared between letters[i-1] and letters[i]
}

func parseRawInput(raw string) parsedInput {
	var b strings.Builder
	b.Grow(len(raw))
	rawEnd := make([]int, 0, len(raw))
	forcedBreak := make([]bool, 0, len(raw))

	sawSep := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c >= 'a' && c <= 'z' {
			if b.Len() >= maxInputLetters {
				break
			}
			b.WriteByte(c)
			forcedBreak = append(forcedBreak, sawSep && len(forcedBreak) > 0)
			// Advance end past any immediately following separator(s).
			end := i + 1
			for end < len(raw) && (raw[end] == '\'' || raw[end] == ' ' || raw[end] == '\t') {
				end++
			}
			rawEnd = append(rawEnd, end)
			sawSep = false
		} else if c == '\'' || c == ' ' || c == '\t' {
			sawSep = true
		}
	}
	return parsedInput{
		raw:         raw,
		letters:     b.String(),
		rawEnd:      rawEnd,
		forcedBreak: forcedBreak,
	}
}

func (p *parsedInput) spansForcedBreak(start, end int) bool {
	for k := start + 1; k < end; k++ {
		if p.forcedBreak[k] {
			return true
		}
	}
	return false
}

func (p *parsedInput) consumedBytes(letterEnd int) int {
	if letterEnd <= 0 || len(p.rawEnd) == 0 {
		return 0
	}
	if letterEnd >= len(p.rawEnd) {
		return len(p.raw)
	}
	return p.rawEnd[letterEnd-1]
}

// Candidate ranking tiers (higher sorts earlier).
const (
	tierUserFull          = 105
	tierUserAbbr          = 100
	tierExactPhrase       = 92
	tierExactSingle       = 90
	tierSentence          = 88
	tierUserAbbrSecondary = 86
	tierFuzzyExact        = 84
	tierMixedExact        = 82
	tierAbbrExact         = 80
	tierStitchedSentence  = 78
	tierCorrected         = 76
	tierUserPrefix        = 74
	tierPrefix            = 70
	tierFuzzySentence     = 64
	tierPartialPhrase     = 50
	tierPartialSingle     = 40
)

type scoredCand struct {
	cand      Candidate
	tier      int
	userCount uint32
	userLast  int64
	score     float64
}

type candCollector struct {
	byText map[string]int
	items  []scoredCand
}

func newCandCollector() *candCollector {
	return &candCollector{
		byText: make(map[string]int, 64),
		items:  make([]scoredCand, 0, 64),
	}
}

func betterCand(a, b scoredCand) bool {
	if a.tier != b.tier {
		return a.tier > b.tier
	}
	if a.userCount != b.userCount {
		return a.userCount > b.userCount
	}
	if a.userCount > 0 && a.userLast != b.userLast {
		return a.userLast > b.userLast
	}
	if a.cand.Consumed != b.cand.Consumed {
		return a.cand.Consumed > b.cand.Consumed
	}
	if a.score != b.score {
		return a.score > b.score
	}
	return a.cand.Text < b.cand.Text
}

func (c *candCollector) add(sc scoredCand) {
	if sc.cand.Text == "" {
		return
	}
	if idx, exists := c.byText[sc.cand.Text]; exists {
		if betterCand(sc, c.items[idx]) {
			c.items[idx] = sc
		}
		return
	}
	c.byText[sc.cand.Text] = len(c.items)
	c.items = append(c.items, sc)
}

func (c *candCollector) top(limit int) []Candidate {
	sort.Slice(c.items, func(i, j int) bool {
		return betterCand(c.items[i], c.items[j])
	})
	n := len(c.items)
	if n > limit {
		n = limit
	}
	out := make([]Candidate, n)
	for i := 0; i < n; i++ {
		out[i] = c.items[i].cand
	}
	return out
}

// --- Syllable Segmentation & Viterbi Sentence Composition ---

type sylSpanPath struct {
	end    int
	pinyin string
	syls   []string
	fuzzy  int // total fuzzy edit cost (0 = exact)
}

// collectExactPaths enumerates exact full-syllable paths of length 1..maxSyls
// starting at position start in letters (respecting forcedBreak).
func (idx *lexiconIndex) collectExactPaths(p *parsedInput, start, maxSyls int) []sylSpanPath {
	n := len(p.letters)
	var out []sylSpanPath
	var buf [maxPhraseSyls]string

	var dfs func(pos, depth int)
	dfs = func(pos, depth int) {
		if depth >= maxSyls || len(out) >= 64 {
			return
		}
		maxEnd := pos + 6
		if maxEnd > n {
			maxEnd = n
		}
		for end := maxEnd; end > pos; end-- {
			if p.spansForcedBreak(pos, end) {
				continue
			}
			syl := p.letters[pos:end]
			if !idx.validSyl[syl] {
				continue
			}
			buf[depth] = syl
			sylsCopy := make([]string, depth+1)
			copy(sylsCopy, buf[:depth+1])
			out = append(out, sylSpanPath{
				end:    end,
				pinyin: strings.Join(sylsCopy, " "),
				syls:   sylsCopy,
			})
			dfs(end, depth+1)
		}
	}
	dfs(start, 0)
	return out
}

// bestPreeditSegmentation segments p.letters into the cleanest human-readable
// sequence of syllables for the preedit bar (e.g. "zhou'jie'lun") and reports
// whether all letters were covered by full valid syllables.
func (idx *lexiconIndex) bestPreeditSegmentation(p *parsedInput) (segs []string, fullValid bool) {
	n := len(p.letters)
	if n == 0 {
		return nil, false
	}
	type dpNode struct {
		ok      bool
		invalid int
		count   int
		score   float64
		prev    int
		tok     string
	}
	dp := make([]dpNode, n+1)
	dp[0] = dpNode{ok: true}

	for i := 0; i < n; i++ {
		if !dp[i].ok {
			continue
		}
		maxEnd := i + 6
		if maxEnd > n {
			maxEnd = n
		}
		for end := i + 1; end <= maxEnd; end++ {
			if p.spansForcedBreak(i, end) {
				continue
			}
			sub := p.letters[i:end]
			var inv int
			var bonus float64
			if idx.validSyl[sub] {
				inv = 0
				// Favor longer standard syllables (e.g. "xian" over "xi'an" unless apostrophe given).
				bonus = float64(len(sub)) * 2.5
				if span, ok := idx.byPinyin[sub]; ok && span.n > 0 {
					w := idx.entries[idx.pinyinIdx[span.off]].weight
					bonus += math.Log1p(float64(w)) * 0.2
				}
			} else if end == n && idx.validPrefix[sub] {
				inv = 1
				bonus = float64(len(sub)) * 0.5
			} else if len(sub) == 1 {
				inv = 2
				bonus = -2.0
			} else {
				continue
			}

			candInvalid := dp[i].invalid + inv
			candCount := dp[i].count + 1
			candScore := dp[i].score + bonus - 1.5
			cur := dp[end]
			better := !cur.ok ||
				candInvalid < cur.invalid ||
				(candInvalid == cur.invalid && candCount < cur.count) ||
				(candInvalid == cur.invalid && candCount == cur.count && candScore > cur.score)
			if better {
				dp[end] = dpNode{
					ok:      true,
					invalid: candInvalid,
					count:   candCount,
					score:   candScore,
					prev:    i,
					tok:     sub,
				}
			}
		}
	}

	if !dp[n].ok {
		return []string{p.letters}, false
	}
	var rev []string
	for cur := n; cur > 0; cur = dp[cur].prev {
		rev = append(rev, dp[cur].tok)
	}
	slices.Reverse(rev)
	return rev, dp[n].invalid == 0
}

func formatPreedit(raw string, segs []string, fullValid bool) string {
	if len(segs) == 0 {
		return raw
	}
	// If all tokens are single letters (pure initials like "zjl"), display compactly.
	allSingle := true
	for _, s := range segs {
		if len(s) > 1 {
			allSingle = false
			break
		}
	}
	if allSingle && !fullValid {
		return strings.Join(segs, "")
	}
	return strings.Join(segs, "'")
}

type viterbiSentence struct {
	text       string
	pinyin     string
	score      float64
	hasPhrase  bool // true if at least one multi-char phrase was used
	fuzzyEdits int
	pieces     int
}

// viterbiCompose finds the highest-scoring full-coverage phrase composition for p.
func (idx *lexiconIndex) viterbiCompose(p *parsedInput, user *userSnapshot, allowFuzzy bool) (viterbiSentence, bool) {
	n := len(p.letters)
	if n == 0 {
		return viterbiSentence{}, false
	}
	type node struct {
		ok         bool
		score      float64
		text       string
		pinyin     string
		hasPhrase  bool
		fuzzyEdits int
		pieces     int
	}
	dp := make([]node, n+1)
	dp[0] = node{ok: true}

	considerEdge := func(from, to int, word, py string, weight uint32, sylLen int, userCnt uint32, fuzzyEdits int) {
		if !dp[from].ok {
			return
		}
		// Standard negative log-probability language model score:
		// every extra token pays log-probability mass, so fewer, longer,
		// higher-frequency syllables and phrases naturally win over splits
		// like "xi + a + ng" vs "xiang".
		const logCorpusTotal = 16.8 // ~ln(20,000,000)
		edgeScore := math.Log(float64(weight)+1.0) - logCorpusTotal
		if sylLen >= 2 {
			edgeScore += 1.2 * float64(sylLen-1)
		} else {
			edgeScore -= 0.5
		}
		if userCnt > 0 {
			edgeScore += 4.5 + math.Log1p(float64(userCnt))
		}
		if fuzzyEdits > 0 {
			edgeScore -= 5.5 * float64(fuzzyEdits)
		}

		total := dp[from].score + edgeScore
		cur := dp[to]
		if !cur.ok || total > cur.score {
			nextPy := py
			if dp[from].pinyin != "" {
				nextPy = dp[from].pinyin + " " + py
			}
			dp[to] = node{
				ok:         true,
				score:      total,
				text:       dp[from].text + word,
				pinyin:     nextPy,
				hasPhrase:  dp[from].hasPhrase || sylLen >= 2,
				fuzzyEdits: dp[from].fuzzyEdits + fuzzyEdits,
				pieces:     dp[from].pieces + 1,
			}
		}
	}

	for i := 0; i < n; i++ {
		if !dp[i].ok {
			continue
		}
		// Exact phrase edges starting at i (length 1..maxPhraseSyls).
		paths := idx.collectExactPaths(p, i, maxPhraseSyls)
		for _, sp := range paths {
			sylLen := len(sp.syls)
			// User dictionary phrases first.
			if len(user.byPinyin) > 0 {
				for _, uw := range user.byPinyin[sp.pinyin] {
					considerEdge(i, sp.end, uw.Text, sp.pinyin, 50000+uw.Count*10000, sylLen, uw.Count, 0)
				}
			}
			// Base lexicon best entry for this syllable sequence.
			if span, ok := idx.byPinyin[sp.pinyin]; ok && span.n > 0 {
				top := &idx.entries[idx.pinyinIdx[span.off]]
				considerEdge(i, sp.end, top.word, top.pinyin, top.weight, sylLen, 0, 0)
			}
		}

		// Optional fuzzy edges (1-syllable and 2..3-syllable fuzzy phrases) when enabled.
		if allowFuzzy {
			maxEnd := i + 6
			if maxEnd > n {
				maxEnd = n
			}
			for end := i + 2; end <= maxEnd; end++ {
				if p.spansForcedBreak(i, end) {
					continue
				}
				sub := p.letters[i:end]
				for _, ft := range idx.fuzzyExpand[sub] {
					if span, ok := idx.byPinyin[ft.syl]; ok && span.n > 0 {
						top := &idx.entries[idx.pinyinIdx[span.off]]
						considerEdge(i, end, top.word, top.pinyin, top.weight, 1, 0, int(ft.edits))
					}
				}
			}
			// Multi-syllable fuzzy phrases (2..4 syllables) starting at i.
			for _, fsp := range idx.collectFuzzyPhraseEdges(p, i, 4) {
				if span, ok := idx.byPinyin[fsp.pinyin]; ok && span.n > 0 {
					top := &idx.entries[idx.pinyinIdx[span.off]]
					considerEdge(i, fsp.end, top.word, top.pinyin, top.weight, len(fsp.syls), 0, fsp.fuzzy)
				}
			}
		}
	}

	if !dp[n].ok {
		return viterbiSentence{}, false
	}
	return viterbiSentence{
		text:       dp[n].text,
		pinyin:     dp[n].pinyin,
		score:      dp[n].score,
		hasPhrase:  dp[n].hasPhrase,
		fuzzyEdits: dp[n].fuzzyEdits,
		pieces:     dp[n].pieces,
	}, true
}

// collectFuzzyPhraseEdges collects multi-syllable paths starting at start with
// 1..2 fuzzy syllable substitutions, capped tightly to keep runtime sub-ms.
func (idx *lexiconIndex) collectFuzzyPhraseEdges(p *parsedInput, start, maxSyls int) []sylSpanPath {
	n := len(p.letters)
	var out []sylSpanPath
	var buf [5]string

	var dfs func(pos, depth, fuzzyUsed int)
	dfs = func(pos, depth, fuzzyUsed int) {
		if depth >= maxSyls || len(out) >= 32 {
			return
		}
		maxEnd := pos + 6
		if maxEnd > n {
			maxEnd = n
		}
		for end := maxEnd; end > pos; end-- {
			if p.spansForcedBreak(pos, end) {
				continue
			}
			sub := p.letters[pos:end]
			// Exact step (does not spend fuzzy budget).
			if idx.validSyl[sub] {
				buf[depth] = sub
				if depth >= 1 && fuzzyUsed > 0 {
					py := strings.Join(buf[:depth+1], " ")
					if _, ok := idx.byPinyin[py]; ok {
						sylsCopy := make([]string, depth+1)
						copy(sylsCopy, buf[:depth+1])
						out = append(out, sylSpanPath{end: end, pinyin: py, syls: sylsCopy, fuzzy: fuzzyUsed})
					}
				}
				dfs(end, depth+1, fuzzyUsed)
			}
			// Fuzzy step (only multi-char syllables, max 2 total fuzzy swaps).
			if len(sub) >= 2 && fuzzyUsed < 2 {
				for _, ft := range idx.fuzzyExpand[sub] {
					if fuzzyUsed+int(ft.edits) > 2 {
						continue
					}
					buf[depth] = ft.syl
					if depth >= 1 {
						py := strings.Join(buf[:depth+1], " ")
						if _, ok := idx.byPinyin[py]; ok {
							sylsCopy := make([]string, depth+1)
							copy(sylsCopy, buf[:depth+1])
							out = append(out, sylSpanPath{end: end, pinyin: py, syls: sylsCopy, fuzzy: fuzzyUsed + int(ft.edits)})
						}
					}
					dfs(end, depth+1, fuzzyUsed+int(ft.edits))
				}
			}
		}
	}
	dfs(start, 0, 0)
	return out
}

// --- Mixed Full+Initial & Prefix Completion ---

// mixedSegmentations produces mixed full-syllable / digraph / initial tokenizations
// covering all of p.letters (2..maxPhraseSyls tokens).
func (idx *lexiconIndex) mixedSegmentations(p *parsedInput) [][]string {
	n := len(p.letters)
	if n < 2 || n > 28 {
		return nil
	}
	var results [][]string
	var buf [maxPhraseSyls]string

	var dfs func(pos, depth int)
	dfs = func(pos, depth int) {
		if len(results) >= 32 {
			return
		}
		if pos == n {
			if depth >= 2 {
				cp := make([]string, depth)
				copy(cp, buf[:depth])
				results = append(results, cp)
			}
			return
		}
		if depth >= maxPhraseSyls {
			return
		}
		// Remaining letters must be able to fit in remaining slots.
		if n-pos > (maxPhraseSyls-depth)*6 {
			return
		}

		maxEnd := pos + 6
		if maxEnd > n {
			maxEnd = n
		}
		for end := maxEnd; end > pos; end-- {
			if p.spansForcedBreak(pos, end) {
				continue
			}
			sub := p.letters[pos:end]
			valid := false
			switch {
			case idx.validSyl[sub]:
				valid = true
			case len(sub) == 2 && (sub == "zh" || sub == "ch" || sub == "sh"):
				valid = true
			case len(sub) == 1 && sub[0] != 'i' && sub[0] != 'u' && sub[0] != 'v':
				valid = true
			case end == n && idx.validPrefix[sub]:
				valid = true
			}
			if !valid {
				continue
			}
			buf[depth] = sub
			dfs(end, depth+1)
		}
	}
	dfs(0, 0)
	return results
}

func mixedTokensMatchPinyin(tokens []string, py string) bool {
	// Split py by space without allocating a slice.
	pos := 0
	for i, tok := range tokens {
		if pos >= len(py) {
			return false
		}
		sp := strings.IndexByte(py[pos:], ' ')
		var syl string
		if sp < 0 {
			syl = py[pos:]
			pos = len(py)
		} else {
			syl = py[pos : pos+sp]
			pos += sp + 1
		}
		last := i == len(tokens)-1
		if len(tok) == 1 {
			if len(syl) == 0 || syl[0] != tok[0] {
				return false
			}
		} else if len(tok) == 2 && (tok == "zh" || tok == "ch" || tok == "sh") {
			if !strings.HasPrefix(syl, tok) {
				return false
			}
		} else if last {
			if !strings.HasPrefix(syl, tok) {
				return false
			}
		} else {
			if syl != tok {
				return false
			}
		}
	}
	return pos == len(py)
}

func mixedTokensMatchPinyinPrefix(tokens []string, py string) bool {
	pos := 0
	for i, tok := range tokens {
		if pos >= len(py) {
			return false
		}
		sp := strings.IndexByte(py[pos:], ' ')
		var syl string
		if sp < 0 {
			syl = py[pos:]
			pos = len(py)
		} else {
			syl = py[pos : pos+sp]
			pos += sp + 1
		}
		last := i == len(tokens)-1
		if len(tok) == 1 {
			if len(syl) == 0 || syl[0] != tok[0] {
				return false
			}
		} else if len(tok) == 2 && (tok == "zh" || tok == "ch" || tok == "sh") {
			if !strings.HasPrefix(syl, tok) {
				return false
			}
		} else if last {
			if !strings.HasPrefix(syl, tok) {
				return false
			}
		} else {
			if syl != tok {
				return false
			}
		}
	}
	return true
}

func initialsOfTokens(tokens []string) string {
	var b strings.Builder
	b.Grow(len(tokens))
	for _, t := range tokens {
		if len(t) > 0 {
			b.WriteByte(t[0])
		}
	}
	return b.String()
}

// --- Typo Correction (26-Key QWERTY) ---

var qwertyAdj = [26]string{
	'a' - 'a': "qwsz",
	'b' - 'a': "vghn",
	'c' - 'a': "xdfv",
	'd' - 'a': "erfcxs",
	'e' - 'a': "wsdr",
	'f' - 'a': "rtgvcd",
	'g' - 'a': "tyhbvf",
	'h' - 'a': "yujnbg",
	'i' - 'a': "ujko",
	'j' - 'a': "uikmnh",
	'k' - 'a': "iolmj",
	'l' - 'a': "opk",
	'm' - 'a': "njk",
	'n' - 'a': "bhjm",
	'o' - 'a': "iklp",
	'p' - 'a': "ol",
	'q' - 'a': "wa",
	'r' - 'a': "edft",
	's' - 'a': "wedxza",
	't' - 'a': "rfgy",
	'u' - 'a': "yhji",
	'v' - 'a': "cfgb",
	'w' - 'a': "qase",
	'x' - 'a': "zsdc",
	'y' - 'a': "tghu",
	'z' - 'a': "asx",
}

func isQWERTYClose(a, b byte) bool {
	if a == b {
		return true
	}
	if a < 'a' || a > 'z' {
		return false
	}
	return strings.IndexByte(qwertyAdj[a-'a'], b) >= 0
}

type correctionHit struct {
	correctedJoined string
	pinyin          string
	word            string
	weight          uint32
	editCost        int // lower is closer (1 = swap/dup/qwerty-sub, 2 = insert, 3 = multi-key chunk)
	score           float64
}

func (idx *lexiconIndex) canSegmentFull(letters string) ([]string, bool) {
	n := len(letters)
	if n == 0 {
		return nil, false
	}
	dp := make([]int, n+1)
	for i := range dp {
		dp[i] = -1
	}
	dp[0] = 0
	for i := 0; i < n; i++ {
		if dp[i] < 0 {
			continue
		}
		maxEnd := i + 6
		if maxEnd > n {
			maxEnd = n
		}
		for end := maxEnd; end > i; end-- {
			if dp[end] < 0 && idx.validSyl[letters[i:end]] {
				dp[end] = i
			}
		}
	}
	if dp[n] < 0 {
		return nil, false
	}
	var rev []string
	for cur := n; cur > 0; cur = dp[cur] {
		rev = append(rev, letters[dp[cur]:cur])
	}
	slices.Reverse(rev)
	return rev, true
}

func (idx *lexiconIndex) findCorrections(letters string, user *userSnapshot) []correctionHit {
	n := len(letters)
	if n < 3 || n > 24 {
		return nil
	}
	seen := make(map[string]bool, 128)
	seen[letters] = true

	var hits []correctionHit
	evalCandidate := func(cand string, editCost int) {
		if seen[cand] {
			return
		}
		seen[cand] = true
		p := parseRawInput(cand)
		// Check all exact full-length paths (handles e.g. fangan -> fang an / fan gan).
		paths := idx.collectExactPaths(&p, 0, maxPhraseSyls)
		foundPhrase := false
		for _, sp := range paths {
			if sp.end != len(cand) {
				continue
			}
			if len(user.byPinyin) > 0 {
				for _, uw := range user.byPinyin[sp.pinyin] {
					wt := uint32(60000) + uw.Count*10000
					sc := math.Log1p(float64(wt)) + 4.0*float64(len(sp.syls)) - float64(editCost)*2.2
					hits = append(hits, correctionHit{
						correctedJoined: cand,
						pinyin:          sp.pinyin,
						word:            uw.Text,
						weight:          wt,
						editCost:        editCost,
						score:           sc,
					})
					foundPhrase = true
				}
			}
			if span, ok := idx.byPinyin[sp.pinyin]; ok && span.n > 0 {
				topN := span.n
				if topN > 4 {
					topN = 4
				}
				for k := uint32(0); k < topN; k++ {
					ent := &idx.entries[idx.pinyinIdx[span.off+k]]
					sc := math.Log1p(float64(ent.weight)) + 4.0*float64(ent.sylLen) - float64(editCost)*2.2
					hits = append(hits, correctionHit{
						correctedJoined: cand,
						pinyin:          ent.pinyin,
						word:            ent.word,
						weight:          ent.weight,
						editCost:        editCost,
						score:           sc,
					})
				}
				foundPhrase = true
			}
		}
		// For longer corrected sentences (e.g. 4+ syllables), try Viterbi if no single lexicon phrase.
		if !foundPhrase && len(cand) >= 6 {
			if _, ok := idx.canSegmentFull(cand); ok {
				if sent, sok := idx.viterbiCompose(&p, user, false); sok && sent.hasPhrase {
					hits = append(hits, correctionHit{
						correctedJoined: cand,
						pinyin:          sent.pinyin,
						word:            sent.text,
						weight:          1000,
						editCost:        editCost + 1,
						score:           sent.score - float64(editCost)*3.0,
					})
				}
			}
		}
	}

	buf := []byte(letters)

	// 1. Adjacent letter transpositions (e.g. "nihoa" -> "nihao", "zhnogguo" -> "zhongguo", "xieixe" -> "xiexie").
	for i := 0; i < n-1; i++ {
		if buf[i] == buf[i+1] {
			continue
		}
		buf[i], buf[i+1] = buf[i+1], buf[i]
		evalCandidate(string(buf), 1)
		buf[i], buf[i+1] = buf[i+1], buf[i]
	}

	// 2. Duplicate / extra letter deletion (e.g. "niihao" -> "nihao").
	for i := 0; i < n; i++ {
		cost := 2
		if (i > 0 && letters[i] == letters[i-1]) || (i+1 < n && letters[i] == letters[i+1]) {
			cost = 1
		}
		cand := letters[:i] + letters[i+1:]
		if len(cand) >= 2 {
			evalCandidate(cand, cost)
		}
	}

	// 3. QWERTY adjacent-key single-character substitutions (e.g. "nihap" -> "nihao", "zhpu" -> "zhou", "xiexir" -> "xiexie", "qinghuaco" -> "qinghuaci").
	for i := 0; i < n; i++ {
		orig := buf[i]
		if orig < 'a' || orig > 'z' {
			continue
		}
		adj := qwertyAdj[orig-'a']
		for j := 0; j < len(adj); j++ {
			buf[i] = adj[j]
			evalCandidate(string(buf), 1)
		}
		buf[i] = orig
	}

	// 4. Dropped letter insertion (e.g. "zhonggu" -> "zhongguo", "zhonguo" -> "zhongguo").
	if n <= 16 {
		// Common pinyin vowels/finals/initials cover 100% of dropped letters.
		const insertAlphabet = "aeiougnhlrzcsbpmfdtkjqxyw"
		insBuf := make([]byte, n+1)
		for pos := 0; pos <= n; pos++ {
			copy(insBuf[:pos], letters[:pos])
			copy(insBuf[pos+1:], letters[pos:])
			insCost := 2
			if pos == n {
				// Trailing dropped letter (strict prefix of target word, e.g. "zhonggu" -> "zhongguo").
				insCost = 1
			}
			for k := 0; k < len(insertAlphabet); k++ {
				insBuf[pos] = insertAlphabet[k]
				cand := string(insBuf)
				if seen[cand] {
					continue
				}
				// Fast pre-check before heavier evaluation.
				if _, ok := idx.canSegmentFull(cand); ok {
					evalCandidate(cand, insCost)
				} else {
					seen[cand] = true
				}
			}
		}
	}

	// 5. Per-invalid-chunk multi-key QWERTY neighborhood recovery (e.g. "nijsi" -> "ni" + "hao" -> "你好")
	// when single-edit steps found no high-confidence hit.
	hasStrongSingleEdit := false
	for _, h := range hits {
		if h.editCost <= 1 && h.weight >= 10000 {
			hasStrongSingleEdit = true
			break
		}
	}
	if !hasStrongSingleEdit && n <= 14 {
		idx.findChunkQWERTYCorrections(letters, user, &hits)
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].weight > hits[j].weight
	})
	return hits
}

func (idx *lexiconIndex) findChunkQWERTYCorrections(letters string, user *userSnapshot, hits *[]correctionHit) {
	n := len(letters)
	// Try splitting letters into valid prefix syllables + one invalid chunk (2..6 chars) + optional valid suffix syllables.
	for chunkStart := 0; chunkStart < n; chunkStart++ {
		var preSyls []string
		if chunkStart > 0 {
			var ok bool
			preSyls, ok = idx.canSegmentFull(letters[:chunkStart])
			if !ok {
				continue
			}
		}
		maxEnd := chunkStart + 6
		if maxEnd > n {
			maxEnd = n
		}
		for chunkEnd := chunkStart + 2; chunkEnd <= maxEnd; chunkEnd++ {
			var sufSyls []string
			if chunkEnd < n {
				var ok bool
				sufSyls, ok = idx.canSegmentFull(letters[chunkEnd:])
				if !ok {
					continue
				}
			}
			chunk := letters[chunkStart:chunkEnd]
			if idx.validSyl[chunk] {
				continue
			}
			// Match valid syllables of same length where every byte is QWERTY-adjacent.
			for _, syl := range idx.sylListByLen[len(chunk)] {
				allClose := true
				diffs := 0
				for k := 0; k < len(chunk); k++ {
					if !isQWERTYClose(chunk[k], syl[k]) {
						allClose = false
						break
					}
					if chunk[k] != syl[k] {
						diffs++
					}
				}
				if !allClose || diffs == 0 {
					continue
				}
				allSyls := make([]string, 0, len(preSyls)+1+len(sufSyls))
				allSyls = append(allSyls, preSyls...)
				allSyls = append(allSyls, syl)
				allSyls = append(allSyls, sufSyls...)
				py := strings.Join(allSyls, " ")
				joined := strings.Join(allSyls, "")

				if len(user.byPinyin) > 0 {
					for _, uw := range user.byPinyin[py] {
						wt := uint32(60000) + uw.Count*10000
						sc := math.Log1p(float64(wt)) + 4.0*float64(len(allSyls)) - float64(diffs)*1.2
						*hits = append(*hits, correctionHit{
							correctedJoined: joined,
							pinyin:          py,
							word:            uw.Text,
							weight:          wt,
							editCost:        diffs,
							score:           sc,
						})
					}
				}
				if span, ok := idx.byPinyin[py]; ok && span.n > 0 {
					topN := span.n
					if topN > 3 {
						topN = 3
					}
					for k := uint32(0); k < topN; k++ {
						ent := &idx.entries[idx.pinyinIdx[span.off+k]]
						sc := math.Log1p(float64(ent.weight)) + 4.0*float64(ent.sylLen) - float64(diffs)*1.2
						*hits = append(*hits, correctionHit{
							correctedJoined: joined,
							pinyin:          ent.pinyin,
							word:            ent.word,
							weight:          ent.weight,
							editCost:        diffs,
							score:           sc,
						})
					}
				}
			}
		}
	}
}

// --- Main Query Entry Point ---

// Query returns ranked Chinese candidates, formatted preedit, and optional typo
// correction hint for the raw 26-key composing buffer.
func (e *Engine) Query(raw string, opts QueryOptions) QueryResult {
	limit := opts.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	res := QueryResult{
		Query:      raw,
		Candidates: []Candidate{},
	}
	p := parseRawInput(raw)
	n := len(p.letters)
	if n == 0 {
		return res
	}

	idx := getLexicon()
	user := e.snapshotUserForQuery()
	segs, fullValid := idx.bestPreeditSegmentation(&p)
	res.Preedit = formatPreedit(raw, segs, fullValid)

	col := newCandCollector()
	fullConsumed := len(raw)

	hasExactFullMatch := false
	var maxExactWeight uint32

	// 1. Exact full-pinyin paths covering the whole buffer AND partial prefix phrases.
	startPaths := idx.collectExactPaths(&p, 0, maxPhraseSyls)
	for _, sp := range startPaths {
		consumed := p.consumedBytes(sp.end)
		isFull := sp.end == n
		sylLen := len(sp.syls)

		// User-learned exact matches (full or partial).
		if len(user.byPinyin) > 0 {
			for _, uw := range user.byPinyin[sp.pinyin] {
				if isFull {
					hasExactFullMatch = true
					if w := uint32(100000) + uw.Count*10000; w > maxExactWeight {
						maxExactWeight = w
					}
					col.add(scoredCand{
						cand:      Candidate{Text: uw.Text, Pinyin: sp.pinyin, Consumed: fullConsumed, Kind: "user"},
						tier:      tierUserFull,
						userCount: uw.Count,
						userLast:  uw.LastUsed,
						score:     float64(uw.Count)*1000 + float64(sylLen)*10,
					})
				} else if sylLen >= 2 {
					col.add(scoredCand{
						cand:      Candidate{Text: uw.Text, Pinyin: sp.pinyin, Consumed: consumed, Kind: "user"},
						tier:      tierPartialPhrase + 5,
						userCount: uw.Count,
						userLast:  uw.LastUsed,
						score:     float64(sp.end)*10 + math.Log1p(float64(uw.Count)),
					})
				}
			}
		}

		// Base lexicon lookup for this exact syllable sequence.
		if span, ok := idx.byPinyin[sp.pinyin]; ok && span.n > 0 {
			clampedLimit := limit
			if clampedLimit < 1 {
				clampedLimit = 1
			} else if clampedLimit > 1000 {
				clampedLimit = 1000
			}
			maxTake := uint32(clampedLimit)
			if !isFull {
				if sylLen >= 2 {
					maxTake = 6
				} else {
					maxTake = 10
				}
			}
			if span.n < maxTake {
				maxTake = span.n
			}
			for k := uint32(0); k < maxTake; k++ {
				ent := &idx.entries[idx.pinyinIdx[span.off+k]]
				uc, ulast := user.lookupExact(ent.word, ent.pinyin)
				if isFull {
					hasExactFullMatch = true
					if ent.weight > maxExactWeight {
						maxExactWeight = ent.weight
					}
					tier := tierExactSingle
					if sylLen >= 2 {
						tier = tierExactPhrase
					}
					kind := "exact"
					if uc > 0 {
						tier = tierUserFull
						kind = "user"
					}
					col.add(scoredCand{
						cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: kind},
						tier:      tier,
						userCount: uc,
						userLast:  ulast,
						score:     math.Log1p(float64(ent.weight)) + float64(sylLen)*2.0,
					})
				} else {
					tier := tierPartialSingle
					if sylLen >= 2 {
						tier = tierPartialPhrase
					}
					col.add(scoredCand{
						cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: consumed, Kind: "exact"},
						tier:      tier,
						userCount: uc,
						userLast:  ulast,
						score:     float64(sp.end)*10 + math.Log1p(float64(ent.weight)),
					})
				}
			}
		}
	}

	// 2. Viterbi full-sentence composition (exact).
	if fullValid && len(segs) >= 2 {
		if sent, ok := idx.viterbiCompose(&p, &user, false); ok && sent.text != "" {
			tier := tierStitchedSentence
			if sent.hasPhrase {
				tier = tierSentence
			}
			col.add(scoredCand{
				cand:  Candidate{Text: sent.text, Pinyin: sent.pinyin, Consumed: fullConsumed, Kind: "sentence"},
				tier:  tier,
				score: sent.score,
			})
		}
	}

	// 3. Pure 简拼 (initial shorthand) + user 简拼 matches.
	hasExactAbbrMatch := false
	if n >= 2 && n <= maxPhraseSyls {
		abbrUserTier := tierUserAbbr
		abbrLexTier := tierAbbrExact
		if hasExactFullMatch {
			abbrUserTier = tierUserAbbrSecondary
			abbrLexTier = tierPrefix - 2
		}

		// User dictionary initial shorthand matches.
		if len(user.byInitials) > 0 {
			for _, uw := range user.byInitials[p.letters] {
				hasExactAbbrMatch = true
				col.add(scoredCand{
					cand:      Candidate{Text: uw.Text, Pinyin: uw.Pinyin, Consumed: fullConsumed, Kind: "user"},
					tier:      abbrUserTier,
					userCount: uw.Count,
					userLast:  uw.LastUsed,
					score:     float64(uw.Count)*1000 + float64(n)*10,
				})
			}
		}

		// Lexicon initial shorthand matches.
		if span, ok := idx.byInitials[p.letters]; ok && span.n > 0 {
			hasExactAbbrMatch = true
			clampedLimit := limit
			if clampedLimit < 1 {
				clampedLimit = 1
			} else if clampedLimit > 1000 {
				clampedLimit = 1000
			}
			maxTake := uint32(clampedLimit)
			if span.n < maxTake {
				maxTake = span.n
			}
			for k := uint32(0); k < maxTake; k++ {
				ent := &idx.entries[idx.initIdx[span.off+k]]
				uc, ulast := user.lookupExact(ent.word, ent.pinyin)
				tier := abbrLexTier
				kind := "abbr"
				if uc > 0 {
					tier = abbrUserTier
					kind = "user"
				}
				col.add(scoredCand{
					cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: kind},
					tier:      tier,
					userCount: uc,
					userLast:  ulast,
					score:     math.Log1p(float64(ent.weight)),
				})
			}
		}

		// Initial prefix completions (e.g. "ylx" -> "ylxb" 一路向北) when 2..6 chars.
		if n <= maxPhraseSyls-1 {
			startIdx := sort.SearchStrings(idx.sortedInitKeys, p.letters)
			scannedKeys := 0
			for ki := startIdx; ki < len(idx.sortedInitKeys) && scannedKeys < 48; ki++ {
				key := idx.sortedInitKeys[ki]
				if !strings.HasPrefix(key, p.letters) {
					break
				}
				if key == p.letters {
					continue
				}
				scannedKeys++
				span := idx.byInitials[key]
				take := span.n
				if take > 2 {
					take = 2
				}
				for k := uint32(0); k < take; k++ {
					ent := &idx.entries[idx.initIdx[span.off+k]]
					uc, ulast := user.lookupExact(ent.word, ent.pinyin)
					tier := tierPrefix
					kind := "prefix"
					if uc > 0 {
						tier = tierUserPrefix
						kind = "user"
					}
					col.add(scoredCand{
						cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: kind},
						tier:      tier,
						userCount: uc,
						userLast:  ulast,
						score:     math.Log1p(float64(ent.weight)) - float64(len(key)-n)*1.5,
					})
				}
			}
		}
	}

	// 4. 混拼 (Mixed full+initial, e.g. "zhoujl" -> 周杰伦, "qinghc" -> 青花瓷, "zhongg" -> 中国, "zhg" -> 中国).
	hasMixedMatch := false
	var maxMixedWeight uint32
	if n >= 2 && n <= 24 {
		mixedSegs := idx.mixedSegmentations(&p)
		seenInitKeys := make(map[string]bool, 16)
		for _, toks := range mixedSegs {
			// Skip pure 1-letter initial sequences already handled above.
			allOne := true
			for _, tk := range toks {
				if len(tk) > 1 {
					allOne = false
					break
				}
			}
			if allOne {
				continue
			}
			iniKey := initialsOfTokens(toks)
			if len(iniKey) < 2 {
				continue
			}
			// Check user dictionary first.
			if len(user.byInitials) > 0 {
				for _, uw := range user.byInitials[iniKey] {
					if mixedTokensMatchPinyin(toks, uw.Pinyin) {
						hasMixedMatch = true
						if w := uint32(100000) + uw.Count*10000; w > maxMixedWeight {
							maxMixedWeight = w
						}
						tier := tierUserAbbr
						if hasExactFullMatch {
							tier = tierUserAbbrSecondary
						}
						col.add(scoredCand{
							cand:      Candidate{Text: uw.Text, Pinyin: uw.Pinyin, Consumed: fullConsumed, Kind: "user"},
							tier:      tier,
							userCount: uw.Count,
							userLast:  uw.LastUsed,
							score:     float64(uw.Count)*1000 + float64(len(toks))*10,
						})
					}
				}
			}
			// Check lexicon exact initial bucket.
			if span, ok := idx.byInitials[iniKey]; ok && span.n > 0 {
				scanMax := span.n
				if scanMax > 80 {
					scanMax = 80
				}
				matched := 0
				for k := uint32(0); k < scanMax && matched < 8; k++ {
					ent := &idx.entries[idx.initIdx[span.off+k]]
					if !mixedTokensMatchPinyin(toks, ent.pinyin) {
						continue
					}
					matched++
					hasMixedMatch = true
					if ent.weight > maxMixedWeight {
						maxMixedWeight = ent.weight
					}
					uc, ulast := user.lookupExact(ent.word, ent.pinyin)
					tier := tierMixedExact
					kind := "abbr"
					if uc > 0 {
						if hasExactFullMatch {
							tier = tierUserAbbrSecondary
						} else {
							tier = tierUserAbbr
						}
						kind = "user"
					}
					col.add(scoredCand{
						cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: kind},
						tier:      tier,
						userCount: uc,
						userLast:  ulast,
						score:     math.Log1p(float64(ent.weight)) + float64(len(toks))*1.5,
					})
				}
			}
			// Also check mixed prefix completion (e.g. "zhouj" -> "zhou jie lun" 周杰伦).
			if !seenInitKeys[iniKey] && len(iniKey) <= maxPhraseSyls-1 {
				seenInitKeys[iniKey] = true
				startIdx := sort.SearchStrings(idx.sortedInitKeys, iniKey)
				scanned := 0
				for ki := startIdx; ki < len(idx.sortedInitKeys) && scanned < 32; ki++ {
					kInit := idx.sortedInitKeys[ki]
					if !strings.HasPrefix(kInit, iniKey) {
						break
					}
					if kInit == iniKey {
						continue
					}
					scanned++
					span := idx.byInitials[kInit]
					scanMax := span.n
					if scanMax > 12 {
						scanMax = 12
					}
					for k := uint32(0); k < scanMax; k++ {
						ent := &idx.entries[idx.initIdx[span.off+k]]
						if !mixedTokensMatchPinyinPrefix(toks, ent.pinyin) {
							continue
						}
						uc, ulast := user.lookupExact(ent.word, ent.pinyin)
						tier := tierPrefix
						kind := "prefix"
						if uc > 0 {
							tier = tierUserPrefix
							kind = "user"
						}
						col.add(scoredCand{
							cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: kind},
							tier:      tier,
							userCount: uc,
							userLast:  ulast,
							score:     math.Log1p(float64(ent.weight)) - float64(len(kInit)-len(iniKey))*2.0,
						})
					}
				}
			}
		}
	}

	// 5. Full-pinyin phrase prefix completion (e.g. "zhoujie" -> 周杰伦, "qinghua" -> 青花瓷, "zhonggu" -> 中国).
	if len(segs) >= 1 {
		prefixQueries := make([]string, 0, 2)
		joinedSegs := strings.Join(segs, " ")
		if fullValid {
			prefixQueries = append(prefixQueries, joinedSegs+" ")
			if len(segs) >= 2 {
				prefixQueries = append(prefixQueries, joinedSegs)
			}
		} else {
			prefixQueries = append(prefixQueries, joinedSegs)
		}
		for _, pq := range prefixQueries {
			if len(pq) < 2 {
				continue
			}
			// User phrase prefix matches.
			for _, uw := range user.allWords {
				if uw.Pinyin != pq && strings.HasPrefix(uw.Pinyin, pq) {
					col.add(scoredCand{
						cand:      Candidate{Text: uw.Text, Pinyin: uw.Pinyin, Consumed: fullConsumed, Kind: "user"},
						tier:      tierUserPrefix,
						userCount: uw.Count,
						userLast:  uw.LastUsed,
						score:     float64(uw.Count)*1000 - float64(len(uw.Pinyin)-len(pq)),
					})
				}
			}
			// Lexicon phrase prefix matches via binary search on sortedPinyinKeys.
			startIdx := sort.SearchStrings(idx.sortedPinyinKeys, pq)
			scanned := 0
			for ki := startIdx; ki < len(idx.sortedPinyinKeys) && scanned < 48; ki++ {
				key := idx.sortedPinyinKeys[ki]
				if !strings.HasPrefix(key, pq) {
					break
				}
				if key == joinedSegs {
					continue
				}
				scanned++
				span := idx.byPinyin[key]
				take := span.n
				if take > 2 {
					take = 2
				}
				for k := uint32(0); k < take; k++ {
					ent := &idx.entries[idx.pinyinIdx[span.off+k]]
					if ent.sylLen < 2 {
						continue
					}
					uc, ulast := user.lookupExact(ent.word, ent.pinyin)
					tier := tierPrefix
					kind := "prefix"
					if uc > 0 {
						tier = tierUserPrefix
						kind = "user"
					}
					col.add(scoredCand{
						cand:      Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: kind},
						tier:      tier,
						userCount: uc,
						userLast:  ulast,
						score:     math.Log1p(float64(ent.weight)) - float64(len(key)-len(pq))*0.8,
					})
				}
			}
		}
	}

	// 6. Fuzzy Pinyin (模糊音) when opts.Fuzzy is enabled.
	if opts.Fuzzy && n >= 2 {
		// Single-syllable fuzzy exact matches (e.g. "zi" -> 只/知, "lan" -> 南).
		if !p.spansForcedBreak(0, n) {
			for _, ft := range idx.fuzzyExpand[p.letters] {
				if span, ok := idx.byPinyin[ft.syl]; ok && span.n > 0 {
					take := span.n
					if take > 6 {
						take = 6
					}
					for k := uint32(0); k < take; k++ {
						ent := &idx.entries[idx.pinyinIdx[span.off+k]]
						col.add(scoredCand{
							cand:  Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: "fuzzy"},
							tier:  tierFuzzyExact - 4,
							score: math.Log1p(float64(ent.weight)) - float64(ft.edits)*3.0,
						})
					}
				}
			}
		}
		// Multi-syllable fuzzy exact phrases (e.g. "zongguo" -> 中国, "lanjing" -> 南京, "hujian" -> 福建, "lenmin" -> 人民, "pinguo" -> 苹果).
		for _, fsp := range idx.collectFuzzyPhraseEdges(&p, 0, 5) {
			if fsp.end != n {
				continue
			}
			if len(user.byPinyin) > 0 {
				for _, uw := range user.byPinyin[fsp.pinyin] {
					col.add(scoredCand{
						cand:      Candidate{Text: uw.Text, Pinyin: fsp.pinyin, Consumed: fullConsumed, Kind: "fuzzy"},
						tier:      tierFuzzyExact,
						userCount: uw.Count,
						userLast:  uw.LastUsed,
						score:     math.Log1p(float64(50000+uw.Count*10000)) - float64(fsp.fuzzy)*3.0,
					})
				}
			}
			if span, ok := idx.byPinyin[fsp.pinyin]; ok && span.n > 0 {
				take := span.n
				if take > 6 {
					take = 6
				}
				for k := uint32(0); k < take; k++ {
					ent := &idx.entries[idx.pinyinIdx[span.off+k]]
					col.add(scoredCand{
						cand:  Candidate{Text: ent.word, Pinyin: ent.pinyin, Consumed: fullConsumed, Kind: "fuzzy"},
						tier:  tierFuzzyExact,
						score: math.Log1p(float64(ent.weight)) - float64(fsp.fuzzy)*3.0,
					})
				}
			}
		}
		// Fuzzy Viterbi sentence composition (e.g. longer multi-word fuzzy input).
		if n >= 4 {
			if sent, ok := idx.viterbiCompose(&p, &user, true); ok && sent.fuzzyEdits > 0 && sent.text != "" {
				col.add(scoredCand{
					cand:  Candidate{Text: sent.text, Pinyin: sent.pinyin, Consumed: fullConsumed, Kind: "fuzzy"},
					tier:  tierFuzzySentence,
					score: sent.score,
				})
			}
		}
	}

	// 7. Typo Correction (智能纠错) when opts.Correct is enabled.
	// Trigger when input has no clean full-pinyin/abbr/mixed match, OR when an
	// obscure long exact match (weight < 300, e.g. "zhonggu" 中古=144) or weak
	// unsegmented mixed-digraph overlap (e.g. "zhpu" 质朴 vs "zhou" 周) is
	// decisively overwhelmed by a 1-edit high-frequency correction.
	weakExact := hasExactFullMatch && maxExactWeight < 300 && n >= 6
	weakMixed := !fullValid && !hasExactFullMatch && !hasExactAbbrMatch && hasMixedMatch && maxMixedWeight < 5000
	needCorrect := opts.Correct && ((!fullValid && !hasExactAbbrMatch && !hasMixedMatch) || (!hasExactFullMatch && !hasExactAbbrMatch && !hasMixedMatch) || weakExact || weakMixed)
	if needCorrect {
		hits := idx.findCorrections(p.letters, &user)
		if len(hits) > 0 {
			best := hits[0]
			applyCorrection := true
			if weakExact {
				applyCorrection = best.weight >= 30000 && best.weight >= maxExactWeight*100
			} else if weakMixed {
				applyCorrection = best.editCost <= 1 && best.weight >= 5000 && best.weight >= maxMixedWeight*10
			}
			if applyCorrection {
				corrTier := tierCorrected
				if weakExact {
					// Promote high-confidence dropped-letter correction above obscure exact hit.
					corrTier = tierExactPhrase + 1
				} else if weakMixed {
					// Promote high-confidence 1-edit QWERTY typo above weak mixed-digraph overlap.
					corrTier = tierMixedExact + 1
				}
				res.Corrected = best.correctedJoined
				take := len(hits)
				if take > 10 {
					take = 10
				}
				for i := 0; i < take; i++ {
					h := hits[i]
					col.add(scoredCand{
						cand:  Candidate{Text: h.word, Pinyin: h.pinyin, Consumed: fullConsumed, Kind: "corrected"},
						tier:  corrTier,
						score: h.score,
					})
				}
			}
		}
	}

	res.Candidates = col.top(limit)
	// Ensure Corrected is only populated when a corrected candidate is actually at the top.
	if res.Corrected != "" && (len(res.Candidates) == 0 || res.Candidates[0].Kind != "corrected") {
		res.Corrected = ""
	}
	return res
}

// --- Next-Word Prediction (联想预测) ---

// curatedBigrams holds clean conversational, Mandopop, and DJ booth next-word
// associations that complement lexicon prefix continuations and user memory.
var curatedBigrams = map[string][]string{
	// DJ booth & club vocabulary
	"抖音":  {"热歌", "热搜", "舞曲", "神曲", "串烧"},
	"车载":  {"舞曲", "串烧", "音乐", "低音", "电音"},
	"电音":  {"舞曲", "节", "混音", "串烧", "派对"},
	"电子":  {"音乐", "舞曲", "节拍", "混音"},
	"越南":  {"鼓", "电音", "舞曲"},
	"原乡":  {"鼓"},
	"独家":  {"版", "舞曲", "混音", "首发"},
	"劲爆":  {"舞曲", "电音", "串烧", "慢摇"},
	"舞曲":  {"混音", "串烧", "慢摇", "现场版", "收藏"},
	"慢摇":  {"串烧", "舞曲", "电音", "车载"},
	"音乐":  {"节", "播放", "歌单", "收藏", "混音"},
	"混音":  {"版", "舞曲", "串烧", "现场"},
	"现场":  {"版", "混音", "气氛", "打碟"},
	"热门":  {"舞曲", "歌曲", "歌单", "金曲"},
	"经典":  {"老歌", "金曲", "舞曲", "国风"},
	"华语":  {"金曲", "热歌", "流行", "舞曲"},
	"粤语":  {"金曲", "老歌", "舞曲", "经典"},
	"播放":  {"列表", "歌单", "音乐", "舞曲"},
	"搜索":  {"音乐", "歌手", "歌单", "专辑"},
	"中文":  {"拼音", "输入法", "歌曲", "舞曲"},
	"重低":  {"音"},
	"重低音": {"舞曲", "炮", "车载", "电音"},
	// Mandopop & Cantopop artists -> signature tracks
	"周杰伦": {"青花瓷", "稻香", "晴天", "七里香", "夜曲", "告白气球", "一路向北"},
	"林俊杰": {"江南", "曹操", "修炼爱情"},
	"陈奕迅": {"孤勇者", "十年", "富士山下", "浮夸", "红玫瑰"},
	"邓紫棋": {"泡沫", "光年之外"},
	"五月天": {"突然好想你", "倔强"},
	"张学友": {"吻别"},
	"许巍":  {"蓝莲花"},
	"朴树":  {"平凡之路"},
	"伍佰":  {"挪威的森林", "浪人情歌"},
	// Conversational high-frequency bigrams
	"你好": {"吗", "呀", "世界", "谢谢", "啊"},
	"中国": {"人", "人民", "音乐", "风", "银行"},
	"你":  {"好", "的", "说", "在", "要", "们", "可以"},
	"我":  {"们", "想", "的", "要", "喜欢", "在", "是"},
	"想":  {"听", "要", "去", "看", "说"},
	"听":  {"音乐", "歌", "周杰伦", "舞曲", "电音"},
	"喜欢": {"听", "你", "音乐", "舞曲", "电音"},
	"谢谢": {"你", "大家", "啦"},
}

type predItem struct {
	text  string
	tier  int
	count uint32
	last  int64
	wt    uint32
}

// Predict returns likely next words/phrases following prev, combining:
//  1. User-learned bigrams (highest priority, sorted by count then recency)
//  2. Lexicon phrase continuations (e.g. "周杰" -> "伦", "青花" -> "瓷", "中国" -> "人")
//  3. Curated DJ booth, Mandopop, and conversational bigrams.
func (e *Engine) Predict(prev string, limit int) []string {
	if limit <= 0 {
		limit = defaultPredictLimit
	}
	if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	prev = strings.TrimSpace(prev)
	if prev == "" {
		return []string{}
	}

	idx := getLexicon()
	seen := make(map[string]int, limit*2)
	items := make([]predItem, 0, limit*2)

	addPred := func(item predItem) {
		if item.text == "" || item.text == prev {
			return
		}
		if pos, exists := seen[item.text]; exists {
			cur := items[pos]
			if item.tier > cur.tier ||
				(item.tier == cur.tier && item.count > cur.count) ||
				(item.tier == cur.tier && item.count == cur.count && item.last > cur.last) ||
				(item.tier == cur.tier && item.count == cur.count && item.last == cur.last && item.wt > cur.wt) {
				items[pos] = item
			}
			return
		}
		seen[item.text] = len(items)
		items = append(items, item)
	}

	// Build candidate prefixes from prev: full prev, plus trailing 2-rune and 1-rune suffixes.
	prevRunes := []rune(prev)
	prefixes := []string{prev}
	if len(prevRunes) > 2 {
		prefixes = append(prefixes, string(prevRunes[len(prevRunes)-2:]))
	}
	if len(prevRunes) > 1 {
		prefixes = append(prefixes, string(prevRunes[len(prevRunes)-1:]))
	}

	// 1. User-learned bigrams (highest tier!).
	e.mu.RLock()
	for pi, pref := range prefixes {
		if m := e.userBigrams[pref]; len(m) > 0 {
			tier := 100 - pi*5
			for _, bg := range m {
				addPred(predItem{
					text:  bg.Next,
					tier:  tier,
					count: bg.Count,
					last:  bg.LastUsed,
				})
			}
		}
	}
	// Also check user-learned phrases that start with prev (custom phrase continuation).
	for _, uw := range e.userByKey {
		if len(uw.Text) > len(prev) && strings.HasPrefix(uw.Text, prev) {
			suffix := uw.Text[len(prev):]
			addPred(predItem{
				text:  suffix,
				tier:  95,
				count: uw.Count,
				last:  uw.LastUsed,
			})
		}
	}
	e.mu.RUnlock()

	// 2. Curated DJ / Mandopop / conversational bigrams.
	for pi, pref := range prefixes {
		if list, ok := curatedBigrams[pref]; ok {
			tier := 80 - pi*15
			for rank, w := range list {
				addPred(predItem{
					text: w,
					tier: tier,
					wt:   uint32(100000 - rank*1000),
				})
			}
		}
	}

	// 3. Lexicon phrase continuations via binary search on sortedWords.
	for pi, pref := range prefixes {
		// Avoid overly broad 1-rune lexicon dump if we already have strong full-prefix results.
		if pi > 0 && len(prevRunes) >= 2 && len(items) >= limit {
			break
		}
		startIdx := sort.Search(len(idx.sortedWords), func(i int) bool {
			return idx.entries[idx.sortedWords[i]].word >= pref
		})
		scanned := 0
		tier := 75 - pi*15
		for i := startIdx; i < len(idx.sortedWords) && scanned < 256; i++ {
			ent := &idx.entries[idx.sortedWords[i]]
			if !strings.HasPrefix(ent.word, pref) {
				break
			}
			scanned++
			if len(ent.word) <= len(pref) {
				continue
			}
			suffix := ent.word[len(pref):]
			if suffix == "" {
				continue
			}
			// Prefer exact prefix continuation of multi-char phrases.
			addPred(predItem{
				text: suffix,
				tier: tier,
				wt:   ent.weight,
			})
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].tier != items[j].tier {
			return items[i].tier > items[j].tier
		}
		if items[i].count != items[j].count {
			return items[i].count > items[j].count
		}
		if items[i].last != items[j].last {
			return items[i].last > items[j].last
		}
		if items[i].wt != items[j].wt {
			return items[i].wt > items[j].wt
		}
		return items[i].text < items[j].text
	})

	n := len(items)
	if n > limit {
		n = limit
	}
	out := make([]string, n)
	for i := 0; i < n; i++ {
		out[i] = items[i].text
	}
	return out
}
