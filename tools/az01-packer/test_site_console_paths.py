#!/usr/bin/env python3
"""The website and the READMEs name places of the Web Console ("Deck -> Screen and language -> Start-up film"). This reads the page itself
(pkg/webui/index.html) and checks every such path, in every language: the area, the page in it and the name of the row have to be there.

    python3 -m unittest tools/az01-packer/test_site_console_paths.py
"""
import pathlib
import re
import sys
import unittest

REPO = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "tools/site"))
import console_pictures  # noqa: E402

LANGS = {"e": 0, "s": 1, "t": 2}
FILES = {"docs/site/content.js": "", "docs/site/mods.js": "", "docs/cloud-sources.md": "e", "docs/REKORDBOX-MIXED-DRIVES.md": "",
         "README.md": "e", "README.zh-CN.md": "s", "README.zh-TW.md": "t"}
OLD = ("Remote & live", "Library, network & system", "Playback & analysis", "**Extras", "远程与直播", "遠端與直播", "曲库、网络与系统", "曲庫、網路與系統",
       "播放与分析", "播放與分析", "**扩展", "**擴充", "「扩展", "「擴充")
STRING = r"'((?:[^'\\]|\\.)*)'"


class Page:
    """The console's own words: {area: {page name: names in it}} for one language."""

    def __init__(self, html):
        self.new = "data-pg=" in html
        self.texts = {}
        for key, row in re.findall(r"(?:^|[{,\n])\s*(\w+):\[(%s(?:,\s*%s)*)\]" % (STRING.replace("(", "(?:", 1), STRING.replace("(", "(?:", 1)), html):
            self.texts[key] = [re.sub(r"\\(.)", r"\1", x) for x in re.findall(STRING, row)]
        self.body = html[html.index("<body") if "<body" in html else 0 : html.index("'use strict'")]

    def names(self, part, lang):
        """Every name that stands in a piece of the page, as this language shows it."""
        keys = re.findall(r'data-i18n(?:-aria)?="(\w+)"', part)
        plain = re.findall(r">([^<>]*[A-Za-z][^<>]*)<", part)
        return {self.texts[k][LANGS[lang]] for k in keys if k in self.texts} | {p.strip() for p in plain}

    def areas(self, lang):
        out = {}
        for section in re.split(r'(?=<section class="sec)', self.body)[1:]:
            title = re.search(r'<h2 class="sech" data-i18n="(\w+)"', section)[1]
            head, *pages = re.split(r'(?=<div class="pg" )', section)
            here = {"": self.names(head, lang)}
            doors = dict(re.findall(r'data-go="s-\w+\.(\w+)".*?<b data-i18n="(\w+)"', head))
            for page in pages:
                place = re.search(r'data-pg="(\w+)"', page)[1]
                name = re.search(r'data-t="(\w+)"', page)
                called = {self.texts[k][LANGS[lang]] for k in (name and name[1], doors.get(place)) if k}
                if place == "service":  # one page for every service, reached by its arch
                    called = self.names("".join(re.findall(r'<button class="prov".*?</button>', head)), lang)
                for c in called:
                    here[c] = self.names(page, lang)
            out[self.texts[title][LANGS[lang]]] = here
        return out


def named_paths():
    """(file, languages it may be, path) for every bold path with an arrow."""
    word = r'"((?:[^"\\]|\\.)*)"'
    for f, lang in FILES.items():
        text = (REPO / f).read_text(encoding="utf-8")
        if f.endswith(".js"):  # L("Simplified", "Traditional", "English")
            parts = [(x, l) for row in re.findall(r"L\(\s*%s,\s*%s,\s*%s" % (word, word, word), text) for x, l in zip(row, "ste")]
        else:
            text = text.replace("→\n", "→ ").replace("/\n", "/ ")
            parts = [(line, lang or "est") for line in text.split("\n")]
        for x, langs in parts:
            for bold in x.split("**")[1::2] + re.findall("「([^」]*)」", x):
                if "→" in bold:
                    yield f, langs, [p.strip() for p in bold.split("→")]


class ConsolePathsTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.page = Page((REPO / "pkg/webui/index.html").read_text(encoding="utf-8"))

    def test_the_page_of_this_checkout_is_the_one_the_website_describes(self):
        # Until the release with the new page is out, every unit has the old one: these texts must not go out before it.
        self.assertTrue(self.page.new, "the website describes the Web Console with five areas, but pkg/webui/index.html is still the old page")

    def test_every_path_into_the_console_exists_on_the_page(self):
        if not self.page.new:
            self.skipTest("old page")
        areas = {lang: self.page.areas(lang) for lang in LANGS}
        self.assertEqual(list(areas["e"]), ["Music", "Library", "Deck", "Live", "Mods", "Help"])
        seen, wrong = 0, []
        for f, langs, path in named_paths():
            where = [areas[x][path[0]] for x in langs if path[0] in areas[x]]
            if not where:  # a menu of the unit's own screen, or a page behind "?", which is named without its area
                continue
            seen += 1
            if not any(self.stands(pages, path[1:]) for pages in where):
                wrong.append(f"{f}: {' → '.join(path)}")
        self.assertEqual(wrong, [])
        self.assertGreater(seen, 50)

    @staticmethod
    def stands(pages, steps):
        names = set(pages) | pages[""]
        for step in steps:
            if step in pages:
                names = pages[step]
            elif step not in names:
                return False
        return True

    def test_no_name_of_the_old_page_is_left(self):
        for f in FILES:
            text = (REPO / f).read_text(encoding="utf-8")
            for old in OLD:
                self.assertNotIn(old, text, f)

    def test_the_recorder_takes_every_picture_the_website_names(self):
        code = (REPO / "tools/az01-packer/clip_console.py").read_text(encoding="utf-8")
        made = {n + end for n in re.findall(r'^    "([\w-]+)": \(', code, re.M) for end in (".png", "-phone.png")} | {"14-webui-console-front.webp"}
        named = console_pictures.named(REPO)
        self.assertGreaterEqual(len(named), 9)
        self.assertLessEqual(named, made)
        for place in re.findall(r'^    "[\w-]+": \("([\w.-]*)", "([\w.-]*)"', code, re.M):
            for address in place:
                if address and self.page.new:
                    area, _, page = address.partition(".")
                    self.assertIn(f'id="{area}"', self.page.body)
                    self.assertTrue(not page or f'data-pg="{page}"' in self.page.body or f'data-provider="{page}"' in self.page.body, address)


if __name__ == "__main__":
    unittest.main()
