#!/usr/bin/env python3
"""The screens (QML pages) of every released version, so that a unit can tell what a Mod has changed in its copy of one of them and lay
just that onto the page of today (pkg/mods, internal/qmlpage). Without it a Mod has to be built anew for every version.

    page_history.py add <archive.tar.xz> <tag> <packs/en | ui-packs.tar[.gz|.xz]>   after a release: its English pages go into the archive
    page_history.py list <archive.tar.xz>
    page_history.py check <pages.json.gz> <packs/en> <packs/en of an older version>  every page of the older version is known

The archive holds <tag>/<page>, each text once. It is made of Engine's own pages with our changes in them, so it stays beside the
firmware on the build hosts and never comes into this repository. build_packs.py --history makes packs/pages.json.gz of it:

    {"v": 1, "pages": {"Skins/.../X.qml": {"old": [{"v": "5.4.0.1", "sum": crc32 of the text, "e": [[from, to, "text"], ...]}, ...], "now": "..."}}}

"e" makes the older page out of the one in packs/en: lines from..to (counted from 0, "to" not included) become "text". The oldest comes
first. "now" is the whole page of today when packs/en has none, because it is Engine's own."""
import difflib
import gzip
import io
import json
import re
import sys
import tarfile
import zlib
from pathlib import Path

NAME = "pages.json.gz"
MOST = 512 * 1024  # a Mod may not bring a larger page (pkg/mods)


def order(tag):
    """v5.4.0.5-r2 stands behind v5.4.0.5, and that behind v5.4.0.4-r5."""
    version, _, again = tag.lstrip("v").partition("-r")
    return [int(n) for n in version.split(".")], int(again or 1)


def name(tag):
    return tag.lstrip("v").replace("-r", " r")


def read_archive(path):
    """{tag: {page: text}}"""
    out = {}
    with tarfile.open(path) as t:
        texts = {}
        for m in t:
            if m.isfile():
                texts[m.name] = t.extractfile(m).read().decode()
            elif m.islnk():
                texts[m.name] = texts[m.linkname]
            else:
                continue
            tag, _, page = m.name.partition("/")
            out.setdefault(tag, {})[page] = texts[m.name]
    return out


def write_archive(path, versions):
    """Each text once: a page that is as it was is a link to the version before."""
    draft = path.with_name(path.name + ".new")
    with tarfile.open(draft, "w:xz") as t:
        seen = {}
        for tag in sorted(versions, key=order):
            for page, text in sorted(versions[tag].items()):
                info = tarfile.TarInfo(f"{tag}/{page}")
                if (page, text) in seen:
                    info.type, info.linkname = tarfile.LNKTYPE, seen[page, text]
                    t.addfile(info)
                    continue
                seen[page, text] = info.name
                data = text.encode()
                info.size = len(data)
                t.addfile(info, io.BytesIO(data))
    draft.replace(path)


def read_pages(source):
    """{page: text} of the English pages in a folder (packs/en) or in the archive an image has them in."""
    if source.is_dir():
        found = {str(p.relative_to(source)): p.read_bytes() for p in source.rglob("*.qml")}
    else:
        with tarfile.open(source) as t:
            found = {m.name.removeprefix("./").removeprefix("packs/en/"): t.extractfile(m).read() for m in t
                     if m.isfile() and m.name.removeprefix("./").startswith("packs/en/") and m.name.endswith(".qml")}
    if not found:
        raise SystemExit(f"{source}: no English pages in it")
    return {page: data.decode() for page, data in found.items() if len(data) <= MOST}


def hub_pages(packages):
    """Engine's pages that the Mods of the Hub bring a copy of. Their text goes along even where we never touched them: two Mods that
    change the same page can only be put together with it."""
    pages = set()
    for file in sorted(packages.glob("*.tar.gz")):
        with tarfile.open(file) as t:
            for m in t:
                if m.name.removeprefix("./") == "mod.json" and m.isfile():
                    pages |= {p for p in (json.load(t.extractfile(m)).get("qmlFiles") or {}).values()
                              if not p.startswith(("EngineXMods/", "keyboard_layouts/"))}
    return pages


def edits(now, old):
    a, b = now.splitlines(True), old.splitlines(True)
    return [[i1, i2, "".join(b[j1:j2])] for op, i1, i2, j1, j2 in difflib.SequenceMatcher(None, a, b, autojunk=False).get_opcodes() if op != "equal"]


def apply(now, changes):
    lines, out, at = now.splitlines(True), [], 0
    for i1, i2, text in changes:
        out += lines[at:i1] + [text]
        at = i2
    return "".join(out + lines[at:])


def make(now, versions, official, wanted=()):
    """The history for the pages of today (now: {page: text}). versions: {tag: {page: text}}. official(page) is Engine's own text or
    None. wanted: more pages to have the text of, because Mods change them."""
    pages = {}
    older = sorted(versions, key=order)
    for page in sorted(set(now) | set(wanted) | {p for tag in older for p in versions[tag]}):
        stock = official(page)
        text = now.get(page, stock)
        if text is None:
            continue  # gone from Engine: nothing to put a Mod's changes on
        entry, seen = {"old": []}, {text}
        for label, old in [("official", stock)] + [(name(tag), versions[tag].get(page, stock)) for tag in older]:
            if old is None or old in seen:
                continue
            seen.add(old)
            changes = edits(text, old)
            if apply(text, changes) != old:
                raise SystemExit(f"{page}: {label} cannot be put together again")
            entry["old"].append({"v": label, "sum": zlib.crc32(old.encode()), "e": changes})
        if page not in now:
            if not entry["old"] and page not in wanted:
                continue
            entry["now"] = text
        elif not entry["old"]:
            continue
        pages[page] = entry
    return {"v": 1, "pages": pages}


def write(path, history):
    data = json.dumps(history, ensure_ascii=False, separators=(",", ":"), sort_keys=True).encode()
    path.write_bytes(gzip.compress(data, 9, mtime=0))
    return path.stat().st_size


def check(file, now_dir, old_dir):
    """What the older version had and the history does not know."""
    pages, now, missing = json.loads(gzip.decompress(file.read_bytes()))["pages"], read_pages(now_dir), []
    for page, text in read_pages(old_dir).items():
        entry = pages.get(page, {"old": []})
        today = now.get(page, entry.get("now"))
        if today is not None and text != today and zlib.crc32(text.encode()) not in {o["sum"] for o in entry["old"]}:
            missing.append(page)
    return missing


def main(argv):
    if argv[:1] == ["add"] and len(argv) == 4 and re.fullmatch(r"v\d+(\.\d+){3,4}(-r\d+)?", argv[2]):
        archive = Path(argv[1])
        versions = read_archive(archive) if archive.exists() else {}
        versions[argv[2]] = read_pages(Path(argv[3]))
        write_archive(archive, versions)
        print(f"{argv[2]}: {len(versions[argv[2]])} pages, {len(versions)} versions, {archive.stat().st_size} bytes")
    elif argv[:1] == ["list"] and len(argv) == 2:
        for tag, pages in sorted(read_archive(Path(argv[1])).items(), key=lambda v: order(v[0])):
            print(tag, len(pages))
    elif argv[:1] == ["check"] and len(argv) == 4:
        missing = check(*map(Path, argv[1:]))
        print("\n".join(missing) if missing else "every page is known")
        return 1 if missing else 0
    else:
        raise SystemExit(__doc__)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
