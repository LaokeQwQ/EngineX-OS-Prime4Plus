#!/usr/bin/env python3
"""Puts the Web Console's pictures (tools/az01-packer/clip-console.sh --pictures all) where the website and the READMEs look for them.

    python3 tools/site/console_pictures.py <pictures> [<repository>]

<pictures> holds en/, zh-CN/ and zh-TW/. Only the pictures that docs/site/content.js and docs/site/intro.js name are copied; pictures of the
Web Console that are named nowhere any more are removed. The film goes by hand: clip_export.sh -> docs/assets/videos/console.*.
"""
import pathlib
import re
import shutil
import sys

NAME = r"\d+b?-(?:webui|spotify-source-console)[\w-]*\.(?:png|webp)"


def named(repo):
    text = "".join((repo / "docs/site" / f).read_text(encoding="utf-8") for f in ("content.js", "intro.js"))
    return set(re.findall(r'"(%s)"' % NAME, text))


def main(argv):
    source = pathlib.Path(argv[0])
    repo = pathlib.Path(argv[1]) if len(argv) > 1 else pathlib.Path(__file__).resolve().parents[2]
    want, missing = named(repo), []
    for lang in ("en", "zh-CN", "zh-TW"):
        there = repo / "docs/assets/screenshots" / lang
        for name in sorted(want):
            if (source / lang / name).is_file():
                shutil.copyfile(source / lang / name, there / name)
            else:
                missing.append(f"{lang}/{name}")
        for old in there.iterdir():
            if re.fullmatch(NAME, old.name) and old.name not in want:
                old.unlink()
                print("removed, named nowhere:", f"{lang}/{old.name}")
    if missing:
        sys.exit("not among the pictures: " + ", ".join(missing))
    print(f"{len(want)} pictures in three languages:", ", ".join(sorted(want)))


if __name__ == "__main__":
    main(sys.argv[1:])
