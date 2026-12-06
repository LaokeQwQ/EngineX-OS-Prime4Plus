package pinyin

import (
	"sort"
	"strings"
	"unicode"
)

// IsCJK reports whether r is in the CJK Unified Ideographs block covered by the
// embedded Unihan Pinyin table (U+4E00..U+9FFF).
func IsCJK(r rune) bool {
	return r >= cjkStart && r <= cjkEnd
}

// HasCJK reports whether s contains at least one CJK ideograph in U+4E00..U+9FFF.
func HasCJK(s string) bool {
	for _, r := range s {
		if r >= cjkStart && r <= cjkEnd {
			return true
		}
	}
	return false
}

// appendRuneSyllables appends all Unihan pinyin readings for r (primary first,
// then polyphone readings) to dst.
func appendRuneSyllables(r rune, dst []string) []string {
	if r < cjkStart || r > cjkEnd {
		return dst
	}
	off := uint16(r - cjkStart)
	p := cjkPrimary[off]
	if p == 0 {
		return dst
	}
	dst = append(dst, cjkSyllables[p])

	// cjkPoly is sorted ascending by off; binary search the first matching entry.
	idx := sort.Search(len(cjkPoly), func(i int) bool {
		return cjkPoly[i].off >= off
	})
	for idx < len(cjkPoly) && cjkPoly[idx].off == off {
		if s := cjkSyllables[cjkPoly[idx].syl]; s != "" {
			dst = append(dst, s)
		}
		idx++
	}
	return dst
}

// primarySyllable returns the primary Unihan pinyin syllable for r, or "".
func primarySyllable(r rune) string {
	if r < cjkStart || r > cjkEnd {
		return ""
	}
	return cjkSyllables[cjkPrimary[r-cjkStart]]
}

// fuzzyVariants returns distinct fuzzy-pinyin transformations of syl (excluding
// syl itself). Covers the 12 standard Mandarin fuzzy pairs:
//
//	zh↔z, ch↔c, sh↔s, n↔l, f↔h, r↔l,
//	in↔ing, en↔eng, an↔ang (incl. ian↔iang, uan↔uang), v↔u.
func fuzzyVariants(syl string) []string {
	if len(syl) < 2 || syl == "ng" || syl == "hm" || syl == "hng" {
		return nil
	}

	// Collect initial alternatives (first element is original initial).
	var inits [3]string
	nInit := 1
	var rest string
	switch {
	case strings.HasPrefix(syl, "zh"):
		inits[0], inits[1], nInit, rest = "zh", "z", 2, syl[2:]
	case strings.HasPrefix(syl, "ch"):
		inits[0], inits[1], nInit, rest = "ch", "c", 2, syl[2:]
	case strings.HasPrefix(syl, "sh"):
		inits[0], inits[1], nInit, rest = "sh", "s", 2, syl[2:]
	case syl[0] == 'z':
		inits[0], inits[1], nInit, rest = "z", "zh", 2, syl[1:]
	case syl[0] == 'c':
		inits[0], inits[1], nInit, rest = "c", "ch", 2, syl[1:]
	case syl[0] == 's':
		inits[0], inits[1], nInit, rest = "s", "sh", 2, syl[1:]
	case syl[0] == 'n':
		inits[0], inits[1], nInit, rest = "n", "l", 2, syl[1:]
	case syl[0] == 'r':
		inits[0], inits[1], nInit, rest = "r", "l", 2, syl[1:]
	case syl[0] == 'l':
		inits[0], inits[1], inits[2], nInit, rest = "l", "n", "r", 3, syl[1:]
	case syl[0] == 'f':
		inits[0], inits[1], nInit, rest = "f", "h", 2, syl[1:]
	case syl[0] == 'h':
		inits[0], inits[1], nInit, rest = "h", "f", 2, syl[1:]
	default:
		inits[0], nInit, rest = "", 1, syl
	}

	// Collect final alternatives for rest (first element is original rest).
	var rests [4]string
	nRest := 1
	rests[0] = rest

	addRest := func(r string) {
		if r == "" {
			return
		}
		for i := 0; i < nRest; i++ {
			if rests[i] == r {
				return
			}
		}
		if nRest < len(rests) {
			rests[nRest] = r
			nRest++
		}
	}

	switch {
	case strings.HasSuffix(rest, "ing"):
		addRest(rest[:len(rest)-1])
	case strings.HasSuffix(rest, "in"):
		addRest(rest + "g")
	case strings.HasSuffix(rest, "eng"):
		addRest(rest[:len(rest)-1])
	case strings.HasSuffix(rest, "en"):
		addRest(rest + "g")
	case strings.HasSuffix(rest, "ang"):
		addRest(rest[:len(rest)-1])
	case strings.HasSuffix(rest, "an"):
		addRest(rest + "g")
	}

	// v ↔ u transformations (ü confusion after l/n/j/q/x/y, or explicit v).
	curRest := nRest
	for i := 0; i < curRest; i++ {
		r := rests[i]
		if strings.ContainsRune(r, 'v') {
			addRest(strings.ReplaceAll(r, "v", "u"))
		} else if len(inits[0]) == 1 && (inits[0][0] == 'l' || inits[0][0] == 'n') && strings.HasPrefix(r, "u") {
			if r == "u" || r == "ue" {
				addRest("v" + r[1:])
			}
		} else if inits[0] == "" && len(r) >= 2 && (r[0] == 'j' || r[0] == 'q' || r[0] == 'x' || r[0] == 'y') && r[1] == 'u' {
			tail := r[2:]
			if tail == "" || tail == "e" || tail == "an" || tail == "ang" || tail == "n" {
				addRest(r[:1] + "v" + tail)
			}
		}
	}

	if nInit == 1 && nRest == 1 {
		return nil
	}

	out := make([]string, 0, nInit*nRest-1)
	for i := 0; i < nInit; i++ {
		for j := 0; j < nRest; j++ {
			cand := inits[i] + rests[j]
			if cand == syl || cand == "" {
				continue
			}
			dup := false
			for _, ex := range out {
				if ex == cand {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, cand)
			}
		}
	}
	return out
}

// IsPinyinQuery reports whether query should trigger Chinese Pinyin matching in
// track search (OmniSource / library search).
//
// It returns false if query contains SQL LIKE wildcards or path/protocol
// punctuation ('%', '_', '/', '\', ':') so literal SQL escape searches stay
// unaffected, or if query contains no ASCII letters.
func IsPinyinQuery(query string) bool {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" || len(trimmed) > 128 {
		return false
	}
	hasAlpha := false
	for _, r := range trimmed {
		switch r {
		case '%', '_', '/', '\\', ':':
			return false
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			hasAlpha = true
		}
	}
	return hasAlpha
}

// MatchQuery reports whether haystack matches query using case-insensitive
// substring matching as well as Chinese Pinyin matching (initials/简拼, full
// pinyin, mixed full/initial/CJK, polyphones, incremental prefix typing,
// multi-token space-separated queries, and optional Mandarin fuzzy pinyin).
func MatchQuery(haystack, query string, fuzzy bool) bool {
	tokens := strings.Fields(query)
	if len(tokens) == 0 || haystack == "" {
		return false
	}
	hRunes := []rune(haystack)
	lowerHaystack := strings.ToLower(haystack)

	for _, tok := range tokens {
		if !matchToken(haystack, lowerHaystack, hRunes, tok, fuzzy) {
			return false
		}
	}
	return true
}

func isMatchSeparator(r rune) bool {
	switch r {
	case ' ', '\t', '-', '_', '·', '.', ',', '，', '、', '/', '(', ')', '（', '）', '[', ']', '【', '】', '《', '》', '&', '+', '~':
		return true
	}
	return unicode.IsSpace(r)
}

func matchToken(haystack, lowerHaystack string, hRunes []rune, rawTok string, fuzzy bool) bool {
	tokLower := strings.ToLower(rawTok)
	// Strip leading/trailing apostrophes.
	tokLower = strings.Trim(tokLower, "'")
	if tokLower == "" {
		return true
	}
	// Fast path: direct substring match when no syllable separator apostrophe is present.
	if !strings.ContainsRune(tokLower, '\'') && strings.Contains(lowerHaystack, tokLower) {
		return true
	}

	tRunes := []rune(tokLower)
	hLen := len(hRunes)
	tLen := len(tRunes)
	if hLen == 0 || tLen == 0 {
		return false
	}

	// Precompute syllable slices for CJK runes only if the haystack contains CJK.
	hasCJK := false
	for _, r := range hRunes {
		if r >= cjkStart && r <= cjkEnd {
			hasCJK = true
			break
		}
	}
	if !hasCJK {
		// No CJK in haystack; apostrophes don't apply to non-CJK.
		if strings.ContainsRune(tokLower, '\'') {
			return strings.Contains(lowerHaystack, strings.ReplaceAll(tokLower, "'", ""))
		}
		return false
	}

	// Memoized DFS over (hi, ti): each (hi, ti) with ti > 0 is visited at most once
	// across all starting positions, bounding total runtime to O(hLen * tLen).
	cols := tLen + 1
	visited := make([]bool, (hLen+1)*cols)

	var matchFrom func(hi, ti int) bool
	matchFrom = func(hi, ti int) bool {
		// Consume apostrophe syllable boundary markers at rune boundaries.
		for ti < tLen && tRunes[ti] == '\'' {
			ti++
		}
		if ti >= tLen {
			return true
		}
		if hi >= hLen {
			return false
		}
		if ti > 0 {
			idx := hi*cols + ti
			if visited[idx] {
				return false
			}
			visited[idx] = true
		}

		r := hRunes[hi]
		tr := tRunes[ti]

		// 1. Direct character match (CJK, ASCII letters, digits, punctuation).
		if unicode.ToLower(r) == tr {
			if matchFrom(hi+1, ti+1) {
				return true
			}
		}

		// 2. Skip inter-word separators mid-match when adjacent to CJK (e.g. "周杰伦 - 青花瓷" vs "zjlqhc").
		if ti > 0 && isMatchSeparator(r) {
			adjCJK := hi > 0 && IsCJK(hRunes[hi-1])
			if !adjCJK {
				for k := hi + 1; k < hLen; k++ {
					if !isMatchSeparator(hRunes[k]) {
						adjCJK = IsCJK(hRunes[k])
						break
					}
				}
			}
			if adjCJK && matchFrom(hi+1, ti) {
				return true
			}
		}

		// 3. CJK Pinyin match (exact & optional fuzzy).
		if r >= cjkStart && r <= cjkEnd && tr >= 'a' && tr <= 'z' {
			var sylBuf [8]string
			syls := appendRuneSyllables(r, sylBuf[:0])
			if matchCJKAt(syls, tRunes, ti, fuzzy, func(nextTi int) bool {
				return matchFrom(hi+1, nextTi)
			}) {
				return true
			}
		}

		return false
	}

	for startHi := 0; startHi < hLen; startHi++ {
		if matchFrom(startHi, 0) {
			return true
		}
	}
	return false
}

// matchCJKAt attempts to match one CJK rune's syllables against tRunes[ti:] and
// invokes cont(nextTi) for each valid advancement.
func matchCJKAt(syls []string, tRunes []rune, ti int, fuzzy bool, cont func(nextTi int) bool) bool {
	rem := len(tRunes) - ti

	// Track tried nextTi offsets so duplicate lengths across polyphones/variants
	// don't re-invoke cont redundantly.
	var triedMask uint64
	tryNext := func(n int) bool {
		if n <= 0 {
			return false
		}
		if n < 64 {
			bit := uint64(1) << uint(n)
			if triedMask&bit != 0 {
				return false
			}
			triedMask |= bit
		}
		return cont(ti + n)
	}

	matchForm := func(form string, isFuzzy bool) bool {
		fLen := len(form)
		if fLen == 0 {
			return false
		}
		// Match as many ASCII characters of form as match tRunes[ti:].
		matched := 0
		for matched < fLen && matched < rem {
			if tRunes[ti+matched] != rune(form[matched]) {
				break
			}
			matched++
		}
		if matched == 0 {
			return false
		}

		// Full syllable match:
		// For fuzzy variants, require multi-char syllable (>= 2 chars) to avoid
		// noisy single-letter fuzzy false positives in search.
		if matched == fLen && (!isFuzzy || fLen >= 2) {
			if tryNext(fLen) {
				return true
			}
		}

		// Live incremental prefix match at the end of the query token:
		// consumes all remaining characters of the query token.
		if matched == rem && matched < fLen {
			if !isFuzzy || matched >= 2 {
				if tryNext(rem) {
					return true
				}
			}
		}

		if !isFuzzy {
			// Digraph initial (zh, ch, sh) mid-token match (e.g. "zhg" -> 中国).
			if matched >= 2 && (form[0] == 'z' || form[0] == 'c' || form[0] == 's') && form[1] == 'h' {
				if tryNext(2) {
					return true
				}
			}
			// Single-letter initial match (简拼, e.g. "zjl" -> 周杰伦).
			if tryNext(1) {
				return true
			}
		}
		return false
	}

	// Try exact syllables first.
	for _, syl := range syls {
		if matchForm(syl, false) {
			return true
		}
	}

	// Try fuzzy syllable variants when fuzzy is enabled.
	if fuzzy {
		for _, syl := range syls {
			for _, fv := range fuzzyVariants(syl) {
				if matchForm(fv, true) {
					return true
				}
			}
		}
	}

	return false
}
