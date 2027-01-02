"""The website's home page and the three READMEs introduce EngineX OS with one text (docs/site/intro.js).

These tests fail when a README, docs/llms*.txt or the no-JavaScript part of docs/index.html differs from it, when a
language is missing, when a picture or clip it names does not exist, and when its model table says something else than
the code.
"""

import json
import pathlib
import re
import shutil
import subprocess
import sys
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO_ROOT / "tools/site"))
import readme_intro  # noqa: E402

VIDEOS = REPO_ROOT / "docs/assets/videos"
SHOTS = REPO_ROOT / "docs/assets/screenshots"
LANG_DIRS = ("en", "zh-CN", "zh-TW")
CONTENT = (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")

# The names of the model table and the file prefix that the code uses for the same unit.
PREFIX = {
    "SC5000": "SC5000", "SC5000M": "SC5000M", "SC6000": "SC6000", "SC6000M": "SC6000M", "PRIME 4": "PRIME4",
    "PRIME 2": "PRIME2", "PRIME GO": "PRIMEGO", "Mixstream Pro": "MIXSTREAMPRO", "SC LIVE 4": "SCLIVE4",
    "SC LIVE 2": "SCLIVE2", "PRIME 4+": "PRIME4PLUS", "PRIME GO+": "PRIMEGOPLUS", "Mixstream Pro+": "MIXSTREAMPROPLUS",
    "Mixstream Pro Go": "MIXSTREAMPROGO", "PRIME 4 G2": "PRIME4G2", "SYSTEM ONE": "SYSTEMONE",
}


def go_set(text, name):
    body = re.search(rf"var {name} = map\[string\]bool\{{(.*?)\}}", text, re.S).group(1)
    return set(re.findall(r'"(\w+)":\s*true', body))


def translations(node, path="intro"):
    """Every {s, t, e} of the introduction with its place."""
    if isinstance(node, dict):
        if {"s", "t", "e"} & set(node) and all(isinstance(v, str) for v in node.values()) and path.split(".")[-1] != "q":
            yield path, node
        else:
            for k, v in node.items():
                yield from translations(v, f"{path}.{k}")
    elif isinstance(node, list):
        for i, v in enumerate(node):
            yield from translations(v, f"{path}[{i}]")


class SiteIntroSyncTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.intro = readme_intro.load()
        cls.sections = set(re.findall(r'(?m)^      id: "([a-z]+)",$', CONTENT))

    def test_support_leads_to_the_same_places_everywhere(self):
        """GitHub's Sponsor button, the website and the READMEs: one Ko-fi page, and every card has its picture. A README can show no form, so its links open the
        website with the panel; Ko-fi's page itself is one tap further in there."""
        ways = {w["id"]: w for w in self.intro["support"]["give"]["ways"]}
        self.assertEqual(list(ways), ["kofi", "wechat", "binance"])
        page = ways["kofi"]["href"]
        self.assertEqual(page.rsplit("/", 1)[0], "https://ko-fi.com")
        funding = (REPO_ROOT / ".github/FUNDING.yml").read_text(encoding="utf-8")
        self.assertIn("\nko_fi: " + page.rsplit("/", 1)[1] + "\n", funding)
        self.assertIn("https://enginexdj.com/#support", funding)
        for way in ways.values():
            self.assertTrue((REPO_ROOT / "docs/assets/support" / way["code"]).is_file(), way["code"])
            for lang in LANG_DIRS:
                self.assertTrue((REPO_ROOT / "docs/assets/support" / lang / (way["id"] + ".png")).is_file(), (lang, way["id"]))
        for name in readme_intro.READMES:
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            self.assertEqual(len(re.findall(r'href="https://enginexdj\.com/\?lang=[ste]#support"', text)), 2, name)  # the button on top and the card below
            self.assertEqual(len(re.findall(r'href="https://enginexdj\.com/\?lang=[ste]#support/wechat"', text)), 1, name)
            self.assertIn(f'href="{ways["binance"]["href"]}"', text, name)

    def test_nothing_of_kofi_is_loaded_before_somebody_opens_the_panel(self):
        """The form stands in a frame inside our page (the maintainer, 2026-12-26). The frame is made when the panel opens on its tab, never with the page, there is no
        script from anywhere else, and a link to Ko-fi's page stands beside the form: a browser may keep it out of a frame."""
        read = lambda f: (REPO_ROOT / "docs" / f).read_text(encoding="utf-8")
        page, give, app = read("index.html"), read("site/give.js"), read("site/app.js")
        site = page + "".join(read(f"site/{f}.js") for f in ("home", "app", "intro", "content", "mods", "give"))
        self.assertNotIn("<iframe", site)
        self.assertNotRegex(site, r"<script[^>]+src=\"https?://")
        self.assertNotRegex(page, r"<link[^>]+ko-fi")  # no early connection either
        self.assertEqual(site.count('createElement("iframe")'), 1)
        show = give[give.index("  function show(id) {"):give.index("  function open(id) {")]
        self.assertIn('if (tab === "kofi" && !form) ask();', show)
        self.assertEqual(len(re.findall(r"\bask\(\)", give)), 2)   # itself and the tab
        self.assertEqual(len(re.findall(r"\bfill\(\)", give)), 2)  # itself and the picture that came
        self.assertRegex(show, r'function fill\(\) \{\s+form = document\.createElement\("iframe"\);')
        self.assertEqual(len(re.findall(r"\bshow\(", give)), 4)  # itself, open(), a tab, an arrow key
        self.assertIn('$(".gb-foot a").href = way.kofi.href', give)
        order = [page.index(f'<script src="site/{n}.js?v=') for n in ("intro", "home", "give", "app")]
        self.assertEqual(order, sorted(order))
        self.assertIn('window.EXGive.open(give[1])', app)  # #support and #support/wechat, the addresses on GitHub
        for word in ("form", "wait", "fine", "page", "check", "window", "wechat", "binance", "binance_open", "copy", "copied", "close"):
            self.assertIn(f"P.{word}", give, word)
            self.assertIn(word, self.intro["support"]["give"]["panel"])

    @unittest.skipUnless(shutil.which("node"), "node is not here")
    def test_a_security_check_of_kofi_is_answered_with_a_button(self):
        """29 December 2026: Ko-fi put a security check in front of its whole site. A browser does not show that inside another page, so the panel said "ko-fi.com
        refused to connect", and a page is not told. A picture of Ko-fi's meets the same check: the frame is made only when it comes."""
        give = (REPO_ROOT / "docs/site/give.js").read_text(encoding="utf-8")
        part = give[give.index("  function foot() {"):give.index("  function open(id) {")]
        self.assertRegex(give, r'const SMALL = "https://ko-fi\.com/img/[\w./]+"')
        run = """
const part = PART; const later = []; let frames = [], pictures = [];
const el = (o) => Object.assign({ hidden: false, classList: { add() {} }, append(x) { frames.push(x); } }, o);
const has = { ".gb-check": el({ hidden: true }), ".gb-foot": el({}), ".gb-foot a": el({}), "#gb-p-kofi": el({}) };
const make = () => new Function("$", "document", "Image", "setTimeout", "clearTimeout", "say", "P", "FORM", "SMALL",
  "let tab = 'kofi', form = null, asked = null;" + part + "; return { show: () => { if (tab === 'kofi' && !form) ask(); } };")(
  (s) => has[s], { createElement: () => ({ addEventListener() {} }) }, class { constructor() { pictures.push(this); } },
  (f) => later.push(f), (n) => { later[n - 1] = null; }, () => "", {}, "FORM", "SMALL");
const now = () => [frames.length, has[".gb-check"].hidden, has[".gb-foot a"].hidden]; const out = [];
let p = make();
p.show(); p.show(); out.push(pictures.length, now());                              // asked once, nothing to see yet
pictures[0].onerror(); out.push(now());                                            // the check: a button, no frame, one link
p.show(); pictures[1].onload(); out.push(now(), frames[0].src); p.show(); out.push(pictures.length); // opened again, the check is over: the form, and it stays
frames = []; pictures = []; later.length = 0; has[".gb-check"].hidden = true; p = make();
p.show(); later[0](); out.push(now()); pictures[0].onload(); out.push(now());      // no answer at all, and one that comes too late
console.log(JSON.stringify(out));
""".replace("PART", json.dumps(part))
        got = json.loads(subprocess.run(["node", "-e", run], capture_output=True, text=True, check=True).stdout)
        self.assertEqual(got, [1, [0, True, False], [0, False, True], [1, True, False], "FORM", 2, [0, False, True], [0, False, True]])

    def test_readmes_llms_and_noscript_are_written_from_the_same_text(self):
        for name, want in readme_intro.build().items():
            have = (REPO_ROOT / name).read_text(encoding="utf-8")
            self.assertEqual(have, want, f"{name} differs from docs/site/intro.js: run python3 tools/site/readme_intro.py")

    def test_a_changed_sentence_is_noticed_in_every_language(self):
        for name, lang in readme_intro.READMES.items():
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            i = readme_intro.Intro(self.intro, readme_intro.version(), lang)
            for f in self.intro["features"]:
                self.assertIn(i.t(f["d"]), text, name)
            for x in self.intro["what"]["items"]:
                self.assertIn(i.t(x["d"]), text, name)
            broken = json.loads(json.dumps(self.intro))
            broken["features"][0]["d"][lang] += " x"
            self.assertNotEqual(readme_intro.Intro(broken, i.v, lang).readme(), i.readme())

    def test_the_home_page_draws_itself_from_the_same_text(self):
        html = (REPO_ROOT / "docs/index.html").read_text(encoding="utf-8")
        order = [html.index(f'<script src="site/{n}.js?v=') for n in ("content", "intro", "home", "app")]
        self.assertEqual(order, sorted(order))
        home = (REPO_ROOT / "docs/site/home.js").read_text(encoding="utf-8")
        for part in ("tagline", "lead", "what", "features", "measured", "all", "models", "news", "install", "support"):
            self.assertRegex(home, rf"\bI\.{part}\b", f"home.js does not show {part}")

    def test_every_text_exists_in_three_languages(self):
        found = list(translations(self.intro))
        self.assertGreater(len(found), 150)
        for path, node in found:
            self.assertEqual(set(node), {"s", "t", "e"}, path)
            for lang, text in node.items():
                self.assertTrue(text.strip(), f"{path}.{lang} is empty")
                self.assertEqual(text.count("`") % 2, 0, f"{path}.{lang}: odd number of `")
                self.assertNotRegex(text, r"#\d", f"{path}.{lang}: issue number")
            self.assertEqual(node["s"].count("{v}"), node["e"].count("{v}"), path)
            self.assertEqual(node["t"].count("{v}"), node["e"].count("{v}"), path)
        for lang, groups in ((l, self.intro["all"]["groups"]) for l in "ste"):
            for g in groups:
                texts = [x[lang] for x in g["items"]]
                self.assertEqual(len(texts), len(set(texts)), f"{lang}: a line twice in {g['t'][lang]}")

    def test_pictures_and_recordings_exist(self):
        recordings = self.intro["recordings"]
        for name in recordings:
            for ext in ("mp4", "jpg", "webp"):
                self.assertTrue((VIDEOS / f"{name}.{ext}").is_file(), f"docs/assets/videos/{name}.{ext} is missing")
            self.assertLessEqual((VIDEOS / f"{name}.mp4").stat().st_size, 6_500_000, name)
        if VIDEOS.is_dir():
            here = {p.stem for p in VIDEOS.iterdir() if p.suffix in (".mp4", ".webp", ".jpg")}
            self.assertEqual(here, set(recordings), "clips in docs/assets/videos and in intro.js")
        self.assertTrue((REPO_ROOT / self.intro["banner"]).is_file())
        self.assertEqual((VIDEOS / "startup.mp4").read_bytes(),
                         (REPO_ROOT / "tools/ui-mod/icons/splash/clips/prime4plus-start.mp4").read_bytes())
        self.assertLessEqual(len(self.intro["moving_on_github"]), 5, "GitHub: at most five moving pictures")
        for f in [self.intro["hero"]] + self.intro["features"]:
            for d in LANG_DIRS:
                self.assertTrue((SHOTS / d / f["shot"]).is_file(), f"{d}/{f['shot']} is missing")

    def test_every_icon_and_script_the_pages_name_exists(self):
        docs = REPO_ROOT / "docs"
        page = (docs / "index.html").read_text(encoding="utf-8")
        named = re.findall(r'(?:href|src|content)="(?:https://enginexdj\.com/|/)?((?:site|assets)[\w./-]+)(?:\?v=\d+)?"', page)
        named += re.findall(r"(site/header-mark-\d+\.png)", page)
        named += re.findall(r'"/(site/[\w./-]+)', (docs / "404.html").read_text(encoding="utf-8"))
        # Shared previews must come from this fork, not an upstream copy of the mark.
        social = "https://raw.githubusercontent.com/LaokeQwQ/EngineX-OS-Prime4Plus/main/docs/assets/social.png"
        self.assertEqual(page.count(social + "?v="), 2)
        named.append("assets/social.png")
        # A cached manifest must not bring back the old icons. Its paths should also resolve
        # when the guide is hosted in a subdirectory instead of at the site root.
        version = re.search(r'site\.webmanifest\?v=(\d+)', page)[1]
        self.assertGreater(int(version), 50)
        for icon in json.loads((docs / "site.webmanifest").read_text(encoding="utf-8"))["icons"]:
            path, _, query = icon["src"].partition("?")
            self.assertTrue(path.startswith("site/"), path)
            self.assertEqual(query, f"v={version}")
            named.append(path)
        self.assertGreater(len(named), 12)
        for n in named:
            self.assertTrue((docs / n).is_file(), f"docs/{n} is named on the page and does not exist")
        self.assertEqual(page.count("<!-- logo -->"), 1, "the place of the mark in the header")
        self.assertEqual(page.count("<!-- /logo -->"), 1, "the place of the mark in the header")

    def test_site_marks_match_the_console(self):
        from PIL import Image, ImageChops, ImageStat

        docs = REPO_ROOT / "docs"
        with Image.open(REPO_ROOT / "pkg/webui/logo.jpg") as logo:
            mark = logo.convert("RGB")
        # Compare pixels, not encoded bytes: the console uses JPEG, the guide uses PNG and ICO.
        for name in ("favicon.ico", "favicon-32.png", "apple-touch-icon.png",
                     "header-mark-32.png", "header-mark-64.png", "header-mark-96.png",
                     "icon-192.png", "icon-512.png", "icon-512-maskable.png"):
            with self.subTest(icon=name), Image.open(docs / "site" / name) as image:
                if name == "favicon.ico":
                    self.assertEqual(image.info["sizes"], {(16, 16), (32, 32), (48, 48)})
                if name.endswith("-maskable.png"):
                    # The same mark at 80% scale leaves room for a circular crop.
                    expected = Image.new("RGB", (512, 512), (10, 10, 10))
                    expected.paste(mark.resize((410, 410)), (51, 51))
                else:
                    expected = mark.resize(image.size)
                diff = ImageChops.difference(image.convert("RGB"), expected)
                self.assertLess(max(ImageStat.Stat(diff).mean), 5)

    def test_turntables_come_first_and_every_link_leads_into_the_guide(self):
        ids = [f["id"] for f in self.intro["features"]]
        self.assertEqual(ids[0], "dvs")
        self.assertEqual(len(ids), len(set(ids)))
        hrefs = [f["href"] for f in self.intro["features"]]
        self.assertIn("#readonly", hrefs, "the home page must show the read-only protection")
        for h in hrefs:
            self.assertIn(h.lstrip("#").split("-")[0], self.sections, h)

    def test_all_changes_of_this_version_are_the_same_in_the_guide_and_the_readmes(self):
        # The full lists are written in four places, each below a "NEW-IN-<version>" comment (a release -rN has a list of its own):
        # the guide and each README.
        lists = re.findall(r"/\* NEW-IN-([\w.-]+):.*?\*/(.*?)\n        \] \}", CONTENT, re.S)
        self.assertGreater(len(lists), 0)
        titles = lambda lines: [re.match(r"\*\*(.+?)\*\*", x).group(1) for x in lines]
        for version, guide in lists:
            texts = [json.loads(x) for x in re.findall(r'"(?:[^"\\]|\\.)*"', guide)]
            self.assertGreater(len(texts), 0, version)
            self.assertEqual(len(texts) % 3, 0, "every line in three languages")
            for column, name in enumerate(("README.zh-CN.md", "README.zh-TW.md", "README.md")):
                text = (REPO_ROOT / name).read_text(encoding="utf-8")
                self.assertEqual(len(re.findall(r"<!-- NEW-IN-[\w.-]+:", text)), len(lists), name)
                listed = re.search(r"<!-- NEW-IN-%s:.*?-->\n(.*?)\n\n" % re.escape(version), text, re.S).group(1).splitlines()
                self.assertEqual(titles(x[2:] for x in listed), titles(texts[column::3]), f"{name}: not the guide's list of changes in {version}")

    def test_the_home_page_names_at_most_four_things_of_an_r_release(self):
        news = self.intro["news"]
        if "before" in news:
            self.assertRegex(news["title"]["e"], r" (r\d+|\{v\})$", "a release -rN, or a new version above the list of the one before")
            self.assertLessEqual(len(news["items"]), 4)

    def test_model_table_says_what_the_code_does(self):
        update = (REPO_ROOT / "pkg/webui/update.go").read_text(encoding="utf-8")
        settings = (REPO_ROOT / "pkg/webui/ui_settings.go").read_text(encoding="utf-8")
        hook = (REPO_ROOT / "tools/ui-mod/engine_ui_hook.c").read_text(encoding="utf-8")
        cells = {}
        for row in self.intro["models"]["rows"]:
            self.assertEqual(set(row["c"]), {c["id"] for c in self.intro["models"]["cols"]})
            for m in row["m"]:
                self.assertNotIn(m, cells, "a model twice")
                cells[m] = row["c"]
        self.assertEqual(set(cells), set(PREFIX), "all 16 models")
        have = lambda col, want=None: {PREFIX[m] for m, c in cells.items() if (c[col] if want is None else c[col] == want)}
        every, players = set(PREFIX.values()), go_set(update, "playerBoards")
        az04 = go_set(update, "az04Boards")
        self.assertEqual(have("dvs"), go_set(update, "dvsBoards"))
        # Two turntables wherever there is DVS: on CH3 and CH4, or on AUX and the two microphone inputs. The three models with two stood here by name, so the table went
        # on saying 1 for SC LIVE 4 and SYSTEM ONE when r8 gave them two: it comes from the code now, and the note says how these two are connected.
        self.assertEqual(have("dvs", 2), go_set(update, "dvsBoards"))
        self.assertIn("return 2", re.search(r"case dvsMicBoards\[board\]:\n(.*)", update).group(1))
        mics = [m for m in cells if PREFIX[m] in go_set(update, "dvsMicBoards")]
        self.assertEqual(sorted(mics), ["SC LIVE 4", "SYSTEM ONE"])
        dvs = next(f for f in self.intro["features"] if f["id"] == "dvs")
        for texts in (self.intro["models"]["note"], *[p for p in dvs["points"] if "MIC 1" in p["e"]]):
            for lang in ("s", "t", "e"):
                for word in (*mics, "AUX", "MIC 1", "MIC 2"):
                    self.assertIn(word, texts[lang])
        self.assertEqual(have("decks", 4) | have("decks", "2+2"), go_set(update, "fourDeckBoards"))
        self.assertEqual(have("linked", "line"), go_set(update, "consoleLineBoards"))
        self.assertEqual(have("linked", "full"), players)
        self.assertRegex(settings, r"StemsEq:\s+!isPlayer,")
        self.assertEqual(have("stemseq"), every - players)
        self.assertRegex(settings, r"OutputEQ:\s+!isPlayer && !isAZ04,")
        self.assertEqual(have("outeq", True), every - players - az04)
        self.assertEqual(have("outeq", "engine"), az04)
        self.assertEqual(have("colorfx"), every - players)
        self.assertRegex(settings, r"StemsFX:\s+!isAZ04,")
        self.assertEqual(have("stemsfx", True), every - az04)
        self.assertEqual(have("stemsfx", "engine"), az04)
        self.assertRegex(settings, r'MicFX:\s+board == "SCLIVE4" \|\| board == "SCLIVE2" \|\| isMixstream,')
        self.assertEqual(have("micfx", True), {"SCLIVE4", "SCLIVE2"} | go_set(update, "mixstreamBoards"))
        self.assertEqual(have("micfx", "engine"), az04)
        body = hook[hook.index("static int px_selector_capable(") :]
        boards = set(re.findall(r'strcmp\(product, "(\w+)"\)', body[: body.index("\n}")]))
        by_board = dict(re.findall(r'\["[^"]+", "[^"]+", "(\w+)", "gen\w+", `(\w+)-', CONTENT))
        self.assertEqual(set(by_board.values()), set(PREFIX.values()))
        self.assertEqual(have("px"), {by_board[b] for b in boards})


if __name__ == "__main__":
    unittest.main()
