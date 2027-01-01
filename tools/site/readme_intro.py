#!/usr/bin/env python3
"""Write the introduction of docs/site/intro.js into everything that shows it outside the website's own page:
the three READMEs, docs/llms.txt, docs/llms-full.txt and the part of docs/index.html that is read without JavaScript.

    python3 tools/site/readme_intro.py            write them
    python3 tools/site/readme_intro.py --check    exit 1 and name the files that are out of step

Only the text between "<!-- intro:begin NAME -->" and "<!-- intro:end NAME -->" is written; the rest of a README
(the older versions, the download list) is written by hand. The two llms files are written whole. The pictures of the
three cards (docs/assets/support/<language>/) are the website's own cards; make them anew when their words change.
"""

import html
import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
SITE = "https://enginexdj.com/"
READMES = {"README.md": "e", "README.zh-CN.md": "s", "README.zh-TW.md": "t"}
SHOT_DIR = {"s": "zh-CN", "t": "zh-TW", "e": "en"}
WORDS = {
    "s": {"features": "功能", "models": "机型", "news": "新内容", "install": "下载与安装", "site": "官网与使用指南", "mods": "Mod 社区", "sound": "点击画面，在官网观看带声音的视频。"},
    "t": {"features": "功能", "models": "機型", "news": "新內容", "install": "下載與安裝", "site": "官網與使用指南", "mods": "Mod 社群", "sound": "點擊畫面，在官網觀看有聲音的影片。"},
    "e": {"features": "Features", "models": "Models", "news": "What's new", "install": "Download & install", "site": "Website and guide", "mods": "Mod Hub", "sound": "Click a picture to see the clip on the website, with sound where it has some."},
}


def load(root=ROOT):
    text = (root / "docs/site/intro.js").read_text(encoding="utf-8")
    return json.loads(text[text.index("window.ENGINEX_INTRO") :].split("=", 1)[1].strip().rstrip(";"))


def version(root=ROOT):
    return (root / "rootfs-overlay/etc/enginex/version.txt").read_text(encoding="utf-8").strip()


class Intro:
    def __init__(self, data, ver, lang):
        self.d, self.v, self.lang, self.w = data, ver, lang, WORDS[lang]

    def t(self, o):
        return (o if isinstance(o, str) else o[self.lang]).replace("{v}", self.v)

    def plain(self, o):
        return re.sub(r"[`*]", "", self.t(o))

    def tag(self, o):
        """The text as HTML, for places where Markdown is not read."""
        x = html.escape(self.t(o), quote=False)
        return re.sub(r"\*\*([^*]+)\*\*", r"<b>\1</b>", re.sub(r"`([^`]+)`", r"<code>\1</code>", x))

    def url(self, anchor):
        return f"{SITE}?lang={self.lang}{anchor}"

    # ---- pictures ----
    def picture(self, f, width="100%", side=False):
        rec = self.d["recordings"].get(f.get("video", ""))
        name, alt = f.get("video"), html.escape(self.plain(f.get("alt") or f["t"]))
        if f.get("github"):
            src, rec = f"docs/assets/screenshots/{SHOT_DIR[self.lang]}/{f['github']}", None
        elif rec and name in self.d["moving_on_github"]:
            src = f"docs/assets/videos/{name}.webp"
        elif rec:
            src = f"docs/assets/videos/{name}.jpg"
        elif f.get("shot"):
            src = f"docs/assets/screenshots/{SHOT_DIR[self.lang]}/{f['shot']}"
        else:
            return ""
        size = 'height="380"' if rec and rec.get("h", 800) > rec.get("w", 1280) else f'width="{width}"'
        beside = ' align="right"' if side else ""
        img = f'<img src="./{src}"{beside} {size} alt="{alt}">'
        return f'<a href="{self.url("#h-" + f["id"]) if "id" in f else self.url("")}">{img}</a>'

    def caption(self, f, before=""):
        return [f"<sub>{before}{self.t(f['caption'])}</sub>", ""] if f.get("caption") and f.get("video") in self.d["recordings"] else []

    # ---- the blocks of a README ----
    def edition(self):
        p, t = self.d["prime4plus_edition"], self.t
        repo = "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus"
        return [f"### {t(p['title'])}", "",
                f"**[{t(p['downloads'])}]({repo}/releases/latest)** · [简体中文](./PRIME4PLUS.zh-CN.md) · [English](./README.en.md) · [{t(p['report'])}]({repo}/issues)", "",
                t(p["warning"]), ""]

    def readme(self):
        d, t, w = self.d, self.t, self.w
        langs = (("README.md#upstream-catalog", "English", "e"), ("README.zh-CN.md", "简体中文", "s"), ("README.zh-TW.md", "繁體中文", "t"))
        navigation = " · ".join(f"**{n}**" if k == self.lang else f"[{n}](./{f})" for f, n, k in langs)
        if self.lang in ("s", "t"):
            home, guide = ("专版首页", "演出指南") if self.lang == "s" else ("專版首頁", "演出指南（簡中）")
            navigation = f"[{home}](./README.md) · [{guide}](./PRIME4PLUS-performance.zh-CN.md) · {navigation}"
        o = ['<div align="center">', f'<img src="./{d["banner"]}" alt="EngineX OS {self.v}" width="100%">', "",
             *self.edition(), t(d["prime4plus_edition"]["performance"]), "", f"<sub>{t(d['prime4plus_edition']['upstream'])}</sub>", "",
             navigation, "",
             f"### {self.plain(d['tagline'])}", "",
             f"[{w['features']}](#features) · [{w['models']}](#models) · [{w['news']}](#whats-new) · **[{w['install']}](#install)** · [{w['site']}]({self.url('')}) · [{w['mods']}]({self.url('#mods')})", "",
             f'<a href="{self.url("#support")}"><img src="./docs/assets/support/button-{"en" if self.lang == "e" else "zh"}.png" height="42" alt="{html.escape(t(d["support"]["give"]["title"]))}"></a>',
             "", "</div>", "", t(d["lead"]), ""]
        # A README shows no clip twice: the picture on top is left out when a feature below has the same one.
        if d["hero"]["video"] in d["recordings"] and d["hero"]["video"] not in [f.get("video") for f in d["features"]]:
            o += [self.picture(d["hero"]), ""]
        o += [f"- **{t(x['t'])}.** {t(x['d'])}" if self.lang == "e" else f"- **{t(x['t'])}**：{t(x['d'])}" for x in d["what"]["items"]]
        o += ["", '<a id="features"></a>', '<a id="gallery"></a>', "", f"## {t(d['features_title'])}", ""]
        if d["recordings"]:
            o += [f"{t(d['recorded'])} {w['sound']}" if self.lang == "e" else f"{t(d['recorded'])}{w['sound']}", ""]
        first, rest = d["features"][0], d["features"][1:]
        o += [f"### {t(first['t'])}", "", self.picture(first), ""] + self.caption(first) + [t(first["d"]), ""]
        if first.get("quote"):
            o += [f"> “{first['quote']['q']}”<br>", f"> <sub>{t(first['quote']['by'])}</sub>", ""]
        o += self.words(first)
        for f in rest:
            # Beside the text on a wide page; a phone is narrower than the picture, so there it stands above, at full width.
            o += [f"### {t(f['t'])}", "", self.picture(f, "400", side=True), "", t(f["d"]), ""] + self.words(f) + self.caption(f, "► ") + ['<br clear="both">', ""]
        o += ['<a id="benchmarks"></a>', "", f"### {t(d['measured']['title'])}", ""]
        o += table([t(h) for h in d["measured"]["head"]], [[t(c) for c in r] for r in d["measured"]["rows"]])
        o += ["", f"## {t(d['all']['title'])}", "", "<table>"]
        groups = d["all"]["groups"]
        for i in range(0, len(groups), 2):
            o.append("<tr>")
            for g in groups[i : i + 2]:
                o += ['<td width="50%" valign="top">', "", f"**{t(g['t'])}**", ""] + [f"- {t(x)}" for x in g["items"]] + ["", "</td>"]
            o.append("</tr>")
        o += ["</table>", "", '<a id="models"></a>', "", f"## {t(d['models']['title'])}", "", t(d["models"]["text"]), ""]
        o += self.models("<br>") + ["", f"<sub>{t(d['models']['note'])}</sub>", ""]
        o += ['<a id="whats-new"></a>', "", f"## {t(d['news']['title'])}", ""] + [f"- {t(x)}" for x in d["news"]["items"]]
        if d["news"].get("before"):  # a release -rN: its own lines stand on top, those of the version it belongs to below
            o += ["", f"### {t(d['news']['before']['title'])}", ""] + [f"- {t(x)}" for x in d["news"]["before"]["items"]]
        return "\n".join(o)

    def words(self, f):
        o = [f"- {self.t(p)}" for p in f["points"]] + [""] if f["points"] else []
        if f.get("note"):
            o += [self.t(f["note"]), ""]
        sep = ": " if self.lang == "e" else "："
        return o + [f"**{self.t(self.d['works_on'])}**{sep}{self.t(f['on'])} · [{self.t(self.d['guide_link'])}]({self.url(f['href'])})", ""]

    def models(self, sep):
        m = self.d["models"]
        cell = lambda v: "●" if v is True else "–" if not v else self.t(m["words"][v]) if v in m["words"] else str(v)
        name = lambda n: n.replace(" ", "\u00a0") if sep == "<br>" else n  # one name, one line in GitHub's narrow column
        rows = [[f"**{sep.join(map(name, r['m']))}**"] + [f"**{cell(r['c'][c['id']])}**" if c["id"] == "dvs" and r["c"]["dvs"] else cell(r["c"][c["id"]]) for c in m["cols"]] for r in m["rows"]]
        return table([self.t(m["model"])] + [self.t(c["t"]) for c in m["cols"]], rows, centre=True)

    def install(self):
        i, t = self.d["install"], self.t
        dot = "." if self.lang == "e" else "。"
        more = t(self.d["prime4plus_edition"]["more"])
        return "\n".join(['<a id="install"></a>', "", f"## {t(i['title'])}", "", *self.edition(),
                          f"<details><summary>{more}</summary>", ""] + [f"{n}. **{t(s['t'])}{dot}** {t(s['d'])}" for n, s in enumerate(i["steps"], 1)])

    def support(self):
        i, s, t = self.d["install"], self.d["support"], self.t
        return "\n".join(["</details>", "", f"### {t(i['back_title'])}", "", t(i["back"]), "", f"## {t(s['title'])}", "", t(s["text"]), "",
                          f"[{t(s['issues'])}](https://github.com/Cd1s/EngineX-OS/issues) · [{t(s['talk'])}](https://github.com/Cd1s/EngineX-OS/discussions) · [{t(self.d['guide_link'])}]({self.url('#faq')})"])

    def give(self):
        g, t, d = self.d["support"]["give"], self.t, SHOT_DIR[self.lang]
        # GitHub shows no form inside a README. The website opens with it (docs/site/give.js); a phone scans the code in the picture.
        go = {"kofi": self.url("#support"), "wechat": self.url("#support/wechat")}
        card = lambda w: (f'<a href="{go.get(w["id"]) or w["href"]}"><img src="./docs/assets/support/{d}/{w["id"]}.png" width="250" '
                          f'alt="{html.escape(self.plain(w["t"]) + ": " + self.plain(w["d"]))}"></a>')
        return "\n".join(['<a id="sponsor"></a>', "", '<div align="center">', "", f"## {t(g['title'])}", "", t(g["text"]), "", t(g["star"]), "", "\n".join(card(w) for w in g["ways"]), "",
                          f"<sub>{t(g['ways'][2]['t'])}: {t(g['ways'][2]['d'])} · {t(g['fine'])}</sub>", "", "</div>"])

    def licence(self):
        return f'<div align="center">\n<sub>{self.t(self.d["support"]["licence"])}</sub>\n</div>'

    # ---- for readers without JavaScript and for language models ----
    def noscript(self):
        d, g = self.d, self.tag
        o = [f"<h1>EngineX OS {self.v}</h1>", f"<p>{g(d['tagline'])}</p>", f"<p>{g(d['lead'])}</p>",
             "<ul>" + "".join(f"<li><b>{g(x['t'])}</b>: {g(x['d'])}</li>" for x in d["what"]["items"]) + "</ul>", f"<h2>{g(d['features_title'])}</h2>"]
        for f in d["features"]:
            o.append(f"<h3>{g(f['t'])}</h3><p>{g(f['d'])}</p>" + ("<ul>" + "".join(f"<li>{g(p)}</li>" for p in f["points"]) + "</ul>" if f["points"] else "") + f"<p>{g(d['works_on'])}: {g(f['on'])}</p>")
        o += [f"<h2>{g(d['all']['title'])}</h2>"] + [f"<p><b>{g(x['t'])}</b>: " + "; ".join(g(i) for i in x["items"]) + ".</p>" for x in d["all"]["groups"]]
        return "\n    ".join("    ".join(["", x])[4:] for x in o)

    def llms(self, full):
        d, t = self.d, self.t
        o = ["# EngineX OS", "", f"> {self.plain(d['lead'])}", "", t(d["tagline"]), "",
             f"- Website and guide (English, 简体中文, 繁體中文): {SITE}", "- Source: https://github.com/Cd1s/EngineX-OS",
             "- Downloads: https://github.com/Cd1s/EngineX-OS/releases/latest", f"- Mods: {SITE}#mods"]
        if not full:
            o.append(f"- The same in full: {SITE}llms-full.txt")
        o += ["", f"## {t(d['what']['title'])}", ""] + [f"- {t(x['t'])}: {t(x['d'])}" for x in d["what"]["items"]] + ["", f"## {t(d['features_title'])}", ""]
        for f in d["features"]:
            if not full:
                o.append(f"- {t(f['t'])}: {t(f['d'])} {t(d['works_on'])}: {t(f['on'])}.")
                continue
            o += [f"### {t(f['t'])}", "", t(f["d"]), ""] + [f"- {t(p)}" for p in f["points"]] + ([f"- {t(f['note'])}"] if f.get("note") else []) + [f"- {t(d['works_on'])}: {t(f['on'])}", f"- Guide: {SITE}{f['href']}", ""]
        if full:
            for g in d["all"]["groups"]:
                o += [f"### {t(g['t'])}", ""] + [f"- {t(x)}" for x in g["items"]] + [""]
        if o[-1]:
            o.append("")
        o += [f"## {t(d['models']['title'])}", "", t(d["models"]["text"]), ""] + self.models(", ") + ["", t(d["models"]["note"]), "", f"## {t(d['install']['title'])}", ""]
        o += [f"{n}. {t(s['t'])}. {t(s['d'])}" for n, s in enumerate(d["install"]["steps"], 1)] + ["", f"{t(d['install']['back_title'])}: {t(d['install']['back'])}", "", t(d["support"]["licence"]), ""]
        return "\n".join(o)


def table(head, rows, centre=False):
    line = lambda r: "| " + " | ".join(r) + " |"
    return [line(head), "| :--- |" + (" :---: |" if centre else " :--- |") * (len(head) - 1)] + [line(r) for r in rows]


def put(text, name, body):
    a, b = f"<!-- intro:begin {name} -->", f"<!-- intro:end {name} -->"
    if text.count(a) != 1 or text.count(b) != 1:
        raise SystemExit(f"{a} ... {b}: want exactly one pair")
    i, j = text.index(a) + len(a), text.index(b)
    # The first line after the marker of a README is the picture's <div>: no blank line, its third line is the picture.
    return text[:i] + "\n" + body + "\n" + text[j:]


def build(root=ROOT):
    """{path: text} of every file that carries the introduction, as it should be."""
    data, ver, out = load(root), version(root), {}
    read = lambda p: (root / p).read_text(encoding="utf-8")
    for name, lang in READMES.items():
        i, text = Intro(data, ver, lang), read(name)
        # The fork's Chinese landing page precedes the complete English
        # catalog. Refresh its banner without replacing the edition guide.
        if name == "README.md":
            banner = f'<div align="center">\n<img src="./{data["banner"]}" alt="EngineX OS {ver}" width="100%">'
            text = put(text, "prime-banner", banner)
        for block in ("readme", "install", "support", "give", "licence"):
            text = put(text, block, getattr(i, block)())
        out[name] = text
    en = Intro(data, ver, "e")
    out["docs/index.html"] = put(read("docs/index.html"), "noscript", "    " + en.noscript())
    out["docs/llms.txt"], out["docs/llms-full.txt"] = en.llms(False), en.llms(True)
    return out


def main(argv):
    stale = [p for p, text in build().items() if (ROOT / p).read_text(encoding="utf-8") != text]
    if "--check" in argv:
        print("out of step with docs/site/intro.js: " + ", ".join(stale) if stale else "in step")
        return 1 if stale else 0
    for p in stale:
        (ROOT / p).write_text(build()[p], encoding="utf-8")
        print("wrote", p)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
