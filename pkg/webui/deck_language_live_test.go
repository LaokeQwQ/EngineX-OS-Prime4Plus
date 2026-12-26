package webui

import (
	"os"
	"strings"
	"testing"
)

// The Web Console's Deck language row. Since the 5.4.0.4 r2 language work the deck follows lang= live: the pack's
// UI poll sets scLang and every EngineX text follows it, and the deck's own Settings > Device > Language row sends
// lang= with no restart. Only the Ultra pack bakes its language, so only there does the console still ask for an
// Engine restart. Fails on the page that said "Restarts Engine and stops playback." in every language and always
// confirmed and sent restart=1 with a language change.
func TestConsoleDeckLanguageSwitchesLive(t *testing.T) {
	page, err := assets.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(page)
	m := strings.Index(html, "\ndeckLangSub:['")
	if m < 0 {
		t.Fatal("no deckLangSub translation row in index.html")
	}
	row := html[m+len("\ndeckLangSub:['"):]
	row = row[:strings.Index(row, "'],\n")]
	texts := strings.Split(row, "','")
	if len(texts) != 4 {
		t.Fatalf("deckLangSub: %d languages, want 4 (en, zh-Hans, zh-Hant, es): %q", len(texts), row)
	}
	// Each language says it switches without a restart, and names the restart only for Ultra mode.
	live := []struct{ lang, noRestart, ultra string }{
		{"en", "without restarting Engine", "In Ultra mode"},
		{"zh-Hans", "不重启 Engine", "极速模式下"},
		{"zh-Hant", "不重新啟動 Engine", "極速模式下"},
		{"es", "sin reiniciar Engine", "En modo Ultra"},
	}
	for i, want := range live {
		got := texts[i]
		if !strings.Contains(got, want.noRestart) || !strings.Contains(got, want.ultra) {
			t.Errorf("deckLangSub %s = %q, want it to say %q and %q", want.lang, got, want.noRestart, want.ultra)
		}
		// The old text led with the restart; the restart is now only the Ultra clause after it.
		if strings.Index(got, want.ultra) < strings.Index(got, want.noRestart) {
			t.Errorf("deckLangSub %s = %q: the live switch must come first", want.lang, got)
		}
	}
	for _, old := range []string{"Restarts Engine and stops playback.", "重启 Engine 并停止播放。", "重新啟動 Engine 並停止播放。", "Reinicia Engine y detiene la reproducción."} {
		if strings.Contains(row, "'"+old) || strings.HasPrefix(row, old) {
			t.Errorf("deckLangSub still says %q", old)
		}
	}
	// The row's own segment handler: lang= alone, no confirm and no restart=1, unless the deck runs the Ultra pack.
	i := strings.Index(html, "let q=g.dataset.seg+'='+value;")
	if i < 0 {
		t.Fatal("no segment send handler in index.html")
	}
	send := html[i : i+strings.Index(html[i:], "showUI(")]
	if !strings.Contains(send, "if(g.dataset.seg==='lang'&&lastUI&&lastUI.performanceMode==='ultra'){if(!await confirm(t('restartAsk'),'perfRestart')){look();return}q+='&restart=1'}") {
		t.Errorf("the language change must confirm and restart only in Ultra mode: %s", send)
	}
	if strings.Contains(send, "if(g.dataset.seg==='lang'){") {
		t.Errorf("the language change still asks for a restart in every mode: %s", send)
	}
	// The deck's own Language row (build_packs.py LANGUAGE_ENTRY) is the same switch: it sends lang= and nothing else.
	b, err := os.ReadFile("../../tools/ui-mod/build_packs.py")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	head := "LANGUAGE_ENTRY = \"\"\""
	at := strings.Index(src, head)
	if at < 0 {
		t.Fatal("no LANGUAGE_ENTRY in build_packs.py")
	}
	entry := src[at+len(head):]
	entry = entry[:strings.Index(entry, "\"\"\"")]
	if !strings.Contains(entry, `root.scCall("lang=" + ids[index])`) || strings.Contains(entry, "restart") {
		t.Errorf("the deck's Language row is no longer a plain live lang= call:\n%s", entry)
	}
	if !strings.Contains(src, "if (v.language) scLang = v.language") {
		t.Error("the pack no longer takes the language from its UI poll (scApply)")
	}
}
