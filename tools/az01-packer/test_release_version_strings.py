"""The release version appears everywhere .claude/rules/release-workflow.md step 1 requires.

Version-agnostic: the expected version is read from rootfs-overlay/etc/enginex/version.txt, so
the test stays valid for every release. It covers the three READMEs (hero alt, intro, table
header, 20 download links), the website (content.js version, the JSON-LD softwareVersion that
search engines show) and the website's "Planned next" heading, which must not name the version
being released (or an older one) as still to come. The links lead to the files of one release, which
have the number of a re-release in their names (discussion 554): tools/site/release_links.py.
"""

import json
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import unittest

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO_ROOT / "tools/site"))
import release_links  # noqa: E402

READMES = ("README.md", "README.zh-CN.md", "README.zh-TW.md")
VERSION_RE = r"\d+(?:\.\d+){3,4}"


def release_version():
    return (REPO_ROOT / "rootfs-overlay/etc/enginex/version.txt").read_text(encoding="utf-8").strip()


def site_tag(root=REPO_ROOT):
    return re.search(r'^  const TAG = "([^"]*)";', (root / "docs/site/content.js").read_text(encoding="utf-8"), re.M)[1]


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
            links = re.findall(r"releases/download/v[0-9.]+(?:-r[0-9]+)?/([^)\"\s]+)", text)
            self.assertNotIn("releases/latest/download/", text, f"{name}: a link that dies with the next release")
            self.assertEqual(len(links), 20, f"{name}: {len(links)} download links, want 20")
            self.assertEqual(len(set(links)), 20, f"{name}: duplicate download links")
            for file in links:
                self.assertIn(f"-{v}-", file, f"{name}: {file} is not the {v} file")
            tags = set(re.findall(r"releases/download/([^/)\s]+)/[^)\s]+\)", text))
            self.assertEqual(tags, {site_tag()}, f"{name}: links to another release than the site")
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
                self.assertNotIn("Cd1s/EngineX-OS/releases/download/", own)
                self.assertNotIn(latest, catalog)
                prefix = f"https://github.com/Cd1s/EngineX-OS/releases/download/{site_tag()}/"
                self.assertEqual(catalog.count(prefix), 20)
                self.assertIn(prefix + "PRIME4PLUS-", catalog)

    def test_website_version_matches(self):
        cjs = (REPO_ROOT / "docs/site/content.js").read_text(encoding="utf-8")
        self.assertIn(f'const V = "{self.version}";', cjs)
        self.assertRegex(site_tag(), rf"^v{re.escape(self.version)}(-r[1-9][0-9]?)?$")
        self.assertEqual(release_links.check(REPO_ROOT), [])

    def test_a_re_release_changes_the_links_of_the_site_and_the_readmes(self):
        """r2 of a version has its own files (...-r02-Update.img): the site, the READMEs and the names of a real build agree."""
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            for f in (*READMES, "docs/site/content.js", "rootfs-overlay/etc/enginex/version.txt"):
                (root / f).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy(REPO_ROOT / f, root / f)
            for tag, rev in ((f"v{self.version}-r2", "-r02"), (f"v{self.version}-r10", "-r10"), (f"v{self.version}", "")):
                release_links.write(root, tag)
                self.assertEqual(release_links.check(root), [], tag)
                self.assertEqual(site_tag(root), tag)
                base = f"https://github.com/Cd1s/EngineX-OS/releases/download/{tag}/"
                for name in READMES:
                    files = re.findall(re.escape(base) + r"([^)\s]+)\)", (root / name).read_text(encoding="utf-8"))
                    self.assertEqual(len(set(files)), 20, f"{name} {tag}")
                    self.assertIn(f"SC5000-{self.version}-EngineX-OS-Denon-SC5000-Prime-JP07{rev}-Update.img", files)
                    self.assertIn(f"EngineX-Installer-{self.version}{rev}-windows-amd64.zip", files)
                if shutil.which("node"):
                    page = "globalThis.window = {};\n" + (root / "docs/site/content.js").read_text(encoding="utf-8")
                    out = subprocess.run(["node"], input=page + "\nconsole.log(JSON.stringify(window.DOCS));", capture_output=True, text=True, check=True).stdout
                    docs = json.loads(out)
                    self.assertEqual({d["url"] for d in docs["installers"] + docs["models"]}, {base + f for f in files}, tag)
                    shown = tag[1:].replace("-", " ")
                    self.assertIn(f"**EngineX OS {shown}**", json.dumps(docs, ensure_ascii=False))
            # one link left at the release before, and another version than version.txt
            p = root / "README.md"
            release_links.write(root, f"v{self.version}-r3")
            p.write_text(p.read_text(encoding="utf-8").replace("JC11-r03-Update.img)", "JC11-r02-Update.img)"), encoding="utf-8")
            self.assertTrue(any("JC11-r02" in w for w in release_links.check(root)), release_links.check(root))
            for wrong in ("v9.9.9.9", f"v{self.version}-r0", f"v{self.version}-r02", self.version):
                with self.assertRaises(ValueError, msg=wrong):
                    release_links.write(root, wrong)

    def test_release_link_check_refuses_a_stale_site_version_constant(self):
        """The standalone --check must catch broken site filenames even when TAG is correct."""
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            for f in (*READMES, "docs/site/content.js", "rootfs-overlay/etc/enginex/version.txt", "tools/site/release_links.py"):
                (root / f).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy(REPO_ROOT / f, root / f)
            command = [sys.executable, str(root / "tools/site/release_links.py"), "--check"]
            healthy = subprocess.run(command, text=True, capture_output=True)
            self.assertEqual(healthy.returncode, 0, healthy.stderr)
            p = root / "docs/site/content.js"
            text = p.read_text(encoding="utf-8")
            stale = "0.0.0.0" if self.version != "0.0.0.0" else "9.9.9.9"
            text, n = re.subn(r'^  const V = "[^"\n]*";', f'  const V = "{stale}";', text, flags=re.M)
            self.assertEqual(n, 1)
            p.write_text(text, encoding="utf-8")
            self.assertEqual(site_tag(root), site_tag())  # TAG, README links and version.txt still agree.
            result = subprocess.run(command, text=True, capture_output=True)
            self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
            self.assertIn("const V", result.stderr)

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
