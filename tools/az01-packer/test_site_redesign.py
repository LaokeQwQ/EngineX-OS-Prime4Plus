"""Regression checks for the picture-first EngineX OS website and trilingual READMEs."""

import json
import pathlib
import re
import shutil
import subprocess
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
READMES = ("README.md", "README.zh-CN.md", "README.zh-TW.md")
LANG_DIRS = ("en", "zh-CN", "zh-TW")

# The download names follow the release version (rootfs-overlay/etc/enginex/version.txt), so the
# expected sets are built from it and the test stays valid for every release.
RELEASE_VERSION = (REPO_ROOT / "rootfs-overlay/etc/enginex/version.txt").read_text(encoding="utf-8").strip()
# The release the site links to; the files of a re-release have its number in their names, -r02 (discussion 554).
RELEASE_TAG = re.search(r'^  const TAG = "([^"]*)";', (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8"), re.M)[1]
REVISION = "-r%02d" % int(RELEASE_TAG.split("-r")[1]) if "-r" in RELEASE_TAG else ""

EXPECTED_INSTALLERS = {
    f"EngineX-Installer-{RELEASE_VERSION}{REVISION}-windows-amd64.zip",
    f"EngineX-Installer-{RELEASE_VERSION}{REVISION}-macos-arm64.zip",
    f"EngineX-Installer-{RELEASE_VERSION}{REVISION}-macos-amd64.zip",
    f"EngineX-Installer-{RELEASE_VERSION}{REVISION}-linux-amd64.tar.gz",
}

EXPECTED_IMAGES = {
    f"{prefix}-{RELEASE_VERSION}-EngineX-OS-{model}{REVISION}-Update.img"
    for prefix, model in (
        ("SC5000", "Denon-SC5000-Prime-JP07"),
        ("SC5000M", "Denon-SC5000M-Prime-JP08"),
        ("SC6000", "Denon-SC6000-Prime-JP13"),
        ("SC6000M", "Denon-SC6000M-Prime-JP14"),
        ("PRIME4", "Denon-PRIME-4-JC11"),
        ("PRIME2", "Denon-PRIME-2-JC16"),
        ("PRIMEGO", "Denon-PRIME-GO-JP11"),
        ("MIXSTREAMPRO", "Numark-Mixstream-Pro-NH08"),
        ("SCLIVE4", "Denon-SC-LIVE-4-JP21"),
        ("SCLIVE2", "Denon-SC-LIVE-2-JP20"),
        ("PRIME4PLUS", "Denon-PRIME-4-Plus-JC11S"),
        ("PRIMEGOPLUS", "Denon-PRIME-GO-Plus-JP11S"),
        ("MIXSTREAMPROPLUS", "Numark-Mixstream-Pro-Plus-NH08S"),
        ("MIXSTREAMPROGO", "Numark-Mixstream-Pro-Go-NH10"),
        ("PRIME4G2", "Denon-PRIME-4-G2-JP24"),
        ("SYSTEMONE", "Rane-SYSTEM-ONE-RMZ2"),
    )
}


def load_site_data():
    script = (
        "globalThis.window = {};\n"
        + (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")
        + "\nconsole.log(JSON.stringify(window.DOCS));\n"
    )
    res = subprocess.run(["node"], input=script, capture_output=True, text=True, check=True)
    return json.loads(res.stdout)


def load_intro():
    text = (REPO_ROOT / "docs/site/intro.js").read_text(encoding="utf-8")
    return json.loads(text[text.index("window.ENGINEX_INTRO") :].split("=", 1)[1].strip().rstrip(";"))


def iter_strings(obj):
    if isinstance(obj, str):
        yield obj
    elif isinstance(obj, list):
        for item in obj:
            yield from iter_strings(item)
    elif isinstance(obj, dict):
        for val in obj.values():
            yield from iter_strings(val)


class SiteRedesignTest(unittest.TestCase):
    def test_no_issue_numbers_or_developer_jargon_in_readmes_and_site(self):
        issue_re = re.compile(r"(?<![A-Za-z0-9/\"=])#\d+\b")
        forbidden_terms = (
            "### 5.4.0.2",
            "### 5.4.0.1",
            "r2-official",
            "mlockall",
            "QQuickShaderEffectSource",
            "BuildID",
            "release-gate",
            "pkg/offsetengine",
            "v2s2.ebgw",
            "unshare -m",
        )
        targets = {name: (REPO_ROOT / name).read_text(encoding="utf-8") for name in READMES}
        targets["docs/site/content.js"] = (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")
        targets["docs/site/intro.js"] = (REPO_ROOT / "docs/site/intro.js").read_text(encoding="utf-8")
        targets["docs/index.html"] = (REPO_ROOT / "docs/index.html").read_text(encoding="utf-8")

        for name, text in targets.items():
            cleaned = re.sub(r"#[0-9a-fA-F]{6}\b", "", text)
            self.assertEqual(issue_re.findall(cleaned), [], f"{name}: found issue number(s)")
            for term in forbidden_terms:
                self.assertNotIn(term, text, f"{name}: found developer/history term {term!r}")

    def test_cache_busting_versions_bumped_in_index_html(self):
        html = (REPO_ROOT / "docs/index.html").read_text(encoding="utf-8")
        css_m = re.search(r'site/style\.css\?v=(\d+)', html)
        app_m = re.search(r'site/app\.js\?v=(\d+)', html)
        cjs_m = re.search(r'site/content\.js\?v=(\d+)', html)
        self.assertIsNotNone(css_m)
        self.assertIsNotNone(app_m)
        self.assertIsNotNone(cjs_m)
        self.assertGreater(int(css_m.group(1)), 41)
        self.assertGreater(int(app_m.group(1)), 41)
        self.assertGreater(int(cjs_m.group(1)), 2026121503)

    def test_all_20_download_urls_format_in_readmes_and_site(self):
        url_re = re.compile(
            r"^https://github\.com/Cd1s/EngineX-OS/releases/download/" + re.escape(RELEASE_TAG) + r"/[A-Za-z0-9._-]+$"
        )
        expected_all = EXPECTED_INSTALLERS | EXPECTED_IMAGES
        for name in READMES:
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            urls = re.findall(r"https://github\.com/Cd1s/EngineX-OS/releases/download/[^\s)\"']+", text)
            self.assertEqual(len(urls), 20, f"{name}: expected 20 download URLs")
            for u in urls:
                self.assertRegex(u, url_re, f"{name}: malformed download URL {u}")
            files = {u.rsplit("/", 1)[-1] for u in urls}
            self.assertEqual(files, expected_all, f"{name}: download file mismatch")

        if shutil.which("node"):
            docs = load_site_data()
            self.assertEqual(len(docs["installers"]), 4)
            self.assertEqual(len(docs["models"]), 16)
            site_files = set()
            for item in docs["installers"] + docs["models"]:
                self.assertRegex(item["url"], url_re, f"site: malformed URL {item['url']}")
                self.assertTrue(item["url"].endswith("/" + item["file"]))
                site_files.add(item["file"])
            self.assertEqual(site_files, expected_all)

    @unittest.skipUnless(shutil.which("node"), "node is required to evaluate content.js")
    def test_home_cards_readonly_page_and_all_screenshots_exist(self):
        docs = load_site_data()
        section_ids = {s["id"] for s in docs["sections"]}
        # The home page draws itself from docs/site/intro.js (test_site_intro_sync.py checks its texts and languages).
        intro = load_intro()

        self.assertGreaterEqual(len(intro["features"]), 6)
        hrefs = set()
        for card in [intro["hero"]] + intro["features"]:
            for d in LANG_DIRS:
                p = REPO_ROOT / "docs/assets/screenshots" / d / card["shot"]
                self.assertTrue(p.is_file(), f"missing home page shot {d}/{card['shot']}")
        for card in intro["features"]:
            for lang in ("s", "t", "e"):
                self.assertTrue(card["t"][lang].strip())
                self.assertTrue(card["d"][lang].strip())
            en_words = len(card["t"]["e"].split())
            self.assertLessEqual(en_words, 8, f"card title too long: {card['t']['e']!r}")
            target = card["href"].lstrip("#").split("-")[0]
            self.assertIn(target, section_ids, f"card href {card['href']} targets missing section")
            hrefs.add(card["href"])
        self.assertIn("#readonly", hrefs, "Home page must show the read-only USB protection")
        self.assertEqual(intro["features"][0]["href"], "#dvs", "Turntables (DVS) come first")

        ro = next(s for s in docs["sections"] if s["id"] == "readonly")
        ro_text = "\n".join(iter_strings(ro))
        self.assertIn("Read-only media", ro_text)
        self.assertIn("只读媒体", ro_text)
        self.assertIn("唯讀媒體", ro_text)
        self.assertIn("ENGINEX-RB-OFF", ro_text)
        self.assertIn("PIONEER", ro_text)
        new_notes = [b for b in ro["blocks"] if b.get("k") == "note" and b.get("tone") == "new"]
        # r5 is published as Latest; release-time docs intentionally remove
        # the pre-release "coming next" marker from shipped sections.
        self.assertEqual(new_notes, [], "Latest release must not retain a tone:'new' upcoming note")

        for sec in docs["sections"]:
            for b in sec["blocks"]:
                shots = []
                if b.get("k") == "shot" and b.get("name"):
                    shots.append(b["name"])
                elif b.get("k") == "shots":
                    shots.extend(i["name"] for i in b.get("items", []) if i.get("name"))
                elif b.get("k") == "steps":
                    shots.extend(i["shot"] for i in b.get("items", []) if i.get("shot"))
                for sname in shots:
                    for d in LANG_DIRS:
                        p = REPO_ROOT / "docs/assets/screenshots" / d / sname
                        self.assertTrue(p.is_file(), f"missing doc shot {d}/{sname}")

    def test_readme_images_exist(self):
        for name in READMES:
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            for src in re.findall(r'src="(\./docs/[^"]+)"', text):
                self.assertTrue((REPO_ROOT / src[2:]).is_file(), f"{name}: missing image {src}")


if __name__ == "__main__":
    unittest.main()
