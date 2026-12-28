package pinyin

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func candTexts(cands []Candidate) []string {
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = c.Text
	}
	return out
}

func findCand(cands []Candidate, text string) (Candidate, int) {
	for i, c := range cands {
		if c.Text == text {
			return c, i
		}
	}
	return Candidate{}, -1
}

func TestIsPinyinQuery(t *testing.T) {
	yes := []string{"zjl", "qhc", "yng", "zjl qhc", "周杰l", "xi'an", "dj", "Omni", "dyrg"}
	for _, q := range yes {
		if !IsPinyinQuery(q) {
			t.Errorf("IsPinyinQuery(%q) = false, want true", q)
		}
	}
	no := []string{"", "   ", "%", "foo%", "a_b", "a/b", `a\b`, "http:8080", "12345", "周杰伦"}
	for _, q := range no {
		if IsPinyinQuery(q) {
			t.Errorf("IsPinyinQuery(%q) = true, want false", q)
		}
	}
}

func TestMatchQuery(t *testing.T) {
	cases := []struct {
		haystack string
		query    string
		fuzzy    bool
		want     bool
	}{
		// Initials (简拼)
		{"周杰伦 - 青花瓷", "zjl", false, true},
		{"周杰伦 - 青花瓷", "qhc", false, true},
		{"电子音乐节", "dzyyj", false, true},
		{"一路向北", "ylxb", false, true},
		{"越南鼓 DJ Mix", "yng", false, true},
		{"原乡鼓 现场版", "yxg", false, true},
		{"抖音热歌 2026", "dyrg", false, true},
		{"车载舞曲 串烧", "czwq", false, true},
		{"司凤 (Extended)", "sf", false, true},

		// Full pinyin
		{"周杰伦", "zhoujielun", false, true},
		{"青花瓷", "qinghuaci", false, true},
		{"越南鼓", "yuenangu", false, true},
		{"原乡鼓", "yuanxianggu", false, true},

		// Mixed full / initial / CJK
		{"周杰伦", "zhoujl", false, true},
		{"青花瓷", "qinghc", false, true},
		{"周杰伦", "周杰l", false, true},
		{"电子音乐节", "电子yyj", false, true},
		{"中国风", "zhgf", false, true},

		// Multi-token space-separated
		{"周杰伦 - 青花瓷", "zjl qhc", false, true},
		{"周杰伦 - 青花瓷", "qhc zjl", false, true},
		{"周杰伦 - 青花瓷", "zjl dx", false, false},

		// Polyphones (乐 -> yue / le)
		{"音乐节", "yyj", false, true},
		{"音乐节", "ylj", false, true},
		{"音乐节", "yinyuejie", false, true},
		{"音乐节", "yinlej", false, true},

		// Live incremental prefix typing
		{"周杰伦", "zhouj", false, true},
		{"青花瓷", "qingh", false, true},
		{"电子音乐节", "dianz", false, true},

		// Syllable boundary apostrophe
		{"西安", "xi'an", false, true},
		{"先", "xi'an", false, false},

		// Fuzzy pinyin: enabled vs disabled
		{"中国", "zongguo", true, true},
		{"中国", "zongguo", false, false},
		{"南京", "lanjing", true, true},
		{"南京", "lanjing", false, false},
		{"福建", "hujian", true, true},
		{"福建", "hujian", false, false},
		{"人民", "lenmin", true, true},
		{"人民", "lenmin", false, false},
		{"苹果", "pinguo", true, true},
		{"苹果", "pinguo", false, false},
		{"女人", "luren", true, true},
		{"女人", "luren", false, false},
		{"旋律", "xvanlv", true, true},
		{"旋律", "xvanlv", false, false},
		{"车载", "cezai", true, true},
		{"车载", "cezai", false, false},
		{"世界", "sijie", true, true},
		{"世界", "sijie", false, false},
		{"新歌", "xingge", true, true},
		{"新歌", "xingge", false, false},
		{"音乐", "yingyue", true, true},
		{"音乐", "yingyue", false, false},

		// Single-letter initials must not produce noisy fuzzy false positives
		{"厉害", "nh", true, false},
		{"", "zjl", true, false},
		{"周杰伦", "", true, false},
	}

	for _, tc := range cases {
		got := MatchQuery(tc.haystack, tc.query, tc.fuzzy)
		if got != tc.want {
			t.Errorf("MatchQuery(%q, %q, fuzzy=%v) = %v, want %v", tc.haystack, tc.query, tc.fuzzy, got, tc.want)
		}
	}
}

func TestIMEFullPinyinAndSentence(t *testing.T) {
	eng := NewEngine("")

	// Basic exact phrase + preedit formatting
	res := eng.Query("nihao", QueryOptions{Limit: 12})
	if res.Preedit != "ni'hao" {
		t.Fatalf("preedit(nihao) = %q, want %q", res.Preedit, "ni'hao")
	}
	if len(res.Candidates) == 0 || res.Candidates[0].Text != "你好" || res.Candidates[0].Consumed != 5 {
		t.Fatalf("Query(nihao) top = %+v", res.Candidates)
	}

	// Apostrophe separator: xi'an -> 西安 #1; xian -> 先 #1 and 西安 present
	res = eng.Query("xi'an", QueryOptions{Limit: 12})
	if len(res.Candidates) == 0 || res.Candidates[0].Text != "西安" || res.Candidates[0].Consumed != 5 {
		t.Fatalf("Query(xi'an) = %+v", res.Candidates)
	}
	res = eng.Query("xian", QueryOptions{Limit: 24})
	if _, idx := findCand(res.Candidates, "先"); idx < 0 || idx > 2 {
		t.Fatalf("Query(xian) missing 先 near top: %v", candTexts(res.Candidates))
	}
	if _, idx := findCand(res.Candidates, "西安"); idx < 0 {
		t.Fatalf("Query(xian) missing 西安: %v", candTexts(res.Candidates))
	}

	// Long sentence Viterbi composition
	rawSent := "woxiangtingzhoujielundeqinghuaci"
	res = eng.Query(rawSent, QueryOptions{Limit: 12})
	if len(res.Candidates) == 0 || res.Candidates[0].Text != "我想听周杰伦的青花瓷" || res.Candidates[0].Consumed != len(rawSent) {
		t.Fatalf("Query(%q) top = %+v", rawSent, res.Candidates[:min(5, len(res.Candidates))])
	}

	// Partial-prefix commit (consumed count leaves remaining buffer cleanly)
	for _, tc := range []struct {
		raw      string
		wantText string
		wantCons int
		wantRem  string
	}{
		{"nihaoshijie", "你好", 5, "shijie"},
		{"ni haoshijie", "你好", 6, "shijie"},
		{"ni'haoshijie", "你好", 6, "shijie"},
	} {
		r := eng.Query(tc.raw, QueryOptions{Limit: 16})
		cand, idx := findCand(r.Candidates, tc.wantText)
		if idx < 0 {
			t.Fatalf("Query(%q) missing partial candidate %q: %+v", tc.raw, tc.wantText, r.Candidates)
		}
		if cand.Consumed != tc.wantCons {
			t.Fatalf("Query(%q) %q consumed = %d, want %d", tc.raw, tc.wantText, cand.Consumed, tc.wantCons)
		}
		rem := tc.raw[cand.Consumed:]
		if rem != tc.wantRem {
			t.Fatalf("Query(%q) remaining = %q, want %q", tc.raw, rem, tc.wantRem)
		}
		r2 := eng.Query(rem, QueryOptions{Limit: 8})
		if len(r2.Candidates) == 0 || r2.Candidates[0].Text != "世界" {
			t.Fatalf("Query(%q) after partial commit = %+v", rem, r2.Candidates)
		}
	}

	// Live prefix completion while typing
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"zhoujie", "周杰伦"},
		{"qinghua", "青花瓷"},
		{"douyin", "抖音热歌"},
	} {
		r := eng.Query(tc.raw, QueryOptions{Limit: 16})
		if _, idx := findCand(r.Candidates, tc.want); idx < 0 {
			t.Errorf("Query(%q) missing live prefix prediction %q: %v", tc.raw, tc.want, candTexts(r.Candidates))
		}
	}
}

func TestIMEInitialsMixedAndDJTerms(t *testing.T) {
	eng := NewEngine("")

	topCases := []struct {
		query string
		want  string
	}{
		{"zjl", "周杰伦"},
		{"qhc", "青花瓷"},
		{"nh", "你好"},
		{"yng", "越南鼓"},
		{"yxg", "原乡鼓"},
		{"dyrg", "抖音热歌"},
		{"czwq", "车载舞曲"},
		{"sf", "司凤"},
		{"ylxb", "一路向北"},
		{"yyj", "音乐节"},
	}
	for _, tc := range topCases {
		res := eng.Query(tc.query, QueryOptions{Limit: 12})
		if len(res.Candidates) == 0 || res.Candidates[0].Text != tc.want {
			t.Errorf("Query(%q) top = %v, want %q at #1", tc.query, candTexts(res.Candidates[:min(5, len(res.Candidates))]), tc.want)
		}
	}

	// Mixed full+initial & initial prefix completion
	mixedCases := []struct {
		query string
		want  string
	}{
		{"zhoujl", "周杰伦"},
		{"qinghc", "青花瓷"},
		{"zhongg", "中国"},
		{"zhg", "中国"},
		{"yuenang", "越南鼓"},
		{"ylx", "一路向北"},
		{"zhouj", "周杰伦"},
	}
	for _, tc := range mixedCases {
		res := eng.Query(tc.query, QueryOptions{Limit: 16})
		if _, idx := findCand(res.Candidates, tc.want); idx < 0 || idx > 4 {
			t.Errorf("Query(%q) want %q in top 5, got %v", tc.query, tc.want, candTexts(res.Candidates[:min(8, len(res.Candidates))]))
		}
	}
}

func TestIMEFuzzyPinyin(t *testing.T) {
	eng := NewEngine("")

	fuzzyCases := []struct {
		query string
		want  string
	}{
		{"zongguo", "中国"},
		{"lanjing", "南京"},
		{"hujian", "福建"},
		{"lenmin", "人民"},
		{"pinguo", "苹果"},
		{"nuren", "女人"},
		{"cezai", "车载"},
		{"sijie", "世界"},
		{"jingbaowuqu", "劲爆舞曲"},
	}

	for _, tc := range fuzzyCases {
		on := eng.Query(tc.query, QueryOptions{Fuzzy: true, Correct: true, Limit: 16})
		cand, idx := findCand(on.Candidates, tc.want)
		if idx < 0 || idx > 4 {
			t.Errorf("Query(%q, fuzzy=true) want %q in top 5, got %v", tc.query, tc.want, candTexts(on.Candidates[:min(8, len(on.Candidates))]))
		} else if cand.Kind != "fuzzy" {
			t.Errorf("Query(%q, fuzzy=true) %q kind = %q, want fuzzy", tc.query, tc.want, cand.Kind)
		}

		off := eng.Query(tc.query, QueryOptions{Fuzzy: false, Correct: false, Limit: 16})
		if _, offIdx := findCand(off.Candidates, tc.want); offIdx >= 0 {
			t.Errorf("Query(%q, fuzzy=false) unexpectedly returned fuzzy candidate %q: %v", tc.query, tc.want, candTexts(off.Candidates))
		}
	}

	// Exact matches must always rank ahead of fuzzy matches when Fuzzy is true.
	for _, tc := range []struct {
		query     string
		wantExact string
	}{
		{"zhongguo", "中国"},
		{"nanjing", "南京"},
		{"fujian", "附件"},
	} {
		res := eng.Query(tc.query, QueryOptions{Fuzzy: true, Correct: true, Limit: 16})
		if len(res.Candidates) == 0 || res.Candidates[0].Text != tc.wantExact || res.Candidates[0].Kind != "exact" {
			t.Errorf("Query(%q, fuzzy=true) exact match not #1: %+v", tc.query, res.Candidates[:min(5, len(res.Candidates))])
		}
	}
}

func TestIMETypoCorrection(t *testing.T) {
	eng := NewEngine("")

	cases := []struct {
		typo          string
		wantText      string
		wantCorrected string
	}{
		// Adjacent transpositions
		{"nihoa", "你好", "nihao"},
		{"zhnogguo", "中国", "zhongguo"},
		{"xieixe", "谢谢", "xiexie"},
		// QWERTY adjacent-key substitutions
		{"nihap", "你好", "nihao"},
		{"nijsi", "你好", "nihao"},
		{"zhpu", "周", "zhou"},
		{"xiexir", "谢谢", "xiexie"},
		{"qinghuaco", "青花瓷", "qinghuaci"},
		// Duplicate & dropped letters
		{"niihao", "你好", "nihao"},
		{"zhonggu", "中国", "zhongguo"},
	}

	for _, tc := range cases {
		res := eng.Query(tc.typo, QueryOptions{Fuzzy: true, Correct: true, Limit: 12})
		if len(res.Candidates) == 0 || res.Candidates[0].Text != tc.wantText {
			t.Errorf("Query(%q, correct=true) top = %+v, want %q", tc.typo, res.Candidates[:min(5, len(res.Candidates))], tc.wantText)
			continue
		}
		if res.Corrected != tc.wantCorrected {
			t.Errorf("Query(%q, correct=true) Corrected = %q, want %q", tc.typo, res.Corrected, tc.wantCorrected)
		}
	}

	// With Correct=false, typos must not produce a Corrected hint or corrected candidates.
	off := eng.Query("nihoa", QueryOptions{Fuzzy: false, Correct: false, Limit: 12})
	if off.Corrected != "" {
		t.Errorf("Query(nihoa, correct=false) Corrected = %q, want empty", off.Corrected)
	}
	if _, idx := findCand(off.Candidates, "你好"); idx >= 0 {
		t.Errorf("Query(nihoa, correct=false) unexpectedly corrected to 你好")
	}
}

func TestIMEPredict(t *testing.T) {
	eng := NewEngine("")

	cases := []struct {
		prev string
		want []string
	}{
		{"周杰", []string{"伦"}},
		{"青花", []string{"瓷"}},
		{"周杰伦", []string{"青花瓷", "稻香", "晴天"}},
		{"抖音", []string{"热歌", "热搜", "舞曲"}},
		{"车载", []string{"舞曲", "串烧"}},
		{"电音", []string{"舞曲", "混音"}},
		{"越南", []string{"鼓"}},
		{"原乡", []string{"鼓"}},
		{"独家", []string{"版", "舞曲", "混音"}},
		{"劲爆", []string{"舞曲", "电音"}},
		{"电子", []string{"音乐", "舞曲"}},
		{"中国", []string{"人"}},
		{"你好", []string{"吗", "世界"}},
	}

	for _, tc := range cases {
		preds := eng.Predict(tc.prev, 16)
		for _, w := range tc.want {
			if !slices.Contains(preds, w) {
				t.Errorf("Predict(%q) = %v, missing %q", tc.prev, preds, w)
			}
		}
	}

	if empty := eng.Predict("", 8); empty == nil || len(empty) != 0 {
		t.Errorf("Predict('') = %#v, want empty non-nil slice", empty)
	}
}

func TestIMEUserMemoryPromotionAndPersistence(t *testing.T) {
	dictPath := filepath.Join(t.TempDir(), "ime-user-dict.json")
	eng := NewEngine(dictPath)

	// (a) Selecting a non-#1 candidate promotes it to #1 for BOTH full pinyin and 简拼.
	beforeFull := eng.Query("fujian", QueryOptions{Limit: 10})
	if len(beforeFull.Candidates) < 2 || beforeFull.Candidates[0].Text != "附件" {
		t.Fatalf("baseline Query(fujian) = %v, want 附件 at #1", candTexts(beforeFull.Candidates))
	}
	beforeAbbr := eng.Query("dj", QueryOptions{Limit: 10})
	if len(beforeAbbr.Candidates) < 2 || beforeAbbr.Candidates[0].Text != "大家" {
		t.Fatalf("baseline Query(dj) = %v, want 大家 at #1", candTexts(beforeAbbr.Candidates))
	}

	eng.Commit("福建", "fu jian", "")
	eng.Commit("独家", "", "") // auto-derive pinyin + initials from Unihan table

	afterFull := eng.Query("fujian", QueryOptions{Limit: 10})
	if len(afterFull.Candidates) == 0 || afterFull.Candidates[0].Text != "福建" || afterFull.Candidates[0].Kind != "user" {
		t.Fatalf("after Commit(福建), Query(fujian) = %+v, want 福建 at #1", afterFull.Candidates[:min(5, len(afterFull.Candidates))])
	}
	afterFJ := eng.Query("fj", QueryOptions{Limit: 10})
	if len(afterFJ.Candidates) == 0 || afterFJ.Candidates[0].Text != "福建" {
		t.Fatalf("after Commit(福建), Query(fj) = %+v, want 福建 at #1", afterFJ.Candidates[:min(5, len(afterFJ.Candidates))])
	}
	afterDJ := eng.Query("dj", QueryOptions{Limit: 10})
	if len(afterDJ.Candidates) == 0 || afterDJ.Candidates[0].Text != "独家" {
		t.Fatalf("after Commit(独家), Query(dj) = %+v, want 独家 at #1", afterDJ.Candidates[:min(5, len(afterDJ.Candidates))])
	}

	// (b) Higher selection count beats lower selection count.
	eng.Commit("附件", "fu jian", "")
	eng.Commit("附件", "fu jian", "")
	ranked := eng.Query("fujian", QueryOptions{Limit: 10})
	if len(ranked.Candidates) < 2 || ranked.Candidates[0].Text != "附件" || ranked.Candidates[1].Text != "福建" {
		t.Fatalf("count ranking Query(fujian) = %v, want [附件, 福建, ...]", candTexts(ranked.Candidates[:min(5, len(ranked.Candidates))]))
	}

	// (c) Custom user-composed phrase (自造词) not in base lexicon surfaces via full, mixed, and 简拼.
	eng.Commit("老柯电音", "lao ke dian yin", "")
	for _, q := range []string{"laokedianyin", "lkdy", "laokedy"} {
		r := eng.Query(q, QueryOptions{Limit: 10})
		if len(r.Candidates) == 0 || r.Candidates[0].Text != "老柯电音" {
			t.Fatalf("custom phrase Query(%q) = %+v, want 老柯电音 at #1", q, r.Candidates[:min(5, len(r.Candidates))])
		}
	}

	// (d) Bigram prediction promotes frequently chosen next-words to #1.
	eng.Commit("晴天", "qing tian", "周杰伦")
	eng.Commit("稻香", "dao xiang", "周杰伦")
	eng.Commit("稻香", "dao xiang", "周杰伦")
	eng.Commit("稻香", "dao xiang", "周杰伦")
	preds := eng.Predict("周杰伦", 8)
	if len(preds) < 2 || preds[0] != "稻香" || preds[1] != "晴天" {
		t.Fatalf("user bigram Predict(周杰伦) = %v, want [稻香, 晴天, ...]", preds)
	}

	// Restart persistence: a fresh Engine reading the same JSON file keeps all learned rankings.
	restarted := NewEngine(dictPath)
	rFull := restarted.Query("fujian", QueryOptions{Limit: 10})
	if len(rFull.Candidates) < 2 || rFull.Candidates[0].Text != "附件" || rFull.Candidates[1].Text != "福建" {
		t.Fatalf("restarted Query(fujian) = %v, want [附件, 福建, ...]", candTexts(rFull.Candidates))
	}
	for _, q := range []string{"laokedianyin", "lkdy"} {
		rCustom := restarted.Query(q, QueryOptions{Limit: 10})
		if len(rCustom.Candidates) == 0 || rCustom.Candidates[0].Text != "老柯电音" {
			t.Fatalf("restarted custom Query(%q) = %+v, want 老柯电音 at #1", q, rCustom.Candidates)
		}
	}
	rDJ := restarted.Query("dj", QueryOptions{Limit: 10})
	if len(rDJ.Candidates) == 0 || rDJ.Candidates[0].Text != "独家" {
		t.Fatalf("restarted Query(dj) = %+v, want 独家 at #1", rDJ.Candidates)
	}
	rPreds := restarted.Predict("周杰伦", 8)
	if len(rPreds) < 2 || rPreds[0] != "稻香" || rPreds[1] != "晴天" {
		t.Fatalf("restarted Predict(周杰伦) = %v, want [稻香, 晴天, ...]", rPreds)
	}
}

func TestIMEConcurrencyAndLatency(t *testing.T) {
	dictPath := filepath.Join(t.TempDir(), "concurrent-dict.json")
	eng := NewEngine(dictPath)
	// Warm up shared lexicon once.
	_ = eng.Query("nihao", QueryOptions{Fuzzy: true, Correct: true})

	queries := []string{
		"nihao",
		"woxiangtingzhoujielundeqinghuaci",
		"zjl",
		"yng",
		"dyrg",
		"zhoujl",
		"lanjing",
		"nihoa",
		"nijsi",
		"qinghuaco",
	}

	// Check individual query latency (generous 50ms ceiling under -race; real non-race is <2ms).
	for _, q := range queries {
		start := time.Now()
		res := eng.Query(q, QueryOptions{Fuzzy: true, Correct: true, Limit: 24})
		dur := time.Since(start)
		if len(res.Candidates) == 0 {
			t.Errorf("Query(%q) returned 0 candidates", q)
		}
		if dur > 50*time.Millisecond {
			t.Errorf("Query(%q) took %v (> 50ms under race)", q, dur)
		}
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				q := queries[(id+i)%len(queries)]
				if res := eng.Query(q, QueryOptions{Fuzzy: true, Correct: true, Limit: 16}); len(res.Candidates) == 0 || len(res.Candidates) > 16 {
					t.Errorf("concurrent Query(%q) returned %d candidates", q, len(res.Candidates))
				}
				if preds := eng.Predict("抖音", 8); len(preds) == 0 || len(preds) > 8 {
					t.Errorf("concurrent Predict returned %d suggestions", len(preds))
				}
				if i%5 == 0 {
					eng.Commit("越南鼓", "yue nan gu", "抖音")
				}
			}
		}(g)
	}
	wg.Wait()
	// Six writers make four commits each. The last write must include them all.
	for name, e := range map[string]*Engine{"memory": eng, "reloaded": NewEngine(dictPath)} {
		word := e.userByKey[userWordKey("越南鼓", normalizePinyin("yue nan gu"))]
		pair := e.userBigrams["抖音"]["越南鼓"]
		if word == nil || word.Count != 24 || pair == nil || pair.Count != 24 {
			t.Errorf("%s: lost concurrent commits: word=%+v pair=%+v", name, word, pair)
		}
	}
}

func TestIMEUserDictSaveOrder(t *testing.T) {
	for _, order := range []string{"older-first", "newer-first"} {
		t.Run(order, func(t *testing.T) {
			// Force rename to fail so both revisions remain pending. Then replay
			// their save requests in a known order without relying on scheduling.
			path := filepath.Join(t.TempDir(), "ime-user-dict.json")
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			e := NewEngine(path)
			e.Commit("福建", "fu jian", "")
			first := e.dictRevision
			e.Commit("福建", "fu jian", "")
			second := e.dictRevision
			if first == 0 || first >= second || e.savedRevision != 0 {
				t.Fatalf("pending revisions %d, %d; saved=%d after failed rename", first, second, e.savedRevision)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			latest := second
			if order == "newer-first" {
				first, second = second, first
			}
			e.saveUserDict(first)
			before, err := os.Stat(path)
			if err != nil || e.savedRevision != latest {
				t.Fatalf("first retry must save revision %d, got %d: %v", latest, e.savedRevision, err)
			}
			e.saveUserDict(second)
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) || e.savedRevision != latest {
				t.Fatalf("redundant save replaced revision %d: saved=%d err=%v", latest, e.savedRevision, err)
			}
			word := NewEngine(path).userByKey[userWordKey("福建", normalizePinyin("fu jian"))]
			if word == nil || word.Count != 2 {
				t.Fatalf("reloaded entry = %+v, want both commits", word)
			}
		})
	}
}

func BenchmarkIMEQueryFull(b *testing.B) {
	eng := NewEngine("")
	_ = eng.Query("nihao", QueryOptions{Fuzzy: true, Correct: true})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.Query("woxiangtingzhoujielundeqinghuaci", QueryOptions{Fuzzy: true, Correct: true, Limit: 24})
	}
}

func BenchmarkIMEQueryInitials(b *testing.B) {
	eng := NewEngine("")
	_ = eng.Query("zjl", QueryOptions{Fuzzy: true, Correct: true})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.Query("dyrg", QueryOptions{Fuzzy: true, Correct: true, Limit: 24})
	}
}

func BenchmarkIMEQueryTypo(b *testing.B) {
	eng := NewEngine("")
	_ = eng.Query("nihoa", QueryOptions{Fuzzy: true, Correct: true})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.Query("zhnogguo", QueryOptions{Fuzzy: true, Correct: true, Limit: 24})
	}
}

func BenchmarkMatchQuery(b *testing.B) {
	haystack := strings.Repeat("周杰伦 - 青花瓷 (电子音乐节 现场版) ", 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = MatchQuery(haystack, "zjl qhc", true)
	}
}
