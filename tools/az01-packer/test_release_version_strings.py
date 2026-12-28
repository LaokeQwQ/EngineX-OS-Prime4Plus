"""The release version appears everywhere .claude/rules/release-workflow.md step 1 requires.

Version-agnostic: the expected version is read from rootfs-overlay/etc/enginex/version.txt, so
the test stays valid for every release. It covers the three READMEs (hero alt, intro, table
header, 20 download links), the website (content.js version, the JSON-LD softwareVersion that
search engines show) and the website's "Planned next" heading, which must not name the version
being released (or an older one) as still to come.
"""

import json
import pathlib
import re
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
READMES = ("README.md", "README.zh-CN.md", "README.zh-TW.md")
VERSION_RE = r"\d+(?:\.\d+){3,4}"


def release_version():
    return (REPO_ROOT / "rootfs-overlay/etc/enginex/version.txt").read_text(encoding="utf-8").strip()


def as_tuple(v):
    return tuple(int(p) for p in v.split("."))


class ReleaseVersionStringsTest(unittest.TestCase):
    def setUp(self):
        self.version = release_version()
        self.assertRegex(self.version, rf"^{VERSION_RE}$")

    def test_readmes_name_the_release_version_and_link_its_20_files(self):
        v = self.version
        link_sets = []
        for name in READMES:
            text = (REPO_ROOT / name).read_text(encoding="utf-8")
            self.assertIn(f'alt="EngineX OS {v}"', text.splitlines()[2], f"{name}: hero alt")
            self.assertIn(f"**EngineX OS {v}**", text, f"{name}: intro")
            self.assertIn(f"`EngineX OS {v}`", text, f"{name}: performance table header")
            links = re.findall(r"releases/latest/download/([^)\"\s]+)", text)
            self.assertEqual(len(links), 20, f"{name}: {len(links)} download links, want 20")
            self.assertEqual(len(set(links)), 20, f"{name}: duplicate download links")
            for file in links:
                self.assertIn(f"-{v}-", file, f"{name}: {file} is not the {v} file")
            link_sets.append(sorted(links))
        self.assertEqual(link_sets[0], link_sets[1])
        self.assertEqual(link_sets[0], link_sets[2])

    def test_prime4plus_install_points_to_this_edition_before_upstream_files(self):
        # Upstream filenames overlap ours, but the publishers are different.
        # Keep the multi-model catalog for reference, not as the primary download.
        latest = "https://github.com/LaokeQwQ/EngineX-OS-Prime4Plus/releases/latest"
        for name in READMES:
            with self.subTest(name=name):
                text = (REPO_ROOT / name).read_text(encoding="utf-8")
                top, install = text.split('<a id="install"></a>', 1)
                self.assertIn(latest, top[:1200])
                self.assertIn("JC11S", top[:1200])
                for guide in ("PRIME4PLUS.zh-CN.md", "README.en.md"):
                    self.assertIn("](./" + guide + ")", top[:1200])
                    self.assertTrue((REPO_ROOT / guide).is_file())
                own, upstream = install.split("<details>", 1)
                self.assertIn(latest, own)
                self.assertIn("JC11S", own)
                self.assertNotIn("releases/latest/download/", own)
                catalog, _ = upstream.split("</details>", 1)
                self.assertEqual(catalog.count("Cd1s/EngineX-OS/releases/latest/download/"), 20)

    def test_website_version_matches(self):
        cjs = (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")
        self.assertIn(f'const V = "{self.version}";', cjs)
        self.assertIn(f'const TAG = "v{self.version}";', cjs)

    def test_website_structured_data_names_the_release_version(self):
        html = (REPO_ROOT / "docs/index.html").read_text(encoding="utf-8")
        m = re.search(r'<script type="application/ld\+json">(.*?)</script>', html, re.S)
        self.assertIsNotNone(m, "docs/index.html: no JSON-LD block")
        data = json.loads(m.group(1))
        self.assertEqual(data.get("softwareVersion"), self.version, "docs/index.html JSON-LD softwareVersion")

    def test_planned_next_heading_does_not_promise_a_released_version(self):
        cjs = (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")
        lines = [line for line in cjs.splitlines() if 'id: "next"' in line]
        self.assertEqual(len(lines), 1, "docs/site/content.js: one Planned next heading")
        current = as_tuple(self.version)
        for v in re.findall(VERSION_RE, lines[0]):
            self.assertGreater(as_tuple(v), current, f"Planned next names {v}, which is not after {self.version}")


if __name__ == "__main__":
    unittest.main()
