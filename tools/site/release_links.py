#!/usr/bin/env python3
"""Say from which release the website and the three READMEs download.

    python3 tools/site/release_links.py v5.4.0.6-r2    write that release into the 20 links of each README and docs/site/content.js
    python3 tools/site/release_links.py --check        exit 1 and name what is out of step

The files of a re-release have its number in their names (...-JP07-r02-Update.img, build-release.sh), so every link names its
release: a link that somebody copied keeps working when the next release is out, and the site is never ahead of its files.
The version itself (rootfs-overlay/etc/enginex/version.txt) is raised by hand, see .claude/rules/release-workflow.md.
"""

import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
READMES = ("README.md", "README.zh-CN.md", "README.zh-TW.md")
TAG = re.compile(r"v(\d+(?:\.\d+){2,4})(?:-r([1-9]\d?))?")
RELEASES = "https://github.com/Cd1s/EngineX-OS/releases/"
FILE = r"(?:EngineX-Installer-{v}{r}-(?:windows|macos|linux)-[a-z0-9.]+|[A-Z0-9]+-{v}-EngineX-OS-[A-Za-z0-9-]+?{r}-Update\.img)"
ANY = FILE.format(v=r"\d+(?:\.\d+){2,4}", r=r"(?:-r\d\d)?")
LINK = re.compile(r"\[(?P<label>[^\]\n]*)\]\(" + re.escape(RELEASES) + r"(?:latest/download|download/[^/)\s]+)/(?P<file>" + ANY + r")\)")


def version(root):
    return (root / "rootfs-overlay/etc/enginex/version.txt").read_text(encoding="utf-8").strip()


def in_names(tag):
    """The version and the release number as they stand in the names of a release's files: ("5.4.0.6", "-r02")."""
    m = TAG.fullmatch(tag)
    if not m:
        raise ValueError(f"{tag} is not a release tag (v5.4.0.6 or v5.4.0.6-r2)")
    return m[1], f"-r{int(m[2]):02d}" if m[2] else ""


def renamed(name, v, r):
    name = re.sub(r"\d+(?:\.\d+){2,4}(?:-r\d\d)?(?=-(?:windows|macos|linux)-)|(?<=[A-Z0-9]-)\d+(?:\.\d+){2,4}(?=-EngineX-OS-)",
                  lambda m: v + (r if name.startswith("EngineX-Installer-") else ""), name)
    return name if name.startswith("EngineX-Installer-") else re.sub(r"(?:-r\d\d)?-Update\.img$", r + "-Update.img", name)


def write(root, tag):
    v, r = in_names(tag)
    if v != version(root):
        raise ValueError(f"{tag} is not a release of {version(root)}, the version in version.txt")

    def link(m):
        new = renamed(m["file"], v, r)
        return f"[{m['label'].replace(m['file'], new)}]({RELEASES}download/{tag}/{new})"

    for name in READMES:
        p = root / name
        text, n = LINK.subn(link, p.read_text(encoding="utf-8"))
        if n != 20:
            raise ValueError(f"{name}: {n} download links, want 20")
        p.write_text(text, encoding="utf-8")
    p = root / "docs/site/content.js"
    text, n = re.subn(r'^  const TAG = "[^"\n]*";', f'  const TAG = "{tag}";', p.read_text(encoding="utf-8"), flags=re.M)
    if n != 1:
        raise ValueError(f"docs/site/content.js: {n} lines with the release tag, want 1")
    p.write_text(text, encoding="utf-8")


def check(root):
    """What does not fit together, as a list of sentences; empty when the site and the READMEs download from one release."""
    site = (root / "docs/site/content.js").read_text(encoding="utf-8")
    m = re.search(r'^  const TAG = "([^"\n]*)";', site, re.M)
    if not m:
        return ["docs/site/content.js names no release tag"]
    tag, wrong = m[1], []
    try:
        v, r = in_names(tag)
    except ValueError as e:
        return [f"docs/site/content.js: {e}"]
    expected = version(root)
    if v != expected:
        wrong.append(f"docs/site/content.js downloads from {tag}, version.txt says {expected}")
    # The website builds asset filenames with V, independently of TAG.
    version_constants = re.findall(r'^  const V = "([^"\n]*)";', site, re.M)
    if version_constants != [expected]:
        wrong.append(f"docs/site/content.js const V: expected {expected}, found {version_constants}")
    want = re.compile(FILE.format(v=re.escape(v), r=r))
    for name in READMES:
        links = list(LINK.finditer((root / name).read_text(encoding="utf-8")))
        if len(links) != 20:
            wrong.append(f"{name}: {len(links)} download links, want 20")
        for m in links:
            file = m["file"]
            if f"{RELEASES}download/{tag}/{file}" not in m[0] or not want.fullmatch(file) or (not r and re.search(r"-r\d\d-", file)):
                wrong.append(f"{name}: {file} is not linked as a file of {tag}")
            if re.search(ANY, m["label"]) and file not in m["label"]:
                wrong.append(f"{name}: the link to {file} shows another file name")
    return wrong


def main(args):
    if len(args) != 1:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    if args[0] != "--check":
        try:
            write(ROOT, args[0])
        except ValueError as e:
            print(e, file=sys.stderr)
            return 1
    wrong = check(ROOT)
    print("\n".join(wrong), end="\n" if wrong else "", file=sys.stderr)
    return 1 if wrong else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
